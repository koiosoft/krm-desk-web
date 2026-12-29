package jobs_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/conversation"
	"app/inbox"
	"app/jobs"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

// assertReverbFallback fails the test unless b is the safe default
// *ws.ReverbBroadcaster produced by ws.DefaultBroadcaster().
func assertReverbFallback(t *testing.T, b ws.Broadcaster) {
	t.Helper()

	if b == nil {
		t.Fatal("expected a broadcaster, got nil")
	}
	if _, ok := b.(*ws.ReverbBroadcaster); !ok {
		t.Fatalf("expected *ws.ReverbBroadcaster fallback, got %T", b)
	}
}

// TestResolveBroadcasterDefaultFallback guards that with no override in place
// the job broadcaster resolves to the ReverbBroadcaster default.
func TestResolveBroadcasterDefaultFallback(t *testing.T) {
	restore := jobs.WithBroadcaster(nil)
	defer restore()

	assertReverbFallback(t, jobs.ResolveBroadcasterForTest())
}

// ---------------------------------------------------------------------------
// Offline wrapper contract tests (RecordingBroadcaster, no database, no Reverb)
// ---------------------------------------------------------------------------

const (
	unitTenantUUID       = "11111111-1111-4111-8111-111111111111"
	unitConversationUUID = "22222222-2222-4222-8222-222222222222"
	unitInboxUUID        = "33333333-3333-4333-8333-333333333333"
	unitContactUUID      = "44444444-4444-4444-8444-444444444444"
	unitMessageUUID      = "55555555-5555-4555-8555-555555555555"
	unitAttachmentUUID   = "66666666-6666-4666-8666-666666666666"
	unitAgentUUID        = "77777777-7777-4777-8777-777777777777"
)

func unitInboxesChannel() string {
	return "private-tenant." + unitTenantUUID + ".inboxes"
}

func unitConversationChannel() string {
	return "private-tenant." + unitTenantUUID + ".conversation." + unitConversationUUID
}

// newOfflineBroadcasterClient builds an application scope without a database
// (no RefreshDatabase, empty DATABASE_URL). The wrappers call event.Dispatch
// first, which requires an application scope in ctx; no listeners are
// registered, so dispatch is a no-op and the RecordingBroadcaster observes
// exactly what the job wrapper publishes.
func newOfflineBroadcasterClient(t *testing.T) *laraveltest.Client {
	t.Helper()

	return laraveltest.New(t, laravel.Options{}, laraveltest.Env(map[string]string{
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"DATABASE_URL":         "",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SESSION_DRIVER":       "memory",
	}))
}

// wantPayload mirrors ws.toPayloadMap: the recorded payload is the JSON
// encoding of the event under snake_case field names.
func wantPayload(t *testing.T, ev any) map[string]any {
	t.Helper()

	data, err := json.Marshal(ev)
	if err != nil {
		t.Fatalf("marshal want payload: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("unmarshal want payload: %v", err)
	}
	return out
}

// assertRecorded asserts exactly one recorded event with the given name,
// channels and payload.
func assertRecorded(t *testing.T, recorder *ws.RecordingBroadcaster, want ws.RecordedEvent) {
	t.Helper()

	events := recorder.Events()
	if len(events) != 1 {
		t.Fatalf("expected exactly 1 recorded event, got %d: %+v", len(events), events)
	}
	got := events[0]
	if got.EventName != want.EventName {
		t.Errorf("event name = %q, want %q", got.EventName, want.EventName)
	}
	if !reflect.DeepEqual(got.Channels, want.Channels) {
		t.Errorf("channels = %v, want %v", got.Channels, want.Channels)
	}
	if !reflect.DeepEqual(got.Payload, want.Payload) {
		t.Errorf("payload = %#v, want %#v", got.Payload, want.Payload)
	}
}

// TestPublishMessageSentWrapperRecordsExactEvent guards the message-sent
// wrapper: it must publish exactly one message.sent on the tenant inboxes
// channel plus the conversation channel, carrying the full payload.
func TestPublishMessageSentWrapperRecordsExactEvent(t *testing.T) {
	client := newOfflineBroadcasterClient(t)
	ctx := client.Context()

	recorder := ws.NewRecordingBroadcaster()
	restore := jobs.WithBroadcaster(recorder)
	defer restore()

	externalID := "wamid.UNIT005.sent"
	createdAt := time.Date(2026, 12, 29, 15, 45, 56, 0, time.UTC)
	attachmentExternalID := "unit-att-media-1"
	sent := conversation.MessageSent{
		TenantUUID:        unitTenantUUID,
		ConversationUUID:  unitConversationUUID,
		InboxUUID:         unitInboxUUID,
		ContactUUID:       unitContactUUID,
		MessageUUID:       unitMessageUUID,
		Channel:           "whatsapp",
		Direction:         models.MessageDirectionOutbound,
		SenderType:        models.MessageSenderTypeAgent,
		AgentUUID:         unitAgentUUID,
		AgentKind:         models.AgentKindHuman,
		DeliveryStatus:    models.MessageDeliveryStatusSent,
		Body:              "Hello from UNIT005",
		ExternalMessageID: &externalID,
		Attachments: []conversation.Attachment{{
			UUID:             unitAttachmentUUID,
			OriginalFilename: "invoice.pdf",
			MimeType:         "application/pdf",
			SizeBytes:        2048,
			ExternalMediaID:  &attachmentExternalID,
			Status:           models.AttachmentStatusReady,
			CreatedAt:        createdAt,
			UpdatedAt:        createdAt,
		}},
		CreatedAt: createdAt,
	}

	if err := jobs.PublishMessageSentForTest(ctx, sent); err != nil {
		t.Fatalf("publishMessageSent returned error: %v", err)
	}

	assertRecorded(t, recorder, ws.RecordedEvent{
		EventName: ws.EventMessageSent,
		Channels:  []string{unitInboxesChannel(), unitConversationChannel()},
		Payload:   wantPayload(t, sent),
	})
}

// TestPublishMessageSentWrapperRoutesInternalNoteToConversationOnly guards the
// internal-note reuse of the message-sent wrapper: an internal_note direction
// must never reach the tenant inboxes channel.
func TestPublishMessageSentWrapperRoutesInternalNoteToConversationOnly(t *testing.T) {
	client := newOfflineBroadcasterClient(t)
	ctx := client.Context()

	recorder := ws.NewRecordingBroadcaster()
	restore := jobs.WithBroadcaster(recorder)
	defer restore()

	createdAt := time.Date(2026, 12, 29, 15, 45, 56, 0, time.UTC)
	note := conversation.MessageSent{
		TenantUUID:       unitTenantUUID,
		ConversationUUID: unitConversationUUID,
		InboxUUID:        unitInboxUUID,
		MessageUUID:      unitMessageUUID,
		Channel:          "whatsapp",
		Direction:        models.MessageDirectionInternalNote,
		SenderType:       models.MessageSenderTypeSystem,
		DeliveryStatus:   models.MessageDeliveryStatusSent,
		Body:             "internal note",
		CreatedAt:        createdAt,
	}

	if err := jobs.PublishMessageSentForTest(ctx, note); err != nil {
		t.Fatalf("publishMessageSent returned error: %v", err)
	}

	assertRecorded(t, recorder, ws.RecordedEvent{
		EventName: ws.EventMessageSent,
		Channels:  []string{unitConversationChannel()},
		Payload:   wantPayload(t, note),
	})
}

// TestPublishMessageSentWrapperWhatsAppStatusReuse mirrors what
// ProcessWhatsAppStatusJob publishes after a "delivered" webhook: the SAME
// message.sent wrapper and event name are reused with the refreshed
// delivery_status ("sent") and the provider message id, so status updates are
// not a distinct event type for the frontend.
func TestPublishMessageSentWrapperWhatsAppStatusReuse(t *testing.T) {
	client := newOfflineBroadcasterClient(t)
	ctx := client.Context()

	recorder := ws.NewRecordingBroadcaster()
	restore := jobs.WithBroadcaster(recorder)
	defer restore()

	wamid := "wamid.UNIT005.status.delivered"
	createdAt := time.Date(2026, 12, 29, 15, 45, 56, 0, time.UTC)
	// Original outbound publish (pending) then the status-driven republish.
	original := conversation.MessageSent{
		TenantUUID:        unitTenantUUID,
		ConversationUUID:  unitConversationUUID,
		InboxUUID:         unitInboxUUID,
		ContactUUID:       unitContactUUID,
		MessageUUID:       unitMessageUUID,
		Channel:           "whatsapp",
		Direction:         models.MessageDirectionOutbound,
		SenderType:        models.MessageSenderTypeAgent,
		DeliveryStatus:    models.MessageDeliveryStatusPending,
		Body:              "status probe",
		ExternalMessageID: &wamid,
		CreatedAt:         createdAt,
	}
	statusUpdate := original
	statusUpdate.DeliveryStatus = models.MessageDeliveryStatusSent

	for _, ev := range []conversation.MessageSent{original, statusUpdate} {
		if err := jobs.PublishMessageSentForTest(ctx, ev); err != nil {
			t.Fatalf("publishMessageSent returned error: %v", err)
		}
	}

	events := recorder.Events()
	if len(events) != 2 {
		t.Fatalf("expected 2 recorded events (original + status republish), got %d", len(events))
	}
	for i, ev := range events {
		if ev.EventName != ws.EventMessageSent {
			t.Errorf("event[%d] name = %q, want %q", i, ev.EventName, ws.EventMessageSent)
		}
		if !reflect.DeepEqual(ev.Channels, []string{unitInboxesChannel(), unitConversationChannel()}) {
			t.Errorf("event[%d] channels = %v", i, ev.Channels)
		}
	}
	if got := events[0].Payload["delivery_status"]; got != models.MessageDeliveryStatusPending {
		t.Errorf("original delivery_status = %v, want %q", got, models.MessageDeliveryStatusPending)
	}
	if got := events[1].Payload["delivery_status"]; got != models.MessageDeliveryStatusSent {
		t.Errorf("status-republish delivery_status = %v, want %q", got, models.MessageDeliveryStatusSent)
	}
	if got := events[1].Payload["external_message_id"]; got != wamid {
		t.Errorf("status-republish external_message_id = %v, want %q", got, wamid)
	}
	if got := events[1].Payload["message_uuid"]; got != unitMessageUUID {
		t.Errorf("status-republish message_uuid = %v, want %q", got, unitMessageUUID)
	}
}

// TestPublishMessageReceivedWrapperRecordsExactEvent guards the inbound
// message wrapper.
func TestPublishMessageReceivedWrapperRecordsExactEvent(t *testing.T) {
	client := newOfflineBroadcasterClient(t)
	ctx := client.Context()

	recorder := ws.NewRecordingBroadcaster()
	restore := jobs.WithBroadcaster(recorder)
	defer restore()

	externalID := "wamid.UNIT005.inbound"
	createdAt := time.Date(2026, 12, 29, 15, 45, 56, 0, time.UTC)
	received := conversation.MessageReceived{
		TenantUUID:        unitTenantUUID,
		ConversationUUID:  unitConversationUUID,
		InboxUUID:         unitInboxUUID,
		ContactUUID:       unitContactUUID,
		MessageUUID:       unitMessageUUID,
		Channel:           "whatsapp",
		Direction:         models.MessageDirectionInbound,
		SenderType:        models.MessageSenderTypeContact,
		Body:              "Hi, I need help",
		ExternalMessageID: &externalID,
		Attachments:       nil,
		CreatedAt:         createdAt,
	}

	if err := jobs.PublishMessageReceivedForTest(ctx, received); err != nil {
		t.Fatalf("publishMessageReceived returned error: %v", err)
	}

	assertRecorded(t, recorder, ws.RecordedEvent{
		EventName: ws.EventMessageReceived,
		Channels:  []string{unitInboxesChannel(), unitConversationChannel()},
		Payload:   wantPayload(t, received),
	})
}

// TestPublishAttachmentUpdatedWrapperRecordsExactEvent guards the attachment
// status wrapper used by the WhatsApp media download job.
func TestPublishAttachmentUpdatedWrapperRecordsExactEvent(t *testing.T) {
	client := newOfflineBroadcasterClient(t)
	ctx := client.Context()

	recorder := ws.NewRecordingBroadcaster()
	restore := jobs.WithBroadcaster(recorder)
	defer restore()

	externalID := "unit-att-media-2"
	updatedAt := time.Date(2026, 12, 29, 15, 45, 56, 0, time.UTC)
	updated := conversation.AttachmentUpdated{
		TenantUUID:       unitTenantUUID,
		ConversationUUID: unitConversationUUID,
		InboxUUID:        unitInboxUUID,
		MessageUUID:      unitMessageUUID,
		AttachmentUUID:   unitAttachmentUUID,
		OriginalFilename: "photo.jpg",
		MimeType:         "image/jpeg",
		SizeBytes:        4096,
		ExternalMediaID:  &externalID,
		Status:           models.AttachmentStatusReady,
		UpdatedAt:        updatedAt,
	}

	if err := jobs.PublishAttachmentUpdatedForTest(ctx, updated); err != nil {
		t.Fatalf("publishAttachmentUpdated returned error: %v", err)
	}

	assertRecorded(t, recorder, ws.RecordedEvent{
		EventName: ws.EventAttachmentUpdated,
		Channels:  []string{unitInboxesChannel(), unitConversationChannel()},
		Payload:   wantPayload(t, updated),
	})
}

// TestPublishAvailabilityUpdatedWrapperOfflineAgentEmission guards the
// offline-agent emission built by CheckAgentOfflineJob via ws.NewAvailabilityUpdated
// and published through the availability wrapper: one availability.updated on the
// tenant inboxes channel only (never on a conversation channel).
func TestPublishAvailabilityUpdatedWrapperOfflineAgentEmission(t *testing.T) {
	client := newOfflineBroadcasterClient(t)
	ctx := client.Context()

	recorder := ws.NewRecordingBroadcaster()
	restore := jobs.WithBroadcaster(recorder)
	defer restore()

	lastActive := time.Date(2026, 12, 29, 15, 30, 0, 0, time.UTC)
	updatedAt := time.Date(2026, 12, 29, 15, 45, 56, 0, time.UTC)
	member := models.TenantUser{
		TenantID:     1,
		UserID:       7,
		Availability: "offline",
		LastActiveAt: &lastActive,
	}
	agent := models.Agent{UUID: unitAgentUUID, Kind: models.AgentKindHuman}
	agent.UserID = ptrInt64(7)

	ev := ws.NewAvailabilityUpdated(unitTenantUUID, member, &agent, updatedAt)

	if err := jobs.PublishAvailabilityUpdatedForTest(ctx, ev); err != nil {
		t.Fatalf("publishAvailabilityUpdated returned error: %v", err)
	}

	assertRecorded(t, recorder, ws.RecordedEvent{
		EventName: ws.EventAvailabilityUpdated,
		Channels:  []string{unitInboxesChannel()},
		Payload:   wantPayload(t, ev),
	})

	payload := recorder.Events()[0].Payload
	for key, want := range map[string]any{
		"tenant_uuid":    unitTenantUUID,
		"availability":   "offline",
		"agent_uuid":     unitAgentUUID,
		"agent_kind":     models.AgentKindHuman,
		"last_active_at": lastActive.Format(time.RFC3339Nano),
	} {
		if got := payload[key]; got != want {
			t.Errorf("payload[%q] = %v, want %v", key, got, want)
		}
	}
}

func ptrInt64(v int64) *int64 { return &v }

// TestPublishWrappersReturnInjectedBroadcastErrors guards the existing error
// contract: a broadcast failure is returned verbatim to the job, nothing is
// recorded for the failed call, and a per-event error only affects that event.
func TestPublishWrappersReturnInjectedBroadcastErrors(t *testing.T) {
	client := newOfflineBroadcasterClient(t)
	ctx := client.Context()

	recorder := ws.NewRecordingBroadcaster()
	restore := jobs.WithBroadcaster(recorder)
	defer restore()

	createdAt := time.Date(2026, 12, 29, 15, 45, 56, 0, time.UTC)
	sent := conversation.MessageSent{
		TenantUUID:       unitTenantUUID,
		ConversationUUID: unitConversationUUID,
		MessageUUID:      unitMessageUUID,
		Direction:        models.MessageDirectionOutbound,
		SenderType:       models.MessageSenderTypeAgent,
		DeliveryStatus:   models.MessageDeliveryStatusSent,
		Body:             "x",
		CreatedAt:        createdAt,
	}
	received := conversation.MessageReceived{
		TenantUUID:       unitTenantUUID,
		ConversationUUID: unitConversationUUID,
		MessageUUID:      unitMessageUUID,
		Direction:        models.MessageDirectionInbound,
		SenderType:       models.MessageSenderTypeContact,
		Body:             "y",
		CreatedAt:        createdAt,
	}

	t.Run("global error blocks every publish and is returned unwrapped", func(t *testing.T) {
		injected := errors.New("reverb unreachable")
		recorder.SetGlobalError(injected)
		defer recorder.ClearGlobalError()

		for name, publish := range map[string]func() error{
			"message.sent":     func() error { return jobs.PublishMessageSentForTest(ctx, sent) },
			"message.received": func() error { return jobs.PublishMessageReceivedForTest(ctx, received) },
		} {
			if err := publish(); !errors.Is(err, injected) {
				t.Errorf("%s: err = %v, want %v", name, err, injected)
			}
		}

		if got := len(recorder.Events()); got != 0 {
			t.Errorf("recorded %d events despite injected global error, want 0", got)
		}
	})

	t.Run("per-event error is targeted and clearing it restores publishing", func(t *testing.T) {
		injected := errors.New("message.sent rejected")
		recorder.SetCallError(ws.EventMessageSent, injected)

		if err := jobs.PublishMessageSentForTest(ctx, sent); !errors.Is(err, injected) {
			t.Fatalf("message.sent err = %v, want %v", err, injected)
		}
		if err := jobs.PublishMessageReceivedForTest(ctx, received); err != nil {
			t.Fatalf("message.received must not be affected by a message.sent error, got %v", err)
		}

		events := recorder.Events()
		if len(events) != 1 || events[0].EventName != ws.EventMessageReceived {
			t.Fatalf("expected only message.received to be recorded, got %+v", events)
		}

		recorder.ClearCallError(ws.EventMessageSent)
		if err := jobs.PublishMessageSentForTest(ctx, sent); err != nil {
			t.Fatalf("message.sent after clearing injected error: %v", err)
		}
		if got := len(recorder.Events()); got != 2 {
			t.Errorf("expected 2 recorded events after clearing the error, got %d", got)
		}
	})
}

// TestExecuteAITurnPostCommitWorkPublishesNoteAndConversationUpdated guards the
// AI-turn dispatcher callbacks: the committed system note is published as
// internal_note.created on the conversation channel only, built through
// ws.NewInternalNote from the committed message, and the conversation update
// is published as conversation.updated on both channels, in that order.
func TestExecuteAITurnPostCommitWorkPublishesNoteAndConversationUpdated(t *testing.T) {
	client := newOfflineBroadcasterClient(t)
	ctx := client.Context()

	recorder := ws.NewRecordingBroadcaster()
	restore := jobs.WithBroadcaster(recorder)
	defer restore()

	createdAt := time.Date(2026, 12, 29, 15, 45, 56, 0, time.UTC)
	noteMessage := models.Message{
		UUID:       unitMessageUUID,
		Direction:  models.MessageDirectionInternalNote,
		SenderType: models.MessageSenderTypeAgent,
		Body:       "AI paused: handoff requested",
		CreatedAt:  createdAt,
	}
	updatedAt := time.Date(2026, 12, 29, 15, 45, 57, 0, time.UTC)
	conversationUpdated := conversation.ConversationUpdated{
		TenantUUID:       unitTenantUUID,
		ConversationUUID: unitConversationUUID,
		InboxUUID:        unitInboxUUID,
		ContactUUID:      unitContactUUID,
		Status:           "open",
		PreviousStatus:   "new",
		UpdatedFields:    []string{"status"},
		UpdatedAt:        updatedAt,
	}
	work := services.AITurnPostCommitWork{
		SystemNote: &services.CommittedInternalNote{
			TenantUUID:       unitTenantUUID,
			InboxUUID:        unitInboxUUID,
			ConversationUUID: unitConversationUUID,
			Message:          noteMessage,
			Event: conversation.MessageSent{
				TenantUUID:       unitTenantUUID,
				ConversationUUID: unitConversationUUID,
				InboxUUID:        unitInboxUUID,
				MessageUUID:      unitMessageUUID,
				Direction:        models.MessageDirectionInternalNote,
				SenderType:       models.MessageSenderTypeAgent,
				Body:             noteMessage.Body,
				CreatedAt:        createdAt,
			},
		},
		ConversationUpdated: &conversationUpdated,
	}

	if err := jobs.ExecuteAITurnPostCommitWorkForTest(ctx, work); err != nil {
		t.Fatalf("executeAITurnPostCommitWork returned error: %v", err)
	}

	events := recorder.Events()
	if len(events) != 2 {
		t.Fatalf("expected 2 recorded events, got %d: %+v", len(events), events)
	}

	wantNote := ws.NewInternalNote(unitTenantUUID, unitConversationUUID, unitInboxUUID, noteMessage, nil)
	if events[0].EventName != ws.EventInternalNoteCreated {
		t.Errorf("event[0] name = %q, want %q", events[0].EventName, ws.EventInternalNoteCreated)
	}
	if !reflect.DeepEqual(events[0].Channels, []string{unitConversationChannel()}) {
		t.Errorf("event[0] channels = %v, want [%s]", events[0].Channels, unitConversationChannel())
	}
	if !reflect.DeepEqual(events[0].Payload, wantPayload(t, wantNote)) {
		t.Errorf("event[0] payload = %#v, want %#v", events[0].Payload, wantPayload(t, wantNote))
	}

	if events[1].EventName != ws.EventConversationUpdated {
		t.Errorf("event[1] name = %q, want %q", events[1].EventName, ws.EventConversationUpdated)
	}
	if !reflect.DeepEqual(events[1].Channels, []string{unitInboxesChannel(), unitConversationChannel()}) {
		t.Errorf("event[1] channels = %v", events[1].Channels)
	}
	if !reflect.DeepEqual(events[1].Payload, wantPayload(t, conversationUpdated)) {
		t.Errorf("event[1] payload = %#v, want %#v", events[1].Payload, wantPayload(t, conversationUpdated))
	}
}

// TestExecuteAITurnPostCommitWorkInjectedPublishErrorStopsRemainingWork guards
// the existing failure handling of the dispatcher callbacks: an injected
// broadcast error on the system note is returned (wrapped, errors.Is-able) and
// the conversation update is NOT published afterwards.
func TestExecuteAITurnPostCommitWorkInjectedPublishErrorStopsRemainingWork(t *testing.T) {
	client := newOfflineBroadcasterClient(t)
	ctx := client.Context()

	recorder := ws.NewRecordingBroadcaster()
	restore := jobs.WithBroadcaster(recorder)
	defer restore()

	injected := errors.New("internal note broadcast failed")
	recorder.SetCallError(ws.EventInternalNoteCreated, injected)

	createdAt := time.Date(2026, 12, 29, 15, 45, 56, 0, time.UTC)
	work := services.AITurnPostCommitWork{
		SystemNote: &services.CommittedInternalNote{
			TenantUUID:       unitTenantUUID,
			InboxUUID:        unitInboxUUID,
			ConversationUUID: unitConversationUUID,
			Message: models.Message{
				UUID:       unitMessageUUID,
				Direction:  models.MessageDirectionInternalNote,
				SenderType: models.MessageSenderTypeAgent,
				Body:       "note",
				CreatedAt:  createdAt,
			},
			Event: conversation.MessageSent{
				TenantUUID:       unitTenantUUID,
				ConversationUUID: unitConversationUUID,
				MessageUUID:      unitMessageUUID,
				Direction:        models.MessageDirectionInternalNote,
				SenderType:       models.MessageSenderTypeAgent,
				Body:             "note",
				CreatedAt:        createdAt,
			},
		},
		ConversationUpdated: &conversation.ConversationUpdated{
			TenantUUID:       unitTenantUUID,
			ConversationUUID: unitConversationUUID,
			InboxUUID:        unitInboxUUID,
			Status:           "open",
			UpdatedAt:        createdAt,
		},
	}

	err := jobs.ExecuteAITurnPostCommitWorkForTest(ctx, work)
	if err == nil {
		t.Fatal("expected an error from the injected internal note broadcast failure, got nil")
	}
	if !errors.Is(err, injected) {
		t.Errorf("err = %v, want errors.Is(_, %v)", err, injected)
	}
	if !strings.Contains(err.Error(), "publish system note") {
		t.Errorf("err = %q, want it to identify the system note publish step", err.Error())
	}

	if got := len(recorder.Events()); got != 0 {
		t.Errorf("expected no recorded events (note failed, conversation.update must not run), got %+v", recorder.Events())
	}

	// Same injected error on the conversation update: the note still publishes
	// first, then the error surfaces and nothing else is recorded.
	recorder.ClearCallError(ws.EventInternalNoteCreated)
	conversationErr := errors.New("conversation broadcast failed")
	recorder.SetCallError(ws.EventConversationUpdated, conversationErr)

	err = jobs.ExecuteAITurnPostCommitWorkForTest(ctx, work)
	if !errors.Is(err, conversationErr) {
		t.Fatalf("err = %v, want errors.Is(_, %v)", err, conversationErr)
	}
	events := recorder.Events()
	if len(events) != 1 || events[0].EventName != ws.EventInternalNoteCreated {
		t.Errorf("expected only internal_note.created to be recorded, got %+v", events)
	}
}

// TestWithBroadcasterOverrideWins guards that an injected broadcaster is
// returned by the resolver for as long as the override is active.
func TestWithBroadcasterOverrideWins(t *testing.T) {
	recorder := ws.NewRecordingBroadcaster()

	restore := jobs.WithBroadcaster(recorder)
	defer restore()

	if got := jobs.ResolveBroadcasterForTest(); got != recorder {
		t.Fatalf("expected the injected broadcaster, got %T", got)
	}
}

// TestWithBroadcasterRestoresPreviousOverride guards the restore-closure
// contract: calling the returned func() puts the previous broadcaster back,
// including nested (stack-like) overrides and the nil -> default fallback.
func TestWithBroadcasterRestoresPreviousOverride(t *testing.T) {
	baseline := jobs.WithBroadcaster(nil)
	defer baseline()
	assertReverbFallback(t, jobs.ResolveBroadcasterForTest())

	outer := ws.NewRecordingBroadcaster()
	inner := ws.NewRecordingBroadcaster()

	restoreOuter := jobs.WithBroadcaster(outer)
	if got := jobs.ResolveBroadcasterForTest(); got != outer {
		t.Fatalf("expected the outer broadcaster, got %T", got)
	}

	restoreInner := jobs.WithBroadcaster(inner)
	if got := jobs.ResolveBroadcasterForTest(); got != inner {
		t.Fatalf("expected the inner broadcaster while nested, got %T", got)
	}

	restoreInner()
	if got := jobs.ResolveBroadcasterForTest(); got != outer {
		t.Fatalf("expected the outer broadcaster after restoring the inner override, got %T", got)
	}

	// A nil argument while an override is active falls back to the default,
	// and its restore brings the previous override back.
	restoreDefault := jobs.WithBroadcaster(nil)
	assertReverbFallback(t, jobs.ResolveBroadcasterForTest())

	restoreDefault()
	if got := jobs.ResolveBroadcasterForTest(); got != outer {
		t.Fatalf("expected the outer broadcaster after restoring the nil override, got %T", got)
	}

	restoreOuter()
	assertReverbFallback(t, jobs.ResolveBroadcasterForTest())
}

// TestResolveBroadcasterConcurrentAccessIsRaceFree guards that the resolver
// can be read concurrently while the override is being swapped through the
// synchronized WithBroadcaster helper. Every read must observe a non-nil
// broadcaster that is either the default or a test double, and once the
// writer is done the resolver must be back on the default fallback.
func TestResolveBroadcasterConcurrentAccessIsRaceFree(t *testing.T) {
	restore := jobs.WithBroadcaster(nil)
	defer restore()

	const workers = 8
	const iterations = 200

	var wg sync.WaitGroup

	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range iterations {
				got := jobs.ResolveBroadcasterForTest()
				if got == nil {
					t.Error("concurrent resolve returned nil")
					return
				}
				switch got.(type) {
				case *ws.ReverbBroadcaster, *ws.RecordingBroadcaster:
				default:
					t.Errorf("concurrent resolve returned unexpected type %T", got)
					return
				}
			}
		}()
	}

	// Single writer: the only global mutation goes through the synchronized
	// WithBroadcaster helper, never through an unsynchronized global write.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range iterations {
			restoreSwap := jobs.WithBroadcaster(ws.NewRecordingBroadcaster())
			restoreSwap()
		}
	}()

	wg.Wait()

	assertReverbFallback(t, jobs.ResolveBroadcasterForTest())
}

// ---------------------------------------------------------------------------
// Transaction boundaries: commit precedes publication, rollback emits nothing
// ---------------------------------------------------------------------------

// txProbeBroadcaster wraps a RecordingBroadcaster and additionally records, for
// every publish, whether the context it was handed was still inside an active
// database transaction. It is the ordering probe for the transaction-boundary
// cases: a post-COMMIT publish must be observed with inTx == false.
type txProbeBroadcaster struct {
	*ws.RecordingBroadcaster

	mu     sync.Mutex
	inTxBy []bool
}

func newTxProbeBroadcaster() *txProbeBroadcaster {
	return &txProbeBroadcaster{RecordingBroadcaster: ws.NewRecordingBroadcaster()}
}

// observe records the transaction state of ctx for the publish about to run.
func (p *txProbeBroadcaster) observe(ctx context.Context) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.inTxBy = append(p.inTxBy, db.InTransaction(ctx))
}

// InTx returns a copy of the observed transaction states, in publish order.
func (p *txProbeBroadcaster) InTx() []bool {
	p.mu.Lock()
	defer p.mu.Unlock()

	return append([]bool(nil), p.inTxBy...)
}

func (p *txProbeBroadcaster) PublishInboxUpdated(ctx context.Context, ev ws.InboxUpdated) error {
	p.observe(ctx)
	return p.RecordingBroadcaster.PublishInboxUpdated(ctx, ev)
}

func (p *txProbeBroadcaster) PublishConversationCreated(ctx context.Context, ev conversation.ConversationCreated) error {
	p.observe(ctx)
	return p.RecordingBroadcaster.PublishConversationCreated(ctx, ev)
}

func (p *txProbeBroadcaster) PublishConversationUpdated(ctx context.Context, ev conversation.ConversationUpdated) error {
	p.observe(ctx)
	return p.RecordingBroadcaster.PublishConversationUpdated(ctx, ev)
}

func (p *txProbeBroadcaster) PublishConversationAssigned(ctx context.Context, ev conversation.ConversationAssigned) error {
	p.observe(ctx)
	return p.RecordingBroadcaster.PublishConversationAssigned(ctx, ev)
}

func (p *txProbeBroadcaster) PublishMessageReceived(ctx context.Context, ev conversation.MessageReceived) error {
	p.observe(ctx)
	return p.RecordingBroadcaster.PublishMessageReceived(ctx, ev)
}

func (p *txProbeBroadcaster) PublishMessageSent(ctx context.Context, ev conversation.MessageSent) error {
	p.observe(ctx)
	return p.RecordingBroadcaster.PublishMessageSent(ctx, ev)
}

func (p *txProbeBroadcaster) PublishInternalNote(ctx context.Context, ev ws.InternalNote) error {
	p.observe(ctx)
	return p.RecordingBroadcaster.PublishInternalNote(ctx, ev)
}

func (p *txProbeBroadcaster) PublishTyping(ctx context.Context, ev ws.Typing) error {
	p.observe(ctx)
	return p.RecordingBroadcaster.PublishTyping(ctx, ev)
}

func (p *txProbeBroadcaster) PublishAvailabilityUpdated(ctx context.Context, ev ws.AvailabilityUpdated) error {
	p.observe(ctx)
	return p.RecordingBroadcaster.PublishAvailabilityUpdated(ctx, ev)
}

func (p *txProbeBroadcaster) PublishAttachmentUpdated(ctx context.Context, ev conversation.AttachmentUpdated) error {
	p.observe(ctx)
	return p.RecordingBroadcaster.PublishAttachmentUpdated(ctx, ev)
}

var _ ws.Broadcaster = (*txProbeBroadcaster)(nil)

// unitMessageSent is the shared message.sent payload used by the
// transaction-boundary cases.
func unitMessageSent() conversation.MessageSent {
	createdAt := time.Date(2026, 12, 29, 15, 45, 56, 0, time.UTC)

	return conversation.MessageSent{
		TenantUUID:       unitTenantUUID,
		ConversationUUID: unitConversationUUID,
		InboxUUID:        unitInboxUUID,
		MessageUUID:      unitMessageUUID,
		Channel:          "whatsapp",
		Direction:        models.MessageDirectionOutbound,
		SenderType:       models.MessageSenderTypeAgent,
		DeliveryStatus:   models.MessageDeliveryStatusSent,
		Body:             "tx boundary probe",
		CreatedAt:        createdAt,
	}
}

// TestJobPublishesOnlyAfterCommitPrecedesPublication guards the successful
// commit path: a wrapper scheduled through services.AfterCommit inside a
// committed transaction emits exactly one event, and that publish observes a
// context that is no longer in a transaction — the commit happened first.
func TestJobPublishesOnlyAfterCommitPrecedesPublication(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	probe := newTxProbeBroadcaster()
	restore := jobs.WithBroadcaster(probe)
	defer restore()

	sent := unitMessageSent()

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		return services.AfterCommit(txCtx, func(afterCtx context.Context) error {
			return jobs.PublishMessageSentForTest(afterCtx, sent)
		})
	}); err != nil {
		t.Fatalf("committed transaction returned error: %v", err)
	}

	events := probe.Events()
	if len(events) != 1 {
		t.Fatalf("expected exactly 1 recorded event after commit, got %d: %+v", len(events), events)
	}
	if events[0].EventName != ws.EventMessageSent {
		t.Errorf("event name = %q, want %q", events[0].EventName, ws.EventMessageSent)
	}
	if !reflect.DeepEqual(events[0].Payload, wantPayload(t, sent)) {
		t.Errorf("payload = %#v, want %#v", events[0].Payload, wantPayload(t, sent))
	}

	inTx := probe.InTx()
	if len(inTx) != 1 {
		t.Fatalf("probe recorded %d publishes, want 1", len(inTx))
	}
	if inTx[0] {
		t.Fatal("the post-COMMIT publish still observed an active transaction: publication must follow the commit")
	}
}

// TestJobPublishInsideTransactionIsDeferredUntilCommit guards that the wrapper
// itself does not publish while the enclosing transaction is still open: the
// event is registered through services.AfterCommit, nothing is recorded before
// the commit returns, and the single event appears once it has.
func TestJobPublishInsideTransactionIsDeferredUntilCommit(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	probe := newTxProbeBroadcaster()
	restore := jobs.WithBroadcaster(probe)
	defer restore()

	sent := unitMessageSent()

	err := db.Transaction(ctx, func(txCtx context.Context) error {
		if err := services.AfterCommit(txCtx, func(afterCtx context.Context) error {
			return jobs.PublishMessageSentForTest(afterCtx, sent)
		}); err != nil {
			return err
		}

		// Still inside the transaction: the deferred publish must not have run.
		if got := len(probe.Events()); got != 0 {
			t.Fatalf("recorded %d events before the enclosing transaction committed, want 0", got)
		}
		if got := len(probe.InTx()); got != 0 {
			t.Fatalf("observed %d publishes before the enclosing transaction committed, want 0", got)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("transaction returned error: %v", err)
	}

	// After the commit returns, the single deferred publish has run.
	if got := len(probe.Events()); got != 1 {
		t.Fatalf("expected 1 recorded event after the transaction committed, got %d: %+v", got, probe.Events())
	}
	if inTx := probe.InTx(); len(inTx) != 1 || inTx[0] {
		t.Fatalf("post-commit publish observed inTx=%v, want a single false observation", inTx)
	}
}

// TestJobRollbackEmitsNoTransactionalEvent guards the rollback path: when the
// enclosing transaction rolls back, the deferred job publish is discarded and
// no event reaches the broadcaster.
func TestJobRollbackEmitsNoTransactionalEvent(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	probe := newTxProbeBroadcaster()
	restore := jobs.WithBroadcaster(probe)
	defer restore()

	sent := unitMessageSent()
	received := conversation.MessageReceived{
		TenantUUID:       unitTenantUUID,
		ConversationUUID: unitConversationUUID,
		InboxUUID:        unitInboxUUID,
		MessageUUID:      unitMessageUUID,
		Channel:          "whatsapp",
		Direction:        models.MessageDirectionInbound,
		SenderType:       models.MessageSenderTypeContact,
		Body:             "rolled back",
		CreatedAt:        time.Date(2026, 12, 29, 15, 45, 56, 0, time.UTC),
	}

	rollbackErr := errors.New("force rollback after scheduling job publishes")
	err := db.Transaction(ctx, func(txCtx context.Context) error {
		if err := services.AfterCommit(txCtx, func(afterCtx context.Context) error {
			return jobs.PublishMessageSentForTest(afterCtx, sent)
		}); err != nil {
			return err
		}
		if err := services.AfterCommit(txCtx, func(afterCtx context.Context) error {
			return jobs.PublishMessageReceivedForTest(afterCtx, received)
		}); err != nil {
			return err
		}

		return rollbackErr
	})
	if !errors.Is(err, rollbackErr) {
		t.Fatalf("transaction error = %v, want errors.Is(_, %v)", err, rollbackErr)
	}

	if got := len(probe.Events()); got != 0 {
		t.Fatalf("rolled-back transaction emitted %d events, want 0: %+v", got, probe.Events())
	}
	if got := len(probe.InTx()); got != 0 {
		t.Fatalf("rolled-back transaction observed %d publishes, want 0", got)
	}
}

// TestJobFailedPersistenceEmitsNoTransactionalEvent guards the failed
// persistence path: a write that fails inside the transaction aborts it, so the
// deferred job publish is discarded and nothing is recorded.
func TestJobFailedPersistenceEmitsNoTransactionalEvent(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	probe := newTxProbeBroadcaster()
	restore := jobs.WithBroadcaster(probe)
	defer restore()

	sent := unitMessageSent()
	persistErr := errors.New("simulated persistence failure")

	err := db.Transaction(ctx, func(txCtx context.Context) error {
		if afterErr := services.AfterCommit(txCtx, func(afterCtx context.Context) error {
			return jobs.PublishMessageSentForTest(afterCtx, sent)
		}); afterErr != nil {
			return afterErr
		}

		// The write fails: abort the transaction after scheduling the publish.
		return persistErr
	})
	if !errors.Is(err, persistErr) {
		t.Fatalf("transaction error = %v, want errors.Is(_, %v)", err, persistErr)
	}

	if got := len(probe.Events()); got != 0 {
		t.Fatalf("failed persistence emitted %d events, want 0: %+v", got, probe.Events())
	}
	if got := len(probe.InTx()); got != 0 {
		t.Fatalf("failed persistence observed %d publishes, want 0", got)
	}
}

// TestJobSavepointRollbackEmitsNoTransactionalEvent guards the nested case: a
// publish scheduled inside a savepoint (nested db.Transaction) that the
// savepoint rolls back is discarded even though the outer transaction commits.
func TestJobSavepointRollbackEmitsNoTransactionalEvent(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	probe := newTxProbeBroadcaster()
	restore := jobs.WithBroadcaster(probe)
	defer restore()

	sent := unitMessageSent()
	savepointErr := errors.New("savepoint rolled back")

	if err := db.Transaction(ctx, func(outerCtx context.Context) error {
		if err := db.Transaction(outerCtx, func(innerCtx context.Context) error {
			if afterErr := services.AfterCommit(innerCtx, func(afterCtx context.Context) error {
				return jobs.PublishMessageSentForTest(afterCtx, sent)
			}); afterErr != nil {
				return afterErr
			}

			return savepointErr
		}); !errors.Is(err, savepointErr) {
			return err
		}

		// The inner savepoint rolled back; the outer transaction still commits.
		return nil
	}); err != nil {
		t.Fatalf("outer transaction returned error: %v", err)
	}

	if got := len(probe.Events()); got != 0 {
		t.Fatalf("rolled-back savepoint emitted %d events, want 0: %+v", got, probe.Events())
	}
	if got := len(probe.InTx()); got != 0 {
		t.Fatalf("rolled-back savepoint observed %d publishes, want 0", got)
	}
}

// TestExecuteAITurnPostCommitWorkRefusesActiveTransaction guards the explicit
// post-commit dispatcher's transaction boundary: the AI-turn post-commit work
// must run outside any active transaction, so calling it inside one fails with
// services.ErrPersistenceInsideTransaction and emits nothing.
func TestExecuteAITurnPostCommitWorkRefusesActiveTransaction(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	probe := newTxProbeBroadcaster()
	restore := jobs.WithBroadcaster(probe)
	defer restore()

	createdAt := time.Date(2026, 12, 29, 15, 45, 56, 0, time.UTC)
	work := services.AITurnPostCommitWork{
		SystemNote: &services.CommittedInternalNote{
			TenantUUID:       unitTenantUUID,
			InboxUUID:        unitInboxUUID,
			ConversationUUID: unitConversationUUID,
			Message: models.Message{
				UUID:       unitMessageUUID,
				Direction:  models.MessageDirectionInternalNote,
				SenderType: models.MessageSenderTypeAgent,
				Body:       "note",
				CreatedAt:  createdAt,
			},
			Event: conversation.MessageSent{
				TenantUUID:       unitTenantUUID,
				ConversationUUID: unitConversationUUID,
				InboxUUID:        unitInboxUUID,
				MessageUUID:      unitMessageUUID,
				Direction:        models.MessageDirectionInternalNote,
				SenderType:       models.MessageSenderTypeAgent,
				Body:             "note",
				CreatedAt:        createdAt,
			},
		},
		ConversationUpdated: &conversation.ConversationUpdated{
			TenantUUID:       unitTenantUUID,
			ConversationUUID: unitConversationUUID,
			InboxUUID:        unitInboxUUID,
			Status:           "open",
			UpdatedAt:        createdAt,
		},
	}

	err := db.Transaction(ctx, func(txCtx context.Context) error {
		if got := jobs.ExecuteAITurnPostCommitWorkForTest(txCtx, work); !errors.Is(got, services.ErrPersistenceInsideTransaction) {
			t.Errorf("ExecuteAITurnPostCommitWork inside tx error = %v, want ErrPersistenceInsideTransaction", got)
		}

		// Even the attempt must not have published anything.
		if got := len(probe.Events()); got != 0 {
			t.Fatalf("post-commit work published %d events inside an active transaction, want 0", got)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("transaction returned error: %v", err)
	}

	// After the transaction ends, the same work publishes normally outside it.
	if err := jobs.ExecuteAITurnPostCommitWorkForTest(ctx, work); err != nil {
		t.Fatalf("ExecuteAITurnPostCommitWork outside tx returned error: %v", err)
	}

	events := probe.Events()
	if len(events) != 2 {
		t.Fatalf("expected 2 recorded events outside the transaction, got %d: %+v", len(events), events)
	}
	if events[0].EventName != ws.EventInternalNoteCreated {
		t.Errorf("event[0] name = %q, want %q", events[0].EventName, ws.EventInternalNoteCreated)
	}
	if events[1].EventName != ws.EventConversationUpdated {
		t.Errorf("event[1] name = %q, want %q", events[1].EventName, ws.EventConversationUpdated)
	}

	for i, inTx := range probe.InTx() {
		if inTx {
			t.Errorf("publish %d observed an active transaction after the tx returned", i)
		}
	}
}

// ---------------------------------------------------------------------------
// Transaction boundaries: the real SendOutgoingMessageJob
// ---------------------------------------------------------------------------

// stubSuccessDriverRegistry registers a channel driver that accepts every
// outbound message and returns a fixed provider message id, so the job's
// send step succeeds and the test isolates the persistence/publication
// boundary.
func stubSuccessDriverRegistry(t *testing.T, channel string) *inbox.Registry {
	t.Helper()

	reg := inbox.NewRegistry()
	if err := reg.Register(stubTestDriver{
		channel: channel,
		sendFn: func(_ context.Context, _ inbox.OutboundMessage) (inbox.SendResult, error) {
			extID := "wamid.TXBOUNDARY.1"
			return inbox.SendResult{Channel: channel, ExternalMessageID: &extID}, nil
		},
	}); err != nil {
		t.Fatalf("register stub driver: %v", err)
	}
	t.Cleanup(jobs.WithChannelDriverRegistry(reg))

	return reg
}

// loadOutboundMessage reloads the fixture message inside the tenant context.
func loadOutboundMessage(t *testing.T, ctx context.Context, fix outgoingJobFixture, id int64) models.Message {
	t.Helper()

	var msg models.Message
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		msg, err = model.Query[models.Message]().WhereEq("id", id).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload message: %v", err)
	}

	return msg
}

// TestSendOutgoingMessageJobInCallerTransactionPublishesOnlyAfterCommit drives
// the real job from inside an enclosing transaction: the job claims, sends and
// persists through savepoints, defers message.sent via AfterCommit, and the
// single publish is observed only once the outer transaction has committed,
// with a context outside any transaction.
func TestSendOutgoingMessageJobInCallerTransactionPublishesOnlyAfterCommit(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	fix, _ := seedOutgoingJobFixture(t, ctx, "outgoing-tx-commit", models.InboxChannelWhatsApp, nil)
	msg := createOutboundMessage(t, ctx, fix, models.MessageDeliveryStatusPending, models.MessageSenderTypeAgent, &fix.agent.ID, "tx boundary commit")
	stubSuccessDriverRegistry(t, models.InboxChannelWhatsApp)

	probe := newTxProbeBroadcaster()
	restore := jobs.WithBroadcaster(probe)
	defer restore()

	job := jobs.SendOutgoingMessageJob{TenantID: fix.tenantID, TenantUUID: fix.tenantUUID, MessageID: msg.ID}

	err := db.Transaction(ctx, func(txCtx context.Context) error {
		if err := job.Handle(txCtx); err != nil {
			return err
		}

		// The job has run to completion inside the transaction: nothing may have
		// been published yet, because the delivery write is not committed.
		if got := len(probe.Events()); got != 0 {
			t.Fatalf("job published %d events before the enclosing transaction committed, want 0: %+v", got, probe.Events())
		}
		if got := len(probe.InTx()); got != 0 {
			t.Fatalf("probe observed %d publishes before commit, want 0", got)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("enclosing transaction returned error: %v", err)
	}

	events := probe.Events()
	if len(events) != 1 {
		t.Fatalf("expected exactly 1 message.sent after commit, got %d: %+v", len(events), events)
	}
	if events[0].EventName != ws.EventMessageSent {
		t.Fatalf("event name = %q, want %q", events[0].EventName, ws.EventMessageSent)
	}
	if events[0].Payload["delivery_status"] != models.MessageDeliveryStatusSent {
		t.Errorf("payload delivery_status = %v, want %q", events[0].Payload["delivery_status"], models.MessageDeliveryStatusSent)
	}
	if inTx := probe.InTx(); len(inTx) != 1 || inTx[0] {
		t.Fatalf("post-commit publish observed inTx=%v, want a single false observation", inTx)
	}

	// The committed delivery write is visible after publication.
	stored := loadOutboundMessage(t, ctx, fix, msg.ID)
	if stored.DeliveryStatus != models.MessageDeliveryStatusSent || stored.Attempts != 1 {
		t.Fatalf("stored message after commit = (status %q, attempts %d), want (%q, 1)", stored.DeliveryStatus, stored.Attempts, models.MessageDeliveryStatusSent)
	}
}

// TestSendOutgoingMessageJobInRolledBackCallerTransactionEmitsNothing drives the
// real job from inside an enclosing transaction that then rolls back. The job's
// claim and delivery writes live in savepoints of the outer transaction, so the
// rollback discards them together with the deferred message.sent: the message
// is back to pending with zero attempts and no event reached the broadcaster.
func TestSendOutgoingMessageJobInRolledBackCallerTransactionEmitsNothing(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	fix, _ := seedOutgoingJobFixture(t, ctx, "outgoing-tx-rollback", models.InboxChannelWhatsApp, nil)
	msg := createOutboundMessage(t, ctx, fix, models.MessageDeliveryStatusPending, models.MessageSenderTypeAgent, &fix.agent.ID, "tx boundary rollback")
	stubSuccessDriverRegistry(t, models.InboxChannelWhatsApp)

	probe := newTxProbeBroadcaster()
	restore := jobs.WithBroadcaster(probe)
	defer restore()

	job := jobs.SendOutgoingMessageJob{TenantID: fix.tenantID, TenantUUID: fix.tenantUUID, MessageID: msg.ID}
	rollbackErr := errors.New("force rollback of the enclosing transaction after the job ran")

	err := db.Transaction(ctx, func(txCtx context.Context) error {
		if err := job.Handle(txCtx); err != nil {
			return err
		}
		return rollbackErr
	})
	if !errors.Is(err, rollbackErr) {
		t.Fatalf("enclosing transaction error = %v, want errors.Is(_, %v)", err, rollbackErr)
	}

	if got := len(probe.Events()); got != 0 {
		t.Fatalf("rolled-back transaction emitted %d events, want 0: %+v", got, probe.Events())
	}
	if got := len(probe.InTx()); got != 0 {
		t.Fatalf("rolled-back transaction observed %d publishes, want 0", got)
	}

	// The job's writes were rolled back with the enclosing transaction.
	stored := loadOutboundMessage(t, ctx, fix, msg.ID)
	if stored.DeliveryStatus != models.MessageDeliveryStatusPending {
		t.Fatalf("delivery_status after rollback = %q, want %q", stored.DeliveryStatus, models.MessageDeliveryStatusPending)
	}
	if stored.Attempts != 0 {
		t.Fatalf("attempts after rollback = %d, want 0", stored.Attempts)
	}
}

// TestSendOutgoingMessageJobFailedPersistenceEmitsNoTransactionalEvent makes
// the job's delivery-status persistence fail at the database level (a trigger
// rejects the "sent" update) while the send itself succeeds. The persistence
// transaction rolls back, the deferred message.sent is discarded, the job
// returns the persistence error, and the claimed message is left as it was
// before the failed write.
func TestSendOutgoingMessageJobFailedPersistenceEmitsNoTransactionalEvent(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	fix, _ := seedOutgoingJobFixture(t, ctx, "outgoing-tx-persist-fail", models.InboxChannelWhatsApp, nil)
	msg := createOutboundMessage(t, ctx, fix, models.MessageDeliveryStatusPending, models.MessageSenderTypeAgent, &fix.agent.ID, "tx boundary persistence failure")
	stubSuccessDriverRegistry(t, models.InboxChannelWhatsApp)

	// Reject the delivery write at the database level. The test connection is
	// the table owner, so the trigger is scoped to this test and dropped on
	// cleanup.
	const (
		fnName      = "txboundary_reject_sent_update"
		triggerName = "txboundary_messages_reject_sent"
	)
	if _, err := db.Exec(ctx, fmt.Sprintf(`CREATE OR REPLACE FUNCTION %s() RETURNS trigger AS $$
BEGIN
	IF NEW.delivery_status = '%s' AND OLD.delivery_status = '%s' THEN
		RAISE EXCEPTION 'injected persistence failure';
	END IF;
	RETURN NEW;
END
$$ LANGUAGE plpgsql`, fnName, models.MessageDeliveryStatusSent, models.MessageDeliveryStatusProcessing)); err != nil {
		t.Fatalf("create rejection function: %v", err)
	}
	if _, err := db.Exec(ctx, fmt.Sprintf(`CREATE TRIGGER %s BEFORE UPDATE ON messages
FOR EACH ROW EXECUTE FUNCTION %s()`, triggerName, fnName)); err != nil {
		t.Fatalf("create rejection trigger: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Exec(context.WithoutCancel(ctx), "DROP TRIGGER IF EXISTS "+triggerName+" ON messages")
		_, _ = db.Exec(context.WithoutCancel(ctx), "DROP FUNCTION IF EXISTS "+fnName+"()")
	})

	probe := newTxProbeBroadcaster()
	restore := jobs.WithBroadcaster(probe)
	defer restore()

	err := jobs.SendOutgoingMessageJob{TenantID: fix.tenantID, TenantUUID: fix.tenantUUID, MessageID: msg.ID}.Handle(ctx)
	if err == nil {
		t.Fatal("expected the job to return the injected persistence failure, got nil")
	}
	if !strings.Contains(err.Error(), "update delivery status") {
		t.Fatalf("job error = %q, want it to identify the delivery-status write", err.Error())
	}

	if got := len(probe.Events()); got != 0 {
		t.Fatalf("failed persistence emitted %d events, want 0: %+v", got, probe.Events())
	}
	if got := len(probe.InTx()); got != 0 {
		t.Fatalf("failed persistence observed %d publishes, want 0", got)
	}

	// The claim committed in its own transaction, but the rejected delivery
	// write did not: the message stays "processing" with no provider id.
	stored := loadOutboundMessage(t, ctx, fix, msg.ID)
	if stored.DeliveryStatus != models.MessageDeliveryStatusProcessing {
		t.Fatalf("delivery_status after rejected write = %q, want %q", stored.DeliveryStatus, models.MessageDeliveryStatusProcessing)
	}
	if stored.ExternalMessageID != nil {
		t.Fatalf("rejected delivery write persisted external_message_id = %q, want none", *stored.ExternalMessageID)
	}
}
