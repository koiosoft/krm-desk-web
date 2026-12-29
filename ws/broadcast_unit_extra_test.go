package ws_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.laravel.com/broadcast"
	"go.laravel.com/broadcasttest"

	"app/conversation"
	"app/models"
	"app/tests"
	"app/ws"
)

// TestReverbBroadcasterPublishesExactEventNames covers all ten Broadcaster
// methods through the ReverbBroadcaster implementation and asserts the exact
// wire event name for each one.
func TestReverbBroadcasterPublishesExactEventNames(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	broadcasts := broadcasttest.New(client)
	now := time.Date(2026, 12, 23, 20, 0, 0, 0, time.UTC)

	bc := ws.NewReverbBroadcaster()
	if bc == nil {
		t.Fatal("NewReverbBroadcaster() returned nil")
	}

	if err := bc.PublishInboxUpdated(ctx, ws.InboxUpdated{
		TenantUUID: testTenantUUID,
		InboxUUID:  testInboxUUID,
		Action:     "updated",
		UpdatedAt:  now,
	}); err != nil {
		t.Fatalf("ReverbBroadcaster.PublishInboxUpdated() error = %v", err)
	}
	if err := bc.PublishConversationCreated(ctx, conversation.ConversationCreated{
		TenantUUID:       testTenantUUID,
		InboxUUID:        testInboxUUID,
		ConversationUUID: testConversationUUID,
		Channel:          models.InboxChannelEmail,
		Status:           models.ConversationStatusOpen,
		CreatedAt:        now,
	}); err != nil {
		t.Fatalf("ReverbBroadcaster.PublishConversationCreated() error = %v", err)
	}
	if err := bc.PublishConversationUpdated(ctx, conversation.ConversationUpdated{
		TenantUUID:       testTenantUUID,
		InboxUUID:        testInboxUUID,
		ConversationUUID: testConversationUUID,
		Status:           models.ConversationStatusResolved,
		UpdatedAt:        now,
	}); err != nil {
		t.Fatalf("ReverbBroadcaster.PublishConversationUpdated() error = %v", err)
	}
	if err := bc.PublishConversationAssigned(ctx, conversation.ConversationAssigned{
		TenantUUID:       testTenantUUID,
		ConversationUUID: testConversationUUID,
		AgentUUID:        testAgentUUID,
		AgentKind:        models.AgentKindAI,
		AssignedAt:       now,
	}); err != nil {
		t.Fatalf("ReverbBroadcaster.PublishConversationAssigned() error = %v", err)
	}
	if err := bc.PublishMessageReceived(ctx, conversation.MessageReceived{
		TenantUUID:       testTenantUUID,
		InboxUUID:        testInboxUUID,
		ConversationUUID: testConversationUUID,
		MessageUUID:      testMessageUUID,
		Channel:          models.InboxChannelEmail,
		Direction:        models.MessageDirectionInbound,
		SenderType:       models.MessageSenderTypeContact,
		Body:             "Hello",
		CreatedAt:        now,
	}); err != nil {
		t.Fatalf("ReverbBroadcaster.PublishMessageReceived() error = %v", err)
	}
	if err := bc.PublishMessageSent(ctx, conversation.MessageSent{
		TenantUUID:       testTenantUUID,
		InboxUUID:        testInboxUUID,
		ConversationUUID: testConversationUUID,
		MessageUUID:      testMessageUUID,
		Channel:          models.InboxChannelEmail,
		Direction:        models.MessageDirectionOutbound,
		SenderType:       models.MessageSenderTypeAgent,
		DeliveryStatus:   models.MessageDeliveryStatusSent,
		Body:             "Reply",
		CreatedAt:        now,
	}); err != nil {
		t.Fatalf("ReverbBroadcaster.PublishMessageSent() error = %v", err)
	}
	if err := bc.PublishInternalNote(ctx, ws.NewInternalNote(testTenantUUID, testConversationUUID, testInboxUUID, models.Message{
		UUID:       testMessageUUID,
		Direction:  models.MessageDirectionInternalNote,
		SenderType: models.MessageSenderTypeAgent,
		Body:       "Agent note",
		CreatedAt:  now,
	}, nil)); err != nil {
		t.Fatalf("ReverbBroadcaster.PublishInternalNote() error = %v", err)
	}
	if err := bc.PublishTyping(ctx, ws.Typing{
		TenantUUID:       testTenantUUID,
		ConversationUUID: testConversationUUID,
		AgentUUID:        testAgentUUID,
		AgentKind:        models.AgentKindHuman,
		IsTyping:         true,
	}); err != nil {
		t.Fatalf("ReverbBroadcaster.PublishTyping() error = %v", err)
	}
	if err := bc.PublishAvailabilityUpdated(ctx, ws.AvailabilityUpdated{
		TenantUUID:   testTenantUUID,
		Availability: "online",
		UpdatedAt:    now,
	}); err != nil {
		t.Fatalf("ReverbBroadcaster.PublishAvailabilityUpdated() error = %v", err)
	}
	if err := bc.PublishAttachmentUpdated(ctx, conversation.AttachmentUpdated{
		TenantUUID:       testTenantUUID,
		InboxUUID:        testInboxUUID,
		ConversationUUID: testConversationUUID,
		MessageUUID:      testMessageUUID,
		AttachmentUUID:   testAttachmentUUID,
		OriginalFilename: "voice.ogg",
		MimeType:         "application/ogg",
		SizeBytes:        2048,
		Status:           models.AttachmentStatusReady,
		UpdatedAt:        now,
	}); err != nil {
		t.Fatalf("ReverbBroadcaster.PublishAttachmentUpdated() error = %v", err)
	}

	recorded := broadcasts.Broadcasts()
	if len(recorded) != 10 {
		t.Fatalf("recorded %d broadcasts, want 10", len(recorded))
	}

	wantNames := []string{
		"inbox.updated",
		"conversation.created",
		"conversation.updated",
		"conversation.assigned",
		"message.received",
		"message.sent",
		"internal_note.created",
		"conversation.typing",
		"availability.updated",
		"attachment.updated",
	}
	for i, b := range recorded {
		if b.Name != wantNames[i] {
			t.Fatalf("broadcast[%d].Name = %q, want %q", i, b.Name, wantNames[i])
		}
	}
}

// TestBroadcastEventNameConstantsMatchWireContract pins the exported event name
// constants so a rename cannot silently change the Reverb wire contract.
func TestBroadcastEventNameConstantsMatchWireContract(t *testing.T) {
	want := map[string]string{
		ws.EventInboxUpdated:         "inbox.updated",
		ws.EventConversationCreated:  "conversation.created",
		ws.EventConversationUpdated:  "conversation.updated",
		ws.EventConversationAssigned: "conversation.assigned",
		ws.EventMessageReceived:      "message.received",
		ws.EventMessageSent:          "message.sent",
		ws.EventInternalNoteCreated:  "internal_note.created",
		ws.EventTyping:               "conversation.typing",
		ws.EventAvailabilityUpdated:  "availability.updated",
		ws.EventAttachmentUpdated:    "attachment.updated",
	}
	for got, expected := range want {
		if got != expected {
			t.Fatalf("event name constant = %q, want %q", got, expected)
		}
	}
	if len(want) != 10 {
		t.Fatalf("event name constant set has %d entries, want 10", len(want))
	}
}

// TestReverbBroadcasterChannelTemplatesUsePrivateTenantChannels asserts the
// exact private channel templates for every event, including which events fan
// out to both the tenant inbox feed and the conversation channel.
func TestReverbBroadcasterChannelTemplatesUsePrivateTenantChannels(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	broadcasts := broadcasttest.New(client)
	now := time.Date(2026, 12, 23, 20, 10, 0, 0, time.UTC)

	inboxesWire := "private-tenant." + testTenantUUID + ".inboxes"
	convWire := "private-tenant." + testTenantUUID + ".conversation." + testConversationUUID

	bc := ws.NewReverbBroadcaster()
	if err := bc.PublishInboxUpdated(ctx, ws.InboxUpdated{
		TenantUUID: testTenantUUID, InboxUUID: testInboxUUID, Action: "updated", UpdatedAt: now,
	}); err != nil {
		t.Fatalf("PublishInboxUpdated() error = %v", err)
	}
	if err := bc.PublishConversationCreated(ctx, conversation.ConversationCreated{
		TenantUUID: testTenantUUID, InboxUUID: testInboxUUID, ConversationUUID: testConversationUUID,
		Channel: models.InboxChannelEmail, Status: models.ConversationStatusOpen, CreatedAt: now,
	}); err != nil {
		t.Fatalf("PublishConversationCreated() error = %v", err)
	}
	if err := bc.PublishConversationUpdated(ctx, conversation.ConversationUpdated{
		TenantUUID: testTenantUUID, InboxUUID: testInboxUUID, ConversationUUID: testConversationUUID,
		Status: models.ConversationStatusOpen, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("PublishConversationUpdated() error = %v", err)
	}
	if err := bc.PublishConversationAssigned(ctx, conversation.ConversationAssigned{
		TenantUUID: testTenantUUID, ConversationUUID: testConversationUUID, AssignedAt: now,
	}); err != nil {
		t.Fatalf("PublishConversationAssigned() error = %v", err)
	}
	if err := bc.PublishMessageReceived(ctx, conversation.MessageReceived{
		TenantUUID: testTenantUUID, InboxUUID: testInboxUUID, ConversationUUID: testConversationUUID,
		MessageUUID: testMessageUUID, Channel: models.InboxChannelEmail,
		Direction: models.MessageDirectionInbound, SenderType: models.MessageSenderTypeContact,
		Body: "Hi", CreatedAt: now,
	}); err != nil {
		t.Fatalf("PublishMessageReceived() error = %v", err)
	}
	if err := bc.PublishMessageSent(ctx, conversation.MessageSent{
		TenantUUID: testTenantUUID, InboxUUID: testInboxUUID, ConversationUUID: testConversationUUID,
		MessageUUID: testMessageUUID, Channel: models.InboxChannelEmail,
		Direction: models.MessageDirectionOutbound, SenderType: models.MessageSenderTypeAgent,
		DeliveryStatus: models.MessageDeliveryStatusSent, Body: "Hello", CreatedAt: now,
	}); err != nil {
		t.Fatalf("PublishMessageSent() error = %v", err)
	}
	if err := bc.PublishInternalNote(ctx, ws.NewInternalNote(testTenantUUID, testConversationUUID, testInboxUUID, models.Message{
		UUID: testMessageUUID, Direction: models.MessageDirectionInternalNote,
		SenderType: models.MessageSenderTypeAgent, Body: "Note", CreatedAt: now,
	}, nil)); err != nil {
		t.Fatalf("PublishInternalNote() error = %v", err)
	}
	if err := bc.PublishTyping(ctx, ws.Typing{
		TenantUUID: testTenantUUID, ConversationUUID: testConversationUUID,
		AgentUUID: testAgentUUID, AgentKind: models.AgentKindAI, IsTyping: true,
	}); err != nil {
		t.Fatalf("PublishTyping() error = %v", err)
	}
	if err := bc.PublishAvailabilityUpdated(ctx, ws.AvailabilityUpdated{
		TenantUUID: testTenantUUID, Availability: "online", UpdatedAt: now,
	}); err != nil {
		t.Fatalf("PublishAvailabilityUpdated() error = %v", err)
	}
	if err := bc.PublishAttachmentUpdated(ctx, conversation.AttachmentUpdated{
		TenantUUID: testTenantUUID, InboxUUID: testInboxUUID, ConversationUUID: testConversationUUID,
		MessageUUID: testMessageUUID, AttachmentUUID: testAttachmentUUID,
		OriginalFilename: "voice.ogg", MimeType: "application/ogg", SizeBytes: 2048,
		Status: models.AttachmentStatusReady, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("PublishAttachmentUpdated() error = %v", err)
	}

	want := map[string][]string{
		ws.EventInboxUpdated:         {inboxesWire},
		ws.EventConversationCreated:  {inboxesWire, convWire},
		ws.EventConversationUpdated:  {inboxesWire, convWire},
		ws.EventConversationAssigned: {inboxesWire, convWire},
		ws.EventMessageReceived:      {inboxesWire, convWire},
		ws.EventMessageSent:          {inboxesWire, convWire},
		ws.EventInternalNoteCreated:  {convWire},
		ws.EventTyping:               {convWire},
		ws.EventAvailabilityUpdated:  {inboxesWire},
		ws.EventAttachmentUpdated:    {inboxesWire, convWire},
	}
	for name, wantChannels := range want {
		matched := broadcasts.Named(name)
		if len(matched) != 1 {
			t.Fatalf("named %q recorded %d broadcasts, want 1", name, len(matched))
		}
		got := make([]string, len(matched[0].Channels))
		for i, ch := range matched[0].Channels {
			got[i] = ch.String()
			if ch.Kind() != broadcast.PrivateChannel {
				t.Fatalf("%s channel %q kind = %v, want PrivateChannel", name, ch.String(), ch.Kind())
			}
		}
		if !reflect.DeepEqual(got, wantChannels) {
			t.Fatalf("%s channels = %v, want %v", name, got, wantChannels)
		}
	}
}

// TestBroadcastPayloadsUseSnakeCaseKeysOnly asserts every serialized payload key
// is snake_case, that tenant_uuid is always present, and that the typing payload
// carries the agent identity fields under snake_case names.
func TestBroadcastPayloadsUseSnakeCaseKeysOnly(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	broadcasts := broadcasttest.New(client)
	now := time.Date(2026, 12, 23, 20, 20, 0, 0, time.UTC)

	bc := ws.NewReverbBroadcaster()
	if err := bc.PublishInboxUpdated(ctx, ws.NewInboxUpdated(testTenantUUID, models.Inbox{
		ID: 901, TenantID: 101, UUID: testInboxUUID, Name: "Support", Channel: models.InboxChannelEmail,
		Category: models.InboxCategoryGeneral, IsActive: true,
	}, "updated", now)); err != nil {
		t.Fatalf("PublishInboxUpdated() error = %v", err)
	}
	if err := bc.PublishConversationAssigned(ctx, conversation.ConversationAssigned{
		TenantUUID: testTenantUUID, InboxUUID: testInboxUUID, ConversationUUID: testConversationUUID,
		AgentUUID: testAgentUUID, AgentKind: models.AgentKindAI, AssignedAt: now,
	}); err != nil {
		t.Fatalf("PublishConversationAssigned() error = %v", err)
	}
	if err := bc.PublishMessageSent(ctx, conversation.MessageSent{
		TenantUUID: testTenantUUID, InboxUUID: testInboxUUID, ConversationUUID: testConversationUUID,
		ContactUUID: testContactUUID, MessageUUID: testMessageUUID, Channel: models.InboxChannelEmail,
		Direction: models.MessageDirectionOutbound, SenderType: models.MessageSenderTypeAgent,
		AgentUUID: testAgentUUID, AgentKind: models.AgentKindHuman,
		DeliveryStatus: models.MessageDeliveryStatusSent, Body: "Hello", CreatedAt: now,
	}); err != nil {
		t.Fatalf("PublishMessageSent() error = %v", err)
	}
	if err := bc.PublishTyping(ctx, ws.Typing{
		TenantUUID: testTenantUUID, InboxUUID: testInboxUUID, ConversationUUID: testConversationUUID,
		AgentUUID: testAgentUUID, AgentKind: models.AgentKindAI, IsTyping: true, SentAt: now,
	}); err != nil {
		t.Fatalf("PublishTyping() error = %v", err)
	}

	recorded := broadcasts.Broadcasts()
	if len(recorded) != 4 {
		t.Fatalf("recorded %d broadcasts, want 4", len(recorded))
	}
	for _, b := range recorded {
		payload := b.Payload()
		if _, ok := payload["tenant_uuid"]; !ok {
			t.Fatalf("%s payload missing tenant_uuid: %#v", b.Name, payload)
		}
		for key := range payload {
			if key != strings.ToLower(key) || strings.Contains(key, "-") || hasUpperASCII(key) {
				t.Fatalf("%s payload key %q is not snake_case: %#v", b.Name, key, payload)
			}
		}
	}

	typing := broadcasts.Named(ws.EventTyping)[0].Payload()
	if typing["agent_uuid"] != testAgentUUID || typing["agent_kind"] != models.AgentKindAI {
		t.Fatalf("typing payload = %#v, want agent_uuid and agent_kind", typing)
	}
	if typing["is_typing"] != true {
		t.Fatalf("typing payload is_typing = %#v, want true", typing["is_typing"])
	}
}

func hasUpperASCII(value string) bool {
	for i := 0; i < len(value); i++ {
		if value[i] >= 'A' && value[i] <= 'Z' {
			return true
		}
	}

	return false
}

// TestBroadcastPayloadsOmitAgentUUIDWhenAgentMissingOrEmpty asserts availability
// events never fabricate an agent_uuid and never leak user_id or agent_id.
func TestBroadcastPayloadsOmitAgentUUIDWhenAgentMissingOrEmpty(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	broadcasts := broadcasttest.New(client)
	now := time.Date(2026, 12, 23, 20, 30, 0, 0, time.UTC)

	bc := ws.NewReverbBroadcaster()
	emptyAgentUUID := ""
	if err := bc.PublishAvailabilityUpdated(ctx, ws.AvailabilityUpdated{
		TenantUUID: testTenantUUID, AgentUUID: &emptyAgentUUID, Availability: "offline", UpdatedAt: now,
	}); err != nil {
		t.Fatalf("PublishAvailabilityUpdated(empty agent_uuid) error = %v", err)
	}
	if err := bc.PublishAvailabilityUpdated(ctx, ws.AvailabilityUpdated{
		TenantUUID: testTenantUUID, Availability: "away", UpdatedAt: now,
	}); err != nil {
		t.Fatalf("PublishAvailabilityUpdated(nil agent_uuid) error = %v", err)
	}

	recorded := broadcasts.Named(ws.EventAvailabilityUpdated)
	if len(recorded) != 2 {
		t.Fatalf("got %d availability broadcasts, want 2", len(recorded))
	}
	for i, b := range recorded {
		var decoded map[string]any
		if err := json.Unmarshal(b.Data, &decoded); err != nil {
			t.Fatalf("unmarshal availability[%d]: %v", i, err)
		}
		if val, exists := decoded["agent_uuid"]; exists && val != nil {
			t.Fatalf("availability[%d] agent_uuid = %v, want absent or null", i, val)
		}
		if _, exists := decoded["user_id"]; exists {
			t.Fatalf("availability[%d] must not expose user_id", i)
		}
		if _, exists := decoded["agent_id"]; exists {
			t.Fatalf("availability[%d] must not expose agent_id", i)
		}
	}
}

// TestCompatibilityPackageFunctionsPublishSameEventNamesAndChannels asserts the
// package-level compatibility helpers publish the same ten event names on the
// same channels as the ReverbBroadcaster methods.
func TestCompatibilityPackageFunctionsPublishSameEventNamesAndChannels(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	broadcasts := broadcasttest.New(client)
	now := time.Date(2026, 12, 23, 20, 40, 0, 0, time.UTC)

	if err := ws.PublishInboxUpdated(ctx, ws.InboxUpdated{
		TenantUUID: testTenantUUID, InboxUUID: testInboxUUID, Action: "updated", UpdatedAt: now,
	}); err != nil {
		t.Fatalf("ws.PublishInboxUpdated() error = %v", err)
	}
	if err := ws.PublishConversationCreated(ctx, conversation.ConversationCreated{
		TenantUUID: testTenantUUID, InboxUUID: testInboxUUID, ConversationUUID: testConversationUUID,
		Channel: models.InboxChannelEmail, Status: models.ConversationStatusOpen, CreatedAt: now,
	}); err != nil {
		t.Fatalf("ws.PublishConversationCreated() error = %v", err)
	}
	if err := ws.PublishConversationUpdated(ctx, conversation.ConversationUpdated{
		TenantUUID: testTenantUUID, InboxUUID: testInboxUUID, ConversationUUID: testConversationUUID,
		Status: models.ConversationStatusOpen, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("ws.PublishConversationUpdated() error = %v", err)
	}
	if err := ws.PublishConversationAssigned(ctx, conversation.ConversationAssigned{
		TenantUUID: testTenantUUID, ConversationUUID: testConversationUUID, AssignedAt: now,
	}); err != nil {
		t.Fatalf("ws.PublishConversationAssigned() error = %v", err)
	}
	if err := ws.PublishMessageReceived(ctx, conversation.MessageReceived{
		TenantUUID: testTenantUUID, InboxUUID: testInboxUUID, ConversationUUID: testConversationUUID,
		MessageUUID: testMessageUUID, Channel: models.InboxChannelEmail,
		Direction: models.MessageDirectionInbound, SenderType: models.MessageSenderTypeContact,
		Body: "Hi", CreatedAt: now,
	}); err != nil {
		t.Fatalf("ws.PublishMessageReceived() error = %v", err)
	}
	if err := ws.PublishMessageSent(ctx, conversation.MessageSent{
		TenantUUID: testTenantUUID, InboxUUID: testInboxUUID, ConversationUUID: testConversationUUID,
		MessageUUID: testMessageUUID, Channel: models.InboxChannelEmail,
		Direction: models.MessageDirectionOutbound, SenderType: models.MessageSenderTypeAgent,
		DeliveryStatus: models.MessageDeliveryStatusSent, Body: "Hello", CreatedAt: now,
	}); err != nil {
		t.Fatalf("ws.PublishMessageSent() error = %v", err)
	}
	if err := ws.PublishInternalNote(ctx, ws.NewInternalNote(testTenantUUID, testConversationUUID, testInboxUUID, models.Message{
		UUID: testMessageUUID, Direction: models.MessageDirectionInternalNote,
		SenderType: models.MessageSenderTypeAgent, Body: "Note", CreatedAt: now,
	}, nil)); err != nil {
		t.Fatalf("ws.PublishInternalNote() error = %v", err)
	}
	if err := ws.PublishTyping(ctx, ws.Typing{
		TenantUUID: testTenantUUID, ConversationUUID: testConversationUUID,
		AgentUUID: testAgentUUID, AgentKind: models.AgentKindAI, IsTyping: true,
	}); err != nil {
		t.Fatalf("ws.PublishTyping() error = %v", err)
	}
	if err := ws.PublishAvailabilityUpdated(ctx, ws.AvailabilityUpdated{
		TenantUUID: testTenantUUID, Availability: "online", UpdatedAt: now,
	}); err != nil {
		t.Fatalf("ws.PublishAvailabilityUpdated() error = %v", err)
	}
	if err := ws.PublishAttachmentUpdated(ctx, conversation.AttachmentUpdated{
		TenantUUID: testTenantUUID, InboxUUID: testInboxUUID, ConversationUUID: testConversationUUID,
		MessageUUID: testMessageUUID, AttachmentUUID: testAttachmentUUID,
		OriginalFilename: "voice.ogg", MimeType: "application/ogg", SizeBytes: 2048,
		Status: models.AttachmentStatusReady, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("ws.PublishAttachmentUpdated() error = %v", err)
	}

	recorded := broadcasts.Broadcasts()
	if len(recorded) != 10 {
		t.Fatalf("compat functions recorded %d broadcasts, want 10", len(recorded))
	}
	wantNames := []string{
		ws.EventInboxUpdated, ws.EventConversationCreated, ws.EventConversationUpdated,
		ws.EventConversationAssigned, ws.EventMessageReceived, ws.EventMessageSent,
		ws.EventInternalNoteCreated, ws.EventTyping, ws.EventAvailabilityUpdated,
		ws.EventAttachmentUpdated,
	}
	for i, b := range recorded {
		if b.Name != wantNames[i] {
			t.Fatalf("compat broadcast[%d].Name = %q, want %q", i, b.Name, wantNames[i])
		}
	}
}

// TestBroadcastValidationRejectsUnsafeSegmentsAndInvalidEnums asserts channel
// segment validation and enum validation reject hostile or unknown values.
func TestBroadcastValidationRejectsUnsafeSegmentsAndInvalidEnums(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	now := time.Date(2026, 12, 23, 20, 50, 0, 0, time.UTC)

	bc := ws.NewReverbBroadcaster()

	// validateChannelSegment rejects only values that would alter channel
	// structure: empty, whitespace-padded, or dot-containing. A slash is a
	// legal payload value for inbox_uuid/message_uuid (they never form part of
	// a channel name); where a segment does go into a channel name, the
	// library's broadcast.Channel.Validate enforces the Pusher character set.
	badSegments := []string{"", " ", "bad.segment", " bad"}
	for _, bad := range badSegments {
		if err := bc.PublishInboxUpdated(ctx, ws.InboxUpdated{
			TenantUUID: testTenantUUID, InboxUUID: bad, Action: "updated", UpdatedAt: now,
		}); err == nil {
			t.Fatalf("PublishInboxUpdated(inbox_uuid=%q) expected error", bad)
		}
		if err := bc.PublishMessageReceived(ctx, conversation.MessageReceived{
			TenantUUID: testTenantUUID, InboxUUID: testInboxUUID, ConversationUUID: testConversationUUID,
			MessageUUID: bad, Channel: models.InboxChannelEmail,
			Direction: models.MessageDirectionInbound, SenderType: models.MessageSenderTypeContact,
			Body: "Hi", CreatedAt: now,
		}); err == nil {
			t.Fatalf("PublishMessageReceived(message_uuid=%q) expected error", bad)
		}
	}

	if err := bc.PublishMessageReceived(ctx, conversation.MessageReceived{
		TenantUUID: testTenantUUID, InboxUUID: testInboxUUID, ConversationUUID: testConversationUUID,
		MessageUUID: testMessageUUID, Channel: models.InboxChannelEmail,
		Direction: models.MessageDirectionInternalNote, SenderType: models.MessageSenderTypeAgent,
		Body: "note", CreatedAt: now,
	}); err == nil {
		t.Fatal("expected PublishMessageReceived(internal_note) to fail")
	}

	if err := bc.PublishAttachmentUpdated(ctx, conversation.AttachmentUpdated{
		TenantUUID: testTenantUUID, InboxUUID: testInboxUUID, ConversationUUID: testConversationUUID,
		MessageUUID: testMessageUUID, AttachmentUUID: testAttachmentUUID,
		OriginalFilename: "voice.ogg", MimeType: "application/ogg", SizeBytes: 2048,
		Status: "invalid_status", UpdatedAt: now,
	}); err == nil {
		t.Fatal("expected PublishAttachmentUpdated(invalid status) to fail")
	}

	if err := bc.PublishAvailabilityUpdated(ctx, ws.AvailabilityUpdated{
		TenantUUID: testTenantUUID, Availability: "   ", UpdatedAt: now,
	}); err == nil {
		t.Fatal("expected PublishAvailabilityUpdated(blank availability) to fail")
	}

	if err := bc.PublishAvailabilityUpdated(ctx, ws.AvailabilityUpdated{
		TenantUUID: testTenantUUID, AgentKind: "bot", Availability: "online", UpdatedAt: now,
	}); err == nil {
		t.Fatal("expected PublishAvailabilityUpdated(invalid agent_kind) to fail")
	}

	if err := bc.PublishMessageSent(ctx, conversation.MessageSent{
		TenantUUID: testTenantUUID, InboxUUID: testInboxUUID, ConversationUUID: testConversationUUID,
		MessageUUID: testMessageUUID, Channel: models.InboxChannelEmail,
		Direction: models.MessageDirectionInbound, SenderType: models.MessageSenderTypeContact,
		Body: "Wrong direction", CreatedAt: now,
	}); err == nil {
		t.Fatal("expected PublishMessageSent(inbound) to fail")
	}
}

// TestTransactionalBroadcastsRejectNilAndCanceledContexts asserts a nil context
// is rejected and a canceled context surfaces context.Canceled.
func TestTransactionalBroadcastsRejectNilAndCanceledContexts(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	now := time.Date(2026, 12, 23, 21, 0, 0, 0, time.UTC)

	bc := ws.NewReverbBroadcaster()
	if err := bc.PublishInboxUpdated(nil, ws.InboxUpdated{
		TenantUUID: testTenantUUID, InboxUUID: testInboxUUID, Action: "updated", UpdatedAt: now,
	}); err == nil {
		t.Fatal("expected PublishInboxUpdated(nil ctx) to fail")
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := bc.PublishInboxUpdated(canceled, ws.InboxUpdated{
		TenantUUID: testTenantUUID, InboxUUID: testInboxUUID, Action: "updated", UpdatedAt: now,
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("PublishInboxUpdated(canceled ctx) error = %v, want context.Canceled", err)
	}
}
