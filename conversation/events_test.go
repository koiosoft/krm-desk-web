package conversation

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestConversationEventsExposeOnlyUUIDsAndAgentKindInPublicPayloads(t *testing.T) {
	now := time.Date(2026, 12, 23, 18, 0, 0, 0, time.UTC)
	subject := "Billing question"
	extMsgID := "ext-msg-123"

	events := []any{
		ConversationCreated{
			TenantUUID:       "11111111-1111-4111-8111-111111111111",
			ConversationUUID: "22222222-2222-4222-8222-222222222222",
			InboxUUID:        "33333333-3333-4333-8333-333333333333",
			ContactUUID:      "44444444-4444-4444-8444-444444444444",
			Channel:          "email",
			Status:           "open",
			Subject:          &subject,
			AgentUUID:        "55555555-5555-4555-8555-555555555555",
			AgentKind:        AgentKindHuman,
			CreatedAt:        now,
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
			TenantUUID:        "11111111-1111-4111-8111-111111111111",
			ConversationUUID:  "22222222-2222-4222-8222-222222222222",
			InboxUUID:         "33333333-3333-4333-8333-333333333333",
			ContactUUID:       "44444444-4444-4444-8444-444444444444",
			MessageUUID:       "77777777-7777-4777-8777-777777777777",
			Channel:           "email",
			Direction:         "inbound",
			SenderType:        "contact",
			Body:              "Hello",
			ExternalMessageID: &extMsgID,
			CreatedAt:         now,
		},
		MessageSent{
			TenantUUID:        "11111111-1111-4111-8111-111111111111",
			ConversationUUID:  "22222222-2222-4222-8222-222222222222",
			InboxUUID:         "33333333-3333-4333-8333-333333333333",
			ContactUUID:       "44444444-4444-4444-8444-444444444444",
			MessageUUID:       "88888888-8888-4888-8888-888888888888",
			Channel:           "email",
			Direction:         "outbound",
			SenderType:        "agent",
			AgentUUID:         "55555555-5555-4555-8555-555555555555",
			AgentKind:         AgentKindHuman,
			DeliveryStatus:    "pending",
			Body:              "Reply",
			ExternalMessageID: &extMsgID,
			CreatedAt:         now,
		},
		ConversationUpdated{
			TenantUUID:       "11111111-1111-4111-8111-111111111111",
			ConversationUUID: "22222222-2222-4222-8222-222222222222",
			InboxUUID:        "33333333-3333-4333-8333-333333333333",
			ContactUUID:      "44444444-4444-4444-8444-444444444444",
			Status:           "resolved",
			PreviousStatus:   "open",
			Subject:          &subject,
			AgentUUID:        "55555555-5555-4555-8555-555555555555",
			AgentKind:        AgentKindAI,
			UpdatedFields:    []string{"status"},
			UpdatedAt:        now,
		},
	}

	forbiddenKeys := []string{"tenant_id", "id", "agent_id", "user_id"}
	forbiddenFields := []string{"TenantID", "ID", "AgentID", "UserID"}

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

		var decoded map[string]any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("unmarshal %s: %v", typ.Name(), err)
		}

		for _, key := range forbiddenKeys {
			if _, exists := decoded[key]; exists {
				t.Fatalf("%s JSON payload must not contain %q: %s", typ.Name(), key, string(raw))
			}
		}

		if _, ok := decoded["tenant_uuid"]; !ok {
			t.Fatalf("%s JSON payload missing tenant_uuid: %s", typ.Name(), string(raw))
		}
		if _, ok := decoded["conversation_uuid"]; !ok {
			t.Fatalf("%s JSON payload missing conversation_uuid: %s", typ.Name(), string(raw))
		}

		for k := range decoded {
			if strings.HasSuffix(k, "_id") && k != "external_message_id" {
				t.Fatalf("%s JSON payload contains unexpected internal id key %q", typ.Name(), k)
			}
		}
	}
}

func TestIsValidAgentKind(t *testing.T) {
	if !IsValidAgentKind(AgentKindHuman) {
		t.Fatal("expected human to be valid agent_kind")
	}
	if !IsValidAgentKind(AgentKindAI) {
		t.Fatal("expected ai to be valid agent_kind")
	}
	if IsValidAgentKind("bot") || IsValidAgentKind("") {
		t.Fatal("expected invalid agent_kind values to be rejected")
	}
}
