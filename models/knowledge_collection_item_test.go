package models_test

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"

	"app/models"
)

func TestKnowledgeCollectionAndItemHelpersHooksAndSerialization(t *testing.T) {
	if (models.KnowledgeCollection{}).TableName() != "knowledge_collections" ||
		(models.KnowledgeCollection{}).RouteKeyName() != "uuid" {
		t.Fatal("unexpected KnowledgeCollection TableName or RouteKeyName")
	}
	if (models.KnowledgeItem{}).TableName() != "knowledge_items" ||
		(models.KnowledgeItem{}).RouteKeyName() != "uuid" {
		t.Fatal("unexpected KnowledgeItem TableName or RouteKeyName")
	}

	if !models.IsValidKnowledgeCollectionKind(models.KnowledgeCollectionKindBusinessSnippets) ||
		models.IsValidKnowledgeCollectionKind("internal_docs") {
		t.Fatal("unexpected IsValidKnowledgeCollectionKind result")
	}
	if !models.IsValidKnowledgeCollectionVisibility(models.KnowledgeCollectionVisibilityAIOnly) ||
		models.IsValidKnowledgeCollectionVisibility("public") {
		t.Fatal("unexpected IsValidKnowledgeCollectionVisibility result")
	}
	if !models.IsValidKnowledgeItemInjectionMode(models.KnowledgeItemInjectionModeAlwaysInclude) ||
		!models.IsValidKnowledgeItemInjectionMode(models.KnowledgeItemInjectionModeOnDemand) ||
		models.IsValidKnowledgeItemInjectionMode("manual") {
		t.Fatal("unexpected IsValidKnowledgeItemInjectionMode result")
	}
	if !models.IsValidKnowledgeItemIndexStatus(models.KnowledgeItemIndexStatusPending) ||
		!models.IsValidKnowledgeItemIndexStatus(models.KnowledgeItemIndexStatusReady) ||
		!models.IsValidKnowledgeItemIndexStatus(models.KnowledgeItemIndexStatusFailed) ||
		models.IsValidKnowledgeItemIndexStatus("queued") {
		t.Fatal("unexpected IsValidKnowledgeItemIndexStatus result")
	}
	if models.KnowledgeItemDefaultPriority != 100 {
		t.Fatalf("KnowledgeItemDefaultPriority = %d, want 100", models.KnowledgeItemDefaultPriority)
	}

	ctx := context.Background()
	rawErr := "embeddings 401 Authorization: Bearer sk-or-v1-secret123456 tenant_id=42"

	newCollection := models.KnowledgeCollection{}
	if err := newCollection.Creating(ctx); err != nil {
		t.Fatalf("KnowledgeCollection.Creating() error = %v", err)
	}
	if strings.TrimSpace(newCollection.UUID) == "" {
		t.Fatal("expected KnowledgeCollection.Creating() to populate UUID")
	}

	fixedUUID := "019442a0-7f5b-7c10-9a2e-abcdef123456"
	newItem := models.KnowledgeItem{
		UUID:      fixedUUID,
		LastError: &rawErr,
	}
	if err := newItem.Creating(ctx); err != nil {
		t.Fatalf("KnowledgeItem.Creating() error = %v", err)
	}
	if newItem.UUID != fixedUUID {
		t.Fatalf("expected KnowledgeItem.Creating() to preserve UUID %q, got %q", fixedUUID, newItem.UUID)
	}
	if newItem.LastError == nil || strings.Contains(*newItem.LastError, "sk-or-v1-secret123456") || strings.Contains(*newItem.LastError, "=42") {
		t.Fatalf("expected KnowledgeItem.Creating() to sanitize LastError, got %v", newItem.LastError)
	}

	blankItem := models.KnowledgeItem{}
	if err := blankItem.Creating(ctx); err != nil {
		t.Fatalf("KnowledgeItem.Creating() blank error = %v", err)
	}
	if strings.TrimSpace(blankItem.UUID) == "" {
		t.Fatal("expected KnowledgeItem.Creating() to populate UUID")
	}

	updateValues := db.Values{"last_error": "upstream failed Authorization: Bearer sk-or-v1-update999 tenant_id=77"}
	if err := blankItem.Updating(ctx, updateValues); err != nil {
		t.Fatalf("KnowledgeItem.Updating() error = %v", err)
	}
	sanitizedUpdate, ok := updateValues["last_error"].(*string)
	if !ok || sanitizedUpdate == nil || strings.Contains(*sanitizedUpdate, "sk-or-v1-update999") || strings.Contains(*sanitizedUpdate, "=77") {
		t.Fatalf("expected KnowledgeItem.Updating() to sanitize last_error, got %#v", updateValues["last_error"])
	}

	now := time.Date(2026, 12, 27, 17, 30, 0, 0, time.UTC)
	embeddingModelID := int64(501)
	dims := 1536
	providerSecret := "enc-super-secret-provider-key"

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
	_ = dims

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
		Tenant:           &tenant,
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
		InjectionMode: models.KnowledgeItemInjectionModeAlwaysInclude,
		Priority:      10,
		ContentHash:   "abc123hash",
		IndexStatus:   models.KnowledgeItemIndexStatusFailed,
		LastError:     &rawErr,
		IsActive:      true,
		Metadata:      db.NewJSON(map[string]any{"category": "shipping"}),
		CreatedAt:     now,
		UpdatedAt:     now,
		Tenant:        &tenant,
		Collection:    &collection,
	}
	collection.Items = []models.KnowledgeItem{item}

	for name, raw := range map[string][]byte{
		"collection json":   mustMarshalJSONv1(t, collection),
		"collection jsonv2": mustMarshalJSONv2(t, collection),
	} {
		s := string(raw)
		for _, forbidden := range []string{
			providerSecret,
			rawErr,
			"sk-or-v1-secret123456",
			`"id"`,
			`"tenant_id"`,
			`"embedding_model_id"`,
			`"ai_provider_id"`,
			`"collection_id"`,
			`"encrypted_api_key"`,
		} {
			if strings.Contains(s, forbidden) {
				t.Fatalf("%s leaked %q: %s", name, forbidden, s)
			}
		}

		var decoded map[string]any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("json.Unmarshal(%s) error = %v", name, err)
		}
		if decoded["uuid"] != collection.UUID || decoded["slug"] != collection.Slug {
			t.Fatalf("%s unexpected decoded payload: %s", name, s)
		}
	}

	itemEmptyMeta := item
	itemEmptyMeta.Metadata = db.JSON[map[string]any]{}
	itemEmptyMeta.Collection = nil
	itemEmptyMeta.Tenant = nil
	itemEmptyMeta.LastError = nil

	for name, raw := range map[string][]byte{
		"item json":   mustMarshalJSONv1(t, item),
		"item jsonv2": mustMarshalJSONv2(t, item),
	} {
		s := string(raw)
		for _, forbidden := range []string{
			providerSecret,
			rawErr,
			"sk-or-v1-secret123456",
			"=42",
			`"id"`,
			`"tenant_id"`,
			`"collection_id"`,
			`"embedding_model_id"`,
			`"ai_provider_id"`,
			`"encrypted_api_key"`,
		} {
			if strings.Contains(s, forbidden) {
				t.Fatalf("%s leaked %q: %s", name, forbidden, s)
			}
		}

		var decoded map[string]any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("json.Unmarshal(%s) error = %v", name, err)
		}
		if decoded["index_status"] != models.KnowledgeItemIndexStatusFailed ||
			decoded["injection_mode"] != models.KnowledgeItemInjectionModeAlwaysInclude ||
			decoded["content_hash"] != "abc123hash" {
			t.Fatalf("%s unexpected payload: %s", name, s)
		}
		lastErrVal, ok := decoded["last_error"].(string)
		if !ok || !strings.Contains(lastErrVal, "[REDACTED]") {
			t.Fatalf("%s expected sanitized last_error string, got %#v", name, decoded["last_error"])
		}
		metaMap, ok := decoded["metadata"].(map[string]any)
		if !ok || metaMap["category"] != "shipping" {
			t.Fatalf("%s expected metadata map, got %#v", name, decoded["metadata"])
		}
	}

	emptyMetaRaw := mustMarshalJSONv2(t, itemEmptyMeta)
	var decodedEmptyMeta map[string]any
	if err := json.Unmarshal(emptyMetaRaw, &decodedEmptyMeta); err != nil {
		t.Fatalf("json.Unmarshal(itemEmptyMeta) error = %v", err)
	}
	emptyMeta, ok := decodedEmptyMeta["metadata"].(map[string]any)
	if !ok || len(emptyMeta) != 0 {
		t.Fatalf("expected empty metadata object {}, got %#v", decodedEmptyMeta["metadata"])
	}
	if decodedEmptyMeta["last_error"] != nil {
		t.Fatalf("expected nil last_error when unset, got %#v", decodedEmptyMeta["last_error"])
	}

	var textBuf, jsonBuf bytes.Buffer
	slog.New(slog.NewTextHandler(&textBuf, nil)).Info("knowledge", "collection", collection, "item", item)
	slog.New(slog.NewJSONHandler(&jsonBuf, nil)).Info("knowledge", "collection", collection, "item", item)
	formattedItem := fmt.Sprintf("%v | %+v | %#v | %s", item, item, item, item)
	distinctEmbeddingID := int64(93456)
	fmtCollection := collection
	fmtCollection.ID = 91234
	fmtCollection.TenantID = 92345
	fmtCollection.EmbeddingModelID = &distinctEmbeddingID
	formattedCollection := fmt.Sprintf("%v | %+v | %#v | %s", fmtCollection, fmtCollection, fmtCollection, fmtCollection)

	for name, out := range map[string]string{
		"slog text":      textBuf.String(),
		"slog json":      jsonBuf.String(),
		"fmt item":       formattedItem,
		"fmt collection": formattedCollection,
	} {
		for _, forbidden := range []string{
			providerSecret,
			rawErr,
			"sk-or-v1-secret123456",
			"encrypted_api_key",
			`"id":`,
			"id=401",
			"id=601",
			"91234",
			"92345",
			"93456",
			"TenantID",
			"EmbeddingModelID",
			"tenant_id",
			"collection_id",
			"embedding_model_id",
			"Standard shipping takes 2-3 business days.",
		} {
			if strings.Contains(out, forbidden) {
				t.Fatalf("%s leaked %q: %s", name, forbidden, out)
			}
		}
	}
	if !strings.Contains(formattedCollection, fmtCollection.UUID) || !strings.Contains(formattedCollection, fmtCollection.Slug) {
		t.Fatalf("fmt collection missing expected public fields: %s", formattedCollection)
	}

	sanitizedKV := models.SanitizeAITurnLogError("indexing failed collection_id=401 embedding_model_id=501 item_id=601")
	if sanitizedKV == nil {
		t.Fatal("expected non-nil sanitized KV error")
	}
	for _, forbidden := range []string{"401", "501", "601"} {
		if strings.Contains(*sanitizedKV, forbidden) {
			t.Fatalf("SanitizeAITurnLogError(KV) leaked %q: %s", forbidden, *sanitizedKV)
		}
	}
	for _, expected := range []string{"collection_id=[REDACTED]", "embedding_model_id=[REDACTED]", "item_id=[REDACTED]"} {
		if !strings.Contains(*sanitizedKV, expected) {
			t.Fatalf("SanitizeAITurnLogError(KV) missing %q: %s", expected, *sanitizedKV)
		}
	}

	sanitizedJSON := models.SanitizeAITurnLogError(`partial json "collection_id": 401, "embedding_model_id": "501", "item_id": 601`)
	if sanitizedJSON == nil {
		t.Fatal("expected non-nil sanitized JSON error")
	}
	for _, forbidden := range []string{"401", "501", "601"} {
		if strings.Contains(*sanitizedJSON, forbidden) {
			t.Fatalf("SanitizeAITurnLogError(JSON) leaked %q: %s", forbidden, *sanitizedJSON)
		}
	}
	for _, expected := range []string{`"collection_id": "[REDACTED]"`, `"embedding_model_id": "[REDACTED]"`, `"item_id": "[REDACTED]"`} {
		if !strings.Contains(*sanitizedJSON, expected) {
			t.Fatalf("SanitizeAITurnLogError(JSON) missing %q: %s", expected, *sanitizedJSON)
		}
	}

	if collection.EmbeddingModelQuery() == nil ||
		collection.ItemsQuery() == nil ||
		models.KnowledgeCollectionsTable(20) == nil ||
		models.KnowledgeCollectionsForTenant(20) == nil ||
		models.KnowledgeCollectionsWithTenantEmbeddingModel(20) == nil ||
		item.CollectionQuery() == nil ||
		models.KnowledgeItemsTable(20) == nil ||
		models.KnowledgeItemsWithCollectionTable(20) == nil ||
		models.KnowledgeItemsForTenant(20) == nil ||
		models.KnowledgeItemsForCollection(20, 401) == nil ||
		models.KnowledgeItemsWithInjectionMode(models.KnowledgeItemInjectionModeOnDemand) == nil ||
		models.KnowledgeItemsWithIndexStatus(models.KnowledgeItemIndexStatusReady) == nil ||
		models.KnowledgeItemsWithTenantCollection(20) == nil {
		t.Fatal("expected non-nil query builders and scopes")
	}
}

func mustMarshalJSONv1(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal error = %v", err)
	}
	return raw
}

func mustMarshalJSONv2(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := jsonv2.Marshal(v)
	if err != nil {
		t.Fatalf("jsonv2.Marshal error = %v", err)
	}
	return raw
}
