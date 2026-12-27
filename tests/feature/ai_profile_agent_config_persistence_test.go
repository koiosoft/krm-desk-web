package feature_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
	"app/tests"
)

func insertAIProfileTestTenantAndAgent(t *testing.T, ctx context.Context, suffix string) (int64, int64) {
	t.Helper()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	tenantID, err := db.SelectOne[int64](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id
	`, "AI Profile Tenant "+suffix, "ai-profile-"+suffix)
	if err != nil {
		t.Fatalf("insert tenant %s: %v", suffix, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	var agentID int64
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenantID)); err != nil {
			return err
		}
		agentID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO agents (tenant_id, uuid, kind, user_id, display_name, is_active, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'ai', NULL, ?, TRUE, NOW(), NOW())
			RETURNING id
		`, tenantID, "AI Agent "+suffix)
		return err
	}); err != nil {
		t.Fatalf("insert agent %s: %v", suffix, err)
	}

	return tenantID, agentID
}

func TestAIProfileAndAgentAIConfigPersistenceAndTenantScopedRelationships(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	tenantOneID, agentOneID := insertAIProfileTestTenantAndAgent(t, ctx, "t1")
	tenantTwoID, agentTwoID := insertAIProfileTestTenantAndAgent(t, ctx, "t2")

	var primaryModelOneID int64
	var profileOneID int64

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenantOneID)); err != nil {
			return err
		}

		provider := models.AIProvider{
			TenantID: tenantOneID,
			Name:     "OpenRouter",
			BaseURL:  "https://openrouter.ai/api/v1",
		}
		if err := model.Create(txCtx, &provider); err != nil {
			return fmt.Errorf("create AIProvider: %w", err)
		}

		primaryModel := models.AIModel{
			TenantID:     tenantOneID,
			AIProviderID: provider.ID,
			Name:         "Primary Chat",
			ModelSlug:    "openai/gpt-4o-mini",
		}
		if err := model.Create(txCtx, &primaryModel); err != nil {
			return fmt.Errorf("create primary AIModel: %w", err)
		}
		primaryModelOneID = primaryModel.ID

		decisionModel := models.AIModel{
			TenantID:     tenantOneID,
			AIProviderID: provider.ID,
			Name:         "JEV Reviewer",
			ModelSlug:    "anthropic/claude-sonnet-4",
			CreditTier:   models.AIModelCreditTier5x,
		}
		if err := model.Create(txCtx, &decisionModel); err != nil {
			return fmt.Errorf("create decision AIModel: %w", err)
		}

		// 1. Create AIProfile relying on schema defaults (coalesce_window_ms=4000, history_limit=20, etc.).
		defaultProfile := models.AIProfile{
			TenantID:       tenantOneID,
			Name:           "Default Support",
			PrimaryModelID: primaryModel.ID,
		}
		if err := model.Create(txCtx, &defaultProfile); err != nil {
			return fmt.Errorf("create default AIProfile: %w", err)
		}
		if defaultProfile.UUID == "" {
			return fmt.Errorf("expected AIProfile.UUID auto-populated")
		}
		if defaultProfile.CoalesceWindowMS != models.AIProfileDefaultCoalesceWindowMS {
			return fmt.Errorf("expected CoalesceWindowMS=%d, got %d", models.AIProfileDefaultCoalesceWindowMS, defaultProfile.CoalesceWindowMS)
		}
		if defaultProfile.HistoryLimit != models.AIProfileDefaultHistoryLimit {
			return fmt.Errorf("expected HistoryLimit=%d, got %d", models.AIProfileDefaultHistoryLimit, defaultProfile.HistoryLimit)
		}
		if defaultProfile.JEVFallbackAction != models.AIProfileJEVFallbackActionHandoffHuman {
			return fmt.Errorf("expected JEVFallbackAction=%q, got %q", models.AIProfileJEVFallbackActionHandoffHuman, defaultProfile.JEVFallbackAction)
		}
		if defaultProfile.MediaPolicy != models.AIProfileMediaPolicyHandoffHuman {
			return fmt.Errorf("expected MediaPolicy=%q, got %q", models.AIProfileMediaPolicyHandoffHuman, defaultProfile.MediaPolicy)
		}
		if !defaultProfile.IsActive {
			return fmt.Errorf("expected default AIProfile.IsActive=true")
		}
		if _, err := defaultProfile.DecisionModelQuery().First(txCtx); !db.IsNotFound(err) {
			return fmt.Errorf("expected DecisionModelQuery() on nil DecisionModelID to return NotFound, got %v", err)
		}

		// 2. Create full JEV-enabled AIProfile with guardrails and messages.
		jevRules := "Reject pricing commitments without catalog confirmation."
		handoffMsg := "Transferring to a human specialist."
		mediaHandoffMsg := "Sending your file to a human agent."
		mediaAskTextMsg := "Please describe the image in text."
		fullProfile := models.AIProfile{
			TenantID:            tenantOneID,
			Name:                "Sales Guarded",
			SystemPrompt:        "You are a sales assistant.",
			Guardrails:          db.NewJSON(map[string]any{"max_discount_pct": 10, "allow_refunds": false}),
			JEVEnabled:          true,
			JEVRules:            &jevRules,
			JEVFallbackAction:   models.AIProfileJEVFallbackActionApprove,
			MediaPolicy:         models.AIProfileMediaPolicyAnalyzeWithAI,
			MediaHandoffMessage: &mediaHandoffMsg,
			MediaAskTextMessage: &mediaAskTextMsg,
			HandoffMessage:      &handoffMsg,
			CoalesceWindowMS:    6500,
			HistoryLimit:        35,
			PrimaryModelID:      primaryModel.ID,
			DecisionModelID:     &decisionModel.ID,
		}
		if err := model.Create(txCtx, &fullProfile); err != nil {
			return fmt.Errorf("create full AIProfile: %w", err)
		}
		profileOneID = fullProfile.ID

		// 3. Create AgentAIConfig linking agentOneID -> fullProfile.ID with JSONB overrides.
		agentCfg := models.AgentAIConfig{
			TenantID:    tenantOneID,
			AgentID:     agentOneID,
			AIProfileID: fullProfile.ID,
			Overrides:   db.NewJSON(map[string]any{"coalesce_window_ms": 2500, "temperature": 0.2}),
		}
		if err := model.Create(txCtx, &agentCfg); err != nil {
			return fmt.Errorf("create AgentAIConfig: %w", err)
		}
		if agentCfg.UUID == "" {
			return fmt.Errorf("expected AgentAIConfig.UUID auto-populated")
		}

		// 4. Verify model.Builder[T] queries, scopes, and tenant-scoped relationships.
		profiles, err := model.Query[models.AIProfile]().
			Scope(models.AIProfilesWithTenantModels(tenantOneID)).
			Scope(models.ActiveAIProfiles).
			OrderBy("id").
			Get(txCtx)
		if err != nil {
			return fmt.Errorf("query AIProfilesWithTenantModels: %w", err)
		}
		if len(profiles) != 2 {
			return fmt.Errorf("expected 2 AIProfiles, got %d", len(profiles))
		}

		loadedDefault := profiles[0]
		if loadedDefault.ID != defaultProfile.ID {
			return fmt.Errorf("expected profiles[0].ID=%d, got %d", defaultProfile.ID, loadedDefault.ID)
		}
		if loadedDefault.SystemPrompt != "" {
			return fmt.Errorf("expected default SystemPrompt=\"\", got %q", loadedDefault.SystemPrompt)
		}
		if len(loadedDefault.Guardrails.V) != 0 {
			return fmt.Errorf("expected empty default Guardrails, got %#v", loadedDefault.Guardrails.V)
		}
		if loadedDefault.JEVEnabled {
			return fmt.Errorf("expected default JEVEnabled=false, got true")
		}
		if loadedDefault.JEVRules != nil || loadedDefault.MediaHandoffMessage != nil ||
			loadedDefault.MediaAskTextMessage != nil || loadedDefault.HandoffMessage != nil ||
			loadedDefault.DecisionModelID != nil {
			return fmt.Errorf("expected nil default pointers, got jev_rules=%v media_handoff=%v media_ask=%v handoff=%v decision_model_id=%v",
				loadedDefault.JEVRules, loadedDefault.MediaHandoffMessage, loadedDefault.MediaAskTextMessage,
				loadedDefault.HandoffMessage, loadedDefault.DecisionModelID)
		}
		if loadedDefault.JEVFallbackAction != models.AIProfileJEVFallbackActionHandoffHuman ||
			loadedDefault.MediaPolicy != models.AIProfileMediaPolicyHandoffHuman ||
			loadedDefault.CoalesceWindowMS != models.AIProfileDefaultCoalesceWindowMS ||
			loadedDefault.HistoryLimit != models.AIProfileDefaultHistoryLimit ||
			loadedDefault.PrimaryModelID != primaryModel.ID ||
			!loadedDefault.IsActive {
			return fmt.Errorf("unexpected default profile scalar fields after reload: %+v", loadedDefault)
		}

		loadedFull := profiles[1]
		if loadedFull.ID != fullProfile.ID {
			return fmt.Errorf("expected profiles[1].ID=%d, got %d", fullProfile.ID, loadedFull.ID)
		}
		if loadedFull.SystemPrompt != "You are a sales assistant." {
			return fmt.Errorf("expected SystemPrompt=%q, got %q", "You are a sales assistant.", loadedFull.SystemPrompt)
		}
		if len(loadedFull.Guardrails.V) != 2 ||
			loadedFull.Guardrails.V["max_discount_pct"] != float64(10) ||
			loadedFull.Guardrails.V["allow_refunds"] != false {
			return fmt.Errorf("unexpected fullProfile Guardrails.V: %#v", loadedFull.Guardrails.V)
		}
		if !loadedFull.JEVEnabled {
			return fmt.Errorf("expected fullProfile JEVEnabled=true")
		}
		if loadedFull.JEVRules == nil || *loadedFull.JEVRules != jevRules {
			return fmt.Errorf("expected JEVRules=%q, got %v", jevRules, loadedFull.JEVRules)
		}
		if loadedFull.JEVFallbackAction != models.AIProfileJEVFallbackActionApprove {
			return fmt.Errorf("expected JEVFallbackAction=%q, got %q", models.AIProfileJEVFallbackActionApprove, loadedFull.JEVFallbackAction)
		}
		if loadedFull.MediaPolicy != models.AIProfileMediaPolicyAnalyzeWithAI {
			return fmt.Errorf("expected MediaPolicy=%q, got %q", models.AIProfileMediaPolicyAnalyzeWithAI, loadedFull.MediaPolicy)
		}
		if loadedFull.MediaHandoffMessage == nil || *loadedFull.MediaHandoffMessage != mediaHandoffMsg {
			return fmt.Errorf("expected MediaHandoffMessage=%q, got %v", mediaHandoffMsg, loadedFull.MediaHandoffMessage)
		}
		if loadedFull.MediaAskTextMessage == nil || *loadedFull.MediaAskTextMessage != mediaAskTextMsg {
			return fmt.Errorf("expected MediaAskTextMessage=%q, got %v", mediaAskTextMsg, loadedFull.MediaAskTextMessage)
		}
		if loadedFull.HandoffMessage == nil || *loadedFull.HandoffMessage != handoffMsg {
			return fmt.Errorf("expected HandoffMessage=%q, got %v", handoffMsg, loadedFull.HandoffMessage)
		}
		if loadedFull.CoalesceWindowMS != 6500 {
			return fmt.Errorf("expected CoalesceWindowMS=6500, got %d", loadedFull.CoalesceWindowMS)
		}
		if loadedFull.HistoryLimit != 35 {
			return fmt.Errorf("expected HistoryLimit=35, got %d", loadedFull.HistoryLimit)
		}
		if loadedFull.PrimaryModelID != primaryModel.ID {
			return fmt.Errorf("expected PrimaryModelID=%d, got %d", primaryModel.ID, loadedFull.PrimaryModelID)
		}
		if loadedFull.DecisionModelID == nil || *loadedFull.DecisionModelID != decisionModel.ID {
			return fmt.Errorf("expected DecisionModelID=%d, got %v", decisionModel.ID, loadedFull.DecisionModelID)
		}
		if loadedFull.PrimaryModel == nil || loadedFull.PrimaryModel.ID != primaryModel.ID {
			return fmt.Errorf("expected PrimaryModel loaded on fullProfile")
		}
		if loadedFull.DecisionModel == nil || loadedFull.DecisionModel.ID != decisionModel.ID {
			return fmt.Errorf("expected DecisionModel loaded on fullProfile")
		}

		resolvedPrimary, err := fullProfile.PrimaryModelQuery().First(txCtx)
		if err != nil || resolvedPrimary.ID != primaryModel.ID {
			return fmt.Errorf("PrimaryModelQuery() = (%+v, %v), want id=%d", resolvedPrimary, err, primaryModel.ID)
		}
		resolvedDecision, err := fullProfile.DecisionModelQuery().First(txCtx)
		if err != nil || resolvedDecision.ID != decisionModel.ID {
			return fmt.Errorf("DecisionModelQuery() = (%+v, %v), want id=%d", resolvedDecision, err, decisionModel.ID)
		}
		profileConfigs, err := fullProfile.AgentAIConfigsQuery().Get(txCtx)
		if err != nil || len(profileConfigs) != 1 || profileConfigs[0].ID != agentCfg.ID {
			return fmt.Errorf("AgentAIConfigsQuery() = (%+v, %v), want 1 config", profileConfigs, err)
		}

		configs, err := model.Query[models.AgentAIConfig]().
			Scope(models.AgentAIConfigsWithTenantRelations(tenantOneID)).
			Scope(models.AgentAIConfigForAgent(tenantOneID, agentOneID)).
			Get(txCtx)
		if err != nil {
			return fmt.Errorf("query AgentAIConfigsWithTenantRelations: %w", err)
		}
		if len(configs) != 1 || configs[0].Agent == nil || configs[0].Agent.ID != agentOneID ||
			configs[0].AIProfile == nil || configs[0].AIProfile.ID != fullProfile.ID {
			return fmt.Errorf("expected Agent and AIProfile loaded on AgentAIConfig, got %+v", configs)
		}
		if len(configs[0].Overrides.V) != 2 ||
			configs[0].Overrides.V["coalesce_window_ms"] != float64(2500) ||
			configs[0].Overrides.V["temperature"] != 0.2 {
			return fmt.Errorf("unexpected AgentAIConfig Overrides.V after reload: %#v", configs[0].Overrides.V)
		}

		resolvedAgent, err := agentCfg.AgentQuery().First(txCtx)
		if err != nil || resolvedAgent.ID != agentOneID {
			return fmt.Errorf("AgentQuery() = (%+v, %v), want id=%d", resolvedAgent, err, agentOneID)
		}
		resolvedProfile, err := agentCfg.AIProfileQuery().First(txCtx)
		if err != nil || resolvedProfile.ID != fullProfile.ID {
			return fmt.Errorf("AIProfileQuery() = (%+v, %v), want id=%d", resolvedProfile, err, fullProfile.ID)
		}

		// 5. Verify *db.Query helpers through db.Table(...).
		if count, err := models.AIProfilesTable(tenantOneID).Count(txCtx); err != nil || count != 2 {
			return fmt.Errorf("AIProfilesTable count = (%d, %v), want (2, nil)", count, err)
		}
		if count, err := models.AgentAIConfigsTable(tenantOneID).Count(txCtx); err != nil || count != 1 {
			return fmt.Errorf("AgentAIConfigsTable count = (%d, %v), want (1, nil)", count, err)
		}

		type profileModelRow struct {
			ProfileName       string  `db:"profile_name"`
			PrimaryModelSlug  string  `db:"primary_model_slug"`
			DecisionModelSlug *string `db:"decision_model_slug"`
		}
		pmRow, err := models.AIProfilesWithModelsTable(tenantOneID).
			Select("p.name AS profile_name", "pm.model_slug AS primary_model_slug", "dm.model_slug AS decision_model_slug").
			WhereEq("p.id", fullProfile.ID).
			First[profileModelRow](txCtx)
		if err != nil {
			return fmt.Errorf("AIProfilesWithModelsTable: %w", err)
		}
		if pmRow.ProfileName != "Sales Guarded" || pmRow.PrimaryModelSlug != "openai/gpt-4o-mini" ||
			pmRow.DecisionModelSlug == nil || *pmRow.DecisionModelSlug != "anthropic/claude-sonnet-4" {
			return fmt.Errorf("unexpected AIProfilesWithModelsTable row: %+v", pmRow)
		}

		type agentProfileRow struct {
			AgentName   string `db:"agent_name"`
			ProfileName string `db:"profile_name"`
		}
		apRow, err := models.AgentAIConfigsWithProfileTable(tenantOneID).
			Select("a.display_name AS agent_name", "p.name AS profile_name").
			WhereEq("c.agent_id", agentOneID).
			First[agentProfileRow](txCtx)
		if err != nil {
			return fmt.Errorf("AgentAIConfigsWithProfileTable: %w", err)
		}
		if apRow.AgentName != "AI Agent t1" || apRow.ProfileName != "Sales Guarded" {
			return fmt.Errorf("unexpected AgentAIConfigsWithProfileTable row: %+v", apRow)
		}

		// 6. Verify JEV CHECK constraint rejects jev_enabled=true without decision_model_id.
		invalidJEV := models.AIProfile{
			TenantID:       tenantOneID,
			Name:           "Invalid JEV",
			JEVEnabled:     true,
			PrimaryModelID: primaryModel.ID,
		}
		if err := model.Create(txCtx, &invalidJEV); err == nil {
			return fmt.Errorf("expected check constraint error for jev_enabled=true with nil decision_model_id")
		}

		return nil
	}); err != nil {
		t.Fatalf("tenant 1 transaction failed: %v", err)
	}

	assertForeignKeySQLState23503 := func(err error, wantConstraint string) error {
		if err == nil {
			return fmt.Errorf("expected SQLSTATE 23503 (%s), got nil", wantConstraint)
		}
		msg := err.Error()
		if !strings.Contains(msg, "SQLSTATE 23503") {
			return fmt.Errorf("expected SQLSTATE 23503 (%s), got: %w", wantConstraint, err)
		}
		if wantConstraint != "" && !strings.Contains(msg, wantConstraint) {
			return fmt.Errorf("expected constraint %q with SQLSTATE 23503, got: %w", wantConstraint, err)
		}
		return nil
	}

	// Explicitly verify that SQLSTATE 25P02 (aborted transaction) does NOT satisfy the 23503 assertion.
	var abortedTxErr error
	_ = db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SET LOCAL ROLE krm_app"); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenantTwoID)); err != nil {
			return err
		}
		_, _ = db.Exec(txCtx, "SELECT * FROM table_that_does_not_exist_for_25p02_demo")
		_, abortedTxErr = db.Exec(txCtx, "SELECT 1")
		return abortedTxErr
	})
	if abortedTxErr == nil || !strings.Contains(abortedTxErr.Error(), "SQLSTATE 25P02") {
		t.Fatalf("expected SQLSTATE 25P02 from aborted transaction demo, got: %v", abortedTxErr)
	}
	if checkErr := assertForeignKeySQLState23503(abortedTxErr, "ai_profiles_tenant_primary_model_foreign"); checkErr == nil {
		t.Fatalf("assertForeignKeySQLState23503 unexpectedly accepted SQLSTATE 25P02")
	}

	// Tenant 2 isolation (under runtime role krm_app).
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SET LOCAL ROLE krm_app"); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenantTwoID)); err != nil {
			return err
		}

		t2Profiles, err := models.AIProfilesTable(tenantOneID).Count(txCtx)
		if err != nil {
			return err
		}
		if t2Profiles != 0 {
			return fmt.Errorf("expected RLS to hide tenant 1 AIProfiles from tenant 2, got %d", t2Profiles)
		}

		t2Configs, err := model.Query[models.AgentAIConfig]().
			Scope(models.AgentAIConfigsForTenant(tenantTwoID)).
			Get(txCtx)
		if err != nil {
			return err
		}
		if len(t2Configs) != 0 {
			return fmt.Errorf("expected 0 AgentAIConfig rows for tenant 2, got %d", len(t2Configs))
		}

		return nil
	}); err != nil {
		t.Fatalf("tenant 2 isolation check failed: %v", err)
	}

	// Cross-tenant FK rejections, each in its own independent transaction under krm_app requiring SQLSTATE 23503.
	crossProfileErr := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SET LOCAL ROLE krm_app"); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenantTwoID)); err != nil {
			return err
		}
		crossProfile := models.AIProfile{
			TenantID:       tenantTwoID,
			Name:           "Cross Tenant Profile",
			PrimaryModelID: primaryModelOneID,
		}
		return model.Create(txCtx, &crossProfile)
	})
	if err := assertForeignKeySQLState23503(crossProfileErr, "ai_profiles_tenant_primary_model_foreign"); err != nil {
		t.Fatalf("cross-tenant ai_profiles insert: %v", err)
	}

	crossConfigErr := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SET LOCAL ROLE krm_app"); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenantTwoID)); err != nil {
			return err
		}
		crossConfig := models.AgentAIConfig{
			TenantID:    tenantTwoID,
			AgentID:     agentTwoID,
			AIProfileID: profileOneID,
		}
		return model.Create(txCtx, &crossConfig)
	})
	if err := assertForeignKeySQLState23503(crossConfigErr, "agent_ai_configs_tenant_profile_foreign"); err != nil {
		t.Fatalf("cross-tenant agent_ai_configs insert: %v", err)
	}
}
