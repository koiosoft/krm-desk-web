package models

import (
	"time"

	"go.laravel.com/model"
)

const (
	InboxChannelEmail        = "email"
	InboxChannelLivechat     = "livechat"
	InboxChannelWhatsApp     = "whatsapp"
	InboxChannelMeta         = "meta"
	InboxChannelMercadoLibre = "mercadolibre"

	InboxCategoryGeneral = "general"
)

type Inbox struct {
	model.Model

	ID               int64      `json:"id" db:"id"`
	TenantID         int64      `json:"tenant_id" db:"tenant_id"`
	UUID             string     `json:"uuid" db:"uuid"`
	Name             string     `json:"name" db:"name"`
	Channel          string     `json:"channel" db:"channel"`
	Category         string     `json:"category" db:"category,default"`
	EncryptedConfig  string     `json:"-" db:"encrypted_config"`
	WebhookSecret    string     `json:"-" db:"webhook_secret"`
	FromAddress      *string    `json:"from_address" db:"from_address"`
	FromNameTemplate *string    `json:"from_name_template" db:"from_name_template"`
	ReplyToAddress   *string    `json:"reply_to_address" db:"reply_to_address"`
	DeletedAt        *time.Time `json:"deleted_at" db:"deleted_at"`
	IsActive         bool       `json:"is_active" db:"is_active,default"`
	CreatedAt        time.Time  `json:"created_at" db:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at" db:"updated_at"`
}

func (Inbox) TableName() string {
	return "inboxes"
}

func (Inbox) RouteKeyName() string {
	return "uuid"
}
