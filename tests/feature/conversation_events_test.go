package feature_test

import (
	"testing"
	"time"

	"go.laravel.com/event"

	"app/conversation"
	"app/listeners"
	"app/tests"
)

func TestConversationEventsDispatchToStubListeners(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	now := time.Date(2026, 12, 23, 18, 30, 0, 0, time.UTC)

	created := conversation.ConversationCreated{
		TenantUUID:       "11111111-1111-4111-8111-111111111111",
		ConversationUUID: "22222222-2222-4222-8222-222222222222",
		InboxUUID:        "33333333-3333-4333-8333-333333333333",
		ContactUUID:      "44444444-4444-4444-8444-444444444444",
		Channel:          "email",
		Status:           "open",
		CreatedAt:        now,
	}
	assigned := conversation.ConversationAssigned{
		TenantUUID:       "11111111-1111-4111-8111-111111111111",
		ConversationUUID: "22222222-2222-4222-8222-222222222222",
		InboxUUID:        "33333333-3333-4333-8333-333333333333",
		AgentUUID:        "55555555-5555-4555-8555-555555555555",
		AgentKind:        conversation.AgentKindAI,
		AssignedAt:       now,
	}
	received := conversation.MessageReceived{
		TenantUUID:       "11111111-1111-4111-8111-111111111111",
		ConversationUUID: "22222222-2222-4222-8222-222222222222",
		InboxUUID:        "33333333-3333-4333-8333-333333333333",
		ContactUUID:      "44444444-4444-4444-8444-444444444444",
		MessageUUID:      "66666666-6666-4666-8666-666666666666",
		Channel:          "email",
		Direction:        "inbound",
		SenderType:       "contact",
		Body:             "Need help",
		CreatedAt:        now,
	}
	sent := conversation.MessageSent{
		TenantUUID:       "11111111-1111-4111-8111-111111111111",
		ConversationUUID: "22222222-2222-4222-8222-222222222222",
		InboxUUID:        "33333333-3333-4333-8333-333333333333",
		ContactUUID:      "44444444-4444-4444-8444-444444444444",
		MessageUUID:      "77777777-7777-4777-8777-777777777777",
		Channel:          "email",
		Direction:        "outbound",
		SenderType:       "agent",
		AgentUUID:        "55555555-5555-4555-8555-555555555555",
		AgentKind:        conversation.AgentKindHuman,
		DeliveryStatus:   "pending",
		Body:             "On it",
		CreatedAt:        now,
	}
	updated := conversation.ConversationUpdated{
		TenantUUID:       "11111111-1111-4111-8111-111111111111",
		ConversationUUID: "22222222-2222-4222-8222-222222222222",
		InboxUUID:        "33333333-3333-4333-8333-333333333333",
		ContactUUID:      "44444444-4444-4444-8444-444444444444",
		Status:           "resolved",
		PreviousStatus:   "open",
		UpdatedFields:    []string{"status"},
		UpdatedAt:        now,
	}

	if !event.HasListeners[conversation.ConversationCreated](ctx) ||
		!event.HasListeners[conversation.ConversationAssigned](ctx) ||
		!event.HasListeners[conversation.MessageReceived](ctx) ||
		!event.HasListeners[conversation.MessageSent](ctx) ||
		!event.HasListeners[conversation.ConversationUpdated](ctx) {
		t.Fatal("expected all five conversation events to have registered listeners")
	}

	for _, ev := range []any{created, assigned, received, sent, updated} {
		if err := event.Dispatch(ctx, ev); err != nil {
			t.Fatalf("dispatch %T: %v", ev, err)
		}
	}

	if err := listeners.HandleConversationCreated(ctx, created); err != nil {
		t.Fatalf("HandleConversationCreated: %v", err)
	}
	if err := listeners.HandleConversationAssigned(ctx, assigned); err != nil {
		t.Fatalf("HandleConversationAssigned: %v", err)
	}
	if err := listeners.HandleMessageReceived(ctx, received); err != nil {
		t.Fatalf("HandleMessageReceived: %v", err)
	}
	if err := listeners.HandleMessageSent(ctx, sent); err != nil {
		t.Fatalf("HandleMessageSent: %v", err)
	}
	if err := listeners.HandleConversationUpdated(ctx, updated); err != nil {
		t.Fatalf("HandleConversationUpdated: %v", err)
	}
}
