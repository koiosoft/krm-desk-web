package jobs_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/queuetest"
	"go.laravel.com/str"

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

// decodeRecordedEvent re-marshals a recorded broadcast payload (a decoded
// map[string]any) back into a typed event so tests can assert on struct fields.
func decodeRecordedEvent[T any](t *testing.T, ev ws.RecordedEvent) T {
	t.Helper()

	data, err := json.Marshal(ev.Payload)
	if err != nil {
		t.Fatalf("marshal recorded %s payload: %v", ev.EventName, err)
	}
	var out T
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("unmarshal recorded %s payload: %v", ev.EventName, err)
	}
	return out
}

// recordedEventsNamed returns recorded broadcasts matching eventName. Job
// post-COMMIT publishes go through jobs.resolveBroadcaster() (see
// newOfflineJobRecorder), bypassing the Laravel broadcast driver that
// broadcasttest intercepts, so the RecordingBroadcaster is the only observer.
func recordedEventsNamed(recorder *ws.RecordingBroadcaster, eventName string) []ws.RecordedEvent {
	var out []ws.RecordedEvent
	for _, ev := range recorder.Events() {
		if ev.EventName == eventName {
			out = append(out, ev)
		}
	}
	return out
}

func assertRecordedCount(t *testing.T, recorder *ws.RecordingBroadcaster, eventName string, want int) {
	t.Helper()

	if got := len(recordedEventsNamed(recorder, eventName)); got != want {
		t.Fatalf("%s broadcasts = %d, want %d: %+v", eventName, got, want, recorder.Events())
	}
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

// assertRecordedMessageReceived fails unless at least one recorded
// message.received broadcast satisfies match.
func assertRecordedMessageReceived(t *testing.T, recorder *ws.RecordingBroadcaster, match func(ws.MessageReceived) bool) {
	t.Helper()

	for _, ev := range recordedEventsNamed(recorder, ws.EventMessageReceived) {
		if match(decodeRecordedEvent[ws.MessageReceived](t, ev)) {
			return
		}
	}
	t.Fatalf("no message.received broadcast matched predicate: %+v", recorder.Events())
}

func TestProcessIncomingMessageJobResolvesContactCreatesConversationAndBroadcasts(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedIncomingJobTenant(t, ctx, "incoming-create", models.InboxChannelWhatsApp)

	dispatched := eventtest.New(client)
	recorder := newOfflineJobRecorder(t)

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

	assertRecordedCount(t, recorder, ws.EventMessageReceived, 1)
	recorded := recordedEventsNamed(recorder, ws.EventMessageReceived)
	if len(recorded) != 1 {
		t.Fatalf("message.received broadcasts = %d, want 1: %+v", len(recorded), recorder.Events())
	}
	if len(recorded[0].Channels) != 2 ||
		recorded[0].Channels[0] != "private-tenant."+fix.tenantUUID+".inboxes" ||
		recorded[0].Channels[1] != "private-tenant."+fix.tenantUUID+".conversation."+conv.UUID {
		t.Fatalf("broadcast channels = %v, want tenant inbox + conversation channels", recorded[0].Channels)
	}
	ev := decodeRecordedEvent[ws.MessageReceived](t, recorded[0])
	if ev.MessageUUID != msg.UUID || ev.ContactUUID != contact.UUID {
		t.Fatalf("broadcast payload mismatch: %+v", ev)
	}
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
	recorder := newOfflineJobRecorder(t)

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
	var inboundCount int
	var noteCount int
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		refreshed, err = model.Query[models.Conversation]().WhereEq("id", conv.ID).First(txCtx)
		if err != nil {
			return err
		}
		inboundCount, err = model.Query[models.Message]().
			WhereEq("conversation_id", conv.ID).
			WhereEq("direction", models.MessageDirectionInbound).
			Count(txCtx)
		if err != nil {
			return err
		}
		noteCount, err = model.Query[models.Message]().
			WhereEq("conversation_id", conv.ID).
			WhereEq("direction", models.MessageDirectionInternalNote).
			Count(txCtx)
		return err
	}); err != nil {
		t.Fatalf("inspect after duplicate: %v", err)
	}

	if inboundCount != 1 {
		t.Fatalf("inbound message count = %d, want 1", inboundCount)
	}
	if noteCount != 1 {
		t.Fatalf("reopen internal note count = %d, want 1", noteCount)
	}
	if afterFirst.UnreadCount != 1 || refreshed.UnreadCount != 1 {
		t.Fatalf("unread_count afterFirst=%d refreshed=%d, want 1/1", afterFirst.UnreadCount, refreshed.UnreadCount)
	}
	if refreshed.Status != models.ConversationStatusAbandoned {
		t.Fatalf("duplicate delivery unexpectedly changed status to %q", refreshed.Status)
	}
	if refreshed.LastMessageAt == nil || !refreshed.LastMessageAt.Equal(secondAt) {
		t.Fatalf("duplicate delivery unexpectedly updated last_message_at to %v", refreshed.LastMessageAt)
	}

	dispatched.AssertDispatchedTimes[conversation.MessageReceived](1)
	assertRecordedCount(t, recorder, ws.EventMessageReceived, 1)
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
	recorder := newOfflineJobRecorder(t)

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
	if refreshed.UnreadCount != 2 {
		t.Fatalf("unread_count = %d, want 2", refreshed.UnreadCount)
	}
	var inboundMsgs []models.Message
	var noteMsgs []models.Message
	for _, m := range msgs {
		switch m.Direction {
		case models.MessageDirectionInbound:
			inboundMsgs = append(inboundMsgs, m)
		case models.MessageDirectionInternalNote:
			noteMsgs = append(noteMsgs, m)
		}
	}
	if len(inboundMsgs) != 2 || len(noteMsgs) != 1 || len(msgs) != 3 {
		t.Fatalf("got total=%d inbound=%d notes=%d, want 3/2/1", len(msgs), len(inboundMsgs), len(noteMsgs))
	}
	for i, m := range inboundMsgs {
		if m.SenderType != models.MessageSenderTypeContact || m.SenderAgentID != nil || m.ExternalMessageID != nil {
			t.Fatalf("inbound[%d] unexpected sender/external fields: %+v", i, m)
		}
	}

	dispatched.AssertDispatchedTimes[conversation.MessageReceived](2)
	assertRecordedCount(t, recorder, ws.EventMessageReceived, 2)
}

func TestProcessIncomingMessageJobRejectsCrossTenantRecordsAndRollsBackEvents(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fixA := seedIncomingJobTenant(t, ctx, "incoming-rls-a", models.InboxChannelEmail)
	fixB := seedIncomingJobTenant(t, ctx, "incoming-rls-b", models.InboxChannelEmail)

	dispatched := eventtest.New(client)
	recorder := newOfflineJobRecorder(t)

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
	if got := len(recorder.Events()); got != 0 {
		t.Fatalf("expected no broadcasts, got %d: %+v", got, recorder.Events())
	}
}

func TestProcessIncomingMessageJobQueueSerializationRoundTrip(t *testing.T) {
	client := tests.New(t, laraveltest.Queue("database"))
	ctx := client.Context()
	fix := seedIncomingJobTenant(t, ctx, "incoming-queue", models.InboxChannelEmail)

	dispatched := eventtest.New(client)
	recorder := newOfflineJobRecorder(t)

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
	assertRecordedCount(t, recorder, ws.EventMessageReceived, 1)
}

func TestProcessIncomingMessageJobWhatsAppMediaAttachmentIdempotencyAndAfterCommit(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedIncomingJobTenant(t, ctx, "incoming-wa-media", models.InboxChannelWhatsApp)
	emailFix := seedIncomingJobTenant(t, ctx, "incoming-email-media", models.InboxChannelEmail)

	dispatched := eventtest.New(client)
	recorder := newOfflineJobRecorder(t)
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
	assertRecordedCount(t, recorder, ws.EventMessageReceived, 1)
	assertRecordedMessageReceived(t, recorder, func(ev ws.MessageReceived) bool {
		return ev.MessageUUID == msg.UUID &&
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
	assertRecordedCount(t, recorder, ws.EventMessageReceived, 1)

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
	assertRecordedCount(t, recorder, ws.EventMessageReceived, 1)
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
	recorder := newOfflineJobRecorder(t)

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
	assertRecordedCount(t, recorder, ws.EventMessageReceived, 3)
	assertRecordedMessageReceived(t, recorder, func(ev ws.MessageReceived) bool {
		return ev.ExternalMessageID != nil && *ev.ExternalMessageID == wamid2 &&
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
	t.Setenv("APP_ENV", "testing")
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
	recorder := newOfflineJobRecorder(t)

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
	assertRecordedCount(t, recorder, ws.EventMessageReceived, 1)
	dispatched.AssertDispatchedTimes[conversation.AttachmentUpdated](1)
	assertRecordedCount(t, recorder, ws.EventAttachmentUpdated, 1)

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
	recorder := newOfflineJobRecorder(t)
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
	assertRecordedCount(t, recorder, ws.EventMessageReceived, 1)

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
	assertRecordedCount(t, recorder, ws.EventMessageReceived, 1)

	// A distinct wamid after resolution reopens the same resolved conversation.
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

	var inboundCount int
	var noteCount int
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		convCount, err = model.Query[models.Conversation]().WhereEq("inbox_id", fix.inbox.ID).Count(txCtx)
		if err != nil {
			return err
		}
		reloaded, err = model.Query[models.Conversation]().WhereEq("id", conv.ID).First(txCtx)
		if err != nil {
			return err
		}
		inboundCount, err = model.Query[models.Message]().
			WhereEq("tenant_id", fix.tenantID).
			WhereEq("direction", models.MessageDirectionInbound).
			Count(txCtx)
		if err != nil {
			return err
		}
		noteCount, err = model.Query[models.Message]().
			WhereEq("tenant_id", fix.tenantID).
			WhereEq("direction", models.MessageDirectionInternalNote).
			Count(txCtx)
		return err
	}); err != nil {
		t.Fatalf("inspect state after new wamid: %v", err)
	}

	if convCount != 1 {
		t.Fatalf("conversation count after new wamid = %d, want 1", convCount)
	}
	if reloaded.UUID != conv.UUID || reloaded.Status != models.ConversationStatusOpen || reloaded.UnreadCount != 2 {
		t.Fatalf("reloaded conversation = %+v, want uuid=%s status=open unread_count=2", reloaded, conv.UUID)
	}
	if reloaded.MessagingWindowExpiresAt == nil || !reloaded.MessagingWindowExpiresAt.Equal(later.Add(24*time.Hour)) {
		t.Fatalf("messaging_window_expires_at = %v, want %v", reloaded.MessagingWindowExpiresAt, later.Add(24*time.Hour))
	}
	if inboundCount != 2 || noteCount != 1 {
		t.Fatalf("inbound=%d note=%d, want 2/1", inboundCount, noteCount)
	}
	dispatched.AssertDispatchedTimes[conversation.MessageReceived](2)
	assertRecordedCount(t, recorder, ws.EventMessageReceived, 2)
	assertRecordedCount(t, recorder, ws.EventConversationUpdated, 1)
	assertRecordedCount(t, recorder, ws.EventInternalNoteCreated, 1)
	queued.AssertPushedTimes[jobs.DownloadWhatsAppMediaJob](1)
}

func TestProcessIncomingMessageJobAttachmentConflictSkipsDownloadDispatch(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedIncomingJobTenant(t, ctx, "incoming-att-conflict", models.InboxChannelWhatsApp)

	dispatched := eventtest.New(client)
	recorder := newOfflineJobRecorder(t)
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
	assertRecordedCount(t, recorder, ws.EventMessageReceived, 2)
	assertRecordedMessageReceived(t, recorder, func(ev ws.MessageReceived) bool {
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
	assertRecordedCount(t, recorder, ws.EventMessageReceived, 4)
}

func TestProcessIncomingMessageJobAppliesWhatsAppMediaIngestionPolicies(t *testing.T) {
	t.Run("ignore mode skips attachment creation download dispatch and reply", func(t *testing.T) {
		client := tests.New(t)
		ctx := client.Context()
		fix := seedIncomingJobTenant(t, ctx, "incoming-wa-ignore", models.InboxChannelWhatsApp)

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.inbox, db.Values{
				"media_ingestion": models.InboxMediaIngestionIgnore,
			})
		}); err != nil {
			t.Fatalf("set media_ingestion=ignore: %v", err)
		}

		dispatched := eventtest.New(client)
		recorder := newOfflineJobRecorder(t)
		queued := queuetest.New(client)

		now := time.Date(2026, 12, 26, 18, 0, 0, 0, time.UTC)
		client.TravelTo(now)

		phone := "15556660001"
		wamid := "wamid.ignore-1"
		client.Attempt(jobs.ProcessIncomingMessageJob{
			TenantID:   fix.tenantID,
			TenantUUID: fix.tenantUUID,
			InboxID:    fix.inbox.ID,
			Contact: services.ContactInput{
				Name:  "Ignore Sender",
				Phone: &phone,
			},
			ExternalThreadID:  &phone,
			ExternalMessageID: &wamid,
			Body:              "[image]",
			ChannelMetadata: map[string]any{
				"provider":                 "whatsapp",
				"message_type":             "image",
				"whatsapp_media_id":        "wa-ignore-media-1",
				"whatsapp_media_mime_type": "image/jpeg",
				"whatsapp_media_filename":  "photo.jpg",
			},
		}).AssertSucceeded()

		var (
			msgs []models.Message
			atts []models.Attachment
		)
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			var err error
			msgs, err = model.Query[models.Message]().WhereEq("tenant_id", fix.tenantID).OrderBy("id").Get(txCtx)
			if err != nil {
				return err
			}
			atts, err = model.Query[models.Attachment]().WhereEq("tenant_id", fix.tenantID).Get(txCtx)
			return err
		}); err != nil {
			t.Fatalf("inspect state: %v", err)
		}

		if len(msgs) != 1 || msgs[0].Direction != models.MessageDirectionInbound || msgs[0].Body != "[image]" {
			t.Fatalf("unexpected messages: %+v", msgs)
		}
		if len(atts) != 0 {
			t.Fatalf("expected 0 attachments for ignore mode, got %d", len(atts))
		}
		queued.AssertNothingPushed()
		dispatched.AssertDispatchedTimes[conversation.MessageReceived](1)
		dispatched.AssertDispatched(func(ev conversation.MessageReceived) bool {
			return ev.MessageUUID == msgs[0].UUID && len(ev.Attachments) == 0
		})
		assertRecordedCount(t, recorder, ws.EventMessageReceived, 1)
	})

	t.Run("reject mode skips attachment creates system reply dispatches SendOutgoingMessageJob deduplicates and rolls back cleanly", func(t *testing.T) {
		client := tests.New(t)
		ctx := client.Context()
		fix := seedIncomingJobTenant(t, ctx, "incoming-wa-reject", models.InboxChannelWhatsApp)

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.inbox, db.Values{
				"media_ingestion": models.InboxMediaIngestionReject,
			})
		}); err != nil {
			t.Fatalf("set media_ingestion=reject: %v", err)
		}

		dispatched := eventtest.New(client)
		recorder := newOfflineJobRecorder(t)
		queued := queuetest.New(client)

		now := time.Date(2026, 12, 26, 19, 0, 0, 0, time.UTC)
		client.TravelTo(now)

		phone := "15556660002"
		wamid := "wamid.reject-1"
		job := jobs.ProcessIncomingMessageJob{
			TenantID:   fix.tenantID,
			TenantUUID: fix.tenantUUID,
			InboxID:    fix.inbox.ID,
			Contact: services.ContactInput{
				Name:  "Reject Sender",
				Phone: &phone,
			},
			ExternalThreadID:  &phone,
			ExternalMessageID: &wamid,
			Body:              "[document]",
			ChannelMetadata: map[string]any{
				"provider":                 "whatsapp",
				"message_type":             "document",
				"whatsapp_media_id":        "wa-reject-media-1",
				"whatsapp_media_mime_type": "application/pdf",
				"whatsapp_media_filename":  "invoice.pdf",
			},
		}
		client.Attempt(job).AssertSucceeded()

		var (
			msgs []models.Message
			atts []models.Attachment
			conv models.Conversation
		)
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			var err error
			msgs, err = model.Query[models.Message]().WhereEq("tenant_id", fix.tenantID).OrderBy("id").Get(txCtx)
			if err != nil {
				return err
			}
			atts, err = model.Query[models.Attachment]().WhereEq("tenant_id", fix.tenantID).Get(txCtx)
			if err != nil {
				return err
			}
			conv, err = model.Query[models.Conversation]().WhereEq("inbox_id", fix.inbox.ID).First(txCtx)
			return err
		}); err != nil {
			t.Fatalf("inspect state: %v", err)
		}

		if len(atts) != 0 {
			t.Fatalf("expected 0 attachments for reject mode, got %d", len(atts))
		}
		if len(msgs) != 2 {
			t.Fatalf("expected 2 messages (inbound + outbound system rejection), got %d", len(msgs))
		}
		inboundMsg, rejectionMsg := msgs[0], msgs[1]
		if inboundMsg.Direction != models.MessageDirectionInbound {
			t.Fatalf("msgs[0] direction = %q, want inbound", inboundMsg.Direction)
		}
		if rejectionMsg.Direction != models.MessageDirectionOutbound ||
			rejectionMsg.SenderType != models.MessageSenderTypeSystem ||
			rejectionMsg.SenderAgentID != nil ||
			rejectionMsg.DeliveryStatus != models.MessageDeliveryStatusPending ||
			rejectionMsg.Body != services.DefaultWhatsAppMediaRejectionMessage {
			t.Fatalf("unexpected rejection message: %+v", rejectionMsg)
		}
		if conv.MessagingWindowExpiresAt == nil || !conv.MessagingWindowExpiresAt.Equal(now.Add(24*time.Hour)) {
			t.Fatalf("messaging_window_expires_at = %v, want %v", conv.MessagingWindowExpiresAt, now.Add(24*time.Hour))
		}

		queued.AssertPushedTimes[jobs.DownloadWhatsAppMediaJob](0)
		queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
		queued.AssertPushed(func(pushed queuetest.Job[jobs.SendOutgoingMessageJob]) bool {
			return pushed.Job.TenantID == fix.tenantID &&
				pushed.Job.TenantUUID == fix.tenantUUID &&
				pushed.Job.MessageID == rejectionMsg.ID
		})
		dispatched.AssertDispatchedTimes[conversation.MessageReceived](1)
		assertRecordedCount(t, recorder, ws.EventMessageReceived, 1)

		// Duplicate wamid must not emit a second rejection message or job.
		client.Attempt(job).AssertSucceeded()
		queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)

		// Outer transaction rollback must not commit inbound/rejection messages or dispatch SendOutgoingMessageJob.
		err := db.Transaction(ctx, func(txCtx context.Context) error {
			rollbackWamid := "wamid.reject-rollback"
			if err := (jobs.ProcessIncomingMessageJob{
				TenantID:   fix.tenantID,
				TenantUUID: fix.tenantUUID,
				InboxID:    fix.inbox.ID,
				Contact: services.ContactInput{
					Name:  "Rollback Reject",
					Phone: new("15556660099"),
				},
				ExternalThreadID:  new("15556660099"),
				ExternalMessageID: &rollbackWamid,
				Body:              "[image]",
				ChannelMetadata: map[string]any{
					"provider":          "whatsapp",
					"message_type":      "image",
					"whatsapp_media_id": "wa-reject-rollback",
				},
			}).Handle(txCtx); err != nil {
				return err
			}
			return errors.New("abort outer transaction")
		})
		if err == nil {
			t.Fatal("expected rollback error")
		}
		queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
		dispatched.AssertDispatchedTimes[conversation.MessageReceived](1)
		assertRecordedCount(t, recorder, ws.EventMessageReceived, 1)
	})

	t.Run("reject mode delivers rejection message via SendOutgoingMessageJob on database queue", func(t *testing.T) {
		appKey := crypt.GenerateKey(crypt.AES256CBC)
		client := tests.New(t,
			laraveltest.Env(map[string]string{"APP_KEY": appKey}),
			laraveltest.Queue("database"),
		)
		ctx := client.Context()
		fix := seedIncomingJobTenant(t, ctx, "incoming-wa-reject-e2e", models.InboxChannelWhatsApp)

		encCfg, err := inbox.EncryptConfig(ctx, inbox.Config{
			"phone_number_id": "11223399",
			"access_token":    "EAA-reject-e2e-token",
			"verify_token":    "reject-verify-token",
			"api_version":     "v21.0",
		})
		if err != nil {
			t.Fatalf("EncryptConfig: %v", err)
		}
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.inbox, db.Values{
				"encrypted_config": encCfg,
				"media_ingestion":  models.InboxMediaIngestionReject,
			})
		}); err != nil {
			t.Fatalf("update inbox: %v", err)
		}

		var sentBodies []string
		reg := inbox.NewRegistry()
		if err := reg.Register(stubTestDriver{
			channel: models.InboxChannelWhatsApp,
			sendFn: func(_ context.Context, msg inbox.OutboundMessage) (inbox.SendResult, error) {
				sentBodies = append(sentBodies, msg.Message.Body)
				extID := "wamid.out-reject-1"
				return inbox.SendResult{
					Channel:           models.InboxChannelWhatsApp,
					ExternalMessageID: &extID,
				}, nil
			},
		}); err != nil {
			t.Fatalf("register stub driver: %v", err)
		}
		t.Cleanup(jobs.WithChannelDriverRegistry(reg))

		dispatched := eventtest.New(client)
		recorder := newOfflineJobRecorder(t)

		phone := "15556660003"
		wamid := "wamid.reject-e2e-1"
		if _, err := queue.Dispatch(ctx, jobs.ProcessIncomingMessageJob{
			TenantID:   fix.tenantID,
			TenantUUID: fix.tenantUUID,
			InboxID:    fix.inbox.ID,
			Contact: services.ContactInput{
				Name:  "Reject E2E",
				Phone: &phone,
			},
			ExternalThreadID:  &phone,
			ExternalMessageID: &wamid,
			Body:              "[audio]",
			ChannelMetadata: map[string]any{
				"provider":          "whatsapp",
				"message_type":      "audio",
				"whatsapp_media_id": "wa-reject-e2e-1",
			},
		}); err != nil {
			t.Fatalf("dispatch ProcessIncomingMessageJob: %v", err)
		}

		client.Command("queue:work --stop-when-empty").AssertSuccessful()
		client.AssertDatabaseCount("jobs", 0)

		if len(sentBodies) != 1 || sentBodies[0] != services.DefaultWhatsAppMediaRejectionMessage {
			t.Fatalf("sentBodies = %#v, want [%q]", sentBodies, services.DefaultWhatsAppMediaRejectionMessage)
		}

		var (
			attCount int
			outMsg   models.Message
		)
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			var err error
			attCount, err = model.Query[models.Attachment]().WhereEq("tenant_id", fix.tenantID).Count(txCtx)
			if err != nil {
				return err
			}
			outMsg, err = model.Query[models.Message]().
				WhereEq("tenant_id", fix.tenantID).
				WhereEq("direction", models.MessageDirectionOutbound).
				First(txCtx)
			return err
		}); err != nil {
			t.Fatalf("inspect db: %v", err)
		}

		if attCount != 0 {
			t.Fatalf("attCount = %d, want 0", attCount)
		}
		if outMsg.DeliveryStatus != models.MessageDeliveryStatusSent || outMsg.ExternalMessageID == nil || *outMsg.ExternalMessageID != "wamid.out-reject-1" {
			t.Fatalf("unexpected delivered rejection message: %+v", outMsg)
		}
		dispatched.AssertDispatchedTimes[conversation.MessageReceived](1)
		dispatched.AssertDispatchedTimes[conversation.MessageSent](1)
		assertRecordedCount(t, recorder, ws.EventMessageReceived, 1)
		assertRecordedCount(t, recorder, ws.EventMessageSent, 1)
	})
}

type selectiveFailQueueDriver struct {
	match  string
	err    error
	pushes []string
}

func (d *selectiveFailQueueDriver) Push(_ context.Context, _ string, payload []byte, _ time.Duration) error {
	var envelope struct {
		Job string `json:"job"`
	}
	_ = json.Unmarshal(payload, &envelope)
	d.pushes = append(d.pushes, envelope.Job)
	if d.match == "" || strings.Contains(string(payload), d.match) {
		return d.err
	}
	return nil
}

func (*selectiveFailQueueDriver) Reserve(context.Context, []string) (queue.Reserved, error) {
	return nil, nil
}

func (*selectiveFailQueueDriver) Clear(context.Context, string) (int64, error) {
	return 0, nil
}

func TestProcessIncomingMessageJobDispatchesAITurnAfterCommitWithCoalesceDelay(t *testing.T) {
	t.Run("enqueues ProcessAITurnJob with effective delay and date.Now, deduplicates, and respects eligibility", func(t *testing.T) {
		client := newAIJobTestClient(t)
		ctx := client.Context()
		fix := seedAIJobFixture(t, ctx, "incoming-ai-dispatch")

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			if err := model.Update(txCtx, &fix.assignedConfig, db.Values{
				"overrides": db.NewJSON(map[string]any{"coalesce_window_ms": 2500}),
			}); err != nil {
				return err
			}
			return model.Update(txCtx, &fix.conversation, db.Values{
				"assigned_agent_id": fix.assignedAIAgent.ID,
			})
		}); err != nil {
			t.Fatalf("configure assigned AI override: %v", err)
		}

		queued := queuetest.New(client)
		dispatched := eventtest.New(client)
		recorder := newOfflineJobRecorder(t)

		frozenNow := time.Date(2026, 12, 26, 21, 0, 0, 0, time.UTC)
		client.TravelTo(frozenNow)

		wamid := "wamid.ai-eligible-1"
		job := jobs.ProcessIncomingMessageJob{
			TenantID:          fix.tenantID,
			TenantUUID:        fix.tenantUUID,
			InboxID:           fix.inbox.ID,
			ConversationID:    fix.conversation.ID,
			ExternalMessageID: &wamid,
			Body:              "Need help with my order",
		}
		client.Attempt(job).AssertSucceeded()

		var createdMsg models.Message
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			var err error
			createdMsg, err = model.Query[models.Message]().
				WhereEq("tenant_id", fix.tenantID).
				WhereEq("external_message_id", wamid).
				First(txCtx)
			return err
		}); err != nil {
			t.Fatalf("load inbound message: %v", err)
		}

		queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)
		queued.AssertPushed(func(pushed queuetest.Job[jobs.ProcessAITurnJob]) bool {
			return pushed.Delay == 2500*time.Millisecond &&
				pushed.Job.TenantID == fix.tenantID &&
				pushed.Job.TenantUUID == fix.tenantUUID &&
				pushed.Job.ConversationID == fix.conversation.ID &&
				pushed.Job.ConversationUUID == fix.conversation.UUID &&
				pushed.Job.TriggerMessageID == createdMsg.ID &&
				pushed.Job.EnqueuedAt.Equal(frozenNow)
		})
		dispatched.AssertDispatchedTimes[conversation.MessageReceived](1)
		assertRecordedCount(t, recorder, ws.EventMessageReceived, 1)

		// Duplicate wamid must not enqueue a second AI turn.
		client.Attempt(job).AssertSucceeded()
		queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)

		// Paused AI conversation must not enqueue an AI turn.
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conversation, db.Values{
				"ai_paused": true,
			})
		}); err != nil {
			t.Fatalf("pause AI: %v", err)
		}
		pausedWamid := "wamid.ai-paused-2"
		client.Attempt(jobs.ProcessIncomingMessageJob{
			TenantID:          fix.tenantID,
			TenantUUID:        fix.tenantUUID,
			InboxID:           fix.inbox.ID,
			ConversationID:    fix.conversation.ID,
			ExternalMessageID: &pausedWamid,
			Body:              "Paused message",
		}).AssertSucceeded()
		queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)

		// Conversation assigned to a human agent must not enqueue an AI turn.
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			humanUserID, err := db.SelectOne[int64](txCtx, `
				INSERT INTO users (name, email, password, created_at, updated_at)
				VALUES ('Human Tester', 'human-ai-test@example.test', 'hash', NOW(), NOW())
				RETURNING id
			`)
			if err != nil {
				return err
			}
			if _, err := db.Exec(txCtx, `
				INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
				VALUES (?, ?, 'agent', 'online', NOW(), NOW())
			`, fix.tenantID, humanUserID); err != nil {
				return err
			}
			human := models.Agent{
				TenantID:    fix.tenantID,
				UUID:        str.UUID7(),
				Kind:        models.AgentKindHuman,
				UserID:      &humanUserID,
				DisplayName: "Human Agent",
				IsActive:    true,
			}
			if err := model.Create(txCtx, &human); err != nil {
				return err
			}
			return model.Update(txCtx, &fix.conversation, db.Values{
				"ai_paused":         false,
				"assigned_agent_id": human.ID,
			})
		}); err != nil {
			t.Fatalf("assign human agent: %v", err)
		}
		humanWamid := "wamid.ai-human-3"
		client.Attempt(jobs.ProcessIncomingMessageJob{
			TenantID:          fix.tenantID,
			TenantUUID:        fix.tenantUUID,
			InboxID:           fix.inbox.ID,
			ConversationID:    fix.conversation.ID,
			ExternalMessageID: &humanWamid,
			Body:              "Human handled message",
		}).AssertSucceeded()
		queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)

		// Outer transaction rollback must not enqueue ProcessAITurnJob.
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conversation, db.Values{
				"assigned_agent_id": nil,
				"ai_paused":         false,
			})
		}); err != nil {
			t.Fatalf("restore default AI eligibility: %v", err)
		}
		// The rollback subtree must start from the default AI eligibility: an
		// earlier case in this test pauses the default profile and the mutation
		// is deliberately restored here (mirroring the conversation restore
		// above) so the rollback case still dispatches AI turn work.
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.defaultProfile, db.Values{
				"handoff_message": nil,
			})
		}); err != nil {
			t.Fatalf("restore default profile AI eligibility: %v", err)
		}
		rollbackErr := db.Transaction(ctx, func(txCtx context.Context) error {
			rbWamid := "wamid.ai-rollback-4"
			if err := (jobs.ProcessIncomingMessageJob{
				TenantID:          fix.tenantID,
				TenantUUID:        fix.tenantUUID,
				InboxID:           fix.inbox.ID,
				ConversationID:    fix.conversation.ID,
				ExternalMessageID: &rbWamid,
				Body:              "Should rollback",
			}).Handle(txCtx); err != nil {
				return err
			}
			return errors.New("abort outer transaction")
		})
		if rollbackErr == nil {
			t.Fatal("expected outer transaction rollback error")
		}
		queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)
	})

	t.Run("layer 1 media ingestion store ignore reject interaction with AI turn dispatch", func(t *testing.T) {
		for _, mode := range []string{
			models.InboxMediaIngestionStore,
			models.InboxMediaIngestionIgnore,
			models.InboxMediaIngestionReject,
		} {
			t.Run(mode, func(t *testing.T) {
				client := newAIJobTestClient(t)
				ctx := client.Context()
				fix := seedAIJobFixture(t, ctx, "incoming-ai-media-"+mode)

				if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
					return model.Update(txCtx, &fix.inbox, db.Values{
						"media_ingestion": mode,
					})
				}); err != nil {
					t.Fatalf("set media_ingestion=%s: %v", mode, err)
				}

				queued := queuetest.New(client)
				frozenNow := time.Date(2026, 12, 26, 21, 30, 0, 0, time.UTC)
				client.TravelTo(frozenNow)

				mediaWamid := "wamid.ai-media-" + mode
				client.Attempt(jobs.ProcessIncomingMessageJob{
					TenantID:          fix.tenantID,
					TenantUUID:        fix.tenantUUID,
					InboxID:           fix.inbox.ID,
					ConversationID:    fix.conversation.ID,
					ExternalMessageID: &mediaWamid,
					Body:              "[image]",
					ChannelMetadata: map[string]any{
						"provider":                 "whatsapp",
						"message_type":             "image",
						"whatsapp_media_id":        "wa-ai-media-" + mode,
						"whatsapp_media_mime_type": "image/jpeg",
						"whatsapp_media_filename":  "photo.jpg",
					},
				}).AssertSucceeded()

				switch mode {
				case models.InboxMediaIngestionStore:
					queued.AssertPushedTimes[jobs.DownloadWhatsAppMediaJob](1)
					queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](0)
					queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)
				case models.InboxMediaIngestionIgnore:
					queued.AssertPushedTimes[jobs.DownloadWhatsAppMediaJob](0)
					queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](0)
					queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)
				case models.InboxMediaIngestionReject:
					queued.AssertPushedTimes[jobs.DownloadWhatsAppMediaJob](0)
					queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
					queued.AssertPushedTimes[jobs.ProcessAITurnJob](0)

					// Text-only inbound on a reject inbox still enqueues AI turn work.
					textWamid := "wamid.ai-text-on-reject"
					client.Attempt(jobs.ProcessIncomingMessageJob{
						TenantID:          fix.tenantID,
						TenantUUID:        fix.tenantUUID,
						InboxID:           fix.inbox.ID,
						ConversationID:    fix.conversation.ID,
						ExternalMessageID: &textWamid,
						Body:              "Plain text question",
					}).AssertSucceeded()
					queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
					queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)
				}
			})
		}
	})
}

func TestProcessIncomingMessageJobReturnsQueueDispatchErrorsDirectlyAfterCommit(t *testing.T) {
	// Pin the post-COMMIT broadcaster so this test cannot observe, or be
	// broken by, a *ws.RecordingBroadcaster double some sibling test left
	// installed: the double records in memory instead of queueing the
	// framework laravel.broadcast.deliver job through the queue driver that
	// pushes are counted on below.
	t.Cleanup(jobs.WithBroadcaster(nil))

	sentinelErr := errors.New("redis queue unavailable")
	driver := &selectiveFailQueueDriver{
		match: "ProcessAITurnJob",
		err:   sentinelErr,
	}

	client := newAIJobTestClient(t,
		laraveltest.OptionFunc(func(_ testing.TB, opts *laravel.Options) {
			opts.QueueConnections = map[string]queue.Connection{
				"failing-redis": {Driver: driver, Queue: "default"},
			}
		}),
		laraveltest.Queue("failing-redis"),
	)
	ctx := client.Context()
	fix := seedAIJobFixture(t, ctx, "incoming-ai-redis-err")

	wamid := "wamid.ai-redis-err-1"
	err := (jobs.ProcessIncomingMessageJob{
		TenantID:          fix.tenantID,
		TenantUUID:        fix.tenantUUID,
		InboxID:           fix.inbox.ID,
		ConversationID:    fix.conversation.ID,
		ExternalMessageID: &wamid,
		Body:              "[image]",
		ChannelMetadata: map[string]any{
			"provider":                 "whatsapp",
			"message_type":             "image",
			"whatsapp_media_id":        "wa-ai-redis-err-1",
			"whatsapp_media_mime_type": "image/jpeg",
			"whatsapp_media_filename":  "photo.jpg",
		},
	}).Handle(ctx)
	if !errors.Is(err, sentinelErr) {
		t.Fatalf("ProcessIncomingMessageJob.Handle error = %v, want %v", err, sentinelErr)
	}
	// Three jobs are dispatched after COMMIT: the media download, the queued
	// framework broadcast delivery for the received message, and the AI turn
	// that fails to enqueue. A *ws.RecordingBroadcaster override would swallow
	// the broadcast delivery and leave only two pushes here.
	if len(driver.pushes) != 3 {
		t.Fatalf("queue driver pushes = %v, want 3 pushes: DownloadWhatsAppMediaJob, laravel.broadcast.deliver, ProcessAITurnJob", driver.pushes)
	}
	wantPushes := []string{"DownloadWhatsAppMediaJob", "laravel.broadcast.deliver", "ProcessAITurnJob"}
	for i, want := range wantPushes {
		if !strings.Contains(driver.pushes[i], want) {
			t.Fatalf("push %d = %q, want %q (pushes=%v)", i, driver.pushes[i], want, driver.pushes)
		}
	}

	// Inbound message and pending attachment were already committed before the post-commit dispatch failure.
	var (
		msgCount int
		attCount int
	)
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var qErr error
		msgCount, qErr = model.Query[models.Message]().
			WhereEq("tenant_id", fix.tenantID).
			WhereEq("external_message_id", wamid).
			Count(txCtx)
		if qErr != nil {
			return qErr
		}
		attCount, qErr = model.Query[models.Attachment]().
			WhereEq("tenant_id", fix.tenantID).
			Count(txCtx)
		return qErr
	}); err != nil {
		t.Fatalf("inspect committed rows: %v", err)
	}
	if msgCount != 1 || attCount != 1 {
		t.Fatalf("committed rows msg=%d att=%d, want 1/1", msgCount, attCount)
	}
}

func seedIncomingHumanAgent(t *testing.T, ctx context.Context, tenantID int64, email string) models.Agent {
	t.Helper()

	var human models.Agent
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		userID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO users (name, email, password, created_at, updated_at)
			VALUES ('Human Operator', ?, 'hash', NOW(), NOW())
			RETURNING id
		`, email)
		if err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
			VALUES (?, ?, 'agent', 'online', NOW(), NOW())
		`, tenantID, userID); err != nil {
			return err
		}
		human = models.Agent{
			TenantID:    tenantID,
			UUID:        str.UUID7(),
			Kind:        models.AgentKindHuman,
			UserID:      &userID,
			DisplayName: "Human Operator",
			IsActive:    true,
		}
		return model.Create(txCtx, &human)
	}); err != nil {
		t.Fatalf("seed human agent: %v", err)
	}
	return human
}

func TestProcessIncomingMessageJobTracksUnreadCountAndPublishesPostCommit(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedIncomingJobTenant(t, ctx, "incoming-unread", models.InboxChannelWhatsApp)

	dispatched := eventtest.New(client)
	recorder := newOfflineJobRecorder(t)

	phone := "15559990001"
	extThread := phone
	wamid1 := "wamid.unread-1"
	client.Attempt(jobs.ProcessIncomingMessageJob{
		TenantID:          fix.tenantID,
		TenantUUID:        fix.tenantUUID,
		InboxID:           fix.inbox.ID,
		Contact:           services.ContactInput{Name: "Unread Alice", Phone: &phone},
		ExternalThreadID:  &extThread,
		ExternalMessageID: &wamid1,
		Body:              "First",
	}).AssertSucceeded()

	var conv models.Conversation
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		conv, err = model.Query[models.Conversation]().WhereEq("external_thread_id", extThread).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("load conversation: %v", err)
	}
	if conv.UnreadCount != 1 {
		t.Fatalf("unread_count after first = %d, want 1", conv.UnreadCount)
	}

	// Set unread_count = 2 and verify atomic +1 -> 3 and post-commit broadcast payload.
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		return model.Update(txCtx, &conv, db.Values{"unread_count": 2})
	}); err != nil {
		t.Fatalf("seed unread_count=2: %v", err)
	}

	wamid2 := "wamid.unread-2"
	client.Attempt(jobs.ProcessIncomingMessageJob{
		TenantID:          fix.tenantID,
		TenantUUID:        fix.tenantUUID,
		InboxID:           fix.inbox.ID,
		ConversationID:    conv.ID,
		ExternalMessageID: &wamid2,
		Body:              "Second",
	}).AssertSucceeded()

	// Duplicate delivery must leave unread_count unchanged at 3.
	client.Attempt(jobs.ProcessIncomingMessageJob{
		TenantID:          fix.tenantID,
		TenantUUID:        fix.tenantUUID,
		InboxID:           fix.inbox.ID,
		ConversationID:    conv.ID,
		ExternalMessageID: &wamid2,
		Body:              "Second",
	}).AssertSucceeded()

	// Rolled-back outer transaction must leave unread_count at 3 and emit no events.
	rbErr := db.Transaction(ctx, func(txCtx context.Context) error {
		rbWamid := "wamid.unread-rb"
		if err := (jobs.ProcessIncomingMessageJob{
			TenantID:          fix.tenantID,
			TenantUUID:        fix.tenantUUID,
			InboxID:           fix.inbox.ID,
			ConversationID:    conv.ID,
			ExternalMessageID: &rbWamid,
			Body:              "Rolled back",
		}).Handle(txCtx); err != nil {
			return err
		}
		return errors.New("abort outer tx")
	})
	if rbErr == nil {
		t.Fatal("expected rollback error")
	}

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		conv, err = model.Query[models.Conversation]().WhereEq("id", conv.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload conversation: %v", err)
	}
	if conv.UnreadCount != 3 {
		t.Fatalf("unread_count after second+dup+rollback = %d, want 3", conv.UnreadCount)
	}

	dispatched.AssertDispatchedTimes[conversation.MessageReceived](2)
	dispatched.AssertDispatched(func(ev conversation.MessageReceived) bool {
		return ev.ExternalMessageID != nil && *ev.ExternalMessageID == wamid1 && ev.UnreadCount == 1
	})
	dispatched.AssertDispatched(func(ev conversation.MessageReceived) bool {
		return ev.ExternalMessageID != nil && *ev.ExternalMessageID == wamid2 && ev.UnreadCount == 3
	})
	assertRecordedCount(t, recorder, ws.EventMessageReceived, 2)
	assertRecordedMessageReceived(t, recorder, func(ev ws.MessageReceived) bool {
		return ev.ExternalMessageID != nil && *ev.ExternalMessageID == wamid2
	})
	recordedMsgs := recordedEventsNamed(recorder, ws.EventMessageReceived)
	if got, ok := recordedMsgs[1].Payload["unread_count"].(float64); !ok || int(got) != 3 {
		t.Fatalf("recorded message.received[1] unread_count = %v, want 3", recordedMsgs[1].Payload["unread_count"])
	}
}

func TestProcessIncomingMessageJobReopenBounceDecisionMatrix(t *testing.T) {
	wantBounceFields := []string{"status", "ai_paused", "ai_paused_at", "ai_pause_reason", "assigned_agent_id"}

	assertBounceUpdatedFields := func(t *testing.T, got []string) {
		t.Helper()
		if len(got) != len(wantBounceFields) {
			t.Fatalf("updated_fields = %v, want %v", got, wantBounceFields)
		}
		for i := range wantBounceFields {
			if got[i] != wantBounceFields[i] {
				t.Fatalf("updated_fields[%d] = %q, want %q (all=%v)", i, got[i], wantBounceFields[i], got)
			}
		}
	}

	for _, tc := range []struct {
		name           string
		initialStatus  string
		initialPaused  bool
		initialHuman   bool
		expectBounce   bool
		expectAITurn   bool
		expectAssigned bool
	}{
		{
			name:           "abandoned_unpaused_bounces_human_to_bot",
			initialStatus:  models.ConversationStatusAbandoned,
			initialPaused:  false,
			initialHuman:   true,
			expectBounce:   true,
			expectAITurn:   true,
			expectAssigned: true,
		},
		{
			name:           "abandoned_paused_bounces_and_clears_stale_pause",
			initialStatus:  models.ConversationStatusAbandoned,
			initialPaused:  true,
			initialHuman:   true,
			expectBounce:   true,
			expectAITurn:   true,
			expectAssigned: true,
		},
		{
			name:           "resolved_paused_bounces_and_clears_stale_pause",
			initialStatus:  models.ConversationStatusResolved,
			initialPaused:  true,
			initialHuman:   true,
			expectBounce:   true,
			expectAITurn:   true,
			expectAssigned: true,
		},
		{
			name:           "resolved_unpaused_bounces",
			initialStatus:  models.ConversationStatusResolved,
			initialPaused:  false,
			initialHuman:   false,
			expectBounce:   true,
			expectAITurn:   true,
			expectAssigned: true,
		},
		{
			name:           "open_paused_protected_no_bounce",
			initialStatus:  models.ConversationStatusOpen,
			initialPaused:  true,
			initialHuman:   true,
			expectBounce:   false,
			expectAITurn:   false,
			expectAssigned: false,
		},
		{
			name:           "open_unpaused_human_protected_no_bounce",
			initialStatus:  models.ConversationStatusOpen,
			initialPaused:  false,
			initialHuman:   true,
			expectBounce:   false,
			expectAITurn:   false,
			expectAssigned: false,
		},
		{
			name:           "open_unpaused_ai_retains_normal_ai_flow",
			initialStatus:  models.ConversationStatusOpen,
			initialPaused:  false,
			initialHuman:   false,
			expectBounce:   false,
			expectAITurn:   true,
			expectAssigned: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := newAIJobTestClient(t)
			ctx := client.Context()
			fix := seedAIJobFixture(t, ctx, "b3-"+tc.name)
			human := seedIncomingHumanAgent(t, ctx, fix.tenantID, "human-"+tc.name+"@example.test")

			now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
			pausedAt := now.Add(-2 * time.Hour)
			pauseReason := "human_takeover"
			client.TravelTo(now)

			updates := db.Values{
				"status":       tc.initialStatus,
				"unread_count": 1,
				"ai_paused":    tc.initialPaused,
			}
			if tc.initialPaused {
				updates["ai_paused_at"] = &pausedAt
				updates["ai_pause_reason"] = pauseReason
			}
			if tc.initialHuman {
				updates["assigned_agent_id"] = human.ID
			} else {
				updates["assigned_agent_id"] = fix.assignedAIAgent.ID
			}

			if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
				return model.Update(txCtx, &fix.conversation, updates)
			}); err != nil {
				t.Fatalf("configure conversation: %v", err)
			}

			queued := queuetest.New(client)
			dispatched := eventtest.New(client)
			recorder := newOfflineJobRecorder(t)

			wamid := "wamid.b3-" + tc.name
			client.Attempt(jobs.ProcessIncomingMessageJob{
				TenantID:          fix.tenantID,
				TenantUUID:        fix.tenantUUID,
				InboxID:           fix.inbox.ID,
				ConversationID:    fix.conversation.ID,
				ExternalMessageID: &wamid,
				Body:              "Customer message",
				EventTime:         &now,
			}).AssertSucceeded()

			var (
				reloaded  models.Conversation
				notes     []models.Message
				convCount int
			)
			if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
				var err error
				convCount, err = model.Query[models.Conversation]().WhereEq("tenant_id", fix.tenantID).Count(txCtx)
				if err != nil {
					return err
				}
				reloaded, err = model.Query[models.Conversation]().WhereEq("id", fix.conversation.ID).First(txCtx)
				if err != nil {
					return err
				}
				notes, err = model.Query[models.Message]().
					WhereEq("conversation_id", fix.conversation.ID).
					WhereEq("direction", models.MessageDirectionInternalNote).
					Get(txCtx)
				return err
			}); err != nil {
				t.Fatalf("inspect result: %v", err)
			}

			if convCount != 1 || reloaded.UUID != fix.conversation.UUID {
				t.Fatalf("convCount=%d uuid=%s, want 1/%s", convCount, reloaded.UUID, fix.conversation.UUID)
			}
			if reloaded.UnreadCount != 2 {
				t.Fatalf("unread_count = %d, want 2", reloaded.UnreadCount)
			}
			dispatched.AssertDispatchedTimes[conversation.MessageReceived](1)
			dispatched.AssertDispatched(func(ev conversation.MessageReceived) bool {
				return ev.UnreadCount == 2
			})

			if tc.expectBounce {
				if reloaded.Status != models.ConversationStatusOpen {
					t.Fatalf("status = %q, want open", reloaded.Status)
				}
				if reloaded.AIPaused || reloaded.AIPausedAt != nil || reloaded.AIPauseReason != nil {
					t.Fatalf("expected ai_paused cleared, got paused=%t at=%v reason=%v", reloaded.AIPaused, reloaded.AIPausedAt, reloaded.AIPauseReason)
				}
				if reloaded.AssignedAgentID == nil || *reloaded.AssignedAgentID != fix.defaultAgent.ID {
					t.Fatalf("assigned_agent_id = %v, want %d", reloaded.AssignedAgentID, fix.defaultAgent.ID)
				}
				if reloaded.MessagingWindowExpiresAt == nil || reloaded.MessagingWindowExpiresAt.Before(now.Add(24*time.Hour)) {
					t.Fatalf("messaging_window_expires_at = %v, want >= %v", reloaded.MessagingWindowExpiresAt, now.Add(24*time.Hour))
				}
				if len(notes) != 1 || notes[0].SenderType != models.MessageSenderTypeSystem || notes[0].SenderAgentID != nil {
					t.Fatalf("expected 1 system internal_note, got %+v", notes)
				}

				dispatched.AssertDispatchedTimes[conversation.ConversationUpdated](1)
				dispatched.AssertDispatched(func(ev conversation.ConversationUpdated) bool {
					assertBounceUpdatedFields(t, ev.UpdatedFields)
					return ev.ConversationUUID == fix.conversation.UUID &&
						ev.Status == models.ConversationStatusOpen &&
						ev.PreviousStatus == tc.initialStatus &&
						ev.UnreadCount == 2 &&
						ev.AgentUUID == fix.defaultAgent.UUID &&
						ev.AgentKind == models.AgentKindAI
				})
				assertRecordedCount(t, recorder, ws.EventConversationUpdated, 1)
				assertRecordedCount(t, recorder, ws.EventInternalNoteCreated, 1)
				if tc.expectAssigned {
					dispatched.AssertDispatchedTimes[conversation.ConversationAssigned](1)
					assertRecordedCount(t, recorder, ws.EventConversationAssigned, 1)
				}
			} else {
				if reloaded.Status != models.ConversationStatusOpen {
					t.Fatalf("status = %q, want open", reloaded.Status)
				}
				if reloaded.AIPaused != tc.initialPaused {
					t.Fatalf("ai_paused = %t, want %t", reloaded.AIPaused, tc.initialPaused)
				}
				if tc.initialHuman && (reloaded.AssignedAgentID == nil || *reloaded.AssignedAgentID != human.ID) {
					t.Fatalf("human assignment changed unexpectedly: %v", reloaded.AssignedAgentID)
				}
				if len(notes) != 0 {
					t.Fatalf("expected no system internal_note, got %+v", notes)
				}
				dispatched.AssertDispatchedTimes[conversation.ConversationUpdated](0)
				dispatched.AssertDispatchedTimes[conversation.ConversationAssigned](0)
				assertRecordedCount(t, recorder, ws.EventConversationUpdated, 0)
				assertRecordedCount(t, recorder, ws.EventInternalNoteCreated, 0)
				assertRecordedCount(t, recorder, ws.EventConversationAssigned, 0)
			}

			if tc.expectAITurn {
				queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)
			} else {
				queued.AssertPushedTimes[jobs.ProcessAITurnJob](0)
			}
		})
	}

	t.Run("whatsapp fallback null external_thread_id and OrderByDesc(id) precedence on resolved", func(t *testing.T) {
		client := newAIJobTestClient(t)
		ctx := client.Context()
		fix := seedAIJobFixture(t, ctx, "b3-fallback-desc")

		phone := "15556667788"
		extThread := phone
		var olderAbandoned, newerResolved models.Conversation
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			if err := model.Update(txCtx, &fix.contact, db.Values{"phone": phone}); err != nil {
				return err
			}
			// Close the fixture conversation as abandoned (null external_thread_id).
			if err := model.Update(txCtx, &fix.conversation, db.Values{
				"status": models.ConversationStatusAbandoned,
			}); err != nil {
				return err
			}
			olderAbandoned = fix.conversation
			newerResolved = models.Conversation{
				TenantID:         fix.tenantID,
				UUID:             str.UUID7(),
				InboxID:          fix.inbox.ID,
				ContactID:        fix.contact.ID,
				Status:           models.ConversationStatusResolved,
				InteractionType:  models.ConversationInteractionTypeDirectMessage,
				ExternalThreadID: nil,
				AIPaused:         true,
				ChannelMetadata:  db.NewJSON(map[string]any{}),
			}
			return model.Create(txCtx, &newerResolved)
		}); err != nil {
			t.Fatalf("seed fallback conversations: %v", err)
		}

		queued := queuetest.New(client)
		recorder := newOfflineJobRecorder(t)

		now := time.Date(2026, 12, 29, 11, 0, 0, 0, time.UTC)
		client.TravelTo(now)
		wamid := "wamid.fallback-resolved-1"
		client.Attempt(jobs.ProcessIncomingMessageJob{
			TenantID:          fix.tenantID,
			TenantUUID:        fix.tenantUUID,
			InboxID:           fix.inbox.ID,
			ContactID:         fix.contact.ID,
			ExternalThreadID:  &extThread,
			ExternalMessageID: &wamid,
			Body:              "Reopen newest resolved",
			EventTime:         &now,
		}).AssertSucceeded()

		var gotOlder, gotNewer models.Conversation
		var convCount int
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			var err error
			convCount, err = model.Query[models.Conversation]().WhereEq("tenant_id", fix.tenantID).Count(txCtx)
			if err != nil {
				return err
			}
			gotOlder, err = model.Query[models.Conversation]().WhereEq("id", olderAbandoned.ID).First(txCtx)
			if err != nil {
				return err
			}
			gotNewer, err = model.Query[models.Conversation]().WhereEq("id", newerResolved.ID).First(txCtx)
			return err
		}); err != nil {
			t.Fatalf("reload conversations: %v", err)
		}

		if convCount != 2 {
			t.Fatalf("convCount = %d, want 2 (no new conversation)", convCount)
		}
		if gotOlder.Status != models.ConversationStatusAbandoned {
			t.Fatalf("older conversation status = %q, want abandoned", gotOlder.Status)
		}
		if gotNewer.Status != models.ConversationStatusOpen || gotNewer.AIPaused ||
			gotNewer.ExternalThreadID == nil || *gotNewer.ExternalThreadID != extThread ||
			gotNewer.AssignedAgentID == nil || *gotNewer.AssignedAgentID != fix.defaultAgent.ID {
			t.Fatalf("newer resolved conversation not reopened properly: %+v", gotNewer)
		}
		assertRecordedCount(t, recorder, ws.EventConversationUpdated, 1)
		assertRecordedCount(t, recorder, ws.EventInternalNoteCreated, 1)
		queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)
	})

	t.Run("inactive default_ai_agent_id clears previous human assignment without dispatching AI turn", func(t *testing.T) {
		client := newAIJobTestClient(t)
		ctx := client.Context()
		fix := seedAIJobFixture(t, ctx, "b3-inactive-default")
		human := seedIncomingHumanAgent(t, ctx, fix.tenantID, "human-inactive-default@example.test")

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			if err := model.Update(txCtx, &fix.defaultAgent, db.Values{"is_active": false}); err != nil {
				return err
			}
			return model.Update(txCtx, &fix.conversation, db.Values{
				"status":            models.ConversationStatusResolved,
				"assigned_agent_id": human.ID,
				"ai_paused":         true,
			})
		}); err != nil {
			t.Fatalf("configure inactive default AI agent: %v", err)
		}

		queued := queuetest.New(client)
		dispatched := eventtest.New(client)
		recorder := newOfflineJobRecorder(t)

		wamid := "wamid.inactive-default-1"
		client.Attempt(jobs.ProcessIncomingMessageJob{
			TenantID:          fix.tenantID,
			TenantUUID:        fix.tenantUUID,
			InboxID:           fix.inbox.ID,
			ConversationID:    fix.conversation.ID,
			ExternalMessageID: &wamid,
			Body:              "Reopen without active default AI",
		}).AssertSucceeded()

		var reloaded models.Conversation
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			var err error
			reloaded, err = model.Query[models.Conversation]().WhereEq("id", fix.conversation.ID).First(txCtx)
			return err
		}); err != nil {
			t.Fatalf("reload conversation: %v", err)
		}

		if reloaded.Status != models.ConversationStatusOpen || reloaded.AIPaused || reloaded.AssignedAgentID != nil {
			t.Fatalf("expected open, unpaused, unassigned conversation, got %+v", reloaded)
		}
		dispatched.AssertDispatchedTimes[conversation.ConversationUpdated](1)
		dispatched.AssertDispatchedTimes[conversation.ConversationAssigned](1)
		assertRecordedCount(t, recorder, ws.EventConversationUpdated, 1)
		assertRecordedCount(t, recorder, ws.EventInternalNoteCreated, 1)
		assertRecordedCount(t, recorder, ws.EventConversationAssigned, 1)
		queued.AssertPushedTimes[jobs.ProcessAITurnJob](0)
	})
}

func TestProcessIncomingMessageJobReopenBouncePropagatesPostCommitErrors(t *testing.T) {
	t.Run("propagates broadcaster error after commit", func(t *testing.T) {
		client := newAIJobTestClient(t)
		ctx := client.Context()
		fix := seedAIJobFixture(t, ctx, "b3-pub-err")

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conversation, db.Values{
				"status":    models.ConversationStatusResolved,
				"ai_paused": true,
			})
		}); err != nil {
			t.Fatalf("set resolved: %v", err)
		}

		recorder := newOfflineJobRecorder(t)
		sentinelErr := errors.New("reverb publish failed")
		recorder.SetCallError(ws.EventConversationUpdated, sentinelErr)

		wamid := "wamid.bounce-pub-err"
		err := (jobs.ProcessIncomingMessageJob{
			TenantID:          fix.tenantID,
			TenantUUID:        fix.tenantUUID,
			InboxID:           fix.inbox.ID,
			ConversationID:    fix.conversation.ID,
			ExternalMessageID: &wamid,
			Body:              "Trigger bounce error",
		}).Handle(ctx)
		if !errors.Is(err, sentinelErr) {
			t.Fatalf("Handle error = %v, want %v", err, sentinelErr)
		}

		var reloaded models.Conversation
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			var qErr error
			reloaded, qErr = model.Query[models.Conversation]().WhereEq("id", fix.conversation.ID).First(txCtx)
			return qErr
		}); err != nil {
			t.Fatalf("reload conversation: %v", err)
		}
		if reloaded.Status != models.ConversationStatusOpen || reloaded.UnreadCount != 1 {
			t.Fatalf("expected committed reopen + unread=1, got status=%q unread=%d", reloaded.Status, reloaded.UnreadCount)
		}
	})

	t.Run("propagates DispatchAITurn failure after bounce events", func(t *testing.T) {
		t.Cleanup(jobs.WithBroadcaster(nil))

		sentinelErr := errors.New("ai queue unavailable")
		driver := &selectiveFailQueueDriver{
			match: "ProcessAITurnJob",
			err:   sentinelErr,
		}
		client := newAIJobTestClient(t,
			laraveltest.OptionFunc(func(_ testing.TB, opts *laravel.Options) {
				opts.QueueConnections = map[string]queue.Connection{
					"failing-redis": {Driver: driver, Queue: "default"},
				}
			}),
			laraveltest.Queue("failing-redis"),
		)
		ctx := client.Context()
		fix := seedAIJobFixture(t, ctx, "b3-ai-dispatch-err")

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conversation, db.Values{
				"status":    models.ConversationStatusAbandoned,
				"ai_paused": true,
			})
		}); err != nil {
			t.Fatalf("set abandoned: %v", err)
		}

		wamid := "wamid.bounce-dispatch-err"
		err := (jobs.ProcessIncomingMessageJob{
			TenantID:          fix.tenantID,
			TenantUUID:        fix.tenantUUID,
			InboxID:           fix.inbox.ID,
			ConversationID:    fix.conversation.ID,
			ExternalMessageID: &wamid,
			Body:              "Trigger dispatch error",
		}).Handle(ctx)
		if !errors.Is(err, sentinelErr) {
			t.Fatalf("Handle error = %v, want %v", err, sentinelErr)
		}
		if len(driver.pushes) == 0 || !strings.Contains(driver.pushes[len(driver.pushes)-1], "ProcessAITurnJob") {
			t.Fatalf("expected ProcessAITurnJob push failure last, pushes=%v", driver.pushes)
		}
	})
}

func TestProcessIncomingMessageJobSerializesOnConversationLockAndReloadsState(t *testing.T) {
	t.Run("reloads concurrent transition from open to resolved before evaluating reopen bounce", func(t *testing.T) {
		client := newAIJobTestClient(t)
		ctx := client.Context()
		fix := seedAIJobFixture(t, ctx, "b3-lock-open-to-resolved")
		human := seedIncomingHumanAgent(t, ctx, fix.tenantID, "human-lock-1@example.test")

		now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
		client.TravelTo(now)

		queued := queuetest.New(client)
		dispatched := eventtest.New(client)
		recorder := newOfflineJobRecorder(t)

		locked := make(chan struct{})
		release := make(chan struct{})
		txDone := make(chan error, 1)

		go func() {
			txDone <- (services.TenantContext{}).WithTenantOnlyTx(db.Concurrent(ctx), fix.tenantID, func(txCtx context.Context) error {
				var id int64
				if err := db.SelectOneInto(txCtx, &id, `
					SELECT id FROM conversations WHERE tenant_id = ? AND id = ? FOR UPDATE
				`, fix.tenantID, fix.conversation.ID); err != nil {
					return err
				}
				close(locked)
				<-release

				return model.Update(txCtx, &fix.conversation, db.Values{
					"status":            models.ConversationStatusResolved,
					"ai_paused":         true,
					"ai_pause_reason":   "human_resolved",
					"assigned_agent_id": human.ID,
				})
			})
		}()

		<-locked

		wamid := "wamid.lock-open-to-resolved"
		jobDone := make(chan error, 1)
		go func() {
			jobDone <- (jobs.ProcessIncomingMessageJob{
				TenantID:          fix.tenantID,
				TenantUUID:        fix.tenantUUID,
				InboxID:           fix.inbox.ID,
				ConversationID:    fix.conversation.ID,
				ExternalMessageID: &wamid,
				Body:              "Customer message racing resolution",
				EventTime:         &now,
			}).Handle(db.Concurrent(ctx))
		}()

		select {
		case earlyErr := <-jobDone:
			t.Fatalf("expected ProcessIncomingMessageJob to block on FOR UPDATE lock, finished early: %v", earlyErr)
		case <-time.After(80 * time.Millisecond):
		}

		close(release)
		if err := <-txDone; err != nil {
			t.Fatalf("concurrent lock tx: %v", err)
		}
		if err := <-jobDone; err != nil {
			t.Fatalf("ProcessIncomingMessageJob after lock release: %v", err)
		}

		var (
			reloaded models.Conversation
			notes    []models.Message
		)
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			var err error
			reloaded, err = model.Query[models.Conversation]().WhereEq("id", fix.conversation.ID).First(txCtx)
			if err != nil {
				return err
			}
			notes, err = model.Query[models.Message]().
				WhereEq("conversation_id", fix.conversation.ID).
				WhereEq("direction", models.MessageDirectionInternalNote).
				Get(txCtx)
			return err
		}); err != nil {
			t.Fatalf("inspect result: %v", err)
		}

		if reloaded.Status != models.ConversationStatusOpen ||
			reloaded.AIPaused ||
			reloaded.AIPauseReason != nil ||
			reloaded.AssignedAgentID == nil ||
			*reloaded.AssignedAgentID != fix.defaultAgent.ID {
			t.Fatalf("expected reopened open conversation assigned to default AI, got %+v", reloaded)
		}
		if len(notes) != 1 || notes[0].SenderType != models.MessageSenderTypeSystem {
			t.Fatalf("expected 1 system internal_note, got %+v", notes)
		}
		assertReopenBounceNoteMetadata(t, notes[0], models.ConversationStatusResolved)

		dispatched.AssertDispatchedTimes[conversation.ConversationUpdated](1)
		dispatched.AssertDispatched(func(ev conversation.ConversationUpdated) bool {
			return ev.PreviousStatus == models.ConversationStatusResolved &&
				ev.Status == models.ConversationStatusOpen &&
				ev.AgentUUID == fix.defaultAgent.UUID
		})
		dispatched.AssertDispatchedTimes[conversation.ConversationAssigned](1)
		dispatched.AssertDispatched(func(ev conversation.ConversationAssigned) bool {
			return ev.PreviousAgentUUID == human.UUID &&
				ev.PreviousAgentKind == models.AgentKindHuman &&
				ev.AgentUUID == fix.defaultAgent.UUID &&
				ev.AgentKind == models.AgentKindAI
		})
		assertRecordedCount(t, recorder, ws.EventConversationUpdated, 1)
		assertRecordedCount(t, recorder, ws.EventInternalNoteCreated, 1)
		assertRecordedCount(t, recorder, ws.EventConversationAssigned, 1)
		queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)
	})

	t.Run("reloads concurrent transition from resolved to open and skips duplicate reopen bounce", func(t *testing.T) {
		client := newAIJobTestClient(t)
		ctx := client.Context()
		fix := seedAIJobFixture(t, ctx, "b3-lock-resolved-to-open")
		human := seedIncomingHumanAgent(t, ctx, fix.tenantID, "human-lock-2@example.test")

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conversation, db.Values{
				"status":            models.ConversationStatusResolved,
				"ai_paused":         true,
				"ai_pause_reason":   "human_resolved",
				"assigned_agent_id": human.ID,
			})
		}); err != nil {
			t.Fatalf("seed resolved conversation: %v", err)
		}

		now := time.Date(2026, 12, 29, 12, 30, 0, 0, time.UTC)
		client.TravelTo(now)

		queued := queuetest.New(client)
		dispatched := eventtest.New(client)
		recorder := newOfflineJobRecorder(t)

		locked := make(chan struct{})
		release := make(chan struct{})
		txDone := make(chan error, 1)

		go func() {
			txDone <- (services.TenantContext{}).WithTenantOnlyTx(db.Concurrent(ctx), fix.tenantID, func(txCtx context.Context) error {
				var id int64
				if err := db.SelectOneInto(txCtx, &id, `
					SELECT id FROM conversations WHERE tenant_id = ? AND id = ? FOR UPDATE
				`, fix.tenantID, fix.conversation.ID); err != nil {
					return err
				}
				close(locked)
				<-release

				return model.Update(txCtx, &fix.conversation, db.Values{
					"status":            models.ConversationStatusOpen,
					"ai_paused":         true,
					"assigned_agent_id": human.ID,
				})
			})
		}()

		<-locked

		wamid := "wamid.lock-resolved-to-open"
		jobDone := make(chan error, 1)
		go func() {
			jobDone <- (jobs.ProcessIncomingMessageJob{
				TenantID:          fix.tenantID,
				TenantUUID:        fix.tenantUUID,
				InboxID:           fix.inbox.ID,
				ConversationID:    fix.conversation.ID,
				ExternalMessageID: &wamid,
				Body:              "Customer message after concurrent reopen",
				EventTime:         &now,
			}).Handle(db.Concurrent(ctx))
		}()

		select {
		case earlyErr := <-jobDone:
			t.Fatalf("expected ProcessIncomingMessageJob to block on FOR UPDATE lock, finished early: %v", earlyErr)
		case <-time.After(80 * time.Millisecond):
		}

		close(release)
		if err := <-txDone; err != nil {
			t.Fatalf("concurrent lock tx: %v", err)
		}
		if err := <-jobDone; err != nil {
			t.Fatalf("ProcessIncomingMessageJob after lock release: %v", err)
		}

		var (
			reloaded models.Conversation
			notes    []models.Message
		)
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			var err error
			reloaded, err = model.Query[models.Conversation]().WhereEq("id", fix.conversation.ID).First(txCtx)
			if err != nil {
				return err
			}
			notes, err = model.Query[models.Message]().
				WhereEq("conversation_id", fix.conversation.ID).
				WhereEq("direction", models.MessageDirectionInternalNote).
				Get(txCtx)
			return err
		}); err != nil {
			t.Fatalf("inspect result: %v", err)
		}

		if reloaded.Status != models.ConversationStatusOpen ||
			!reloaded.AIPaused ||
			reloaded.AssignedAgentID == nil ||
			*reloaded.AssignedAgentID != human.ID {
			t.Fatalf("expected human-reopened conversation state preserved, got %+v", reloaded)
		}
		if len(notes) != 0 {
			t.Fatalf("expected no duplicate reopen system note, got %+v", notes)
		}

		dispatched.AssertDispatchedTimes[conversation.ConversationUpdated](0)
		dispatched.AssertDispatchedTimes[conversation.ConversationAssigned](0)
		assertRecordedCount(t, recorder, ws.EventConversationUpdated, 0)
		assertRecordedCount(t, recorder, ws.EventInternalNoteCreated, 0)
		assertRecordedCount(t, recorder, ws.EventConversationAssigned, 0)
		queued.AssertPushedTimes[jobs.ProcessAITurnJob](0)
	})
}

func assertReopenBounceNoteMetadata(t *testing.T, note models.Message, wantPreviousStatus string) {
	t.Helper()

	const wantBody = "Conversation reopened by inbound message and returned to AI automation."
	if note.Body != wantBody {
		t.Fatalf("reopen note.Body = %q, want %q", note.Body, wantBody)
	}

	meta := note.ChannelMetadata.V
	if meta["automation_event"] != "reopen_bounce" {
		t.Fatalf("automation_event = %v, want %q", meta["automation_event"], "reopen_bounce")
	}
	if meta["previous_status"] != wantPreviousStatus {
		t.Fatalf("previous_status = %v, want %q", meta["previous_status"], wantPreviousStatus)
	}
	if meta["system_event"] != models.SystemEventReopenHumanToBot {
		t.Fatalf("raw system_event = %v, want %q", meta["system_event"], models.SystemEventReopenHumanToBot)
	}
	if _, exists := meta["system_params"]; exists {
		t.Fatalf("unexpected system_params in reopen bounce note metadata: %v", meta["system_params"])
	}

	gotEvent, gotParams := models.ExtractSystemEvent(meta)
	if gotEvent == nil || *gotEvent != models.SystemEventReopenHumanToBot {
		t.Fatalf("ExtractSystemEvent code = %v, want %q", gotEvent, models.SystemEventReopenHumanToBot)
	}
	if len(gotParams) != 0 {
		t.Fatalf("ExtractSystemEvent params = %v, want empty map", gotParams)
	}
}
