package seeders

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/str"

	"app/jobs"
	"app/models"
	"app/services"
)

const (
	defaultKoiosoftEmbeddingModelSlug = "openai/text-embedding-3-small"
	koiosoftKnowledgeCollectionName   = "KOIOSOFT Business Snippets"
	koiosoftKnowledgeCollectionSlug   = "koiosoft-business-snippets"
	koiosoftEmbeddingTimeoutMS        = 8000
)

//go:embed data/koiosoft_snippets.json
var koiosoftSnippetsJSON []byte

type koiosoftSnippetSeed struct {
	Slug          string         `json:"slug"`
	Title         string         `json:"title"`
	Content       string         `json:"content"`
	InjectionMode string         `json:"injection_mode"`
	Priority      int            `json:"priority"`
	Metadata      map[string]any `json:"metadata"`
}

type koiosoftKnowledgePostCommitWork struct {
	IndexJobs []jobs.IndexKnowledgeItemJob
}

func (w koiosoftKnowledgePostCommitWork) HasWork() bool {
	return len(w.IndexJobs) > 0
}

// SeedKoiosoftKnowledge idempotently seeds KOIOSOFT's embedding model,
// business_snippets collection, AI profile link, and approved factual snippets,
// then explicitly dispatches IndexKnowledgeItemJob post-commit for new, changed,
// or non-ready on_demand items.
func SeedKoiosoftKnowledge(ctx context.Context) error {
	if ctx == nil {
		return errors.New("koiosoft knowledge seeder: context is required")
	}

	snippets, err := loadEmbeddedKoiosoftSnippets()
	if err != nil {
		return err
	}

	embeddingModelSlug, err := resolveKoiosoftEmbeddingModelSlug()
	if err != nil {
		return err
	}

	work, err := seedKoiosoftKnowledgeTx(ctx, snippets, embeddingModelSlug)
	if err != nil {
		return err
	}

	return dispatchKoiosoftKnowledgePostCommitWork(ctx, work)
}

func seedKoiosoftKnowledgeTx(
	ctx context.Context,
	snippets []koiosoftSnippetSeed,
	embeddingModelSlug string,
) (koiosoftKnowledgePostCommitWork, error) {
	now := date.Now(ctx).UTC()
	var work koiosoftKnowledgePostCommitWork

	err := db.Transaction(ctx, func(txCtx context.Context) error {
		tenant, err := lookupKoiosoftTenant(txCtx)
		if err != nil {
			return err
		}

		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(tenant.ID, 10)); err != nil {
			return fmt.Errorf("koiosoft knowledge seeder: set tenant context: %w", err)
		}

		profile, provider, err := lookupKoiosoftProfileAndProvider(txCtx, tenant.ID)
		if err != nil {
			return err
		}

		embeddingModelID, err := upsertEmbeddingAIModel(txCtx, tenant.ID, provider.ID, embeddingModelSlug, now)
		if err != nil {
			return err
		}

		collectionID, err := upsertKoiosoftKnowledgeCollection(txCtx, tenant.ID, embeddingModelID, now)
		if err != nil {
			return err
		}

		if err := upsertAIProfileKnowledgeCollection(txCtx, tenant.ID, profile.ID, collectionID, now); err != nil {
			return err
		}

		for _, snippet := range snippets {
			job, shouldQueue, err := upsertKoiosoftKnowledgeItem(txCtx, tenant, collectionID, snippet, now)
			if err != nil {
				return err
			}
			if shouldQueue {
				work.IndexJobs = append(work.IndexJobs, job)
			}
		}

		return nil
	})
	if err != nil {
		return koiosoftKnowledgePostCommitWork{}, err
	}

	return work, nil
}

func dispatchKoiosoftKnowledgePostCommitWork(ctx context.Context, work koiosoftKnowledgePostCommitWork) error {
	if !work.HasWork() {
		return nil
	}
	if db.InTransaction(ctx) {
		return services.ErrPersistenceInsideTransaction
	}

	for _, job := range work.IndexJobs {
		if _, err := queue.Dispatch(ctx, job); err != nil {
			return fmt.Errorf("koiosoft knowledge seeder: dispatch index job for item %s: %w", job.ItemUUID, err)
		}
	}

	return nil
}

func loadEmbeddedKoiosoftSnippets() ([]koiosoftSnippetSeed, error) {
	var snippets []koiosoftSnippetSeed
	if err := json.Unmarshal(koiosoftSnippetsJSON, &snippets); err != nil {
		return nil, fmt.Errorf("koiosoft knowledge seeder: parse embedded snippets: %w", err)
	}
	if len(snippets) == 0 {
		return nil, errors.New("koiosoft knowledge seeder: embedded snippets must not be empty")
	}

	seenSlugs := make(map[string]struct{}, len(snippets))
	for i := range snippets {
		snippets[i].Slug = strings.TrimSpace(snippets[i].Slug)
		snippets[i].Title = strings.TrimSpace(snippets[i].Title)
		snippets[i].Content = strings.TrimSpace(snippets[i].Content)
		snippets[i].InjectionMode = strings.TrimSpace(snippets[i].InjectionMode)

		if snippets[i].Slug == "" {
			return nil, fmt.Errorf("koiosoft knowledge seeder: snippet %d slug is required", i)
		}
		if _, dup := seenSlugs[snippets[i].Slug]; dup {
			return nil, fmt.Errorf("koiosoft knowledge seeder: duplicate snippet slug %q", snippets[i].Slug)
		}
		seenSlugs[snippets[i].Slug] = struct{}{}

		if snippets[i].Title == "" {
			return nil, fmt.Errorf("koiosoft knowledge seeder: snippet %q title is required", snippets[i].Slug)
		}
		if snippets[i].Content == "" {
			return nil, fmt.Errorf("koiosoft knowledge seeder: snippet %q content is required", snippets[i].Slug)
		}
		if !models.IsValidKnowledgeItemInjectionMode(snippets[i].InjectionMode) {
			return nil, fmt.Errorf("koiosoft knowledge seeder: snippet %q has invalid injection_mode %q", snippets[i].Slug, snippets[i].InjectionMode)
		}
		if snippets[i].Priority <= 0 {
			snippets[i].Priority = models.KnowledgeItemDefaultPriority
		}
		if snippets[i].Metadata == nil {
			snippets[i].Metadata = map[string]any{}
		}
	}

	return snippets, nil
}

func resolveKoiosoftEmbeddingModelSlug() (string, error) {
	slug := strings.TrimSpace(os.Getenv("AI_EMBEDDING_MODEL_SLUG"))
	if slug == "" {
		slug = defaultKoiosoftEmbeddingModelSlug
	}
	if hasUnsafeControlChars(slug) {
		return "", errors.New("koiosoft knowledge seeder: AI_EMBEDDING_MODEL_SLUG contains invalid characters")
	}

	return slug, nil
}

func lookupKoiosoftProfileAndProvider(txCtx context.Context, tenantID int64) (models.AIProfile, models.AIProvider, error) {
	profile, err := model.Query[models.AIProfile]().
		WhereEq("tenant_id", tenantID).
		WhereEq("name", koiosoftAIProfileName).
		OrderBy("id").
		First(txCtx)
	if err != nil {
		if db.IsNotFound(err) {
			return models.AIProfile{}, models.AIProvider{}, errors.New("koiosoft knowledge seeder: ai profile KOIOSOFT Sofía not found; run koiosoft-ai seeder first")
		}
		return models.AIProfile{}, models.AIProvider{}, fmt.Errorf("koiosoft knowledge seeder: lookup ai profile: %w", err)
	}

	primaryModel, err := model.Query[models.AIModel]().
		WhereEq("tenant_id", tenantID).
		WhereEq("id", profile.PrimaryModelID).
		First(txCtx)
	if err != nil {
		if db.IsNotFound(err) {
			return models.AIProfile{}, models.AIProvider{}, errors.New("koiosoft knowledge seeder: ai profile primary model not found; run koiosoft-ai seeder first")
		}
		return models.AIProfile{}, models.AIProvider{}, fmt.Errorf("koiosoft knowledge seeder: lookup primary ai model: %w", err)
	}

	provider, err := model.Query[models.AIProvider]().
		WhereEq("tenant_id", tenantID).
		WhereEq("id", primaryModel.AIProviderID).
		First(txCtx)
	if err != nil {
		if db.IsNotFound(err) {
			return models.AIProfile{}, models.AIProvider{}, errors.New("koiosoft knowledge seeder: ai provider not found; run koiosoft-ai seeder first")
		}
		return models.AIProfile{}, models.AIProvider{}, fmt.Errorf("koiosoft knowledge seeder: lookup ai provider: %w", err)
	}

	return profile, provider, nil
}

func upsertEmbeddingAIModel(txCtx context.Context, tenantID, providerID int64, modelSlug string, now time.Time) (int64, error) {
	modelID, err := db.SelectOne[int64](txCtx, `
		INSERT INTO ai_models (
			tenant_id, uuid, ai_provider_id, name, model_slug, model_kind,
			embedding_dimensions, supports_vision, credit_tier, timeout_ms,
			is_active, created_at, updated_at
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, FALSE, ?, ?, TRUE, ?, ?)
		ON CONFLICT (tenant_id, ai_provider_id, model_slug) DO UPDATE
		SET name = EXCLUDED.name,
			model_kind = EXCLUDED.model_kind,
			embedding_dimensions = EXCLUDED.embedding_dimensions,
			credit_tier = EXCLUDED.credit_tier,
			timeout_ms = EXCLUDED.timeout_ms,
			is_active = EXCLUDED.is_active,
			updated_at = EXCLUDED.updated_at
		RETURNING id
	`,
		tenantID,
		str.UUID7(),
		providerID,
		modelSlug,
		modelSlug,
		models.AIModelKindEmbedding,
		models.KnowledgeChunkEmbeddingDimensions,
		models.AIModelCreditTier1x,
		koiosoftEmbeddingTimeoutMS,
		now,
		now,
	)
	if err != nil {
		return 0, fmt.Errorf("koiosoft knowledge seeder: upsert embedding ai model: %w", err)
	}

	return modelID, nil
}

func upsertKoiosoftKnowledgeCollection(txCtx context.Context, tenantID, embeddingModelID int64, now time.Time) (int64, error) {
	collectionID, err := db.SelectOne[int64](txCtx, `
		INSERT INTO knowledge_collections (
			tenant_id, uuid, name, slug, kind, visibility, embedding_model_id,
			is_active, created_at, updated_at
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, TRUE, ?, ?)
		ON CONFLICT (tenant_id, slug) DO UPDATE
		SET name = EXCLUDED.name,
			kind = EXCLUDED.kind,
			visibility = EXCLUDED.visibility,
			embedding_model_id = EXCLUDED.embedding_model_id,
			is_active = EXCLUDED.is_active,
			updated_at = EXCLUDED.updated_at
		RETURNING id
	`,
		tenantID,
		str.UUID7(),
		koiosoftKnowledgeCollectionName,
		koiosoftKnowledgeCollectionSlug,
		models.KnowledgeCollectionKindBusinessSnippets,
		models.KnowledgeCollectionVisibilityAIOnly,
		embeddingModelID,
		now,
		now,
	)
	if err != nil {
		return 0, fmt.Errorf("koiosoft knowledge seeder: upsert knowledge collection: %w", err)
	}

	return collectionID, nil
}

func upsertAIProfileKnowledgeCollection(txCtx context.Context, tenantID, profileID, collectionID int64, now time.Time) error {
	if _, err := db.Exec(txCtx, `
		INSERT INTO ai_profile_knowledge_collections (
			tenant_id, ai_profile_id, collection_id, priority, max_chunks, created_at, updated_at
		)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (tenant_id, ai_profile_id, collection_id) DO UPDATE
		SET priority = EXCLUDED.priority,
			max_chunks = EXCLUDED.max_chunks,
			updated_at = EXCLUDED.updated_at
	`,
		tenantID,
		profileID,
		collectionID,
		models.AIProfileKnowledgeCollectionDefaultPriority,
		models.AIProfileKnowledgeCollectionDefaultMaxChunks,
		now,
		now,
	); err != nil {
		return fmt.Errorf("koiosoft knowledge seeder: upsert profile knowledge collection link: %w", err)
	}

	return nil
}

func upsertKoiosoftKnowledgeItem(
	txCtx context.Context,
	tenant models.Tenant,
	collectionID int64,
	snippet koiosoftSnippetSeed,
	now time.Time,
) (jobs.IndexKnowledgeItemJob, bool, error) {
	metadataJSON, err := json.Marshal(snippet.Metadata)
	if err != nil {
		return jobs.IndexKnowledgeItemJob{}, false, fmt.Errorf("koiosoft knowledge seeder: encode metadata for %q: %w", snippet.Slug, err)
	}

	contentHash := services.ComputeKnowledgeContentHash(snippet.Title, snippet.Content, snippet.InjectionMode)
	initialIndexStatus := models.KnowledgeItemIndexStatusPending
	if snippet.InjectionMode == models.KnowledgeItemInjectionModeAlwaysInclude {
		initialIndexStatus = models.KnowledgeItemIndexStatusReady
	}

	row, err := db.SelectOne[struct {
		ID          int64  `db:"id"`
		UUID        string `db:"uuid"`
		IndexStatus string `db:"index_status"`
	}](txCtx, `
		INSERT INTO knowledge_items (
			tenant_id, uuid, collection_id, slug, title, content, injection_mode,
			priority, content_hash, index_status, last_error, is_active, metadata,
			created_at, updated_at
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, TRUE, ?::jsonb, ?, ?)
		ON CONFLICT (tenant_id, collection_id, slug) DO UPDATE
		SET title = EXCLUDED.title,
			content = EXCLUDED.content,
			injection_mode = EXCLUDED.injection_mode,
			priority = EXCLUDED.priority,
			content_hash = EXCLUDED.content_hash,
			index_status = CASE
				WHEN EXCLUDED.injection_mode = 'always_include' THEN 'ready'
				WHEN knowledge_items.content_hash IS DISTINCT FROM EXCLUDED.content_hash THEN 'pending'
				WHEN knowledge_items.index_status <> 'ready' THEN 'pending'
				ELSE 'ready'
			END,
			last_error = CASE
				WHEN EXCLUDED.injection_mode = 'always_include' THEN NULL
				WHEN knowledge_items.content_hash IS DISTINCT FROM EXCLUDED.content_hash THEN NULL
				WHEN knowledge_items.index_status <> 'ready' THEN NULL
				ELSE knowledge_items.last_error
			END,
			is_active = EXCLUDED.is_active,
			metadata = EXCLUDED.metadata,
			updated_at = EXCLUDED.updated_at
		RETURNING id, uuid, index_status
	`,
		tenant.ID,
		str.UUID7(),
		collectionID,
		snippet.Slug,
		snippet.Title,
		snippet.Content,
		snippet.InjectionMode,
		snippet.Priority,
		contentHash,
		initialIndexStatus,
		string(metadataJSON),
		now,
		now,
	)
	if err != nil {
		return jobs.IndexKnowledgeItemJob{}, false, fmt.Errorf("koiosoft knowledge seeder: upsert knowledge item %q: %w", snippet.Slug, err)
	}

	if snippet.InjectionMode == models.KnowledgeItemInjectionModeAlwaysInclude {
		if _, err := models.KnowledgeChunksTable(tenant.ID).WhereEq("item_id", row.ID).Delete(txCtx); err != nil {
			return jobs.IndexKnowledgeItemJob{}, false, fmt.Errorf("koiosoft knowledge seeder: clear chunks for always_include item %q: %w", snippet.Slug, err)
		}
		return jobs.IndexKnowledgeItemJob{}, false, nil
	}

	if row.IndexStatus != models.KnowledgeItemIndexStatusPending {
		return jobs.IndexKnowledgeItemJob{}, false, nil
	}

	return jobs.IndexKnowledgeItemJob{
		TenantID:            tenant.ID,
		TenantUUID:          tenant.UUID,
		ItemID:              row.ID,
		ItemUUID:            row.UUID,
		ExpectedContentHash: contentHash,
	}, true, nil
}
