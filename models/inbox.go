package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/model"
)

const (
	InboxChannelEmail        = "email"
	InboxChannelLivechat     = "livechat"
	InboxChannelWhatsApp     = "whatsapp"
	InboxChannelMeta         = "meta"
	InboxChannelMercadoLibre = "mercadolibre"

	InboxCategoryGeneral = "general"

	InboxMediaIngestionStore  = "store"
	InboxMediaIngestionIgnore = "ignore"
	InboxMediaIngestionReject = "reject"
)

// inboxChannelDefinition declares one supported inbox channel and its capabilities.
type inboxChannelDefinition struct {
	channel            string
	supportsWebhookURL bool
	hasExternalConfig  bool
}

// inboxChannelDefinitions is the canonical ordered list of supported inbox channels.
var inboxChannelDefinitions = []inboxChannelDefinition{
	{channel: InboxChannelEmail},
	{channel: InboxChannelLivechat},
	{channel: InboxChannelWhatsApp, supportsWebhookURL: true, hasExternalConfig: true},
	{channel: InboxChannelMeta},
	{channel: InboxChannelMercadoLibre},
}

// SupportedInboxChannels returns a copy of the supported inbox channels in canonical order.
func SupportedInboxChannels() []string {
	channels := make([]string, len(inboxChannelDefinitions))
	for i, def := range inboxChannelDefinitions {
		channels[i] = def.channel
	}

	return channels
}

// IsSupportedInboxChannel reports whether channel is one of the supported inbox channels.
func IsSupportedInboxChannel(channel string) bool {
	_, ok := inboxChannelDefinitionFor(channel)

	return ok
}

// InboxChannelSupportsWebhookURL reports whether channel exposes a webhook URL.
func InboxChannelSupportsWebhookURL(channel string) bool {
	def, ok := inboxChannelDefinitionFor(channel)

	return ok && def.supportsWebhookURL
}

// InboxChannelHasExternalConfig reports whether channel carries external configuration.
func InboxChannelHasExternalConfig(channel string) bool {
	def, ok := inboxChannelDefinitionFor(channel)

	return ok && def.hasExternalConfig
}

func inboxChannelDefinitionFor(channel string) (inboxChannelDefinition, bool) {
	for _, def := range inboxChannelDefinitions {
		if def.channel == channel {
			return def, true
		}
	}

	return inboxChannelDefinition{}, false
}

// WhatsAppConfigResponse exposes non-secret WhatsApp configuration identifiers
// and boolean presence flags without ever exposing secrets.
type WhatsAppConfigResponse struct {
	PhoneNumberID  string `json:"phone_number_id"`
	WABAID         string `json:"waba_id"`
	APIVersion     string `json:"api_version"`
	HasAccessToken bool   `json:"has_access_token"`
	HasVerifyToken bool   `json:"has_verify_token"`
	HasAppSecret   bool   `json:"has_app_secret"`
}

type Inbox struct {
	model.Model

	ID               int64      `json:"-" db:"id"`
	TenantID         int64      `json:"-" db:"tenant_id"`
	UUID             string     `json:"uuid" db:"uuid"`
	Name             string     `json:"name" db:"name"`
	Channel          string     `json:"channel" db:"channel"`
	Category         string     `json:"category" db:"category,default"`
	EncryptedConfig  string     `json:"-" db:"encrypted_config"`
	WebhookSecret    string     `json:"-" db:"webhook_secret"`
	FromAddress      *string    `json:"from_address" db:"from_address"`
	FromNameTemplate *string    `json:"from_name_template" db:"from_name_template"`
	ReplyToAddress   *string    `json:"reply_to_address" db:"reply_to_address"`
	MediaIngestion   string     `json:"-" db:"media_ingestion,default"`
	DefaultAIAgentID *int64     `json:"-" db:"default_ai_agent_id"`
	DeletedAt        *time.Time `json:"deleted_at" db:"deleted_at"`
	IsActive         bool       `json:"is_active" db:"is_active,default"`
	CreatedAt        time.Time  `json:"created_at" db:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at" db:"updated_at"`

	WhatsAppConfig *WhatsAppConfigResponse `json:"whatsapp_config,omitzero" db:"-"`
	DefaultAIAgent *Agent                  `json:"-" model:"belongs_to,foreign_key=default_ai_agent_id"`
}

func (Inbox) TableName() string {
	return "inboxes"
}

func (Inbox) RouteKeyName() string {
	return "uuid"
}

// IsValidInboxMediaIngestion reports whether mode is a supported inbox media ingestion value.
func IsValidInboxMediaIngestion(mode string) bool {
	return mode == InboxMediaIngestionStore ||
		mode == InboxMediaIngestionIgnore ||
		mode == InboxMediaIngestionReject
}

// DefaultAIAgentQuery returns a tenant-scoped model query for this inbox's optional default AI agent.
func (i Inbox) DefaultAIAgentQuery() *model.Builder[Agent] {
	q := model.Query[Agent]().WhereEq("tenant_id", i.TenantID)
	if i.DefaultAIAgentID == nil {
		return q.WhereNull("id")
	}

	return q.WhereEq("id", *i.DefaultAIAgentID)
}

// HasSecret reports whether the inbox has an encrypted webhook_secret configured.
func (i Inbox) HasSecret() bool {
	return strings.TrimSpace(i.WebhookSecret) != ""
}

// SafeWhatsAppConfig decrypts EncryptedConfig via go.laravel.com/crypt (with
// APP_KEY and APP_PREVIOUS_KEYS support) for whatsapp inboxes and returns a
// restricted summary containing only public identifiers and boolean secret flags.
func (i Inbox) SafeWhatsAppConfig(ctx context.Context) (*WhatsAppConfigResponse, error) {
	if ctx == nil {
		return nil, errors.New("models: context is required")
	}
	if !InboxChannelHasExternalConfig(i.Channel) {
		return nil, nil
	}
	if strings.TrimSpace(i.EncryptedConfig) == "" {
		return &WhatsAppConfigResponse{}, nil
	}

	cfg, err := crypt.Decrypt[encryptedWhatsAppConfig](ctx, i.EncryptedConfig)
	if err != nil {
		return nil, fmt.Errorf("models: decrypt whatsapp config: %w", err)
	}

	return &WhatsAppConfigResponse{
		PhoneNumberID:  strings.TrimSpace(cfg.PhoneNumberID),
		WABAID:         strings.TrimSpace(cfg.WABAID),
		APIVersion:     strings.TrimSpace(cfg.APIVersion),
		HasAccessToken: strings.TrimSpace(cfg.AccessToken) != "",
		HasVerifyToken: strings.TrimSpace(cfg.VerifyToken) != "",
		HasAppSecret:   strings.TrimSpace(cfg.AppSecret) != "",
	}, nil
}

// WithSafeWhatsAppConfig returns a copy of i with WhatsAppConfig populated
// from EncryptedConfig when Channel is whatsapp.
func (i Inbox) WithSafeWhatsAppConfig(ctx context.Context) (Inbox, error) {
	if ctx == nil {
		return Inbox{}, errors.New("models: context is required")
	}
	if !InboxChannelHasExternalConfig(i.Channel) {
		i.WhatsAppConfig = nil
		return i, nil
	}

	waCfg, err := i.SafeWhatsAppConfig(ctx)
	if err != nil {
		return Inbox{}, err
	}

	i.WhatsAppConfig = waCfg

	return i, nil
}

// MarshalJSON serializes only public snake_case inbox fields without internal
// IDs, encrypted_config, webhook_secret, or plaintext WhatsApp secrets.
func (i Inbox) MarshalJSON() ([]byte, error) {
	var waCfg *WhatsAppConfigResponse
	if InboxChannelHasExternalConfig(i.Channel) && i.WhatsAppConfig != nil {
		copied := WhatsAppConfigResponse{
			PhoneNumberID:  strings.TrimSpace(i.WhatsAppConfig.PhoneNumberID),
			WABAID:         strings.TrimSpace(i.WhatsAppConfig.WABAID),
			APIVersion:     strings.TrimSpace(i.WhatsAppConfig.APIVersion),
			HasAccessToken: i.WhatsAppConfig.HasAccessToken,
			HasVerifyToken: i.WhatsAppConfig.HasVerifyToken,
			HasAppSecret:   i.WhatsAppConfig.HasAppSecret,
		}
		waCfg = &copied
	}

	payload := safeInboxResponse{
		UUID:             i.UUID,
		Name:             i.Name,
		Channel:          i.Channel,
		Category:         i.Category,
		FromAddress:      i.FromAddress,
		FromNameTemplate: i.FromNameTemplate,
		ReplyToAddress:   i.ReplyToAddress,
		DeletedAt:        i.DeletedAt,
		IsActive:         i.IsActive,
		HasSecret:        i.HasSecret(),
		WhatsAppConfig:   waCfg,
		CreatedAt:        i.CreatedAt,
		UpdatedAt:        i.UpdatedAt,
	}

	return json.Marshal(payload)
}

type encryptedWhatsAppConfig struct {
	PhoneNumberID string `json:"phone_number_id"`
	AccessToken   string `json:"access_token"`
	VerifyToken   string `json:"verify_token"`
	WABAID        string `json:"waba_id"`
	APIVersion    string `json:"api_version"`
	AppSecret     string `json:"app_secret"`
}

type safeInboxResponse struct {
	UUID             string                  `json:"uuid"`
	Name             string                  `json:"name"`
	Channel          string                  `json:"channel"`
	Category         string                  `json:"category"`
	FromAddress      *string                 `json:"from_address"`
	FromNameTemplate *string                 `json:"from_name_template"`
	ReplyToAddress   *string                 `json:"reply_to_address"`
	DeletedAt        *time.Time              `json:"deleted_at"`
	IsActive         bool                    `json:"is_active"`
	HasSecret        bool                    `json:"has_secret"`
	WhatsAppConfig   *WhatsAppConfigResponse `json:"whatsapp_config,omitzero"`
	CreatedAt        time.Time               `json:"created_at"`
	UpdatedAt        time.Time               `json:"updated_at"`
}
