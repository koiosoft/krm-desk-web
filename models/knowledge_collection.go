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
	KnowledgeCollectionKindBusinessSnippets = "business_snippets"

	KnowledgeCollectionVisibilityAIOnly = "ai_only"
)

type KnowledgeCollection struct {
	model.Model

	ID               int64     `json:"-" db:"id"`
	TenantID         int64     `json:"-" db:"tenant_id"`
	UUID             string    `json:"uuid" db:"uuid"`
	Name             string    `json:"name" db:"name"`
	Slug             string    `json:"slug" db:"slug"`
	Kind             string    `json:"kind" db:"kind,default"`
	Visibility       string    `json:"visibility" db:"visibility,default"`
	EmbeddingModelID *int64    `json:"-" db:"embedding_model_id"`
	IsActive         bool      `json:"is_active" db:"is_active,default"`
	CreatedAt        time.Time `json:"created_at" db:"created_at"`
	UpdatedAt        time.Time `json:"updated_at" db:"updated_at"`

	Tenant         *Tenant         `json:"tenant,omitzero" model:"belongs_to"`
	EmbeddingModel *AIModel        `json:"embedding_model,omitzero" model:"belongs_to,foreign_key=embedding_model_id"`
	Items          []KnowledgeItem `json:"items,omitzero" model:"has_many,foreign_key=collection_id"`
}

func (KnowledgeCollection) TableName() string {
	return "knowledge_collections"
}

func (KnowledgeCollection) RouteKeyName() string {
	return "uuid"
}

func (c *KnowledgeCollection) Creating(_ context.Context) error {
	if strings.TrimSpace(c.UUID) == "" {
		c.UUID = str.UUID7()
	}

	return nil
}

// IsValidKnowledgeCollectionKind reports whether kind is a supported knowledge collection kind.
func IsValidKnowledgeCollectionKind(kind string) bool {
	return kind == KnowledgeCollectionKindBusinessSnippets
}

// IsValidKnowledgeCollectionVisibility reports whether visibility is a supported collection visibility.
func IsValidKnowledgeCollectionVisibility(visibility string) bool {
	return visibility == KnowledgeCollectionVisibilityAIOnly
}

// EmbeddingModelQuery returns a tenant-scoped model query for this collection's optional embedding AIModel.
func (c KnowledgeCollection) EmbeddingModelQuery() *model.Builder[AIModel] {
	q := model.Query[AIModel]().WhereEq("tenant_id", c.TenantID)
	if c.EmbeddingModelID == nil {
		return q.WhereNull("id")
	}

	return q.WhereEq("id", *c.EmbeddingModelID)
}

// ItemsQuery returns a tenant-scoped model query for knowledge items in this collection.
func (c KnowledgeCollection) ItemsQuery() *model.Builder[KnowledgeItem] {
	return model.Related[KnowledgeItem](&c, "items").WhereEq("tenant_id", c.TenantID)
}

// KnowledgeCollectionsForTenant scopes a model query to knowledge collections owned by tenantID.
func KnowledgeCollectionsForTenant(tenantID int64) func(*model.Builder[KnowledgeCollection]) *model.Builder[KnowledgeCollection] {
	return func(q *model.Builder[KnowledgeCollection]) *model.Builder[KnowledgeCollection] {
		return q.WhereEq("tenant_id", tenantID)
	}
}

// ActiveKnowledgeCollections scopes a model query to active knowledge collections.
func ActiveKnowledgeCollections(q *model.Builder[KnowledgeCollection]) *model.Builder[KnowledgeCollection] {
	return q.WhereEq("is_active", true)
}

// KnowledgeCollectionsWithTenantEmbeddingModel scopes a KnowledgeCollection query to tenantID
// and eager-loads its embedding_model constrained to the same tenant.
func KnowledgeCollectionsWithTenantEmbeddingModel(tenantID int64) func(*model.Builder[KnowledgeCollection]) *model.Builder[KnowledgeCollection] {
	return func(q *model.Builder[KnowledgeCollection]) *model.Builder[KnowledgeCollection] {
		return q.WhereEq("tenant_id", tenantID).
			WithWhere("embedding_model", func(mq *model.Builder[AIModel]) *model.Builder[AIModel] {
				return mq.WhereEq("tenant_id", tenantID)
			})
	}
}

// KnowledgeCollectionsTable returns a tenant-scoped *db.Query over knowledge_collections.
func KnowledgeCollectionsTable(tenantID int64) *db.Query {
	return db.Table(KnowledgeCollection{}.TableName()).WhereEq("tenant_id", tenantID)
}

// MarshalJSON serializes only public snake_case KnowledgeCollection fields without internal IDs.
func (c KnowledgeCollection) MarshalJSON() ([]byte, error) {
	var itemsPayload *[]KnowledgeItem
	if c.RelationLoaded("items") {
		loaded := c.Items
		if loaded == nil {
			loaded = []KnowledgeItem{}
		}
		itemsPayload = &loaded
	} else if len(c.Items) > 0 {
		loaded := c.Items
		itemsPayload = &loaded
	}

	payload := safeKnowledgeCollectionResponse{
		UUID:           c.UUID,
		Name:           c.Name,
		Slug:           c.Slug,
		Kind:           c.Kind,
		Visibility:     c.Visibility,
		IsActive:       c.IsActive,
		CreatedAt:      c.CreatedAt,
		UpdatedAt:      c.UpdatedAt,
		Tenant:         safeRelation(c.Tenant, c.RelationLoaded("tenant"), mapSafeTenant),
		EmbeddingModel: safeRelation(c.EmbeddingModel, c.RelationLoaded("embedding_model"), identityAIModel),
		Items:          itemsPayload,
	}

	return json.Marshal(payload)
}

// LogValue logs safe KnowledgeCollection metadata without internal IDs.
func (c KnowledgeCollection) LogValue() slog.Value {
	attrs := []slog.Attr{
		slog.String("uuid", c.UUID),
		slog.String("name", c.Name),
		slog.String("slug", c.Slug),
		slog.String("kind", c.Kind),
		slog.String("visibility", c.Visibility),
		slog.Bool("is_active", c.IsActive),
	}
	if c.EmbeddingModel != nil {
		attrs = append(attrs, slog.Any("embedding_model", *c.EmbeddingModel))
	}

	return slog.GroupValue(attrs...)
}

// Format prevents fmt formatting verbs from leaking internal IDs.
func (c KnowledgeCollection) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(
		f,
		"KnowledgeCollection{uuid:%q, slug:%q, kind:%q, visibility:%q, is_active:%t}",
		c.UUID,
		c.Slug,
		c.Kind,
		c.Visibility,
		c.IsActive,
	)
}

func mapSafeKnowledgeCollection(c KnowledgeCollection) safeKnowledgeCollectionSummary {
	return safeKnowledgeCollectionSummary{
		UUID:           c.UUID,
		Name:           c.Name,
		Slug:           c.Slug,
		Kind:           c.Kind,
		Visibility:     c.Visibility,
		IsActive:       c.IsActive,
		CreatedAt:      c.CreatedAt,
		UpdatedAt:      c.UpdatedAt,
		Tenant:         safeRelation(c.Tenant, c.RelationLoaded("tenant"), mapSafeTenant),
		EmbeddingModel: safeRelation(c.EmbeddingModel, c.RelationLoaded("embedding_model"), identityAIModel),
	}
}

type safeKnowledgeCollectionSummary struct {
	UUID           string       `json:"uuid"`
	Name           string       `json:"name"`
	Slug           string       `json:"slug"`
	Kind           string       `json:"kind"`
	Visibility     string       `json:"visibility"`
	IsActive       bool         `json:"is_active"`
	CreatedAt      time.Time    `json:"created_at"`
	UpdatedAt      time.Time    `json:"updated_at"`
	Tenant         **safeTenant `json:"tenant,omitzero"`
	EmbeddingModel **AIModel    `json:"embedding_model,omitzero"`
}

type safeKnowledgeCollectionResponse struct {
	UUID           string           `json:"uuid"`
	Name           string           `json:"name"`
	Slug           string           `json:"slug"`
	Kind           string           `json:"kind"`
	Visibility     string           `json:"visibility"`
	IsActive       bool             `json:"is_active"`
	CreatedAt      time.Time        `json:"created_at"`
	UpdatedAt      time.Time        `json:"updated_at"`
	Tenant         **safeTenant     `json:"tenant,omitzero"`
	EmbeddingModel **AIModel        `json:"embedding_model,omitzero"`
	Items          *[]KnowledgeItem `json:"items,omitzero"`
}
