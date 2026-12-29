package models_test

import (
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/broadcast"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/vite"
	"go.laravel.com/web"

	"app/models"
)

type testAIProviderBroadcastEvent struct {
	Provider models.AIProvider `json:"provider"`
}

func (testAIProviderBroadcastEvent) BroadcastOn() []broadcast.Channel {
	return []broadcast.Channel{broadcast.Private("ai-providers.1")}
}

func newAIModelsTestClient(t *testing.T) *laraveltest.Client {
	t.Helper()

	return laraveltest.New(t, laravel.Options{
		Routes: laravel.Routes{
			Web: func(r *routing.Router, _ *config.Config) {
				r.Get("/test/ai-provider/json", func(req *web.Request) *web.Response {
					secret := "enc-super-secret-api-key-value"
					p := models.AIProvider{
						ID:              11,
						TenantID:        22,
						UUID:            "019442a0-7f5b-7c10-9a2e-001122334455",
						Name:            "OpenRouter",
						Driver:          models.AIProviderDriverOpenAICompatible,
						BaseURL:         "https://openrouter.ai/api/v1",
						EncryptedAPIKey: &secret,
						IsActive:        true,
					}
					return web.JSON(p)
				})
				r.Get("/test/ai-provider/inertia", func(req *web.Request) *web.Response {
					secret := "enc-super-secret-api-key-value"
					p := models.AIProvider{
						ID:              11,
						TenantID:        22,
						UUID:            "019442a0-7f5b-7c10-9a2e-001122334455",
						Name:            "OpenRouter",
						Driver:          models.AIProviderDriverOpenAICompatible,
						BaseURL:         "https://openrouter.ai/api/v1",
						EncryptedAPIKey: &secret,
						IsActive:        true,
					}
					return inertia.Render("AI/Providers/Index", inertia.Props{"provider": p})
				}).Middleware(inertia.Middleware{})
			},
		},
	}, laraveltest.Env(map[string]string{
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"APP_KEY":              "base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		"APP_CIPHER":           "AES-256-CBC",
		"DATABASE_URL":         "",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SESSION_DRIVER":       "memory",
	}))
}

func TestAIProviderSerializationRedactsEncryptedAPIKeyAcrossAllChannels(t *testing.T) {
	now := time.Date(2026, 12, 26, 16, 0, 0, 0, time.UTC)
	secret := "ciphertext-secret-api-key-do-not-leak"

	provider := models.AIProvider{
		ID:              101,
		TenantID:        202,
		UUID:            "019442a0-7f5b-7c10-9a2e-001122334455",
		Name:            "OpenRouter",
		Driver:          models.AIProviderDriverOpenAICompatible,
		BaseURL:         "https://openrouter.ai/api/v1",
		EncryptedAPIKey: &secret,
		ExtraHeaders:    db.NewJSON(map[string]string{"X-Title": "KRM Desk"}),
		IsActive:        true,
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	// 1. Standard encoding/json and encoding/json/v2 (HTTP / Reverb payloads).
	rawV1, err := json.Marshal(provider)
	if err != nil {
		t.Fatalf("json.Marshal(AIProvider) error = %v", err)
	}
	rawV2, err := jsonv2.Marshal(provider)
	if err != nil {
		t.Fatalf("json/v2.Marshal(AIProvider) error = %v", err)
	}
	broadcastRaw, err := jsonv2.Marshal(testAIProviderBroadcastEvent{Provider: provider})
	if err != nil {
		t.Fatalf("json/v2.Marshal(broadcast event) error = %v", err)
	}

	for name, raw := range map[string][]byte{
		"encoding/json":    rawV1,
		"encoding/json/v2": rawV2,
		"reverb broadcast": broadcastRaw,
	} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("%s leaked encrypted_api_key value: %s", name, raw)
		}
		if strings.Contains(string(raw), "encrypted_api_key") {
			t.Fatalf("%s exposed encrypted_api_key key: %s", name, raw)
		}
	}

	var decoded map[string]any
	if err := json.Unmarshal(rawV1, &decoded); err != nil {
		t.Fatalf("json.Unmarshal error = %v", err)
	}
	for _, forbidden := range []string{"id", "tenant_id", "encrypted_api_key"} {
		if _, exists := decoded[forbidden]; exists {
			t.Fatalf("forbidden field %q exposed in serialized AIProvider: %s", forbidden, rawV1)
		}
	}
	if decoded["has_api_key"] != true || decoded["uuid"] != provider.UUID {
		t.Fatalf("unexpected AIProvider JSON payload: %s", rawV1)
	}

	// Empty / whitespace encrypted_api_key reports has_api_key=false.
	blank := "   "
	providerNoKey := provider
	providerNoKey.EncryptedAPIKey = &blank
	if providerNoKey.HasAPIKey() {
		t.Fatal("expected HasAPIKey()=false for whitespace encrypted_api_key")
	}
	providerNilKey := provider
	providerNilKey.EncryptedAPIKey = nil
	if providerNilKey.HasAPIKey() {
		t.Fatal("expected HasAPIKey()=false for nil encrypted_api_key")
	}

	// 2. HTTP and Inertia responses via web.JSON / inertia.Render.
	client := newAIModelsTestClient(t)
	httpRes := client.Get("/test/ai-provider/json")
	httpRes.AssertOK()
	if strings.Contains(httpRes.Body, "enc-super-secret-api-key-value") || strings.Contains(httpRes.Body, "encrypted_api_key") {
		t.Fatalf("HTTP JSON response leaked secret: %s", httpRes.Body)
	}

	version, err := vite.From(client.Context()).ManifestHash()
	if err != nil {
		t.Fatalf("read vite manifest hash: %v", err)
	}
	inertiaRes := client.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", version).
		Get("/test/ai-provider/inertia")
	inertiaRes.AssertOK().AssertHeader("X-Inertia", "true")
	if strings.Contains(inertiaRes.Body, "enc-super-secret-api-key-value") || strings.Contains(inertiaRes.Body, "encrypted_api_key") {
		t.Fatalf("Inertia response leaked secret: %s", inertiaRes.Body)
	}

	// 3. Logging serialization (slog text, slog json, fmt verbs) and AIModel with loaded Provider.
	dims := 1536
	aiModel := models.AIModel{
		ID:                  50,
		TenantID:            202,
		UUID:                "019442a0-7f5b-7c10-9a2e-001122339999",
		AIProviderID:        101,
		Name:                "Text Embedding 3 Small",
		ModelSlug:           "openai/text-embedding-3-small",
		ModelKind:           models.AIModelKindEmbedding,
		EmbeddingDimensions: &dims,
		CreditTier:          models.AIModelCreditTier1x,
		IsActive:            true,
		Provider:            &provider,
	}

	var textBuf, jsonBuf bytes.Buffer
	textLogger := slog.New(slog.NewTextHandler(&textBuf, nil))
	jsonLogger := slog.New(slog.NewJSONHandler(&jsonBuf, nil))

	textLogger.Info("ai provider", "provider", provider, "model", aiModel)
	jsonLogger.Info("ai provider", "provider", provider, "model", aiModel)

	formatted := fmt.Sprintf("%v | %+v | %#v", provider, provider, provider)

	for name, out := range map[string]string{
		"slog text": textBuf.String(),
		"slog json": jsonBuf.String(),
		"fmt":       formatted,
	} {
		if strings.Contains(out, secret) || strings.Contains(out, "encrypted_api_key") || strings.Contains(out, "EncryptedAPIKey") {
			t.Fatalf("%s leaked encrypted_api_key: %s", name, out)
		}
	}
	if !strings.Contains(jsonBuf.String(), `"model_kind":"embedding"`) || !strings.Contains(jsonBuf.String(), `"embedding_dimensions":1536`) {
		t.Fatalf("slog json missing embedding AIModel attributes: %s", jsonBuf.String())
	}

	modelRaw, err := jsonv2.Marshal(aiModel)
	if err != nil {
		t.Fatalf("jsonv2.Marshal(AIModel with Provider) error = %v", err)
	}
	if strings.Contains(string(modelRaw), secret) || strings.Contains(string(modelRaw), "encrypted_api_key") {
		t.Fatalf("AIModel JSON leaked nested provider secret: %s", modelRaw)
	}
	var decodedModel map[string]any
	if err := json.Unmarshal(modelRaw, &decodedModel); err != nil {
		t.Fatalf("json.Unmarshal(AIModel) error = %v", err)
	}
	for _, forbidden := range []string{"id", "tenant_id", "ai_provider_id"} {
		if _, exists := decodedModel[forbidden]; exists {
			t.Fatalf("AIModel JSON exposed forbidden field %q: %s", forbidden, modelRaw)
		}
	}
	if decodedModel["model_kind"] != models.AIModelKindEmbedding || decodedModel["embedding_dimensions"] != float64(1536) {
		t.Fatalf("unexpected AIModel model_kind/embedding_dimensions JSON: %s", modelRaw)
	}
}

func TestAIProviderAndAIModelHelpers(t *testing.T) {
	if (models.AIProvider{}).TableName() != "ai_providers" || (models.AIProvider{}).RouteKeyName() != "uuid" {
		t.Fatal("unexpected AIProvider TableName or RouteKeyName")
	}
	if (models.AIModel{}).TableName() != "ai_models" || (models.AIModel{}).RouteKeyName() != "uuid" {
		t.Fatal("unexpected AIModel TableName or RouteKeyName")
	}
	if !models.IsValidAIProviderDriver(models.AIProviderDriverOpenAICompatible) || models.IsValidAIProviderDriver("anthropic") {
		t.Fatal("unexpected IsValidAIProviderDriver result")
	}
	if !models.IsValidAIModelCreditTier(models.AIModelCreditTier1x) || !models.IsValidAIModelCreditTier(models.AIModelCreditTier5x) || models.IsValidAIModelCreditTier("10x") {
		t.Fatal("unexpected IsValidAIModelCreditTier result")
	}
	if !models.IsValidAIModelKind(models.AIModelKindChat) || !models.IsValidAIModelKind(models.AIModelKindEmbedding) || models.IsValidAIModelKind("rerank") {
		t.Fatal("unexpected IsValidAIModelKind result")
	}
	if !models.IsValidAIModelEmbeddingDimensions(1) || !models.IsValidAIModelEmbeddingDimensions(1536) || !models.IsValidAIModelEmbeddingDimensions(4096) ||
		models.IsValidAIModelEmbeddingDimensions(0) || models.IsValidAIModelEmbeddingDimensions(-1) || models.IsValidAIModelEmbeddingDimensions(4097) {
		t.Fatal("unexpected IsValidAIModelEmbeddingDimensions result")
	}
}
