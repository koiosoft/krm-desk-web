package models

import (
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
)

const (
	ConversationStatusOpen      = "open"
	ConversationStatusAbandoned = "abandoned"
	ConversationStatusResolved  = "resolved"
)

type Conversation struct {
	model.Model

	ID               int64                   `json:"id" db:"id"`
	TenantID         int64                   `json:"tenant_id" db:"tenant_id"`
	UUID             string                  `json:"uuid" db:"uuid"`
	InboxID          int64                   `json:"inbox_id" db:"inbox_id"`
	ContactID        int64                   `json:"contact_id" db:"contact_id"`
	AssignedAgentID  *int64                  `json:"assigned_agent_id" db:"assigned_agent_id"`
	Status           string                  `json:"status" db:"status,default"`
	Subject          *string                 `json:"subject" db:"subject"`
	ExternalThreadID *string                 `json:"external_thread_id" db:"external_thread_id"`
	ChannelMetadata  db.JSON[map[string]any] `json:"channel_metadata" db:"channel_metadata,default"`
	LastMessageAt    *time.Time              `json:"last_message_at" db:"last_message_at"`
	CreatedAt        time.Time               `json:"created_at" db:"created_at"`
	UpdatedAt        time.Time               `json:"updated_at" db:"updated_at"`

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
