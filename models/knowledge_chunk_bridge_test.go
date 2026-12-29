package models_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

func TestKnowledgeChunkAndBridgeHelpersHooksAndSerialization(t *testing.T) {
	if (models.KnowledgeChunk{}).TableName() != "knowledge_chunks" ||
		(models.KnowledgeChunk{}).RouteKeyName() != "uuid" {
		t.Fatal("unexpected KnowledgeChunk TableName or RouteKeyName")
	}
	if (models.AIProfileKnowledgeCollection{}).TableName() != "ai_profile_knowledge_collections" {
		t.Fatal("unexpected AIProfileKnowledgeCollection TableName")
	}

	bridgeType := reflect.TypeFor[models.AIProfileKnowledgeCollection]()
	if _, hasUUID := bridgeType.FieldByName("UUID"); hasUUID {
		t.Fatal("AIProfileKnowledgeCollection must not invent a UUID field")
	}
	if _, hasRouteKey := reflect.ValueOf(models.AIProfileKnowledgeCollection{}).Type().MethodByName("RouteKeyName"); hasRouteKey {
		t.Fatal("AIProfileKnowledgeCollection must not implement RouteKeyName without a uuid column")
	}

	if models.KnowledgeChunkEmbeddingDimensions != 1536 {
		t.Fatalf("KnowledgeChunkEmbeddingDimensions = %d, want 1536", models.KnowledgeChunkEmbeddingDimensions)
	}
	if !models.IsValidKnowledgeChunkIndex(0) || !models.IsValidKnowledgeChunkIndex(3) || models.IsValidKnowledgeChunkIndex(-1) {
		t.Fatal("unexpected IsValidKnowledgeChunkIndex result")
	}
	if models.AIProfileKnowledgeCollectionDefaultPriority != 100 ||
		models.AIProfileKnowledgeCollectionDefaultMaxChunks != 4 ||
		!models.IsValidAIProfileKnowledgeCollectionMaxChunks(1) ||
		!models.IsValidAIProfileKnowledgeCollectionMaxChunks(20) ||
		models.IsValidAIProfileKnowledgeCollectionMaxChunks(0) ||
		models.IsValidAIProfileKnowledgeCollectionMaxChunks(21) {
		t.Fatal("unexpected AIProfileKnowledgeCollection default or max_chunks validation")
	}

	ctx := context.Background()

	blankChunk := models.KnowledgeChunk{ChunkIndex: 0}
	if err := blankChunk.Creating(ctx); err != nil {
		t.Fatalf("KnowledgeChunk.Creating() blank error = %v", err)
	}
	if strings.TrimSpace(blankChunk.UUID) == "" {
		t.Fatal("expected KnowledgeChunk.Creating() to populate UUID")
	}

	fixedUUID := "019442a0-7f5b-7c10-9a2e-abcdef123457"
	presetChunk := models.KnowledgeChunk{UUID: fixedUUID, ChunkIndex: 2}
	if err := presetChunk.Creating(ctx); err != nil {
		t.Fatalf("KnowledgeChunk.Creating() preset error = %v", err)
	}
	if presetChunk.UUID != fixedUUID {
		t.Fatalf("expected KnowledgeChunk.Creating() to preserve UUID %q, got %q", fixedUUID, presetChunk.UUID)
	}

	invalidChunk := models.KnowledgeChunk{ChunkIndex: -1}
	if err := invalidChunk.Creating(ctx); !errors.Is(err, models.ErrInvalidKnowledgeChunkIndex) {
		t.Fatalf("expected ErrInvalidKnowledgeChunkIndex, got %v", err)
	}

	// Verify ORM and table queries never select the 1536-float vector or tsvector columns.
	noDBCtx := db.Unavailable(nil).Context(ctx)
	for name, sqlQuery := range map[string]interface {
		ToSQL(context.Context) (string, []any, error)
	}{
		"model.Query[KnowledgeChunk]":         model.Query[models.KnowledgeChunk](),
		"models.KnowledgeChunksTable":         models.KnowledgeChunksTable(20),
		"models.KnowledgeChunksWithItemTable": models.KnowledgeChunksWithItemTable(20),
	} {
		rawSQL, _, err := sqlQuery.ToSQL(noDBCtx)
		if err != nil {
			t.Fatalf("%s.ToSQL() error = %v", name, err)
		}
		lowerSQL := strings.ToLower(rawSQL)
		selectPart, _, _ := strings.Cut(lowerSQL, " from ")
		if strings.Contains(selectPart, "*") {
			t.Fatalf("%s selected wildcard columns: %s", name, rawSQL)
		}
		if strings.Contains(selectPart, `"embedding"`) || strings.Contains(selectPart, ".embedding") || strings.Contains(selectPart, " embedding") {
			t.Fatalf("%s selected vector embedding column: %s", name, rawSQL)
		}
		if strings.Contains(selectPart, `"tsv"`) || strings.Contains(selectPart, ".tsv") {
			t.Fatalf("%s selected tsvector column: %s", name, rawSQL)
		}
	}

	// Verify IndexKnowledgeChunk validates vector dimensions before DB execution.
	if _, err := models.IndexKnowledgeChunk(ctx, models.KnowledgeChunkIndexInput{
		TenantID:       20,
		ItemID:         601,
		ChunkIndex:     0,
		Content:        "chunk text",
		Embedding:      db.Vector{0.1, 0.2, 0.3},
		EmbeddingModel: "openai/text-embedding-3-small",
	}); !errors.Is(err, models.ErrInvalidKnowledgeChunkEmbeddingDimensions) {
		t.Fatalf("expected ErrInvalidKnowledgeChunkEmbeddingDimensions, got %v", err)
	}

	if _, err := models.IndexKnowledgeChunk(ctx, models.KnowledgeChunkIndexInput{
		TenantID:       20,
		ItemID:         601,
		ChunkIndex:     -1,
		Content:        "chunk text",
		Embedding:      make(db.Vector, models.KnowledgeChunkEmbeddingDimensions),
		EmbeddingModel: "openai/text-embedding-3-small",
	}); !errors.Is(err, models.ErrInvalidKnowledgeChunkIndex) {
		t.Fatalf("expected ErrInvalidKnowledgeChunkIndex, got %v", err)
	}

	now := time.Date(2026, 12, 27, 18, 0, 0, 0, time.UTC)
	providerSecret := "enc-super-secret-provider-key"
	rawErr := "embeddings 401 Authorization: Bearer sk-or-v1-secret123456 tenant_id=42"
	embeddingModelID := int64(501)

	tenant := models.Tenant{
		ID:           20,
		UUID:         "019442a0-7f5b-7c10-9a2e-000000000020",
		Name:         "Acme",
		Slug:         "acme",
		BrandPrimary: "#111111",
		BrandAccent:  "#222222",
		IsActive:     true,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	provider := models.AIProvider{
		ID:              30,
		TenantID:        20,
		UUID:            "019442a0-7f5b-7c10-9a2e-000000000030",
		Name:            "OpenRouter",
		Driver:          models.AIProviderDriverOpenAICompatible,
		BaseURL:         "https://openrouter.ai/api/v1",
		EncryptedAPIKey: &providerSecret,
		IsActive:        true,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	chatModel := models.AIModel{
		ID:           502,
		TenantID:     20,
		UUID:         "019442a0-7f5b-7c10-9a2e-000000000502",
		AIProviderID: provider.ID,
		Name:         "GPT-4o Mini",
		ModelSlug:    "openai/gpt-4o-mini",
		CreditTier:   models.AIModelCreditTier1x,
		IsActive:     true,
		CreatedAt:    now,
		UpdatedAt:    now,
		Provider:     &provider,
	}
	embeddingModel := models.AIModel{
		ID:           embeddingModelID,
		TenantID:     20,
		UUID:         "019442a0-7f5b-7c10-9a2e-000000000501",
		AIProviderID: provider.ID,
		Name:         "text-embedding-3-small",
		ModelSlug:    "openai/text-embedding-3-small",
		CreditTier:   models.AIModelCreditTier1x,
		IsActive:     true,
		CreatedAt:    now,
		UpdatedAt:    now,
		Provider:     &provider,
	}
	profile := models.AIProfile{
		ID:                701,
		TenantID:          20,
		UUID:              "019442a0-7f5b-7c10-9a2e-000000000701",
		Name:              "Support Assistant",
		SystemPrompt:      "Be concise.",
		JEVFallbackAction: models.AIProfileJEVFallbackActionHandoffHuman,
		MediaPolicy:       models.AIProfileMediaPolicyHandoffHuman,
		CoalesceWindowMS:  models.AIProfileDefaultCoalesceWindowMS,
		HistoryLimit:      models.AIProfileDefaultHistoryLimit,
		PrimaryModelID:    chatModel.ID,
		IsActive:          true,
		CreatedAt:         now,
		UpdatedAt:         now,
		PrimaryModel:      &chatModel,
	}
	collection := models.KnowledgeCollection{
		ID:               401,
		TenantID:         20,
		UUID:             "019442a0-7f5b-7c10-9a2e-000000000401",
		Name:             "Shipping Policies",
		Slug:             "shipping-policies",
		Kind:             models.KnowledgeCollectionKindBusinessSnippets,
		Visibility:       models.KnowledgeCollectionVisibilityAIOnly,
		EmbeddingModelID: &embeddingModelID,
		IsActive:         true,
		CreatedAt:        now,
		UpdatedAt:        now,
		EmbeddingModel:   &embeddingModel,
	}
	item := models.KnowledgeItem{
		ID:            601,
		TenantID:      20,
		UUID:          "019442a0-7f5b-7c10-9a2e-000000000601",
		CollectionID:  collection.ID,
		Slug:          "delivery-times",
		Title:         "Delivery Times",
		Content:       "Standard shipping takes 2-3 business days.",
		InjectionMode: models.KnowledgeItemInjectionModeOnDemand,
		Priority:      10,
		ContentHash:   "abc123hash",
		IndexStatus:   models.KnowledgeItemIndexStatusReady,
		LastError:     &rawErr,
		IsActive:      true,
		Metadata:      db.NewJSON(map[string]any{"category": "shipping"}),
		CreatedAt:     now,
		UpdatedAt:     now,
		Collection:    &collection,
	}

	chunk := models.KnowledgeChunk{
		ID:             801,
		TenantID:       20,
		UUID:           "019442a0-7f5b-7c10-9a2e-000000000801",
		ItemID:         item.ID,
		ChunkIndex:     0,
		Content:        "Standard shipping takes 2-3 business days across all regions.",
		EmbeddingModel: "openai/text-embedding-3-small",
		CreatedAt:      now,
		Tenant:         &tenant,
		Item:           &item,
	}

	bridge := models.AIProfileKnowledgeCollection{
		ID:           901,
		TenantID:     20,
		AIProfileID:  profile.ID,
		CollectionID: collection.ID,
		Priority:     50,
		MaxChunks:    6,
		CreatedAt:    now,
		UpdatedAt:    now,
		Tenant:       &tenant,
		AIProfile:    &profile,
		Collection:   &collection,
	}

	vec := make(db.Vector, models.KnowledgeChunkEmbeddingDimensions)
	vec[0] = 0.987654
	vec[1] = -0.432198
	indexInput := models.KnowledgeChunkIndexInput{
		TenantID:       20,
		UUID:           chunk.UUID,
		ItemID:         item.ID,
		ChunkIndex:     0,
		Content:        chunk.Content,
		Embedding:      vec,
		EmbeddingModel: chunk.EmbeddingModel,
		CreatedAt:      now,
	}

	for name, raw := range map[string][]byte{
		"chunk json":         mustMarshalJSONv1(t, chunk),
		"chunk jsonv2":       mustMarshalJSONv2(t, chunk),
		"bridge json":        mustMarshalJSONv1(t, bridge),
		"bridge jsonv2":      mustMarshalJSONv2(t, bridge),
		"index input json":   mustMarshalJSONv1(t, indexInput),
		"index input jsonv2": mustMarshalJSONv2(t, indexInput),
	} {
		s := string(raw)
		for _, forbidden := range []string{
			providerSecret,
			rawErr,
			"sk-or-v1-secret123456",
			`"id"`,
			`"tenant_id"`,
			`"item_id"`,
			`"ai_profile_id"`,
			`"collection_id"`,
			`"primary_model_id"`,
			`"embedding_model_id"`,
			`"ai_provider_id"`,
			`"encrypted_api_key"`,
			`"embedding"`,
			`"tsv"`,
			"0.987654",
			"-0.432198",
		} {
			if strings.Contains(s, forbidden) {
				t.Fatalf("%s leaked %q: %s", name, forbidden, s)
			}
		}
	}

	var decodedChunk map[string]any
	if err := json.Unmarshal(mustMarshalJSONv2(t, chunk), &decodedChunk); err != nil {
		t.Fatalf("json.Unmarshal(chunk) error = %v", err)
	}
	if decodedChunk["uuid"] != chunk.UUID || decodedChunk["embedding_model"] != chunk.EmbeddingModel {
		t.Fatalf("unexpected decoded chunk payload: %#v", decodedChunk)
	}

	var decodedBridge map[string]any
	if err := json.Unmarshal(mustMarshalJSONv2(t, bridge), &decodedBridge); err != nil {
		t.Fatalf("json.Unmarshal(bridge) error = %v", err)
	}
	if _, hasBridgeUUID := decodedBridge["uuid"]; hasBridgeUUID {
		t.Fatalf("bridge JSON unexpectedly exposed top-level uuid: %#v", decodedBridge)
	}
	if decodedBridge["priority"] != float64(50) || decodedBridge["max_chunks"] != float64(6) {
		t.Fatalf("unexpected decoded bridge payload: %#v", decodedBridge)
	}

	var textBuf, jsonBuf bytes.Buffer
	slog.New(slog.NewTextHandler(&textBuf, nil)).Info("rag", "chunk", chunk, "bridge", bridge, "input", indexInput)
	slog.New(slog.NewJSONHandler(&jsonBuf, nil)).Info("rag", "chunk", chunk, "bridge", bridge, "input", indexInput)
	formatted := fmt.Sprintf("%v | %+v | %#v | %v | %+v | %v", chunk, chunk, indexInput, bridge, bridge, indexInput)

	for name, out := range map[string]string{
		"slog text": textBuf.String(),
		"slog json": jsonBuf.String(),
		"fmt":       formatted,
	} {
		for _, forbidden := range []string{
			providerSecret,
			rawErr,
			"sk-or-v1-secret123456",
			"encrypted_api_key",
			`"id":`,
			"id=801",
			"id=901",
			"tenant_id",
			"item_id",
			"ai_profile_id",
			"collection_id",
			"Standard shipping takes 2-3 business days",
			"0.987654",
			"-0.432198",
		} {
			if strings.Contains(out, forbidden) {
				t.Fatalf("%s leaked %q: %s", name, forbidden, out)
			}
		}
	}

	if chunk.ItemQuery() == nil ||
		models.KnowledgeChunksForTenant(20) == nil ||
		models.KnowledgeChunksForItem(20, 601) == nil ||
		models.KnowledgeChunksWithTenantItem(20) == nil ||
		models.KnowledgeChunksTable(20) == nil ||
		models.KnowledgeChunksWithItemTable(20) == nil ||
		bridge.AIProfileQuery() == nil ||
		bridge.CollectionQuery() == nil ||
		models.AIProfileKnowledgeCollectionsForTenant(20) == nil ||
		models.AIProfileKnowledgeCollectionsForProfile(20, 701) == nil ||
		models.AIProfileKnowledgeCollectionsForCollection(20, 401) == nil ||
		models.AIProfileKnowledgeCollectionsWithTenantRelations(20) == nil ||
		models.AIProfileKnowledgeCollectionsTable(20) == nil ||
		models.AIProfileKnowledgeCollectionsWithRelationsTable(20) == nil {
		t.Fatal("expected non-nil query builders and scopes")
	}
}
