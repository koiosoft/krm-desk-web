package jobs_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"go.laravel.com/broadcast"
	"go.laravel.com/broadcasttest"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/conversation"
	"app/jobs"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

type incomingJobFixture struct {
	tenantID   int64
	tenantUUID string
	inbox      models.Inbox
}

func seedIncomingJobTenant(t *testing.T, ctx context.Context, slug, channel string) incomingJobFixture {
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
	`, "Tenant "+slug, slug)
	if err != nil {
		t.Fatalf("insert tenant %s: %v", slug, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	var inbox models.Inbox
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantRow.ID, func(txCtx context.Context) error {
		inbox = models.Inbox{
			TenantID:        tenantRow.ID,
			UUID:            fmt.Sprintf("10000000-0000-4000-8000-%012d", tenantRow.ID),
			Name:            "Support " + slug,
			Channel:         channel,
			EncryptedConfig: "enc",
			WebhookSecret:   "sec",
		}
		return model.Create(txCtx, &inbox)
	}); err != nil {
		t.Fatalf("create inbox for tenant %s: %v", slug, err)
	}

	return incomingJobFixture{
		tenantID:   tenantRow.ID,
		tenantUUID: tenantRow.UUID,
		inbox:      inbox,
	}
}

func TestProcessIncomingMessageJobResolvesContactCreatesConversationAndBroadcasts(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedIncomingJobTenant(t, ctx, "incoming-create", models.InboxChannelWhatsApp)

	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	now := time.Date(2026, 12, 23, 20, 0, 0, 0, time.UTC)
	client.TravelTo(now)

	extThread := "wa-thread-42"
	extMsg := "wamid-001"
	subj := "Order inquiry"
	email := "  Alice@Example.COM "
	phone := " +15550199 "

	job := jobs.ProcessIncomingMessageJob{
		TenantID:   fix.tenantID,
		TenantUUID: fix.tenantUUID,
		InboxID:    fix.inbox.ID,
		Contact: services.ContactInput{
			Name:  "Alice",
			Email: &email,
			Phone: &phone,
		},
		ExternalThreadID:  &extThread,
		ExternalMessageID: &extMsg,
		Subject:           &subj,
		Body:              "Where is my package?",
		ChannelMetadata:   map[string]any{"provider": "whatsapp"},
	}

	client.Attempt(job).AssertSucceeded()

	var conv models.Conversation
	var contact models.Contact
	var messages []models.Message
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		contact, err = model.Query[models.Contact]().WhereEq("email", "alice@example.com").First(txCtx)
		if err != nil {
			return err
		}
		conv, err = model.Query[models.Conversation]().WhereEq("external_thread_id", extThread).First(txCtx)
		if err != nil {
			return err
		}
		messages, err = model.Query[models.Message]().WhereEq("conversation_id", conv.ID).OrderBy("id").Get(txCtx)
		return err
	}); err != nil {
		t.Fatalf("inspect persisted state: %v", err)
	}

	if conv.Status != models.ConversationStatusOpen {
		t.Fatalf("conversation status = %q, want %q", conv.Status, models.ConversationStatusOpen)
	}
	if conv.ContactID != contact.ID {
		t.Fatalf("conversation contact_id = %d, want %d", conv.ContactID, contact.ID)
	}
	if conv.LastMessageAt == nil || !conv.LastMessageAt.Equal(now) {
		t.Fatalf("conversation last_message_at = %v, want %v", conv.LastMessageAt, now)
	}
	if len(messages) != 1 {
		t.Fatalf("got %d messages, want 1", len(messages))
	}
	msg := messages[0]
	if msg.Direction != models.MessageDirectionInbound || msg.SenderType != models.MessageSenderTypeContact {
		t.Fatalf("unexpected direction/sender_type: %q/%q", msg.Direction, msg.SenderType)
	}
	if msg.SenderAgentID != nil {
		t.Fatalf("expected sender_agent_id nil, got %v", *msg.SenderAgentID)
	}
	if msg.ExternalMessageID == nil || *msg.ExternalMessageID != extMsg {
		t.Fatalf("expected external_message_id %q, got %v", extMsg, msg.ExternalMessageID)
	}
	if msg.ChannelMetadata.V["provider"] != "whatsapp" {
		t.Fatalf("unexpected channel_metadata: %#v", msg.ChannelMetadata.V)
	}

	dispatched.AssertDispatchedTimes[conversation.MessageReceived](1)
	dispatched.AssertDispatched(func(ev conversation.MessageReceived) bool {
		return ev.TenantUUID == fix.tenantUUID &&
			ev.ConversationUUID == conv.UUID &&
			ev.InboxUUID == fix.inbox.UUID &&
			ev.ContactUUID == contact.UUID &&
			ev.MessageUUID == msg.UUID &&
			ev.Channel == models.InboxChannelWhatsApp &&
			ev.Direction == models.MessageDirectionInbound &&
			ev.SenderType == models.MessageSenderTypeContact &&
			ev.Body == "Where is my package?" &&
			ev.ExternalMessageID != nil && *ev.ExternalMessageID == extMsg
	})

	broadcasts.AssertBroadcastedTimes[ws.MessageReceived](1)
	broadcasts.AssertBroadcasted(func(ev ws.MessageReceived, b broadcasttest.Broadcast) bool {
		return b.Queued &&
			len(b.Channels) == 2 &&
			b.Channels[0] == broadcast.Private("tenant."+fix.tenantUUID+".inboxes") &&
			b.Channels[1] == broadcast.Private("tenant."+fix.tenantUUID+".conversation."+conv.UUID) &&
			ev.MessageUUID == msg.UUID &&
			ev.ContactUUID == contact.UUID
	})
}

func TestProcessIncomingMessageJobReopensAbandonedAndDeduplicatesRepeats(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedIncomingJobTenant(t, ctx, "incoming-idempotent", models.InboxChannelEmail)

	firstAt := time.Date(2026, 12, 23, 18, 0, 0, 0, time.UTC)
	secondAt := time.Date(2026, 12, 23, 21, 0, 0, 0, time.UTC)
	extMsg := "smtp-msg-99"

	var contact models.Contact
	var conv models.Conversation
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		contact, err = (services.ContactResolver{}).ResolveOrCreate(txCtx, fix.tenantID, services.ContactInput{
			Name:  "Bob",
			Email: new("bob@example.com"),
		})
		if err != nil {
			return err
		}

		conv = models.Conversation{
			TenantID:      fix.tenantID,
			UUID:          "20000000-0000-4000-8000-000000000001",
			InboxID:       fix.inbox.ID,
			ContactID:     contact.ID,
			Status:        models.ConversationStatusAbandoned,
			LastMessageAt: &firstAt,
		}
		return model.Create(txCtx, &conv)
	}); err != nil {
		t.Fatalf("seed abandoned conversation: %v", err)
	}

	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	client.TravelTo(secondAt)
	job := jobs.ProcessIncomingMessageJob{
		TenantID:          fix.tenantID,
		TenantUUID:        fix.tenantUUID,
		InboxUUID:         fix.inbox.UUID,
		ConversationUUID:  conv.UUID,
		ExternalMessageID: &extMsg,
		Body:              "Hello again",
	}

	// First delivery inserts the message, updates last_message_at, reopens to open, and emits once.
	client.Attempt(job).AssertSucceeded()

	var afterFirst models.Conversation
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		afterFirst, err = model.Query[models.Conversation]().WhereEq("id", conv.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("inspect after first delivery: %v", err)
	}
	if afterFirst.Status != models.ConversationStatusOpen {
		t.Fatalf("first delivery status = %q, want %q", afterFirst.Status, models.ConversationStatusOpen)
	}
	if afterFirst.LastMessageAt == nil || !afterFirst.LastMessageAt.Equal(secondAt) {
		t.Fatalf("first delivery last_message_at = %v, want %v", afterFirst.LastMessageAt, secondAt)
	}

	// Mark abandoned again with an older timestamp to prove duplicate delivery produces zero side effects.
	laterAt := secondAt.Add(30 * time.Minute)
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		_, err := db.Table("conversations").WhereEq("id", conv.ID).Update(txCtx, db.Values{
			"status":          models.ConversationStatusAbandoned,
			"last_message_at": &secondAt,
		})
		return err
	}); err != nil {
		t.Fatalf("reset abandoned status: %v", err)
	}

	client.TravelTo(laterAt)
	client.Attempt(job).AssertSucceeded()

	var refreshed models.Conversation
	var msgCount int
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		refreshed, err = model.Query[models.Conversation]().WhereEq("id", conv.ID).First(txCtx)
		if err != nil {
			return err
		}
		msgCount, err = model.Query[models.Message]().WhereEq("conversation_id", conv.ID).Count(txCtx)
		return err
	}); err != nil {
		t.Fatalf("inspect after duplicate: %v", err)
	}

	if msgCount != 1 {
		t.Fatalf("message count = %d, want 1", msgCount)
	}
	if refreshed.Status != models.ConversationStatusAbandoned {
		t.Fatalf("duplicate delivery unexpectedly changed status to %q", refreshed.Status)
	}
	if refreshed.LastMessageAt == nil || !refreshed.LastMessageAt.Equal(secondAt) {
		t.Fatalf("duplicate delivery unexpectedly updated last_message_at to %v", refreshed.LastMessageAt)
	}

	dispatched.AssertDispatchedTimes[conversation.MessageReceived](1)
	broadcasts.AssertBroadcastedTimes[ws.MessageReceived](1)
}

func TestProcessIncomingMessageJobSimulatedInboundAllowsMultipleNullExternalIDs(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedIncomingJobTenant(t, ctx, "incoming-sim", models.InboxChannelLivechat)

	var contact models.Contact
	var conv models.Conversation
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		contact, err = (services.ContactResolver{}).ResolveOrCreate(txCtx, fix.tenantID, services.ContactInput{
			Name: "Sim User",
		})
		if err != nil {
			return err
		}

		conv = models.Conversation{
			TenantID:  fix.tenantID,
			UUID:      "30000000-0000-4000-8000-000000000001",
			InboxID:   fix.inbox.ID,
			ContactID: contact.ID,
			Status:    models.ConversationStatusAbandoned,
		}
		return model.Create(txCtx, &conv)
	}); err != nil {
		t.Fatalf("seed simulated conversation: %v", err)
	}

	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	for _, body := range []string{"First simulated message", "Second simulated message"} {
		client.Attempt(jobs.ProcessIncomingMessageJob{
			TenantID:       fix.tenantID,
			TenantUUID:     fix.tenantUUID,
			InboxID:        fix.inbox.ID,
			ConversationID: conv.ID,
			Body:           body,
		}).AssertSucceeded()
	}

	var refreshed models.Conversation
	var msgs []models.Message
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		refreshed, err = model.Query[models.Conversation]().WhereEq("id", conv.ID).First(txCtx)
		if err != nil {
			return err
		}
		msgs, err = model.Query[models.Message]().WhereEq("conversation_id", conv.ID).OrderBy("id").Get(txCtx)
		return err
	}); err != nil {
		t.Fatalf("inspect simulated messages: %v", err)
	}

	if refreshed.Status != models.ConversationStatusOpen {
		t.Fatalf("status = %q, want open", refreshed.Status)
	}
	if len(msgs) != 2 {
		t.Fatalf("got %d messages, want 2", len(msgs))
	}
	for i, m := range msgs {
		if m.SenderType != models.MessageSenderTypeContact || m.SenderAgentID != nil || m.ExternalMessageID != nil {
			t.Fatalf("msg[%d] unexpected sender/external fields: %+v", i, m)
		}
	}

	dispatched.AssertDispatchedTimes[conversation.MessageReceived](2)
	broadcasts.AssertBroadcastedTimes[ws.MessageReceived](2)
}

func TestProcessIncomingMessageJobRejectsCrossTenantRecordsAndRollsBackEvents(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fixA := seedIncomingJobTenant(t, ctx, "incoming-rls-a", models.InboxChannelEmail)
	fixB := seedIncomingJobTenant(t, ctx, "incoming-rls-b", models.InboxChannelEmail)

	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	// Tenant A cannot target Tenant B's inbox.
	client.Attempt(jobs.ProcessIncomingMessageJob{
		TenantID:   fixA.tenantID,
		TenantUUID: fixA.tenantUUID,
		InboxID:    fixB.inbox.ID,
		Contact: services.ContactInput{
			Name:  "Cross Tenant",
			Email: new("cross@example.com"),
		},
		Body: "Should fail",
	}).AssertFailed()

	// Wrapping a job run inside an outer rolled-back transaction must not emit events or broadcasts.
	err := db.Transaction(ctx, func(txCtx context.Context) error {
		if err := (jobs.ProcessIncomingMessageJob{
			TenantID:   fixA.tenantID,
			TenantUUID: fixA.tenantUUID,
			InboxID:    fixA.inbox.ID,
			Contact: services.ContactInput{
				Name:  "Rolled Back",
				Email: new("rollback@example.com"),
			},
			Body: "Should roll back",
		}).Handle(txCtx); err != nil {
			return err
		}

		return errors.New("abort outer transaction")
	})
	if err == nil {
		t.Fatal("expected outer transaction rollback error")
	}

	dispatched.AssertNothingDispatched()
	broadcasts.AssertNothingBroadcasted()
}

func TestProcessIncomingMessageJobQueueSerializationRoundTrip(t *testing.T) {
	client := tests.New(t, laraveltest.Queue("database"))
	ctx := client.Context()
	fix := seedIncomingJobTenant(t, ctx, "incoming-queue", models.InboxChannelEmail)

	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	extMsg := "queued-ext-1"
	if _, err := queue.Dispatch(ctx, jobs.ProcessIncomingMessageJob{
		TenantID:   fix.tenantID,
		TenantUUID: fix.tenantUUID,
		InboxID:    fix.inbox.ID,
		Contact: services.ContactInput{
			Name:  "Queued Contact",
			Email: new("queued@example.com"),
		},
		ExternalMessageID: &extMsg,
		Body:              "Queued inbound message",
	}); err != nil {
		t.Fatalf("dispatch ProcessIncomingMessageJob: %v", err)
	}

	client.Command("queue:work --stop-when-empty").AssertSuccessful()
	client.AssertDatabaseCount("jobs", 0)

	dispatched.AssertDispatchedTimes[conversation.MessageReceived](1)
	broadcasts.AssertBroadcastedTimes[ws.MessageReceived](1)
}
