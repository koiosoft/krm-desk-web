package ws_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.laravel.com/broadcast"
	"go.laravel.com/broadcasttest"
	"go.laravel.com/db"

	"app/conversation"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

const (
	testTenantUUID       = "11111111-1111-4111-8111-111111111111"
	testInboxUUID        = "22222222-2222-4222-8222-222222222222"
	testConversationUUID = "33333333-3333-4333-8333-333333333333"
	testContactUUID      = "44444444-4444-4444-8444-444444444444"
	testMessageUUID      = "55555555-5555-4555-8555-555555555555"
	testAgentUUID        = "66666666-6666-4666-8666-666666666666"
	testAttachmentUUID   = "77777777-7777-4777-8777-777777777777"
)

func TestChannelNamesProducePrivateWireChannels(t *testing.T) {
	inboxesCh, err := ws.TenantInboxesChannel(testTenantUUID)
	if err != nil {
		t.Fatalf("TenantInboxesChannel() error = %v", err)
	}
	if got, want := inboxesCh.String(), "private-tenant."+testTenantUUID+".inboxes"; got != want {
		t.Fatalf("TenantInboxesChannel().String() = %q, want %q", got, want)
	}

	convCh, err := ws.ConversationChannel(testTenantUUID, testConversationUUID)
	if err != nil {
		t.Fatalf("ConversationChannel() error = %v", err)
	}
	if got, want := convCh.String(), "private-tenant."+testTenantUUID+".conversation."+testConversationUUID; got != want {
		t.Fatalf("ConversationChannel().String() = %q, want %q", got, want)
	}

	for _, bad := range []string{"", " ", "bad.segment", "bad/segment"} {
		if _, err := ws.TenantInboxesChannel(bad); err == nil {
			t.Fatalf("expected TenantInboxesChannel(%q) to fail", bad)
		}
		if _, err := ws.ConversationChannel(testTenantUUID, bad); err == nil {
			t.Fatalf("expected ConversationChannel(%q, %q) to fail", testTenantUUID, bad)
		}
	}
}

func TestBroadcastPayloadsNeverSerializeInternalIDsOrSecrets(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	broadcasts := broadcasttest.New(client)
	now := time.Date(2026, 12, 23, 19, 0, 0, 0, time.UTC)

	secretConfig := "super-secret-encrypted-config-value"
	webhookSecret := "whsec_do_not_leak"
	accessToken := "EAAG_do_not_leak"
	appSecret := "appsec_do_not_leak"
	storagePath := "tenants/101/conversations/601/secret.ogg"
	rawLastError := "raw failure with access_token=" + accessToken
	subject := "Account question"
	extMsgID := "ext-999"
	extMediaID := "wa-media-999"
	windowExpiresAt := now.Add(24 * time.Hour)

	attModel := models.Attachment{
		ID:               777,
		TenantID:         101,
		UUID:             "88888888-8888-4888-8888-888888888888",
		ConversationID:   601,
		MessageID:        701,
		StorageDisk:      models.AttachmentStorageDiskS3,
		StoragePath:      storagePath,
		OriginalFilename: "voice.ogg",
		MimeType:         "application/ogg",
		SizeBytes:        2048,
		ExternalMediaID:  &extMediaID,
		Status:           models.AttachmentStatusReady,
		LastError:        &rawLastError,
		CreatedAt:        now,
		UpdatedAt:        now,
	}
	safeAttachments := conversation.NewAttachments([]models.Attachment{attModel})

	defaultAIAgentID := int64(801)
	inboxModel := models.Inbox{
		ID:               901,
		TenantID:         101,
		UUID:             testInboxUUID,
		Name:             "Support Email",
		Channel:          models.InboxChannelEmail,
		Category:         models.InboxCategoryGeneral,
		DefaultAIAgentID: &defaultAIAgentID,
		EncryptedConfig:  secretConfig,
		WebhookSecret:    webhookSecret,
		IsActive:         true,
	}

	agentModel := &models.Agent{
		ID:       801,
		TenantID: 101,
		UUID:     testAgentUUID,
		Kind:     models.AgentKindAI,
	}

	if err := ws.PublishInboxUpdated(ctx, ws.NewInboxUpdated(testTenantUUID, inboxModel, "updated", now)); err != nil {
		t.Fatalf("PublishInboxUpdated() error = %v", err)
	}
	if err := ws.PublishConversationCreated(ctx, conversation.ConversationCreated{
		TenantUUID:               testTenantUUID,
		InboxUUID:                testInboxUUID,
		ConversationUUID:         testConversationUUID,
		ContactUUID:              testContactUUID,
		Channel:                  models.InboxChannelWhatsApp,
		Status:                   models.ConversationStatusOpen,
		InteractionType:          models.ConversationInteractionTypeDirectMessage,
		MessagingWindowExpiresAt: &windowExpiresAt,
		Subject:                  &subject,
		AgentUUID:                testAgentUUID,
		AgentKind:                models.AgentKindHuman,
		CreatedAt:                now,
	}); err != nil {
		t.Fatalf("PublishConversationCreated() error = %v", err)
	}
	if err := ws.PublishConversationUpdated(ctx, conversation.ConversationUpdated{
		TenantUUID:               testTenantUUID,
		InboxUUID:                testInboxUUID,
		ConversationUUID:         testConversationUUID,
		ContactUUID:              testContactUUID,
		Status:                   models.ConversationStatusResolved,
		PreviousStatus:           models.ConversationStatusOpen,
		InteractionType:          models.ConversationInteractionTypeDirectMessage,
		MessagingWindowExpiresAt: &windowExpiresAt,
		Subject:                  &subject,
		AgentUUID:                testAgentUUID,
		AgentKind:                models.AgentKindAI,
		UnreadCount:              0,
		UpdatedFields:            []string{"status"},
		UpdatedAt:                now,
	}); err != nil {
		t.Fatalf("PublishConversationUpdated() error = %v", err)
	}
	if err := ws.PublishConversationAssigned(ctx, conversation.ConversationAssigned{
		TenantUUID:       testTenantUUID,
		InboxUUID:        testInboxUUID,
		ConversationUUID: testConversationUUID,
		AgentUUID:        testAgentUUID,
		AgentKind:        models.AgentKindAI,
		AssignedAt:       now,
	}); err != nil {
		t.Fatalf("PublishConversationAssigned() error = %v", err)
	}
	if err := ws.PublishMessageReceived(ctx, conversation.MessageReceived{
		TenantUUID:               testTenantUUID,
		InboxUUID:                testInboxUUID,
		ConversationUUID:         testConversationUUID,
		ContactUUID:              testContactUUID,
		MessageUUID:              testMessageUUID,
		Channel:                  models.InboxChannelWhatsApp,
		Direction:                models.MessageDirectionInbound,
		SenderType:               models.MessageSenderTypeContact,
		Body:                     "Hello",
		ExternalMessageID:        &extMsgID,
		InteractionType:          models.ConversationInteractionTypeDirectMessage,
		MessagingWindowExpiresAt: &windowExpiresAt,
		UnreadCount:              3,
		Attachments:              safeAttachments,
		CreatedAt:                now,
	}); err != nil {
		t.Fatalf("PublishMessageReceived() error = %v", err)
	}
	if err := ws.PublishMessageSent(ctx, conversation.MessageSent{
		TenantUUID:               testTenantUUID,
		InboxUUID:                testInboxUUID,
		ConversationUUID:         testConversationUUID,
		ContactUUID:              testContactUUID,
		MessageUUID:              testMessageUUID,
		Channel:                  models.InboxChannelWhatsApp,
		Direction:                models.MessageDirectionOutbound,
		SenderType:               models.MessageSenderTypeAgent,
		AgentUUID:                testAgentUUID,
		AgentKind:                models.AgentKindHuman,
		DeliveryStatus:           models.MessageDeliveryStatusSent,
		Body:                     "Reply",
		ExternalMessageID:        &extMsgID,
		InteractionType:          models.ConversationInteractionTypeDirectMessage,
		MessagingWindowExpiresAt: &windowExpiresAt,
		Attachments:              safeAttachments,
		CreatedAt:                now,
	}); err != nil {
		t.Fatalf("PublishMessageSent() error = %v", err)
	}
	if err := ws.PublishInternalNote(ctx, ws.NewInternalNote(testTenantUUID, testConversationUUID, testInboxUUID, models.Message{
		ID:             701,
		TenantID:       101,
		ConversationID: 601,
		UUID:           testMessageUUID,
		Direction:      models.MessageDirectionInternalNote,
		SenderType:     models.MessageSenderTypeAgent,
		Body:           "Private note for teammates",
		CreatedAt:      now,
	}, agentModel, attModel)); err != nil {
		t.Fatalf("PublishInternalNote() error = %v", err)
	}
	if err := ws.PublishTyping(ctx, ws.Typing{
		TenantUUID:       testTenantUUID,
		InboxUUID:        testInboxUUID,
		ConversationUUID: testConversationUUID,
		AgentUUID:        testAgentUUID,
		AgentKind:        models.AgentKindAI,
		IsTyping:         true,
		SentAt:           now,
	}); err != nil {
		t.Fatalf("PublishTyping() error = %v", err)
	}
	if err := ws.PublishAvailabilityUpdated(ctx, ws.NewAvailabilityUpdated(testTenantUUID, models.TenantUser{
		ID:           501,
		TenantID:     101,
		UserID:       401,
		Availability: "online",
	}, agentModel, now)); err != nil {
		t.Fatalf("PublishAvailabilityUpdated() error = %v", err)
	}
	if err := ws.PublishAttachmentUpdated(ctx, conversation.AttachmentUpdated{
		TenantUUID:       testTenantUUID,
		InboxUUID:        testInboxUUID,
		ConversationUUID: testConversationUUID,
		MessageUUID:      testMessageUUID,
		AttachmentUUID:   "77777777-7777-4777-8777-777777777777",
		OriginalFilename: "voice.ogg",
		MimeType:         "application/ogg",
		SizeBytes:        2048,
		ExternalMediaID:  &extMediaID,
		Status:           models.AttachmentStatusReady,
		UpdatedAt:        now,
	}); err != nil {
		t.Fatalf("PublishAttachmentUpdated() error = %v", err)
	}

	recorded := broadcasts.Broadcasts()
	if len(recorded) != 10 {
		t.Fatalf("recorded %d broadcasts, want 10", len(recorded))
	}

	inboxesWire := "private-tenant." + testTenantUUID + ".inboxes"
	convWire := "private-tenant." + testTenantUUID + ".conversation." + testConversationUUID
	wantChannels := map[string][]string{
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

	forbiddenKeys := map[string]bool{
		"id": true, "tenant_id": true, "inbox_id": true, "conversation_id": true,
		"contact_id": true, "sender_agent_id": true, "assigned_agent_id": true,
		"agent_id": true, "user_id": true, "attachment_id": true, "message_id": true,
		"default_ai_agent_id": true, "ai_provider_id": true, "ai_profile_id": true,
		"primary_model_id": true, "decision_model_id": true, "embedding_model_id": true,
		"collection_id": true, "item_id": true, "chunk_id": true,
		"storage_path": true, "storage_disk": true, "last_error": true,
		"encrypted_config": true, "encrypted_api_key": true, "api_key": true, "extra_headers": true,
		"access_token": true, "app_secret": true, "webhook_secret": true,
		"embedding": true, "embeddings": true, "embedding_model": true, "retrieved_chunks": true,
		"knowledge_collections": true, "knowledge_items": true, "knowledge_chunks": true,
	}
	forbiddenFields := []string{
		"ID", "TenantID", "InboxID", "ConversationID", "ContactID", "SenderAgentID",
		"AssignedAgentID", "AgentID", "UserID", "AttachmentID", "MessageID",
		"DefaultAIAgentID", "AIProviderID", "AIProfileID", "PrimaryModelID", "DecisionModelID",
		"EmbeddingModelID", "CollectionID", "ItemID", "ChunkID",
		"StoragePath", "StorageDisk", "LastError", "EncryptedConfig", "EncryptedAPIKey",
		"APIKey", "ExtraHeaders", "AccessToken", "AppSecret", "WebhookSecret",
		"Embedding", "Embeddings", "EmbeddingModel", "RetrievedChunks",
		"KnowledgeCollections", "KnowledgeItems", "KnowledgeChunks",
	}

	for _, b := range recorded {
		typ := reflect.TypeOf(b.Event)
		for _, field := range forbiddenFields {
			if _, ok := typ.FieldByName(field); ok {
				t.Fatalf("%s must not expose struct field %s", typ.Name(), field)
			}
		}

		expectedChs := wantChannels[b.Name]
		gotChs := make([]string, len(b.Channels))
		for i, ch := range b.Channels {
			gotChs[i] = ch.String()
		}
		if !reflect.DeepEqual(gotChs, expectedChs) {
			t.Fatalf("%s channels = %v, want %v", b.Name, gotChs, expectedChs)
		}

		raw := string(b.Data)
		for _, secret := range []string{secretConfig, webhookSecret, accessToken, appSecret, storagePath, rawLastError} {
			if strings.Contains(raw, secret) {
				t.Fatalf("%s leaked sensitive value %q in payload: %s", typ.Name(), secret, raw)
			}
		}

		payload := b.Payload()
		assertNoForbiddenBroadcastKeys(t, typ.Name(), payload, forbiddenKeys, raw)
		if payload["tenant_uuid"] != testTenantUUID {
			t.Fatalf("%s payload missing tenant_uuid=%q: %s", typ.Name(), testTenantUUID, raw)
		}
	}

	convUpdatedPayload := broadcasts.Named(ws.EventConversationUpdated)[0].Payload()
	if got, ok := convUpdatedPayload["unread_count"]; !ok || got != float64(0) {
		t.Fatalf("conversation.updated unread_count = %#v (present=%v), want 0", got, ok)
	}

	msgReceivedPayload := broadcasts.Named(ws.EventMessageReceived)[0].Payload()
	if got, ok := msgReceivedPayload["unread_count"]; !ok || got != float64(3) {
		t.Fatalf("message.received unread_count = %#v (present=%v), want 3", got, ok)
	}
	if msgReceivedPayload["interaction_type"] != models.ConversationInteractionTypeDirectMessage {
		t.Fatalf("message.received interaction_type = %v", msgReceivedPayload["interaction_type"])
	}
	if _, ok := msgReceivedPayload["messaging_window_expires_at"].(string); !ok {
		t.Fatalf("message.received missing messaging_window_expires_at: %#v", msgReceivedPayload)
	}
	atts, ok := msgReceivedPayload["attachments"].([]any)
	if !ok || len(atts) != 1 {
		t.Fatalf("message.received attachments = %#v, want 1 item", msgReceivedPayload["attachments"])
	}
	attMap := atts[0].(map[string]any)
	if attMap["uuid"] != attModel.UUID || attMap["original_filename"] != "voice.ogg" || attMap["status"] != models.AttachmentStatusReady {
		t.Fatalf("unexpected attachment metadata in message.received: %#v", attMap)
	}

	if err := ws.PublishMessageReceived(ctx, conversation.MessageReceived{
		TenantUUID:       testTenantUUID,
		InboxUUID:        testInboxUUID,
		ConversationUUID: testConversationUUID,
		MessageUUID:      testMessageUUID,
		Channel:          models.InboxChannelWhatsApp,
		Direction:        models.MessageDirectionInbound,
		SenderType:       models.MessageSenderTypeContact,
		Body:             "Invalid",
		InteractionType:  "invalid_type",
		CreatedAt:        now,
	}); err == nil {
		t.Fatal("expected PublishMessageReceived with invalid interaction_type to fail")
	}
	if err := ws.PublishMessageSent(ctx, conversation.MessageSent{
		TenantUUID:       testTenantUUID,
		InboxUUID:        testInboxUUID,
		ConversationUUID: testConversationUUID,
		MessageUUID:      testMessageUUID,
		Channel:          models.InboxChannelWhatsApp,
		Direction:        models.MessageDirectionOutbound,
		SenderType:       models.MessageSenderTypeAgent,
		DeliveryStatus:   models.MessageDeliveryStatusSent,
		Body:             "Invalid attachment",
		Attachments: []conversation.Attachment{{
			UUID:   "bad.uuid",
			Status: models.AttachmentStatusReady,
		}},
		CreatedAt: now,
	}); err == nil {
		t.Fatal("expected PublishMessageSent with invalid attachment uuid to fail")
	}
}

func assertNoForbiddenBroadcastKeys(t *testing.T, eventName string, value any, forbiddenKeys map[string]bool, raw string) {
	t.Helper()

	switch v := value.(type) {
	case map[string]any:
		for k, item := range v {
			if forbiddenKeys[k] {
				t.Fatalf("%s payload must not contain key %q: %s", eventName, k, raw)
			}
			assertNoForbiddenBroadcastKeys(t, eventName, item, forbiddenKeys, raw)
		}
	case []any:
		for _, item := range v {
			assertNoForbiddenBroadcastKeys(t, eventName, item, forbiddenKeys, raw)
		}
	}
}

func TestInternalNotesRouteOnlyToInternalAgentConversationChannel(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	broadcasts := broadcasttest.New(client)
	now := time.Date(2026, 12, 23, 19, 5, 0, 0, time.UTC)

	note := ws.NewInternalNote(testTenantUUID, testConversationUUID, testInboxUUID, models.Message{
		ID:         701,
		TenantID:   101,
		UUID:       testMessageUUID,
		Direction:  models.MessageDirectionInternalNote,
		SenderType: models.MessageSenderTypeAgent,
		Body:       "Escalate to billing team",
		CreatedAt:  now,
	}, &models.Agent{
		ID:   801,
		UUID: testAgentUUID,
		Kind: models.AgentKindHuman,
	})

	if err := ws.PublishInternalNote(ctx, note); err != nil {
		t.Fatalf("PublishInternalNote() error = %v", err)
	}

	if err := ws.PublishMessageSent(ctx, conversation.MessageSent{
		TenantUUID:       testTenantUUID,
		InboxUUID:        testInboxUUID,
		ConversationUUID: testConversationUUID,
		MessageUUID:      testMessageUUID,
		Channel:          models.InboxChannelWhatsApp,
		Direction:        models.MessageDirectionInternalNote,
		SenderType:       models.MessageSenderTypeAgent,
		AgentUUID:        testAgentUUID,
		AgentKind:        models.AgentKindHuman,
		DeliveryStatus:   models.MessageDeliveryStatusSent,
		Body:             "Another internal note",
		CreatedAt:        now,
	}); err != nil {
		t.Fatalf("PublishMessageSent(internal_note) error = %v", err)
	}

	badNote := note
	badNote.Direction = models.MessageDirectionOutbound
	if err := ws.PublishInternalNote(ctx, badNote); err == nil {
		t.Fatal("expected PublishInternalNote to reject non-internal-note direction")
	}
	if err := ws.PublishMessageSent(ctx, conversation.MessageSent{
		TenantUUID:       testTenantUUID,
		InboxUUID:        testInboxUUID,
		ConversationUUID: testConversationUUID,
		MessageUUID:      testMessageUUID,
		Channel:          models.InboxChannelWhatsApp,
		Direction:        models.MessageDirectionInbound,
		SenderType:       models.MessageSenderTypeContact,
		Body:             "Invalid direction",
		CreatedAt:        now,
	}); err == nil {
		t.Fatal("expected PublishMessageSent to reject inbound direction")
	}

	wantChannel := "private-tenant." + testTenantUUID + ".conversation." + testConversationUUID
	all := broadcasts.Broadcasts()
	if len(all) != 2 {
		t.Fatalf("got %d broadcasts, want 2", len(all))
	}
	for i, b := range all {
		if len(b.Channels) != 1 || b.Channels[0].String() != wantChannel {
			t.Fatalf("broadcast[%d] channels = %v, want [%s]", i, b.Channels, wantChannel)
		}
		if b.Payload()["direction"] != models.MessageDirectionInternalNote {
			t.Fatalf("broadcast[%d] direction = %v, want %q", i, b.Payload()["direction"], models.MessageDirectionInternalNote)
		}
	}
}

func TestEphemeralTypingEventsPublishImmediatelyWithAgentIdentity(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	broadcasts := broadcasttest.New(client)
	now := time.Date(2026, 12, 23, 19, 10, 0, 0, time.UTC)

	err := db.Transaction(ctx, func(txCtx context.Context) error {
		return ws.PublishTyping(broadcast.ExceptSocket(txCtx, "123.456"), ws.Typing{
			TenantUUID:       testTenantUUID,
			ConversationUUID: testConversationUUID,
			AgentUUID:        testAgentUUID,
			AgentKind:        models.AgentKindAI,
			IsTyping:         true,
			SentAt:           now,
		})
	})
	if err != nil {
		t.Fatalf("PublishTyping() inside tx error = %v", err)
	}

	broadcasts.AssertBroadcasted(func(ev ws.Typing, b broadcasttest.Broadcast) bool {
		payload := b.Payload()
		return !b.Queued &&
			b.Socket == "123.456" &&
			b.Name == ws.EventTyping &&
			len(b.Channels) == 1 &&
			b.Channels[0].String() == "private-tenant."+testTenantUUID+".conversation."+testConversationUUID &&
			payload["agent_uuid"] == testAgentUUID &&
			payload["agent_kind"] == models.AgentKindAI &&
			payload["is_typing"] == true
	})

	if err := ws.PublishTyping(ctx, ws.Typing{
		TenantUUID:       testTenantUUID,
		ConversationUUID: testConversationUUID,
		AgentUUID:        "",
		AgentKind:        models.AgentKindHuman,
		IsTyping:         true,
	}); err == nil {
		t.Fatal("expected PublishTyping without agent_uuid to fail")
	}
	if err := ws.PublishTyping(ctx, ws.Typing{
		TenantUUID:       testTenantUUID,
		ConversationUUID: testConversationUUID,
		AgentUUID:        testAgentUUID,
		AgentKind:        "bot",
		IsTyping:         true,
	}); err == nil {
		t.Fatal("expected PublishTyping with invalid agent_kind to fail")
	}
}

// TestAvailabilityEventsAllowMissingAgentRow asserts the availability contract
// without requiring a persisted agent row: a tenant member with no agents row
// still publishes to the tenant inbox feed, and an empty agent_uuid collapses to
// null rather than surfacing internal user_id or agent_id identifiers.
func TestAvailabilityEventsAllowMissingAgentRow(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	broadcasts := broadcasttest.New(client)
	now := time.Date(2026, 12, 23, 19, 15, 0, 0, time.UTC)

	memberOnly := models.TenantUser{
		ID:           10,
		TenantID:     1,
		UserID:       99,
		Role:         "admin",
		Availability: "away",
	}

	if err := ws.PublishAvailabilityUpdated(ctx, ws.NewAvailabilityUpdated(testTenantUUID, memberOnly, nil, now)); err != nil {
		t.Fatalf("PublishAvailabilityUpdated(memberOnly) error = %v", err)
	}

	emptyAgentUUID := ""
	if err := ws.PublishAvailabilityUpdated(ctx, ws.AvailabilityUpdated{
		TenantUUID:   testTenantUUID,
		AgentUUID:    &emptyAgentUUID,
		Availability: "offline",
		UpdatedAt:    now,
	}); err != nil {
		t.Fatalf("PublishAvailabilityUpdated(emptyAgentUUID) error = %v", err)
	}

	recorded := broadcasts.Named(ws.EventAvailabilityUpdated)
	if len(recorded) != 2 {
		t.Fatalf("got %d availability broadcasts, want 2", len(recorded))
	}

	for i, b := range recorded {
		if len(b.Channels) != 1 || b.Channels[0].String() != "private-tenant."+testTenantUUID+".inboxes" {
			t.Fatalf("availability[%d] channels = %v, want private-tenant.%s.inboxes", i, b.Channels, testTenantUUID)
		}
		var decoded map[string]any
		if err := json.Unmarshal(b.Data, &decoded); err != nil {
			t.Fatalf("unmarshal availability[%d]: %v", i, err)
		}
		if val, exists := decoded["agent_uuid"]; exists && val != nil {
			t.Fatalf("availability[%d] expected agent_uuid absent or null, got %v", i, val)
		}
		if _, hasUserID := decoded["user_id"]; hasUserID {
			t.Fatalf("availability[%d] must not expose user_id", i)
		}
		if _, hasAgentID := decoded["agent_id"]; hasAgentID {
			t.Fatalf("availability[%d] must not expose agent_id", i)
		}
	}
}

func TestTransactionalBroadcastsRequireCommit(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	broadcasts := broadcasttest.New(client)
	now := time.Date(2026, 12, 23, 19, 20, 0, 0, time.UTC)

	err := db.Transaction(ctx, func(txCtx context.Context) error {
		inboxErr := ws.PublishInboxUpdated(txCtx, ws.InboxUpdated{
			TenantUUID: testTenantUUID,
			InboxUUID:  testInboxUUID,
			Action:     "updated",
			UpdatedAt:  now,
		})
		if !errors.Is(inboxErr, ws.ErrUncommittedTransaction) {
			t.Fatalf("PublishInboxUpdated inside tx error = %v, want ErrUncommittedTransaction", inboxErr)
		}

		availErr := ws.PublishAvailabilityUpdated(txCtx, ws.AvailabilityUpdated{
			TenantUUID:   testTenantUUID,
			Availability: "online",
			UpdatedAt:    now,
		})
		if !errors.Is(availErr, ws.ErrUncommittedTransaction) {
			t.Fatalf("PublishAvailabilityUpdated inside tx error = %v, want ErrUncommittedTransaction", availErr)
		}

		noteErr := ws.PublishInternalNote(txCtx, ws.InternalNote{
			TenantUUID:       testTenantUUID,
			ConversationUUID: testConversationUUID,
			MessageUUID:      testMessageUUID,
			Body:             "Uncommitted note",
			CreatedAt:        now,
		})
		if !errors.Is(noteErr, ws.ErrUncommittedTransaction) {
			t.Fatalf("PublishInternalNote inside tx error = %v, want ErrUncommittedTransaction", noteErr)
		}

		for name, txErr := range map[string]error{
			"PublishConversationCreated": ws.PublishConversationCreated(txCtx, conversation.ConversationCreated{
				TenantUUID:       testTenantUUID,
				InboxUUID:        testInboxUUID,
				ConversationUUID: testConversationUUID,
				Channel:          models.InboxChannelEmail,
				Status:           models.ConversationStatusOpen,
				CreatedAt:        now,
			}),
			"PublishConversationUpdated": ws.PublishConversationUpdated(txCtx, conversation.ConversationUpdated{
				TenantUUID:       testTenantUUID,
				InboxUUID:        testInboxUUID,
				ConversationUUID: testConversationUUID,
				Status:           models.ConversationStatusOpen,
				UpdatedAt:        now,
			}),
			"PublishConversationAssigned": ws.PublishConversationAssigned(txCtx, conversation.ConversationAssigned{
				TenantUUID:       testTenantUUID,
				ConversationUUID: testConversationUUID,
				AssignedAt:       now,
			}),
			"PublishMessageReceived": ws.PublishMessageReceived(txCtx, conversation.MessageReceived{
				TenantUUID:       testTenantUUID,
				InboxUUID:        testInboxUUID,
				ConversationUUID: testConversationUUID,
				MessageUUID:      testMessageUUID,
				Channel:          models.InboxChannelEmail,
				Direction:        models.MessageDirectionInbound,
				SenderType:       models.MessageSenderTypeContact,
				Body:             "Hi",
				CreatedAt:        now,
			}),
			"PublishMessageSent": ws.PublishMessageSent(txCtx, conversation.MessageSent{
				TenantUUID:       testTenantUUID,
				InboxUUID:        testInboxUUID,
				ConversationUUID: testConversationUUID,
				MessageUUID:      testMessageUUID,
				Channel:          models.InboxChannelEmail,
				Direction:        models.MessageDirectionOutbound,
				SenderType:       models.MessageSenderTypeAgent,
				DeliveryStatus:   models.MessageDeliveryStatusSent,
				Body:             "Hello",
				CreatedAt:        now,
			}),
			"PublishAttachmentUpdated": ws.PublishAttachmentUpdated(txCtx, conversation.AttachmentUpdated{
				TenantUUID:       testTenantUUID,
				InboxUUID:        testInboxUUID,
				ConversationUUID: testConversationUUID,
				MessageUUID:      testMessageUUID,
				AttachmentUUID:   "77777777-7777-4777-8777-777777777777",
				OriginalFilename: "voice.ogg",
				MimeType:         "application/ogg",
				SizeBytes:        2048,
				Status:           models.AttachmentStatusReady,
				UpdatedAt:        now,
			}),
		} {
			if !errors.Is(txErr, ws.ErrUncommittedTransaction) {
				t.Fatalf("%s inside tx error = %v, want ErrUncommittedTransaction", name, txErr)
			}
		}

		return errors.New("rollback")
	})
	if err == nil {
		t.Fatal("expected rollback error")
	}
	broadcasts.AssertNothingBroadcasted()

	// Rolled-back AfterCommit callbacks must not publish.
	_ = db.Transaction(ctx, func(txCtx context.Context) error {
		if err := services.AfterCommit(txCtx, func(afterCtx context.Context) error {
			return ws.PublishInboxUpdated(afterCtx, ws.InboxUpdated{
				TenantUUID: testTenantUUID,
				InboxUUID:  testInboxUUID,
				Action:     "created",
				UpdatedAt:  now,
			})
		}); err != nil {
			return err
		}

		return errors.New("force rollback")
	})
	broadcasts.AssertNothingBroadcasted()

	// Committed AfterCommit callbacks publish with Queued=true.
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		return services.AfterCommit(txCtx, func(afterCtx context.Context) error {
			return ws.PublishInboxUpdated(afterCtx, ws.InboxUpdated{
				TenantUUID: testTenantUUID,
				InboxUUID:  testInboxUUID,
				Action:     "created",
				UpdatedAt:  now,
			})
		})
	}); err != nil {
		t.Fatalf("committed transaction failed: %v", err)
	}

	broadcasts.AssertBroadcasted(func(ev ws.InboxUpdated, b broadcasttest.Broadcast) bool {
		return b.Queued &&
			ev.TenantUUID == testTenantUUID &&
			ev.InboxUUID == testInboxUUID &&
			ev.Action == "created"
	})
}

// TestReverbBroadcasterDispatchesTransportContractForAllTenEvents drives the
// ReverbBroadcaster directly — the adapter ws.DefaultBroadcaster() returns —
// and asserts that every broadcast reaches the framework broadcast transport as
// a well-formed Message: exact wire event name, the fully qualified private
// channel set, a JSON object payload tagged snake_case, and none of the
// internal identifiers or secrets. It proves the adapter dispatches the existing
// transport contract without a live Reverb service: tests.New(t) pins
// BROADCAST_CONNECTION to a non-Reverb driver and broadcasttest.New installs the
// fake connection that replaces it, so no Reverb HTTP call can be made.
func TestReverbBroadcasterDispatchesTransportContractForAllTenEvents(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	broadcasts := broadcasttest.New(client)
	now := time.Date(2026, 12, 29, 17, 5, 0, 0, time.UTC)

	bc := ws.DefaultBroadcaster()
	if _, ok := bc.(*ws.ReverbBroadcaster); !ok {
		t.Fatalf("ws.DefaultBroadcaster() = %T, want *ws.ReverbBroadcaster", bc)
	}
	// Guard: a live Reverb transport would make the assertions below depend on an
	// external service. tests.New(t) sets BROADCAST_CONNECTION to a non-Reverb
	// driver and broadcasttest.New installs the fake connection that stands in
	// for it, so the adapter must be dispatching entirely offline here.
	if driver := os.Getenv("BROADCAST_CONNECTION"); driver == "reverb" {
		t.Fatalf("BROADCAST_CONNECTION = %q: this case must not require a live Reverb service", driver)
	}

	subject := "Transport contract"
	extMsgID := "ext-transport-1"
	extMediaID := "wa-media-transport-1"
	windowExpiresAt := now.Add(24 * time.Hour)
	secretConfig := "super-secret-encrypted-config-value"
	webhookSecret := "whsec_do_not_leak"
	storagePath := "tenants/101/conversations/601/secret.ogg"
	rawLastError := "raw failure with access_token=EAAG_do_not_leak"

	inboxModel := models.Inbox{
		ID:              901,
		TenantID:        101,
		UUID:            testInboxUUID,
		Name:            "Support Email",
		Channel:         models.InboxChannelEmail,
		Category:        models.InboxCategoryGeneral,
		EncryptedConfig: secretConfig,
		WebhookSecret:   webhookSecret,
		IsActive:        true,
	}
	attModel := models.Attachment{
		ID:               777,
		TenantID:         101,
		UUID:             testAttachmentUUID,
		ConversationID:   601,
		MessageID:        701,
		StorageDisk:      models.AttachmentStorageDiskS3,
		StoragePath:      storagePath,
		OriginalFilename: "voice.ogg",
		MimeType:         "application/ogg",
		SizeBytes:        2048,
		ExternalMediaID:  &extMediaID,
		Status:           models.AttachmentStatusReady,
		LastError:        &rawLastError,
		CreatedAt:        now,
		UpdatedAt:        now,
	}
	calls := []struct {
		name string
		fn   func() error
	}{
		{"PublishInboxUpdated", func() error {
			return bc.PublishInboxUpdated(ctx, ws.NewInboxUpdated(testTenantUUID, inboxModel, "updated", now))
		}},
		{"PublishConversationCreated", func() error {
			return bc.PublishConversationCreated(ctx, conversation.ConversationCreated{
				TenantUUID:               testTenantUUID,
				InboxUUID:                testInboxUUID,
				ConversationUUID:         testConversationUUID,
				ContactUUID:              testContactUUID,
				Channel:                  models.InboxChannelWhatsApp,
				Status:                   models.ConversationStatusOpen,
				InteractionType:          models.ConversationInteractionTypeDirectMessage,
				MessagingWindowExpiresAt: &windowExpiresAt,
				Subject:                  &subject,
				AgentUUID:                testAgentUUID,
				AgentKind:                models.AgentKindHuman,
				CreatedAt:                now,
			})
		}},
		{"PublishConversationUpdated", func() error {
			return bc.PublishConversationUpdated(ctx, conversation.ConversationUpdated{
				TenantUUID:               testTenantUUID,
				InboxUUID:                testInboxUUID,
				ConversationUUID:         testConversationUUID,
				ContactUUID:              testContactUUID,
				Status:                   models.ConversationStatusResolved,
				PreviousStatus:           models.ConversationStatusOpen,
				InteractionType:          models.ConversationInteractionTypeDirectMessage,
				MessagingWindowExpiresAt: &windowExpiresAt,
				Subject:                  &subject,
				AgentUUID:                testAgentUUID,
				AgentKind:                models.AgentKindAI,
				UnreadCount:              2,
				UpdatedFields:            []string{"status"},
				UpdatedAt:                now,
			})
		}},
		{"PublishConversationAssigned", func() error {
			return bc.PublishConversationAssigned(ctx, conversation.ConversationAssigned{
				TenantUUID:       testTenantUUID,
				InboxUUID:        testInboxUUID,
				ConversationUUID: testConversationUUID,
				AgentUUID:        testAgentUUID,
				AgentKind:        models.AgentKindAI,
				AssignedAt:       now,
			})
		}},
		{"PublishMessageReceived", func() error {
			return bc.PublishMessageReceived(ctx, conversation.MessageReceived{
				TenantUUID:               testTenantUUID,
				InboxUUID:                testInboxUUID,
				ConversationUUID:         testConversationUUID,
				ContactUUID:              testContactUUID,
				MessageUUID:              testMessageUUID,
				Channel:                  models.InboxChannelWhatsApp,
				Direction:                models.MessageDirectionInbound,
				SenderType:               models.MessageSenderTypeContact,
				Body:                     "Hello",
				ExternalMessageID:        &extMsgID,
				InteractionType:          models.ConversationInteractionTypeDirectMessage,
				MessagingWindowExpiresAt: &windowExpiresAt,
				UnreadCount:              0,
				Attachments:              conversation.NewAttachments([]models.Attachment{attModel}),
				CreatedAt:                now,
			})
		}},
		{"PublishMessageSent", func() error {
			return bc.PublishMessageSent(ctx, conversation.MessageSent{
				TenantUUID:               testTenantUUID,
				InboxUUID:                testInboxUUID,
				ConversationUUID:         testConversationUUID,
				ContactUUID:              testContactUUID,
				MessageUUID:              testMessageUUID,
				Channel:                  models.InboxChannelWhatsApp,
				Direction:                models.MessageDirectionOutbound,
				SenderType:               models.MessageSenderTypeAgent,
				AgentUUID:                testAgentUUID,
				AgentKind:                models.AgentKindHuman,
				DeliveryStatus:           models.MessageDeliveryStatusSent,
				Body:                     "Reply",
				ExternalMessageID:        &extMsgID,
				InteractionType:          models.ConversationInteractionTypeDirectMessage,
				MessagingWindowExpiresAt: &windowExpiresAt,
				Attachments:              conversation.NewAttachments([]models.Attachment{attModel}),
				CreatedAt:                now,
			})
		}},
		{"PublishInternalNote", func() error {
			return bc.PublishInternalNote(ctx, ws.NewInternalNote(testTenantUUID, testConversationUUID, testInboxUUID, models.Message{
				ID:             701,
				TenantID:       101,
				ConversationID: 601,
				UUID:           testMessageUUID,
				Direction:      models.MessageDirectionInternalNote,
				SenderType:     models.MessageSenderTypeAgent,
				Body:           "Private note for teammates",
				CreatedAt:      now,
			}, &models.Agent{ID: 801, TenantID: 101, UUID: testAgentUUID, Kind: models.AgentKindAI}, attModel))
		}},
		{"PublishTyping", func() error {
			return bc.PublishTyping(ctx, ws.Typing{
				TenantUUID:       testTenantUUID,
				InboxUUID:        testInboxUUID,
				ConversationUUID: testConversationUUID,
				AgentUUID:        testAgentUUID,
				AgentKind:        models.AgentKindAI,
				IsTyping:         true,
				SentAt:           now,
			})
		}},
		{"PublishAvailabilityUpdated", func() error {
			return bc.PublishAvailabilityUpdated(ctx, ws.NewAvailabilityUpdated(testTenantUUID, models.TenantUser{
				ID:           501,
				TenantID:     101,
				UserID:       401,
				Availability: "online",
			}, &models.Agent{ID: 801, TenantID: 101, UUID: testAgentUUID, Kind: models.AgentKindAI}, now))
		}},
		{"PublishAttachmentUpdated", func() error {
			return bc.PublishAttachmentUpdated(ctx, conversation.AttachmentUpdated{
				TenantUUID:       testTenantUUID,
				InboxUUID:        testInboxUUID,
				ConversationUUID: testConversationUUID,
				MessageUUID:      testMessageUUID,
				AttachmentUUID:   testAttachmentUUID,
				OriginalFilename: "voice.ogg",
				MimeType:         "application/ogg",
				SizeBytes:        2048,
				ExternalMediaID:  &extMediaID,
				Status:           models.AttachmentStatusReady,
				UpdatedAt:        now,
			})
		}},
	}

	for _, c := range calls {
		if err := c.fn(); err != nil {
			t.Fatalf("ReverbBroadcaster.%s() error = %v", c.name, err)
		}
	}

	recorded := broadcasts.Broadcasts()
	if len(recorded) != len(calls) {
		t.Fatalf("transport recorded %d broadcasts, want %d; recorded: %v", len(recorded), len(calls), recordedNames(recorded))
	}

	inboxesWire := "private-tenant." + testTenantUUID + ".inboxes"
	convWire := "private-tenant." + testTenantUUID + ".conversation." + testConversationUUID
	wantNames := []string{
		ws.EventInboxUpdated,
		ws.EventConversationCreated,
		ws.EventConversationUpdated,
		ws.EventConversationAssigned,
		ws.EventMessageReceived,
		ws.EventMessageSent,
		ws.EventInternalNoteCreated,
		ws.EventTyping,
		ws.EventAvailabilityUpdated,
		ws.EventAttachmentUpdated,
	}
	wantChannels := [][]string{
		{inboxesWire},
		{inboxesWire, convWire},
		{inboxesWire, convWire},
		{inboxesWire, convWire},
		{inboxesWire, convWire},
		{inboxesWire, convWire},
		{convWire},
		{convWire},
		{inboxesWire},
		{inboxesWire, convWire},
	}
	if len(wantNames) != len(calls) || len(wantChannels) != len(calls) {
		t.Fatalf("guard: %d expected names and %d expected channel sets, want %d", len(wantNames), len(wantChannels), len(calls))
	}

	inspect := func(s string, b broadcasttest.Broadcast) {
		t.Helper()
		if strings.Contains(s, secretConfig) {
			t.Fatalf("%s leaked encrypted_config: %s", b.Name, s)
		}
		if strings.Contains(s, webhookSecret) {
			t.Fatalf("%s leaked webhook_secret: %s", b.Name, s)
		}
		if strings.Contains(s, storagePath) {
			t.Fatalf("%s leaked attachment storage_path: %s", b.Name, s)
		}
		if strings.Contains(s, rawLastError) {
			t.Fatalf("%s leaked attachment last_error: %s", b.Name, s)
		}
		if strings.Contains(s, "EAAG_do_not_leak") {
			t.Fatalf("%s leaked an access token: %s", b.Name, s)
		}
		payload := b.Payload()
		if payload == nil {
			t.Fatalf("%s transport payload is not a JSON object: %s", b.Name, s)
		}
		if payload["tenant_uuid"] != testTenantUUID {
			t.Fatalf("%s payload tenant_uuid = %v, want %q: %s", b.Name, payload["tenant_uuid"], testTenantUUID, s)
		}
		for key := range payload {
			if key == strings.ToUpper(key) && key != strings.ToLower(key) {
				t.Fatalf("%s payload key %q is not snake_case: %s", b.Name, key, s)
			}
		}
	}

	for i, b := range recorded {
		if b.Name != wantNames[i] {
			t.Errorf("broadcast[%d].Name = %q, want %q", i, b.Name, wantNames[i])
		}
		if b.Socket != "" {
			t.Errorf("broadcast[%d] (%s) Socket = %q, want empty", i, b.Name, b.Socket)
		}
		gotChannels := make([]string, len(b.Channels))
		for j, ch := range b.Channels {
			gotChannels[j] = ch.String()
		}
		if !reflect.DeepEqual(gotChannels, wantChannels[i]) {
			t.Errorf("broadcast[%d] (%s) channels = %v, want %v", i, b.Name, gotChannels, wantChannels[i])
		}
		for _, ch := range b.Channels {
			if ch.Kind() != broadcast.PrivateChannel {
				t.Errorf("broadcast[%d] (%s) channel %q kind = %v, want private", i, b.Name, ch.String(), ch.Kind())
			}
		}
		inspect(string(b.Data), b)
	}

	if got, ok := broadcasts.Named(ws.EventConversationUpdated)[0].Payload()["unread_count"]; !ok || got != float64(2) {
		t.Errorf("conversation.updated unread_count = %#v (present=%v), want 2", got, ok)
	}
	if got, ok := broadcasts.Named(ws.EventMessageReceived)[0].Payload()["unread_count"]; !ok || got != float64(0) {
		t.Errorf("message.received unread_count = %#v (present=%v), want 0", got, ok)
	}

	// Every recorded message must decode into the ReverbBroadcaster payload type
	// that produced it, proving the adapter dispatched the pre-existing transport
	// contract rather than a reshaped payload.
	typed := broadcasts.Broadcasted[ws.InboxUpdated]()
	if len(typed) != 1 {
		t.Errorf("recorded %d typed %s broadcasts, want 1", len(typed), ws.EventInboxUpdated)
	}
	if len(broadcasts.Broadcasted[ws.InternalNote]()) != 1 {
		t.Error("internal_note.created was not recorded as a ws.InternalNote")
	}
	if len(broadcasts.Broadcasted[ws.Typing]()) != 1 {
		t.Error("conversation.typing was not recorded as a ws.Typing")
	}
	if len(broadcasts.Broadcasted[ws.AvailabilityUpdated]()) != 1 {
		t.Error("availability.updated was not recorded as a ws.AvailabilityUpdated")
	}

	// Typing is the one ephemeral event whose BroadcastNow() returns true, so it
	// must be published immediately and never queued for later delivery.
	typing := broadcasts.Named(ws.EventTyping)
	if len(typing) != 1 {
		t.Fatalf("recorded %d %s broadcasts, want 1", len(typing), ws.EventTyping)
	}
	if typing[0].Queued {
		t.Errorf("%s was queued, want immediate publish: BroadcastNow() contract broken", ws.EventTyping)
	}
}

// TestTransactionalBroadcastsUseFrameworkTransport asserts the framework
// transport contract end to end for the compatibility wrappers: inside a
// transaction the transactional publishers refuse before touching the transport
// (nothing queued), while an AfterCommit callback that commits reaches the
// framework broadcast driver as a queued message with the safe payload intact.
func TestTransactionalBroadcastsUseFrameworkTransport(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	broadcasts := broadcasttest.New(client)
	now := time.Date(2026, 12, 29, 17, 20, 0, 0, time.UTC)

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if err := ws.PublishTyping(txCtx, ws.Typing{
			TenantUUID:       testTenantUUID,
			ConversationUUID: testConversationUUID,
			AgentUUID:        testAgentUUID,
			AgentKind:        models.AgentKindAI,
			IsTyping:         true,
			SentAt:           now,
		}); err != nil {
			return err
		}

		if err := ws.PublishInboxUpdated(txCtx, ws.InboxUpdated{
			TenantUUID: testTenantUUID,
			InboxUUID:  testInboxUUID,
			Action:     "updated",
			UpdatedAt:  now,
		}); !errors.Is(err, ws.ErrUncommittedTransaction) {
			t.Errorf("PublishInboxUpdated inside tx error = %v, want ErrUncommittedTransaction", err)
		}
		if err := ws.PublishConversationUpdated(txCtx, conversation.ConversationUpdated{
			TenantUUID:       testTenantUUID,
			InboxUUID:        testInboxUUID,
			ConversationUUID: testConversationUUID,
			Status:           models.ConversationStatusResolved,
			UpdatedAt:        now,
		}); !errors.Is(err, ws.ErrUncommittedTransaction) {
			t.Errorf("PublishConversationUpdated inside tx error = %v, want ErrUncommittedTransaction", err)
		}

		// Ephemeral typing ignores the transaction boundary by contract, so only
		// the typing event may reach the transport before the transaction ends.
		recorded := broadcasts.Broadcasts()
		if len(recorded) != 1 || recorded[0].Name != ws.EventTyping || recorded[0].Queued {
			t.Fatalf("inside tx recorded %v, want exactly one immediate %s", recordedNames(recorded), ws.EventTyping)
		}

		return services.AfterCommit(txCtx, func(afterCtx context.Context) error {
			return ws.PublishConversationUpdated(afterCtx, conversation.ConversationUpdated{
				TenantUUID:       testTenantUUID,
				InboxUUID:        testInboxUUID,
				ConversationUUID: testConversationUUID,
				Status:           models.ConversationStatusResolved,
				UpdatedAt:        now,
			})
		})
	}); err != nil {
		t.Fatalf("committed transaction error = %v", err)
	}

	recorded := broadcasts.Broadcasts()
	if len(recorded) != 2 {
		t.Fatalf("after commit recorded %v, want typing plus one conversation.updated", recordedNames(recorded))
	}
	if recorded[0].Name != ws.EventTyping {
		t.Errorf("broadcast[0].Name = %q, want %q", recorded[0].Name, ws.EventTyping)
	}
	after := recorded[1]
	if after.Name != ws.EventConversationUpdated {
		t.Fatalf("broadcast[1].Name = %q, want %q", after.Name, ws.EventConversationUpdated)
	}
	if !after.Queued {
		t.Error("conversation.updated published through AfterCommit was not queued by the framework transport")
	}
	if payload := after.Payload(); payload["status"] != models.ConversationStatusResolved {
		t.Errorf("conversation.updated payload status = %v, want %q", payload["status"], models.ConversationStatusResolved)
	}

	// A rollback must release nothing: the AfterCommit callback never runs and no
	// further transport dispatch is recorded.
	beforeRollback := len(broadcasts.Broadcasts())
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if err := services.AfterCommit(txCtx, func(afterCtx context.Context) error {
			return ws.PublishInboxUpdated(afterCtx, ws.InboxUpdated{
				TenantUUID: testTenantUUID,
				InboxUUID:  testInboxUUID,
				Action:     "created",
				UpdatedAt:  now,
			})
		}); err != nil {
			return err
		}

		return errors.New("force rollback")
	}); err == nil {
		t.Fatal("expected rollback error")
	}
	if after := broadcasts.Broadcasts(); len(after) != beforeRollback {
		t.Fatalf("rolled-back transaction recorded %v, want no new broadcasts", recordedNames(after))
	}
}

// recordedNames summarizes broadcasttest records for failure messages without
// depending on the recording order of an unexpected extra event.
func recordedNames(broadcasts []broadcasttest.Broadcast) []string {
	names := make([]string, len(broadcasts))
	for i, b := range broadcasts {
		names[i] = b.Name
	}

	return names
}
