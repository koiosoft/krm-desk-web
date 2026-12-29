package jobs_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/jobs"
	"app/llm"
	"app/models"
	"app/services"
)

type stubKnowledgeEmbedDriver struct {
	driverName string
	fn         func(ctx context.Context, req llm.EmbedRequest) (llm.EmbedResponse, error)
}

func (s *stubKnowledgeEmbedDriver) Driver() string {
	return s.driverName
}

func (s *stubKnowledgeEmbedDriver) ChatCompletion(context.Context, llm.ChatRequest) (llm.ChatResponse, error) {
	return llm.ChatResponse{}, errors.New("stubKnowledgeEmbedDriver.ChatCompletion not implemented")
}

func (s *stubKnowledgeEmbedDriver) Embed(ctx context.Context, req llm.EmbedRequest) (llm.EmbedResponse, error) {
	return s.fn(ctx, req)
}

type knowledgeIndexFixture struct {
	tenantID   int64
	tenantUUID string
	provider   models.AIProvider
	embedModel models.AIModel
	collection models.KnowledgeCollection
	item       models.KnowledgeItem
}

func seedKnowledgeIndexFixture(t *testing.T, ctx context.Context, slug string) knowledgeIndexFixture {
	t.Helper()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	tenantRow, err := db.SelectOne[struct {
		ID   int64  `db:"id"`
		UUID string `db:"uuid"`
	}](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id, uuid
	`, "Knowledge Job Tenant "+slug, slug)
	if err != nil {
		t.Fatalf("insert tenant %s: %v", slug, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	encAPIKey, err := crypt.EncryptString(ctx, "sk-or-v1-knowledge-secret-key")
	if err != nil {
		t.Fatalf("encrypt api key: %v", err)
	}

	var fix knowledgeIndexFixture
	fix.tenantID = tenantRow.ID
	fix.tenantUUID = tenantRow.UUID

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantRow.ID, func(txCtx context.Context) error {
		provider := models.AIProvider{
			TenantID:        tenantRow.ID,
			Name:            "Knowledge Embed Provider " + slug,
			Driver:          models.AIProviderDriverOpenAICompatible,
			BaseURL:         "https://openrouter.ai/api/v1",
			EncryptedAPIKey: &encAPIKey,
			ExtraHeaders:    db.NewJSON(map[string]string{"X-Provider-Scope": "knowledge"}),
			IsActive:        true,
		}
		if err := model.Create(txCtx, &provider); err != nil {
			return fmt.Errorf("create provider: %w", err)
		}
		fix.provider = provider

		dims := models.KnowledgeChunkEmbeddingDimensions
		timeoutMS := 4500
		embedModel := models.AIModel{
			TenantID:            tenantRow.ID,
			AIProviderID:        provider.ID,
			Name:                "Text Embedding 3 Small",
			ModelSlug:           "openai/text-embedding-3-small",
			ModelKind:           models.AIModelKindEmbedding,
			EmbeddingDimensions: &dims,
			CreditTier:          models.AIModelCreditTier1x,
			TimeoutMS:           &timeoutMS,
			IsActive:            true,
		}
		if err := model.Create(txCtx, &embedModel); err != nil {
			return fmt.Errorf("create embedding model: %w", err)
		}
		fix.embedModel = embedModel

		col := models.KnowledgeCollection{
			TenantID:         tenantRow.ID,
			Name:             "Business Policies " + slug,
			Slug:             "business-policies-" + slug,
			Kind:             models.KnowledgeCollectionKindBusinessSnippets,
			Visibility:       models.KnowledgeCollectionVisibilityAIOnly,
			EmbeddingModelID: &embedModel.ID,
			IsActive:         true,
		}
		if err := model.Create(txCtx, &col); err != nil {
			return fmt.Errorf("create collection: %w", err)
		}
		fix.collection = col

		title := "Envíos Internacionales"
		content := strings.Repeat("Nuestros envíos internacionales salen todos los días hábiles con seguimiento completo. ", 18)
		hash := services.ComputeKnowledgeContentHash(title, content, models.KnowledgeItemInjectionModeOnDemand)

		item := models.KnowledgeItem{
			TenantID:      tenantRow.ID,
			CollectionID:  col.ID,
			Slug:          "envios-internacionales-" + slug,
			Title:         title,
			Content:       content,
			InjectionMode: models.KnowledgeItemInjectionModeOnDemand,
			Priority:      10,
			ContentHash:   hash,
			IndexStatus:   models.KnowledgeItemIndexStatusPending,
			IsActive:      true,
		}
		if err := model.Create(txCtx, &item); err != nil {
			return fmt.Errorf("create knowledge item: %w", err)
		}
		fix.item = item

		return nil
	}); err != nil {
		t.Fatalf("seed knowledge index fixture %s: %v", slug, err)
	}

	return fix
}

func makeBasisEmbeddingVector(index int, value float32) []float32 {
	vec := make([]float32, models.KnowledgeChunkEmbeddingDimensions)
	vec[index] = value
	return vec
}

func reloadKnowledgeItemForTest(t *testing.T, ctx context.Context, tenantID, itemID int64) models.KnowledgeItem {
	t.Helper()

	var item models.KnowledgeItem
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		var err error
		item, err = model.Query[models.KnowledgeItem]().
			WhereEq("tenant_id", tenantID).
			WhereEq("id", itemID).
			First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload knowledge item %d: %v", itemID, err)
	}

	return item
}

func countKnowledgeChunksForTest(t *testing.T, ctx context.Context, tenantID, itemID int64) int {
	t.Helper()

	var count int
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		var err error
		count, err = models.KnowledgeChunksTable(tenantID).
			WhereEq("item_id", itemID).
			Count(txCtx)
		return err
	}); err != nil {
		t.Fatalf("count knowledge chunks for item %d: %v", itemID, err)
	}

	return count
}

func TestIndexKnowledgeItemJobMetadataJSONAndRegistration(t *testing.T) {
	registered := false
	for _, entry := range jobs.All {
		if reflect.TypeOf(entry) == reflect.TypeFor[jobs.IndexKnowledgeItemJob]() {
			registered = true
			break
		}
	}
	if !registered {
		t.Fatal("IndexKnowledgeItemJob is not registered in jobs.All")
	}

	job := jobs.IndexKnowledgeItemJob{
		TenantID:            10,
		TenantUUID:          "tenant-uuid-10",
		ItemID:              25,
		ItemUUID:            "item-uuid-25",
		ExpectedContentHash: "abc123hash",
	}

	opts := job.JobOptions()
	if opts.Tries < 2 || len(opts.Backoff) == 0 {
		t.Fatalf("expected retry options (Tries >= 2 and non-empty Backoff), got %+v", opts)
	}

	encoded, err := json.Marshal(job)
	if err != nil {
		t.Fatalf("json.Marshal(IndexKnowledgeItemJob) error = %v", err)
	}

	var raw map[string]any
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("json.Unmarshal error = %v", err)
	}

	expected := map[string]any{
		"tenant_id":             float64(10),
		"tenant_uuid":           "tenant-uuid-10",
		"item_id":               float64(25),
		"item_uuid":             "item-uuid-25",
		"expected_content_hash": "abc123hash",
	}
	if !reflect.DeepEqual(raw, expected) {
		t.Fatalf("JSON payload mismatch: got %#v, want %#v", raw, expected)
	}
}

func TestIndexKnowledgeItemJobValidationAndTxGuard(t *testing.T) {
	client := newAIJobTestClient(t)
	ctx := client.Context()

	invalidJobs := []struct {
		name string
		ctx  context.Context
		job  jobs.IndexKnowledgeItemJob
	}{
		{
			name: "nil context",
			ctx:  nil,
			job: jobs.IndexKnowledgeItemJob{
				TenantID:            1,
				TenantUUID:          str.UUID7(),
				ItemID:              2,
				ItemUUID:            str.UUID7(),
				ExpectedContentHash: "hash",
			},
		},
		{
			name: "non-positive tenant_id",
			ctx:  ctx,
			job: jobs.IndexKnowledgeItemJob{
				TenantID:            0,
				TenantUUID:          str.UUID7(),
				ItemID:              2,
				ItemUUID:            str.UUID7(),
				ExpectedContentHash: "hash",
			},
		},
		{
			name: "blank tenant_uuid",
			ctx:  ctx,
			job: jobs.IndexKnowledgeItemJob{
				TenantID:            1,
				TenantUUID:          "  ",
				ItemID:              2,
				ItemUUID:            str.UUID7(),
				ExpectedContentHash: "hash",
			},
		},
		{
			name: "non-positive item_id",
			ctx:  ctx,
			job: jobs.IndexKnowledgeItemJob{
				TenantID:            1,
				TenantUUID:          str.UUID7(),
				ItemID:              0,
				ItemUUID:            str.UUID7(),
				ExpectedContentHash: "hash",
			},
		},
		{
			name: "blank expected_content_hash",
			ctx:  ctx,
			job: jobs.IndexKnowledgeItemJob{
				TenantID:            1,
				TenantUUID:          str.UUID7(),
				ItemID:              2,
				ItemUUID:            str.UUID7(),
				ExpectedContentHash: " ",
			},
		},
	}

	for _, tc := range invalidJobs {
		t.Run(tc.name, func(t *testing.T) {
			if tc.ctx == nil {
				err := tc.job.Handle(nil)
				if err == nil {
					t.Fatalf("expected error for %s", tc.name)
				}
				return
			}

			res := client.Attempt(tc.job)
			res.AssertFailed()
			if res.Retryable {
				t.Fatalf("expected non-retryable queue.Fail for %s, got Retryable=true", tc.name)
			}
		})
	}

	t.Run("rejects running inside an open database transaction", func(t *testing.T) {
		err := db.Transaction(ctx, func(txCtx context.Context) error {
			return (jobs.IndexKnowledgeItemJob{
				TenantID:            1,
				TenantUUID:          str.UUID7(),
				ItemID:              2,
				ItemUUID:            str.UUID7(),
				ExpectedContentHash: "hash",
			}).Handle(txCtx)
		})
		if !errors.Is(err, services.ErrPersistenceInsideTransaction) {
			t.Fatalf("Handle inside tx err = %v, want ErrPersistenceInsideTransaction", err)
		}
	})
}

func TestIndexKnowledgeItemJobSkipsMissingInactiveAndMismatchedHash(t *testing.T) {
	client := newAIJobTestClient(t)
	ctx := client.Context()
	fix := seedKnowledgeIndexFixture(t, ctx, "skip-checks")

	var embedCalls atomic.Int32
	reg := llm.NewRegistry()
	if err := reg.Register(&stubKnowledgeEmbedDriver{
		driverName: models.AIProviderDriverOpenAICompatible,
		fn: func(_ context.Context, _ llm.EmbedRequest) (llm.EmbedResponse, error) {
			embedCalls.Add(1)
			return llm.EmbedResponse{}, nil
		},
	}); err != nil {
		t.Fatalf("register embed driver: %v", err)
	}
	defer jobs.WithLLMRegistry(reg)()

	t.Run("missing item returns nil", func(t *testing.T) {
		client.Attempt(jobs.IndexKnowledgeItemJob{
			TenantID:            fix.tenantID,
			TenantUUID:          fix.tenantUUID,
			ItemID:              fix.item.ID + 9999,
			ItemUUID:            str.UUID7(),
			ExpectedContentHash: fix.item.ContentHash,
		}).AssertSucceeded()
	})

	t.Run("mismatched expected_content_hash returns nil", func(t *testing.T) {
		client.Attempt(jobs.IndexKnowledgeItemJob{
			TenantID:            fix.tenantID,
			TenantUUID:          fix.tenantUUID,
			ItemID:              fix.item.ID,
			ItemUUID:            fix.item.UUID,
			ExpectedContentHash: "stale-hash-value",
		}).AssertSucceeded()

		got := reloadKnowledgeItemForTest(t, ctx, fix.tenantID, fix.item.ID)
		if got.IndexStatus != models.KnowledgeItemIndexStatusPending {
			t.Fatalf("expected index_status to remain pending, got %q", got.IndexStatus)
		}
	})

	t.Run("cross-tenant isolation ignores item from another tenant", func(t *testing.T) {
		otherFix := seedKnowledgeIndexFixture(t, ctx, "skip-other-tenant")
		client.Attempt(jobs.IndexKnowledgeItemJob{
			TenantID:            otherFix.tenantID,
			TenantUUID:          otherFix.tenantUUID,
			ItemID:              fix.item.ID,
			ItemUUID:            fix.item.UUID,
			ExpectedContentHash: fix.item.ContentHash,
		}).AssertSucceeded()
	})

	t.Run("inactive item returns nil", func(t *testing.T) {
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.item, db.Values{"is_active": false})
		}); err != nil {
			t.Fatalf("deactivate item: %v", err)
		}

		client.Attempt(jobs.IndexKnowledgeItemJob{
			TenantID:            fix.tenantID,
			TenantUUID:          fix.tenantUUID,
			ItemID:              fix.item.ID,
			ItemUUID:            fix.item.UUID,
			ExpectedContentHash: fix.item.ContentHash,
		}).AssertSucceeded()
	})

	if embedCalls.Load() != 0 {
		t.Fatalf("expected 0 Embed calls across skip checks, got %d", embedCalls.Load())
	}
}

func TestIndexKnowledgeItemJobAlwaysIncludeBeforeEmbeddingRequirements(t *testing.T) {
	client := newAIJobTestClient(t)
	ctx := client.Context()
	fix := seedKnowledgeIndexFixture(t, ctx, "always-include")

	var embedCalls atomic.Int32
	reg := llm.NewRegistry()
	if err := reg.Register(&stubKnowledgeEmbedDriver{
		driverName: models.AIProviderDriverOpenAICompatible,
		fn: func(_ context.Context, _ llm.EmbedRequest) (llm.EmbedResponse, error) {
			embedCalls.Add(1)
			return llm.EmbedResponse{}, errors.New("should not call embed for always_include")
		},
	}); err != nil {
		t.Fatalf("register embed driver: %v", err)
	}
	defer jobs.WithLLMRegistry(reg)()

	prevErr := "previous transient embedding error"
	newHash := services.ComputeKnowledgeContentHash(fix.item.Title, fix.item.Content, models.KnowledgeItemInjectionModeAlwaysInclude)

	// Seed a stale prior chunk, clear collection embedding_model_id, and set previous last_error.
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		if _, err := models.IndexKnowledgeChunk(txCtx, models.KnowledgeChunkIndexInput{
			TenantID:       fix.tenantID,
			ItemID:         fix.item.ID,
			ChunkIndex:     0,
			Content:        "stale chunk",
			Embedding:      makeBasisEmbeddingVector(0, 1.0),
			EmbeddingModel: "openai/text-embedding-3-small",
		}); err != nil {
			return err
		}

		if err := model.Update(txCtx, &fix.collection, db.Values{"embedding_model_id": nil}); err != nil {
			return err
		}

		return model.Update(txCtx, &fix.item, db.Values{
			"injection_mode": models.KnowledgeItemInjectionModeAlwaysInclude,
			"content_hash":   newHash,
			"index_status":   models.KnowledgeItemIndexStatusFailed,
			"last_error":     prevErr,
		})
	}); err != nil {
		t.Fatalf("prepare always_include item: %v", err)
	}

	client.Attempt(jobs.IndexKnowledgeItemJob{
		TenantID:            fix.tenantID,
		TenantUUID:          fix.tenantUUID,
		ItemID:              fix.item.ID,
		ItemUUID:            fix.item.UUID,
		ExpectedContentHash: newHash,
	}).AssertSucceeded()

	if embedCalls.Load() != 0 {
		t.Fatalf("expected 0 embedding calls (0 embedding tokens), got %d", embedCalls.Load())
	}

	if chunkCount := countKnowledgeChunksForTest(t, ctx, fix.tenantID, fix.item.ID); chunkCount != 0 {
		t.Fatalf("expected prior chunks to be deleted for always_include, got %d", chunkCount)
	}

	got := reloadKnowledgeItemForTest(t, ctx, fix.tenantID, fix.item.ID)
	if got.IndexStatus != models.KnowledgeItemIndexStatusReady {
		t.Fatalf("index_status = %q, want ready", got.IndexStatus)
	}
	if got.LastError != nil {
		t.Fatalf("last_error = %v, want nil", *got.LastError)
	}
}

func TestIndexKnowledgeItemJobMissingOrInvalidEmbeddingConfigMarksFailed(t *testing.T) {
	client := newAIJobTestClient(t)
	ctx := client.Context()

	var embedCalls atomic.Int32
	reg := llm.NewRegistry()
	if err := reg.Register(&stubKnowledgeEmbedDriver{
		driverName: models.AIProviderDriverOpenAICompatible,
		fn: func(_ context.Context, _ llm.EmbedRequest) (llm.EmbedResponse, error) {
			embedCalls.Add(1)
			return llm.EmbedResponse{}, nil
		},
	}); err != nil {
		t.Fatalf("register embed driver: %v", err)
	}
	defer jobs.WithLLMRegistry(reg)()

	cases := []struct {
		name  string
		setup func(ctx context.Context, fix *knowledgeIndexFixture) error
	}{
		{
			name: "missing collection embedding_model_id",
			setup: func(txCtx context.Context, fix *knowledgeIndexFixture) error {
				return model.Update(txCtx, &fix.collection, db.Values{"embedding_model_id": nil})
			},
		},
		{
			name: "inactive embedding model",
			setup: func(txCtx context.Context, fix *knowledgeIndexFixture) error {
				return model.Update(txCtx, &fix.embedModel, db.Values{"is_active": false})
			},
		},
		{
			name: "chat kind model assigned as embedding model",
			setup: func(txCtx context.Context, fix *knowledgeIndexFixture) error {
				chatModel := models.AIModel{
					TenantID:     fix.tenantID,
					AIProviderID: fix.provider.ID,
					Name:         "Chat Model",
					ModelSlug:    "openai/gpt-4o-mini",
					ModelKind:    models.AIModelKindChat,
					CreditTier:   models.AIModelCreditTier1x,
					IsActive:     true,
				}
				if err := model.Create(txCtx, &chatModel); err != nil {
					return err
				}
				return model.Update(txCtx, &fix.collection, db.Values{"embedding_model_id": chatModel.ID})
			},
		},
		{
			name: "inactive embedding provider",
			setup: func(txCtx context.Context, fix *knowledgeIndexFixture) error {
				return model.Update(txCtx, &fix.provider, db.Values{"is_active": false})
			},
		},
		{
			name: "corrupt encrypted provider key",
			setup: func(txCtx context.Context, fix *knowledgeIndexFixture) error {
				return model.Update(txCtx, &fix.provider, db.Values{"encrypted_api_key": "not-valid-ciphertext"})
			},
		},
	}

	for idx, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fix := seedKnowledgeIndexFixture(t, ctx, fmt.Sprintf("invalid-cfg-%d", idx))
			if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
				return tc.setup(txCtx, &fix)
			}); err != nil {
				t.Fatalf("setup %s: %v", tc.name, err)
			}

			res := client.Attempt(jobs.IndexKnowledgeItemJob{
				TenantID:            fix.tenantID,
				TenantUUID:          fix.tenantUUID,
				ItemID:              fix.item.ID,
				ItemUUID:            fix.item.UUID,
				ExpectedContentHash: fix.item.ContentHash,
			})
			res.AssertFailed()
			if res.Retryable {
				t.Fatalf("expected non-retryable queue.Fail for %s, got Retryable=true", tc.name)
			}

			got := reloadKnowledgeItemForTest(t, ctx, fix.tenantID, fix.item.ID)
			if got.IndexStatus != models.KnowledgeItemIndexStatusFailed {
				t.Fatalf("index_status = %q, want failed", got.IndexStatus)
			}
			if got.LastError == nil || strings.TrimSpace(*got.LastError) == "" {
				t.Fatalf("expected non-empty sanitized last_error for %s", tc.name)
			}
			if strings.Contains(*got.LastError, "not-valid-ciphertext") || strings.Contains(*got.LastError, "sk-or-v1") {
				t.Fatalf("last_error leaked sensitive value: %q", *got.LastError)
			}
		})
	}

	if embedCalls.Load() != 0 {
		t.Fatalf("expected 0 Embed calls on invalid embedding configs, got %d", embedCalls.Load())
	}
}

func TestIndexKnowledgeItemJobChunksEmbedsReplacesAndPreservesTSV(t *testing.T) {
	client := newAIJobTestClient(t)
	ctx := client.Context()
	fix := seedKnowledgeIndexFixture(t, ctx, "success-replace")

	// Seed an older chunk and a prior last_error that must both be cleared atomically.
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		if _, err := models.IndexKnowledgeChunk(txCtx, models.KnowledgeChunkIndexInput{
			TenantID:       fix.tenantID,
			ItemID:         fix.item.ID,
			ChunkIndex:     0,
			Content:        "old obsolete shipping text",
			Embedding:      makeBasisEmbeddingVector(9, 1.0),
			EmbeddingModel: "old/embed-model",
		}); err != nil {
			return err
		}
		return model.Update(txCtx, &fix.item, db.Values{
			"index_status": models.KnowledgeItemIndexStatusFailed,
			"last_error":   "old transient failure",
		})
	}); err != nil {
		t.Fatalf("seed prior chunk: %v", err)
	}

	expectedChunks := services.ChunkKnowledgeText(fix.item.Title, fix.item.Content)
	if len(expectedChunks) < 2 {
		t.Fatalf("expected multi-chunk fixture, got %d chunk(s)", len(expectedChunks))
	}

	var capturedReq llm.EmbedRequest
	var inTxDuringEmbed atomic.Bool
	reg := llm.NewRegistry()
	if err := reg.Register(&stubKnowledgeEmbedDriver{
		driverName: models.AIProviderDriverOpenAICompatible,
		fn: func(callCtx context.Context, req llm.EmbedRequest) (llm.EmbedResponse, error) {
			if db.InTransaction(callCtx) {
				inTxDuringEmbed.Store(true)
			}
			capturedReq = req

			vectors := make([][]float32, len(req.Inputs))
			for i := range req.Inputs {
				vectors[i] = makeBasisEmbeddingVector(i, 1.0)
			}
			return llm.EmbedResponse{
				Vectors: vectors,
				Usage:   llm.TokenUsage{PromptTokens: 42, TotalTokens: 42},
			}, nil
		},
	}); err != nil {
		t.Fatalf("register embed driver: %v", err)
	}
	defer jobs.WithLLMRegistry(reg)()

	client.Attempt(jobs.IndexKnowledgeItemJob{
		TenantID:            fix.tenantID,
		TenantUUID:          fix.tenantUUID,
		ItemID:              fix.item.ID,
		ItemUUID:            fix.item.UUID,
		ExpectedContentHash: fix.item.ContentHash,
	}).AssertSucceeded()

	if inTxDuringEmbed.Load() {
		t.Fatal("driver.Embed was called inside an open database transaction")
	}
	if capturedReq.APIKey != "sk-or-v1-knowledge-secret-key" {
		t.Fatalf("expected decrypted provider key in EmbedRequest, got %q", capturedReq.APIKey)
	}
	if capturedReq.BaseURL != fix.provider.BaseURL {
		t.Fatalf("BaseURL = %q, want %q", capturedReq.BaseURL, fix.provider.BaseURL)
	}
	if capturedReq.ExtraHeaders["X-Provider-Scope"] != "knowledge" {
		t.Fatalf("unexpected ExtraHeaders: %+v", capturedReq.ExtraHeaders)
	}
	if capturedReq.Model != fix.embedModel.ModelSlug {
		t.Fatalf("Model = %q, want %q", capturedReq.Model, fix.embedModel.ModelSlug)
	}
	if capturedReq.ExpectedDimensions != models.KnowledgeChunkEmbeddingDimensions {
		t.Fatalf("ExpectedDimensions = %d, want %d", capturedReq.ExpectedDimensions, models.KnowledgeChunkEmbeddingDimensions)
	}
	if !reflect.DeepEqual(capturedReq.Inputs, expectedChunks) {
		t.Fatalf("Embed Inputs mismatch: got %d chunks, want %d", len(capturedReq.Inputs), len(expectedChunks))
	}

	got := reloadKnowledgeItemForTest(t, ctx, fix.tenantID, fix.item.ID)
	if got.IndexStatus != models.KnowledgeItemIndexStatusReady {
		t.Fatalf("index_status = %q, want ready", got.IndexStatus)
	}
	if got.LastError != nil {
		t.Fatalf("last_error = %v, want nil", *got.LastError)
	}

	type chunkCheckRow struct {
		ChunkIndex     int    `db:"chunk_index"`
		Content        string `db:"content"`
		EmbeddingModel string `db:"embedding_model"`
		VectorDims     int    `db:"vector_dims"`
		TSVMatches     bool   `db:"tsv_matches"`
	}

	var rows []chunkCheckRow
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		rows, err = db.Select[chunkCheckRow](txCtx, `
			SELECT
				chunk_index,
				content,
				embedding_model,
				vector_dims(embedding) AS vector_dims,
				(tsv @@ plainto_tsquery('spanish', 'envíos internacionales')) AS tsv_matches
			FROM knowledge_chunks
			WHERE tenant_id = ?
			  AND item_id = ?
			ORDER BY chunk_index ASC
		`, fix.tenantID, fix.item.ID)
		return err
	}); err != nil {
		t.Fatalf("query indexed chunks: %v", err)
	}

	if len(rows) != len(expectedChunks) {
		t.Fatalf("chunk count = %d, want %d", len(rows), len(expectedChunks))
	}
	for i, row := range rows {
		if row.ChunkIndex != i {
			t.Fatalf("row[%d].ChunkIndex = %d, want %d", i, row.ChunkIndex, i)
		}
		if row.Content != expectedChunks[i] {
			t.Fatalf("row[%d].Content mismatch", i)
		}
		if row.EmbeddingModel != fix.embedModel.ModelSlug {
			t.Fatalf("row[%d].EmbeddingModel = %q, want %q", i, row.EmbeddingModel, fix.embedModel.ModelSlug)
		}
		if row.VectorDims != models.KnowledgeChunkEmbeddingDimensions {
			t.Fatalf("row[%d].VectorDims = %d, want %d", i, row.VectorDims, models.KnowledgeChunkEmbeddingDimensions)
		}
		if !row.TSVMatches {
			t.Fatalf("row[%d].TSVMatches = false, expected generated spanish tsvector to match", i)
		}
	}
}

func TestIndexKnowledgeItemJobDiscardsStaleEditInSecondTx(t *testing.T) {
	client := newAIJobTestClient(t)
	ctx := client.Context()
	fix := seedKnowledgeIndexFixture(t, ctx, "stale-tx2")

	// Seed an initial chunk from an earlier version.
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		_, err := models.IndexKnowledgeChunk(txCtx, models.KnowledgeChunkIndexInput{
			TenantID:       fix.tenantID,
			ItemID:         fix.item.ID,
			ChunkIndex:     0,
			Content:        "preserved prior chunk",
			Embedding:      makeBasisEmbeddingVector(4, 1.0),
			EmbeddingModel: fix.embedModel.ModelSlug,
		})
		return err
	}); err != nil {
		t.Fatalf("seed prior chunk: %v", err)
	}

	newTitle := "Política Actualizada"
	newContent := "Contenido nuevo editado concurrentemente mientras corría embeddings."
	newHash := services.ComputeKnowledgeContentHash(newTitle, newContent, models.KnowledgeItemInjectionModeOnDemand)

	reg := llm.NewRegistry()
	if err := reg.Register(&stubKnowledgeEmbedDriver{
		driverName: models.AIProviderDriverOpenAICompatible,
		fn: func(callCtx context.Context, req llm.EmbedRequest) (llm.EmbedResponse, error) {
			// Simulate concurrent content update while HTTP embeddings call is in flight.
			if err := (services.TenantContext{}).WithTenantOnlyTx(callCtx, fix.tenantID, func(txCtx context.Context) error {
				return model.Update(txCtx, &fix.item, db.Values{
					"title":        newTitle,
					"content":      newContent,
					"content_hash": newHash,
					"index_status": models.KnowledgeItemIndexStatusPending,
				})
			}); err != nil {
				return llm.EmbedResponse{}, err
			}

			vectors := make([][]float32, len(req.Inputs))
			for i := range req.Inputs {
				vectors[i] = makeBasisEmbeddingVector(i, 1.0)
			}
			return llm.EmbedResponse{Vectors: vectors}, nil
		},
	}); err != nil {
		t.Fatalf("register embed driver: %v", err)
	}
	defer jobs.WithLLMRegistry(reg)()

	client.Attempt(jobs.IndexKnowledgeItemJob{
		TenantID:            fix.tenantID,
		TenantUUID:          fix.tenantUUID,
		ItemID:              fix.item.ID,
		ItemUUID:            fix.item.UUID,
		ExpectedContentHash: fix.item.ContentHash,
	}).AssertSucceeded()

	got := reloadKnowledgeItemForTest(t, ctx, fix.tenantID, fix.item.ID)
	if got.ContentHash != newHash {
		t.Fatalf("content_hash = %q, want %q", got.ContentHash, newHash)
	}
	if got.IndexStatus != models.KnowledgeItemIndexStatusPending {
		t.Fatalf("stale job overwrote index_status: got %q, want pending", got.IndexStatus)
	}

	if chunkCount := countKnowledgeChunksForTest(t, ctx, fix.tenantID, fix.item.ID); chunkCount != 1 {
		t.Fatalf("stale job modified chunks: got %d chunks, want 1 preserved chunk", chunkCount)
	}
}

func TestIndexKnowledgeItemJobEmbeddingAndVectorFailuresRetryableAndStaleSafe(t *testing.T) {
	client := newAIJobTestClient(t)
	ctx := client.Context()

	t.Run("sanitized retryable error on provider failure", func(t *testing.T) {
		fix := seedKnowledgeIndexFixture(t, ctx, "embed-err")

		reg := llm.NewRegistry()
		if err := reg.Register(&stubKnowledgeEmbedDriver{
			driverName: models.AIProviderDriverOpenAICompatible,
			fn: func(_ context.Context, _ llm.EmbedRequest) (llm.EmbedResponse, error) {
				return llm.EmbedResponse{}, fmt.Errorf("upstream failed Authorization: Bearer sk-or-v1-leaked999 tenant_id=%d: %w", fix.tenantID, llm.ErrProviderRateLimited)
			},
		}); err != nil {
			t.Fatalf("register embed driver: %v", err)
		}
		defer jobs.WithLLMRegistry(reg)()

		res := client.Attempt(jobs.IndexKnowledgeItemJob{
			TenantID:            fix.tenantID,
			TenantUUID:          fix.tenantUUID,
			ItemID:              fix.item.ID,
			ItemUUID:            fix.item.UUID,
			ExpectedContentHash: fix.item.ContentHash,
		})
		res.AssertFailed()
		if !res.Retryable {
			t.Fatal("expected embedding provider failure to be retryable")
		}
		if res.Err == nil || strings.Contains(res.Err.Error(), "sk-or-v1-leaked999") || strings.Contains(res.Err.Error(), fmt.Sprintf("tenant_id=%d", fix.tenantID)) {
			t.Fatalf("returned error leaked sensitive info: %v", res.Err)
		}

		got := reloadKnowledgeItemForTest(t, ctx, fix.tenantID, fix.item.ID)
		if got.IndexStatus != models.KnowledgeItemIndexStatusFailed {
			t.Fatalf("index_status = %q, want failed", got.IndexStatus)
		}
		if got.LastError == nil || strings.TrimSpace(*got.LastError) == "" {
			t.Fatal("expected sanitized last_error to be persisted")
		}
		if strings.Contains(*got.LastError, "sk-or-v1-leaked999") || strings.Contains(*got.LastError, fmt.Sprintf("tenant_id=%d", fix.tenantID)) {
			t.Fatalf("last_error leaked sensitive info: %q", *got.LastError)
		}
	})

	vectorCases := []struct {
		name string
		fn   func(req llm.EmbedRequest) llm.EmbedResponse
	}{
		{
			name: "vector count mismatch",
			fn: func(req llm.EmbedRequest) llm.EmbedResponse {
				return llm.EmbedResponse{Vectors: [][]float32{}}
			},
		},
		{
			name: "wrong vector dimensions",
			fn: func(req llm.EmbedRequest) llm.EmbedResponse {
				vecs := make([][]float32, len(req.Inputs))
				for i := range vecs {
					vecs[i] = []float32{0.1, 0.2, 0.3}
				}
				return llm.EmbedResponse{Vectors: vecs}
			},
		},
		{
			name: "non-finite NaN component",
			fn: func(req llm.EmbedRequest) llm.EmbedResponse {
				vecs := make([][]float32, len(req.Inputs))
				for i := range vecs {
					v := makeBasisEmbeddingVector(0, 1.0)
					v[1] = float32(math.NaN())
					vecs[i] = v
				}
				return llm.EmbedResponse{Vectors: vecs}
			},
		},
		{
			name: "zero-norm vector",
			fn: func(req llm.EmbedRequest) llm.EmbedResponse {
				vecs := make([][]float32, len(req.Inputs))
				for i := range vecs {
					vecs[i] = make([]float32, models.KnowledgeChunkEmbeddingDimensions)
				}
				return llm.EmbedResponse{Vectors: vecs}
			},
		},
	}

	for idx, tc := range vectorCases {
		t.Run(tc.name, func(t *testing.T) {
			fix := seedKnowledgeIndexFixture(t, ctx, fmt.Sprintf("vec-fail-%d", idx))

			reg := llm.NewRegistry()
			if err := reg.Register(&stubKnowledgeEmbedDriver{
				driverName: models.AIProviderDriverOpenAICompatible,
				fn: func(_ context.Context, req llm.EmbedRequest) (llm.EmbedResponse, error) {
					return tc.fn(req), nil
				},
			}); err != nil {
				t.Fatalf("register embed driver: %v", err)
			}
			defer jobs.WithLLMRegistry(reg)()

			res := client.Attempt(jobs.IndexKnowledgeItemJob{
				TenantID:            fix.tenantID,
				TenantUUID:          fix.tenantUUID,
				ItemID:              fix.item.ID,
				ItemUUID:            fix.item.UUID,
				ExpectedContentHash: fix.item.ContentHash,
			})
			res.AssertFailed()
			if !res.Retryable {
				t.Fatalf("expected vector validation failure (%s) to be retryable", tc.name)
			}

			got := reloadKnowledgeItemForTest(t, ctx, fix.tenantID, fix.item.ID)
			if got.IndexStatus != models.KnowledgeItemIndexStatusFailed {
				t.Fatalf("index_status = %q, want failed", got.IndexStatus)
			}
			if got.LastError == nil || strings.TrimSpace(*got.LastError) == "" {
				t.Fatalf("expected sanitized last_error for %s", tc.name)
			}
		})
	}

	t.Run("stale failure does not overwrite newer edit with failed status", func(t *testing.T) {
		fix := seedKnowledgeIndexFixture(t, ctx, "stale-failure")
		newHash := services.ComputeKnowledgeContentHash("Edited", "Edited content", models.KnowledgeItemInjectionModeOnDemand)

		reg := llm.NewRegistry()
		if err := reg.Register(&stubKnowledgeEmbedDriver{
			driverName: models.AIProviderDriverOpenAICompatible,
			fn: func(callCtx context.Context, _ llm.EmbedRequest) (llm.EmbedResponse, error) {
				if err := (services.TenantContext{}).WithTenantOnlyTx(callCtx, fix.tenantID, func(txCtx context.Context) error {
					return model.Update(txCtx, &fix.item, db.Values{
						"title":        "Edited",
						"content":      "Edited content",
						"content_hash": newHash,
						"index_status": models.KnowledgeItemIndexStatusPending,
						"last_error":   nil,
					})
				}); err != nil {
					return llm.EmbedResponse{}, err
				}
				return llm.EmbedResponse{}, llm.ErrProviderUpstream
			},
		}); err != nil {
			t.Fatalf("register embed driver: %v", err)
		}
		defer jobs.WithLLMRegistry(reg)()

		client.Attempt(jobs.IndexKnowledgeItemJob{
			TenantID:            fix.tenantID,
			TenantUUID:          fix.tenantUUID,
			ItemID:              fix.item.ID,
			ItemUUID:            fix.item.UUID,
			ExpectedContentHash: fix.item.ContentHash,
		}).AssertSucceeded()

		got := reloadKnowledgeItemForTest(t, ctx, fix.tenantID, fix.item.ID)
		if got.ContentHash != newHash {
			t.Fatalf("content_hash = %q, want %q", got.ContentHash, newHash)
		}
		if got.IndexStatus != models.KnowledgeItemIndexStatusPending {
			t.Fatalf("stale failure overwrote index_status: got %q, want pending", got.IndexStatus)
		}
		if got.LastError != nil {
			t.Fatalf("stale failure overwrote last_error: got %q, want nil", *got.LastError)
		}
	})
}
