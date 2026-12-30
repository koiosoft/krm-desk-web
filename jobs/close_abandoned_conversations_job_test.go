package jobs_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/conversation"
	"app/jobs"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

type jobInactivityFixture struct {
	tenantID   int64
	tenantUUID string
	inbox      models.Inbox
	contact    models.Contact
}

func seedJobInactivityTenant(t *testing.T, ctx context.Context, slug string, isActive bool) jobInactivityFixture {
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
	`, "Job Tenant "+slug, slug, isActive)
	if err != nil {
		t.Fatalf("insert tenant %s: %v", slug, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	fix := jobInactivityFixture{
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
		fix.inbox = inb
		fix.contact = contact
		return nil
	}); err != nil {
		t.Fatalf("seed job inactivity tenant %s: %v", slug, err)
	}

	return fix
}

func seedJobInactivityConversation(
	t *testing.T,
	ctx context.Context,
	fix jobInactivityFixture,
	lastMessageAt *time.Time,
	createdAt time.Time,
) models.Conversation {
	t.Helper()

	var conv models.Conversation
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		row, err := db.SelectOne[struct {
			ID int64 `db:"id"`
		}](txCtx, `
			INSERT INTO conversations (
				tenant_id, uuid, inbox_id, contact_id,
				status, interaction_type, last_message_at, unread_count,
				created_at, updated_at
			)
			VALUES (?, gen_random_uuid(), ?, ?, 'open', 'direct_message', ?, 2, ?, ?)
			RETURNING id
		`, fix.tenantID, fix.inbox.ID, fix.contact.ID, lastMessageAt, createdAt, createdAt)
		if err != nil {
			return err
		}

		conv, err = model.Query[models.Conversation]().
			WhereEq("tenant_id", fix.tenantID).
			WhereEq("id", row.ID).
			First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("seed job conversation: %v", err)
	}

	return conv
}

type failForTenantBroadcaster struct {
	*ws.RecordingBroadcaster
	failTenantUUID string
	failErr        error
}

func (b *failForTenantBroadcaster) PublishConversationUpdated(ctx context.Context, ev conversation.ConversationUpdated) error {
	if ev.TenantUUID == b.failTenantUUID {
		return b.failErr
	}
	return b.RecordingBroadcaster.PublishConversationUpdated(ctx, ev)
}

func TestCloseAbandonedConversationsJobEnumeratesActiveTenantsAndPublishesPostCommit(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AUTOMATION_ABANDONED_AFTER_HOURS": "12",
	}))
	ctx := client.Context()

	now := time.Date(2026, 12, 29, 20, 0, 0, 0, time.UTC)
	client.TravelTo(now)

	stale13h := now.Add(-13 * time.Hour)
	fresh6h := now.Add(-6 * time.Hour)

	active1 := seedJobInactivityTenant(t, ctx, "job-active-1", true)
	active2 := seedJobInactivityTenant(t, ctx, "job-active-2", true)
	inactive := seedJobInactivityTenant(t, ctx, "job-inactive", false)

	c1Stale := seedJobInactivityConversation(t, ctx, active1, &stale13h, stale13h)
	c1Fresh := seedJobInactivityConversation(t, ctx, active1, &fresh6h, stale13h)
	c2Stale := seedJobInactivityConversation(t, ctx, active2, nil, stale13h)
	c3Stale := seedJobInactivityConversation(t, ctx, inactive, &stale13h, stale13h)

	dispatched := eventtest.New(client)
	recorder := newOfflineJobRecorder(t)

	client.Attempt(jobs.CloseAbandonedConversationsJob{}).AssertSucceeded()

	// Verify DB statuses across active and inactive tenants.
	for _, tc := range []struct {
		tenantID int64
		convID   int64
		want     string
		notes    int
	}{
		{active1.tenantID, c1Stale.ID, models.ConversationStatusAbandoned, 1},
		{active1.tenantID, c1Fresh.ID, models.ConversationStatusOpen, 0},
		{active2.tenantID, c2Stale.ID, models.ConversationStatusAbandoned, 1},
		{inactive.tenantID, c3Stale.ID, models.ConversationStatusOpen, 0},
	} {
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tc.tenantID, func(txCtx context.Context) error {
			gotConv, err := model.Query[models.Conversation]().WhereEq("id", tc.convID).First(txCtx)
			if err != nil {
				return err
			}
			if gotConv.Status != tc.want {
				t.Fatalf("tenant %d conv %d status = %s, want %s", tc.tenantID, tc.convID, gotConv.Status, tc.want)
			}
			notes, err := model.Query[models.Message]().
				WhereEq("conversation_id", tc.convID).
				WhereEq("direction", models.MessageDirectionInternalNote).
				Get(txCtx)
			if err != nil {
				return err
			}
			if len(notes) != tc.notes {
				t.Fatalf("tenant %d conv %d notes = %d, want %d", tc.tenantID, tc.convID, len(notes), tc.notes)
			}
			return nil
		}); err != nil {
			t.Fatalf("verify tenant %d conv %d: %v", tc.tenantID, tc.convID, err)
		}
	}

	dispatched.AssertDispatchedTimes[conversation.MessageSent](2)
	dispatched.AssertDispatchedTimes[conversation.ConversationUpdated](2)

	assertRecordedCount(t, recorder, ws.EventInternalNoteCreated, 2)
	assertRecordedCount(t, recorder, ws.EventConversationUpdated, 2)

	updatedEvents := recordedEventsNamed(recorder, ws.EventConversationUpdated)
	for _, rawEv := range updatedEvents {
		ev := decodeRecordedEvent[conversation.ConversationUpdated](t, rawEv)
		if !slices.Equal(ev.UpdatedFields, []string{"status"}) {
			t.Fatalf("UpdatedFields = %v, want [status]", ev.UpdatedFields)
		}
		if ev.Status != models.ConversationStatusAbandoned || ev.PreviousStatus != models.ConversationStatusOpen {
			t.Fatalf("unexpected status transition in broadcast: %+v", ev)
		}
		if ev.UnreadCount != 2 {
			t.Fatalf("UnreadCount = %d, want 2", ev.UnreadCount)
		}
	}
}

func TestCloseAbandonedConversationsJobContinuesAfterTenantProcessingError(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	now := time.Date(2026, 12, 29, 20, 0, 0, 0, time.UTC)
	client.TravelTo(now)
	stale := now.Add(-25 * time.Hour)

	active1 := seedJobInactivityTenant(t, ctx, "err-proc-1", true)
	active2 := seedJobInactivityTenant(t, ctx, "err-proc-2", true)
	_ = seedJobInactivityConversation(t, ctx, active1, &stale, stale)
	c2 := seedJobInactivityConversation(t, ctx, active2, &stale, stale)

	recorder := newOfflineJobRecorder(t)
	boom := errors.New("tenant 1 processing failure")

	restore := jobs.WithCloseAbandonedForTenant(func(callCtx context.Context, input services.CloseAbandonedInput) (services.CloseAbandonedResult, error) {
		if input.TenantID == active1.tenantID {
			return services.CloseAbandonedResult{}, boom
		}
		return services.CloseAbandonedConversationsForTenant(callCtx, input)
	})
	defer restore()

	err := (jobs.CloseAbandonedConversationsJob{}).Handle(ctx)
	if !errors.Is(err, boom) {
		t.Fatalf("Handle err = %v, want %v", err, boom)
	}

	// Tenant 2 must still have been closed and published despite Tenant 1 failure.
	assertRecordedCount(t, recorder, ws.EventConversationUpdated, 1)
	assertRecordedCount(t, recorder, ws.EventInternalNoteCreated, 1)

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, active2.tenantID, func(txCtx context.Context) error {
		got, err := model.Query[models.Conversation]().WhereEq("id", c2.ID).First(txCtx)
		if err != nil {
			return err
		}
		if got.Status != models.ConversationStatusAbandoned {
			t.Fatalf("tenant 2 conv status = %s, want abandoned", got.Status)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify tenant 2: %v", err)
	}
}

func TestCloseAbandonedConversationsJobContinuesAfterBroadcastError(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	now := time.Date(2026, 12, 29, 20, 0, 0, 0, time.UTC)
	client.TravelTo(now)
	stale := now.Add(-25 * time.Hour)

	active1 := seedJobInactivityTenant(t, ctx, "err-pub-1", true)
	active2 := seedJobInactivityTenant(t, ctx, "err-pub-2", true)
	_ = seedJobInactivityConversation(t, ctx, active1, &stale, stale)
	c2 := seedJobInactivityConversation(t, ctx, active2, &stale, stale)

	pubErr := errors.New("reverb publish failed for tenant 1")
	baseRecorder := ws.NewRecordingBroadcaster()
	customBroadcaster := &failForTenantBroadcaster{
		RecordingBroadcaster: baseRecorder,
		failTenantUUID:       active1.tenantUUID,
		failErr:              pubErr,
	}
	restore := jobs.WithBroadcaster(customBroadcaster)
	defer restore()

	err := (jobs.CloseAbandonedConversationsJob{}).Handle(ctx)
	if !errors.Is(err, pubErr) {
		t.Fatalf("Handle err = %v, want %v", err, pubErr)
	}

	// Tenant 2's conversation.updated and both internal_note.created events were still published.
	assertRecordedCount(t, baseRecorder, ws.EventInternalNoteCreated, 2)
	assertRecordedCount(t, baseRecorder, ws.EventConversationUpdated, 1)

	updated := decodeRecordedEvent[conversation.ConversationUpdated](t, recordedEventsNamed(baseRecorder, ws.EventConversationUpdated)[0])
	if updated.ConversationUUID != c2.UUID {
		t.Fatalf("published conversation = %s, want %s", updated.ConversationUUID, c2.UUID)
	}
}
