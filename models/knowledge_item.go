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
	KnowledgeItemInjectionModeAlwaysInclude = "always_include"
	KnowledgeItemInjectionModeOnDemand      = "on_demand"

	KnowledgeItemIndexStatusPending = "pending"
	KnowledgeItemIndexStatusReady   = "ready"
	KnowledgeItemIndexStatusFailed  = "failed"

	KnowledgeItemDefaultPriority = 100
)

type KnowledgeItem struct {
	model.Model

	ID            int64                   `json:"-" db:"id"`
	TenantID      int64                   `json:"-" db:"tenant_id"`
	UUID          string                  `json:"uuid" db:"uuid"`
	CollectionID  int64                   `json:"-" db:"collection_id"`
	Slug          string                  `json:"slug" db:"slug"`
	Title         string                  `json:"title" db:"title"`
	Content       string                  `json:"content" db:"content"`
	InjectionMode string                  `json:"injection_mode" db:"injection_mode,default"`
	Priority      int                     `json:"priority" db:"priority,default"`
	ContentHash   string                  `json:"content_hash" db:"content_hash"`
	IndexStatus   string                  `json:"index_status" db:"index_status,default"`
	LastError     *string                 `json:"-" db:"last_error"`
	IsActive      bool                    `json:"is_active" db:"is_active,default"`
	Metadata      db.JSON[map[string]any] `json:"metadata" db:"metadata,default"`
	CreatedAt     time.Time               `json:"created_at" db:"created_at"`
	UpdatedAt     time.Time               `json:"updated_at" db:"updated_at"`

	Tenant     *Tenant              `json:"tenant,omitzero" model:"belongs_to"`
	Collection *KnowledgeCollection `json:"collection,omitzero" model:"belongs_to,foreign_key=collection_id"`
}

func (KnowledgeItem) TableName() string {
	return "knowledge_items"
}

func (KnowledgeItem) RouteKeyName() string {
	return "uuid"
}

func (i *KnowledgeItem) Creating(_ context.Context) error {
	if i.LastError != nil {
		i.LastError = SanitizeAITurnLogError(*i.LastError)
	}

	if strings.TrimSpace(i.UUID) == "" {
		i.UUID = str.UUID7()
	}

	return nil
}

func (i *KnowledgeItem) Updating(_ context.Context, values db.Values) error {
	if raw, exists := values["last_error"]; exists {
		switch v := raw.(type) {
		case *string:
			if v == nil {
				values["last_error"] = nil
			} else {
				values["last_error"] = SanitizeAITurnLogError(*v)
			}
		case string:
			values["last_error"] = SanitizeAITurnLogError(v)
		}
	}

	return nil
}

// IsValidKnowledgeItemInjectionMode reports whether mode is a supported injection mode.
func IsValidKnowledgeItemInjectionMode(mode string) bool {
	return mode == KnowledgeItemInjectionModeAlwaysInclude || mode == KnowledgeItemInjectionModeOnDemand
}

// IsValidKnowledgeItemIndexStatus reports whether status is a supported indexing state.
func IsValidKnowledgeItemIndexStatus(status string) bool {
	return status == KnowledgeItemIndexStatusPending ||
		status == KnowledgeItemIndexStatusReady ||
		status == KnowledgeItemIndexStatusFailed
}

// HasError reports whether the knowledge item currently has a non-empty last_error value.
func (i KnowledgeItem) HasError() bool {
	return i.LastError != nil && strings.TrimSpace(*i.LastError) != ""
}

// SanitizedLastError returns a redacted, bounded copy of last_error suitable for
// internal indexing diagnostics and API responses.
func (i KnowledgeItem) SanitizedLastError() *string {
	if i.LastError == nil {
		return nil
	}

	return SanitizeAITurnLogError(*i.LastError)
}

// CollectionQuery returns a tenant-scoped model query for this item's KnowledgeCollection.
func (i KnowledgeItem) CollectionQuery() *model.Builder[KnowledgeCollection] {
	return model.Query[KnowledgeCollection]().
		WhereEq("tenant_id", i.TenantID).
		WhereEq("id", i.CollectionID)
}

// KnowledgeItemsForTenant scopes a model query to knowledge items owned by tenantID.
func KnowledgeItemsForTenant(tenantID int64) func(*model.Builder[KnowledgeItem]) *model.Builder[KnowledgeItem] {
	return func(q *model.Builder[KnowledgeItem]) *model.Builder[KnowledgeItem] {
		return q.WhereEq("tenant_id", tenantID)
	}
}

// KnowledgeItemsForCollection scopes a model query to items belonging to collectionID within tenantID.
func KnowledgeItemsForCollection(tenantID, collectionID int64) func(*model.Builder[KnowledgeItem]) *model.Builder[KnowledgeItem] {
	return func(q *model.Builder[KnowledgeItem]) *model.Builder[KnowledgeItem] {
		return q.WhereEq("tenant_id", tenantID).WhereEq("collection_id", collectionID)
	}
}

// ActiveKnowledgeItems scopes a model query to active knowledge items.
func ActiveKnowledgeItems(q *model.Builder[KnowledgeItem]) *model.Builder[KnowledgeItem] {
	return q.WhereEq("is_active", true)
}

// KnowledgeItemsWithInjectionMode scopes a model query to items matching mode.
func KnowledgeItemsWithInjectionMode(mode string) func(*model.Builder[KnowledgeItem]) *model.Builder[KnowledgeItem] {
	return func(q *model.Builder[KnowledgeItem]) *model.Builder[KnowledgeItem] {
		return q.WhereEq("injection_mode", mode)
	}
}

// KnowledgeItemsWithIndexStatus scopes a model query to items matching status.
func KnowledgeItemsWithIndexStatus(status string) func(*model.Builder[KnowledgeItem]) *model.Builder[KnowledgeItem] {
	return func(q *model.Builder[KnowledgeItem]) *model.Builder[KnowledgeItem] {
		return q.WhereEq("index_status", status)
	}
}

// KnowledgeItemsWithTenantCollection scopes a KnowledgeItem query to tenantID
// and eager-loads its collection constrained to the same tenant.
func KnowledgeItemsWithTenantCollection(tenantID int64) func(*model.Builder[KnowledgeItem]) *model.Builder[KnowledgeItem] {
	return func(q *model.Builder[KnowledgeItem]) *model.Builder[KnowledgeItem] {
		return q.WhereEq("tenant_id", tenantID).
			WithWhere("collection", func(cq *model.Builder[KnowledgeCollection]) *model.Builder[KnowledgeCollection] {
				return cq.WhereEq("tenant_id", tenantID)
			})
	}
}

// KnowledgeItemsTable returns a tenant-scoped *db.Query over knowledge_items.
func KnowledgeItemsTable(tenantID int64) *db.Query {
	return db.Table(KnowledgeItem{}.TableName()).WhereEq("tenant_id", tenantID)
}

// KnowledgeItemsWithCollectionTable returns a tenant-scoped *db.Query joining
// knowledge_items with knowledge_collections on matching collection_id and tenant_id.
func KnowledgeItemsWithCollectionTable(tenantID int64) *db.Query {
	return db.Table("knowledge_items AS i").
		JoinOn("knowledge_collections AS c", func(q *db.Query) *db.Query {
			return q.WhereColumn("c.id", "=", "i.collection_id").
				WhereColumn("c.tenant_id", "=", "i.tenant_id")
		}).
		WhereEq("i.tenant_id", tenantID)
}

// MarshalJSON serializes only public snake_case KnowledgeItem fields and sanitized
// last_error without exposing internal IDs or raw credentials/errors.
func (i KnowledgeItem) MarshalJSON() ([]byte, error) {
	metadata := i.Metadata.V
	if metadata == nil {
		metadata = map[string]any{}
	}

	payload := safeKnowledgeItemResponse{
		UUID:          i.UUID,
		Slug:          i.Slug,
		Title:         i.Title,
		Content:       i.Content,
		InjectionMode: i.InjectionMode,
		Priority:      i.Priority,
		ContentHash:   i.ContentHash,
		IndexStatus:   i.IndexStatus,
		LastError:     i.SanitizedLastError(),
		IsActive:      i.IsActive,
		Metadata:      metadata,
		CreatedAt:     i.CreatedAt,
		UpdatedAt:     i.UpdatedAt,
		Tenant:        safeRelation(i.Tenant, i.RelationLoaded("tenant"), mapSafeTenant),
		Collection:    safeRelation(i.Collection, i.RelationLoaded("collection"), mapSafeKnowledgeCollection),
	}

	return json.Marshal(payload)
}

// LogValue logs safe KnowledgeItem metadata without internal IDs, content body, or raw last_error text.
func (i KnowledgeItem) LogValue() slog.Value {
	attrs := []slog.Attr{
		slog.String("uuid", i.UUID),
		slog.String("slug", i.Slug),
		slog.String("title", i.Title),
		slog.String("injection_mode", i.InjectionMode),
		slog.Int("priority", i.Priority),
		slog.String("content_hash", i.ContentHash),
		slog.String("index_status", i.IndexStatus),
		slog.Bool("has_error", i.HasError()),
		slog.Bool("is_active", i.IsActive),
	}
	if i.Collection != nil {
		attrs = append(attrs, slog.Any("collection", *i.Collection))
	}

	return slog.GroupValue(attrs...)
}

// Format prevents fmt formatting verbs from leaking internal IDs or unsanitized last_error text.
func (i KnowledgeItem) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(
		f,
		"KnowledgeItem{uuid:%q, slug:%q, injection_mode:%q, index_status:%q, has_error:%t, is_active:%t}",
		i.UUID,
		i.Slug,
		i.InjectionMode,
		i.IndexStatus,
		i.HasError(),
		i.IsActive,
	)
}

type safeKnowledgeItemResponse struct {
	UUID          string                           `json:"uuid"`
	Slug          string                           `json:"slug"`
	Title         string                           `json:"title"`
	Content       string                           `json:"content"`
	InjectionMode string                           `json:"injection_mode"`
	Priority      int                              `json:"priority"`
	ContentHash   string                           `json:"content_hash"`
	IndexStatus   string                           `json:"index_status"`
	LastError     *string                          `json:"last_error"`
	IsActive      bool                             `json:"is_active"`
	Metadata      map[string]any                   `json:"metadata"`
	CreatedAt     time.Time                        `json:"created_at"`
	UpdatedAt     time.Time                        `json:"updated_at"`
	Tenant        **safeTenant                     `json:"tenant,omitzero"`
	Collection    **safeKnowledgeCollectionSummary `json:"collection,omitzero"`
}
