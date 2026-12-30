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

type inactivityTenantFixture struct {
	tenantID   int64
	tenantUUID string
	inbox      models.Inbox
	contact    models.Contact
	agent      models.Agent
}

func seedInactivityTenant(t *testing.T, ctx context.Context, slug string, isActive bool) inactivityTenantFixture {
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
	`, "Tenant "+slug, slug, isActive)
	if err != nil {
		t.Fatalf("insert tenant %s: %v", slug, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	user := models.User{
		Name:     "Agent User " + slug,
		Email:    "inactivity-" + slug + "@example.test",
		Password: "hashed-password",
	}
	if err := model.Create(ctx, &user); err != nil {
		t.Fatalf("create user: %v", err)
	}

	var fix inactivityTenantFixture
	fix.tenantID = tenantRow.ID
	fix.tenantUUID = tenantRow.UUID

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

		fix.inbox = inb
		fix.contact = contact
		fix.agent = ag
		return nil
	}); err != nil {
		t.Fatalf("seed inactivity tenant %s: %v", slug, err)
	}

	return fix
}

func insertTestConversation(
	t *testing.T,
	ctx context.Context,
	fix inactivityTenantFixture,
	status string,
	assignedAgentID *int64,
	lastMessageAt *time.Time,
	createdAt time.Time,
	updatedAt time.Time,
	unreadCount int,
) models.Conversation {
	t.Helper()

	var conv models.Conversation
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		row, err := db.SelectOne[struct {
			ID   int64  `db:"id"`
			UUID string `db:"uuid"`
		}](txCtx, `
			INSERT INTO conversations (
				tenant_id, uuid, inbox_id, contact_id, assigned_agent_id,
				status, interaction_type, last_message_at, unread_count,
				created_at, updated_at
			)
			VALUES (?, gen_random_uuid(), ?, ?, ?, ?, 'direct_message', ?, ?, ?, ?)
			RETURNING id, uuid::text AS uuid
		`,
			fix.tenantID,
			fix.inbox.ID,
			fix.contact.ID,
			assignedAgentID,
			status,
			lastMessageAt,
			unreadCount,
			createdAt,
			updatedAt,
		)
		if err != nil {
			return err
		}

		conv, err = model.Query[models.Conversation]().
			WhereEq("tenant_id", fix.tenantID).
			WhereEq("id", row.ID).
			First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("insert test conversation: %v", err)
	}

	return conv
}

func TestListActiveWebhookTenantsFiltersInactiveAndOrdersDeterministically(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	active1 := seedInactivityTenant(t, ctx, "active-1", true)
	_ = seedInactivityTenant(t, ctx, "inactive-2", false)
	active3 := seedInactivityTenant(t, ctx, "active-3", true)

	got, err := services.ListActiveWebhookTenants(ctx)
	if err != nil {
		t.Fatalf("ListActiveWebhookTenants err = %v", err)
	}

	if len(got) != 2 {
		t.Fatalf("ListActiveWebhookTenants len = %d, want 2: %+v", len(got), got)
	}
	if got[0].TenantID != active1.tenantID || got[0].TenantUUID != active1.tenantUUID {
		t.Fatalf("got[0] = %+v, want (%d, %s)", got[0], active1.tenantID, active1.tenantUUID)
	}
	if got[1].TenantID != active3.tenantID || got[1].TenantUUID != active3.tenantUUID {
		t.Fatalf("got[1] = %+v, want (%d, %s)", got[1], active3.tenantID, active3.tenantUUID)
	}
}

func TestCloseAbandonedConversationsForTenantSelectionCoalesceBatchesAndIsolation(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	now := time.Date(2026, 12, 29, 18, 0, 0, 0, time.UTC)
	client.TravelTo(now)

	abandonedAfter := 24 * time.Hour
	staleTS := now.Add(-25 * time.Hour)
	boundaryTS := now.Add(-24 * time.Hour)
	recentTS := now.Add(-23 * time.Hour)

	tenantA := seedInactivityTenant(t, ctx, "tenant-a", true)
	tenantB := seedInactivityTenant(t, ctx, "tenant-b", true)

	// Eligible 1: open, last_message_at stale, assigned human agent.
	staleWithLastMsg := insertTestConversation(t, ctx, tenantA, models.ConversationStatusOpen, &tenantA.agent.ID, &staleTS, staleTS.Add(-time.Hour), recentTS, 3)
	// Eligible 2: open, last_message_at IS NULL, created_at at cutoff boundary, updated_at very recent (must NOT spare it).
	staleNullLastMsg := insertTestConversation(t, ctx, tenantA, models.ConversationStatusOpen, nil, nil, boundaryTS, now.Add(-5*time.Minute), 1)
	// Eligible 3-5: extra stale conversations to exercise multi-batch loop (BatchSize = 2).
	extra1 := insertTestConversation(t, ctx, tenantA, models.ConversationStatusOpen, nil, &staleTS, staleTS, staleTS, 0)
	extra2 := insertTestConversation(t, ctx, tenantA, models.ConversationStatusOpen, nil, &staleTS, staleTS, staleTS, 0)
	extra3 := insertTestConversation(t, ctx, tenantA, models.ConversationStatusOpen, nil, &staleTS, staleTS, staleTS, 0)

	// Ineligible: open with recent last_message_at even though created_at is stale.
	freshLastMsg := insertTestConversation(t, ctx, tenantA, models.ConversationStatusOpen, nil, &recentTS, staleTS, recentTS, 2)
	// Ineligible: already resolved and already abandoned.
	resolvedStale := insertTestConversation(t, ctx, tenantA, models.ConversationStatusResolved, nil, &staleTS, staleTS, staleTS, 0)
	abandonedStale := insertTestConversation(t, ctx, tenantA, models.ConversationStatusAbandoned, nil, &staleTS, staleTS, staleTS, 0)

	// Tenant B eligible conversation must remain untouched when closing Tenant A.
	tenantBStale := insertTestConversation(t, ctx, tenantB, models.ConversationStatusOpen, nil, &staleTS, staleTS, staleTS, 1)

	res, err := services.CloseAbandonedConversationsForTenant(ctx, services.CloseAbandonedInput{
		TenantID:       tenantA.tenantID,
		TenantUUID:     tenantA.tenantUUID,
		AbandonedAfter: abandonedAfter,
		BatchSize:      2,
	})
	if err != nil {
		t.Fatalf("CloseAbandonedConversationsForTenant err = %v", err)
	}

	if len(res.Closed) != 5 {
		t.Fatalf("closed count = %d, want 5", len(res.Closed))
	}

	wantClosedUUIDs := []string{
		staleWithLastMsg.UUID,
		staleNullLastMsg.UUID,
		extra1.UUID,
		extra2.UUID,
		extra3.UUID,
	}
	for i, item := range res.Closed {
		if item.ConversationUUID != wantClosedUUIDs[i] {
			t.Fatalf("closed[%d].ConversationUUID = %s, want %s", i, item.ConversationUUID, wantClosedUUIDs[i])
		}
		ev := item.ConversationUpdated
		if ev.Status != models.ConversationStatusAbandoned || ev.PreviousStatus != models.ConversationStatusOpen {
			t.Fatalf("closed[%d] status = (%s -> %s), want (open -> abandoned)", i, ev.PreviousStatus, ev.Status)
		}
		if len(ev.UpdatedFields) != 1 || ev.UpdatedFields[0] != "status" {
			t.Fatalf("closed[%d] UpdatedFields = %v, want [status]", i, ev.UpdatedFields)
		}
		if !ev.UpdatedAt.Equal(now) {
			t.Fatalf("closed[%d] UpdatedAt = %v, want %v", i, ev.UpdatedAt, now)
		}
		if item.SystemNote.Direction != models.MessageDirectionInternalNote ||
			item.SystemNote.SenderType != models.MessageSenderTypeSystem ||
			item.SystemNote.SenderAgentID != nil {
			t.Fatalf("closed[%d] invalid system note: %+v", i, item.SystemNote)
		}
		assertInactivitySystemNoteMetadata(t, item.SystemNote)
	}

	if res.Closed[0].ConversationUpdated.UnreadCount != 3 {
		t.Fatalf("closed[0].UnreadCount = %d, want 3", res.Closed[0].ConversationUpdated.UnreadCount)
	}
	if res.Closed[0].ConversationUpdated.AgentUUID != tenantA.agent.UUID || res.Closed[0].ConversationUpdated.AgentKind != models.AgentKindHuman {
		t.Fatalf("closed[0] agent = (%s, %s), want (%s, human)", res.Closed[0].ConversationUpdated.AgentUUID, res.Closed[0].ConversationUpdated.AgentKind, tenantA.agent.UUID)
	}

	// Verify DB state inside tenant A and tenant B.
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantA.tenantID, func(txCtx context.Context) error {
		for _, id := range []int64{staleWithLastMsg.ID, staleNullLastMsg.ID, extra1.ID, extra2.ID, extra3.ID} {
			c, err := model.Query[models.Conversation]().WhereEq("id", id).First(txCtx)
			if err != nil {
				return err
			}
			if c.Status != models.ConversationStatusAbandoned {
				t.Fatalf("conversation %d status = %s, want abandoned", id, c.Status)
			}
			notes, err := model.Query[models.Message]().
				WhereEq("conversation_id", id).
				WhereEq("direction", models.MessageDirectionInternalNote).
				Get(txCtx)
			if err != nil {
				return err
			}
			if len(notes) != 1 || notes[0].SenderType != models.MessageSenderTypeSystem {
				t.Fatalf("conversation %d notes = %+v, want 1 system note", id, notes)
			}
			assertInactivitySystemNoteMetadata(t, notes[0])
		}

		freshReloaded, err := model.Query[models.Conversation]().WhereEq("id", freshLastMsg.ID).First(txCtx)
		if err != nil {
			return err
		}
		if freshReloaded.Status != models.ConversationStatusOpen {
			t.Fatalf("fresh conversation status = %s, want open", freshReloaded.Status)
		}

		resolvedReloaded, err := model.Query[models.Conversation]().WhereEq("id", resolvedStale.ID).First(txCtx)
		if err != nil {
			return err
		}
		if resolvedReloaded.Status != models.ConversationStatusResolved {
			t.Fatalf("resolved conversation status = %s, want resolved", resolvedReloaded.Status)
		}

		abandonedNotes, err := model.Query[models.Message]().
			WhereEq("conversation_id", abandonedStale.ID).
			WhereEq("direction", models.MessageDirectionInternalNote).
			Get(txCtx)
		if err != nil {
			return err
		}
		if len(abandonedNotes) != 0 {
			t.Fatalf("already-abandoned conversation unexpectedly received notes: %+v", abandonedNotes)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify tenant A state: %v", err)
	}

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantB.tenantID, func(txCtx context.Context) error {
		bReloaded, err := model.Query[models.Conversation]().WhereEq("id", tenantBStale.ID).First(txCtx)
		if err != nil {
			return err
		}
		if bReloaded.Status != models.ConversationStatusOpen {
			t.Fatalf("tenant B conversation status = %s, want open", bReloaded.Status)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify tenant B state: %v", err)
	}
}

func TestCloseAbandonedConversationsForTenantGuards(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	cases := []struct {
		name  string
		ctx   context.Context
		input services.CloseAbandonedInput
	}{
		{
			name: "nil context",
			ctx:  nil,
			input: services.CloseAbandonedInput{
				TenantID:       1,
				TenantUUID:     str.UUID7(),
				AbandonedAfter: time.Hour,
			},
		},
		{
			name: "non-positive tenant id",
			ctx:  ctx,
			input: services.CloseAbandonedInput{
				TenantID:       0,
				TenantUUID:     str.UUID7(),
				AbandonedAfter: time.Hour,
			},
		},
		{
			name: "blank tenant uuid",
			ctx:  ctx,
			input: services.CloseAbandonedInput{
				TenantID:       1,
				TenantUUID:     "  ",
				AbandonedAfter: time.Hour,
			},
		},
		{
			name: "non-positive abandoned_after",
			ctx:  ctx,
			input: services.CloseAbandonedInput{
				TenantID:       1,
				TenantUUID:     str.UUID7(),
				AbandonedAfter: 0,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := services.CloseAbandonedConversationsForTenant(tc.ctx, tc.input); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := services.CloseAbandonedConversationsForTenant(txCtx, services.CloseAbandonedInput{
			TenantID:       1,
			TenantUUID:     str.UUID7(),
			AbandonedAfter: time.Hour,
		}); err == nil {
			t.Fatal("expected error when called inside active transaction, got nil")
		}
		return nil
	}); err != nil {
		t.Fatalf("transaction guard test err = %v", err)
	}
}

func assertInactivitySystemNoteMetadata(t *testing.T, note models.Message) {
	t.Helper()

	if note.Body != services.InactivityAbandonedNoteBody {
		t.Fatalf("note.Body = %q, want %q", note.Body, services.InactivityAbandonedNoteBody)
	}

	meta := note.ChannelMetadata.V
	if meta["automation_event"] != "inactivity_abandoned" {
		t.Fatalf("automation_event = %v, want %q", meta["automation_event"], "inactivity_abandoned")
	}
	if meta["previous_status"] != models.ConversationStatusOpen {
		t.Fatalf("previous_status = %v, want %q", meta["previous_status"], models.ConversationStatusOpen)
	}
	if meta["system_event"] != models.SystemEventInactivityAbandoned {
		t.Fatalf("raw system_event = %v, want %q", meta["system_event"], models.SystemEventInactivityAbandoned)
	}
	if _, exists := meta["system_params"]; exists {
		t.Fatalf("unexpected system_params in inactivity note metadata: %v", meta["system_params"])
	}

	gotEvent, gotParams := models.ExtractSystemEvent(meta)
	if gotEvent == nil || *gotEvent != models.SystemEventInactivityAbandoned {
		t.Fatalf("ExtractSystemEvent code = %v, want %q", gotEvent, models.SystemEventInactivityAbandoned)
	}
	if len(gotParams) != 0 {
		t.Fatalf("ExtractSystemEvent params = %v, want empty map", gotParams)
	}
}
