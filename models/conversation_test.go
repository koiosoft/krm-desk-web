package models_test

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"testing"
	"time"

	"go.laravel.com/db"

	"app/models"
)

func TestConversationAIAnchorsStayInternalInJSONSerialization(t *testing.T) {
	now := time.Date(2026, 12, 26, 18, 30, 0, 0, time.UTC)
	pausedAt := now.Add(-5 * time.Minute)
	pauseReason := "human_handoff"
	assignedAgentID := int64(301)
	defaultAIAgentID := int64(302)
	userID := int64(88)

	conv := models.Conversation{
		ID:              11,
		TenantID:        22,
		UUID:            "00000000-0000-4000-8000-000000000901",
		InboxID:         33,
		ContactID:       44,
		AssignedAgentID: &assignedAgentID,
		Status:          models.ConversationStatusOpen,
		InteractionType: models.ConversationInteractionTypeDirectMessage,
		ChannelMetadata: db.NewJSON(map[string]any{"source": "whatsapp"}),
		UnreadCount:     3,
		AIPaused:        true,
		AIPausedAt:      &pausedAt,
		AIPauseReason:   &pauseReason,
		CreatedAt:       now,
		UpdatedAt:       now,
		Inbox: &models.Inbox{
			ID:               33,
			TenantID:         22,
			UUID:             "00000000-0000-4000-8000-000000000902",
			Name:             "WhatsApp",
			Channel:          models.InboxChannelWhatsApp,
			Category:         models.InboxCategoryGeneral,
			EncryptedConfig:  "secret-cfg",
			WebhookSecret:    "secret-wh",
			MediaIngestion:   models.InboxMediaIngestionIgnore,
			DefaultAIAgentID: &defaultAIAgentID,
			IsActive:         true,
			CreatedAt:        now,
			UpdatedAt:        now,
		},
		AssignedAgent: &models.Agent{
			ID:          assignedAgentID,
			TenantID:    22,
			UUID:        "00000000-0000-4000-8000-000000000903",
			Kind:        models.AgentKindHuman,
			UserID:      &userID,
			DisplayName: "Human Agent",
			IsActive:    true,
			CreatedAt:   now,
			UpdatedAt:   now,
		},
	}

	raw, err := jsonv2.Marshal(conv)
	if err != nil {
		t.Fatalf("jsonv2.Marshal(Conversation) error = %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal error = %v", err)
	}

	for _, forbidden := range []string{
		"id",
		"tenant_id",
		"inbox_id",
		"contact_id",
		"assigned_agent_id",
		"ai_paused",
		"ai_paused_at",
		"ai_pause_reason",
	} {
		if _, exists := decoded[forbidden]; exists {
			t.Fatalf("forbidden/internal field %q exposed in serialized Conversation: %s", forbidden, raw)
		}
	}

	inboxMap, ok := decoded["inbox"].(map[string]any)
	if !ok {
		t.Fatalf("expected nested inbox object, got %T", decoded["inbox"])
	}
	for _, forbidden := range []string{
		"id",
		"tenant_id",
		"encrypted_config",
		"webhook_secret",
		"media_ingestion",
		"default_ai_agent_id",
		"default_ai_agent",
	} {
		if _, exists := inboxMap[forbidden]; exists {
			t.Fatalf("forbidden/internal field %q exposed in nested Conversation.Inbox: %s", forbidden, raw)
		}
	}

	agentMap, ok := decoded["assigned_agent"].(map[string]any)
	if !ok {
		t.Fatalf("expected nested assigned_agent object, got %T", decoded["assigned_agent"])
	}
	for _, forbidden := range []string{"id", "tenant_id", "user_id"} {
		if _, exists := agentMap[forbidden]; exists {
			t.Fatalf("forbidden/internal field %q exposed in nested Conversation.AssignedAgent: %s", forbidden, raw)
		}
	}

	if got, ok := decoded["unread_count"].(float64); !ok || int(got) != 3 {
		t.Fatalf("decoded[unread_count] = %v, want 3 (raw: %s)", decoded["unread_count"], raw)
	}

	conv.UnreadCount = 0
	zeroRaw, err := jsonv2.Marshal(conv)
	if err != nil {
		t.Fatalf("jsonv2.Marshal(zero unread Conversation) error = %v", err)
	}
	var zeroDecoded map[string]any
	if err := json.Unmarshal(zeroRaw, &zeroDecoded); err != nil {
		t.Fatalf("json.Unmarshal zeroRaw error = %v", err)
	}
	if got, ok := zeroDecoded["unread_count"].(float64); !ok || int(got) != 0 {
		t.Fatalf("zeroDecoded[unread_count] = %v, want 0 (raw: %s)", zeroDecoded["unread_count"], zeroRaw)
	}
}
