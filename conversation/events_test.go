package conversation

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"app/models"
)

func TestConversationEventsExposeOnlyUUIDsAndAgentKindInPublicPayloads(t *testing.T) {
	now := time.Date(2026, 12, 23, 18, 0, 0, 0, time.UTC)
	windowExpiresAt := now.Add(24 * time.Hour)
	subject := "Billing question"
	extMsgID := "ext-msg-123"
	extMediaID := "ext-media-456"
	rawStoragePath := "tenants/11/conversations/22/secret-file.ogg"
	rawLastError := "raw upstream error with access_token=secret-token"

	safeAttachments := NewAttachments([]models.Attachment{
		{
			ID:               901,
			TenantID:         11,
			UUID:             "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
			ConversationID:   22,
			MessageID:        33,
			StorageDisk:      models.AttachmentStorageDiskS3,
			StoragePath:      rawStoragePath,
			OriginalFilename: "voice.ogg",
			MimeType:         "application/ogg",
			SizeBytes:        1024,
			ExternalMediaID:  &extMediaID,
			Status:           models.AttachmentStatusReady,
			LastError:        &rawLastError,
			CreatedAt:        now,
			UpdatedAt:        now,
		},
	})

	events := []any{
		ConversationCreated{
			TenantUUID:               "11111111-1111-4111-8111-111111111111",
			ConversationUUID:         "22222222-2222-4222-8222-222222222222",
			InboxUUID:                "33333333-3333-4333-8333-333333333333",
			ContactUUID:              "44444444-4444-4444-8444-444444444444",
			Channel:                  models.InboxChannelWhatsApp,
			Status:                   models.ConversationStatusOpen,
			InteractionType:          models.ConversationInteractionTypeDirectMessage,
			MessagingWindowExpiresAt: &windowExpiresAt,
			Subject:                  &subject,
			AgentUUID:                "55555555-5555-4555-8555-555555555555",
			AgentKind:                AgentKindHuman,
			CreatedAt:                now,
		},
		ConversationAssigned{
			TenantUUID:        "11111111-1111-4111-8111-111111111111",
			ConversationUUID:  "22222222-2222-4222-8222-222222222222",
			InboxUUID:         "33333333-3333-4333-8333-333333333333",
			AgentUUID:         "55555555-5555-4555-8555-555555555555",
			AgentKind:         AgentKindAI,
			PreviousAgentUUID: "66666666-6666-4666-8666-666666666666",
			PreviousAgentKind: AgentKindHuman,
			AssignedAt:        now,
		},
		MessageReceived{
			TenantUUID:               "11111111-1111-4111-8111-111111111111",
			ConversationUUID:         "22222222-2222-4222-8222-222222222222",
			InboxUUID:                "33333333-3333-4333-8333-333333333333",
			ContactUUID:              "44444444-4444-4444-8444-444444444444",
			MessageUUID:              "77777777-7777-4777-8777-777777777777",
			Channel:                  models.InboxChannelWhatsApp,
			Direction:                models.MessageDirectionInbound,
			SenderType:               models.MessageSenderTypeContact,
			Body:                     "Hello",
			ExternalMessageID:        &extMsgID,
			InteractionType:          models.ConversationInteractionTypeDirectMessage,
			MessagingWindowExpiresAt: &windowExpiresAt,
			UnreadCount:              2,
			Attachments:              safeAttachments,
			CreatedAt:                now,
		},
		MessageSent{
			TenantUUID:               "11111111-1111-4111-8111-111111111111",
			ConversationUUID:         "22222222-2222-4222-8222-222222222222",
			InboxUUID:                "33333333-3333-4333-8333-333333333333",
			ContactUUID:              "44444444-4444-4444-8444-444444444444",
			MessageUUID:              "88888888-8888-4888-8888-888888888888",
			Channel:                  models.InboxChannelWhatsApp,
			Direction:                models.MessageDirectionOutbound,
			SenderType:               models.MessageSenderTypeAgent,
			AgentUUID:                "55555555-5555-4555-8555-555555555555",
			AgentKind:                AgentKindHuman,
			DeliveryStatus:           models.MessageDeliveryStatusPending,
			Body:                     "Reply",
			ExternalMessageID:        &extMsgID,
			InteractionType:          models.ConversationInteractionTypeDirectMessage,
			MessagingWindowExpiresAt: &windowExpiresAt,
			Attachments:              safeAttachments,
			CreatedAt:                now,
		},
		ConversationUpdated{
			TenantUUID:               "11111111-1111-4111-8111-111111111111",
			ConversationUUID:         "22222222-2222-4222-8222-222222222222",
			InboxUUID:                "33333333-3333-4333-8333-333333333333",
			ContactUUID:              "44444444-4444-4444-8444-444444444444",
			Status:                   models.ConversationStatusResolved,
			PreviousStatus:           models.ConversationStatusOpen,
			InteractionType:          models.ConversationInteractionTypeDirectMessage,
			MessagingWindowExpiresAt: &windowExpiresAt,
			Subject:                  &subject,
			AgentUUID:                "55555555-5555-4555-8555-555555555555",
			AgentKind:                AgentKindAI,
			UnreadCount:              0,
			UpdatedFields:            []string{"status"},
			UpdatedAt:                now,
		},
		AttachmentUpdated{
			TenantUUID:       "11111111-1111-4111-8111-111111111111",
			ConversationUUID: "22222222-2222-4222-8222-222222222222",
			InboxUUID:        "33333333-3333-4333-8333-333333333333",
			MessageUUID:      "88888888-8888-4888-8888-888888888888",
			AttachmentUUID:   "99999999-9999-4999-8999-999999999999",
			OriginalFilename: "voice.ogg",
			MimeType:         "application/ogg",
			SizeBytes:        1024,
			ExternalMediaID:  &extMediaID,
			Status:           models.AttachmentStatusReady,
			UpdatedAt:        now,
		},
	}

	forbiddenKeys := map[string]bool{
		"tenant_id": true, "id": true, "agent_id": true, "user_id": true,
		"attachment_id": true, "message_id": true, "conversation_id": true, "inbox_id": true,
		"storage_path": true, "storage_disk": true, "last_error": true,
		"encrypted_config": true, "access_token": true, "app_secret": true, "webhook_secret": true,
	}
	forbiddenFields := []string{
		"TenantID", "ID", "AgentID", "UserID", "AttachmentID", "MessageID", "ConversationID", "InboxID",
		"StoragePath", "StorageDisk", "LastError", "EncryptedConfig", "AccessToken", "AppSecret", "WebhookSecret",
	}

	for _, ev := range events {
		typ := reflect.TypeOf(ev)
		for _, field := range forbiddenFields {
			if _, ok := typ.FieldByName(field); ok {
				t.Fatalf("%s must not expose internal field %s", typ.Name(), field)
			}
		}

		raw, err := json.Marshal(ev)
		if err != nil {
			t.Fatalf("marshal %s: %v", typ.Name(), err)
		}
		rawStr := string(raw)
		if strings.Contains(rawStr, rawStoragePath) || strings.Contains(rawStr, rawLastError) {
			t.Fatalf("%s leaked sensitive attachment field in JSON: %s", typ.Name(), rawStr)
		}

		var decoded map[string]any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("unmarshal %s: %v", typ.Name(), err)
		}

		if _, ok := decoded["tenant_uuid"]; !ok {
			t.Fatalf("%s JSON payload missing tenant_uuid: %s", typ.Name(), rawStr)
		}
		if _, ok := decoded["conversation_uuid"]; !ok {
			t.Fatalf("%s JSON payload missing conversation_uuid: %s", typ.Name(), rawStr)
		}
		switch ev.(type) {
		case MessageReceived:
			if got, ok := decoded["unread_count"].(float64); !ok || int(got) != 2 {
				t.Fatalf("MessageReceived unread_count = %v, want 2: %s", decoded["unread_count"], rawStr)
			}
		case ConversationUpdated:
			if got, ok := decoded["unread_count"].(float64); !ok || int(got) != 0 {
				t.Fatalf("ConversationUpdated unread_count = %v, want 0: %s", decoded["unread_count"], rawStr)
			}
		}

		assertNoForbiddenEventKeys(t, typ.Name(), decoded, forbiddenKeys)
	}
}

func assertNoForbiddenEventKeys(t *testing.T, eventName string, value any, forbiddenKeys map[string]bool) {
	t.Helper()

	switch v := value.(type) {
	case map[string]any:
		for k, item := range v {
			if forbiddenKeys[k] {
				t.Fatalf("%s JSON payload must not contain %q", eventName, k)
			}
			if strings.HasSuffix(k, "_id") && k != "external_message_id" && k != "external_media_id" {
				t.Fatalf("%s JSON payload contains unexpected internal id key %q", eventName, k)
			}
			assertNoForbiddenEventKeys(t, eventName, item, forbiddenKeys)
		}
	case []any:
		for _, item := range v {
			assertNoForbiddenEventKeys(t, eventName, item, forbiddenKeys)
		}
	}
}

func TestEventPayloadValidatorsAndHelpers(t *testing.T) {
	if !IsValidAgentKind(AgentKindHuman) || !IsValidAgentKind(AgentKindAI) {
		t.Fatal("expected human and ai to be valid agent_kind values")
	}
	if IsValidAgentKind("bot") || IsValidAgentKind("") {
		t.Fatal("expected invalid agent_kind values to be rejected")
	}

	for _, kind := range []string{
		models.ConversationInteractionTypeDirectMessage,
		models.ConversationInteractionTypePostComment,
		models.ConversationInteractionTypePublicQuestion,
		models.ConversationInteractionTypeEmail,
		models.ConversationInteractionTypeLivechat,
	} {
		if !IsValidInteractionType(kind) {
			t.Fatalf("expected %q to be valid interaction_type", kind)
		}
	}
	if IsValidInteractionType("sms") || IsValidInteractionType("") {
		t.Fatal("expected invalid interaction_type values to be rejected")
	}

	for _, status := range []string{
		models.AttachmentStatusPending,
		models.AttachmentStatusReady,
		models.AttachmentStatusFailed,
	} {
		if !IsValidAttachmentStatus(status) {
			t.Fatalf("expected %q to be valid attachment status", status)
		}
	}
	if IsValidAttachmentStatus("unknown") || IsValidAttachmentStatus("") {
		t.Fatal("expected invalid attachment status values to be rejected")
	}

	if got := NewAttachments(nil); got != nil {
		t.Fatalf("expected nil attachments for empty input, got %#v", got)
	}
}
