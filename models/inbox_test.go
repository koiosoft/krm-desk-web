package models_test

import (
	"encoding/json/v2"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/laraveltest"

	"app/models"
)

func newModelsTestClient(t *testing.T, key string, previousKeys ...string) *laraveltest.Client {
	t.Helper()

	env := map[string]string{
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"APP_KEY":              key,
		"APP_CIPHER":           "AES-256-CBC",
		"DATABASE_URL":         "",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SESSION_DRIVER":       "memory",
	}
	if len(previousKeys) > 0 {
		env["APP_PREVIOUS_KEYS"] = strings.Join(previousKeys, ",")
	}

	return laraveltest.New(t, laravel.Options{}, laraveltest.Env(env))
}

func TestInboxSafeJSONSerializationNeverExposesSecretsOrInternalIDs(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

	in := models.Inbox{
		ID:              42,
		TenantID:        99,
		UUID:            "00000000-0000-4000-8000-000000000123",
		Name:            "Support Email",
		Channel:         models.InboxChannelEmail,
		Category:        models.InboxCategoryGeneral,
		EncryptedConfig: "super-secret-encrypted-config",
		WebhookSecret:   "super-secret-webhook-ciphertext",
		IsActive:        true,
		CreatedAt:       now,
		UpdatedAt:       now,
		// Even if manually set on a non-whatsapp inbox, whatsapp_config must be omitted.
		WhatsAppConfig: &models.WhatsAppConfigResponse{
			PhoneNumberID:  "123",
			HasAccessToken: true,
		},
	}

	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("json.Marshal(Inbox) error = %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal error = %v", err)
	}

	for _, forbidden := range []string{"id", "tenant_id", "encrypted_config", "webhook_secret", "access_token", "verify_token", "app_secret", "whatsapp_config", "media_ingestion", "default_ai_agent_id", "default_ai_agent"} {
		if _, exists := decoded[forbidden]; exists {
			t.Fatalf("forbidden field %q exposed in serialized Inbox: %s", forbidden, raw)
		}
	}

	for _, forbiddenValue := range []string{"super-secret-encrypted-config", "super-secret-webhook-ciphertext"} {
		if strings.Contains(string(raw), forbiddenValue) {
			t.Fatalf("secret value %q leaked in JSON: %s", forbiddenValue, raw)
		}
	}

	if decoded["uuid"] != in.UUID || decoded["has_secret"] != true {
		t.Fatalf("unexpected serialized Inbox fields: %s", raw)
	}

	// Empty webhook_secret sets has_secret=false.
	in.WebhookSecret = ""
	rawNoSecret, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("json.Marshal(no secret) error = %v", err)
	}
	var decodedNoSecret map[string]any
	if err := json.Unmarshal(rawNoSecret, &decodedNoSecret); err != nil {
		t.Fatalf("json.Unmarshal(no secret) error = %v", err)
	}
	if decodedNoSecret["has_secret"] != false {
		t.Fatalf("expected has_secret=false when WebhookSecret is empty, got %#v", decodedNoSecret["has_secret"])
	}
}

func TestInboxSafeWhatsAppConfigResponse(t *testing.T) {
	oldKey := crypt.GenerateKey(crypt.AES256CBC)
	newKey := crypt.GenerateKey(crypt.AES256CBC)

	oldClient := newModelsTestClient(t, oldKey)
	oldCtx := oldClient.Context()

	encCfg, err := crypt.Encrypt(oldCtx, map[string]any{
		"phone_number_id": "10987654321",
		"access_token":    "EAA-live-access-token",
		"verify_token":    "wa-verify-token-secret",
		"waba_id":         "2233445566",
		"api_version":     "v22.0",
		"app_secret":      "meta-app-secret-value",
		"extra_internal":  "should-never-appear",
	})
	if err != nil {
		t.Fatalf("crypt.Encrypt error = %v", err)
	}
	encWebhook, err := crypt.EncryptString(oldCtx, "plain-webhook-secret")
	if err != nil {
		t.Fatalf("crypt.EncryptString error = %v", err)
	}

	now := time.Date(2026, 12, 24, 12, 30, 0, 0, time.UTC)
	in := models.Inbox{
		ID:              7,
		TenantID:        15,
		UUID:            "00000000-0000-4000-8000-000000000456",
		Name:            "WhatsApp Support",
		Channel:         models.InboxChannelWhatsApp,
		Category:        models.InboxCategoryGeneral,
		EncryptedConfig: encCfg,
		WebhookSecret:   encWebhook,
		IsActive:        true,
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	// Decrypt via APP_PREVIOUS_KEYS after rotating APP_KEY.
	rotatedClient := newModelsTestClient(t, newKey, oldKey)
	rotatedCtx := rotatedClient.Context()

	safeInbox, err := in.WithSafeWhatsAppConfig(rotatedCtx)
	if err != nil {
		t.Fatalf("WithSafeWhatsAppConfig error = %v", err)
	}

	raw, err := json.Marshal(safeInbox)
	if err != nil {
		t.Fatalf("json.Marshal(safeInbox) error = %v", err)
	}

	for _, secret := range []string{
		"EAA-live-access-token",
		"wa-verify-token-secret",
		"meta-app-secret-value",
		"plain-webhook-secret",
		"should-never-appear",
		encCfg,
		encWebhook,
	} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("serialized inbox leaked secret/internal value %q: %s", secret, raw)
		}
	}

	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal error = %v", err)
	}
	for _, forbidden := range []string{"id", "tenant_id", "encrypted_config", "webhook_secret", "access_token", "verify_token", "app_secret"} {
		if _, exists := decoded[forbidden]; exists {
			t.Fatalf("forbidden top-level field %q exposed: %s", forbidden, raw)
		}
	}
	if decoded["has_secret"] != true {
		t.Fatalf("expected has_secret=true preserved, got %#v", decoded["has_secret"])
	}

	waObj, ok := decoded["whatsapp_config"].(map[string]any)
	if !ok {
		t.Fatalf("expected whatsapp_config object, got %T (%#v)", decoded["whatsapp_config"], decoded["whatsapp_config"])
	}

	allowedKeys := map[string]bool{
		"phone_number_id":  true,
		"waba_id":          true,
		"api_version":      true,
		"has_access_token": true,
		"has_verify_token": true,
		"has_app_secret":   true,
	}
	for k := range waObj {
		if !allowedKeys[k] {
			t.Fatalf("unexpected field %q in whatsapp_config response: %#v", k, waObj)
		}
	}
	if len(waObj) != len(allowedKeys) {
		t.Fatalf("expected %d keys in whatsapp_config, got %d: %#v", len(allowedKeys), len(waObj), waObj)
	}
	if waObj["phone_number_id"] != "10987654321" ||
		waObj["waba_id"] != "2233445566" ||
		waObj["api_version"] != "v22.0" ||
		waObj["has_access_token"] != true ||
		waObj["has_verify_token"] != true ||
		waObj["has_app_secret"] != true {
		t.Fatalf("unexpected whatsapp_config values: %#v", waObj)
	}

	// Missing optional app_secret yields has_app_secret=false.
	noAppSecretEnc, err := crypt.Encrypt(rotatedCtx, map[string]any{
		"phone_number_id": "555",
		"access_token":    "tok",
		"verify_token":    "ver",
		"api_version":     "v21.0",
	})
	if err != nil {
		t.Fatalf("crypt.Encrypt(no app_secret) error = %v", err)
	}
	inNoAppSecret := in
	inNoAppSecret.EncryptedConfig = noAppSecretEnc
	waResp, err := inNoAppSecret.SafeWhatsAppConfig(rotatedCtx)
	if err != nil {
		t.Fatalf("SafeWhatsAppConfig error = %v", err)
	}
	if waResp.HasAppSecret || !waResp.HasAccessToken || !waResp.HasVerifyToken || waResp.WABAID != "" {
		t.Fatalf("unexpected WhatsAppConfigResponse without app_secret: %+v", waResp)
	}

	// Nil context and invalid ciphertext fail closed.
	if _, err := in.SafeWhatsAppConfig(nil); err == nil {
		t.Fatal("SafeWhatsAppConfig(nil ctx) = nil, want error")
	}
	corrupt := in
	corrupt.EncryptedConfig = "not-valid-ciphertext"
	if _, err := corrupt.SafeWhatsAppConfig(rotatedCtx); err == nil {
		t.Fatal("SafeWhatsAppConfig(corrupt) = nil, want error")
	}
}

func TestInboxAIAnchorsStayInternalInJSONSerialization(t *testing.T) {
	if models.InboxMediaIngestionStore != "store" ||
		models.InboxMediaIngestionIgnore != "ignore" ||
		models.InboxMediaIngestionReject != "reject" {
		t.Fatal("unexpected InboxMediaIngestion constants")
	}
	if !models.IsValidInboxMediaIngestion(models.InboxMediaIngestionStore) ||
		!models.IsValidInboxMediaIngestion(models.InboxMediaIngestionIgnore) ||
		!models.IsValidInboxMediaIngestion(models.InboxMediaIngestionReject) ||
		models.IsValidInboxMediaIngestion("archive") {
		t.Fatal("unexpected IsValidInboxMediaIngestion result")
	}

	now := time.Date(2026, 12, 26, 18, 0, 0, 0, time.UTC)
	defaultAgentID := int64(501)
	userID := int64(77)
	in := models.Inbox{
		ID:               42,
		TenantID:         99,
		UUID:             "00000000-0000-4000-8000-000000000789",
		Name:             "AI Support",
		Channel:          models.InboxChannelWhatsApp,
		Category:         models.InboxCategoryGeneral,
		MediaIngestion:   models.InboxMediaIngestionReject,
		DefaultAIAgentID: &defaultAgentID,
		IsActive:         true,
		CreatedAt:        now,
		UpdatedAt:        now,
		DefaultAIAgent: &models.Agent{
			ID:          defaultAgentID,
			TenantID:    99,
			UUID:        "00000000-0000-4000-8000-000000000790",
			Kind:        models.AgentKindAI,
			UserID:      &userID,
			DisplayName: "Hidden AI Agent",
			IsActive:    true,
		},
	}

	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("json.Marshal(Inbox) error = %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal error = %v", err)
	}

	for _, forbidden := range []string{
		"id",
		"tenant_id",
		"encrypted_config",
		"webhook_secret",
		"media_ingestion",
		"default_ai_agent_id",
		"default_ai_agent",
	} {
		if _, exists := decoded[forbidden]; exists {
			t.Fatalf("forbidden/internal field %q exposed in serialized Inbox: %s", forbidden, raw)
		}
	}
}
