package ws_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"go.laravel.com/broadcast"

	"app/conversation"
	"app/models"
	"app/ws"
)

// The recording broadcaster is an offline test double: it must satisfy the
// Broadcaster contract, record every event type with its exact wire name and
// channel set, isolate snapshot reads from recorder state, support both global
// and per-call error injection, and stay safe under concurrent use. None of
// this may require a Reverb connection or a laraveltest client.
var _ ws.Broadcaster = ws.NewRecordingBroadcaster()

const (
	rbTenantUUID       = "11111111-1111-4111-8111-111111111111"
	rbInboxUUID        = "22222222-2222-4222-8222-222222222222"
	rbConversationUUID = "33333333-3333-4333-8333-333333333333"
	rbContactUUID      = "44444444-4444-4444-8444-444444444444"
	rbMessageUUID      = "55555555-5555-4555-8555-555555555555"
	rbAgentUUID        = "66666666-6666-4666-8666-666666666666"
	rbAttachmentUUID   = "77777777-7777-4777-8777-777777777777"
)

var rbTime = time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

func rbInboxesChannel() string {
	return "private-tenant." + rbTenantUUID + ".inboxes"
}

func rbConversationChannel() string {
	return "private-tenant." + rbTenantUUID + ".conversation." + rbConversationUUID
}

// rbPublishAll invokes all ten Broadcaster methods against the recorder in a
// deterministic order and returns the recorded events. It fails the test if any
// call unexpectedly errors.
func rbPublishAll(t *testing.T, recorder *ws.RecordingBroadcaster) []ws.RecordedEvent {
	t.Helper()
	ctx := context.Background()

	publishers := []struct {
		name string
		fn   func() error
	}{
		{"PublishInboxUpdated", func() error {
			return recorder.PublishInboxUpdated(ctx, ws.InboxUpdated{
				TenantUUID: rbTenantUUID,
				InboxUUID:  rbInboxUUID,
				Name:       "Support",
				Channel:    models.InboxChannelEmail,
				Action:     "created",
				UpdatedAt:  rbTime,
			})
		}},
		{"PublishConversationCreated", func() error {
			return recorder.PublishConversationCreated(ctx, conversation.ConversationCreated{
				TenantUUID:       rbTenantUUID,
				InboxUUID:        rbInboxUUID,
				ConversationUUID: rbConversationUUID,
				ContactUUID:      rbContactUUID,
				Channel:          models.InboxChannelLivechat,
				Status:           models.ConversationStatusOpen,
				CreatedAt:        rbTime,
			})
		}},
		{"PublishConversationUpdated", func() error {
			return recorder.PublishConversationUpdated(ctx, conversation.ConversationUpdated{
				TenantUUID:       rbTenantUUID,
				InboxUUID:        rbInboxUUID,
				ConversationUUID: rbConversationUUID,
				ContactUUID:      rbContactUUID,
				Status:           models.ConversationStatusResolved,
				PreviousStatus:   models.ConversationStatusOpen,
				UpdatedFields:    []string{"status"},
				UpdatedAt:        rbTime,
			})
		}},
		{"PublishConversationAssigned", func() error {
			return recorder.PublishConversationAssigned(ctx, conversation.ConversationAssigned{
				TenantUUID:        rbTenantUUID,
				InboxUUID:         rbInboxUUID,
				ConversationUUID:  rbConversationUUID,
				AgentUUID:         rbAgentUUID,
				AgentKind:         models.AgentKindAI,
				PreviousAgentUUID: rbContactUUID,
				AssignedAt:        rbTime,
			})
		}},
		{"PublishMessageReceived", func() error {
			return recorder.PublishMessageReceived(ctx, conversation.MessageReceived{
				TenantUUID:       rbTenantUUID,
				InboxUUID:        rbInboxUUID,
				ConversationUUID: rbConversationUUID,
				ContactUUID:      rbContactUUID,
				MessageUUID:      rbMessageUUID,
				Channel:          models.InboxChannelEmail,
				Direction:        "inbound",
				SenderType:       models.MessageSenderTypeContact,
				Body:             "hello there",
				CreatedAt:        rbTime,
			})
		}},
		{"PublishMessageSent", func() error {
			return recorder.PublishMessageSent(ctx, conversation.MessageSent{
				TenantUUID:       rbTenantUUID,
				InboxUUID:        rbInboxUUID,
				ConversationUUID: rbConversationUUID,
				MessageUUID:      rbMessageUUID,
				Channel:          models.InboxChannelEmail,
				Direction:        "outbound",
				SenderType:       models.MessageSenderTypeAgent,
				AgentUUID:        rbAgentUUID,
				AgentKind:        models.AgentKindHuman,
				DeliveryStatus:   models.MessageDeliveryStatusSent,
				Body:             "reply body",
				CreatedAt:        rbTime,
			})
		}},
		{"PublishInternalNote", func() error {
			return recorder.PublishInternalNote(ctx, ws.InternalNote{
				TenantUUID:       rbTenantUUID,
				InboxUUID:        rbInboxUUID,
				ConversationUUID: rbConversationUUID,
				MessageUUID:      rbMessageUUID,
				Direction:        models.MessageDirectionInternalNote,
				SenderType:       models.MessageSenderTypeAgent,
				AgentUUID:        rbAgentUUID,
				AgentKind:        models.AgentKindHuman,
				Body:             "internal only",
				CreatedAt:        rbTime,
			})
		}},
		{"PublishTyping", func() error {
			return recorder.PublishTyping(ctx, ws.Typing{
				TenantUUID:       rbTenantUUID,
				InboxUUID:        rbInboxUUID,
				ConversationUUID: rbConversationUUID,
				AgentUUID:        rbAgentUUID,
				AgentKind:        models.AgentKindHuman,
				IsTyping:         true,
				SentAt:           rbTime,
			})
		}},
		{"PublishAvailabilityUpdated", func() error {
			agentUUID := rbAgentUUID
			return recorder.PublishAvailabilityUpdated(ctx, ws.AvailabilityUpdated{
				TenantUUID:   rbTenantUUID,
				AgentUUID:    &agentUUID,
				AgentKind:    models.AgentKindHuman,
				Availability: "online",
				UpdatedAt:    rbTime,
			})
		}},
		{"PublishAttachmentUpdated", func() error {
			return recorder.PublishAttachmentUpdated(ctx, conversation.AttachmentUpdated{
				TenantUUID:       rbTenantUUID,
				InboxUUID:        rbInboxUUID,
				ConversationUUID: rbConversationUUID,
				MessageUUID:      rbMessageUUID,
				AttachmentUUID:   rbAttachmentUUID,
				OriginalFilename: "invoice.pdf",
				MimeType:         "application/pdf",
				SizeBytes:        4321,
				Status:           models.AttachmentStatusReady,
				UpdatedAt:        rbTime,
			})
		}},
	}

	for _, p := range publishers {
		if err := p.fn(); err != nil {
			t.Fatalf("%s() unexpected error = %v", p.name, err)
		}
	}

	return recorder.Events()
}

// TestRecordingBroadcasterRecordsAllTenEventTypes asserts every publisher
// records exactly one event carrying the correct wire name, the correct private
// channel set, and a JSON-encoded payload map.
func TestRecordingBroadcasterRecordsAllTenEventTypes(t *testing.T) {
	recorder := ws.NewRecordingBroadcaster()

	events := rbPublishAll(t, recorder)

	if len(events) != 10 {
		t.Fatalf("recorded %d events, want 10", len(events))
	}

	want := []struct {
		name     string
		channels []string
	}{
		{ws.EventInboxUpdated, []string{rbInboxesChannel()}},
		{ws.EventConversationCreated, []string{rbInboxesChannel(), rbConversationChannel()}},
		{ws.EventConversationUpdated, []string{rbInboxesChannel(), rbConversationChannel()}},
		{ws.EventConversationAssigned, []string{rbInboxesChannel(), rbConversationChannel()}},
		{ws.EventMessageReceived, []string{rbInboxesChannel(), rbConversationChannel()}},
		{ws.EventMessageSent, []string{rbInboxesChannel(), rbConversationChannel()}},
		{ws.EventInternalNoteCreated, []string{rbConversationChannel()}},
		{ws.EventTyping, []string{rbConversationChannel()}},
		{ws.EventAvailabilityUpdated, []string{rbInboxesChannel()}},
		{ws.EventAttachmentUpdated, []string{rbInboxesChannel(), rbConversationChannel()}},
	}

	if len(want) != 10 {
		t.Fatalf("guard: expected 10 recorded event assertions, got %d", len(want))
	}

	for i, w := range want {
		got := events[i]
		if got.EventName != w.name {
			t.Errorf("events[%d].EventName = %q, want %q", i, got.EventName, w.name)
		}
		if !reflect.DeepEqual(got.Channels, w.channels) {
			t.Errorf("events[%d] (%s) channels = %#v, want %#v", i, w.name, got.Channels, w.channels)
		}
		if got.Payload == nil {
			t.Errorf("events[%d] (%s) payload is nil", i, w.name)
			continue
		}
		if payloadTenant, _ := got.Payload["tenant_uuid"].(string); payloadTenant != rbTenantUUID {
			t.Errorf("events[%d] (%s) payload tenant_uuid = %v, want %q", i, w.name, got.Payload["tenant_uuid"], rbTenantUUID)
		}
		if _, hasMarshalError := got.Payload["_marshal_error"]; hasMarshalError {
			t.Errorf("events[%d] (%s) payload failed to marshal: %v", i, w.name, got.Payload["_marshal_error"])
		}
		if _, hasUnmarshalError := got.Payload["_unmarshal_error"]; hasUnmarshalError {
			t.Errorf("events[%d] (%s) payload failed to unmarshal: %v", i, w.name, got.Payload["_unmarshal_error"])
		}
	}
}

// TestRecordingBroadcasterPayloadFieldCoverage checks that payload values are
// serialized with snake_case JSON tags rather than Go field names, so tests
// asserting on recorded payloads exercise the real wire shape.
func TestRecordingBroadcasterPayloadFieldCoverage(t *testing.T) {
	recorder := ws.NewRecordingBroadcaster()
	events := rbPublishAll(t, recorder)

	byName := make(map[string]map[string]any, len(events))
	for _, ev := range events {
		byName[ev.EventName] = ev.Payload
	}

	checks := []struct {
		event string
		key   string
		want  any
	}{
		{ws.EventInboxUpdated, "inbox_uuid", rbInboxUUID},
		{ws.EventInboxUpdated, "action", "created"},
		{ws.EventConversationCreated, "conversation_uuid", rbConversationUUID},
		{ws.EventConversationCreated, "status", models.ConversationStatusOpen},
		{ws.EventConversationUpdated, "previous_status", models.ConversationStatusOpen},
		{ws.EventConversationAssigned, "agent_kind", models.AgentKindAI},
		{ws.EventMessageReceived, "sender_type", models.MessageSenderTypeContact},
		{ws.EventMessageReceived, "body", "hello there"},
		{ws.EventMessageSent, "delivery_status", models.MessageDeliveryStatusSent},
		{ws.EventInternalNoteCreated, "direction", models.MessageDirectionInternalNote},
		{ws.EventTyping, "is_typing", true},
		{ws.EventAvailabilityUpdated, "availability", "online"},
		{ws.EventAttachmentUpdated, "original_filename", "invoice.pdf"},
		{ws.EventAttachmentUpdated, "mime_type", "application/pdf"},
	}

	for _, c := range checks {
		payload, ok := byName[c.event]
		if !ok {
			t.Errorf("no recorded payload for %q", c.event)
			continue
		}
		if got := payload[c.key]; got != c.want {
			t.Errorf("%s payload[%q] = %#v, want %#v", c.event, c.key, got, c.want)
		}
	}

	// Camel-case keys must never leak into a recorded payload.
	for name, payload := range byName {
		for key := range payload {
			if strings.ToLower(key) != key && !strings.HasPrefix(key, "_") {
				t.Errorf("%s payload key %q is not snake_case", name, key)
			}
		}
	}

	// Numeric JSON values decode as float64 through encoding/json/v2.
	if size, ok := byName[ws.EventAttachmentUpdated]["size_bytes"].(float64); !ok || size != 4321 {
		t.Errorf("attachment.updated size_bytes = %#v, want float64(4321)", byName[ws.EventAttachmentUpdated]["size_bytes"])
	}

	// Slice-typed payload fields survive marshaling.
	fields, ok := byName[ws.EventConversationUpdated]["updated_fields"].([]any)
	if !ok || len(fields) != 1 || fields[0] != "status" {
		t.Errorf("conversation.updated updated_fields = %#v, want [status]", byName[ws.EventConversationUpdated]["updated_fields"])
	}
}

// TestRecordingBroadcasterMessageSentInternalNoteRouting verifies the one
// publisher whose channel set depends on payload content: internal notes route
// exclusively to the agent-facing conversation channel and never to the inbox
// feed.
func TestRecordingBroadcasterMessageSentInternalNoteRouting(t *testing.T) {
	recorder := ws.NewRecordingBroadcaster()
	ctx := context.Background()

	note := conversation.MessageSent{
		TenantUUID:       rbTenantUUID,
		InboxUUID:        rbInboxUUID,
		ConversationUUID: rbConversationUUID,
		MessageUUID:      rbMessageUUID,
		Direction:        models.MessageDirectionInternalNote,
		SenderType:       models.MessageSenderTypeAgent,
		DeliveryStatus:   models.MessageDeliveryStatusSent,
		Body:             "note via message.sent",
		CreatedAt:        rbTime,
	}
	if err := recorder.PublishMessageSent(ctx, note); err != nil {
		t.Fatalf("PublishMessageSent(internal_note) error = %v", err)
	}

	events := recorder.Events()
	if len(events) != 1 {
		t.Fatalf("recorded %d events, want 1", len(events))
	}
	if got, want := events[0].Channels, []string{rbConversationChannel()}; !reflect.DeepEqual(got, want) {
		t.Errorf("internal_note message.sent channels = %#v, want %#v", got, want)
	}
	for _, ch := range events[0].Channels {
		if strings.HasSuffix(ch, ".inboxes") {
			t.Errorf("internal note leaked to inbox feed channel %q", ch)
		}
	}

	// A regular outbound reply goes back to both channels.
	outbound := note
	outbound.Direction = "outbound"
	if err := recorder.PublishMessageSent(ctx, outbound); err != nil {
		t.Fatalf("PublishMessageSent(outbound) error = %v", err)
	}

	events = recorder.Events()
	if len(events) != 2 {
		t.Fatalf("recorded %d events, want 2", len(events))
	}
	if got, want := events[1].Channels, []string{rbInboxesChannel(), rbConversationChannel()}; !reflect.DeepEqual(got, want) {
		t.Errorf("outbound message.sent channels = %#v, want %#v", got, want)
	}
}

// TestRecordingBroadcasterSnapshotIsolation verifies Events() hands back a copy:
// mutating the returned slice (or appending to it) must not alter recorder
// state, and later recordings must not retroactively change earlier snapshots.
func TestRecordingBroadcasterSnapshotIsolation(t *testing.T) {
	recorder := ws.NewRecordingBroadcaster()
	ctx := context.Background()

	// A fresh recorder reports an empty snapshot, and repeated reads of that
	// empty state stay empty rather than accumulating phantom entries.
	for i := 0; i < 3; i++ {
		if initial := recorder.Events(); len(initial) != 0 {
			t.Fatalf("fresh recorder read %d reported %d events, want 0", i, len(initial))
		}
	}

	if err := recorder.PublishInboxUpdated(ctx, ws.InboxUpdated{
		TenantUUID: rbTenantUUID,
		InboxUUID:  rbInboxUUID,
		UpdatedAt:  rbTime,
	}); err != nil {
		t.Fatalf("PublishInboxUpdated() error = %v", err)
	}

	snapshot1 := recorder.Events()
	snapshot2 := recorder.Events()

	if len(snapshot1) != 1 || len(snapshot2) != 1 {
		t.Fatalf("snapshot lengths = %d/%d, want 1/1", len(snapshot1), len(snapshot2))
	}
	if &snapshot1[0] == &snapshot2[0] {
		t.Fatal("Events() returned a slice sharing backing memory with a previous call")
	}

	// Mutating one snapshot must not affect the recorder or other snapshots.
	originalName := snapshot2[0].EventName
	snapshot1[0].EventName = "mutated"
	snapshot1[0].Channels[0] = "mutated-channel"
	snapshot1[0].Payload["tenant_uuid"] = "mutated"

	if snapshot2[0].EventName != originalName {
		t.Errorf("sibling snapshot EventName = %q, want untouched %q", snapshot2[0].EventName, originalName)
	}

	fresh := recorder.Events()
	if fresh[0].EventName != ws.EventInboxUpdated {
		t.Errorf("recorder state EventName = %q, want %q after snapshot mutation", fresh[0].EventName, ws.EventInboxUpdated)
	}
	if fresh[0].Channels[0] != rbInboxesChannel() {
		t.Errorf("recorder state channels = %#v, want %#v after snapshot mutation", fresh[0].Channels, rbInboxesChannel())
	}
	if fresh[0].Payload["tenant_uuid"] != rbTenantUUID {
		t.Errorf("recorder state tenant_uuid = %v, want %q after snapshot mutation", fresh[0].Payload["tenant_uuid"], rbTenantUUID)
	}

	// Appending to a returned snapshot must not write through to the recorder or
	// to a sibling snapshot taken from the same backing array.
	withPhantom := append(recorder.Events(), ws.RecordedEvent{EventName: "phantom"})
	if len(withPhantom) != 2 {
		t.Fatalf("appended snapshot length = %d, want 2", len(withPhantom))
	}
	if got := recorder.Events(); len(got) != 1 || got[0].EventName != ws.EventInboxUpdated {
		t.Errorf("recorder state after append-to-snapshot = %#v, want single untouched inbox.updated", got)
	}
	if snapshot2[0].EventName == "phantom" {
		t.Error("sibling snapshot observed an event appended to a different slice")
	}

	if err := recorder.PublishTyping(ctx, ws.Typing{
		TenantUUID:       rbTenantUUID,
		ConversationUUID: rbConversationUUID,
		AgentUUID:        rbAgentUUID,
		AgentKind:        models.AgentKindHuman,
		IsTyping:         true,
	}); err != nil {
		t.Fatalf("PublishTyping() error = %v", err)
	}

	if len(snapshot2) != 1 {
		t.Errorf("pre-existing snapshot grew to %d events, want 1", len(snapshot2))
	}
	if got := recorder.Events(); len(got) != 2 {
		t.Errorf("recorder now reports %d events, want 2", len(got))
	}

	// Nested slices decoded through JSON round-trip (e.g. updated_fields as []any)
	// must be deeply copied so mutating them in one snapshot cannot leak into
	// sibling snapshots, recorder state, or subsequent snapshots.
	if err := recorder.PublishConversationUpdated(ctx, conversation.ConversationUpdated{
		TenantUUID:       rbTenantUUID,
		InboxUUID:        rbInboxUUID,
		ConversationUUID: rbConversationUUID,
		ContactUUID:      rbContactUUID,
		Status:           models.ConversationStatusResolved,
		PreviousStatus:   models.ConversationStatusOpen,
		UpdatedFields:    []string{"status", "ai_paused"},
		UpdatedAt:        rbTime,
	}); err != nil {
		t.Fatalf("PublishConversationUpdated() error = %v", err)
	}

	convSnapshot1 := recorder.Events()
	convSnapshot2 := recorder.Events()
	if len(convSnapshot1) != 3 || len(convSnapshot2) != 3 {
		t.Fatalf("conversation snapshot lengths = %d/%d, want 3/3", len(convSnapshot1), len(convSnapshot2))
	}

	convIdx := len(convSnapshot1) - 1
	fields1, ok := convSnapshot1[convIdx].Payload["updated_fields"].([]any)
	if !ok {
		t.Fatalf("convSnapshot1 updated_fields type = %T, want []any", convSnapshot1[convIdx].Payload["updated_fields"])
	}
	fields2, ok := convSnapshot2[convIdx].Payload["updated_fields"].([]any)
	if !ok {
		t.Fatalf("convSnapshot2 updated_fields type = %T, want []any", convSnapshot2[convIdx].Payload["updated_fields"])
	}
	if wantFields := []any{"status", "ai_paused"}; !reflect.DeepEqual(fields1, wantFields) || !reflect.DeepEqual(fields2, wantFields) {
		t.Fatalf("initial updated_fields = %#v / %#v, want %#v", fields1, fields2, wantFields)
	}
	if &fields1[0] == &fields2[0] {
		t.Fatal("Events() returned updated_fields slices sharing backing memory across snapshots")
	}

	fields1[0] = "tampered_status"
	fields1[1] = "tampered_ai_paused"
	convSnapshot1[convIdx].Payload["updated_fields"] = append(fields1, "extra_field")

	if wantFields := []any{"status", "ai_paused"}; !reflect.DeepEqual(convSnapshot2[convIdx].Payload["updated_fields"], wantFields) {
		t.Errorf("sibling snapshot updated_fields = %#v, want untouched %#v", convSnapshot2[convIdx].Payload["updated_fields"], wantFields)
	}

	subsequent1 := recorder.Events()
	if wantFields := []any{"status", "ai_paused"}; !reflect.DeepEqual(subsequent1[convIdx].Payload["updated_fields"], wantFields) {
		t.Errorf("subsequent snapshot updated_fields = %#v, want untouched %#v", subsequent1[convIdx].Payload["updated_fields"], wantFields)
	}

	subsequentFields, ok := subsequent1[convIdx].Payload["updated_fields"].([]any)
	if !ok {
		t.Fatalf("subsequent1 updated_fields type = %T, want []any", subsequent1[convIdx].Payload["updated_fields"])
	}
	subsequentFields[0] = "mutated_again"

	subsequent2 := recorder.Events()
	if wantFields := []any{"status", "ai_paused"}; !reflect.DeepEqual(subsequent2[convIdx].Payload["updated_fields"], wantFields) {
		t.Errorf("post-mutation subsequent snapshot updated_fields = %#v, want untouched %#v", subsequent2[convIdx].Payload["updated_fields"], wantFields)
	}
}

// TestRecordingBroadcasterGlobalErrorInjection verifies an injected global error
// short-circuits every publisher and suppresses recording until cleared.
func TestRecordingBroadcasterGlobalErrorInjection(t *testing.T) {
	recorder := ws.NewRecordingBroadcaster()
	injected := errors.New("reverb unavailable")

	recorder.SetGlobalError(injected)

	// Every one of the ten methods must surface the injected error verbatim and
	// record nothing while it is set.
	events := rbPublishAllExpectErrors(t, recorder, injected)
	if len(events) != 0 {
		t.Fatalf("recorded %d events during global error injection, want 0", len(events))
	}

	// A second SetGlobalError replaces the previous injection.
	replacement := errors.New("rate limited")
	recorder.SetGlobalError(replacement)
	if err := recorder.PublishInboxUpdated(context.Background(), ws.InboxUpdated{
		TenantUUID: rbTenantUUID, InboxUUID: rbInboxUUID, UpdatedAt: rbTime,
	}); !errors.Is(err, replacement) {
		t.Errorf("after re-injection error = %v, want %v", err, replacement)
	}

	recorder.ClearGlobalError()

	// Clearing restores normal recording without touching call-scoped errors.
	if err := recorder.PublishInboxUpdated(context.Background(), ws.InboxUpdated{
		TenantUUID: rbTenantUUID, InboxUUID: rbInboxUUID, UpdatedAt: rbTime,
	}); err != nil {
		t.Fatalf("PublishInboxUpdated() after ClearGlobalError() error = %v", err)
	}
	if got := recorder.Events(); len(got) != 1 || got[0].EventName != ws.EventInboxUpdated {
		t.Fatalf("after clearing, events = %#v, want single inbox.updated", got)
	}

	// Clearing twice is harmless.
	recorder.ClearGlobalError()
	if err := recorder.PublishTyping(context.Background(), ws.Typing{
		TenantUUID: rbTenantUUID, ConversationUUID: rbConversationUUID, AgentUUID: rbAgentUUID,
	}); err != nil {
		t.Fatalf("PublishTyping() error = %v", err)
	}
	if got := recorder.Events(); len(got) != 2 {
		t.Errorf("after redundant clear, recorded %d events, want 2", len(got))
	}
}

// rbPublishAllExpectErrors runs all ten publishers expecting each to return
// wantErr, and returns the events recorded so far.
func rbPublishAllExpectErrors(t *testing.T, recorder *ws.RecordingBroadcaster, wantErr error) []ws.RecordedEvent {
	t.Helper()

	// Reuse the happy-path driver but intercept its fatal on first error by
	// checking each call individually here instead.
	ctx := context.Background()
	calls := map[string]func() error{
		"PublishInboxUpdated": func() error {
			return recorder.PublishInboxUpdated(ctx, ws.InboxUpdated{TenantUUID: rbTenantUUID, InboxUUID: rbInboxUUID})
		},
		"PublishConversationCreated": func() error {
			return recorder.PublishConversationCreated(ctx, conversation.ConversationCreated{TenantUUID: rbTenantUUID, ConversationUUID: rbConversationUUID})
		},
		"PublishConversationUpdated": func() error {
			return recorder.PublishConversationUpdated(ctx, conversation.ConversationUpdated{TenantUUID: rbTenantUUID, ConversationUUID: rbConversationUUID})
		},
		"PublishConversationAssigned": func() error {
			return recorder.PublishConversationAssigned(ctx, conversation.ConversationAssigned{TenantUUID: rbTenantUUID, ConversationUUID: rbConversationUUID})
		},
		"PublishMessageReceived": func() error {
			return recorder.PublishMessageReceived(ctx, conversation.MessageReceived{TenantUUID: rbTenantUUID, ConversationUUID: rbConversationUUID})
		},
		"PublishMessageSent": func() error {
			return recorder.PublishMessageSent(ctx, conversation.MessageSent{TenantUUID: rbTenantUUID, ConversationUUID: rbConversationUUID})
		},
		"PublishInternalNote": func() error {
			return recorder.PublishInternalNote(ctx, ws.InternalNote{TenantUUID: rbTenantUUID, ConversationUUID: rbConversationUUID})
		},
		"PublishTyping": func() error {
			return recorder.PublishTyping(ctx, ws.Typing{TenantUUID: rbTenantUUID, ConversationUUID: rbConversationUUID})
		},
		"PublishAvailabilityUpdated": func() error {
			return recorder.PublishAvailabilityUpdated(ctx, ws.AvailabilityUpdated{TenantUUID: rbTenantUUID})
		},
		"PublishAttachmentUpdated": func() error {
			return recorder.PublishAttachmentUpdated(ctx, conversation.AttachmentUpdated{TenantUUID: rbTenantUUID, ConversationUUID: rbConversationUUID})
		},
	}

	for _, name := range []string{
		"PublishInboxUpdated", "PublishConversationCreated", "PublishConversationUpdated",
		"PublishConversationAssigned", "PublishMessageReceived", "PublishMessageSent",
		"PublishInternalNote", "PublishTyping", "PublishAvailabilityUpdated", "PublishAttachmentUpdated",
	} {
		err := calls[name]()
		if !errors.Is(err, wantErr) {
			t.Errorf("%s() error = %v, want injected %v", name, err, wantErr)
		}
	}

	return recorder.Events()
}

// TestRecordingBroadcasterCallErrorInjection verifies per-event errors target a
// single event name, take precedence rules relative to the global error, and can
// be cleared independently.
func TestRecordingBroadcasterCallErrorInjection(t *testing.T) {
	recorder := ws.NewRecordingBroadcaster()
	ctx := context.Background()
	targetErr := errors.New("conversation.created rejected")

	recorder.SetCallError(ws.EventConversationCreated, targetErr)

	convErr := recorder.PublishConversationCreated(ctx, conversation.ConversationCreated{
		TenantUUID:       rbTenantUUID,
		InboxUUID:        rbInboxUUID,
		ConversationUUID: rbConversationUUID,
		Status:           models.ConversationStatusOpen,
		CreatedAt:        rbTime,
	})
	if !errors.Is(convErr, targetErr) {
		t.Errorf("PublishConversationCreated() error = %v, want %v", convErr, targetErr)
	}

	// Unrelated event types still succeed and record.
	if err := recorder.PublishInboxUpdated(ctx, ws.InboxUpdated{
		TenantUUID: rbTenantUUID, InboxUUID: rbInboxUUID, UpdatedAt: rbTime,
	}); err != nil {
		t.Errorf("PublishInboxUpdated() error = %v, want nil while only conversation.created is poisoned", err)
	}
	if err := recorder.PublishConversationUpdated(ctx, conversation.ConversationUpdated{
		TenantUUID: rbTenantUUID, ConversationUUID: rbConversationUUID, UpdatedAt: rbTime,
	}); err != nil {
		t.Errorf("PublishConversationUpdated() error = %v, want nil", err)
	}

	events := recorder.Events()
	if len(events) != 2 {
		t.Fatalf("recorded %d events, want 2 (failed call must not record)", len(events))
	}
	for _, ev := range events {
		if ev.EventName == ws.EventConversationCreated {
			t.Error("conversation.created was recorded despite an injected call error")
		}
	}

	// Re-setting the same event name overwrites the prior injection.
	secondErr := errors.New("second injection")
	recorder.SetCallError(ws.EventConversationCreated, secondErr)
	if err := recorder.PublishConversationCreated(ctx, conversation.ConversationCreated{
		TenantUUID: rbTenantUUID, ConversationUUID: rbConversationUUID,
	}); !errors.Is(err, secondErr) {
		t.Errorf("after overwrite error = %v, want %v", err, secondErr)
	}

	// Global error wins over a call error for the same event.
	globalErr := errors.New("global outage")
	recorder.SetGlobalError(globalErr)
	if err := recorder.PublishConversationCreated(ctx, conversation.ConversationCreated{
		TenantUUID: rbTenantUUID, ConversationUUID: rbConversationUUID,
	}); !errors.Is(err, globalErr) {
		t.Errorf("with both injections error = %v, want global %v", err, globalErr)
	}
	// An event with no call error also sees the global error.
	if err := recorder.PublishInboxUpdated(ctx, ws.InboxUpdated{
		TenantUUID: rbTenantUUID, InboxUUID: rbInboxUUID,
	}); !errors.Is(err, globalErr) {
		t.Errorf("PublishInboxUpdated() with global error = %v, want %v", err, globalErr)
	}

	recorder.ClearGlobalError()

	// With the global error cleared, the surviving call error still applies and
	// everything else works.
	if err := recorder.PublishConversationCreated(ctx, conversation.ConversationCreated{
		TenantUUID: rbTenantUUID, ConversationUUID: rbConversationUUID,
	}); !errors.Is(err, secondErr) {
		t.Errorf("after ClearGlobalError error = %v, want surviving call error %v", err, secondErr)
	}
	if err := recorder.PublishInboxUpdated(ctx, ws.InboxUpdated{
		TenantUUID: rbTenantUUID, InboxUUID: rbInboxUUID,
	}); err != nil {
		t.Errorf("PublishInboxUpdated() after ClearGlobalError error = %v, want nil", err)
	}

	before := len(recorder.Events())

	// Clearing an unrelated name leaves the target injection intact.
	recorder.ClearCallError(ws.EventMessageSent)
	if err := recorder.PublishConversationCreated(ctx, conversation.ConversationCreated{
		TenantUUID: rbTenantUUID, ConversationUUID: rbConversationUUID,
	}); !errors.Is(err, secondErr) {
		t.Errorf("after clearing unrelated name error = %v, want %v", err, secondErr)
	}

	recorder.ClearCallError(ws.EventConversationCreated)
	if err := recorder.PublishConversationCreated(ctx, conversation.ConversationCreated{
		TenantUUID:       rbTenantUUID,
		InboxUUID:        rbInboxUUID,
		ConversationUUID: rbConversationUUID,
		Status:           models.ConversationStatusOpen,
		CreatedAt:        rbTime,
	}); err != nil {
		t.Fatalf("PublishConversationCreated() after ClearCallError error = %v", err)
	}

	after := recorder.Events()
	if len(after) != before+1 {
		t.Fatalf("recorded %d events, want %d (cleared call error should record)", len(after), before+1)
	}
	last := after[len(after)-1]
	if last.EventName != ws.EventConversationCreated {
		t.Errorf("last event = %q, want %q", last.EventName, ws.EventConversationCreated)
	}
	if got, want := last.Channels, []string{rbInboxesChannel(), rbConversationChannel()}; !reflect.DeepEqual(got, want) {
		t.Errorf("channels after clearing = %#v, want %#v", got, want)
	}

	// Clearing a never-set name is a no-op.
	recorder.ClearCallError("never.set")
	if err := recorder.PublishInboxUpdated(ctx, ws.InboxUpdated{
		TenantUUID: rbTenantUUID, InboxUUID: rbInboxUUID,
	}); err != nil {
		t.Errorf("PublishInboxUpdated() after no-op clear error = %v", err)
	}
}

// TestRecordingBroadcasterNilErrorClearsInjection documents that passing a nil
// error removes the injection rather than storing a non-nil-nil.
func TestRecordingBroadcasterNilErrorClearsInjection(t *testing.T) {
	recorder := ws.NewRecordingBroadcaster()
	ctx := context.Background()

	recorder.SetGlobalError(errors.New("boom"))
	recorder.SetGlobalError(nil)
	if err := recorder.PublishInboxUpdated(ctx, ws.InboxUpdated{
		TenantUUID: rbTenantUUID, InboxUUID: rbInboxUUID,
	}); err != nil {
		t.Errorf("SetGlobalError(nil) did not clear injection: err = %v", err)
	}

	recorder.SetCallError(ws.EventTyping, errors.New("boom"))
	recorder.SetCallError(ws.EventTyping, nil)
	err := recorder.PublishTyping(ctx, ws.Typing{
		TenantUUID: rbTenantUUID, ConversationUUID: rbConversationUUID,
	})
	if err != nil {
		t.Fatalf("SetCallError(name, nil) did not clear injection: err = %v", err)
	}
	recorded := recorder.Events()
	if len(recorded) != 2 {
		t.Errorf("expected typing to record after nil call error, got %d events", len(recorded))
	}
}

// TestRecordingBroadcasterConcurrentUse exercises simultaneous recording,
// snapshot inspection, and error configuration. Run with -race it must be free
// of data races and must account for every successful publish.
func TestRecordingBroadcasterConcurrentUse(t *testing.T) {
	recorder := ws.NewRecordingBroadcaster()
	ctx := context.Background()

	const (
		writers  = 8
		perWrite = 25
		readers  = 4
	)

	var wg sync.WaitGroup

	// Writers: interleave three event types so call-error and global-error
	// windows are hit concurrently.
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < perWrite; i++ {
				switch (w + i) % 3 {
				case 0:
					_ = recorder.PublishInboxUpdated(ctx, ws.InboxUpdated{
						TenantUUID: rbTenantUUID,
						InboxUUID:  rbInboxUUID,
						Action:     "updated",
						UpdatedAt:  rbTime,
					})
				case 1:
					_ = recorder.PublishTyping(ctx, ws.Typing{
						TenantUUID:       rbTenantUUID,
						ConversationUUID: rbConversationUUID,
						AgentUUID:        rbAgentUUID,
						AgentKind:        models.AgentKindHuman,
						IsTyping:         i%2 == 0,
					})
				case 2:
					_ = recorder.PublishConversationUpdated(ctx, conversation.ConversationUpdated{
						TenantUUID:       rbTenantUUID,
						ConversationUUID: rbConversationUUID,
						Status:           models.ConversationStatusOpen,
						UpdatedAt:        rbTime,
					})
				}
			}
		}(w)
	}

	// Readers: take snapshots and mutate them locally.
	stop := make(chan struct{})
	var readersDone sync.WaitGroup
	for r := 0; r < readers; r++ {
		readersDone.Add(1)
		go func() {
			defer readersDone.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				snapshot := recorder.Events()
				for i := range snapshot {
					snapshot[i].EventName = strings.ToUpper(snapshot[i].EventName)
					if len(snapshot[i].Channels) > 0 {
						snapshot[i].Channels[0] = "tampered"
					}
				}
			}
		}()
	}

	// Configurators: flip global and per-call errors while writes and reads run.
	var configDone sync.WaitGroup
	for c := 0; c < 2; c++ {
		configDone.Add(1)
		go func(c int) {
			defer configDone.Done()
			transient := errors.New("transient outage")
			for i := 0; i < 60; i++ {
				if c == 0 {
					recorder.SetGlobalError(transient)
					recorder.ClearGlobalError()
					continue
				}
				recorder.SetCallError(ws.EventTyping, transient)
				recorder.ClearCallError(ws.EventTyping)
			}
		}(c)
	}

	configDone.Wait()
	wg.Wait()
	close(stop)
	readersDone.Wait()

	// After quiescence the recorder must be internally consistent: no injected
	// errors remain, every recorded event is well-formed, and total count is
	// within the number of attempted publishes.
	events := recorder.Events()
	if len(events) > writers*perWrite {
		t.Fatalf("recorded %d events, exceeds %d publish attempts", len(events), writers*perWrite)
	}

	validNames := map[string]bool{
		ws.EventInboxUpdated:         true,
		ws.EventConversationUpdated:  true,
		ws.EventTyping:               true,
		ws.EventConversationCreated:  true,
		ws.EventMessageSent:          true,
		ws.EventInternalNoteCreated:  true,
		ws.EventAvailabilityUpdated:  true,
		ws.EventAttachmentUpdated:    true,
		ws.EventMessageReceived:      true,
		ws.EventConversationAssigned: true,
	}

	for i, ev := range events {
		if !validNames[ev.EventName] {
			t.Fatalf("events[%d].EventName = %q, not a known event name (state corrupted?)", i, ev.EventName)
		}
		if len(ev.Channels) == 0 {
			t.Errorf("events[%d] (%s) recorded with no channels", i, ev.EventName)
		}
		for _, ch := range ev.Channels {
			if strings.HasPrefix(ch, "tampered") {
				t.Fatalf("events[%d] channels were mutated externally: %q", i, ch)
			}
			if !strings.HasPrefix(ch, "private-tenant.") {
				t.Errorf("events[%d] (%s) unexpected channel %q", i, ev.EventName, ch)
			}
		}
		if ev.Payload == nil {
			t.Errorf("events[%d] (%s) recorded with nil payload", i, ev.EventName)
		}
	}

	// Snapshot isolation holds after concurrent mutation attempts: no recorded
	// name may have been upper-cased or channel-overwritten by a reader.
	for i, ev := range events {
		if ev.EventName != strings.ToLower(ev.EventName) {
			t.Fatalf("events[%d].EventName = %q, mutated by a reader goroutine", i, ev.EventName)
		}
	}

	// A final clean publish proves error configuration settled in the clear state.
	if err := recorder.PublishInboxUpdated(ctx, ws.InboxUpdated{
		TenantUUID: rbTenantUUID, InboxUUID: rbInboxUUID, UpdatedAt: rbTime,
	}); err != nil {
		t.Fatalf("post-concurrency PublishInboxUpdated() error = %v", err)
	}
	final := recorder.Events()
	if len(final) != len(events)+1 {
		t.Fatalf("final snapshot has %d events, want %d", len(final), len(events)+1)
	}
	if final[len(final)-1].EventName != ws.EventInboxUpdated {
		t.Errorf("final event = %q, want %q", final[len(final)-1].EventName, ws.EventInboxUpdated)
	}
}

// TestRecordingBroadcasterFreshInstanceHasNoSharedState guards against the
// recorder keeping package-level state between instances.
func TestRecordingBroadcasterFreshInstanceHasNoSharedState(t *testing.T) {
	ctx := context.Background()

	first := ws.NewRecordingBroadcaster()
	if err := first.PublishInboxUpdated(ctx, ws.InboxUpdated{
		TenantUUID: rbTenantUUID, InboxUUID: rbInboxUUID, UpdatedAt: rbTime,
	}); err != nil {
		t.Fatalf("first.PublishInboxUpdated() error = %v", err)
	}
	first.SetGlobalError(errors.New("only on first"))

	second := ws.NewRecordingBroadcaster()
	if got := second.Events(); len(got) != 0 {
		t.Errorf("new recorder reports %d events, want 0", len(got))
	}
	if err := second.PublishInboxUpdated(ctx, ws.InboxUpdated{
		TenantUUID: rbTenantUUID, InboxUUID: rbInboxUUID, UpdatedAt: rbTime,
	}); err != nil {
		t.Errorf("new recorder inherited an injected global error: %v", err)
	}
	if got := first.Events(); len(got) != 1 {
		t.Errorf("first recorder reports %d events, want 1", len(got))
	}
}

// TestRecordingBroadcasterChannelValuesAreFullyQualified asserts recorded
// channels carry the subscriber-visible full name including the private prefix,
// matching what a live Reverb broadcast would target.
func TestRecordingBroadcasterChannelValuesAreFullyQualified(t *testing.T) {
	recorder := ws.NewRecordingBroadcaster()
	events := rbPublishAll(t, recorder)

	expected := map[string][]broadcast.Channel{
		ws.EventInboxUpdated:         {broadcast.Private("tenant." + rbTenantUUID + ".inboxes")},
		ws.EventConversationCreated:  conversationChannelsForTest(),
		ws.EventConversationUpdated:  conversationChannelsForTest(),
		ws.EventConversationAssigned: conversationChannelsForTest(),
		ws.EventMessageReceived:      conversationChannelsForTest(),
		ws.EventMessageSent:          conversationChannelsForTest(),
		ws.EventInternalNoteCreated:  {broadcast.Private("tenant." + rbTenantUUID + ".conversation." + rbConversationUUID)},
		ws.EventTyping:               {broadcast.Private("tenant." + rbTenantUUID + ".conversation." + rbConversationUUID)},
		ws.EventAvailabilityUpdated:  {broadcast.Private("tenant." + rbTenantUUID + ".inboxes")},
		ws.EventAttachmentUpdated:    conversationChannelsForTest(),
	}

	for _, ev := range events {
		wantChans, ok := expected[ev.EventName]
		if !ok {
			t.Errorf("unexpected recorded event name %q", ev.EventName)
			continue
		}
		want := make([]string, len(wantChans))
		for i, ch := range wantChans {
			want[i] = ch.String()
		}
		if !reflect.DeepEqual(ev.Channels, want) {
			t.Errorf("%s channels = %#v, want %#v", ev.EventName, ev.Channels, want)
		}
	}
}

func conversationChannelsForTest() []broadcast.Channel {
	return []broadcast.Channel{
		broadcast.Private("tenant." + rbTenantUUID + ".inboxes"),
		broadcast.Private("tenant." + rbTenantUUID + ".conversation." + rbConversationUUID),
	}
}
