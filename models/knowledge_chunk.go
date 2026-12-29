package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"
)

const KnowledgeChunkEmbeddingDimensions = 1536

var (
	ErrInvalidKnowledgeChunkIndex               = errors.New("invalid knowledge chunk index: must be >= 0")
	ErrInvalidKnowledgeChunkEmbeddingDimensions = errors.New("invalid knowledge chunk embedding dimensions")
)

type KnowledgeChunk struct {
	model.Model

	ID             int64     `json:"-" db:"id"`
	TenantID       int64     `json:"-" db:"tenant_id"`
	UUID           string    `json:"uuid" db:"uuid"`
	ItemID         int64     `json:"-" db:"item_id"`
	ChunkIndex     int       `json:"chunk_index" db:"chunk_index"`
	Content        string    `json:"content" db:"content"`
	EmbeddingModel string    `json:"embedding_model" db:"embedding_model"`
	CreatedAt      time.Time `json:"created_at" db:"created_at"`

	Tenant *Tenant        `json:"tenant,omitzero" model:"belongs_to"`
	Item   *KnowledgeItem `json:"item,omitzero" model:"belongs_to,foreign_key=item_id"`
}

// KnowledgeChunkIndexInput carries chunk content and its 1536-dimensional embedding
// for explicit SQL indexing outside generic ORM model creation.
type KnowledgeChunkIndexInput struct {
	TenantID       int64     `json:"-"`
	UUID           string    `json:"uuid"`
	ItemID         int64     `json:"-"`
	ChunkIndex     int       `json:"chunk_index"`
	Content        string    `json:"content"`
	Embedding      db.Vector `json:"-"`
	EmbeddingModel string    `json:"embedding_model"`
	CreatedAt      time.Time `json:"created_at"`
}

func (KnowledgeChunk) TableName() string {
	return "knowledge_chunks"
}

func (KnowledgeChunk) RouteKeyName() string {
	return "uuid"
}

func (c *KnowledgeChunk) Creating(_ context.Context) error {
	if !IsValidKnowledgeChunkIndex(c.ChunkIndex) {
		return fmt.Errorf("%w: %d", ErrInvalidKnowledgeChunkIndex, c.ChunkIndex)
	}

	if strings.TrimSpace(c.UUID) == "" {
		c.UUID = str.UUID7()
	}

	return nil
}

// IsValidKnowledgeChunkIndex reports whether chunkIndex satisfies the >= 0 schema check.
func IsValidKnowledgeChunkIndex(chunkIndex int) bool {
	return chunkIndex >= 0
}

// IndexKnowledgeChunk inserts a knowledge chunk and its embedding vector using
// explicit SQL with a ?::vector cast and returns the chunk without selecting the vector.
func IndexKnowledgeChunk(ctx context.Context, input KnowledgeChunkIndexInput) (KnowledgeChunk, error) {
	if input.TenantID <= 0 {
		return KnowledgeChunk{}, errors.New("knowledge chunk tenant_id must be positive")
	}
	if input.ItemID <= 0 {
		return KnowledgeChunk{}, errors.New("knowledge chunk item_id must be positive")
	}
	if !IsValidKnowledgeChunkIndex(input.ChunkIndex) {
		return KnowledgeChunk{}, fmt.Errorf("%w: %d", ErrInvalidKnowledgeChunkIndex, input.ChunkIndex)
	}
	if strings.TrimSpace(input.EmbeddingModel) == "" {
		return KnowledgeChunk{}, errors.New("knowledge chunk embedding_model is required")
	}
	if len(input.Embedding) != KnowledgeChunkEmbeddingDimensions {
		return KnowledgeChunk{}, fmt.Errorf("%w: got %d, want %d", ErrInvalidKnowledgeChunkEmbeddingDimensions, len(input.Embedding), KnowledgeChunkEmbeddingDimensions)
	}

	chunkUUID := strings.TrimSpace(input.UUID)
	if chunkUUID == "" {
		chunkUUID = str.UUID7()
	}

	createdAt := input.CreatedAt
	if createdAt.IsZero() {
		createdAt = date.Now(ctx)
	}

	return db.SelectOne[KnowledgeChunk](ctx, `
		INSERT INTO knowledge_chunks (
			tenant_id,
			uuid,
			item_id,
			chunk_index,
			content,
			embedding,
			embedding_model,
			created_at
		)
		VALUES (?, ?, ?, ?, ?, ?::vector, ?, ?)
		RETURNING id, tenant_id, uuid, item_id, chunk_index, content, embedding_model, created_at
	`,
		input.TenantID,
		chunkUUID,
		input.ItemID,
		input.ChunkIndex,
		input.Content,
		input.Embedding,
		input.EmbeddingModel,
		createdAt,
	)
}

// ItemQuery returns a tenant-scoped model query for this chunk's KnowledgeItem.
func (c KnowledgeChunk) ItemQuery() *model.Builder[KnowledgeItem] {
	return model.Query[KnowledgeItem]().
		WhereEq("tenant_id", c.TenantID).
		WhereEq("id", c.ItemID)
}

// KnowledgeChunksForTenant scopes a model query to knowledge chunks owned by tenantID.
func KnowledgeChunksForTenant(tenantID int64) func(*model.Builder[KnowledgeChunk]) *model.Builder[KnowledgeChunk] {
	return func(q *model.Builder[KnowledgeChunk]) *model.Builder[KnowledgeChunk] {
		return q.WhereEq("tenant_id", tenantID)
	}
}

// KnowledgeChunksForItem scopes a model query to chunks belonging to itemID within tenantID.
func KnowledgeChunksForItem(tenantID, itemID int64) func(*model.Builder[KnowledgeChunk]) *model.Builder[KnowledgeChunk] {
	return func(q *model.Builder[KnowledgeChunk]) *model.Builder[KnowledgeChunk] {
		return q.WhereEq("tenant_id", tenantID).WhereEq("item_id", itemID)
	}
}

// KnowledgeChunksWithTenantItem scopes a KnowledgeChunk query to tenantID
// and eager-loads its item constrained to the same tenant.
func KnowledgeChunksWithTenantItem(tenantID int64) func(*model.Builder[KnowledgeChunk]) *model.Builder[KnowledgeChunk] {
	return func(q *model.Builder[KnowledgeChunk]) *model.Builder[KnowledgeChunk] {
		return q.WhereEq("tenant_id", tenantID).
			WithWhere("item", func(iq *model.Builder[KnowledgeItem]) *model.Builder[KnowledgeItem] {
				return iq.WhereEq("tenant_id", tenantID)
			})
	}
}

// KnowledgeChunksTable returns a tenant-scoped *db.Query over knowledge_chunks
// selecting only non-vector, non-tsvector columns.
func KnowledgeChunksTable(tenantID int64) *db.Query {
	return db.Table(KnowledgeChunk{}.TableName()).
		Select(
			"id",
			"tenant_id",
			"uuid",
			"item_id",
			"chunk_index",
			"content",
			"embedding_model",
			"created_at",
		).
		WhereEq("tenant_id", tenantID)
}

// KnowledgeChunksWithItemTable returns a tenant-scoped *db.Query joining
// knowledge_chunks with knowledge_items on matching item_id and tenant_id
// without selecting unused 1536-float embedding vectors.
func KnowledgeChunksWithItemTable(tenantID int64) *db.Query {
	return db.Table("knowledge_chunks AS kc").
		Select(
			"kc.id",
			"kc.tenant_id",
			"kc.uuid",
			"kc.item_id",
			"kc.chunk_index",
			"kc.content",
			"kc.embedding_model",
			"kc.created_at",
		).
		JoinOn("knowledge_items AS i", func(q *db.Query) *db.Query {
			return q.WhereColumn("i.id", "=", "kc.item_id").
				WhereColumn("i.tenant_id", "=", "kc.tenant_id")
		}).
		WhereEq("kc.tenant_id", tenantID)
}

// MarshalJSON serializes only public snake_case KnowledgeChunk fields without
// internal IDs or raw vectors.
func (c KnowledgeChunk) MarshalJSON() ([]byte, error) {
	payload := safeKnowledgeChunkResponse{
		UUID:           c.UUID,
		ChunkIndex:     c.ChunkIndex,
		Content:        c.Content,
		EmbeddingModel: c.EmbeddingModel,
		CreatedAt:      c.CreatedAt,
		Tenant:         safeRelation(c.Tenant, c.RelationLoaded("tenant"), mapSafeTenant),
		Item:           safeRelation(c.Item, c.RelationLoaded("item"), identityKnowledgeItem),
	}

	return json.Marshal(payload)
}

// LogValue logs safe KnowledgeChunk metadata without internal IDs, content body, or raw vectors.
func (c KnowledgeChunk) LogValue() slog.Value {
	attrs := []slog.Attr{
		slog.String("uuid", c.UUID),
		slog.Int("chunk_index", c.ChunkIndex),
		slog.String("embedding_model", c.EmbeddingModel),
	}
	if !c.CreatedAt.IsZero() {
		attrs = append(attrs, slog.Time("created_at", c.CreatedAt))
	}
	if c.Tenant != nil {
		attrs = append(attrs, slog.String("tenant_uuid", c.Tenant.UUID))
	}
	if c.Item != nil {
		attrs = append(attrs, slog.Any("item", *c.Item))
	}

	return slog.GroupValue(attrs...)
}

// Format prevents fmt formatting verbs from leaking internal IDs or content body.
func (c KnowledgeChunk) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(
		f,
		"KnowledgeChunk{uuid:%q, chunk_index:%d, embedding_model:%q}",
		c.UUID,
		c.ChunkIndex,
		c.EmbeddingModel,
	)
}

// LogValue logs safe indexing metadata without internal IDs, content body, or raw vectors.
func (in KnowledgeChunkIndexInput) LogValue() slog.Value {
	attrs := []slog.Attr{
		slog.String("uuid", in.UUID),
		slog.Int("chunk_index", in.ChunkIndex),
		slog.String("embedding_model", in.EmbeddingModel),
		slog.Int("embedding_dimensions", len(in.Embedding)),
	}
	if !in.CreatedAt.IsZero() {
		attrs = append(attrs, slog.Time("created_at", in.CreatedAt))
	}

	return slog.GroupValue(attrs...)
}

// Format prevents fmt formatting verbs from leaking internal IDs, content body, or raw vectors.
func (in KnowledgeChunkIndexInput) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(
		f,
		"KnowledgeChunkIndexInput{uuid:%q, chunk_index:%d, embedding_model:%q, embedding_dimensions:%d}",
		in.UUID,
		in.ChunkIndex,
		in.EmbeddingModel,
		len(in.Embedding),
	)
}

func identityKnowledgeItem(i KnowledgeItem) KnowledgeItem {
	return i
}

type safeKnowledgeChunkResponse struct {
	UUID           string          `json:"uuid"`
	ChunkIndex     int             `json:"chunk_index"`
	Content        string          `json:"content"`
	EmbeddingModel string          `json:"embedding_model"`
	CreatedAt      time.Time       `json:"created_at"`
	Tenant         **safeTenant    `json:"tenant,omitzero"`
	Item           **KnowledgeItem `json:"item,omitzero"`
}
