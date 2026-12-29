package models

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
)

const (
	AIProfileKnowledgeCollectionDefaultPriority  = 100
	AIProfileKnowledgeCollectionDefaultMaxChunks = 4
	AIProfileKnowledgeCollectionMinMaxChunks     = 1
	AIProfileKnowledgeCollectionMaxMaxChunks     = 20
)

type AIProfileKnowledgeCollection struct {
	model.Model

	ID           int64     `json:"-" db:"id"`
	TenantID     int64     `json:"-" db:"tenant_id"`
	AIProfileID  int64     `json:"-" db:"ai_profile_id"`
	CollectionID int64     `json:"-" db:"collection_id"`
	Priority     int       `json:"priority" db:"priority,default"`
	MaxChunks    int       `json:"max_chunks" db:"max_chunks,default"`
	CreatedAt    time.Time `json:"created_at" db:"created_at"`
	UpdatedAt    time.Time `json:"updated_at" db:"updated_at"`

	Tenant     *Tenant              `json:"tenant,omitzero" model:"belongs_to"`
	AIProfile  *AIProfile           `json:"ai_profile,omitzero" model:"belongs_to,foreign_key=ai_profile_id"`
	Collection *KnowledgeCollection `json:"collection,omitzero" model:"belongs_to,foreign_key=collection_id"`
}

func (AIProfileKnowledgeCollection) TableName() string {
	return "ai_profile_knowledge_collections"
}

// IsValidAIProfileKnowledgeCollectionMaxChunks reports whether maxChunks is within the schema check range (1..20).
func IsValidAIProfileKnowledgeCollectionMaxChunks(maxChunks int) bool {
	return maxChunks >= AIProfileKnowledgeCollectionMinMaxChunks &&
		maxChunks <= AIProfileKnowledgeCollectionMaxMaxChunks
}

// AIProfileQuery returns a tenant-scoped model query for this bridge row's AIProfile.
func (b AIProfileKnowledgeCollection) AIProfileQuery() *model.Builder[AIProfile] {
	return model.Query[AIProfile]().
		WhereEq("tenant_id", b.TenantID).
		WhereEq("id", b.AIProfileID)
}

// CollectionQuery returns a tenant-scoped model query for this bridge row's KnowledgeCollection.
func (b AIProfileKnowledgeCollection) CollectionQuery() *model.Builder[KnowledgeCollection] {
	return model.Query[KnowledgeCollection]().
		WhereEq("tenant_id", b.TenantID).
		WhereEq("id", b.CollectionID)
}

// AIProfileKnowledgeCollectionsForTenant scopes a model query to bridge rows owned by tenantID.
func AIProfileKnowledgeCollectionsForTenant(tenantID int64) func(*model.Builder[AIProfileKnowledgeCollection]) *model.Builder[AIProfileKnowledgeCollection] {
	return func(q *model.Builder[AIProfileKnowledgeCollection]) *model.Builder[AIProfileKnowledgeCollection] {
		return q.WhereEq("tenant_id", tenantID)
	}
}

// AIProfileKnowledgeCollectionsForProfile scopes a model query to collections linked to aiProfileID within tenantID.
func AIProfileKnowledgeCollectionsForProfile(tenantID, aiProfileID int64) func(*model.Builder[AIProfileKnowledgeCollection]) *model.Builder[AIProfileKnowledgeCollection] {
	return func(q *model.Builder[AIProfileKnowledgeCollection]) *model.Builder[AIProfileKnowledgeCollection] {
		return q.WhereEq("tenant_id", tenantID).WhereEq("ai_profile_id", aiProfileID)
	}
}

// AIProfileKnowledgeCollectionsForCollection scopes a model query to profiles linked to collectionID within tenantID.
func AIProfileKnowledgeCollectionsForCollection(tenantID, collectionID int64) func(*model.Builder[AIProfileKnowledgeCollection]) *model.Builder[AIProfileKnowledgeCollection] {
	return func(q *model.Builder[AIProfileKnowledgeCollection]) *model.Builder[AIProfileKnowledgeCollection] {
		return q.WhereEq("tenant_id", tenantID).WhereEq("collection_id", collectionID)
	}
}

// AIProfileKnowledgeCollectionsWithTenantRelations scopes an AIProfileKnowledgeCollection query
// to tenantID and eager-loads its ai_profile and collection constrained to the same tenant.
func AIProfileKnowledgeCollectionsWithTenantRelations(tenantID int64) func(*model.Builder[AIProfileKnowledgeCollection]) *model.Builder[AIProfileKnowledgeCollection] {
	return func(q *model.Builder[AIProfileKnowledgeCollection]) *model.Builder[AIProfileKnowledgeCollection] {
		return q.WhereEq("tenant_id", tenantID).
			WithWhere("ai_profile", func(pq *model.Builder[AIProfile]) *model.Builder[AIProfile] {
				return pq.WhereEq("tenant_id", tenantID)
			}).
			WithWhere("collection", func(cq *model.Builder[KnowledgeCollection]) *model.Builder[KnowledgeCollection] {
				return cq.WhereEq("tenant_id", tenantID)
			})
	}
}

// AIProfileKnowledgeCollectionsTable returns a tenant-scoped *db.Query over ai_profile_knowledge_collections.
func AIProfileKnowledgeCollectionsTable(tenantID int64) *db.Query {
	return db.Table(AIProfileKnowledgeCollection{}.TableName()).WhereEq("tenant_id", tenantID)
}

// AIProfileKnowledgeCollectionsWithRelationsTable returns a tenant-scoped *db.Query joining
// ai_profile_knowledge_collections with ai_profiles and knowledge_collections on matching tenant_id.
func AIProfileKnowledgeCollectionsWithRelationsTable(tenantID int64) *db.Query {
	return db.Table("ai_profile_knowledge_collections AS pkc").
		JoinOn("ai_profiles AS p", func(q *db.Query) *db.Query {
			return q.WhereColumn("p.id", "=", "pkc.ai_profile_id").
				WhereColumn("p.tenant_id", "=", "pkc.tenant_id")
		}).
		JoinOn("knowledge_collections AS c", func(q *db.Query) *db.Query {
			return q.WhereColumn("c.id", "=", "pkc.collection_id").
				WhereColumn("c.tenant_id", "=", "pkc.tenant_id")
		}).
		WhereEq("pkc.tenant_id", tenantID)
}

// MarshalJSON serializes only public snake_case bridge fields and sanitized
// relationships without internal IDs or foreign-key IDs.
func (b AIProfileKnowledgeCollection) MarshalJSON() ([]byte, error) {
	payload := safeAIProfileKnowledgeCollectionResponse{
		Priority:   b.Priority,
		MaxChunks:  b.MaxChunks,
		CreatedAt:  b.CreatedAt,
		UpdatedAt:  b.UpdatedAt,
		Tenant:     safeRelation(b.Tenant, b.RelationLoaded("tenant"), mapSafeTenant),
		AIProfile:  safeRelation(b.AIProfile, b.RelationLoaded("ai_profile"), identityAIProfile),
		Collection: safeRelation(b.Collection, b.RelationLoaded("collection"), mapSafeKnowledgeCollection),
	}

	return json.Marshal(payload)
}

// LogValue logs safe AIProfileKnowledgeCollection metadata without internal IDs or foreign-key IDs.
func (b AIProfileKnowledgeCollection) LogValue() slog.Value {
	attrs := []slog.Attr{
		slog.Int("priority", b.Priority),
		slog.Int("max_chunks", b.MaxChunks),
	}
	if b.Tenant != nil {
		attrs = append(attrs, slog.String("tenant_uuid", b.Tenant.UUID))
	}
	if b.AIProfile != nil {
		attrs = append(attrs, slog.Any("ai_profile", *b.AIProfile))
	}
	if b.Collection != nil {
		attrs = append(attrs, slog.Any("collection", *b.Collection))
	}

	return slog.GroupValue(attrs...)
}

// Format prevents fmt formatting verbs from leaking internal IDs or foreign-key IDs.
func (b AIProfileKnowledgeCollection) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(
		f,
		"AIProfileKnowledgeCollection{priority:%d, max_chunks:%d}",
		b.Priority,
		b.MaxChunks,
	)
}

type safeAIProfileKnowledgeCollectionResponse struct {
	Priority   int                              `json:"priority"`
	MaxChunks  int                              `json:"max_chunks"`
	CreatedAt  time.Time                        `json:"created_at"`
	UpdatedAt  time.Time                        `json:"updated_at"`
	Tenant     **safeTenant                     `json:"tenant,omitzero"`
	AIProfile  **AIProfile                      `json:"ai_profile,omitzero"`
	Collection **safeKnowledgeCollectionSummary `json:"collection,omitzero"`
}
