package services_test

import (
	"context"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/models"
	"app/services"
	"app/tests"
)

type outboundRecoveryFixture struct {
	tenantID   int64
	tenantUUID string
	inbox      models.Inbox
	contact    models.Contact
	agent      models.Agent
	conv       models.Conversation
}

func seedOutboundRecoveryTenant(t *testing.T, ctx context.Context, slug string, isActive bool) outboundRecoveryFixture {
	t.Helper()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	tenantRow, err := db.SelectOne[struct {
		ID   int64  `db:"id"`
		UUID string `db:"uuid"`
	}](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', ?, NOW(), NOW())
		RETURNING id, uuid
	`, "Outbound Recovery Tenant "+slug, slug, isActive)
	if err != nil {
		t.Fatalf("insert tenant %s: %v", slug, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	user := models.User{
		Name:     "Outbound Agent User " + slug,
		Email:    "outbound-recovery-" + slug + "@example.test",
		Password: "hashed-password",
	}
	if err := model.Create(ctx, &user); err != nil {
		t.Fatalf("create user: %v", err)
	}

	fix := outboundRecoveryFixture{
		tenantID:   tenantRow.ID,
		tenantUUID: tenantRow.UUID,
	}

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		inb := models.Inbox{
			TenantID: fix.tenantID,
			UUID:     str.UUID7(),
			Name:     "Inbox " + slug,
			Channel:  models.InboxChannelWhatsApp,
			Category: models.InboxCategoryGeneral,
			IsActive: true,
		}
		if err := model.Create(txCtx, &inb); err != nil {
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

		tu := models.TenantUser{
			TenantID:     fix.tenantID,
			UserID:       user.ID,
			Role:         "agent",
			Availability: "online",
		}
		if err := model.Create(txCtx, &tu); err != nil {
			return err
		}

		ag := models.Agent{
			TenantID:    fix.tenantID,
			UUID:        str.UUID7(),
			UserID:      &user.ID,
			Kind:        models.AgentKindHuman,
			DisplayName: "Agent " + slug,
			IsActive:    true,
		}
		if err := model.Create(txCtx, &ag); err != nil {
			return err
		}

		exp := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
		conv := models.Conversation{
			TenantID:                 fix.tenantID,
			UUID:                     str.UUID7(),
			InboxID:                  inb.ID,
			ContactID:                contact.ID,
			AssignedAgentID:          &ag.ID,
			Status:                   models.ConversationStatusOpen,
			InteractionType:          models.ConversationInteractionTypeDirectMessage,
			MessagingWindowExpiresAt: &exp,
		}
		if err := model.Create(txCtx, &conv); err != nil {
			return err
		}

		fix.inbox = inb
		fix.contact = contact
		fix.agent = ag
		fix.conv = conv
		return nil
	}); err != nil {
		t.Fatalf("seed outbound recovery tenant %s: %v", slug, err)
	}

	return fix
}

func insertOutboundRecoveryMessage(
	t *testing.T,
	ctx context.Context,
	fix outboundRecoveryFixture,
	direction string,
	senderType string,
	senderAgentID *int64,
	status string,
	attempts int64,
	lastError *string,
	body string,
	updatedAt time.Time,
) models.Message {
	t.Helper()

	var msg models.Message
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		createdAt := updatedAt.Add(-time.Minute)
		row, err := db.SelectOne[struct {
			ID int64 `db:"id"`
		}](txCtx, `
			INSERT INTO messages (
				tenant_id, uuid, conversation_id, direction, sender_type,
				sender_agent_id, body, delivery_status, channel_metadata,
				attempts, last_error, created_at, updated_at
			)
			VALUES (?, gen_random_uuid(), ?, ?, ?, ?, ?, ?, '{}'::jsonb, ?, ?, ?, ?)
			RETURNING id
		`,
			fix.tenantID,
			fix.conv.ID,
			direction,
			senderType,
			senderAgentID,
			body,
			status,
			attempts,
			lastError,
			createdAt,
			updatedAt,
		)
		if err != nil {
			return err
		}

		msg, err = model.Query[models.Message]().
			WhereEq("tenant_id", fix.tenantID).
			WhereEq("id", row.ID).
			First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("insert test message: %v", err)
	}

	return msg
}

func TestRecoverStuckOutboundMessagesForTenantBatchesExhaustionAndIsolation(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	now := time.Date(2026, 12, 29, 22, 0, 0, 0, time.UTC)
	client.TravelTo(now)

	timeout := 5 * time.Minute
	expiredTS := now.Add(-6 * time.Minute)
	boundaryTS := now.Add(-5 * time.Minute)
	freshTS := now.Add(-4 * time.Minute)

	tenantA := seedOutboundRecoveryTenant(t, ctx, "rec-a", true)
	tenantB := seedOutboundRecoveryTenant(t, ctx, "rec-b", true)

	// Eligible for re-queue: attempts=1 < 3, expired.
	rec1 := insertOutboundRecoveryMessage(t, ctx, tenantA, models.MessageDirectionOutbound, models.MessageSenderTypeAgent, &tenantA.agent.ID, models.MessageDeliveryStatusProcessing, 1, nil, "recover-1", expiredTS)
	// Eligible for re-queue at exact timeout boundary: attempts=2 < 3.
	rec2 := insertOutboundRecoveryMessage(t, ctx, tenantA, models.MessageDirectionOutbound, models.MessageSenderTypeSystem, nil, models.MessageDeliveryStatusProcessing, 2, nil, "recover-2", boundaryTS)

	// Exhausted at cap (attempts=3 >= 3) with sensitive prior last_error that must NOT be copied.
	priorErr := "raw upstream token=secret-value-123"
	exh1 := insertOutboundRecoveryMessage(t, ctx, tenantA, models.MessageDirectionOutbound, models.MessageSenderTypeAgent, &tenantA.agent.ID, models.MessageDeliveryStatusProcessing, 3, &priorErr, "exhausted-1", expiredTS)

	// Attach a ready attachment to exh1 to verify MessageSent carries sanitized attachment metadata.
	var exhAtt models.Attachment
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantA.tenantID, func(txCtx context.Context) error {
		exhAtt = models.Attachment{
			TenantID:         tenantA.tenantID,
			UUID:             str.UUID7(),
			ConversationID:   tenantA.conv.ID,
			MessageID:        exh1.ID,
			StorageDisk:      models.AttachmentStorageDiskLocal,
			StoragePath:      "tenants/1/conversations/1/secret.pdf",
			OriginalFilename: "invoice.pdf",
			MimeType:         "application/pdf",
			SizeBytes:        2048,
			Status:           models.AttachmentStatusReady,
		}
		return model.Create(txCtx, &exhAtt)
	}); err != nil {
		t.Fatalf("create attachment: %v", err)
	}

	// Exhausted above cap (attempts=4 >= 3) and extra recoverable to exercise BatchSize=2 across 3 batches.
	exh2 := insertOutboundRecoveryMessage(t, ctx, tenantA, models.MessageDirectionOutbound, models.MessageSenderTypeSystem, nil, models.MessageDeliveryStatusProcessing, 4, nil, "exhausted-2", expiredTS)
	rec3 := insertOutboundRecoveryMessage(t, ctx, tenantA, models.MessageDirectionOutbound, models.MessageSenderTypeAgent, &tenantA.agent.ID, models.MessageDeliveryStatusProcessing, 0, nil, "recover-3", expiredTS)

	// Ineligible messages in tenant A:
	freshProcessing := insertOutboundRecoveryMessage(t, ctx, tenantA, models.MessageDirectionOutbound, models.MessageSenderTypeAgent, &tenantA.agent.ID, models.MessageDeliveryStatusProcessing, 1, nil, "fresh", freshTS)
	alreadyPending := insertOutboundRecoveryMessage(t, ctx, tenantA, models.MessageDirectionOutbound, models.MessageSenderTypeAgent, &tenantA.agent.ID, models.MessageDeliveryStatusPending, 1, nil, "pending", expiredTS)
	alreadySent := insertOutboundRecoveryMessage(t, ctx, tenantA, models.MessageDirectionOutbound, models.MessageSenderTypeAgent, &tenantA.agent.ID, models.MessageDeliveryStatusSent, 1, nil, "sent", expiredTS)
	alreadyFailed := insertOutboundRecoveryMessage(t, ctx, tenantA, models.MessageDirectionOutbound, models.MessageSenderTypeAgent, &tenantA.agent.ID, models.MessageDeliveryStatusFailed, 3, &priorErr, "failed", expiredTS)
	inboundMsg := insertOutboundRecoveryMessage(t, ctx, tenantA, models.MessageDirectionInbound, models.MessageSenderTypeContact, nil, models.MessageDeliveryStatusProcessing, 3, nil, "inbound", expiredTS)

	// Tenant B stuck message must remain untouched when recovering Tenant A.
	tenantBStuck := insertOutboundRecoveryMessage(t, ctx, tenantB, models.MessageDirectionOutbound, models.MessageSenderTypeAgent, &tenantB.agent.ID, models.MessageDeliveryStatusProcessing, 1, nil, "tenant-b", expiredTS)

	res, err := services.RecoverStuckOutboundMessagesForTenant(ctx, services.RecoverOutboundInput{
		TenantID:            tenantA.tenantID,
		TenantUUID:          tenantA.tenantUUID,
		ProcessingTimeout:   timeout,
		MaxRecoveryAttempts: 3,
		BatchSize:           2,
	})
	if err != nil {
		t.Fatalf("RecoverStuckOutboundMessagesForTenant err = %v", err)
	}

	if len(res.DispatchIntents) != 3 {
		t.Fatalf("dispatch intents = %d, want 3: %+v", len(res.DispatchIntents), res.DispatchIntents)
	}
	wantIntentIDs := []int64{rec1.ID, rec2.ID, rec3.ID}
	for i, intent := range res.DispatchIntents {
		if intent.TenantID != tenantA.tenantID || intent.TenantUUID != tenantA.tenantUUID || intent.MessageID != wantIntentIDs[i] {
			t.Fatalf("intent[%d] = %+v, want tenant=%d uuid=%s msg=%d", i, intent, tenantA.tenantID, tenantA.tenantUUID, wantIntentIDs[i])
		}
	}

	if len(res.Exhausted) != 2 {
		t.Fatalf("exhausted = %d, want 2: %+v", len(res.Exhausted), res.Exhausted)
	}
	if res.Exhausted[0].MessageID != exh1.ID || res.Exhausted[1].MessageID != exh2.ID {
		t.Fatalf("exhausted IDs = [%d, %d], want [%d, %d]", res.Exhausted[0].MessageID, res.Exhausted[1].MessageID, exh1.ID, exh2.ID)
	}

	ev1 := res.Exhausted[0].MessageSent
	if ev1.TenantUUID != tenantA.tenantUUID ||
		ev1.ConversationUUID != tenantA.conv.UUID ||
		ev1.InboxUUID != tenantA.inbox.UUID ||
		ev1.ContactUUID != tenantA.contact.UUID ||
		ev1.MessageUUID != exh1.UUID ||
		ev1.Channel != models.InboxChannelWhatsApp ||
		ev1.Direction != models.MessageDirectionOutbound ||
		ev1.SenderType != models.MessageSenderTypeAgent ||
		ev1.AgentUUID != tenantA.agent.UUID ||
		ev1.AgentKind != models.AgentKindHuman ||
		ev1.DeliveryStatus != models.MessageDeliveryStatusFailed ||
		ev1.Body != "exhausted-1" {
		t.Fatalf("unexpected exhausted[0] MessageSent: %+v", ev1)
	}
	if len(ev1.Attachments) != 1 || ev1.Attachments[0].UUID != exhAtt.UUID || ev1.Attachments[0].OriginalFilename != "invoice.pdf" {
		t.Fatalf("unexpected exhausted[0] attachments: %+v", ev1.Attachments)
	}

	// Verify DB state in Tenant A and Tenant B.
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantA.tenantID, func(txCtx context.Context) error {
		for _, tc := range []struct {
			id         int64
			wantStatus string
			wantAtt    int64
			wantErr    *string
		}{
			{rec1.ID, models.MessageDeliveryStatusPending, 1, nil},
			{rec2.ID, models.MessageDeliveryStatusPending, 2, nil},
			{rec3.ID, models.MessageDeliveryStatusPending, 0, nil},
			{exh1.ID, models.MessageDeliveryStatusFailed, 3, ptrStr(services.OutboundProcessingTimeoutError)},
			{exh2.ID, models.MessageDeliveryStatusFailed, 4, ptrStr(services.OutboundProcessingTimeoutError)},
			{freshProcessing.ID, models.MessageDeliveryStatusProcessing, 1, nil},
			{alreadyPending.ID, models.MessageDeliveryStatusPending, 1, nil},
			{alreadySent.ID, models.MessageDeliveryStatusSent, 1, nil},
			{alreadyFailed.ID, models.MessageDeliveryStatusFailed, 3, &priorErr},
			{inboundMsg.ID, models.MessageDeliveryStatusProcessing, 3, nil},
		} {
			got, err := model.Query[models.Message]().WhereEq("id", tc.id).First(txCtx)
			if err != nil {
				return err
			}
			if got.DeliveryStatus != tc.wantStatus {
				t.Fatalf("msg %d status = %s, want %s", tc.id, got.DeliveryStatus, tc.wantStatus)
			}
			if got.Attempts != tc.wantAtt {
				t.Fatalf("msg %d attempts = %d, want %d", tc.id, got.Attempts, tc.wantAtt)
			}
			if tc.wantErr == nil && got.LastError != nil {
				t.Fatalf("msg %d last_error = %q, want nil", tc.id, *got.LastError)
			}
			if tc.wantErr != nil && (got.LastError == nil || *got.LastError != *tc.wantErr) {
				t.Fatalf("msg %d last_error = %v, want %q", tc.id, got.LastError, *tc.wantErr)
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("verify tenant A state: %v", err)
	}

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantB.tenantID, func(txCtx context.Context) error {
		gotB, err := model.Query[models.Message]().WhereEq("id", tenantBStuck.ID).First(txCtx)
		if err != nil {
			return err
		}
		if gotB.DeliveryStatus != models.MessageDeliveryStatusProcessing {
			t.Fatalf("tenant B msg status = %s, want processing", gotB.DeliveryStatus)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify tenant B state: %v", err)
	}
}

func TestRecoverStuckOutboundMessagesForTenantGuards(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	cases := []struct {
		name  string
		ctx   context.Context
		input services.RecoverOutboundInput
	}{
		{
			name: "nil context",
			ctx:  nil,
			input: services.RecoverOutboundInput{
				TenantID:            1,
				TenantUUID:          str.UUID7(),
				ProcessingTimeout:   5 * time.Minute,
				MaxRecoveryAttempts: 3,
			},
		},
		{
			name: "non-positive tenant id",
			ctx:  ctx,
			input: services.RecoverOutboundInput{
				TenantID:            0,
				TenantUUID:          str.UUID7(),
				ProcessingTimeout:   5 * time.Minute,
				MaxRecoveryAttempts: 3,
			},
		},
		{
			name: "blank tenant uuid",
			ctx:  ctx,
			input: services.RecoverOutboundInput{
				TenantID:            1,
				TenantUUID:          "  ",
				ProcessingTimeout:   5 * time.Minute,
				MaxRecoveryAttempts: 3,
			},
		},
		{
			name: "non-positive processing timeout",
			ctx:  ctx,
			input: services.RecoverOutboundInput{
				TenantID:            1,
				TenantUUID:          str.UUID7(),
				ProcessingTimeout:   0,
				MaxRecoveryAttempts: 3,
			},
		},
		{
			name: "max recovery attempts less than 1",
			ctx:  ctx,
			input: services.RecoverOutboundInput{
				TenantID:            1,
				TenantUUID:          str.UUID7(),
				ProcessingTimeout:   5 * time.Minute,
				MaxRecoveryAttempts: 0,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := services.RecoverStuckOutboundMessagesForTenant(tc.ctx, tc.input); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := services.RecoverStuckOutboundMessagesForTenant(txCtx, services.RecoverOutboundInput{
			TenantID:            1,
			TenantUUID:          str.UUID7(),
			ProcessingTimeout:   5 * time.Minute,
			MaxRecoveryAttempts: 3,
		}); err == nil {
			t.Fatal("expected error when called inside active transaction, got nil")
		}
		return nil
	}); err != nil {
		t.Fatalf("transaction guard test err = %v", err)
	}
}

func ptrStr(v string) *string {
	return &v
}
