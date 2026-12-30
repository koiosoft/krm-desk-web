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

// IsValidInteractionType reports whether interactionType is a supported
// public conversation interaction_type value.
func IsValidInteractionType(interactionType string) bool {
	switch interactionType {
	case models.ConversationInteractionTypeDirectMessage,
		models.ConversationInteractionTypePostComment,
		models.ConversationInteractionTypePublicQuestion,
		models.ConversationInteractionTypeEmail,
		models.ConversationInteractionTypeLivechat:
		return true
	default:
		return false
	}
}

// IsValidAttachmentStatus reports whether status is a supported public
// attachment status value.
func IsValidAttachmentStatus(status string) bool {
	switch status {
	case models.AttachmentStatusPending,
		models.AttachmentStatusReady,
		models.AttachmentStatusFailed:
		return true
	default:
		return false
	}
}

// Attachment carries sanitized attachment metadata included in message events
// and broadcasts without internal IDs, storage paths, or last_error values.
type Attachment struct {
	UUID             string    `json:"uuid"`
	OriginalFilename string    `json:"original_filename"`
	MimeType         string    `json:"mime_type"`
	SizeBytes        int64     `json:"size_bytes"`
	ExternalMediaID  *string   `json:"external_media_id,omitempty"`
	Status           string    `json:"status"`
	CreatedAt        time.Time `json:"created_at,omitzero"`
	UpdatedAt        time.Time `json:"updated_at,omitzero"`
}

// NewAttachment converts a persisted attachment model into a safe public
// payload without internal IDs, storage paths, or last_error values.
func NewAttachment(att models.Attachment) Attachment {
	return Attachment{
		UUID:             att.UUID,
		OriginalFilename: att.OriginalFilename,
		MimeType:         att.MimeType,
		SizeBytes:        att.SizeBytes,
		ExternalMediaID:  att.ExternalMediaID,
		Status:           att.Status,
		CreatedAt:        att.CreatedAt,
		UpdatedAt:        att.UpdatedAt,
	}
}

// NewAttachments converts attachment models into safe public payloads,
// returning nil when atts is empty.
func NewAttachments(atts []models.Attachment) []Attachment {
	if len(atts) == 0 {
		return nil
	}

	out := make([]Attachment, 0, len(atts))
	for _, att := range atts {
		out = append(out, NewAttachment(att))
	}

	return out
}

// ConversationCreated is dispatched when a new conversation is created.
// Public payloads expose UUID references and agent_kind while keeping internal
// numeric IDs (tenant_id, id, agent_id, user_id) out of the event contract.
type ConversationCreated struct {
	TenantUUID               string     `json:"tenant_uuid"`
	ConversationUUID         string     `json:"conversation_uuid"`
	InboxUUID                string     `json:"inbox_uuid"`
	ContactUUID              string     `json:"contact_uuid"`
	Channel                  string     `json:"channel"`
	Status                   string     `json:"status"`
	InteractionType          string     `json:"interaction_type,omitempty"`
	MessagingWindowExpiresAt *time.Time `json:"messaging_window_expires_at,omitempty"`
	Subject                  *string    `json:"subject,omitempty"`
	AgentUUID                string     `json:"agent_uuid,omitempty"`
	AgentKind                string     `json:"agent_kind,omitempty"`
	CreatedAt                time.Time  `json:"created_at"`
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
// conversation. Emitters must supply UnreadCount from the persisted
// post-COMMIT conversation row rather than a pre-update snapshot.
type MessageReceived struct {
	TenantUUID               string       `json:"tenant_uuid"`
	ConversationUUID         string       `json:"conversation_uuid"`
	InboxUUID                string       `json:"inbox_uuid"`
	ContactUUID              string       `json:"contact_uuid"`
	MessageUUID              string       `json:"message_uuid"`
	Channel                  string       `json:"channel"`
	Direction                string       `json:"direction"`
	SenderType               string       `json:"sender_type"`
	Body                     string       `json:"body"`
	ExternalMessageID        *string      `json:"external_message_id,omitempty"`
	InteractionType          string       `json:"interaction_type,omitempty"`
	MessagingWindowExpiresAt *time.Time   `json:"messaging_window_expires_at,omitempty"`
	UnreadCount              int          `json:"unread_count"`
	Attachments              []Attachment `json:"attachments,omitempty"`
	CreatedAt                time.Time    `json:"created_at"`
}

// MessageSent is dispatched when an outbound message or internal note is sent
// on a conversation.
type MessageSent struct {
	TenantUUID               string       `json:"tenant_uuid"`
	ConversationUUID         string       `json:"conversation_uuid"`
	InboxUUID                string       `json:"inbox_uuid"`
	ContactUUID              string       `json:"contact_uuid,omitempty"`
	MessageUUID              string       `json:"message_uuid"`
	Channel                  string       `json:"channel"`
	Direction                string       `json:"direction"`
	SenderType               string       `json:"sender_type"`
	AgentUUID                string       `json:"agent_uuid,omitempty"`
	AgentKind                string       `json:"agent_kind,omitempty"`
	DeliveryStatus           string       `json:"delivery_status"`
	Body                     string       `json:"body"`
	ExternalMessageID        *string      `json:"external_message_id,omitempty"`
	InteractionType          string       `json:"interaction_type,omitempty"`
	MessagingWindowExpiresAt *time.Time   `json:"messaging_window_expires_at,omitempty"`
	Attachments              []Attachment `json:"attachments,omitempty"`
	CreatedAt                time.Time    `json:"created_at"`
}

// ConversationUpdated is dispatched when a conversation's state or attributes
// change. Emitters must supply UnreadCount from the persisted post-COMMIT
// conversation row rather than a pre-update snapshot.
type ConversationUpdated struct {
	TenantUUID               string     `json:"tenant_uuid"`
	ConversationUUID         string     `json:"conversation_uuid"`
	InboxUUID                string     `json:"inbox_uuid"`
	ContactUUID              string     `json:"contact_uuid"`
	Status                   string     `json:"status"`
	PreviousStatus           string     `json:"previous_status,omitempty"`
	InteractionType          string     `json:"interaction_type,omitempty"`
	MessagingWindowExpiresAt *time.Time `json:"messaging_window_expires_at,omitempty"`
	Subject                  *string    `json:"subject,omitempty"`
	AgentUUID                string     `json:"agent_uuid,omitempty"`
	AgentKind                string     `json:"agent_kind,omitempty"`
	UnreadCount              int        `json:"unread_count"`
	UpdatedFields            []string   `json:"updated_fields,omitempty"`
	UpdatedAt                time.Time  `json:"updated_at"`
}

// AttachmentUpdated is dispatched when an attachment transitions between
// pending, ready, and failed states. Public payloads expose UUID references
// and safe metadata without internal IDs, storage paths, or raw last_error.
type AttachmentUpdated struct {
	TenantUUID       string    `json:"tenant_uuid"`
	ConversationUUID string    `json:"conversation_uuid"`
	InboxUUID        string    `json:"inbox_uuid"`
	MessageUUID      string    `json:"message_uuid"`
	AttachmentUUID   string    `json:"attachment_uuid"`
	OriginalFilename string    `json:"original_filename"`
	MimeType         string    `json:"mime_type"`
	SizeBytes        int64     `json:"size_bytes"`
	ExternalMediaID  *string   `json:"external_media_id,omitempty"`
	Status           string    `json:"status"`
	UpdatedAt        time.Time `json:"updated_at"`
}
