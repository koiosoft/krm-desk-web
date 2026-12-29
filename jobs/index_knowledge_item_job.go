package jobs

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/llm"
	"app/models"
	"app/services"
)

const (
	knowledgeIndexMaxTries          = 3
	knowledgeIndexRetryDelay        = 5 * time.Second
	knowledgeIndexMaxEmbedTimeoutMS = 8000
)

// IndexKnowledgeItemJob asynchronously chunks, embeds, and indexes a
// knowledge_items row using short tenant-only RLS transactions so no database
// transaction or row lock is held across outbound embedding HTTP calls.
type IndexKnowledgeItemJob struct {
	TenantID            int64  `json:"tenant_id"`
	TenantUUID          string `json:"tenant_uuid"`
	ItemID              int64  `json:"item_id"`
	ItemUUID            string `json:"item_uuid"`
	ExpectedContentHash string `json:"expected_content_hash"`
}

func (IndexKnowledgeItemJob) JobOptions() queue.Options {
	return queue.Options{
		Tries:   knowledgeIndexMaxTries,
		Backoff: []time.Duration{knowledgeIndexRetryDelay, 3 * knowledgeIndexRetryDelay},
	}
}

type resolvedKnowledgeEmbeddingConfig struct {
	ModelSlug           string
	EmbeddingDimensions int
	TimeoutMS           *int
	Driver              string
	BaseURL             string
	ExtraHeaders        map[string]string
}

type knowledgeIndexPlan struct {
	shouldEmbed  bool
	permanentErr error
	title        string
	content      string
	config       resolvedKnowledgeEmbeddingConfig
	apiKey       string
}

func (j IndexKnowledgeItemJob) Handle(ctx context.Context) error {
	if ctx == nil {
		return queue.Fail(errors.New("index knowledge item: context is required"))
	}

	tenantUUID := strings.TrimSpace(j.TenantUUID)
	itemUUID := strings.TrimSpace(j.ItemUUID)
	expectedHash := strings.TrimSpace(j.ExpectedContentHash)

	if j.TenantID <= 0 {
		return queue.Fail(errors.New("index knowledge item: tenant_id must be positive"))
	}
	if tenantUUID == "" {
		return queue.Fail(errors.New("index knowledge item: tenant_uuid is required"))
	}
	if j.ItemID <= 0 {
		return queue.Fail(errors.New("index knowledge item: item_id must be positive"))
	}
	if expectedHash == "" {
		return queue.Fail(errors.New("index knowledge item: expected_content_hash is required"))
	}
	if db.InTransaction(ctx) {
		return queue.Fail(services.ErrPersistenceInsideTransaction)
	}

	plan, err := j.prepareIndexPlan(ctx, itemUUID, expectedHash)
	if err != nil {
		return err
	}
	if plan.permanentErr != nil {
		return queue.Fail(plan.permanentErr)
	}
	if !plan.shouldEmbed {
		return nil
	}

	chunks := services.ChunkKnowledgeText(plan.title, plan.content)
	var vectors [][]float32
	if len(chunks) > 0 {
		var embedErr error
		vectors, embedErr = embedKnowledgeChunks(ctx, plan.config, plan.apiKey, chunks)
		plan.apiKey = ""
		if embedErr != nil {
			return j.persistEmbeddingFailure(ctx, expectedHash, embedErr)
		}
	} else {
		plan.apiKey = ""
	}

	return j.commitIndexedChunks(ctx, expectedHash, plan.config.ModelSlug, chunks, vectors)
}

func (j IndexKnowledgeItemJob) prepareIndexPlan(ctx context.Context, itemUUID, expectedHash string) (knowledgeIndexPlan, error) {
	var plan knowledgeIndexPlan

	err := (services.TenantContext{}).WithTenantOnlyTx(ctx, j.TenantID, func(txCtx context.Context) error {
		item, err := model.Query[models.KnowledgeItem]().
			WhereEq("tenant_id", j.TenantID).
			WhereEq("id", j.ItemID).
			LockForUpdate().
			First(txCtx)
		if err != nil {
			if db.IsNotFound(err) {
				return nil
			}
			return fmt.Errorf("index knowledge item: load item: %w", err)
		}

		if itemUUID != "" && item.UUID != itemUUID {
			plan.permanentErr = fmt.Errorf("index knowledge item: item %d uuid mismatch", j.ItemID)
			return nil
		}
		if !item.IsActive || item.ContentHash != expectedHash {
			return nil
		}

		col, err := model.Query[models.KnowledgeCollection]().
			WhereEq("tenant_id", j.TenantID).
			WhereEq("id", item.CollectionID).
			First(txCtx)
		if err != nil {
			if db.IsNotFound(err) {
				return nil
			}
			return fmt.Errorf("index knowledge item: load collection: %w", err)
		}

		if item.InjectionMode == models.KnowledgeItemInjectionModeAlwaysInclude {
			if err := deleteItemKnowledgeChunks(txCtx, j.TenantID, item.ID); err != nil {
				return err
			}
			return markKnowledgeItemReady(txCtx, &item)
		}

		if item.InjectionMode != models.KnowledgeItemInjectionModeOnDemand {
			sanitized := sanitizeKnowledgeIndexError(fmt.Errorf("index knowledge item: unsupported injection mode %q", item.InjectionMode))
			if err := markKnowledgeItemFailed(txCtx, &item, sanitized); err != nil {
				return err
			}
			plan.permanentErr = errors.New(*sanitized)
			return nil
		}

		cfg, apiKey, cfgErr, dbErr := loadAndValidateKnowledgeEmbeddingConfig(txCtx, j.TenantID, col)
		if dbErr != nil {
			return dbErr
		}
		if cfgErr != nil {
			sanitized := sanitizeKnowledgeIndexError(cfgErr)
			if err := markKnowledgeItemFailed(txCtx, &item, sanitized); err != nil {
				return err
			}
			plan.permanentErr = errors.New(*sanitized)
			return nil
		}

		plan.shouldEmbed = true
		plan.title = item.Title
		plan.content = item.Content
		plan.config = cfg
		plan.apiKey = apiKey

		return nil
	})
	if err != nil {
		return knowledgeIndexPlan{}, err
	}

	return plan, nil
}

func loadAndValidateKnowledgeEmbeddingConfig(
	ctx context.Context,
	tenantID int64,
	col models.KnowledgeCollection,
) (resolvedKnowledgeEmbeddingConfig, string, error, error) {
	if col.EmbeddingModelID == nil || *col.EmbeddingModelID <= 0 {
		return resolvedKnowledgeEmbeddingConfig{}, "", errors.New("index knowledge item: collection has no embedding model configured"), nil
	}

	aiModel, err := model.Query[models.AIModel]().
		WhereEq("tenant_id", tenantID).
		WhereEq("id", *col.EmbeddingModelID).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return resolvedKnowledgeEmbeddingConfig{}, "", errors.New("index knowledge item: embedding model not found"), nil
		}
		return resolvedKnowledgeEmbeddingConfig{}, "", nil, fmt.Errorf("index knowledge item: load embedding model: %w", err)
	}

	if !aiModel.IsActive {
		return resolvedKnowledgeEmbeddingConfig{}, "", errors.New("index knowledge item: embedding model is inactive"), nil
	}
	if aiModel.ModelKind != models.AIModelKindEmbedding {
		return resolvedKnowledgeEmbeddingConfig{}, "", errors.New("index knowledge item: collection model is not an embedding model"), nil
	}
	if aiModel.EmbeddingDimensions == nil || !models.IsValidAIModelEmbeddingDimensions(*aiModel.EmbeddingDimensions) {
		return resolvedKnowledgeEmbeddingConfig{}, "", services.ErrInvalidEmbeddingDimensions, nil
	}
	modelSlug := strings.TrimSpace(aiModel.ModelSlug)
	if modelSlug == "" {
		return resolvedKnowledgeEmbeddingConfig{}, "", errors.New("index knowledge item: embedding model slug is required"), nil
	}

	provider, err := model.Query[models.AIProvider]().
		WhereEq("tenant_id", tenantID).
		WhereEq("id", aiModel.AIProviderID).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return resolvedKnowledgeEmbeddingConfig{}, "", errors.New("index knowledge item: embedding provider not found"), nil
		}
		return resolvedKnowledgeEmbeddingConfig{}, "", nil, fmt.Errorf("index knowledge item: load embedding provider: %w", err)
	}

	if !provider.IsActive {
		return resolvedKnowledgeEmbeddingConfig{}, "", errors.New("index knowledge item: embedding provider is inactive"), nil
	}
	driverName := strings.TrimSpace(provider.Driver)
	if !models.IsValidAIProviderDriver(driverName) {
		return resolvedKnowledgeEmbeddingConfig{}, "", fmt.Errorf("index knowledge item: %w", llm.ErrUnknownDriver), nil
	}
	baseURL := strings.TrimSpace(provider.BaseURL)
	if baseURL == "" {
		return resolvedKnowledgeEmbeddingConfig{}, "", errors.New("index knowledge item: embedding provider base_url is required"), nil
	}

	apiKey, err := decryptKnowledgeProviderAPIKey(ctx, provider.EncryptedAPIKey)
	if err != nil {
		return resolvedKnowledgeEmbeddingConfig{}, "", err, nil
	}

	var extraHeaders map[string]string
	if len(provider.ExtraHeaders.V) > 0 {
		extraHeaders = maps.Clone(provider.ExtraHeaders.V)
	}

	return resolvedKnowledgeEmbeddingConfig{
		ModelSlug:           modelSlug,
		EmbeddingDimensions: *aiModel.EmbeddingDimensions,
		TimeoutMS:           cloneKnowledgeIntPtr(aiModel.TimeoutMS),
		Driver:              driverName,
		BaseURL:             baseURL,
		ExtraHeaders:        extraHeaders,
	}, apiKey, nil, nil
}

func embedKnowledgeChunks(
	ctx context.Context,
	cfg resolvedKnowledgeEmbeddingConfig,
	apiKey string,
	chunks []string,
) ([][]float32, error) {
	driver, err := resolveKnowledgeEmbeddingDriver(cfg.Driver)
	if err != nil {
		return nil, err
	}

	var timeoutMS *int
	if cfg.TimeoutMS != nil {
		v := *cfg.TimeoutMS
		if v > knowledgeIndexMaxEmbedTimeoutMS {
			v = knowledgeIndexMaxEmbedTimeoutMS
		}
		timeoutMS = &v
	}

	resp, err := driver.Embed(ctx, llm.EmbedRequest{
		BaseURL:            cfg.BaseURL,
		APIKey:             apiKey,
		ExtraHeaders:       maps.Clone(cfg.ExtraHeaders),
		Model:              cfg.ModelSlug,
		Inputs:             chunks,
		ExpectedDimensions: cfg.EmbeddingDimensions,
		TimeoutMS:          timeoutMS,
	})
	if err != nil {
		if ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			return nil, llm.ErrProviderTimeout
		}
		return nil, err
	}

	if len(resp.Vectors) != len(chunks) {
		return nil, fmt.Errorf("%w: expected %d embedding vectors, got %d", llm.ErrProviderInvalidResponse, len(chunks), len(resp.Vectors))
	}

	for idx, vec := range resp.Vectors {
		if err := services.ValidateEmbeddingVector(vec, cfg.EmbeddingDimensions); err != nil {
			return nil, fmt.Errorf("chunk %d: %w", idx, err)
		}
		if len(vec) != models.KnowledgeChunkEmbeddingDimensions {
			return nil, fmt.Errorf("chunk %d: %w: got %d, want %d", idx, models.ErrInvalidKnowledgeChunkEmbeddingDimensions, len(vec), models.KnowledgeChunkEmbeddingDimensions)
		}
	}

	return resp.Vectors, nil
}

func (j IndexKnowledgeItemJob) commitIndexedChunks(
	ctx context.Context,
	expectedHash string,
	modelSlug string,
	chunks []string,
	vectors [][]float32,
) error {
	return (services.TenantContext{}).WithTenantOnlyTx(ctx, j.TenantID, func(txCtx context.Context) error {
		item, err := model.Query[models.KnowledgeItem]().
			WhereEq("tenant_id", j.TenantID).
			WhereEq("id", j.ItemID).
			LockForUpdate().
			First(txCtx)
		if err != nil {
			if db.IsNotFound(err) {
				return nil
			}
			return fmt.Errorf("index knowledge item: lock item: %w", err)
		}

		if !item.IsActive || item.ContentHash != expectedHash || item.InjectionMode != models.KnowledgeItemInjectionModeOnDemand {
			return nil
		}

		if err := deleteItemKnowledgeChunks(txCtx, j.TenantID, item.ID); err != nil {
			return err
		}

		now := date.Now(txCtx).UTC()
		for idx, chunkText := range chunks {
			vec := make(db.Vector, len(vectors[idx]))
			copy(vec, vectors[idx])
			if _, err := models.IndexKnowledgeChunk(txCtx, models.KnowledgeChunkIndexInput{
				TenantID:       j.TenantID,
				ItemID:         item.ID,
				ChunkIndex:     idx,
				Content:        chunkText,
				Embedding:      vec,
				EmbeddingModel: modelSlug,
				CreatedAt:      now,
			}); err != nil {
				return fmt.Errorf("index knowledge item: insert chunk %d: %w", idx, err)
			}
		}

		return markKnowledgeItemReady(txCtx, &item)
	})
}

func (j IndexKnowledgeItemJob) persistEmbeddingFailure(ctx context.Context, expectedHash string, cause error) error {
	sanitized := sanitizeKnowledgeIndexError(cause)
	persistCtx := persistErrorContext(ctx)
	stale := false

	txErr := (services.TenantContext{}).WithTenantOnlyTx(persistCtx, j.TenantID, func(txCtx context.Context) error {
		item, err := model.Query[models.KnowledgeItem]().
			WhereEq("tenant_id", j.TenantID).
			WhereEq("id", j.ItemID).
			LockForUpdate().
			First(txCtx)
		if err != nil {
			if db.IsNotFound(err) {
				stale = true
				return nil
			}
			return fmt.Errorf("index knowledge item: lock item for failure: %w", err)
		}

		if !item.IsActive || item.ContentHash != expectedHash || item.InjectionMode != models.KnowledgeItemInjectionModeOnDemand {
			stale = true
			return nil
		}

		return markKnowledgeItemFailed(txCtx, &item, sanitized)
	})
	if txErr != nil {
		return errors.Join(errors.New(*sanitized), txErr)
	}
	if stale {
		return nil
	}

	return errors.New(*sanitized)
}

func deleteItemKnowledgeChunks(ctx context.Context, tenantID, itemID int64) error {
	if _, err := models.KnowledgeChunksTable(tenantID).WhereEq("item_id", itemID).Delete(ctx); err != nil {
		return fmt.Errorf("index knowledge item: delete prior chunks: %w", err)
	}

	return nil
}

func markKnowledgeItemReady(ctx context.Context, item *models.KnowledgeItem) error {
	if err := model.Update(ctx, item, db.Values{
		"index_status": models.KnowledgeItemIndexStatusReady,
		"last_error":   nil,
		"updated_at":   date.Now(ctx).UTC(),
	}); err != nil {
		return fmt.Errorf("index knowledge item: mark ready: %w", err)
	}

	return nil
}

func markKnowledgeItemFailed(ctx context.Context, item *models.KnowledgeItem, lastError *string) error {
	if err := model.Update(ctx, item, db.Values{
		"index_status": models.KnowledgeItemIndexStatusFailed,
		"last_error":   lastError,
		"updated_at":   date.Now(ctx).UTC(),
	}); err != nil {
		return fmt.Errorf("index knowledge item: mark failed: %w", err)
	}

	return nil
}

func resolveKnowledgeEmbeddingDriver(driverName string) (llm.LLMDriver, error) {
	if overrideLLMRegistry != nil {
		if overrideLLMClient != nil {
			return overrideLLMRegistry.DriverWithClient(driverName, overrideLLMClient)
		}
		return overrideLLMRegistry.Driver(driverName)
	}
	if overrideLLMClient != nil {
		return llm.DriverWithClient(driverName, overrideLLMClient)
	}

	return llm.Driver(driverName)
}

func decryptKnowledgeProviderAPIKey(ctx context.Context, encryptedAPIKey *string) (string, error) {
	if encryptedAPIKey == nil {
		return "", nil
	}

	ciphertext := strings.TrimSpace(*encryptedAPIKey)
	if ciphertext == "" {
		return "", nil
	}

	plaintext, err := crypt.DecryptString(ctx, ciphertext)
	if err != nil {
		return "", err
	}

	return plaintext, nil
}

func sanitizeKnowledgeIndexError(err error) *string {
	var msg string
	if err != nil {
		switch {
		case errors.Is(err, crypt.ErrMissingKey):
			msg = "index knowledge item: application encryption key is missing"
		case errors.Is(err, crypt.ErrInvalidMAC):
			msg = "index knowledge item: embedding provider credentials failed MAC verification"
		case errors.Is(err, crypt.ErrInvalidPayload):
			msg = "index knowledge item: embedding provider credentials payload is invalid"
		case errors.Is(err, crypt.ErrDecrypt):
			msg = "index knowledge item: embedding provider credentials could not be decrypted"
		case errors.Is(err, llm.ErrUnknownDriver):
			msg = "index knowledge item: unsupported embedding provider driver"
		case errors.Is(err, llm.ErrDisallowedDestination):
			msg = "index knowledge item: embedding provider destination disallowed"
		case errors.Is(err, llm.ErrInvalidRequest):
			msg = "index knowledge item: invalid embedding request"
		case errors.Is(err, llm.ErrProviderTimeout), errors.Is(err, context.DeadlineExceeded):
			msg = "index knowledge item: embedding provider timed out"
		case errors.Is(err, llm.ErrProviderAuth):
			msg = "index knowledge item: embedding provider authentication failed"
		case errors.Is(err, llm.ErrProviderRateLimited):
			msg = "index knowledge item: embedding provider rate limit exceeded"
		case errors.Is(err, llm.ErrProviderUpstream):
			msg = "index knowledge item: embedding provider upstream error"
		case errors.Is(err, llm.ErrProviderRejected):
			msg = "index knowledge item: embedding provider rejected request"
		case errors.Is(err, llm.ErrProviderInvalidJSON):
			msg = "index knowledge item: embedding provider returned invalid JSON"
		case errors.Is(err, llm.ErrProviderInvalidResponse):
			msg = "index knowledge item: embedding provider returned invalid response"
		case errors.Is(err, llm.ErrProviderResponseTooLarge):
			msg = "index knowledge item: embedding provider response exceeded size limit"
		case errors.Is(err, llm.ErrProviderTransport):
			msg = "index knowledge item: embedding provider transport failed"
		case errors.Is(err, context.Canceled):
			msg = "index knowledge item: request canceled"
		default:
			msg = err.Error()
		}
	}

	if sanitized := models.SanitizeAITurnLogError(msg); sanitized != nil {
		return sanitized
	}

	fallback := "index knowledge item: indexing failed"
	return &fallback
}

func cloneKnowledgeIntPtr(v *int) *int {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}
