package models

import (
	"encoding/json"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
)

const (
	ConversationStatusOpen      = "open"
	ConversationStatusAbandoned = "abandoned"
	ConversationStatusResolved  = "resolved"

	ConversationInteractionTypeDirectMessage  = "direct_message"
	ConversationInteractionTypePostComment    = "post_comment"
	ConversationInteractionTypePublicQuestion = "public_question"
	ConversationInteractionTypeEmail          = "email"
	ConversationInteractionTypeLivechat       = "livechat"
)

type Conversation struct {
	model.Model

	ID                       int64                   `json:"-" db:"id"`
	TenantID                 int64                   `json:"-" db:"tenant_id"`
	UUID                     string                  `json:"uuid" db:"uuid"`
	InboxID                  int64                   `json:"-" db:"inbox_id"`
	ContactID                int64                   `json:"-" db:"contact_id"`
	AssignedAgentID          *int64                  `json:"-" db:"assigned_agent_id"`
	Status                   string                  `json:"status" db:"status,default"`
	InteractionType          string                  `json:"interaction_type" db:"interaction_type,default"`
	Subject                  *string                 `json:"subject" db:"subject"`
	ExternalThreadID         *string                 `json:"external_thread_id" db:"external_thread_id"`
	ChannelMetadata          db.JSON[map[string]any] `json:"channel_metadata" db:"channel_metadata,default"`
	MessagingWindowExpiresAt *time.Time              `json:"messaging_window_expires_at" db:"messaging_window_expires_at"`
	LastMessageAt            *time.Time              `json:"last_message_at" db:"last_message_at"`
	UnreadCount              int                     `json:"unread_count" db:"unread_count,default"`
	AIPaused                 bool                    `json:"-" db:"ai_paused,default"`
	AIPausedAt               *time.Time              `json:"-" db:"ai_paused_at"`
	AIPauseReason            *string                 `json:"-" db:"ai_pause_reason"`
	CreatedAt                time.Time               `json:"created_at" db:"created_at"`
	UpdatedAt                time.Time               `json:"updated_at" db:"updated_at"`

	Inbox         *Inbox   `json:"inbox,omitzero" model:"belongs_to"`
	Contact       *Contact `json:"contact,omitzero" model:"belongs_to"`
	AssignedAgent *Agent   `json:"assigned_agent,omitzero" model:"belongs_to"`
}

func (Conversation) TableName() string {
	return "conversations"
}

func (Conversation) RouteKeyName() string {
	return "uuid"
}

// MarshalJSON serializes only public snake_case conversation fields and
// sanitized relationship summaries without internal IDs or secrets.
func (c Conversation) MarshalJSON() ([]byte, error) {
	channelMetadata := c.ChannelMetadata.V
	if channelMetadata == nil {
		channelMetadata = map[string]any{}
	}

	payload := safeConversation{
		UUID:                     c.UUID,
		Status:                   c.Status,
		InteractionType:          c.InteractionType,
		Subject:                  c.Subject,
		ExternalThreadID:         c.ExternalThreadID,
		ChannelMetadata:          channelMetadata,
		MessagingWindowExpiresAt: c.MessagingWindowExpiresAt,
		LastMessageAt:            c.LastMessageAt,
		UnreadCount:              c.UnreadCount,
		CreatedAt:                c.CreatedAt,
		UpdatedAt:                c.UpdatedAt,
		Inbox:                    safeRelation(c.Inbox, c.RelationLoaded("inbox"), mapSafeInbox),
		Contact:                  safeRelation(c.Contact, c.RelationLoaded("contact"), mapSafeContact),
		AssignedAgent:            safeRelation(c.AssignedAgent, c.RelationLoaded("assigned_agent"), mapSafeAgent),
	}

	return json.Marshal(payload)
}

type safeConversation struct {
	UUID                     string         `json:"uuid"`
	Status                   string         `json:"status"`
	InteractionType          string         `json:"interaction_type"`
	Subject                  *string        `json:"subject"`
	ExternalThreadID         *string        `json:"external_thread_id"`
	ChannelMetadata          map[string]any `json:"channel_metadata"`
	MessagingWindowExpiresAt *time.Time     `json:"messaging_window_expires_at"`
	LastMessageAt            *time.Time     `json:"last_message_at"`
	UnreadCount              int            `json:"unread_count"`
	CreatedAt                time.Time      `json:"created_at"`
	UpdatedAt                time.Time      `json:"updated_at"`
	Inbox                    **safeInbox    `json:"inbox,omitzero"`
	Contact                  **safeContact  `json:"contact,omitzero"`
	AssignedAgent            **safeAgent    `json:"assigned_agent,omitzero"`
}

type safeInbox struct {
	UUID             string     `json:"uuid"`
	Name             string     `json:"name"`
	Channel          string     `json:"channel"`
	Category         string     `json:"category"`
	FromAddress      *string    `json:"from_address"`
	FromNameTemplate *string    `json:"from_name_template"`
	ReplyToAddress   *string    `json:"reply_to_address"`
	DeletedAt        *time.Time `json:"deleted_at"`
	IsActive         bool       `json:"is_active"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

type safeContact struct {
	UUID       string    `json:"uuid"`
	Name       string    `json:"name"`
	Email      *string   `json:"email"`
	Phone      *string   `json:"phone"`
	ExternalID *string   `json:"external_id"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type safeAgent struct {
	UUID        string    `json:"uuid"`
	Kind        string    `json:"kind"`
	DisplayName string    `json:"display_name"`
	IsActive    bool      `json:"is_active"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func mapSafeInbox(in Inbox) safeInbox {
	return safeInbox{
		UUID:             in.UUID,
		Name:             in.Name,
		Channel:          in.Channel,
		Category:         in.Category,
		FromAddress:      in.FromAddress,
		FromNameTemplate: in.FromNameTemplate,
		ReplyToAddress:   in.ReplyToAddress,
		DeletedAt:        in.DeletedAt,
		IsActive:         in.IsActive,
		CreatedAt:        in.CreatedAt,
		UpdatedAt:        in.UpdatedAt,
	}
}

func mapSafeContact(c Contact) safeContact {
	return safeContact{
		UUID:       c.UUID,
		Name:       c.Name,
		Email:      c.Email,
		Phone:      c.Phone,
		ExternalID: c.ExternalID,
		CreatedAt:  c.CreatedAt,
		UpdatedAt:  c.UpdatedAt,
	}
}

func mapSafeAgent(a Agent) safeAgent {
	return safeAgent{
		UUID:        a.UUID,
		Kind:        a.Kind,
		DisplayName: a.DisplayName,
		IsActive:    a.IsActive,
		CreatedAt:   a.CreatedAt,
		UpdatedAt:   a.UpdatedAt,
	}
}

func safeRelation[M any, S any](val *M, loaded bool, convert func(M) S) **S {
	if val == nil && !loaded {
		return nil
	}
	if val == nil {
		var nilSafe *S
		return &nilSafe
	}

	mapped := convert(*val)
	mappedPtr := &mapped

	return &mappedPtr
}
