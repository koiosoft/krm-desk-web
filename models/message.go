package models

import (
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
)

const (
	MessageDirectionInbound      = "inbound"
	MessageDirectionOutbound     = "outbound"
	MessageDirectionInternalNote = "internal_note"

	MessageSenderTypeContact = "contact"
	MessageSenderTypeAgent   = "agent"
	MessageSenderTypeSystem  = "system"

	MessageDeliveryStatusPending    = "pending"
	MessageDeliveryStatusProcessing = "processing"
	MessageDeliveryStatusSent       = "sent"
	MessageDeliveryStatusFailed     = "failed"
)

type Message struct {
	model.Model

	ID                int64                   `json:"id" db:"id"`
	TenantID          int64                   `json:"tenant_id" db:"tenant_id"`
	UUID              string                  `json:"uuid" db:"uuid"`
	ConversationID    int64                   `json:"conversation_id" db:"conversation_id"`
	Direction         string                  `json:"direction" db:"direction"`
	SenderType        string                  `json:"sender_type" db:"sender_type"`
	SenderAgentID     *int64                  `json:"sender_agent_id" db:"sender_agent_id"`
	Body              string                  `json:"body" db:"body"`
	DeliveryStatus    string                  `json:"delivery_status" db:"delivery_status"`
	ExternalMessageID *string                 `json:"external_message_id" db:"external_message_id"`
	ChannelMetadata   db.JSON[map[string]any] `json:"channel_metadata" db:"channel_metadata,default"`
	Attempts          int64                   `json:"attempts" db:"attempts,default"`
	LastError         *string                 `json:"last_error" db:"last_error"`
	CreatedAt         time.Time               `json:"created_at" db:"created_at"`
	UpdatedAt         time.Time               `json:"updated_at" db:"updated_at"`

	Conversation *Conversation `json:"conversation,omitzero" model:"belongs_to"`
	SenderAgent  *Agent        `json:"sender_agent,omitzero" model:"belongs_to"`
}

func (Message) TableName() string {
	return "messages"
}

func (Message) RouteKeyName() string {
	return "uuid"
}
