package feature_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
	"app/tests"
)

type aiTurnLogTestFixtures struct {
	tenantID       int64
	agentID        int64
	conversationID int64
	triggerMsgID   int64
	responseMsgID  int64
}

func seedAITurnLogFixtures(t *testing.T, ctx context.Context, suffix string) aiTurnLogTestFixtures {
	t.Helper()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	tenantID, err := db.SelectOne[int64](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id
	`, "AI TurnLog Tenant "+suffix, "ai-turnlog-"+suffix)
	if err != nil {
		t.Fatalf("insert tenant %s: %v", suffix, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	fix := aiTurnLogTestFixtures{tenantID: tenantID}
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenantID)); err != nil {
			return err
		}
		fix.agentID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO agents (tenant_id, uuid, kind, user_id, display_name, is_active, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'ai', NULL, ?, TRUE, NOW(), NOW())
			RETURNING id
		`, tenantID, "AI Agent "+suffix)
		if err != nil {
			return err
		}
		inboxID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, 'whatsapp', 'enc', 'sec', NOW(), NOW())
			RETURNING id
		`, tenantID, "Inbox "+suffix)
		if err != nil {
			return err
		}
		contactID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, NOW(), NOW())
			RETURNING id
		`, tenantID, "Contact "+suffix)
		if err != nil {
			return err
		}
		fix.conversationID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO conversations (tenant_id, uuid, inbox_id, contact_id, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, ?, NOW(), NOW())
			RETURNING id
		`, tenantID, inboxID, contactID)
		if err != nil {
			return err
		}
		fix.triggerMsgID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO messages (tenant_id, uuid, conversation_id, direction, sender_type, body, delivery_status, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, 'inbound', 'contact', 'Help?', 'sent', NOW(), NOW())
			RETURNING id
		`, tenantID, fix.conversationID)
		if err != nil {
			return err
		}
		fix.responseMsgID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO messages (tenant_id, uuid, conversation_id, direction, sender_type, sender_agent_id, body, delivery_status, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, 'outbound', 'agent', ?, 'Sure!', 'sent', NOW(), NOW())
			RETURNING id
		`, tenantID, fix.conversationID, fix.agentID)
		return err
	}); err != nil {
		t.Fatalf("seed turn log fixtures %s: %v", suffix, err)
	}

	return fix
}

func TestAITurnLogAppendOnlyPersistenceAndTenantIsolation(t *testing.T) {
	client := tests.New(t)
	travelTarget := time.Date(2026, 12, 27, 14, 30, 0, 0, time.UTC)
	client.TravelTo(travelTarget)

	ctx := client.Context()
	t1 := seedAITurnLogFixtures(t, ctx, "t1")
	t2 := seedAITurnLogFixtures(t, ctx, "t2")

	var t1TurnLogID int64
	var t1PrimaryModelID int64
	var t1ProfileID int64

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", t1.tenantID)); err != nil {
			return err
		}

		provider := models.AIProvider{
			TenantID: t1.tenantID,
			Name:     "OpenRouter",
			BaseURL:  "https://openrouter.ai/api/v1",
		}
		if err := model.Create(txCtx, &provider); err != nil {
			return err
		}

		primaryModel := models.AIModel{
			TenantID:     t1.tenantID,
			AIProviderID: provider.ID,
			Name:         "Primary Model",
			ModelSlug:    "openai/gpt-4o",
			CreditTier:   models.AIModelCreditTier5x,
		}
		if err := model.Create(txCtx, &primaryModel); err != nil {
			return err
		}
		t1PrimaryModelID = primaryModel.ID

		decisionModel := models.AIModel{
			TenantID:     t1.tenantID,
			AIProviderID: provider.ID,
			Name:         "Decision Model",
			ModelSlug:    "openai/gpt-4o-mini",
			CreditTier:   models.AIModelCreditTier1x,
		}
		if err := model.Create(txCtx, &decisionModel); err != nil {
			return err
		}

		profile := models.AIProfile{
			TenantID:        t1.tenantID,
			Name:            "Support Guarded",
			JEVEnabled:      true,
			PrimaryModelID:  primaryModel.ID,
			DecisionModelID: &decisionModel.ID,
		}
		if err := model.Create(txCtx, &profile); err != nil {
			return err
		}
		t1ProfileID = profile.ID

		// 1. Invalid outcome and invalid retry_count are rejected.
		invalidOutcome := models.AITurnLog{
			TenantID:       t1.tenantID,
			ConversationID: t1.conversationID,
			Outcome:        "unknown_outcome",
			RetryCount:     models.AITurnLogRetryNone,
		}
		if err := model.Create(txCtx, &invalidOutcome); !errors.Is(err, models.ErrInvalidAITurnLogOutcome) {
			return fmt.Errorf("expected ErrInvalidAITurnLogOutcome, got %v", err)
		}

		invalidRetry := models.AITurnLog{
			TenantID:       t1.tenantID,
			ConversationID: t1.conversationID,
			Outcome:        models.AITurnLogOutcomeSent,
			RetryCount:     2,
		}
		if err := model.Create(txCtx, &invalidRetry); !errors.Is(err, models.ErrInvalidAITurnLogRetryCount) {
			return fmt.Errorf("expected ErrInvalidAITurnLogRetryCount, got %v", err)
		}

		badMode := "vector_only"
		invalidMode := models.AITurnLog{
			TenantID:       t1.tenantID,
			ConversationID: t1.conversationID,
			Outcome:        models.AITurnLogOutcomeSent,
			RetrievalMode:  &badMode,
		}
		if err := model.Create(txCtx, &invalidMode); !errors.Is(err, models.ErrInvalidAITurnLogRetrievalMode) {
			return fmt.Errorf("expected ErrInvalidAITurnLogRetrievalMode, got %v", err)
		}

		invalidTelemetry := models.AITurnLog{
			TenantID:              t1.tenantID,
			ConversationID:        t1.conversationID,
			Outcome:               models.AITurnLogOutcomeSent,
			EmbeddingPromptTokens: -1,
		}
		if err := model.Create(txCtx, &invalidTelemetry); !errors.Is(err, models.ErrInvalidAITurnLogTelemetry) {
			return fmt.Errorf("expected ErrInvalidAITurnLogTelemetry, got %v", err)
		}

		// 2. Append-only creation with date.Now(ctx), all telemetry columns, and sanitized last_error.
		verdict := "approved"
		primaryTier := primaryModel.CreditTier
		decisionTier := decisionModel.CreditTier
		retrievalMode := models.AITurnLogRetrievalModeHybrid
		retrievedChunks := []models.AITurnLogRetrievedChunk{
			{
				ItemUUID:       "019442a0-7f5b-7c10-9a2e-000000000701",
				CollectionUUID: "019442a0-7f5b-7c10-9a2e-000000000601",
				ChunkIndex:     1,
				Source:         "hybrid",
				Score:          0.885,
			},
		}
		reason := "jev_approved_after_retry"
		rawErr := "provider 502 Authorization: Bearer sk-or-v1-secret123456 tenant_id=999"
		pPrompt, pComp, dPrompt, dComp, totalTok := 120, 45, 25, 8, 198
		pLat, dLat, totalLat := 410, 110, 520

		entry := models.AITurnLog{
			TenantID:                 t1.tenantID,
			ConversationID:           t1.conversationID,
			TriggerMessageID:         &t1.triggerMsgID,
			ResponseMessageID:        &t1.responseMsgID,
			AgentID:                  &t1.agentID,
			AIProfileID:              &profile.ID,
			PrimaryModelID:           &primaryModel.ID,
			DecisionModelID:          &decisionModel.ID,
			Outcome:                  models.AITurnLogOutcomeSent,
			JEVVerdict:               &verdict,
			RetryCount:               models.AITurnLogRetryOnce,
			PrimaryPromptTokens:      &pPrompt,
			PrimaryCompletionTokens:  &pComp,
			DecisionPromptTokens:     &dPrompt,
			DecisionCompletionTokens: &dComp,
			TotalTokens:              &totalTok,
			EmbeddingPromptTokens:    18,
			PrimaryLatencyMS:         &pLat,
			DecisionLatencyMS:        &dLat,
			TotalLatencyMS:           &totalLat,
			EmbeddingLatencyMS:       37,
			RetrievalLatencyMS:       54,
			PrimaryCreditTier:        &primaryTier,
			DecisionCreditTier:       &decisionTier,
			RetrievalMode:            &retrievalMode,
			RetrievedChunks:          db.NewJSON(retrievedChunks),
			Reason:                   &reason,
			LastError:                &rawErr,
		}
		if err := model.Create(txCtx, &entry); err != nil {
			return fmt.Errorf("create AITurnLog: %w", err)
		}
		t1TurnLogID = entry.ID

		if entry.UUID == "" {
			return fmt.Errorf("expected AITurnLog.UUID auto-populated")
		}
		wantCreatedAt := date.Now(txCtx).UTC().Truncate(time.Microsecond)
		if !entry.CreatedAt.UTC().Equal(wantCreatedAt) {
			return fmt.Errorf("CreatedAt = %v, want %v from date.Now(ctx)", entry.CreatedAt.UTC(), wantCreatedAt)
		}
		if entry.LastError == nil {
			return fmt.Errorf("expected sanitized LastError retained for internal telemetry")
		}
		if strings.Contains(*entry.LastError, "sk-or-v1-secret123456") || strings.Contains(*entry.LastError, "=999") {
			return fmt.Errorf("persisted LastError leaked sensitive data: %q", *entry.LastError)
		}
		if !strings.Contains(*entry.LastError, "provider 502") || !strings.Contains(*entry.LastError, "[REDACTED]") {
			return fmt.Errorf("unexpected persisted LastError: %q", *entry.LastError)
		}

		// 3. Minimal skipped_preturn entry relying on retry_count default 0 and nil optional FKs.
		client.Travel(5 * time.Minute)
		skipReason := "agent_offline"
		skipped := models.AITurnLog{
			TenantID:       t1.tenantID,
			ConversationID: t1.conversationID,
			Outcome:        models.AITurnLogOutcomeSkippedPreturn,
			Reason:         &skipReason,
		}
		if err := model.Create(txCtx, &skipped); err != nil {
			return fmt.Errorf("create skipped AITurnLog: %w", err)
		}
		if skipped.RetryCount != 0 {
			return fmt.Errorf("expected default RetryCount=0, got %d", skipped.RetryCount)
		}
		if skipped.EmbeddingPromptTokens != 0 || skipped.EmbeddingLatencyMS != 0 || skipped.RetrievalLatencyMS != 0 ||
			skipped.RetrievalMode != nil || len(skipped.RetrievedChunks.V) != 0 {
			return fmt.Errorf("expected default zero RAG telemetry on skipped AITurnLog, got %+v", skipped)
		}
		if _, err := skipped.DecisionModelQuery().First(txCtx); !db.IsNotFound(err) {
			return fmt.Errorf("expected nil DecisionModelQuery to return NotFound, got %v", err)
		}

		// 4. Append-only enforcement: Save, Update, Delete, and Destroy must fail with ErrAITurnLogImmutable.
		mutated := entry
		mutated.Outcome = models.AITurnLogOutcomeError
		if err := model.Save(txCtx, &mutated); !errors.Is(err, models.ErrAITurnLogImmutable) {
			return fmt.Errorf("model.Save error = %v, want ErrAITurnLogImmutable", err)
		}
		if err := model.Update(txCtx, &entry, db.Values{"outcome": models.AITurnLogOutcomeError}); !errors.Is(err, models.ErrAITurnLogImmutable) {
			return fmt.Errorf("model.Update error = %v, want ErrAITurnLogImmutable", err)
		}
		if err := model.Delete(txCtx, &entry); !errors.Is(err, models.ErrAITurnLogImmutable) {
			return fmt.Errorf("model.Delete error = %v, want ErrAITurnLogImmutable", err)
		}
		if _, err := model.Destroy[models.AITurnLog](txCtx, entry.ID); !errors.Is(err, models.ErrAITurnLogImmutable) {
			return fmt.Errorf("model.Destroy error = %v, want ErrAITurnLogImmutable", err)
		}

		// Confirm persisted row was not mutated.
		reloaded, err := model.Query[models.AITurnLog]().
			Scope(models.AITurnLogsWithTenantRelations(t1.tenantID)).
			WhereEq("id", entry.ID).
			First(txCtx)
		if err != nil {
			return fmt.Errorf("reload AITurnLog: %w", err)
		}
		if reloaded.Outcome != models.AITurnLogOutcomeSent {
			return fmt.Errorf("expected immutable outcome %q, got %q", models.AITurnLogOutcomeSent, reloaded.Outcome)
		}
		if reloaded.JEVVerdict == nil || *reloaded.JEVVerdict != verdict {
			return fmt.Errorf("reloaded.JEVVerdict = %v, want %q", reloaded.JEVVerdict, verdict)
		}
		if reloaded.RetryCount != models.AITurnLogRetryOnce {
			return fmt.Errorf("reloaded.RetryCount = %d, want %d", reloaded.RetryCount, models.AITurnLogRetryOnce)
		}
		if reloaded.PrimaryPromptTokens == nil || *reloaded.PrimaryPromptTokens != pPrompt {
			return fmt.Errorf("reloaded.PrimaryPromptTokens = %v, want %d", reloaded.PrimaryPromptTokens, pPrompt)
		}
		if reloaded.PrimaryCompletionTokens == nil || *reloaded.PrimaryCompletionTokens != pComp {
			return fmt.Errorf("reloaded.PrimaryCompletionTokens = %v, want %d", reloaded.PrimaryCompletionTokens, pComp)
		}
		if reloaded.DecisionPromptTokens == nil || *reloaded.DecisionPromptTokens != dPrompt {
			return fmt.Errorf("reloaded.DecisionPromptTokens = %v, want %d", reloaded.DecisionPromptTokens, dPrompt)
		}
		if reloaded.DecisionCompletionTokens == nil || *reloaded.DecisionCompletionTokens != dComp {
			return fmt.Errorf("reloaded.DecisionCompletionTokens = %v, want %d", reloaded.DecisionCompletionTokens, dComp)
		}
		if reloaded.TotalTokens == nil || *reloaded.TotalTokens != totalTok {
			return fmt.Errorf("reloaded.TotalTokens = %v, want %d", reloaded.TotalTokens, totalTok)
		}
		if reloaded.PrimaryLatencyMS == nil || *reloaded.PrimaryLatencyMS != pLat {
			return fmt.Errorf("reloaded.PrimaryLatencyMS = %v, want %d", reloaded.PrimaryLatencyMS, pLat)
		}
		if reloaded.DecisionLatencyMS == nil || *reloaded.DecisionLatencyMS != dLat {
			return fmt.Errorf("reloaded.DecisionLatencyMS = %v, want %d", reloaded.DecisionLatencyMS, dLat)
		}
		if reloaded.TotalLatencyMS == nil || *reloaded.TotalLatencyMS != totalLat {
			return fmt.Errorf("reloaded.TotalLatencyMS = %v, want %d", reloaded.TotalLatencyMS, totalLat)
		}
		if reloaded.PrimaryCreditTier == nil || *reloaded.PrimaryCreditTier != primaryTier {
			return fmt.Errorf("reloaded.PrimaryCreditTier = %v, want %q", reloaded.PrimaryCreditTier, primaryTier)
		}
		if reloaded.DecisionCreditTier == nil || *reloaded.DecisionCreditTier != decisionTier {
			return fmt.Errorf("reloaded.DecisionCreditTier = %v, want %q", reloaded.DecisionCreditTier, decisionTier)
		}
		if reloaded.EmbeddingPromptTokens != 18 || reloaded.EmbeddingLatencyMS != 37 || reloaded.RetrievalLatencyMS != 54 {
			return fmt.Errorf("reloaded RAG token/latency = (%d, %d, %d), want (18, 37, 54)",
				reloaded.EmbeddingPromptTokens, reloaded.EmbeddingLatencyMS, reloaded.RetrievalLatencyMS)
		}
		if reloaded.RetrievalMode == nil || *reloaded.RetrievalMode != retrievalMode {
			return fmt.Errorf("reloaded.RetrievalMode = %v, want %q", reloaded.RetrievalMode, retrievalMode)
		}
		if len(reloaded.RetrievedChunks.V) != 1 || reloaded.RetrievedChunks.V[0] != retrievedChunks[0] {
			return fmt.Errorf("reloaded.RetrievedChunks = %+v, want %+v", reloaded.RetrievedChunks.V, retrievedChunks)
		}
		if reloaded.Reason == nil || *reloaded.Reason != reason {
			return fmt.Errorf("reloaded.Reason = %v, want %q", reloaded.Reason, reason)
		}
		if reloaded.LastError == nil || *reloaded.LastError != *entry.LastError ||
			strings.Contains(*reloaded.LastError, "sk-or-v1-secret123456") ||
			strings.Contains(*reloaded.LastError, "=999") ||
			!strings.Contains(*reloaded.LastError, "provider 502") ||
			!strings.Contains(*reloaded.LastError, "[REDACTED]") {
			return fmt.Errorf("reloaded.LastError = %v, want sanitized %q", reloaded.LastError, *entry.LastError)
		}
		if reloaded.Conversation == nil || reloaded.Conversation.ID != t1.conversationID ||
			reloaded.TriggerMessage == nil || reloaded.TriggerMessage.ID != t1.triggerMsgID ||
			reloaded.ResponseMessage == nil || reloaded.ResponseMessage.ID != t1.responseMsgID ||
			reloaded.Agent == nil || reloaded.Agent.ID != t1.agentID ||
			reloaded.AIProfile == nil || reloaded.AIProfile.ID != profile.ID ||
			reloaded.PrimaryModel == nil || reloaded.PrimaryModel.ID != primaryModel.ID ||
			reloaded.DecisionModel == nil || reloaded.DecisionModel.ID != decisionModel.ID {
			return fmt.Errorf("expected all tenant-scoped relations loaded on AITurnLog")
		}

		if c, err := reloaded.ConversationQuery().First(txCtx); err != nil || c.ID != t1.conversationID {
			return fmt.Errorf("ConversationQuery() = (%+v, %v)", c, err)
		}
		if m, err := reloaded.TriggerMessageQuery().First(txCtx); err != nil || m.ID != t1.triggerMsgID {
			return fmt.Errorf("TriggerMessageQuery() = (%+v, %v)", m, err)
		}
		if m, err := reloaded.ResponseMessageQuery().First(txCtx); err != nil || m.ID != t1.responseMsgID {
			return fmt.Errorf("ResponseMessageQuery() = (%+v, %v)", m, err)
		}
		if a, err := reloaded.AgentQuery().First(txCtx); err != nil || a.ID != t1.agentID {
			return fmt.Errorf("AgentQuery() = (%+v, %v)", a, err)
		}
		if p, err := reloaded.AIProfileQuery().First(txCtx); err != nil || p.ID != profile.ID {
			return fmt.Errorf("AIProfileQuery() = (%+v, %v)", p, err)
		}
		if pm, err := reloaded.PrimaryModelQuery().First(txCtx); err != nil || pm.ID != primaryModel.ID {
			return fmt.Errorf("PrimaryModelQuery() = (%+v, %v)", pm, err)
		}
		if dm, err := reloaded.DecisionModelQuery().First(txCtx); err != nil || dm.ID != decisionModel.ID {
			return fmt.Errorf("DecisionModelQuery() = (%+v, %v)", dm, err)
		}

		// 5. Verify *db.Query helpers and newest-first ordering.
		if cnt, err := models.AITurnLogsTable(t1.tenantID).Count(txCtx); err != nil || cnt != 2 {
			return fmt.Errorf("AITurnLogsTable count = (%d, %v), want (2, nil)", cnt, err)
		}
		orderedRows, err := models.AITurnLogsForConversationTable(t1.tenantID, t1.conversationID).
			Select("id", "outcome").
			Get[struct {
			ID      int64  `db:"id"`
			Outcome string `db:"outcome"`
		}](txCtx)
		if err != nil {
			return fmt.Errorf("AITurnLogsForConversationTable: %w", err)
		}
		if len(orderedRows) != 2 || orderedRows[0].Outcome != models.AITurnLogOutcomeSkippedPreturn || orderedRows[1].Outcome != models.AITurnLogOutcomeSent {
			return fmt.Errorf("unexpected ordered turn log rows: %+v", orderedRows)
		}

		return nil
	}); err != nil {
		t.Fatalf("tenant 1 AITurnLog persistence test failed: %v", err)
	}

	// Tenant 2 isolation under krm_app & cross-tenant FK rejection.
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SET LOCAL ROLE krm_app"); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", t2.tenantID)); err != nil {
			return err
		}

		cnt, err := models.AITurnLogsTable(t1.tenantID).Count(txCtx)
		if err != nil {
			return err
		}
		if cnt != 0 {
			return fmt.Errorf("expected RLS to hide tenant 1 AITurnLogs, got %d", cnt)
		}

		logs, err := model.Query[models.AITurnLog]().
			Scope(models.AITurnLogsForTenant(t2.tenantID)).
			WhereEq("id", t1TurnLogID).
			Get(txCtx)
		if err != nil {
			return err
		}
		if len(logs) != 0 {
			return fmt.Errorf("expected 0 AITurnLogs for tenant 2, got %d", len(logs))
		}

		crossTenantRLSLog := models.AITurnLog{
			TenantID:       t1.tenantID,
			ConversationID: t2.conversationID,
			Outcome:        models.AITurnLogOutcomeError,
		}
		if err := model.Create(txCtx, &crossTenantRLSLog); err == nil {
			return fmt.Errorf("expected RLS WITH CHECK failure inserting tenant 1 log under tenant 2 context")
		}

		return nil
	}); err != nil {
		t.Fatalf("tenant 2 AITurnLog isolation check failed: %v", err)
	}

	// Cross-tenant composite FK rejection under krm_app.
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SET LOCAL ROLE krm_app"); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", t2.tenantID)); err != nil {
			return err
		}

		crossModelLog := models.AITurnLog{
			TenantID:       t2.tenantID,
			ConversationID: t2.conversationID,
			AIProfileID:    &t1ProfileID,
			PrimaryModelID: &t1PrimaryModelID,
			Outcome:        models.AITurnLogOutcomeError,
		}
		if err := model.Create(txCtx, &crossModelLog); err == nil {
			return fmt.Errorf("expected cross-tenant composite FK violation on ai_profile_id/primary_model_id")
		}

		return nil
	}); err != nil {
		t.Fatalf("tenant 2 composite FK check failed: %v", err)
	}
}
