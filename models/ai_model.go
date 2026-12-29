package models

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"
)

const (
	AIModelCreditTier1x = "1x"
	AIModelCreditTier5x = "5x"

	AIModelKindChat      = "chat"
	AIModelKindEmbedding = "embedding"

	AIModelMinEmbeddingDimensions = 1
	AIModelMaxEmbeddingDimensions = 4096
)

type AIModel struct {
	model.Model

	ID                  int64     `json:"-" db:"id"`
	TenantID            int64     `json:"-" db:"tenant_id"`
	UUID                string    `json:"uuid" db:"uuid"`
	AIProviderID        int64     `json:"-" db:"ai_provider_id"`
	Name                string    `json:"name" db:"name"`
	ModelSlug           string    `json:"model_slug" db:"model_slug"`
	ModelKind           string    `json:"model_kind" db:"model_kind,default"`
	EmbeddingDimensions *int      `json:"embedding_dimensions" db:"embedding_dimensions"`
	SupportsVision      bool      `json:"supports_vision" db:"supports_vision,default"`
	CreditTier          string    `json:"credit_tier" db:"credit_tier,default"`
	DefaultTemperature  *float64  `json:"default_temperature" db:"default_temperature"`
	DefaultMaxTokens    *int      `json:"default_max_tokens" db:"default_max_tokens"`
	TimeoutMS           *int      `json:"timeout_ms" db:"timeout_ms"`
	IsActive            bool      `json:"is_active" db:"is_active,default"`
	CreatedAt           time.Time `json:"created_at" db:"created_at"`
	UpdatedAt           time.Time `json:"updated_at" db:"updated_at"`

	Tenant   *Tenant     `json:"tenant,omitzero" model:"belongs_to"`
	Provider *AIProvider `json:"provider,omitzero" model:"belongs_to,foreign_key=ai_provider_id"`
}

func (AIModel) TableName() string {
	return "ai_models"
}

func (AIModel) RouteKeyName() string {
	return "uuid"
}

func (m *AIModel) Creating(_ context.Context) error {
	if strings.TrimSpace(m.UUID) == "" {
		m.UUID = str.UUID7()
	}

	return nil
}

// IsValidAIModelCreditTier reports whether tier is a supported credit tier.
func IsValidAIModelCreditTier(tier string) bool {
	return tier == AIModelCreditTier1x || tier == AIModelCreditTier5x
}

// IsValidAIModelKind reports whether kind is a supported AI model kind.
func IsValidAIModelKind(kind string) bool {
	return kind == AIModelKindChat || kind == AIModelKindEmbedding
}

// IsValidAIModelEmbeddingDimensions reports whether dimensions is within the allowed embedding range (1..4096).
func IsValidAIModelEmbeddingDimensions(dimensions int) bool {
	return dimensions >= AIModelMinEmbeddingDimensions && dimensions <= AIModelMaxEmbeddingDimensions
}

// ProviderQuery returns a tenant-scoped model query for this model's provider.
func (m AIModel) ProviderQuery() *model.Builder[AIProvider] {
	return model.Query[AIProvider]().
		WhereEq("tenant_id", m.TenantID).
		WhereEq("id", m.AIProviderID)
}

// AIModelsForTenant scopes a model query to AI models owned by tenantID.
func AIModelsForTenant(tenantID int64) func(*model.Builder[AIModel]) *model.Builder[AIModel] {
	return func(q *model.Builder[AIModel]) *model.Builder[AIModel] {
		return q.WhereEq("tenant_id", tenantID)
	}
}

// AIModelsForProvider scopes a model query to models belonging to providerID within tenantID.
func AIModelsForProvider(tenantID, providerID int64) func(*model.Builder[AIModel]) *model.Builder[AIModel] {
	return func(q *model.Builder[AIModel]) *model.Builder[AIModel] {
		return q.WhereEq("tenant_id", tenantID).WhereEq("ai_provider_id", providerID)
	}
}

// ActiveAIModels scopes a model query to active AI models.
func ActiveAIModels(q *model.Builder[AIModel]) *model.Builder[AIModel] {
	return q.WhereEq("is_active", true)
}

// AIModelsWithKind scopes a model query to AI models matching kind.
func AIModelsWithKind(kind string) func(*model.Builder[AIModel]) *model.Builder[AIModel] {
	return func(q *model.Builder[AIModel]) *model.Builder[AIModel] {
		return q.WhereEq("model_kind", kind)
	}
}

// AIModelsWithTenantProvider scopes an AIModel query to tenantID and eager-loads
// its provider constrained to the same tenant.
func AIModelsWithTenantProvider(tenantID int64) func(*model.Builder[AIModel]) *model.Builder[AIModel] {
	return func(q *model.Builder[AIModel]) *model.Builder[AIModel] {
		return q.WhereEq("tenant_id", tenantID).
			WithWhere("provider", func(pq *model.Builder[AIProvider]) *model.Builder[AIProvider] {
				return pq.WhereEq("tenant_id", tenantID)
			})
	}
}

// AIModelsTable returns a tenant-scoped *db.Query over ai_models.
func AIModelsTable(tenantID int64) *db.Query {
	return db.Table(AIModel{}.TableName()).WhereEq("tenant_id", tenantID)
}

// AIModelsWithProviderTable returns a tenant-scoped *db.Query joining ai_models
// with ai_providers on both ai_provider_id and tenant_id.
func AIModelsWithProviderTable(tenantID int64) *db.Query {
	return db.Table("ai_models AS m").
		JoinOn("ai_providers AS p", func(q *db.Query) *db.Query {
			return q.WhereColumn("p.id", "=", "m.ai_provider_id").
				WhereColumn("p.tenant_id", "=", "m.tenant_id")
		}).
		WhereEq("m.tenant_id", tenantID)
}

// LogValue logs safe AIModel attributes without internal IDs or provider secrets.
func (m AIModel) LogValue() slog.Value {
	attrs := []slog.Attr{
		slog.String("uuid", m.UUID),
		slog.String("name", m.Name),
		slog.String("model_slug", m.ModelSlug),
		slog.String("model_kind", m.ModelKind),
		slog.Bool("supports_vision", m.SupportsVision),
		slog.String("credit_tier", m.CreditTier),
		slog.Bool("is_active", m.IsActive),
	}
	if m.EmbeddingDimensions != nil {
		attrs = append(attrs, slog.Int("embedding_dimensions", *m.EmbeddingDimensions))
	}
	if m.Provider != nil {
		attrs = append(attrs, slog.Any("provider", *m.Provider))
	}

	return slog.GroupValue(attrs...)
}
