package models

import (
	"encoding/json"
	"time"

	"go.laravel.com/model"
)

const (
	AttachmentStorageDiskLocal = "local"
	AttachmentStorageDiskS3    = "s3"

	AttachmentStatusPending = "pending"
	AttachmentStatusReady   = "ready"
	AttachmentStatusFailed  = "failed"
)

type Attachment struct {
	model.Model

	ID               int64     `json:"-" db:"id"`
	TenantID         int64     `json:"-" db:"tenant_id"`
	UUID             string    `json:"uuid" db:"uuid"`
	ConversationID   int64     `json:"-" db:"conversation_id"`
	MessageID        int64     `json:"-" db:"message_id"`
	StorageDisk      string    `json:"-" db:"storage_disk,default"`
	StoragePath      string    `json:"-" db:"storage_path"`
	OriginalFilename string    `json:"original_filename" db:"original_filename"`
	MimeType         string    `json:"mime_type" db:"mime_type"`
	SizeBytes        int64     `json:"size_bytes" db:"size_bytes"`
	ExternalMediaID  *string   `json:"external_media_id" db:"external_media_id"`
	Status           string    `json:"status" db:"status,default"`
	LastError        *string   `json:"-" db:"last_error"`
	CreatedAt        time.Time `json:"created_at" db:"created_at"`
	UpdatedAt        time.Time `json:"updated_at" db:"updated_at"`

	Tenant       *Tenant       `json:"tenant,omitzero" model:"belongs_to"`
	Conversation *Conversation `json:"conversation,omitzero" model:"belongs_to"`
	Message      *Message      `json:"message,omitzero" model:"belongs_to"`
}

func (Attachment) TableName() string {
	return "attachments"
}

func (Attachment) RouteKeyName() string {
	return "uuid"
}

// MarshalJSON serializes only public snake_case attachment fields and
// sanitized relationship summaries without internal IDs, storage paths, or
// raw last_error values.
func (a Attachment) MarshalJSON() ([]byte, error) {
	payload := safeAttachment{
		UUID:             a.UUID,
		OriginalFilename: a.OriginalFilename,
		MimeType:         a.MimeType,
		SizeBytes:        a.SizeBytes,
		ExternalMediaID:  a.ExternalMediaID,
		Status:           a.Status,
		CreatedAt:        a.CreatedAt,
		UpdatedAt:        a.UpdatedAt,
		Tenant:           safeRelation(a.Tenant, a.RelationLoaded("tenant"), mapSafeTenant),
		Conversation:     safeRelation(a.Conversation, a.RelationLoaded("conversation"), identityConversation),
		Message:          safeRelation(a.Message, a.RelationLoaded("message"), mapSafeAttachmentMessage),
	}

	return json.Marshal(payload)
}

type safeAttachment struct {
	UUID             string              `json:"uuid"`
	OriginalFilename string              `json:"original_filename"`
	MimeType         string              `json:"mime_type"`
	SizeBytes        int64               `json:"size_bytes"`
	ExternalMediaID  *string             `json:"external_media_id"`
	Status           string              `json:"status"`
	CreatedAt        time.Time           `json:"created_at"`
	UpdatedAt        time.Time           `json:"updated_at"`
	Tenant           **safeTenant        `json:"tenant,omitzero"`
	Conversation     **Conversation      `json:"conversation,omitzero"`
	Message          **safeAttachmentMsg `json:"message,omitzero"`
}

type safeTenant struct {
	UUID         string    `json:"uuid"`
	Name         string    `json:"name"`
	Slug         string    `json:"slug"`
	BrandPrimary string    `json:"brand_primary"`
	BrandAccent  string    `json:"brand_accent"`
	LogoURL      *string   `json:"logo_url"`
	IsActive     bool      `json:"is_active"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type safeAttachmentMsg struct {
	UUID              string         `json:"uuid"`
	Direction         string         `json:"direction"`
	SenderType        string         `json:"sender_type"`
	Body              string         `json:"body"`
	DeliveryStatus    string         `json:"delivery_status"`
	ExternalMessageID *string        `json:"external_message_id"`
	ChannelMetadata   map[string]any `json:"channel_metadata"`
	Attempts          int64          `json:"attempts"`
	CreatedAt         time.Time      `json:"created_at"`
	UpdatedAt         time.Time      `json:"updated_at"`
	SenderAgent       **safeAgent    `json:"sender_agent,omitzero"`
}

func mapSafeTenant(t Tenant) safeTenant {
	return safeTenant{
		UUID:         t.UUID,
		Name:         t.Name,
		Slug:         t.Slug,
		BrandPrimary: t.BrandPrimary,
		BrandAccent:  t.BrandAccent,
		LogoURL:      t.LogoURL,
		IsActive:     t.IsActive,
		CreatedAt:    t.CreatedAt,
		UpdatedAt:    t.UpdatedAt,
	}
}

func identityConversation(c Conversation) Conversation {
	return c
}

func mapSafeAttachmentMessage(m Message) safeAttachmentMsg {
	channelMetadata := m.ChannelMetadata.V
	if channelMetadata == nil {
		channelMetadata = map[string]any{}
	}

	return safeAttachmentMsg{
		UUID:              m.UUID,
		Direction:         m.Direction,
		SenderType:        m.SenderType,
		Body:              m.Body,
		DeliveryStatus:    m.DeliveryStatus,
		ExternalMessageID: m.ExternalMessageID,
		ChannelMetadata:   channelMetadata,
		Attempts:          m.Attempts,
		CreatedAt:         m.CreatedAt,
		UpdatedAt:         m.UpdatedAt,
		SenderAgent:       safeRelation(m.SenderAgent, m.RelationLoaded("sender_agent"), mapSafeAgent),
	}
}
