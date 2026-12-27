package models

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"
)

const (
	AIProviderDriverOpenAICompatible = "openai_compatible"
)

type AIProvider struct {
	model.Model

	ID              int64                      `json:"-" db:"id"`
	TenantID        int64                      `json:"-" db:"tenant_id"`
	UUID            string                     `json:"uuid" db:"uuid"`
	Name            string                     `json:"name" db:"name"`
	Driver          string                     `json:"driver" db:"driver,default"`
	BaseURL         string                     `json:"base_url" db:"base_url"`
	EncryptedAPIKey *string                    `json:"-" db:"encrypted_api_key"`
	ExtraHeaders    db.JSON[map[string]string] `json:"extra_headers" db:"extra_headers,default"`
	IsActive        bool                       `json:"is_active" db:"is_active,default"`
	CreatedAt       time.Time                  `json:"created_at" db:"created_at"`
	UpdatedAt       time.Time                  `json:"updated_at" db:"updated_at"`

	Tenant *Tenant   `json:"tenant,omitzero" model:"belongs_to"`
	Models []AIModel `json:"models,omitzero" model:"has_many,foreign_key=ai_provider_id"`
}

func (AIProvider) TableName() string {
	return "ai_providers"
}

func (AIProvider) RouteKeyName() string {
	return "uuid"
}

func (p *AIProvider) Creating(_ context.Context) error {
	if strings.TrimSpace(p.UUID) == "" {
		p.UUID = str.UUID7()
	}

	return nil
}

// IsValidAIProviderDriver reports whether driver is a supported AI provider driver.
func IsValidAIProviderDriver(driver string) bool {
	return driver == AIProviderDriverOpenAICompatible
}

// HasAPIKey reports whether the provider has a non-empty encrypted_api_key stored.
func (p AIProvider) HasAPIKey() bool {
	return p.EncryptedAPIKey != nil && strings.TrimSpace(*p.EncryptedAPIKey) != ""
}

// ModelsQuery returns a tenant-scoped model query for this provider's models.
func (p AIProvider) ModelsQuery() *model.Builder[AIModel] {
	return model.Related[AIModel](&p, "models").WhereEq("tenant_id", p.TenantID)
}

// AIProvidersForTenant scopes a model query to providers owned by tenantID.
func AIProvidersForTenant(tenantID int64) func(*model.Builder[AIProvider]) *model.Builder[AIProvider] {
	return func(q *model.Builder[AIProvider]) *model.Builder[AIProvider] {
		return q.WhereEq("tenant_id", tenantID)
	}
}

// ActiveAIProviders scopes a model query to active providers.
func ActiveAIProviders(q *model.Builder[AIProvider]) *model.Builder[AIProvider] {
	return q.WhereEq("is_active", true)
}

// AIProvidersTable returns a tenant-scoped *db.Query over ai_providers.
func AIProvidersTable(tenantID int64) *db.Query {
	return db.Table(AIProvider{}.TableName()).WhereEq("tenant_id", tenantID)
}

// MarshalJSON serializes only public snake_case provider fields for HTTP,
// Inertia, and Reverb payloads without internal IDs or encrypted_api_key.
func (p AIProvider) MarshalJSON() ([]byte, error) {
	extraHeaders := p.ExtraHeaders.V
	if extraHeaders == nil {
		extraHeaders = map[string]string{}
	}

	var modelsPayload *[]AIModel
	if p.RelationLoaded("models") {
		loaded := p.Models
		if loaded == nil {
			loaded = []AIModel{}
		}
		modelsPayload = &loaded
	} else if len(p.Models) > 0 {
		loaded := p.Models
		modelsPayload = &loaded
	}

	payload := safeAIProviderResponse{
		UUID:         p.UUID,
		Name:         p.Name,
		Driver:       p.Driver,
		BaseURL:      p.BaseURL,
		ExtraHeaders: extraHeaders,
		HasAPIKey:    p.HasAPIKey(),
		IsActive:     p.IsActive,
		CreatedAt:    p.CreatedAt,
		UpdatedAt:    p.UpdatedAt,
		Tenant:       safeRelation(p.Tenant, p.RelationLoaded("tenant"), mapSafeTenant),
		Models:       modelsPayload,
	}

	return json.Marshal(payload)
}

// LogValue redacts encrypted_api_key and internal identifiers from slog output.
func (p AIProvider) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("uuid", p.UUID),
		slog.String("name", p.Name),
		slog.String("driver", p.Driver),
		slog.String("base_url", p.BaseURL),
		slog.Bool("has_api_key", p.HasAPIKey()),
		slog.Bool("is_active", p.IsActive),
	)
}

// Format prevents fmt formatting verbs from leaking encrypted_api_key into logs.
func (p AIProvider) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(
		f,
		"AIProvider{uuid:%q, name:%q, driver:%q, base_url:%q, has_api_key:%t, is_active:%t}",
		p.UUID,
		p.Name,
		p.Driver,
		p.BaseURL,
		p.HasAPIKey(),
		p.IsActive,
	)
}

type safeAIProviderResponse struct {
	UUID         string            `json:"uuid"`
	Name         string            `json:"name"`
	Driver       string            `json:"driver"`
	BaseURL      string            `json:"base_url"`
	ExtraHeaders map[string]string `json:"extra_headers"`
	HasAPIKey    bool              `json:"has_api_key"`
	IsActive     bool              `json:"is_active"`
	CreatedAt    time.Time         `json:"created_at"`
	UpdatedAt    time.Time         `json:"updated_at"`
	Tenant       **safeTenant      `json:"tenant,omitzero"`
	Models       *[]AIModel        `json:"models,omitzero"`
}
