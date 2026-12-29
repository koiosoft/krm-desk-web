package feature_test

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queuetest"

	"app/database/seeders"
	"app/jobs"
	"app/models"
	"app/services"
	"app/tests"
)

func TestSeedKoiosoftKnowledgeFailsWhenPrerequisitesMissingOrEnvInvalid(t *testing.T) {
	t.Run("missing koiosoft tenant", func(t *testing.T) {
		client := tests.New(t, laraveltest.Env(map[string]string{
			"APP_KEY": testAIAppKey1,
		}))
		ctx := client.Context()
		queued := queuetest.New(client)

		err := seeders.SeedKoiosoftKnowledge(ctx)
		if err == nil {
			t.Fatal("expected error when koiosoft tenant is missing")
		}
		if !strings.Contains(err.Error(), "tenant koiosoft not found") {
			t.Fatalf("expected missing tenant error, got %v", err)
		}

		queued.AssertNothingPushed()
		assertForceRLSEnabledOnTables(t, ctx, []string{"tenants"})
	})

	t.Run("tenant lookup sql error propagates without 25P02 masking", func(t *testing.T) {
		client := tests.New(t, laraveltest.Env(map[string]string{
			"APP_KEY": testAIAppKey1,
		}))
		ctx := client.Context()
		queued := queuetest.New(client)

		if _, err := db.Exec(ctx, "ALTER TABLE tenants RENAME COLUMN slug TO slug_broken"); err != nil {
			t.Fatalf("rename tenants.slug to induce SQL error: %v", err)
		}

		err := seeders.SeedKoiosoftKnowledge(ctx)
		if err == nil {
			t.Fatal("expected error when tenant lookup query fails")
		}
		if !strings.Contains(err.Error(), "koiosoft ai seeder: lookup koiosoft tenant:") {
			t.Fatalf("expected lookup error prefix, got %v", err)
		}
		if !strings.Contains(err.Error(), "SQLSTATE 42703") || !strings.Contains(err.Error(), "slug") {
			t.Fatalf("expected wrapped SQLSTATE 42703 undefined-column cause, got %v", err)
		}
		if strings.Contains(err.Error(), "25P02") || strings.Contains(err.Error(), "restore tenants force rls") {
			t.Fatalf("expected underlying SQL error instead of 25P02 restore masking, got %v", err)
		}

		queued.AssertNothingPushed()
		assertForceRLSEnabledOnTables(t, ctx, []string{"tenants"})
	})

	t.Run("missing koiosoft ai profile", func(t *testing.T) {
		client := tests.New(t, laraveltest.Env(map[string]string{
			"APP_KEY": testAIAppKey1,
		}))
		ctx := client.Context()
		queued := queuetest.New(client)

		seedKoiosoftTenantForAITest(t, ctx)

		err := seeders.SeedKoiosoftKnowledge(ctx)
		if err == nil {
			t.Fatal("expected error when koiosoft ai profile is missing")
		}
		if !strings.Contains(err.Error(), "run koiosoft-ai seeder first") {
			t.Fatalf("expected missing ai profile error, got %v", err)
		}

		queued.AssertNothingPushed()
		client.AssertDatabaseCount("knowledge_collections", 0)
		client.AssertDatabaseCount("knowledge_items", 0)
		client.AssertDatabaseCount("ai_profile_knowledge_collections", 0)
	})

	t.Run("invalid AI_EMBEDDING_MODEL_SLUG control chars", func(t *testing.T) {
		client := tests.New(t, laraveltest.Env(map[string]string{
			"APP_KEY": testAIAppKey1,
		}))
		ctx := client.Context()
		queued := queuetest.New(client)

		seedKoiosoftWithAIForKnowledgeTest(t, ctx)
		t.Setenv("AI_EMBEDDING_MODEL_SLUG", "openai/text-embedding-3-small\nevil")

		err := seeders.SeedKoiosoftKnowledge(ctx)
		if err == nil {
			t.Fatal("expected error for invalid AI_EMBEDDING_MODEL_SLUG")
		}
		if !strings.Contains(err.Error(), "AI_EMBEDDING_MODEL_SLUG contains invalid characters") {
			t.Fatalf("unexpected error: %v", err)
		}

		queued.AssertNothingPushed()
		client.AssertDatabaseCount("knowledge_collections", 0)
		client.AssertDatabaseCount("knowledge_items", 0)
	})
}

func TestSeedKoiosoftKnowledgeIsIdempotentAndDispatchesPostCommitOnlyWhenNeeded(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY": testAIAppKey1,
	}))
	frozenNow := time.Date(2026, time.December, 27, 18, 30, 0, 0, time.UTC)
	client.TravelTo(frozenNow)

	ctx := client.Context()
	queued := queuetest.New(client)
	tenantID := seedKoiosoftWithAIForKnowledgeTest(t, ctx)

	tenant, err := db.SelectOne[models.Tenant](ctx, "SELECT * FROM tenants WHERE id = ?", tenantID)
	if err != nil {
		t.Fatalf("query tenant: %v", err)
	}
	profileBefore, err := db.SelectOne[models.AIProfile](ctx, "SELECT * FROM ai_profiles WHERE tenant_id = ? AND name = ?", tenantID, "KOIOSOFT Sofía")
	if err != nil {
		t.Fatalf("query ai_profile before knowledge seed: %v", err)
	}

	// Ensure unset/whitespace AI_EMBEDDING_MODEL_SLUG resolves to default openai/text-embedding-3-small.
	t.Setenv("AI_EMBEDDING_MODEL_SLUG", "  ")

	if err := seeders.SeedKoiosoftKnowledge(ctx); err != nil {
		t.Fatalf("first SeedKoiosoftKnowledge failed: %v", err)
	}

	// 2 chat models from koiosoft-ai + 1 embedding model.
	client.AssertDatabaseCount("ai_models", 3)
	client.AssertDatabaseCount("knowledge_collections", 1)
	client.AssertDatabaseCount("ai_profile_knowledge_collections", 1)
	client.AssertDatabaseCount("knowledge_items", 6)

	embedModel, err := db.SelectOne[models.AIModel](ctx, `
		SELECT * FROM ai_models
		WHERE tenant_id = ? AND model_slug = ? AND model_kind = ?
	`, tenantID, "openai/text-embedding-3-small", models.AIModelKindEmbedding)
	if err != nil {
		t.Fatalf("query seeded embedding model: %v", err)
	}
	if embedModel.EmbeddingDimensions == nil || *embedModel.EmbeddingDimensions != 1536 {
		t.Fatalf("expected embedding_dimensions=1536, got %v", embedModel.EmbeddingDimensions)
	}
	if embedModel.CreditTier != models.AIModelCreditTier1x || embedModel.TimeoutMS == nil || *embedModel.TimeoutMS != 8000 || !embedModel.IsActive {
		t.Fatalf("unexpected embedding model config: %+v", embedModel)
	}

	col, err := db.SelectOne[models.KnowledgeCollection](ctx, `
		SELECT * FROM knowledge_collections WHERE tenant_id = ? AND slug = ?
	`, tenantID, "koiosoft-business-snippets")
	if err != nil {
		t.Fatalf("query seeded collection: %v", err)
	}
	if col.Kind != models.KnowledgeCollectionKindBusinessSnippets ||
		col.Visibility != models.KnowledgeCollectionVisibilityAIOnly ||
		col.EmbeddingModelID == nil || *col.EmbeddingModelID != embedModel.ID ||
		!col.IsActive {
		t.Fatalf("unexpected seeded collection: %+v", col)
	}

	link, err := db.SelectOne[models.AIProfileKnowledgeCollection](ctx, `
		SELECT * FROM ai_profile_knowledge_collections
		WHERE tenant_id = ? AND ai_profile_id = ? AND collection_id = ?
	`, tenantID, profileBefore.ID, col.ID)
	if err != nil {
		t.Fatalf("query profile collection link: %v", err)
	}
	if link.MaxChunks != 4 || link.Priority != 100 {
		t.Fatalf("unexpected profile collection link: %+v", link)
	}

	// Verify company facts stay completely separate from system_prompt, guardrails, and jev_rules.
	profileAfter, err := db.SelectOne[models.AIProfile](ctx, "SELECT * FROM ai_profiles WHERE id = ?", profileBefore.ID)
	if err != nil {
		t.Fatalf("re-query ai_profile: %v", err)
	}
	if profileAfter.SystemPrompt != profileBefore.SystemPrompt {
		t.Fatalf("expected system_prompt untouched")
	}
	if (profileAfter.JEVRules == nil) != (profileBefore.JEVRules == nil) ||
		(profileAfter.JEVRules != nil && *profileAfter.JEVRules != *profileBefore.JEVRules) {
		t.Fatalf("expected jev_rules untouched")
	}
	guardrailsBefore, _ := json.Marshal(profileBefore.Guardrails.V)
	guardrailsAfter, _ := json.Marshal(profileAfter.Guardrails.V)
	if string(guardrailsBefore) != string(guardrailsAfter) {
		t.Fatalf("expected guardrails untouched: before=%s after=%s", guardrailsBefore, guardrailsAfter)
	}

	items, err := db.Select[models.KnowledgeItem](ctx, `
		SELECT * FROM knowledge_items
		WHERE tenant_id = ? AND collection_id = ?
		ORDER BY priority ASC, id ASC
	`, tenantID, col.ID)
	if err != nil {
		t.Fatalf("query seeded items: %v", err)
	}
	if len(items) != 6 {
		t.Fatalf("expected 6 seeded items, got %d", len(items))
	}

	var alwaysCount, onDemandCount int
	onDemandByID := make(map[int64]models.KnowledgeItem)
	for _, item := range items {
		expectedHash := services.ComputeKnowledgeContentHash(item.Title, item.Content, item.InjectionMode)
		if item.ContentHash != expectedHash {
			t.Fatalf("item %q hash mismatch: got %q, want %q", item.Slug, item.ContentHash, expectedHash)
		}
		if !item.IsActive || item.LastError != nil {
			t.Fatalf("expected active item without error for %q, got active=%t err=%v", item.Slug, item.IsActive, item.LastError)
		}
		switch item.InjectionMode {
		case models.KnowledgeItemInjectionModeAlwaysInclude:
			alwaysCount++
			if item.IndexStatus != models.KnowledgeItemIndexStatusReady {
				t.Fatalf("expected always_include item %q to be ready, got %q", item.Slug, item.IndexStatus)
			}
		case models.KnowledgeItemInjectionModeOnDemand:
			onDemandCount++
			onDemandByID[item.ID] = item
			if item.IndexStatus != models.KnowledgeItemIndexStatusPending {
				t.Fatalf("expected new on_demand item %q to be pending, got %q", item.Slug, item.IndexStatus)
			}
		default:
			t.Fatalf("unexpected injection_mode %q on %q", item.InjectionMode, item.Slug)
		}
	}
	if alwaysCount != 2 || onDemandCount != 4 {
		t.Fatalf("expected 2 always_include and 4 on_demand items, got always=%d on_demand=%d", alwaysCount, onDemandCount)
	}

	// Only the 4 on_demand items should be queued post-commit.
	queued.AssertPushedTimes[jobs.IndexKnowledgeItemJob](4)
	for id, item := range onDemandByID {
		expectedItem := item
		queued.AssertPushed(func(j queuetest.Job[jobs.IndexKnowledgeItemJob]) bool {
			return j.Job.TenantID == tenant.ID &&
				j.Job.TenantUUID == tenant.UUID &&
				j.Job.ItemID == id &&
				j.Job.ItemUUID == expectedItem.UUID &&
				j.Job.ExpectedContentHash == expectedItem.ContentHash
		})
	}

	// Mark the 4 on_demand items ready (simulating worker completion), advance clock, and re-run.
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		_, err := db.Exec(txCtx, `
			UPDATE knowledge_items
			SET index_status = ?, updated_at = ?
			WHERE tenant_id = ? AND collection_id = ? AND injection_mode = ?
		`, models.KnowledgeItemIndexStatusReady, frozenNow, tenantID, col.ID, models.KnowledgeItemInjectionModeOnDemand)
		return err
	}); err != nil {
		t.Fatalf("mark on_demand items ready: %v", err)
	}

	client.TravelTo(frozenNow.Add(10 * time.Minute))
	if err := seeders.SeedKoiosoftKnowledge(ctx); err != nil {
		t.Fatalf("second SeedKoiosoftKnowledge failed: %v", err)
	}

	// Counts unchanged and zero additional jobs queued when all on_demand items are ready with matching hash.
	client.AssertDatabaseCount("ai_models", 3)
	client.AssertDatabaseCount("knowledge_collections", 1)
	client.AssertDatabaseCount("ai_profile_knowledge_collections", 1)
	client.AssertDatabaseCount("knowledge_items", 6)
	queued.AssertPushedTimes[jobs.IndexKnowledgeItemJob](4)

	// Verify UUIDs are preserved across re-runs.
	colAfter, err := db.SelectOne[models.KnowledgeCollection](ctx, "SELECT * FROM knowledge_collections WHERE id = ?", col.ID)
	if err != nil || colAfter.UUID != col.UUID {
		t.Fatalf("expected collection UUID %q preserved, got %+v (%v)", col.UUID, colAfter, err)
	}

	// Simulate one failed on_demand item and one stale content_hash item; re-running queues only those 2.
	var failedItem, staleItem models.KnowledgeItem
	for _, item := range onDemandByID {
		if failedItem.ID == 0 {
			failedItem = item
			continue
		}
		staleItem = item
		break
	}
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, `
			UPDATE knowledge_items
			SET index_status = ?, last_error = 'provider timeout'
			WHERE tenant_id = ? AND id = ?
		`, models.KnowledgeItemIndexStatusFailed, tenantID, failedItem.ID); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, `
			UPDATE knowledge_items
			SET content_hash = 'outdated-hash'
			WHERE tenant_id = ? AND id = ?
		`, tenantID, staleItem.ID); err != nil {
			return err
		}
		return nil
	}); err != nil {
		t.Fatalf("prepare failed/stale items: %v", err)
	}

	if err := seeders.SeedKoiosoftKnowledge(ctx); err != nil {
		t.Fatalf("third SeedKoiosoftKnowledge failed: %v", err)
	}

	queued.AssertPushedTimes[jobs.IndexKnowledgeItemJob](6)

	failedAfter, err := db.SelectOne[models.KnowledgeItem](ctx, "SELECT * FROM knowledge_items WHERE id = ?", failedItem.ID)
	if err != nil {
		t.Fatalf("query recovered failed item: %v", err)
	}
	if failedAfter.IndexStatus != models.KnowledgeItemIndexStatusPending || failedAfter.LastError != nil {
		t.Fatalf("expected failed item reset to pending with nil last_error, got status=%q err=%v", failedAfter.IndexStatus, failedAfter.LastError)
	}

	staleAfter, err := db.SelectOne[models.KnowledgeItem](ctx, "SELECT * FROM knowledge_items WHERE id = ?", staleItem.ID)
	if err != nil {
		t.Fatalf("query refreshed stale item: %v", err)
	}
	if staleAfter.IndexStatus != models.KnowledgeItemIndexStatusPending || staleAfter.ContentHash != staleItem.ContentHash {
		t.Fatalf("expected stale item pending with canonical hash %q, got status=%q hash=%q", staleItem.ContentHash, staleAfter.IndexStatus, staleAfter.ContentHash)
	}

	assertForceRLSEnabledOnTables(t, ctx, []string{
		"tenants",
		"ai_models",
		"knowledge_collections",
		"knowledge_items",
		"ai_profile_knowledge_collections",
	})
}

func TestSeedKoiosoftKnowledgeSupportsCustomEmbeddingSlugAndRejectsUnprivilegedRole(t *testing.T) {
	registered := false
	for _, s := range seeders.All {
		if s.Name == "koiosoft-knowledge" {
			registered = true
			break
		}
	}
	if !registered {
		t.Fatal("expected koiosoft-knowledge seeder to be registered in seeders.All")
	}

	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY": testAIAppKey1,
	}))
	ctx := client.Context()
	queued := queuetest.New(client)
	tenantID := seedKoiosoftWithAIForKnowledgeTest(t, ctx)

	t.Setenv("AI_EMBEDDING_MODEL_SLUG", "vendor/custom-embed-1536")
	if err := seeders.SeedKoiosoftKnowledge(ctx); err != nil {
		t.Fatalf("SeedKoiosoftKnowledge with custom slug failed: %v", err)
	}

	embedModel, err := db.SelectOne[models.AIModel](ctx, `
		SELECT * FROM ai_models WHERE tenant_id = ? AND model_slug = ?
	`, tenantID, "vendor/custom-embed-1536")
	if err != nil {
		t.Fatalf("query custom embedding model: %v", err)
	}
	if embedModel.ModelKind != models.AIModelKindEmbedding || embedModel.EmbeddingDimensions == nil || *embedModel.EmbeddingDimensions != 1536 {
		t.Fatalf("unexpected custom embedding model: %+v", embedModel)
	}

	col, err := db.SelectOne[models.KnowledgeCollection](ctx, `
		SELECT * FROM knowledge_collections WHERE tenant_id = ? AND slug = ?
	`, tenantID, "koiosoft-business-snippets")
	if err != nil {
		t.Fatalf("query collection: %v", err)
	}
	if col.EmbeddingModelID == nil || *col.EmbeddingModelID != embedModel.ID {
		t.Fatalf("expected collection linked to custom embedding model %d, got %v", embedModel.ID, col.EmbeddingModelID)
	}
	queued.AssertPushedTimes[jobs.IndexKnowledgeItemJob](4)

	// Re-running inside an outer transaction while on_demand items are still pending
	// succeeds and defers dispatch until the outer transaction commits.
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if err := seeders.SeedKoiosoftKnowledge(txCtx); err != nil {
			return err
		}
		queued.AssertPushedTimes[jobs.IndexKnowledgeItemJob](4)
		return nil
	}); err != nil {
		t.Fatalf("expected SeedKoiosoftKnowledge inside outer tx to succeed, got %v", err)
	}
	queued.AssertPushedTimes[jobs.IndexKnowledgeItemJob](8)

	// Unprivileged krm_app must not be able to run SeedKoiosoftKnowledge.
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SET LOCAL ROLE krm_app"); err != nil {
			t.Fatalf("set local role krm_app: %v", err)
		}

		if err := seeders.SeedKoiosoftKnowledge(txCtx); err == nil {
			t.Fatal("expected SeedKoiosoftKnowledge to fail under unprivileged krm_app role")
		}
		return nil
	}); err != nil {
		t.Fatalf("transaction failed: %v", err)
	}
}

func TestSeedKoiosoftKnowledgeOuterTransactionAfterCommitContract(t *testing.T) {
	t.Run("defers dispatch until outer transaction commits and stays idempotent when ready", func(t *testing.T) {
		client := tests.New(t, laraveltest.Env(map[string]string{
			"APP_KEY": testAIAppKey1,
		}))
		ctx := client.Context()
		queued := queuetest.New(client)
		tenantID := seedKoiosoftWithAIForKnowledgeTest(t, ctx)
		t.Setenv("AI_EMBEDDING_MODEL_SLUG", "")

		if err := db.Transaction(ctx, func(txCtx context.Context) error {
			if err := seeders.SeedKoiosoftKnowledge(txCtx); err != nil {
				return err
			}
			// Outer transaction is still uncommitted, so AfterCommit must not fire yet.
			queued.AssertNothingPushed()
			return nil
		}); err != nil {
			t.Fatalf("SeedKoiosoftKnowledge inside committed outer tx failed: %v", err)
		}

		queued.AssertPushedTimes[jobs.IndexKnowledgeItemJob](4)
		client.AssertDatabaseCount("knowledge_collections", 1)
		client.AssertDatabaseCount("knowledge_items", 6)

		// Mark on_demand items ready, then re-run inside an outer transaction: 0 additional jobs.
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
			_, err := db.Exec(txCtx, `
				UPDATE knowledge_items
				SET index_status = ?
				WHERE tenant_id = ? AND injection_mode = ?
			`, models.KnowledgeItemIndexStatusReady, tenantID, models.KnowledgeItemInjectionModeOnDemand)
			return err
		}); err != nil {
			t.Fatalf("mark on_demand items ready: %v", err)
		}

		if err := db.Transaction(ctx, func(txCtx context.Context) error {
			return seeders.SeedKoiosoftKnowledge(txCtx)
		}); err != nil {
			t.Fatalf("second SeedKoiosoftKnowledge inside outer tx failed: %v", err)
		}

		queued.AssertPushedTimes[jobs.IndexKnowledgeItemJob](4)
		assertForceRLSEnabledOnTables(t, ctx, []string{
			"tenants",
			"ai_models",
			"knowledge_collections",
			"knowledge_items",
			"ai_profile_knowledge_collections",
		})
	})

	t.Run("discards deferred jobs when outer transaction rolls back", func(t *testing.T) {
		client := tests.New(t, laraveltest.Env(map[string]string{
			"APP_KEY": testAIAppKey1,
		}))
		ctx := client.Context()
		queued := queuetest.New(client)
		seedKoiosoftWithAIForKnowledgeTest(t, ctx)
		t.Setenv("AI_EMBEDDING_MODEL_SLUG", "")

		rollbackErr := errors.New("rollback outer seeder tx")
		err := db.Transaction(ctx, func(txCtx context.Context) error {
			if err := seeders.SeedKoiosoftKnowledge(txCtx); err != nil {
				return err
			}
			queued.AssertNothingPushed()
			return rollbackErr
		})
		if !errors.Is(err, rollbackErr) {
			t.Fatalf("expected rollback sentinel error %v, got %v", rollbackErr, err)
		}

		queued.AssertNothingPushed()
		client.AssertDatabaseCount("knowledge_collections", 0)
		client.AssertDatabaseCount("knowledge_items", 0)
	})
}

func seedKoiosoftWithAIForKnowledgeTest(t *testing.T, ctx context.Context) int64 {
	t.Helper()

	tenantID := seedKoiosoftTenantForAITest(t, ctx)
	setValidKoiosoftAIEnv(t, "sk-test-koiosoft-knowledge")
	if err := seeders.SeedKoiosoftAI(ctx); err != nil {
		t.Fatalf("seed koiosoft-ai: %v", err)
	}

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(tenantID, 10)); err != nil {
			return err
		}
		return nil
	}); err != nil {
		t.Fatalf("verify tenant tx: %v", err)
	}

	return tenantID
}
