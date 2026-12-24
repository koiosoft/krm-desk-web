package conversation

import (
	"time"

	"app/models"
)

const (
	AgentKindHuman = models.AgentKindHuman
	AgentKindAI    = models.AgentKindAI
)

// IsValidAgentKind reports whether kind is a supported public agent_kind value.
func IsValidAgentKind(kind string) bool {
	return kind == AgentKindHuman || kind == AgentKindAI
}

// ConversationCreated is dispatched when a new conversation is created.
// Public payloads expose UUID references and agent_kind while keeping internal
// numeric IDs (tenant_id, id, agent_id, user_id) out of the event contract.
type ConversationCreated struct {
	TenantUUID       string    `json:"tenant_uuid"`
	ConversationUUID string    `json:"conversation_uuid"`
	InboxUUID        string    `json:"inbox_uuid"`
	ContactUUID      string    `json:"contact_uuid"`
	Channel          string    `json:"channel"`
	Status           string    `json:"status"`
	Subject          *string   `json:"subject,omitempty"`
	AgentUUID        string    `json:"agent_uuid,omitempty"`
	AgentKind        string    `json:"agent_kind,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
}

// ConversationAssigned is dispatched when a conversation is assigned or
// reassigned to a human or AI agent (or unassigned when AgentUUID is empty).
type ConversationAssigned struct {
	TenantUUID        string    `json:"tenant_uuid"`
	ConversationUUID  string    `json:"conversation_uuid"`
	InboxUUID         string    `json:"inbox_uuid,omitempty"`
	AgentUUID         string    `json:"agent_uuid,omitempty"`
	AgentKind         string    `json:"agent_kind,omitempty"`
	PreviousAgentUUID string    `json:"previous_agent_uuid,omitempty"`
	PreviousAgentKind string    `json:"previous_agent_kind,omitempty"`
	AssignedAt        time.Time `json:"assigned_at"`
}

// MessageReceived is dispatched when an inbound message is recorded on a
// conversation.
type MessageReceived struct {
	TenantUUID        string    `json:"tenant_uuid"`
	ConversationUUID  string    `json:"conversation_uuid"`
	InboxUUID         string    `json:"inbox_uuid"`
	ContactUUID       string    `json:"contact_uuid"`
	MessageUUID       string    `json:"message_uuid"`
	Channel           string    `json:"channel"`
	Direction         string    `json:"direction"`
	SenderType        string    `json:"sender_type"`
	Body              string    `json:"body"`
	ExternalMessageID *string   `json:"external_message_id,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
}

// MessageSent is dispatched when an outbound message or internal note is sent
// on a conversation.
type MessageSent struct {
	TenantUUID        string    `json:"tenant_uuid"`
	ConversationUUID  string    `json:"conversation_uuid"`
	InboxUUID         string    `json:"inbox_uuid"`
	ContactUUID       string    `json:"contact_uuid,omitempty"`
	MessageUUID       string    `json:"message_uuid"`
	Channel           string    `json:"channel"`
	Direction         string    `json:"direction"`
	SenderType        string    `json:"sender_type"`
	AgentUUID         string    `json:"agent_uuid,omitempty"`
	AgentKind         string    `json:"agent_kind,omitempty"`
	DeliveryStatus    string    `json:"delivery_status"`
	Body              string    `json:"body"`
	ExternalMessageID *string   `json:"external_message_id,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
}

// ConversationUpdated is dispatched when a conversation's state or attributes
// change.
type ConversationUpdated struct {
	TenantUUID       string    `json:"tenant_uuid"`
	ConversationUUID string    `json:"conversation_uuid"`
	InboxUUID        string    `json:"inbox_uuid"`
	ContactUUID      string    `json:"contact_uuid"`
	Status           string    `json:"status"`
	PreviousStatus   string    `json:"previous_status,omitempty"`
	Subject          *string   `json:"subject,omitempty"`
	AgentUUID        string    `json:"agent_uuid,omitempty"`
	AgentKind        string    `json:"agent_kind,omitempty"`
	UpdatedFields    []string  `json:"updated_fields,omitempty"`
	UpdatedAt        time.Time `json:"updated_at"`
}
