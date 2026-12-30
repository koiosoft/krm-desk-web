package services_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/models"
	"app/services"
	"app/tests"
)

type aiTurnReconcileFixture struct {
	tenantID        int64
	tenantUUID      string
	contact         models.Contact
	aiAgent         models.Agent
	humanAgent      models.Agent
	primaryProvider models.AIProvider
	primaryModel    models.AIModel
	analyzeProfile  models.AIProfile
	handoffProfile  models.AIProfile
	analyzeInbox    models.Inbox
	handoffInbox    models.Inbox
}

func seedAITurnReconcileFixture(t *testing.T, ctx context.Context, slug string) aiTurnReconcileFixture {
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
	`, "Reconcile Tenant "+slug, slug)
	if err != nil {
		t.Fatalf("insert tenant %s: %v", slug, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	user := models.User{
		Name:     "Reconcile Human " + slug,
		Email:    fmt.Sprintf("reconcile-%s@example.test", slug),
		Password: "hashed-password",
	}
	if err := model.Create(ctx, &user); err != nil {
		t.Fatalf("create user: %v", err)
	}

	fix := aiTurnReconcileFixture{
		tenantID:   tenantRow.ID,
		tenantUUID: tenantRow.UUID,
	}

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		tu := models.TenantUser{
			TenantID:     fix.tenantID,
			UserID:       user.ID,
			Role:         "agent",
			Availability: "online",
		}
		if err := model.Create(txCtx, &tu); err != nil {
			return err
		}

		contact := models.Contact{
			TenantID: fix.tenantID,
			UUID:     str.UUID7(),
			Name:     "Contact " + slug,
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return err
		}
		fix.contact = contact

		aiAgent := models.Agent{
			TenantID:    fix.tenantID,
			UUID:        str.UUID7(),
			Kind:        models.AgentKindAI,
			DisplayName: "AI Agent " + slug,
			IsActive:    true,
		}
		if err := model.Create(txCtx, &aiAgent); err != nil {
			return err
		}
		fix.aiAgent = aiAgent

		handoffAgent := models.Agent{
			TenantID:    fix.tenantID,
			UUID:        str.UUID7(),
			Kind:        models.AgentKindAI,
			DisplayName: "Handoff AI Agent " + slug,
			IsActive:    true,
		}
		if err := model.Create(txCtx, &handoffAgent); err != nil {
			return err
		}

		humanAgent := models.Agent{
			TenantID:    fix.tenantID,
			UUID:        str.UUID7(),
			UserID:      &user.ID,
			Kind:        models.AgentKindHuman,
			DisplayName: "Human Agent " + slug,
			IsActive:    true,
		}
		if err := model.Create(txCtx, &humanAgent); err != nil {
			return err
		}
		fix.humanAgent = humanAgent

		provider := models.AIProvider{
			TenantID: fix.tenantID,
			Name:     "Provider " + slug,
			BaseURL:  "https://api.example.com/v1",
			IsActive: true,
		}
		if err := model.Create(txCtx, &provider); err != nil {
			return err
		}
		fix.primaryProvider = provider

		aiModel := models.AIModel{
			TenantID:       fix.tenantID,
			AIProviderID:   provider.ID,
			Name:           "Vision Model",
			ModelSlug:      "openai/gpt-4o-mini",
			SupportsVision: true,
			IsActive:       true,
		}
		if err := model.Create(txCtx, &aiModel); err != nil {
			return err
		}
		fix.primaryModel = aiModel

		analyzeProfile := models.AIProfile{
			TenantID:         fix.tenantID,
			Name:             "Analyze Profile " + slug,
			PrimaryModelID:   aiModel.ID,
			CoalesceWindowMS: 4000,
			MediaPolicy:      models.AIProfileMediaPolicyAnalyzeWithAI,
			IsActive:         true,
		}
		if err := model.Create(txCtx, &analyzeProfile); err != nil {
			return err
		}
		fix.analyzeProfile = analyzeProfile

		handoffProfile := models.AIProfile{
			TenantID:         fix.tenantID,
			Name:             "Handoff Profile " + slug,
			PrimaryModelID:   aiModel.ID,
			CoalesceWindowMS: 6000,
			MediaPolicy:      models.AIProfileMediaPolicyHandoffHuman,
			IsActive:         true,
		}
		if err := model.Create(txCtx, &handoffProfile); err != nil {
			return err
		}
		fix.handoffProfile = handoffProfile

		if err := model.Create(txCtx, &models.AgentAIConfig{
			TenantID:    fix.tenantID,
			AgentID:     aiAgent.ID,
			AIProfileID: analyzeProfile.ID,
		}); err != nil {
			return err
		}
		if err := model.Create(txCtx, &models.AgentAIConfig{
			TenantID:    fix.tenantID,
			AgentID:     handoffAgent.ID,
			AIProfileID: handoffProfile.ID,
		}); err != nil {
			return err
		}

		analyzeInbox := models.Inbox{
			TenantID:         fix.tenantID,
			UUID:             str.UUID7(),
			Name:             "Analyze Inbox " + slug,
			Channel:          models.InboxChannelWhatsApp,
			Category:         models.InboxCategoryGeneral,
			DefaultAIAgentID: &aiAgent.ID,
			IsActive:         true,
		}
		if err := model.Create(txCtx, &analyzeInbox); err != nil {
			return err
		}
		fix.analyzeInbox = analyzeInbox

		handoffInbox := models.Inbox{
			TenantID:         fix.tenantID,
			UUID:             str.UUID7(),
			Name:             "Handoff Inbox " + slug,
			Channel:          models.InboxChannelWhatsApp,
			Category:         models.InboxCategoryGeneral,
			DefaultAIAgentID: &handoffAgent.ID,
			IsActive:         true,
		}
		if err := model.Create(txCtx, &handoffInbox); err != nil {
			return err
		}
		fix.handoffInbox = handoffInbox

		return nil
	}); err != nil {
		t.Fatalf("seed reconcile fixture %s: %v", slug, err)
	}

	return fix
}

func seedReconcileConversation(
	t *testing.T,
	ctx context.Context,
	fix aiTurnReconcileFixture,
	inboxID int64,
	assignedAgentID *int64,
	status string,
	aiPaused bool,
) models.Conversation {
	t.Helper()

	var conv models.Conversation
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		conv = models.Conversation{
			TenantID:        fix.tenantID,
			UUID:            str.UUID7(),
			InboxID:         inboxID,
			ContactID:       fix.contact.ID,
			AssignedAgentID: assignedAgentID,
			Status:          status,
			InteractionType: models.ConversationInteractionTypeDirectMessage,
			AIPaused:        aiPaused,
		}
		return model.Create(txCtx, &conv)
	}); err != nil {
		t.Fatalf("seed conversation: %v", err)
	}

	return conv
}

func seedReconcileMessage(
	t *testing.T,
	ctx context.Context,
	tenantID int64,
	conversationID int64,
	direction string,
	senderType string,
	body string,
	createdAt time.Time,
) models.Message {
	t.Helper()

	var msg models.Message
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		row, err := db.SelectOne[struct {
			ID int64 `db:"id"`
		}](txCtx, `
			INSERT INTO messages (
				tenant_id, uuid, conversation_id, direction, sender_type,
				body, delivery_status, channel_metadata, created_at, updated_at
			)
			VALUES (?, gen_random_uuid(), ?, ?, ?, ?, 'sent', '{}'::jsonb, ?, ?)
			RETURNING id
		`, tenantID, conversationID, direction, senderType, body, createdAt, createdAt)
		if err != nil {
			return err
		}
		msg, err = model.Query[models.Message]().WhereEq("id", row.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("seed message %q: %v", body, err)
	}

	return msg
}

func seedReconcileAttachment(
	t *testing.T,
	ctx context.Context,
	tenantID int64,
	conversationID int64,
	messageID int64,
	status string,
) {
	t.Helper()

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		att := models.Attachment{
			TenantID:         tenantID,
			UUID:             str.UUID7(),
			ConversationID:   conversationID,
			MessageID:        messageID,
			StorageDisk:      models.AttachmentStorageDiskLocal,
			StoragePath:      "",
			OriginalFilename: "photo.jpg",
			MimeType:         "image/jpeg",
			SizeBytes:        1024,
			Status:           status,
		}
		return model.Create(txCtx, &att)
	}); err != nil {
		t.Fatalf("seed attachment: %v", err)
	}
}

func seedAITurnLogWitness(
	t *testing.T,
	ctx context.Context,
	tenantID int64,
	conversationID int64,
	triggerMessageID int64,
	outcome string,
) {
	t.Helper()

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		entry := models.AITurnLog{
			TenantID:         tenantID,
			ConversationID:   conversationID,
			TriggerMessageID: &triggerMessageID,
			Outcome:          outcome,
			RetryCount:       models.AITurnLogRetryNone,
		}
		return model.Create(txCtx, &entry)
	}); err != nil {
		t.Fatalf("seed ai_turn_log (%s): %v", outcome, err)
	}
}

func TestReconcileMissedAITurnsForTenantFiltersWindowGraceWitnessAttachmentsAndEligibility(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	now := time.Date(2026, 12, 30, 1, 0, 0, 0, time.UTC)
	client.TravelTo(now)

	fix := seedAITurnReconcileFixture(t, ctx, "filters-main")
	otherTenant := seedAITurnReconcileFixture(t, ctx, "filters-other")

	// 1. Eligible orphaned inbound message inside [now-15m, now-120s].
	convEligible := seedReconcileConversation(t, ctx, fix, fix.analyzeInbox.ID, nil, models.ConversationStatusOpen, false)
	msgEligible := seedReconcileMessage(t, ctx, fix.tenantID, convEligible.ID, models.MessageDirectionInbound, models.MessageSenderTypeContact, "orphaned", now.Add(-3*time.Minute))

	// 2. Inside 120s grace period -> excluded.
	convGrace := seedReconcileConversation(t, ctx, fix, fix.analyzeInbox.ID, nil, models.ConversationStatusOpen, false)
	seedReconcileMessage(t, ctx, fix.tenantID, convGrace.ID, models.MessageDirectionInbound, models.MessageSenderTypeContact, "too-fresh", now.Add(-119*time.Second))

	// 3. Outside 15m lookback window -> excluded.
	convOld := seedReconcileConversation(t, ctx, fix, fix.analyzeInbox.ID, nil, models.ConversationStatusOpen, false)
	seedReconcileMessage(t, ctx, fix.tenantID, convOld.ID, models.MessageDirectionInbound, models.MessageSenderTypeContact, "too-old", now.Add(-16*time.Minute))

	// 4. Witnessed in ai_turn_logs across all outcomes -> all excluded.
	for _, outcome := range []string{
		models.AITurnLogOutcomeSent,
		models.AITurnLogOutcomeError,
		models.AITurnLogOutcomeSkippedPreturn,
		models.AITurnLogOutcomeDiscardedRace,
	} {
		convLogged := seedReconcileConversation(t, ctx, fix, fix.analyzeInbox.ID, nil, models.ConversationStatusOpen, false)
		msgLogged := seedReconcileMessage(t, ctx, fix.tenantID, convLogged.ID, models.MessageDirectionInbound, models.MessageSenderTypeContact, "logged-"+outcome, now.Add(-4*time.Minute))
		seedAITurnLogWitness(t, ctx, fix.tenantID, convLogged.ID, msgLogged.ID, outcome)
	}

	// 5. Pending attachment governed by media_policy = 'analyze_with_ai' -> excluded.
	convAnalyzePending := seedReconcileConversation(t, ctx, fix, fix.analyzeInbox.ID, nil, models.ConversationStatusOpen, false)
	msgAnalyzePending := seedReconcileMessage(t, ctx, fix.tenantID, convAnalyzePending.ID, models.MessageDirectionInbound, models.MessageSenderTypeContact, "pending-img", now.Add(-4*time.Minute))
	seedReconcileAttachment(t, ctx, fix.tenantID, convAnalyzePending.ID, msgAnalyzePending.ID, models.AttachmentStatusPending)

	// 6. Ready attachment governed by media_policy = 'analyze_with_ai' -> selected.
	convAnalyzeReady := seedReconcileConversation(t, ctx, fix, fix.analyzeInbox.ID, nil, models.ConversationStatusOpen, false)
	msgAnalyzeReady := seedReconcileMessage(t, ctx, fix.tenantID, convAnalyzeReady.ID, models.MessageDirectionInbound, models.MessageSenderTypeContact, "ready-img", now.Add(-4*time.Minute))
	seedReconcileAttachment(t, ctx, fix.tenantID, convAnalyzeReady.ID, msgAnalyzeReady.ID, models.AttachmentStatusReady)

	// 7. Pending attachment governed by media_policy = 'handoff_human' -> selected (does not wait for download).
	convHandoffPending := seedReconcileConversation(t, ctx, fix, fix.handoffInbox.ID, nil, models.ConversationStatusOpen, false)
	msgHandoffPending := seedReconcileMessage(t, ctx, fix.tenantID, convHandoffPending.ID, models.MessageDirectionInbound, models.MessageSenderTypeContact, "handoff-pending-img", now.Add(-4*time.Minute))
	seedReconcileAttachment(t, ctx, fix.tenantID, convHandoffPending.ID, msgHandoffPending.ID, models.AttachmentStatusPending)

	// 8. Coalesced earlier inbound message absorbed by a newer inbound message -> absorbed msg excluded.
	convCoalesced := seedReconcileConversation(t, ctx, fix, fix.analyzeInbox.ID, nil, models.ConversationStatusOpen, false)
	seedReconcileMessage(t, ctx, fix.tenantID, convCoalesced.ID, models.MessageDirectionInbound, models.MessageSenderTypeContact, "coalesced-1", now.Add(-5*time.Minute))
	seedReconcileMessage(t, ctx, fix.tenantID, convCoalesced.ID, models.MessageDirectionInbound, models.MessageSenderTypeContact, "coalesced-2-fresh", now.Add(-30*time.Second))

	// 9. Earlier inbound message with pending attachment in the same turn + newer inbound text message -> excluded under analyze_with_ai.
	convCoalescedPending := seedReconcileConversation(t, ctx, fix, fix.analyzeInbox.ID, nil, models.ConversationStatusOpen, false)
	msgCoalescedMedia := seedReconcileMessage(t, ctx, fix.tenantID, convCoalescedPending.ID, models.MessageDirectionInbound, models.MessageSenderTypeContact, "img-part", now.Add(-5*time.Minute))
	seedReconcileAttachment(t, ctx, fix.tenantID, convCoalescedPending.ID, msgCoalescedMedia.ID, models.AttachmentStatusPending)
	seedReconcileMessage(t, ctx, fix.tenantID, convCoalescedPending.ID, models.MessageDirectionInbound, models.MessageSenderTypeContact, "caption-part", now.Add(-4*time.Minute))

	// 10. Inbound message already followed by an outbound reply -> excluded.
	convAnswered := seedReconcileConversation(t, ctx, fix, fix.analyzeInbox.ID, nil, models.ConversationStatusOpen, false)
	seedReconcileMessage(t, ctx, fix.tenantID, convAnswered.ID, models.MessageDirectionInbound, models.MessageSenderTypeContact, "answered-in", now.Add(-5*time.Minute))
	seedReconcileMessage(t, ctx, fix.tenantID, convAnswered.ID, models.MessageDirectionOutbound, models.MessageSenderTypeSystem, "rejection-or-reply", now.Add(-4*time.Minute))

	// 11. Paused AI, resolved, or human-assigned -> excluded.
	convPaused := seedReconcileConversation(t, ctx, fix, fix.analyzeInbox.ID, nil, models.ConversationStatusOpen, true)
	seedReconcileMessage(t, ctx, fix.tenantID, convPaused.ID, models.MessageDirectionInbound, models.MessageSenderTypeContact, "paused", now.Add(-4*time.Minute))
	convResolved := seedReconcileConversation(t, ctx, fix, fix.analyzeInbox.ID, nil, models.ConversationStatusResolved, false)
	seedReconcileMessage(t, ctx, fix.tenantID, convResolved.ID, models.MessageDirectionInbound, models.MessageSenderTypeContact, "resolved", now.Add(-4*time.Minute))
	convHuman := seedReconcileConversation(t, ctx, fix, fix.analyzeInbox.ID, &fix.humanAgent.ID, models.ConversationStatusOpen, false)
	seedReconcileMessage(t, ctx, fix.tenantID, convHuman.ID, models.MessageDirectionInbound, models.MessageSenderTypeContact, "human", now.Add(-4*time.Minute))

	// 12. Other tenant's orphaned message -> isolated by tenant RLS.
	convOther := seedReconcileConversation(t, ctx, otherTenant, otherTenant.analyzeInbox.ID, nil, models.ConversationStatusOpen, false)
	msgOther := seedReconcileMessage(t, ctx, otherTenant.tenantID, convOther.ID, models.MessageDirectionInbound, models.MessageSenderTypeContact, "other-tenant", now.Add(-4*time.Minute))

	res, err := services.ReconcileMissedAITurnsForTenant(ctx, services.ReconcileMissedAITurnsInput{
		TenantID:        fix.tenantID,
		TenantUUID:      fix.tenantUUID,
		ReconcileWindow: 15 * time.Minute,
		GracePeriod:     120 * time.Second,
	})
	if err != nil {
		t.Fatalf("ReconcileMissedAITurnsForTenant failed: %v", err)
	}

	gotMsgIDs := make([]int64, 0, len(res.DispatchIntents))
	for _, intent := range res.DispatchIntents {
		if intent.Input.TenantID != fix.tenantID || intent.Input.TenantUUID != fix.tenantUUID {
			t.Fatalf("unexpected tenant in intent: %+v", intent.Input)
		}
		if intent.Input.TriggerMessageID == msgOther.ID {
			t.Fatalf("cross-tenant leak: got other tenant message %d", msgOther.ID)
		}
		gotMsgIDs = append(gotMsgIDs, intent.Input.TriggerMessageID)
	}

	wantMsgIDs := []int64{msgEligible.ID, msgAnalyzeReady.ID, msgHandoffPending.ID}
	if len(gotMsgIDs) != len(wantMsgIDs) {
		t.Fatalf("got intent message IDs = %v, want %v", gotMsgIDs, wantMsgIDs)
	}
	for i := range wantMsgIDs {
		if gotMsgIDs[i] != wantMsgIDs[i] {
			t.Fatalf("got intent message IDs = %v, want %v", gotMsgIDs, wantMsgIDs)
		}
	}
}

func TestReconcileMissedAITurnsForTenantBatchPaginationAndGuards(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	now := time.Date(2026, 12, 30, 1, 30, 0, 0, time.UTC)
	client.TravelTo(now)

	fix := seedAITurnReconcileFixture(t, ctx, "batch-guards")

	var wantIDs []int64
	for i := range 5 {
		conv := seedReconcileConversation(t, ctx, fix, fix.analyzeInbox.ID, nil, models.ConversationStatusOpen, false)
		msg := seedReconcileMessage(t, ctx, fix.tenantID, conv.ID, models.MessageDirectionInbound, models.MessageSenderTypeContact, fmt.Sprintf("orphan-%d", i), now.Add(-3*time.Minute))
		wantIDs = append(wantIDs, msg.ID)
	}

	res, err := services.ReconcileMissedAITurnsForTenant(ctx, services.ReconcileMissedAITurnsInput{
		TenantID:        fix.tenantID,
		TenantUUID:      fix.tenantUUID,
		ReconcileWindow: 15 * time.Minute,
		GracePeriod:     120 * time.Second,
		BatchSize:       2,
	})
	if err != nil {
		t.Fatalf("batched ReconcileMissedAITurnsForTenant failed: %v", err)
	}
	if len(res.DispatchIntents) != len(wantIDs) {
		t.Fatalf("len(intents) = %d, want %d", len(res.DispatchIntents), len(wantIDs))
	}
	for i, wantID := range wantIDs {
		if res.DispatchIntents[i].Input.TriggerMessageID != wantID {
			t.Fatalf("intents[%d].TriggerMessageID = %d, want %d", i, res.DispatchIntents[i].Input.TriggerMessageID, wantID)
		}
	}

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		_, txErr := services.ReconcileMissedAITurnsForTenant(txCtx, services.ReconcileMissedAITurnsInput{
			TenantID:        fix.tenantID,
			TenantUUID:      fix.tenantUUID,
			ReconcileWindow: 15 * time.Minute,
			GracePeriod:     120 * time.Second,
		})
		if txErr == nil {
			t.Fatal("expected error when called inside active transaction")
		}
		return nil
	}); err != nil {
		t.Fatalf("transaction guard check: %v", err)
	}

	for _, bad := range []services.ReconcileMissedAITurnsInput{
		{TenantID: 0, TenantUUID: fix.tenantUUID, ReconcileWindow: time.Minute, GracePeriod: time.Second},
		{TenantID: fix.tenantID, TenantUUID: "   ", ReconcileWindow: time.Minute, GracePeriod: time.Second},
		{TenantID: fix.tenantID, TenantUUID: fix.tenantUUID, ReconcileWindow: 0, GracePeriod: time.Second},
		{TenantID: fix.tenantID, TenantUUID: fix.tenantUUID, ReconcileWindow: time.Minute, GracePeriod: 0},
	} {
		if _, err := services.ReconcileMissedAITurnsForTenant(ctx, bad); err == nil {
			t.Fatalf("expected validation error for input %+v", bad)
		}
	}
}
