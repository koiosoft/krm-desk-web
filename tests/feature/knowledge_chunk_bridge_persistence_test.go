package feature_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
	"app/tests"
)

func TestKnowledgeChunkAndBridgePersistenceAndTenantScoping(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	t1 := seedKBFixture(t, ctx, "chunk-bridge-t1")
	t2 := seedKBFixture(t, ctx, "chunk-bridge-t2")

	var t1ItemID int64
	var t1ColID int64
	var t1ProfileID int64
	var t1ChunkUUID string

	embedding := make(db.Vector, models.KnowledgeChunkEmbeddingDimensions)
	embedding[0] = 0.5
	embedding[1] = 0.25

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", t1.tenantID)); err != nil {
			return err
		}

		collection := models.KnowledgeCollection{
			TenantID:         t1.tenantID,
			Name:             "Policies",
			Slug:             "policies",
			EmbeddingModelID: &t1.embeddingModelID,
		}
		if err := model.Create(txCtx, &collection); err != nil {
			return fmt.Errorf("create KnowledgeCollection: %w", err)
		}
		t1ColID = collection.ID
		t1ProfileID = t1.profileID

		item := models.KnowledgeItem{
			TenantID:     t1.tenantID,
			CollectionID: collection.ID,
			Slug:         "shipping",
			Title:        "Shipping",
			Content:      "Envios en 24 horas en ciudad de Mexico.",
			ContentHash:  "sha256:shipping",
		}
		if err := model.Create(txCtx, &item); err != nil {
			return fmt.Errorf("create KnowledgeItem: %w", err)
		}
		t1ItemID = item.ID

		// Generic ORM creation cannot write required vector column.
		if err := db.Transaction(txCtx, func(subCtx context.Context) error {
			ormChunk := models.KnowledgeChunk{
				TenantID:       t1.tenantID,
				ItemID:         item.ID,
				ChunkIndex:     0,
				Content:        "Envios en 24 horas.",
				EmbeddingModel: "openai/text-embedding-3-small",
			}
			return model.Create(subCtx, &ormChunk)
		}); err == nil {
			return fmt.Errorf("expected generic model.Create on KnowledgeChunk to fail without vector column")
		}

		// Explicit SQL indexing with ?::vector succeeds and populates UUID + non-vector fields.
		indexed, err := models.IndexKnowledgeChunk(txCtx, models.KnowledgeChunkIndexInput{
			TenantID:       t1.tenantID,
			ItemID:         item.ID,
			ChunkIndex:     0,
			Content:        "Envios en 24 horas en ciudad de Mexico.",
			Embedding:      embedding,
			EmbeddingModel: "openai/text-embedding-3-small",
		})
		if err != nil {
			return fmt.Errorf("IndexKnowledgeChunk: %w", err)
		}
		if strings.TrimSpace(indexed.UUID) == "" || indexed.ID == 0 {
			return fmt.Errorf("expected populated UUID and ID from IndexKnowledgeChunk, got %+v", indexed)
		}
		t1ChunkUUID = indexed.UUID

		dims, err := db.SelectOne[int](txCtx, `SELECT vector_dims(embedding) FROM knowledge_chunks WHERE id = ?`, indexed.ID)
		if err != nil || dims != models.KnowledgeChunkEmbeddingDimensions {
			return fmt.Errorf("expected 1536 vector dims in DB, got %d err=%v", dims, err)
		}

		// Retrieve via ORM scopes without selecting embedding vector.
		chunks, err := model.Query[models.KnowledgeChunk]().
			Scope(models.KnowledgeChunksForItem(t1.tenantID, item.ID)).
			Scope(models.KnowledgeChunksWithTenantItem(t1.tenantID)).
			Get(txCtx)
		if err != nil {
			return fmt.Errorf("query KnowledgeChunks: %w", err)
		}
		if len(chunks) != 1 || chunks[0].UUID != t1ChunkUUID || chunks[0].Item == nil || chunks[0].Item.UUID != item.UUID {
			return fmt.Errorf("unexpected retrieved chunks: %+v", chunks)
		}

		loadedItem, err := chunks[0].ItemQuery().First(txCtx)
		if err != nil || loadedItem.ID != item.ID {
			return fmt.Errorf("ItemQuery failed: item=%+v err=%v", loadedItem, err)
		}

		tableRows, err := models.KnowledgeChunksWithItemTable(t1.tenantID).
			WhereEq("i.id", item.ID).
			Get[models.KnowledgeChunk](txCtx)
		if err != nil || len(tableRows) != 1 || tableRows[0].UUID != t1ChunkUUID {
			return fmt.Errorf("KnowledgeChunksWithItemTable failed: rows=%+v err=%v", tableRows, err)
		}

		// Create bridge row relying on DB defaults (priority=100, max_chunks=4).
		bridge := models.AIProfileKnowledgeCollection{
			TenantID:     t1.tenantID,
			AIProfileID:  t1.profileID,
			CollectionID: collection.ID,
		}
		if err := model.Create(txCtx, &bridge); err != nil {
			return fmt.Errorf("create AIProfileKnowledgeCollection: %w", err)
		}
		if bridge.Priority != models.AIProfileKnowledgeCollectionDefaultPriority ||
			bridge.MaxChunks != models.AIProfileKnowledgeCollectionDefaultMaxChunks {
			return fmt.Errorf("expected defaults (100, 4), got (%d, %d)", bridge.Priority, bridge.MaxChunks)
		}

		bridges, err := model.Query[models.AIProfileKnowledgeCollection]().
			Scope(models.AIProfileKnowledgeCollectionsForProfile(t1.tenantID, t1.profileID)).
			Scope(models.AIProfileKnowledgeCollectionsWithTenantRelations(t1.tenantID)).
			Get(txCtx)
		if err != nil || len(bridges) != 1 {
			return fmt.Errorf("query bridge rows failed: len=%d err=%v", len(bridges), err)
		}
		if bridges[0].AIProfile == nil || bridges[0].AIProfile.ID != t1.profileID ||
			bridges[0].Collection == nil || bridges[0].Collection.ID != collection.ID {
			return fmt.Errorf("expected eager-loaded profile and collection on bridge: %+v", bridges[0])
		}

		if p, err := bridges[0].AIProfileQuery().First(txCtx); err != nil || p.ID != t1.profileID {
			return fmt.Errorf("AIProfileQuery failed: %v", err)
		}
		if c, err := bridges[0].CollectionQuery().First(txCtx); err != nil || c.ID != collection.ID {
			return fmt.Errorf("CollectionQuery failed: %v", err)
		}

		relCount, err := models.AIProfileKnowledgeCollectionsWithRelationsTable(t1.tenantID).Count(txCtx)
		if err != nil || relCount != 1 {
			return fmt.Errorf("AIProfileKnowledgeCollectionsWithRelationsTable count=%d err=%v", relCount, err)
		}

		return nil
	}); err != nil {
		t.Fatalf("tenant 1 transaction failed: %v", err)
	}

	// Verify tenant 2 cannot read tenant 1 chunks or bridge rows under RLS + tenant scopes.
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", t2.tenantID)); err != nil {
			return err
		}

		t2Chunks, err := model.Query[models.KnowledgeChunk]().
			Scope(models.KnowledgeChunksForTenant(t2.tenantID)).
			Get(txCtx)
		if err != nil || len(t2Chunks) != 0 {
			return fmt.Errorf("expected 0 chunks for tenant 2, got %d err=%v", len(t2Chunks), err)
		}

		t2Bridges, err := model.Query[models.AIProfileKnowledgeCollection]().
			Scope(models.AIProfileKnowledgeCollectionsForCollection(t2.tenantID, t1ColID)).
			Get(txCtx)
		if err != nil || len(t2Bridges) != 0 {
			return fmt.Errorf("expected 0 bridges for tenant 2, got %d err=%v", len(t2Bridges), err)
		}

		// Cross-tenant FK rejection on explicit chunk indexing and bridge creation.
		if err := db.Transaction(txCtx, func(subCtx context.Context) error {
			_, err := models.IndexKnowledgeChunk(subCtx, models.KnowledgeChunkIndexInput{
				TenantID:       t2.tenantID,
				ItemID:         t1ItemID,
				ChunkIndex:     0,
				Content:        "Cross-tenant",
				Embedding:      embedding,
				EmbeddingModel: "openai/text-embedding-3-small",
			})
			return err
		}); err == nil {
			return fmt.Errorf("expected cross-tenant IndexKnowledgeChunk to fail")
		}

		if err := db.Transaction(txCtx, func(subCtx context.Context) error {
			crossBridge := models.AIProfileKnowledgeCollection{
				TenantID:     t2.tenantID,
				AIProfileID:  t1ProfileID,
				CollectionID: t1ColID,
			}
			return model.Create(subCtx, &crossBridge)
		}); err == nil {
			return fmt.Errorf("expected cross-tenant AIProfileKnowledgeCollection creation to fail")
		}

		return nil
	}); err != nil {
		t.Fatalf("tenant 2 verification failed: %v", err)
	}
}
