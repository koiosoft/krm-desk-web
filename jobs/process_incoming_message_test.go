package jobs_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"go.laravel.com/broadcast"
	"go.laravel.com/broadcasttest"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/queuetest"

	appconfig "app/config"
	"app/conversation"
	"app/inbox"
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

func TestProcessIncomingMessageJobWhatsAppMediaAttachmentIdempotencyAndAfterCommit(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedIncomingJobTenant(t, ctx, "incoming-wa-media", models.InboxChannelWhatsApp)
	emailFix := seedIncomingJobTenant(t, ctx, "incoming-email-media", models.InboxChannelEmail)

	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)
	queued := queuetest.New(client)

	now := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)
	eventAt := now.Add(-45 * time.Minute)
	wantWindow := eventAt.Add(24 * time.Hour)
	client.TravelTo(now)

	phone := "15551230001"
	extThread := "15551230001"

	// Empty body without a supported attachment must fail.
	client.Attempt(jobs.ProcessIncomingMessageJob{
		TenantID:   fix.tenantID,
		TenantUUID: fix.tenantUUID,
		InboxID:    fix.inbox.ID,
		Contact: services.ContactInput{
			Name:  "Media Sender",
			Phone: &phone,
		},
		ExternalThreadID: &extThread,
		Body:             "   ",
		ChannelMetadata: map[string]any{
			"provider":     "whatsapp",
			"message_type": "reaction",
		},
	}).AssertFailed()

	// Media-only input is rejected on non-WhatsApp inboxes.
	client.Attempt(jobs.ProcessIncomingMessageJob{
		TenantID:   emailFix.tenantID,
		TenantUUID: emailFix.tenantUUID,
		InboxID:    emailFix.inbox.ID,
		Contact: services.ContactInput{
			Name:  "Email Sender",
			Email: new("media-email@example.com"),
		},
		Body: "",
		ChannelMetadata: map[string]any{
			"provider":          "whatsapp",
			"message_type":      "image",
			"whatsapp_media_id": "wa-media-non-wa",
		},
	}).AssertFailed()
	queued.AssertNothingPushed()

	// Whitespace/empty body with a supported WhatsApp attachment succeeds and creates a pending attachment row.
	wamid := "wamid.media-1"
	job := jobs.ProcessIncomingMessageJob{
		TenantID:   fix.tenantID,
		TenantUUID: fix.tenantUUID,
		InboxID:    fix.inbox.ID,
		Contact: services.ContactInput{
			Name:  "Media Sender",
			Phone: &phone,
		},
		ExternalThreadID:  &extThread,
		ExternalMessageID: &wamid,
		Body:              "   \n",
		ChannelMetadata: map[string]any{
			"provider":                 "whatsapp",
			"message_type":             "image",
			"whatsapp_media_id":        "wa-media-101",
			"whatsapp_media_mime_type": "image/jpeg",
			"whatsapp_media_filename":  "../receipt.jpg",
			"timestamp":                fmt.Sprintf("%d", eventAt.Unix()),
		},
	}

	client.Attempt(job).AssertSucceeded()

	var (
		conv        models.Conversation
		msg         models.Message
		attachments []models.Attachment
	)
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		conv, err = model.Query[models.Conversation]().WhereEq("external_thread_id", extThread).First(txCtx)
		if err != nil {
			return err
		}
		msg, err = model.Query[models.Message]().WhereEq("conversation_id", conv.ID).First(txCtx)
		if err != nil {
			return err
		}
		attachments, err = model.Query[models.Attachment]().WhereEq("message_id", msg.ID).OrderBy("id").Get(txCtx)
		return err
	}); err != nil {
		t.Fatalf("inspect persisted attachment state: %v", err)
	}

	if msg.Body != "" {
		t.Fatalf("message body = %q, want empty string", msg.Body)
	}
	if conv.InteractionType != models.ConversationInteractionTypeDirectMessage {
		t.Fatalf("interaction_type = %q, want %q", conv.InteractionType, models.ConversationInteractionTypeDirectMessage)
	}
	if conv.MessagingWindowExpiresAt == nil || !conv.MessagingWindowExpiresAt.Equal(wantWindow) {
		t.Fatalf("messaging_window_expires_at = %v, want %v", conv.MessagingWindowExpiresAt, wantWindow)
	}
	if len(attachments) != 1 {
		t.Fatalf("got %d attachments, want 1", len(attachments))
	}
	att := attachments[0]
	if att.Status != models.AttachmentStatusPending {
		t.Fatalf("attachment status = %q, want %q", att.Status, models.AttachmentStatusPending)
	}
	if att.ExternalMediaID == nil || *att.ExternalMediaID != "wa-media-101" {
		t.Fatalf("attachment external_media_id = %v, want wa-media-101", att.ExternalMediaID)
	}
	if att.MimeType != "image/jpeg" {
		t.Fatalf("attachment mime_type = %q, want image/jpeg", att.MimeType)
	}
	if att.OriginalFilename != "receipt.jpg" {
		t.Fatalf("attachment original_filename = %q, want receipt.jpg", att.OriginalFilename)
	}
	if att.ConversationID != conv.ID || att.MessageID != msg.ID {
		t.Fatalf("attachment links mismatch: conv=%d/%d msg=%d/%d", att.ConversationID, conv.ID, att.MessageID, msg.ID)
	}

	queued.AssertPushedTimes[jobs.DownloadWhatsAppMediaJob](1)
	queued.AssertPushed(func(pushed queuetest.Job[jobs.DownloadWhatsAppMediaJob]) bool {
		return pushed.Job.TenantID == fix.tenantID &&
			pushed.Job.TenantUUID == fix.tenantUUID &&
			pushed.Job.AttachmentID == att.ID &&
			pushed.Job.AttachmentUUID == att.UUID &&
			pushed.Job.InboxID == fix.inbox.ID &&
			pushed.Job.InboxUUID == fix.inbox.UUID &&
			pushed.Job.ConversationID == conv.ID &&
			pushed.Job.MessageID == msg.ID &&
			pushed.Job.ExternalMediaID == "wa-media-101"
	})
	dispatched.AssertDispatchedTimes[conversation.MessageReceived](1)
	dispatched.AssertDispatched(func(ev conversation.MessageReceived) bool {
		return ev.MessageUUID == msg.UUID &&
			ev.InteractionType == models.ConversationInteractionTypeDirectMessage &&
			ev.MessagingWindowExpiresAt != nil &&
			ev.MessagingWindowExpiresAt.Equal(wantWindow) &&
			len(ev.Attachments) == 1 &&
			ev.Attachments[0].UUID == att.UUID &&
			ev.Attachments[0].OriginalFilename == "receipt.jpg" &&
			ev.Attachments[0].MimeType == "image/jpeg" &&
			ev.Attachments[0].Status == models.AttachmentStatusPending
	})
	broadcasts.AssertBroadcastedTimes[ws.MessageReceived](1)
	broadcasts.AssertBroadcasted(func(ev ws.MessageReceived, b broadcasttest.Broadcast) bool {
		return b.Queued &&
			ev.MessageUUID == msg.UUID &&
			ev.InteractionType == models.ConversationInteractionTypeDirectMessage &&
			ev.MessagingWindowExpiresAt != nil &&
			ev.MessagingWindowExpiresAt.Equal(wantWindow) &&
			len(ev.Attachments) == 1 &&
			ev.Attachments[0].UUID == att.UUID &&
			ev.Attachments[0].Status == models.AttachmentStatusPending
	})

	// Re-delivering the same wamid (even with a newer EventTime) must not create duplicate messages/attachments, advance the window, or dispatch DownloadWhatsAppMediaJob again.
	laterEvent := now.Add(2 * time.Hour)
	dupJob := job
	dupJob.EventTime = &laterEvent
	client.Attempt(dupJob).AssertSucceeded()

	var (
		msgCount     int
		attCount     int
		convAfterDup models.Conversation
	)
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		msgCount, err = model.Query[models.Message]().WhereEq("conversation_id", conv.ID).Count(txCtx)
		if err != nil {
			return err
		}
		attCount, err = model.Query[models.Attachment]().WhereEq("tenant_id", fix.tenantID).Count(txCtx)
		if err != nil {
			return err
		}
		convAfterDup, err = model.Query[models.Conversation]().WhereEq("id", conv.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("inspect after duplicate wamid: %v", err)
	}
	if msgCount != 1 {
		t.Fatalf("message count after duplicate wamid = %d, want 1", msgCount)
	}
	if attCount != 1 {
		t.Fatalf("attachment count after duplicate wamid = %d, want 1", attCount)
	}
	if convAfterDup.MessagingWindowExpiresAt == nil || !convAfterDup.MessagingWindowExpiresAt.Equal(wantWindow) {
		t.Fatalf("duplicate wamid unexpectedly moved messaging_window_expires_at to %v, want %v", convAfterDup.MessagingWindowExpiresAt, wantWindow)
	}

	queued.AssertPushedTimes[jobs.DownloadWhatsAppMediaJob](1)
	dispatched.AssertDispatchedTimes[conversation.MessageReceived](1)
	broadcasts.AssertBroadcastedTimes[ws.MessageReceived](1)

	// Outer transaction rollback must not commit attachment rows or enqueue DownloadWhatsAppMediaJob.
	err := db.Transaction(ctx, func(txCtx context.Context) error {
		if err := (jobs.ProcessIncomingMessageJob{
			TenantID:   fix.tenantID,
			TenantUUID: fix.tenantUUID,
			InboxID:    fix.inbox.ID,
			Contact: services.ContactInput{
				Name:  "Rollback Media",
				Phone: new("15551239999"),
			},
			ExternalThreadID:  new("15551239999"),
			ExternalMessageID: new("wamid.media-rollback"),
			Body:              "",
			ChannelMetadata: map[string]any{
				"provider":          "whatsapp",
				"message_type":      "document",
				"whatsapp_media_id": "wa-media-rollback",
			},
		}).Handle(txCtx); err != nil {
			return err
		}

		return errors.New("abort outer transaction")
	})
	if err == nil {
		t.Fatal("expected rollback error")
	}

	queued.AssertPushedTimes[jobs.DownloadWhatsAppMediaJob](1)
	dispatched.AssertDispatchedTimes[conversation.MessageReceived](1)
	broadcasts.AssertBroadcastedTimes[ws.MessageReceived](1)
}

func TestProcessIncomingMessageJobMonotonicMessagingWindowAndWhatsAppNormalization(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedIncomingJobTenant(t, ctx, "incoming-wa-window", models.InboxChannelWhatsApp)

	t1 := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	t0Delayed := t1.Add(-2 * time.Hour)
	t2Newer := t1.Add(3 * time.Hour)
	client.TravelTo(t1)

	phone := "15558880001"
	var existingConv models.Conversation
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		contact, err := (services.ContactResolver{}).ResolveOrCreate(txCtx, fix.tenantID, services.ContactInput{
			Name:  "Window Contact",
			Phone: &phone,
		})
		if err != nil {
			return err
		}
		existingConv = models.Conversation{
			TenantID:        fix.tenantID,
			UUID:            "10000000-0000-4000-8000-000000000777",
			InboxID:         fix.inbox.ID,
			ContactID:       contact.ID,
			Status:          models.ConversationStatusAbandoned,
			InteractionType: models.ConversationInteractionTypePostComment,
		}
		return model.Create(txCtx, &existingConv)
	}); err != nil {
		t.Fatalf("seed existing conversation: %v", err)
	}

	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	// First inbound message at t1 sets messaging_window_expires_at = t1 + 24h,
	// normalizes interaction_type = direct_message, and reopens abandoned status.
	wamid1 := "wamid.win-1"
	extThread := phone
	client.Attempt(jobs.ProcessIncomingMessageJob{
		TenantID:          fix.tenantID,
		TenantUUID:        fix.tenantUUID,
		InboxID:           fix.inbox.ID,
		ExternalThreadID:  &extThread,
		ExternalMessageID: &wamid1,
		Contact:           services.ContactInput{Name: "Window Contact", Phone: &phone},
		Body:              "First message",
		EventTime:         &t1,
	}).AssertSucceeded()

	reloadConv := func() models.Conversation {
		var conv models.Conversation
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			var err error
			conv, err = model.Query[models.Conversation]().WhereEq("id", existingConv.ID).First(txCtx)
			return err
		}); err != nil {
			t.Fatalf("reload conversation: %v", err)
		}
		return conv
	}

	convAfter1 := reloadConv()
	if convAfter1.Status != models.ConversationStatusOpen {
		t.Fatalf("status after inbound = %q, want open", convAfter1.Status)
	}
	if convAfter1.InteractionType != models.ConversationInteractionTypeDirectMessage {
		t.Fatalf("interaction_type = %q, want direct_message", convAfter1.InteractionType)
	}
	if convAfter1.MessagingWindowExpiresAt == nil || !convAfter1.MessagingWindowExpiresAt.Equal(t1.Add(24*time.Hour)) {
		t.Fatalf("messaging_window_expires_at = %v, want %v", convAfter1.MessagingWindowExpiresAt, t1.Add(24*time.Hour))
	}

	// Delayed webhook at t0Delayed must NOT regress messaging_window_expires_at.
	wamid0 := "wamid.win-0"
	client.Attempt(jobs.ProcessIncomingMessageJob{
		TenantID:          fix.tenantID,
		TenantUUID:        fix.tenantUUID,
		InboxID:           fix.inbox.ID,
		ExternalThreadID:  &extThread,
		ExternalMessageID: &wamid0,
		Contact:           services.ContactInput{Name: "Window Contact", Phone: &phone},
		Body:              "Delayed message",
		EventTime:         &t0Delayed,
	}).AssertSucceeded()

	convAfterDelayed := reloadConv()
	if convAfterDelayed.MessagingWindowExpiresAt == nil || !convAfterDelayed.MessagingWindowExpiresAt.Equal(t1.Add(24*time.Hour)) {
		t.Fatalf("delayed message regressed window to %v, want %v", convAfterDelayed.MessagingWindowExpiresAt, t1.Add(24*time.Hour))
	}

	// Newer webhook at t2Newer advances messaging_window_expires_at to t2Newer + 24h.
	client.TravelTo(t2Newer)
	wamid2 := "wamid.win-2"
	client.Attempt(jobs.ProcessIncomingMessageJob{
		TenantID:          fix.tenantID,
		TenantUUID:        fix.tenantUUID,
		InboxID:           fix.inbox.ID,
		ExternalThreadID:  &extThread,
		ExternalMessageID: &wamid2,
		Contact:           services.ContactInput{Name: "Window Contact", Phone: &phone},
		Body:              "Newer message",
		EventTime:         &t2Newer,
	}).AssertSucceeded()

	convAfter2 := reloadConv()
	wantLatestWindow := t2Newer.Add(24 * time.Hour)
	if convAfter2.MessagingWindowExpiresAt == nil || !convAfter2.MessagingWindowExpiresAt.Equal(wantLatestWindow) {
		t.Fatalf("newer message window = %v, want %v", convAfter2.MessagingWindowExpiresAt, wantLatestWindow)
	}

	dispatched.AssertDispatchedTimes[conversation.MessageReceived](3)
	dispatched.AssertDispatched(func(ev conversation.MessageReceived) bool {
		return ev.ExternalMessageID != nil && *ev.ExternalMessageID == wamid0 &&
			ev.InteractionType == models.ConversationInteractionTypeDirectMessage &&
			ev.MessagingWindowExpiresAt != nil && ev.MessagingWindowExpiresAt.Equal(t1.Add(24*time.Hour))
	})
	dispatched.AssertDispatched(func(ev conversation.MessageReceived) bool {
		return ev.ExternalMessageID != nil && *ev.ExternalMessageID == wamid2 &&
			ev.InteractionType == models.ConversationInteractionTypeDirectMessage &&
			ev.MessagingWindowExpiresAt != nil && ev.MessagingWindowExpiresAt.Equal(wantLatestWindow)
	})
	broadcasts.AssertBroadcastedTimes[ws.MessageReceived](3)
	broadcasts.AssertBroadcasted(func(ev ws.MessageReceived, b broadcasttest.Broadcast) bool {
		return b.Queued &&
			ev.ExternalMessageID != nil && *ev.ExternalMessageID == wamid2 &&
			ev.InteractionType == models.ConversationInteractionTypeDirectMessage &&
			ev.MessagingWindowExpiresAt != nil && ev.MessagingWindowExpiresAt.Equal(wantLatestWindow)
	})
}

func TestResolveInboundEventTimeClampsToInclusiveMessagingWindow(t *testing.T) {
	client := tests.New(t)
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	client.TravelTo(now)

	earliest := now.Add(-24 * time.Hour)
	cases := []struct {
		name string
		at   time.Time
		want time.Time
	}{
		{"below_window_clamps_to_now_minus_24h", now.Add(-25 * time.Hour), earliest},
		{"at_lower_boundary_unchanged", earliest, earliest},
		{"within_window_unchanged", now.Add(-6 * time.Hour), now.Add(-6 * time.Hour)},
		{"at_upper_boundary_unchanged", now, now},
		{"above_window_clamps_to_now", now.Add(time.Hour), now},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eventTime := tc.at
			got := jobs.ResolveInboundEventTimeForTest(jobs.ProcessIncomingMessageJob{EventTime: &eventTime}, now)
			if !got.Equal(tc.want) {
				t.Fatalf("resolveInboundEventTime(event=%v, now=%v) = %v, want %v", tc.at, now, got, tc.want)
			}
		})
	}
}

func TestProcessIncomingMessageJobQueuesAndExecutesDownloadWhatsAppMediaJob(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := tests.New(t,
		laraveltest.Env(map[string]string{"APP_KEY": appKey}),
		laraveltest.Queue("database"),
	)
	ctx := client.Context()

	fix := seedIncomingJobTenant(t, ctx, "incoming-wa-queue-dl", models.InboxChannelWhatsApp)
	encCfg, err := inbox.EncryptConfig(ctx, inbox.Config{
		"phone_number_id": "11223344",
		"access_token":    "EAA-queued-media-secret",
		"verify_token":    "queued-verify-token",
		"api_version":     "v21.0",
		"app_secret":      "queued-app-secret",
	})
	if err != nil {
		t.Fatalf("EncryptConfig: %v", err)
	}
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		return model.Update(txCtx, &fix.inbox, db.Values{"encrypted_config": encCfg})
	}); err != nil {
		t.Fatalf("update inbox config: %v", err)
	}

	oggPayload := append([]byte("OggS\x00\x02"), bytes.Repeat([]byte{0x42}, 64)...)
	var mediaServer *httptest.Server
	mediaServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v21.0/wa-queued-audio-1", "/v21.0/wa-queued-audio-2":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"url": mediaServer.URL + "/download/audio.ogg",
			})
		case "/download/audio.ogg":
			w.Header().Set("Content-Type", "application/ogg")
			_, _ = w.Write(oggPayload)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mediaServer.Close()

	allowlist, err := appconfig.NewMediaHostAllowlist("127.0.0.1")
	if err != nil {
		t.Fatalf("NewMediaHostAllowlist: %v", err)
	}

	reg := inbox.NewRegistry()
	if err := reg.Register(inbox.NewWhatsAppDriver(
		inbox.WithWhatsAppHTTPClient(mediaServer.Client()),
		inbox.WithWhatsAppBaseURL(mediaServer.URL),
		inbox.WithWhatsAppMediaHostAllowlist(allowlist),
	)); err != nil {
		t.Fatalf("register WhatsAppDriver: %v", err)
	}
	t.Cleanup(jobs.WithChannelDriverRegistry(reg))

	mediaStore, err := services.NewLocalMediaStorage(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalMediaStorage: %v", err)
	}
	t.Cleanup(jobs.WithMediaStorage(mediaStore))

	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	if _, err := queue.Dispatch(ctx, jobs.ProcessIncomingMessageJob{
		TenantID:   fix.tenantID,
		TenantUUID: fix.tenantUUID,
		InboxID:    fix.inbox.ID,
		Contact: services.ContactInput{
			Name:  "Voice Sender",
			Phone: new("15559990001"),
		},
		ExternalThreadID:  new("15559990001"),
		ExternalMessageID: new("wamid.queued-audio-1"),
		Body:              "",
		ChannelMetadata: map[string]any{
			"provider":                 "whatsapp",
			"message_type":             "audio",
			"whatsapp_media_id":        "wa-queued-audio-1",
			"whatsapp_media_mime_type": "audio/ogg",
			"whatsapp_media_filename":  "voice-note.ogg",
		},
	}); err != nil {
		t.Fatalf("dispatch ProcessIncomingMessageJob: %v", err)
	}

	client.Command("queue:work --stop-when-empty").AssertSuccessful()
	client.AssertDatabaseCount("jobs", 0)

	var att models.Attachment
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		att, err = model.Query[models.Attachment]().WhereEq("tenant_id", fix.tenantID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("load downloaded attachment: %v", err)
	}

	if att.Status != models.AttachmentStatusReady {
		t.Fatalf("attachment status = %q, want ready (last_error=%v)", att.Status, att.LastError)
	}
	if att.ExternalMediaID == nil || *att.ExternalMediaID != "wa-queued-audio-1" {
		t.Fatalf("attachment external_media_id = %v, want wa-queued-audio-1", att.ExternalMediaID)
	}

	dispatched.AssertDispatchedTimes[conversation.MessageReceived](1)
	broadcasts.AssertBroadcastedTimes[ws.MessageReceived](1)
	dispatched.AssertDispatchedTimes[conversation.AttachmentUpdated](1)
	broadcasts.AssertBroadcastedTimes[ws.AttachmentUpdated](1)

	// Verify the serialized database queue payload for DownloadWhatsAppMediaJob carries explicit tenant fields.
	client.Attempt(jobs.ProcessIncomingMessageJob{
		TenantID:   fix.tenantID,
		TenantUUID: fix.tenantUUID,
		InboxID:    fix.inbox.ID,
		Contact: services.ContactInput{
			Name:  "Voice Sender 2",
			Phone: new("15559990002"),
		},
		ExternalThreadID:  new("15559990002"),
		ExternalMessageID: new("wamid.queued-audio-2"),
		Body:              "",
		ChannelMetadata: map[string]any{
			"provider":                 "whatsapp",
			"message_type":             "audio",
			"whatsapp_media_id":        "wa-queued-audio-2",
			"whatsapp_media_mime_type": "audio/ogg",
			"whatsapp_media_filename":  "voice-note-2.ogg",
		},
	}).AssertSucceeded()

	client.AssertDatabaseCount("jobs", 1)
	queuedRow, err := db.SelectOne[struct {
		Payload string `db:"payload"`
	}](ctx, "SELECT payload FROM jobs LIMIT 1")
	if err != nil {
		t.Fatalf("read queued download payload: %v", err)
	}
	var envelope struct {
		Job  string         `json:"job"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(queuedRow.Payload), &envelope); err != nil {
		t.Fatalf("unmarshal queued payload %s: %v", queuedRow.Payload, err)
	}
	var (
		att2 models.Attachment
		msg2 models.Message
	)
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		msg2, err = model.Query[models.Message]().WhereEq("external_message_id", "wamid.queued-audio-2").First(txCtx)
		if err != nil {
			return err
		}
		att2, err = model.Query[models.Attachment]().WhereEq("message_id", msg2.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("load second attachment: %v", err)
	}
	if got, ok := envelope.Data["tenant_id"].(float64); !ok || int64(got) != fix.tenantID {
		t.Fatalf("queued payload tenant_id = %#v, want %d (payload=%s)", envelope.Data["tenant_id"], fix.tenantID, queuedRow.Payload)
	}
	if got, ok := envelope.Data["tenant_uuid"].(string); !ok || got != fix.tenantUUID {
		t.Fatalf("queued payload tenant_uuid = %#v, want %q (payload=%s)", envelope.Data["tenant_uuid"], fix.tenantUUID, queuedRow.Payload)
	}
	if got, ok := envelope.Data["attachment_id"].(float64); !ok || int64(got) != att2.ID {
		t.Fatalf("queued payload attachment_id = %#v, want %d", envelope.Data["attachment_id"], att2.ID)
	}
	if got, ok := envelope.Data["attachment_uuid"].(string); !ok || got != att2.UUID {
		t.Fatalf("queued payload attachment_uuid = %#v, want %q", envelope.Data["attachment_uuid"], att2.UUID)
	}
	if got, ok := envelope.Data["inbox_id"].(float64); !ok || int64(got) != fix.inbox.ID {
		t.Fatalf("queued payload inbox_id = %#v, want %d", envelope.Data["inbox_id"], fix.inbox.ID)
	}
	if got, ok := envelope.Data["inbox_uuid"].(string); !ok || got != fix.inbox.UUID {
		t.Fatalf("queued payload inbox_uuid = %#v, want %q", envelope.Data["inbox_uuid"], fix.inbox.UUID)
	}
	if got, ok := envelope.Data["external_media_id"].(string); !ok || got != "wa-queued-audio-2" {
		t.Fatalf("queued payload external_media_id = %#v, want wa-queued-audio-2", envelope.Data["external_media_id"])
	}

	client.Command("queue:work --stop-when-empty").AssertSuccessful()
	client.AssertDatabaseCount("jobs", 0)
}

func TestProcessIncomingMessageJobDeduplicatesRepeatedWamidAfterConversationResolved(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedIncomingJobTenant(t, ctx, "incoming-resolved-dedup", models.InboxChannelWhatsApp)

	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)
	queued := queuetest.New(client)

	now := time.Date(2026, 12, 24, 16, 0, 0, 0, time.UTC)
	client.TravelTo(now)

	phone := "15557770001"
	extThread := phone
	wamid := "wamid.resolved-dup-1"
	job := jobs.ProcessIncomingMessageJob{
		TenantID:   fix.tenantID,
		TenantUUID: fix.tenantUUID,
		InboxID:    fix.inbox.ID,
		Contact: services.ContactInput{
			Name:  "Resolved Contact",
			Phone: &phone,
		},
		ExternalThreadID:  &extThread,
		ExternalMessageID: &wamid,
		Body:              "Initial receipt",
		EventTime:         &now,
		ChannelMetadata: map[string]any{
			"provider":                 "whatsapp",
			"message_type":             "image",
			"whatsapp_media_id":        "wa-media-resolved-1",
			"whatsapp_media_mime_type": "image/jpeg",
			"whatsapp_media_filename":  "receipt.jpg",
		},
	}

	client.Attempt(job).AssertSucceeded()

	var conv models.Conversation
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		conv, err = model.Query[models.Conversation]().WhereEq("inbox_id", fix.inbox.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("load initial conversation: %v", err)
	}

	queued.AssertPushedTimes[jobs.DownloadWhatsAppMediaJob](1)
	dispatched.AssertDispatchedTimes[conversation.MessageReceived](1)
	broadcasts.AssertBroadcastedTimes[ws.MessageReceived](1)

	// Mark the conversation resolved; subsequent duplicate wamid deliveries
	// arrive without ConversationID and must not create a new conversation.
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		_, err := db.Table("conversations").WhereEq("id", conv.ID).Update(txCtx, db.Values{
			"status": models.ConversationStatusResolved,
		})
		return err
	}); err != nil {
		t.Fatalf("mark conversation resolved: %v", err)
	}

	later := now.Add(time.Hour)
	client.TravelTo(later)
	dupJob := job
	dupJob.EventTime = &later
	client.Attempt(dupJob).AssertSucceeded()

	var (
		convCount int
		msgCount  int
		attCount  int
		reloaded  models.Conversation
	)
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		convCount, err = model.Query[models.Conversation]().WhereEq("inbox_id", fix.inbox.ID).Count(txCtx)
		if err != nil {
			return err
		}
		msgCount, err = model.Query[models.Message]().WhereEq("tenant_id", fix.tenantID).Count(txCtx)
		if err != nil {
			return err
		}
		attCount, err = model.Query[models.Attachment]().WhereEq("tenant_id", fix.tenantID).Count(txCtx)
		if err != nil {
			return err
		}
		reloaded, err = model.Query[models.Conversation]().WhereEq("id", conv.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("inspect state after duplicate wamid on resolved conversation: %v", err)
	}

	if convCount != 1 {
		t.Fatalf("conversation count = %d, want 1", convCount)
	}
	if reloaded.Status != models.ConversationStatusResolved {
		t.Fatalf("conversation status = %q, want %q", reloaded.Status, models.ConversationStatusResolved)
	}
	if msgCount != 1 {
		t.Fatalf("message count = %d, want 1", msgCount)
	}
	if attCount != 1 {
		t.Fatalf("attachment count = %d, want 1", attCount)
	}

	queued.AssertPushedTimes[jobs.DownloadWhatsAppMediaJob](1)
	dispatched.AssertDispatchedTimes[conversation.MessageReceived](1)
	broadcasts.AssertBroadcastedTimes[ws.MessageReceived](1)

	// A distinct wamid after resolution still starts a new open conversation.
	newWamid := "wamid.resolved-new-2"
	newJob := jobs.ProcessIncomingMessageJob{
		TenantID:          fix.tenantID,
		TenantUUID:        fix.tenantUUID,
		InboxID:           fix.inbox.ID,
		Contact:           job.Contact,
		ExternalThreadID:  &extThread,
		ExternalMessageID: &newWamid,
		Body:              "New inquiry",
		EventTime:         &later,
	}
	client.Attempt(newJob).AssertSucceeded()

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		convCount, err = model.Query[models.Conversation]().WhereEq("inbox_id", fix.inbox.ID).Count(txCtx)
		if err != nil {
			return err
		}
		msgCount, err = model.Query[models.Message]().WhereEq("tenant_id", fix.tenantID).Count(txCtx)
		return err
	}); err != nil {
		t.Fatalf("inspect state after new wamid: %v", err)
	}

	if convCount != 2 {
		t.Fatalf("conversation count after new wamid = %d, want 2", convCount)
	}
	if msgCount != 2 {
		t.Fatalf("message count after new wamid = %d, want 2", msgCount)
	}
	dispatched.AssertDispatchedTimes[conversation.MessageReceived](2)
	broadcasts.AssertBroadcastedTimes[ws.MessageReceived](2)
	queued.AssertPushedTimes[jobs.DownloadWhatsAppMediaJob](1)
}

func TestProcessIncomingMessageJobAttachmentConflictSkipsDownloadDispatch(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedIncomingJobTenant(t, ctx, "incoming-att-conflict", models.InboxChannelWhatsApp)

	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)
	queued := queuetest.New(client)

	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	client.TravelTo(now)

	phone := "15558880001"
	extThread := phone

	mediaJob := func(wamid, mediaID string) jobs.ProcessIncomingMessageJob {
		return jobs.ProcessIncomingMessageJob{
			TenantID:   fix.tenantID,
			TenantUUID: fix.tenantUUID,
			InboxID:    fix.inbox.ID,
			Contact: services.ContactInput{
				Name:  "Conflict Sender",
				Phone: &phone,
			},
			ExternalThreadID:  &extThread,
			ExternalMessageID: &wamid,
			Body:              "",
			ChannelMetadata: map[string]any{
				"provider":                 "whatsapp",
				"message_type":             "image",
				"whatsapp_media_id":        mediaID,
				"whatsapp_media_mime_type": "image/jpeg",
				"whatsapp_media_filename":  "photo.jpg",
			},
		}
	}

	var (
		msgs []models.Message
		atts []models.Attachment
	)
	loadState := func() {
		t.Helper()
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			var err error
			msgs, err = model.Query[models.Message]().WhereEq("tenant_id", fix.tenantID).OrderBy("id").Get(txCtx)
			if err != nil {
				return err
			}
			atts, err = model.Query[models.Attachment]().WhereEq("tenant_id", fix.tenantID).OrderBy("id").Get(txCtx)
			return err
		}); err != nil {
			t.Fatalf("inspect persisted message/attachment state: %v", err)
		}
	}

	// First delivery: the attachment insert returns a fresh row, and only that
	// nonzero inserted identifier may drive the download dispatch.
	client.Attempt(mediaJob("wamid.att-conflict-1", "wa-media-conflict-a")).AssertSucceeded()
	loadState()
	if len(msgs) != 1 || len(atts) != 1 {
		t.Fatalf("after first delivery: messages=%d attachments=%d, want 1/1", len(msgs), len(atts))
	}
	msg1, att1 := msgs[0], atts[0]
	if att1.ID == 0 {
		t.Fatal("inserted attachment has zero ID")
	}
	if att1.Status != models.AttachmentStatusPending {
		t.Fatalf("attachment status = %q, want %q", att1.Status, models.AttachmentStatusPending)
	}
	if att1.ExternalMediaID == nil || *att1.ExternalMediaID != "wa-media-conflict-a" {
		t.Fatalf("attachment external_media_id = %v, want wa-media-conflict-a", att1.ExternalMediaID)
	}
	if att1.MessageID != msg1.ID {
		t.Fatalf("attachment message_id = %d, want %d", att1.MessageID, msg1.ID)
	}

	pushed := queued.Pushed[jobs.DownloadWhatsAppMediaJob]()
	if len(pushed) != 1 {
		t.Fatalf("download jobs pushed after first delivery = %d, want 1", len(pushed))
	}
	if pushed[0].Job.AttachmentID != att1.ID || pushed[0].Job.AttachmentID == 0 {
		t.Fatalf("download attachment_id = %d, want inserted nonzero id %d", pushed[0].Job.AttachmentID, att1.ID)
	}
	if pushed[0].Job.AttachmentUUID != att1.UUID ||
		pushed[0].Job.MessageID != msg1.ID ||
		pushed[0].Job.ExternalMediaID != "wa-media-conflict-a" {
		t.Fatalf("download job does not reference the inserted attachment: %+v", pushed[0].Job)
	}
	events := dispatched.Dispatched[conversation.MessageReceived]()
	if len(events) != 1 || events[0].MessageUUID != msg1.UUID || len(events[0].Attachments) != 1 || events[0].Attachments[0].UUID != att1.UUID {
		t.Fatalf("first MessageReceived event mismatch: %+v", events)
	}

	// Second delivery: a NEW wamid carrying the SAME external media id must
	// create the message but hit the attachment conflict path — no second
	// attachment row and no additional download dispatch (and never a zero id).
	client.Attempt(mediaJob("wamid.att-conflict-2", "wa-media-conflict-a")).AssertSucceeded()
	loadState()
	if len(msgs) != 2 {
		t.Fatalf("messages after conflict delivery = %d, want 2 (new wamid still creates a message)", len(msgs))
	}
	if len(atts) != 1 {
		t.Fatalf("attachments after conflict delivery = %d, want 1 (conflict must skip insert)", len(atts))
	}
	msg2 := msgs[1]
	if msg2.ID == msg1.ID {
		t.Fatal("conflict delivery reused the first message row")
	}
	if atts[0].ID != att1.ID || atts[0].MessageID != msg1.ID {
		t.Fatalf("conflict delivery mutated the original attachment: id=%d message_id=%d, want %d/%d", atts[0].ID, atts[0].MessageID, att1.ID, msg1.ID)
	}

	pushed = queued.Pushed[jobs.DownloadWhatsAppMediaJob]()
	if len(pushed) != 1 {
		t.Fatalf("download jobs pushed after conflict delivery = %d, want 1 (no dispatch for skipped attachment)", len(pushed))
	}
	if pushed[0].Job.AttachmentID != att1.ID || pushed[0].Job.AttachmentID == 0 {
		t.Fatalf("conflict delivery altered the dispatched download job: %+v", pushed[0].Job)
	}
	events = dispatched.Dispatched[conversation.MessageReceived]()
	if len(events) != 2 {
		t.Fatalf("MessageReceived events after conflict delivery = %d, want 2", len(events))
	}
	if events[1].MessageUUID != msg2.UUID || len(events[1].Attachments) != 0 {
		t.Fatalf("conflict-delivery event must carry no attachments: %+v", events[1])
	}
	broadcasts.AssertBroadcastedTimes[ws.MessageReceived](2)
	broadcasts.AssertBroadcasted(func(ev ws.MessageReceived, b broadcasttest.Broadcast) bool {
		return ev.MessageUUID == msg2.UUID && len(ev.Attachments) == 0
	})

	// Third delivery: a different media id inserts a new attachment, and only
	// that new nonzero identifier triggers the second download dispatch.
	client.Attempt(mediaJob("wamid.att-conflict-3", "wa-media-conflict-b")).AssertSucceeded()
	loadState()
	if len(msgs) != 3 || len(atts) != 2 {
		t.Fatalf("after new-media delivery: messages=%d attachments=%d, want 3/2", len(msgs), len(atts))
	}
	msg3, att2 := msgs[2], atts[1]
	if att2.ID == 0 || att2.ID == att1.ID {
		t.Fatalf("second attachment id = %d, want a fresh nonzero id distinct from %d", att2.ID, att1.ID)
	}
	if att2.ExternalMediaID == nil || *att2.ExternalMediaID != "wa-media-conflict-b" {
		t.Fatalf("second attachment external_media_id = %v, want wa-media-conflict-b", att2.ExternalMediaID)
	}
	if att2.MessageID != msg3.ID || att2.Status != models.AttachmentStatusPending {
		t.Fatalf("second attachment links/status mismatch: message_id=%d status=%q", att2.MessageID, att2.Status)
	}

	pushed = queued.Pushed[jobs.DownloadWhatsAppMediaJob]()
	if len(pushed) != 2 {
		t.Fatalf("download jobs pushed after new-media delivery = %d, want 2", len(pushed))
	}
	if pushed[0].Job.AttachmentID != att1.ID {
		t.Fatalf("first download job attachment_id = %d, want %d", pushed[0].Job.AttachmentID, att1.ID)
	}
	if pushed[1].Job.AttachmentID != att2.ID || pushed[1].Job.AttachmentID == 0 {
		t.Fatalf("second download attachment_id = %d, want inserted nonzero id %d", pushed[1].Job.AttachmentID, att2.ID)
	}
	if pushed[1].Job.AttachmentUUID != att2.UUID ||
		pushed[1].Job.MessageID != msg3.ID ||
		pushed[1].Job.ExternalMediaID != "wa-media-conflict-b" {
		t.Fatalf("second download job does not reference the newly inserted attachment: %+v", pushed[1].Job)
	}
	for i, p := range pushed {
		if p.Job.AttachmentID == 0 {
			t.Fatalf("download job %d dispatched with attachment_id = 0", i)
		}
		if p.Job.AttachmentID != att1.ID && p.Job.AttachmentID != att2.ID {
			t.Fatalf("download job %d references unknown attachment id %d", i, p.Job.AttachmentID)
		}
	}

	// Without a wamid there is no message-level deduplication, but the
	// attachment conflict path must still skip the duplicate download.
	noWamid := mediaJob("wamid.att-conflict-unused", "wa-media-conflict-a")
	noWamid.ExternalMessageID = nil
	client.Attempt(noWamid).AssertSucceeded()
	loadState()
	if len(msgs) != 4 {
		t.Fatalf("messages after wamid-less delivery = %d, want 4", len(msgs))
	}
	if len(atts) != 2 {
		t.Fatalf("attachments after wamid-less delivery = %d, want 2 (conflict still skips insert)", len(atts))
	}
	if got := len(queued.Pushed[jobs.DownloadWhatsAppMediaJob]()); got != 2 {
		t.Fatalf("download jobs pushed after wamid-less conflict delivery = %d, want 2", got)
	}
	dispatched.AssertDispatchedTimes[conversation.MessageReceived](4)
	broadcasts.AssertBroadcastedTimes[ws.MessageReceived](4)
}
