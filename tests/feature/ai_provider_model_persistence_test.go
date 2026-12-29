package feature_test

import (
	"context"
	"fmt"
	"testing"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
	"app/tests"
)

func insertAIModelTestTenant(t *testing.T, ctx context.Context, slug string) int64 {
	t.Helper()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	tenantID, err := db.SelectOne[int64](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id
	`, "AI Model Tenant "+slug, slug)
	if err != nil {
		t.Fatalf("insert tenant %s: %v", slug, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	return tenantID
}

func TestAIProviderAndAIModelPersistenceAndTenantScopedRelationships(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	tenantOneID := insertAIModelTestTenant(t, ctx, "ai-models-t1")
	tenantTwoID := insertAIModelTestTenant(t, ctx, "ai-models-t2")

	var providerOneID int64
	var visionModelID int64

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenantOneID)); err != nil {
			return err
		}

		sealedKey, err := crypt.EncryptString(txCtx, "sk-test-provider-key")
		if err != nil {
			return fmt.Errorf("encrypt api key: %w", err)
		}

		provider := models.AIProvider{
			TenantID:        tenantOneID,
			Name:            "OpenRouter",
			BaseURL:         "https://openrouter.ai/api/v1",
			EncryptedAPIKey: &sealedKey,
		}
		if err := model.Create(txCtx, &provider); err != nil {
			return fmt.Errorf("create AIProvider: %w", err)
		}
		providerOneID = provider.ID

		if provider.UUID == "" {
			return fmt.Errorf("expected AIProvider.UUID auto-populated")
		}
		if provider.Driver != models.AIProviderDriverOpenAICompatible {
			return fmt.Errorf("expected default driver %q, got %q", models.AIProviderDriverOpenAICompatible, provider.Driver)
		}
		if !provider.IsActive {
			return fmt.Errorf("expected default AIProvider.IsActive=true")
		}
		if !provider.HasAPIKey() {
			return fmt.Errorf("expected HasAPIKey()=true")
		}

		// Default AIModel: supports_vision=false, credit_tier='1x', is_active=true, nullable generation defaults.
		baseModel := models.AIModel{
			TenantID:     tenantOneID,
			AIProviderID: provider.ID,
			Name:         "GPT-4o Mini",
			ModelSlug:    "openai/gpt-4o-mini",
		}
		if err := model.Create(txCtx, &baseModel); err != nil {
			return fmt.Errorf("create default AIModel: %w", err)
		}
		if baseModel.UUID == "" {
			return fmt.Errorf("expected AIModel.UUID auto-populated")
		}
		if baseModel.ModelKind != models.AIModelKindChat {
			return fmt.Errorf("expected default ModelKind=%q, got %q", models.AIModelKindChat, baseModel.ModelKind)
		}
		if baseModel.EmbeddingDimensions != nil {
			return fmt.Errorf("expected default EmbeddingDimensions=nil, got %v", baseModel.EmbeddingDimensions)
		}
		if baseModel.SupportsVision {
			return fmt.Errorf("expected default SupportsVision=false")
		}
		if baseModel.CreditTier != models.AIModelCreditTier1x {
			return fmt.Errorf("expected default CreditTier=%q, got %q", models.AIModelCreditTier1x, baseModel.CreditTier)
		}
		if !baseModel.IsActive {
			return fmt.Errorf("expected default AIModel.IsActive=true")
		}
		if baseModel.DefaultTemperature != nil || baseModel.DefaultMaxTokens != nil || baseModel.TimeoutMS != nil {
			return fmt.Errorf("expected nil generation defaults & timeout_ms, got %+v", baseModel)
		}

		temp := 0.25
		maxTokens := 2048
		timeoutMS := 15000
		visionModel := models.AIModel{
			TenantID:           tenantOneID,
			AIProviderID:       provider.ID,
			Name:               "Claude Sonnet 4",
			ModelSlug:          "anthropic/claude-sonnet-4",
			SupportsVision:     true,
			CreditTier:         models.AIModelCreditTier5x,
			DefaultTemperature: &temp,
			DefaultMaxTokens:   &maxTokens,
			TimeoutMS:          &timeoutMS,
		}
		if err := model.Create(txCtx, &visionModel); err != nil {
			return fmt.Errorf("create vision AIModel: %w", err)
		}
		visionModelID = visionModel.ID

		embeddingDims := 1536
		embeddingModel := models.AIModel{
			TenantID:            tenantOneID,
			AIProviderID:        provider.ID,
			Name:                "Text Embedding 3 Small",
			ModelSlug:           "openai/text-embedding-3-small",
			ModelKind:           models.AIModelKindEmbedding,
			EmbeddingDimensions: &embeddingDims,
			CreditTier:          models.AIModelCreditTier1x,
		}
		if err := model.Create(txCtx, &embeddingModel); err != nil {
			return fmt.Errorf("create embedding AIModel: %w", err)
		}
		if embeddingModel.ModelKind != models.AIModelKindEmbedding || embeddingModel.EmbeddingDimensions == nil || *embeddingModel.EmbeddingDimensions != 1536 {
			return fmt.Errorf("unexpected embedding AIModel fields: %+v", embeddingModel)
		}

		embeddingModels, err := model.Query[models.AIModel]().
			Scope(models.AIModelsForTenant(tenantOneID)).
			Scope(models.AIModelsWithKind(models.AIModelKindEmbedding)).
			Scope(models.ActiveAIModels).
			Get(txCtx)
		if err != nil {
			return fmt.Errorf("query embedding AIModels: %w", err)
		}
		if len(embeddingModels) != 1 || embeddingModels[0].ID != embeddingModel.ID {
			return fmt.Errorf("expected 1 embedding AIModel, got %+v", embeddingModels)
		}

		// Verify DB check constraints for invalid model_kind / embedding_dimensions combinations.
		invalidChatWithDims := models.AIModel{
			TenantID:            tenantOneID,
			AIProviderID:        provider.ID,
			Name:                "Invalid Chat With Dims",
			ModelSlug:           "invalid/chat-dims",
			ModelKind:           models.AIModelKindChat,
			EmbeddingDimensions: &embeddingDims,
		}
		if err := model.Create(txCtx, &invalidChatWithDims); err == nil {
			return fmt.Errorf("expected check constraint failure for chat model with embedding_dimensions")
		}

		invalidEmbeddingWithoutDims := models.AIModel{
			TenantID:     tenantOneID,
			AIProviderID: provider.ID,
			Name:         "Invalid Embedding Without Dims",
			ModelSlug:    "invalid/embedding-no-dims",
			ModelKind:    models.AIModelKindEmbedding,
		}
		if err := model.Create(txCtx, &invalidEmbeddingWithoutDims); err == nil {
			return fmt.Errorf("expected check constraint failure for embedding model without embedding_dimensions")
		}

		// Verify model.Builder[T] scopes and tenant-scoped provider relationship.
		loadedProviders, err := model.Query[models.AIProvider]().
			Scope(models.AIProvidersForTenant(tenantOneID)).
			Scope(models.ActiveAIProviders).
			With("models").
			Get(txCtx)
		if err != nil {
			return fmt.Errorf("query AIProvider with models: %w", err)
		}
		if len(loadedProviders) != 1 || len(loadedProviders[0].Models) != 3 {
			return fmt.Errorf("expected 1 provider with 3 models, got %+v", loadedProviders)
		}

		relatedModels, err := provider.ModelsQuery().OrderBy("id").Get(txCtx)
		if err != nil {
			return fmt.Errorf("provider.ModelsQuery(): %w", err)
		}
		if len(relatedModels) != 3 {
			return fmt.Errorf("expected 3 models from ModelsQuery, got %d", len(relatedModels))
		}

		loadedModels, err := model.Query[models.AIModel]().
			Scope(models.AIModelsWithTenantProvider(tenantOneID)).
			Scope(models.ActiveAIModels).
			OrderBy("id").
			Get(txCtx)
		if err != nil {
			return fmt.Errorf("query AIModel with tenant provider: %w", err)
		}
		if len(loadedModels) != 3 || loadedModels[1].Provider == nil || loadedModels[1].Provider.ID != provider.ID {
			return fmt.Errorf("expected tenant-scoped Provider loaded on AIModel, got %+v", loadedModels)
		}

		reloadedVision := loadedModels[1]
		if !reloadedVision.SupportsVision {
			return fmt.Errorf("expected reloaded visionModel.SupportsVision=true, got false")
		}
		if reloadedVision.CreditTier != models.AIModelCreditTier5x {
			return fmt.Errorf("expected reloaded visionModel.CreditTier=%q, got %q", models.AIModelCreditTier5x, reloadedVision.CreditTier)
		}
		if reloadedVision.DefaultTemperature == nil || *reloadedVision.DefaultTemperature != 0.25 {
			return fmt.Errorf("expected reloaded visionModel.DefaultTemperature=0.25, got %v", reloadedVision.DefaultTemperature)
		}
		if reloadedVision.DefaultMaxTokens == nil || *reloadedVision.DefaultMaxTokens != 2048 {
			return fmt.Errorf("expected reloaded visionModel.DefaultMaxTokens=2048, got %v", reloadedVision.DefaultMaxTokens)
		}
		if reloadedVision.TimeoutMS == nil || *reloadedVision.TimeoutMS != 15000 {
			return fmt.Errorf("expected reloaded visionModel.TimeoutMS=15000, got %v", reloadedVision.TimeoutMS)
		}

		resolvedProvider, err := visionModel.ProviderQuery().First(txCtx)
		if err != nil {
			return fmt.Errorf("visionModel.ProviderQuery(): %w", err)
		}
		if resolvedProvider.ID != provider.ID {
			return fmt.Errorf("ProviderQuery returned ID %d, want %d", resolvedProvider.ID, provider.ID)
		}

		// Verify *db.Query helpers through db.Table(...).
		providerCount, err := models.AIProvidersTable(tenantOneID).Count(txCtx)
		if err != nil || providerCount != 1 {
			return fmt.Errorf("AIProvidersTable count = (%d, %v), want (1, nil)", providerCount, err)
		}

		type joinedRow struct {
			ModelSlug    string `db:"model_slug"`
			ProviderName string `db:"provider_name"`
			CreditTier   string `db:"credit_tier"`
		}
		joined, err := models.AIModelsWithProviderTable(tenantOneID).
			Select("m.model_slug", "p.name AS provider_name", "m.credit_tier").
			WhereEq("m.id", visionModelID).
			First[joinedRow](txCtx)
		if err != nil {
			return fmt.Errorf("AIModelsWithProviderTable: %w", err)
		}
		if joined.ModelSlug != "anthropic/claude-sonnet-4" || joined.ProviderName != "OpenRouter" || joined.CreditTier != models.AIModelCreditTier5x {
			return fmt.Errorf("unexpected joined row: %+v", joined)
		}

		// Deactivate via model.Update and check ActiveAIModels scope excludes it.
		if err := model.Update(txCtx, &baseModel, db.Values{"is_active": false}); err != nil {
			return fmt.Errorf("deactivate AIModel: %w", err)
		}
		activeCount, err := model.Query[models.AIModel]().
			Scope(models.AIModelsForProvider(tenantOneID, provider.ID)).
			Scope(models.ActiveAIModels).
			Count(txCtx)
		if err != nil || activeCount != 2 {
			return fmt.Errorf("expected 2 active models after deactivation, got (%d, %v)", activeCount, err)
		}

		return nil
	}); err != nil {
		t.Fatalf("tenant 1 transaction failed: %v", err)
	}

	// Tenant 2 isolation (under runtime role krm_app) & composite FK rejection.
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SET LOCAL ROLE krm_app"); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenantTwoID)); err != nil {
			return err
		}

		t2Providers, err := models.AIProvidersTable(tenantOneID).Count(txCtx)
		if err != nil {
			return err
		}
		if t2Providers != 0 {
			return fmt.Errorf("expected RLS to hide tenant 1 providers from tenant 2, got %d", t2Providers)
		}

		t2Models, err := model.Query[models.AIModel]().
			Scope(models.AIModelsWithTenantProvider(tenantTwoID)).
			Get(txCtx)
		if err != nil {
			return err
		}
		if len(t2Models) != 0 {
			return fmt.Errorf("expected 0 models for tenant 2, got %d", len(t2Models))
		}

		crossTenantModel := models.AIModel{
			TenantID:     tenantTwoID,
			AIProviderID: providerOneID,
			Name:         "Cross Tenant Model",
			ModelSlug:    "cross/model",
		}
		if err := model.Create(txCtx, &crossTenantModel); err == nil {
			return fmt.Errorf("expected cross-tenant AIProvider FK violation, got nil")
		}

		return nil
	}); err != nil {
		t.Fatalf("tenant 2 isolation check failed: %v", err)
	}
}
