package inbox

import (
	"encoding/json/v2"
	"errors"
	"net/http"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/inertia"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	appconfig "app/config"
	"app/models"
	"app/resources"
)

func baseTestEnv(key string, previousKeys ...string) map[string]string {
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

	return env
}

func newCryptTestClient(t *testing.T, key string, previousKeys ...string) *laraveltest.Client {
	t.Helper()

	return laraveltest.New(t, laravel.Options{}, laraveltest.Env(baseTestEnv(key, previousKeys...)))
}

func TestEncryptDecryptConfigAndWebhookSecretDirectlyWithAppKey(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := newCryptTestClient(t, appKey)
	ctx := client.Context()

	cfg := Config{
		"provider": "smtp",
		"host":     "smtp.example.test",
		"port":     float64(587),
		"tls":      true,
	}

	encCfg, err := EncryptConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("EncryptConfig error = %v", err)
	}
	if encCfg == "" || strings.Contains(encCfg, "smtp.example.test") {
		t.Fatalf("EncryptConfig produced non-ciphertext payload: %q", encCfg)
	}

	// Verify ciphertext is produced directly by go.laravel.com/crypt using APP_KEY.
	own, err := crypt.New(appKey, crypt.AES256CBC)
	if err != nil {
		t.Fatalf("crypt.New error = %v", err)
	}
	rawCfg, err := own.Decrypt[Config](encCfg)
	if err != nil {
		t.Fatalf("crypt.Encrypter.Decrypt[Config] error = %v", err)
	}
	if rawCfg["provider"] != "smtp" || rawCfg["host"] != "smtp.example.test" || rawCfg["port"] != float64(587) || rawCfg["tls"] != true {
		t.Fatalf("raw decrypted config mismatch: %+v", rawCfg)
	}

	gotCfg, err := DecryptConfig(ctx, encCfg)
	if err != nil {
		t.Fatalf("DecryptConfig error = %v", err)
	}
	if gotCfg["provider"] != "smtp" || gotCfg["host"] != "smtp.example.test" || gotCfg["port"] != float64(587) || gotCfg["tls"] != true {
		t.Fatalf("DecryptConfig = %+v, want %+v", gotCfg, cfg)
	}

	// Nil config normalizes to empty object {}.
	encNilCfg, err := EncryptConfig(ctx, nil)
	if err != nil {
		t.Fatalf("EncryptConfig(nil) error = %v", err)
	}
	gotNilCfg, err := DecryptConfig(ctx, encNilCfg)
	if err != nil {
		t.Fatalf("DecryptConfig(nil) error = %v", err)
	}
	if gotNilCfg == nil || len(gotNilCfg) != 0 {
		t.Fatalf("DecryptConfig(nil) = %#v, want empty non-nil Config", gotNilCfg)
	}

	// Webhook secret generation and direct crypt round-trip.
	secret1, err := GenerateWebhookSecret()
	if err != nil {
		t.Fatalf("GenerateWebhookSecret error = %v", err)
	}
	secret2, err := GenerateWebhookSecret()
	if err != nil {
		t.Fatalf("second GenerateWebhookSecret error = %v", err)
	}
	if len(secret1) != 64 || secret1 == secret2 {
		t.Fatalf("unexpected generated webhook secrets: %q vs %q", secret1, secret2)
	}

	encSecret, err := EncryptWebhookSecret(ctx, secret1)
	if err != nil {
		t.Fatalf("EncryptWebhookSecret error = %v", err)
	}
	if encSecret == "" || strings.Contains(encSecret, secret1) {
		t.Fatalf("EncryptWebhookSecret leaked plaintext in payload: %q", encSecret)
	}

	rawSecret, err := own.DecryptString(encSecret)
	if err != nil || rawSecret != secret1 {
		t.Fatalf("own.DecryptString = %q, err = %v; want %q", rawSecret, err, secret1)
	}

	gotSecret, err := DecryptWebhookSecret(ctx, encSecret)
	if err != nil {
		t.Fatalf("DecryptWebhookSecret error = %v", err)
	}
	if gotSecret != secret1 {
		t.Fatalf("DecryptWebhookSecret = %q, want %q", gotSecret, secret1)
	}
}

func TestKeyRotationWithAppPreviousKeys(t *testing.T) {
	oldKey := crypt.GenerateKey(crypt.AES256CBC)
	newKey := crypt.GenerateKey(crypt.AES256CBC)

	oldClient := newCryptTestClient(t, oldKey)
	oldCtx := oldClient.Context()

	in := models.Inbox{
		TenantID: 1,
		UUID:     "00000000-0000-4000-8000-000000000001",
		Name:     "Support Email",
		Channel:  ChannelEmail,
	}
	plaintextSecret, err := PrepareCreate(oldCtx, &in, Config{"host": "old.smtp.test"})
	if err != nil {
		t.Fatalf("PrepareCreate error = %v", err)
	}

	// Rotate APP_KEY to newKey while keeping oldKey in APP_PREVIOUS_KEYS.
	rotatedClient := newCryptTestClient(t, newKey, oldKey)
	rotatedCtx := rotatedClient.Context()

	decryptedCfg, err := DecryptConfig(rotatedCtx, in.EncryptedConfig)
	if err != nil {
		t.Fatalf("DecryptConfig under APP_PREVIOUS_KEYS error = %v", err)
	}
	if decryptedCfg["host"] != "old.smtp.test" {
		t.Fatalf("decryptedCfg[host] = %v, want old.smtp.test", decryptedCfg["host"])
	}

	decryptedSecret, err := DecryptWebhookSecret(rotatedCtx, in.WebhookSecret)
	if err != nil {
		t.Fatalf("DecryptWebhookSecret under APP_PREVIOUS_KEYS error = %v", err)
	}
	if decryptedSecret != plaintextSecret {
		t.Fatalf("decryptedSecret = %q, want %q", decryptedSecret, plaintextSecret)
	}

	// Re-encrypt under rotatedCtx so new ciphertexts use newKey (APP_KEY).
	reencrypted := in
	if err := PrepareReencryptSecrets(rotatedCtx, &reencrypted); err != nil {
		t.Fatalf("PrepareReencryptSecrets error = %v", err)
	}
	if reencrypted.EncryptedConfig == in.EncryptedConfig || reencrypted.WebhookSecret == in.WebhookSecret {
		t.Fatal("expected re-encrypted ciphertexts to change under new APP_KEY")
	}

	// Once oldKey is removed from APP_PREVIOUS_KEYS, only newKey payloads decrypt.
	newOnlyClient := newCryptTestClient(t, newKey)
	newOnlyCtx := newOnlyClient.Context()

	if _, err := DecryptConfig(newOnlyCtx, in.EncryptedConfig); !errors.Is(err, crypt.ErrInvalidMAC) {
		t.Fatalf("DecryptConfig old payload without APP_PREVIOUS_KEYS error = %v, want ErrInvalidMAC", err)
	}
	if _, err := DecryptWebhookSecret(newOnlyCtx, in.WebhookSecret); !errors.Is(err, crypt.ErrInvalidMAC) {
		t.Fatalf("DecryptWebhookSecret old payload without APP_PREVIOUS_KEYS error = %v, want ErrInvalidMAC", err)
	}

	cfgAfter, err := DecryptConfig(newOnlyCtx, reencrypted.EncryptedConfig)
	if err != nil || cfgAfter["host"] != "old.smtp.test" {
		t.Fatalf("DecryptConfig re-encrypted payload = %+v, err = %v", cfgAfter, err)
	}
	secretAfter, err := DecryptWebhookSecret(newOnlyCtx, reencrypted.WebhookSecret)
	if err != nil || secretAfter != plaintextSecret {
		t.Fatalf("DecryptWebhookSecret re-encrypted payload = %q, err = %v", secretAfter, err)
	}
}

type testInboxUpdatePayload struct {
	Name   string       `json:"name"`
	Config ConfigUpdate `json:"config"`
}

func (f *testInboxUpdatePayload) Rules() validation.Rules {
	return validation.For(f)
}

func TestConfigUpdateDistinguishesOmittedFromSupplied(t *testing.T) {
	client := newCryptTestClient(t, crypt.GenerateKey(crypt.AES256CBC))
	ctx := client.Context()

	in := models.Inbox{
		TenantID: 1,
		UUID:     "00000000-0000-4000-8000-000000000002",
		Name:     "Support WhatsApp",
		Channel:  ChannelWhatsApp,
	}
	originalSecret, err := PrepareCreate(ctx, &in, Config{"phone_number_id": "12345", "token": "wa-secret"})
	if err != nil {
		t.Fatalf("PrepareCreate error = %v", err)
	}
	originalEncryptedConfig := in.EncryptedConfig
	originalEncryptedSecret := in.WebhookSecret

	// 1. Omitted "config" preserves existing encrypted_config verbatim.
	var omittedForm testInboxUpdatePayload
	if err := json.Unmarshal([]byte(`{"name":"Renamed WhatsApp"}`), &omittedForm); err != nil {
		t.Fatalf("unmarshal omitted payload: %v", err)
	}
	if omittedForm.Config.Present {
		t.Fatal("expected omittedForm.Config.Present == false")
	}
	if failed, err := validation.Validate(ctx, &omittedForm); err != nil || len(failed) != 0 {
		t.Fatalf("validation.Validate(omittedForm) = %+v, err = %v", failed, err)
	}

	resolved, err := ResolveConfigUpdate(ctx, in.EncryptedConfig, omittedForm.Config)
	if err != nil {
		t.Fatalf("ResolveConfigUpdate(omitted) error = %v", err)
	}
	if resolved != originalEncryptedConfig {
		t.Fatal("ResolveConfigUpdate(omitted) mutated encrypted_config")
	}

	updated, err := ApplyConfigUpdate(ctx, &in, omittedForm.Config)
	if err != nil {
		t.Fatalf("ApplyConfigUpdate(omitted) error = %v", err)
	}
	if updated {
		t.Fatal("ApplyConfigUpdate(omitted) reported updated = true, want false")
	}
	if in.EncryptedConfig != originalEncryptedConfig {
		t.Fatal("ApplyConfigUpdate(omitted) did not preserve encrypted_config")
	}
	if err := UpdateConfig(ctx, &in, OmittedConfig()); err != nil {
		t.Fatalf("UpdateConfig(omitted) error = %v", err)
	}
	if in.EncryptedConfig != originalEncryptedConfig {
		t.Fatal("UpdateConfig(omitted) mutated encrypted_config")
	}

	// 2. Supplied "config" with values replaces encrypted_config.
	var suppliedForm testInboxUpdatePayload
	if err := json.Unmarshal([]byte(`{"name":"Renamed WhatsApp","config":{"phone_number_id":"99999"}}`), &suppliedForm); err != nil {
		t.Fatalf("unmarshal supplied payload: %v", err)
	}
	if !suppliedForm.Config.Present {
		t.Fatal("expected suppliedForm.Config.Present == true")
	}
	updated, err = ApplyConfigUpdate(ctx, &in, suppliedForm.Config)
	if err != nil {
		t.Fatalf("ApplyConfigUpdate(supplied) error = %v", err)
	}
	if !updated {
		t.Fatal("ApplyConfigUpdate(supplied) reported updated = false, want true")
	}
	if in.EncryptedConfig == originalEncryptedConfig {
		t.Fatal("expected ApplyConfigUpdate(supplied) to replace encrypted_config")
	}
	cfg, err := DecryptConfig(ctx, in.EncryptedConfig)
	if err != nil {
		t.Fatalf("DecryptConfig after supplied update error = %v", err)
	}
	if cfg["phone_number_id"] != "99999" {
		t.Fatalf("cfg[phone_number_id] = %v, want 99999", cfg["phone_number_id"])
	}
	if _, exists := cfg["token"]; exists {
		t.Fatalf("expected replaced config not to retain old keys, got %+v", cfg)
	}

	// 3. Explicitly supplied empty "{}" replaces encrypted_config with empty object.
	var emptySuppliedForm testInboxUpdatePayload
	if err := json.Unmarshal([]byte(`{"name":"Cleared","config":{}}`), &emptySuppliedForm); err != nil {
		t.Fatalf("unmarshal empty supplied payload: %v", err)
	}
	if !emptySuppliedForm.Config.Present {
		t.Fatal("expected emptySuppliedForm.Config.Present == true")
	}
	beforeEmpty := in.EncryptedConfig
	updated, err = ApplyConfigUpdate(ctx, &in, emptySuppliedForm.Config)
	if err != nil {
		t.Fatalf("ApplyConfigUpdate(empty) error = %v", err)
	}
	if !updated || in.EncryptedConfig == beforeEmpty {
		t.Fatal("expected ApplyConfigUpdate(empty {}) to replace encrypted_config")
	}
	clearedCfg, err := DecryptConfig(ctx, in.EncryptedConfig)
	if err != nil {
		t.Fatalf("DecryptConfig(empty) error = %v", err)
	}
	if len(clearedCfg) != 0 {
		t.Fatalf("clearedCfg = %+v, want empty map", clearedCfg)
	}

	// 4. Explicitly supplied null is still treated as supplied (not omitted).
	var nullSuppliedForm testInboxUpdatePayload
	if err := json.Unmarshal([]byte(`{"name":"NullConfig","config":null}`), &nullSuppliedForm); err != nil {
		t.Fatalf("unmarshal null supplied payload: %v", err)
	}
	if !nullSuppliedForm.Config.Present {
		t.Fatal("expected nullSuppliedForm.Config.Present == true")
	}
	updated, err = ApplyConfigUpdate(ctx, &in, SuppliedConfig(Config{"temp": "x"}))
	if err != nil || !updated {
		t.Fatalf("ApplyConfigUpdate(temp) updated=%v, err=%v", updated, err)
	}
	beforeNull := in.EncryptedConfig
	updated, err = ApplyConfigUpdate(ctx, &in, nullSuppliedForm.Config)
	if err != nil || !updated || in.EncryptedConfig == beforeNull {
		t.Fatalf("expected supplied null config to replace encrypted_config, updated=%v err=%v", updated, err)
	}
	nullCfg, err := DecryptConfig(ctx, in.EncryptedConfig)
	if err != nil || len(nullCfg) != 0 {
		t.Fatalf("DecryptConfig(null supplied) = %+v, err = %v; want empty map", nullCfg, err)
	}

	// Config updates must never mutate webhook_secret.
	if in.WebhookSecret != originalEncryptedSecret {
		t.Fatal("config update unexpectedly modified webhook_secret")
	}
	gotSecret, err := DecryptWebhookSecret(ctx, in.WebhookSecret)
	if err != nil || gotSecret != originalSecret {
		t.Fatalf("DecryptWebhookSecret after config updates = %q, err = %v; want %q", gotSecret, err, originalSecret)
	}
}

func TestWebhookSecretEncryptedPersistenceAndOneTimeInertiaFlash(t *testing.T) {
	var stored models.Inbox
	var createdPlaintext string
	var rotatedPlaintext string

	client := laraveltest.New(t, laravel.Options{
		Views: resources.Views,
		Middleware: func(m *laravel.Middleware, cfg *config.Config) {
			m.Web.Append(inertia.Middleware{ErrorPage: "Error"})
		},
		Routes: laravel.Routes{
			Web: func(route *routing.Router, _ *config.Config) {
				route.Post("/inboxes", func(r *web.Request) *web.Response {
					stored = models.Inbox{
						ID:       1,
						TenantID: 1,
						UUID:     "00000000-0000-4000-8000-000000000010",
						Name:     "Meta Support",
						Channel:  ChannelMeta,
					}
					secret, err := PrepareCreate(r, &stored, Config{"page_id": "page-1", "app_secret": "meta-secret"})
					if err != nil {
						return web.Fail(err)
					}
					createdPlaintext = secret

					if err := FlashRevealedWebhookSecret(r, secret); err != nil {
						return web.Fail(err)
					}

					return web.Redirect("/dashboard")
				})

				route.Patch("/inboxes/1", func(r *web.Request) *web.Response {
					if _, err := ApplyConfigUpdate(r, &stored, OmittedConfig()); err != nil {
						return web.Fail(err)
					}

					return web.Redirect("/dashboard")
				})

				route.Post("/inboxes/1/rotate-secret", func(r *web.Request) *web.Response {
					secret, err := PrepareRotateWebhookSecret(r, &stored)
					if err != nil {
						return web.Fail(err)
					}
					rotatedPlaintext = secret

					if err := FlashRevealedWebhookSecret(r, secret); err != nil {
						return web.Fail(err)
					}

					return web.Redirect("/dashboard")
				})

				route.Get("/dashboard", func(*web.Request) *web.Response {
					return inertia.Render("Dashboard", inertia.Props{"inbox": stored})
				})
			},
		},
	}, laraveltest.Env(baseTestEnv(crypt.GenerateKey(crypt.AES256CBC)))).WithoutRedirects()

	// Create: persists only encrypted form, exposes plaintext only in one-time flash.
	client.Post("/inboxes", nil).AssertRedirect("/dashboard")
	if createdPlaintext == "" {
		t.Fatal("expected generated webhook secret during create")
	}
	if stored.WebhookSecret == createdPlaintext || strings.Contains(stored.WebhookSecret, createdPlaintext) {
		t.Fatal("stored.WebhookSecret must contain ciphertext, not plaintext")
	}
	decrypted, err := DecryptWebhookSecret(client.Context(), stored.WebhookSecret)
	if err != nil || decrypted != createdPlaintext {
		t.Fatalf("DecryptWebhookSecret = %q, err = %v; want %q", decrypted, err, createdPlaintext)
	}

	rawModelJSON, err := json.Marshal(stored)
	if err != nil {
		t.Fatalf("json.Marshal(stored) error = %v", err)
	}
	if strings.Contains(string(rawModelJSON), createdPlaintext) || strings.Contains(string(rawModelJSON), "meta-secret") {
		t.Fatalf("models.Inbox JSON leaked secret or config: %s", rawModelJSON)
	}

	client.Get("/dashboard").
		AssertStatus(http.StatusOK).
		AssertFlash(RevealedWebhookSecretFlashKey, createdPlaintext).
		AssertPropMissing("inbox.webhook_secret").
		AssertPropMissing("inbox.encrypted_config")

	// Second visit must not expose revealed_webhook_secret again.
	client.Get("/dashboard").
		AssertStatus(http.StatusOK).
		AssertFlashMissing(RevealedWebhookSecretFlashKey)

	// Config update must not flash revealed_webhook_secret.
	client.Patch("/inboxes/1", nil).AssertRedirect("/dashboard")
	client.Get("/dashboard").
		AssertStatus(http.StatusOK).
		AssertFlashMissing(RevealedWebhookSecretFlashKey)

	// Rotate: generates a new secret, stores only encrypted form, flashes once.
	prevEncryptedSecret := stored.WebhookSecret
	client.Post("/inboxes/1/rotate-secret", nil).AssertRedirect("/dashboard")
	if rotatedPlaintext == "" || rotatedPlaintext == createdPlaintext {
		t.Fatalf("expected distinct rotated secret, got %q (prev %q)", rotatedPlaintext, createdPlaintext)
	}
	if stored.WebhookSecret == prevEncryptedSecret || strings.Contains(stored.WebhookSecret, rotatedPlaintext) {
		t.Fatal("stored.WebhookSecret was not updated with new ciphertext")
	}
	decryptedRotated, err := DecryptWebhookSecret(client.Context(), stored.WebhookSecret)
	if err != nil || decryptedRotated != rotatedPlaintext {
		t.Fatalf("DecryptWebhookSecret(rotated) = %q, err = %v; want %q", decryptedRotated, err, rotatedPlaintext)
	}

	client.Get("/dashboard").
		AssertStatus(http.StatusOK).
		AssertFlash(RevealedWebhookSecretFlashKey, rotatedPlaintext)

	// Subsequent visit clears the one-time flash.
	client.Get("/dashboard").
		AssertStatus(http.StatusOK).
		AssertFlashMissing(RevealedWebhookSecretFlashKey)
}

func TestConfigValidationAndErrorGuards(t *testing.T) {
	client := newCryptTestClient(t, crypt.GenerateKey(crypt.AES256CBC))
	ctx := client.Context()

	if _, err := EncryptConfig(nil, Config{}); err == nil {
		t.Fatal("EncryptConfig(nil ctx) = nil, want error")
	}
	if _, err := DecryptConfig(nil, "payload"); err == nil {
		t.Fatal("DecryptConfig(nil ctx) = nil, want error")
	}
	if _, err := EncryptWebhookSecret(nil, "secret"); err == nil {
		t.Fatal("EncryptWebhookSecret(nil ctx) = nil, want error")
	}
	if _, err := EncryptWebhookSecret(ctx, ""); err == nil {
		t.Fatal("EncryptWebhookSecret(empty) = nil, want error")
	}
	if _, err := DecryptWebhookSecret(nil, "payload"); err == nil {
		t.Fatal("DecryptWebhookSecret(nil ctx) = nil, want error")
	}
	if _, err := DecryptConfig(ctx, "not-valid-base64-payload"); !errors.Is(err, crypt.ErrInvalidPayload) {
		t.Fatalf("DecryptConfig(invalid) error = %v, want ErrInvalidPayload", err)
	}
	if _, err := DecryptWebhookSecret(ctx, "not-valid-base64-payload"); !errors.Is(err, crypt.ErrInvalidPayload) {
		t.Fatalf("DecryptWebhookSecret(invalid) error = %v, want ErrInvalidPayload", err)
	}

	if _, err := PrepareCreate(nil, &models.Inbox{}, nil); err == nil {
		t.Fatal("PrepareCreate(nil ctx) = nil, want error")
	}
	if _, err := PrepareCreate(ctx, nil, nil); err == nil {
		t.Fatal("PrepareCreate(nil model) = nil, want error")
	}
	if _, err := Create(nil, &models.Inbox{}, nil); err == nil {
		t.Fatal("Create(nil ctx) = nil, want error")
	}
	if _, err := Create(ctx, nil, nil); err == nil {
		t.Fatal("Create(nil model) = nil, want error")
	}
	if err := UpdateConfig(nil, &models.Inbox{}, OmittedConfig()); err == nil {
		t.Fatal("UpdateConfig(nil ctx) = nil, want error")
	}
	if err := UpdateConfig(ctx, nil, OmittedConfig()); err == nil {
		t.Fatal("UpdateConfig(nil model) = nil, want error")
	}
	if _, err := RotateWebhookSecret(nil, &models.Inbox{}); err == nil {
		t.Fatal("RotateWebhookSecret(nil ctx) = nil, want error")
	}
	if _, err := RotateWebhookSecret(ctx, nil); err == nil {
		t.Fatal("RotateWebhookSecret(nil model) = nil, want error")
	}
	if _, err := PrepareRotateWebhookSecret(nil, &models.Inbox{}); err == nil {
		t.Fatal("PrepareRotateWebhookSecret(nil ctx) = nil, want error")
	}
	if _, err := PrepareRotateWebhookSecret(ctx, nil); err == nil {
		t.Fatal("PrepareRotateWebhookSecret(nil model) = nil, want error")
	}
	if err := ReencryptSecrets(nil, &models.Inbox{}); err == nil {
		t.Fatal("ReencryptSecrets(nil ctx) = nil, want error")
	}
	if err := ReencryptSecrets(ctx, nil); err == nil {
		t.Fatal("ReencryptSecrets(nil model) = nil, want error")
	}
	if err := PrepareReencryptSecrets(nil, &models.Inbox{}); err == nil {
		t.Fatal("PrepareReencryptSecrets(nil ctx) = nil, want error")
	}
	if err := PrepareReencryptSecrets(ctx, nil); err == nil {
		t.Fatal("PrepareReencryptSecrets(nil model) = nil, want error")
	}
	if _, err := ResolveConfigUpdate(nil, "enc", OmittedConfig()); err == nil {
		t.Fatal("ResolveConfigUpdate(nil ctx) = nil, want error")
	}
	if _, err := ApplyConfigUpdate(nil, &models.Inbox{}, OmittedConfig()); err == nil {
		t.Fatal("ApplyConfigUpdate(nil ctx) = nil, want error")
	}
	if _, err := ApplyConfigUpdate(ctx, nil, OmittedConfig()); err == nil {
		t.Fatal("ApplyConfigUpdate(nil model) = nil, want error")
	}

	if err := FlashRevealedWebhookSecret(nil, "secret"); err == nil {
		t.Fatal("FlashRevealedWebhookSecret(nil req) = nil, want error")
	}

	// FlashRevealedWebhookSecret requires non-empty secret and active session.
	noSessionClient := laraveltest.New(t, laravel.Options{
		Routes: laravel.Routes{
			API: func(route *routing.Router, _ *config.Config) {
				route.Post("/flash-empty", func(r *web.Request) *web.Response {
					if err := FlashRevealedWebhookSecret(r, ""); err != nil {
						return web.Abort(http.StatusBadRequest)
					}
					return web.NoContent()
				})
				route.Post("/flash-no-session", func(r *web.Request) *web.Response {
					if err := FlashRevealedWebhookSecret(r, "secret"); err != nil {
						return web.Abort(http.StatusBadRequest)
					}
					return web.NoContent()
				})
			},
		},
	}, laraveltest.Env(baseTestEnv(crypt.GenerateKey(crypt.AES256CBC))))
	noSessionClient.Post("/api/flash-empty", nil).AssertStatus(http.StatusBadRequest)
	noSessionClient.Post("/api/flash-no-session", nil).AssertStatus(http.StatusBadRequest)
}

func TestWhatsAppConfigEncryptDecryptAndKeyRotation(t *testing.T) {
	oldKey := crypt.GenerateKey(crypt.AES256CBC)
	newKey := crypt.GenerateKey(crypt.AES256CBC)

	oldClient := newCryptTestClient(t, oldKey)
	oldCtx := oldClient.Context()

	in := models.Inbox{
		TenantID: 1,
		UUID:     "00000000-0000-4000-8000-000000000021",
		Name:     "WhatsApp Cloud",
		Channel:  ChannelWhatsApp,
	}
	webhookPlaintext, err := PrepareCreateWhatsApp(oldCtx, &in, WhatsAppConfig{
		PhoneNumberID: " 10987654321 ",
		AccessToken:   " EAA-secret-access-token ",
		VerifyToken:   " verify-secret-token ",
		WABAID:        " 2233445566 ",
		APIVersion:    " v22.0 ",
		AppSecret:     " meta-app-secret-123 ",
	})
	if err != nil {
		t.Fatalf("PrepareCreateWhatsApp error = %v", err)
	}
	if webhookPlaintext == "" {
		t.Fatal("expected generated webhook secret")
	}
	for _, secret := range []string{"EAA-secret-access-token", "verify-secret-token", "meta-app-secret-123"} {
		if strings.Contains(in.EncryptedConfig, secret) {
			t.Fatalf("encrypted_config leaked plaintext %q", secret)
		}
	}

	// Verify ciphertext is produced directly by go.laravel.com/crypt using APP_KEY.
	own, err := crypt.New(oldKey, crypt.AES256CBC)
	if err != nil {
		t.Fatalf("crypt.New error = %v", err)
	}
	rawWA, err := own.Decrypt[WhatsAppConfig](in.EncryptedConfig)
	if err != nil {
		t.Fatalf("own.Decrypt[WhatsAppConfig] error = %v", err)
	}
	if rawWA.PhoneNumberID != "10987654321" ||
		rawWA.AccessToken != "EAA-secret-access-token" ||
		rawWA.VerifyToken != "verify-secret-token" ||
		rawWA.WABAID != "2233445566" ||
		rawWA.APIVersion != "v22.0" ||
		rawWA.AppSecret != "meta-app-secret-123" {
		t.Fatalf("unexpected decrypted WhatsAppConfig: %+v", rawWA)
	}

	// Generic DecryptConfig also reads WhatsApp payloads cleanly.
	rawMap, err := DecryptConfig(oldCtx, in.EncryptedConfig)
	if err != nil {
		t.Fatalf("DecryptConfig error = %v", err)
	}
	if rawMap["phone_number_id"] != "10987654321" || rawMap["access_token"] != "EAA-secret-access-token" {
		t.Fatalf("unexpected DecryptConfig map: %+v", rawMap)
	}

	// Optional fields omitted: waba_id and app_secret stay empty, api_version defaults to v21.0.
	minimalEnc, err := EncryptWhatsAppConfig(oldCtx, WhatsAppConfig{
		PhoneNumberID: "111222333",
		AccessToken:   "tok-minimal",
		VerifyToken:   "ver-minimal",
	})
	if err != nil {
		t.Fatalf("EncryptWhatsAppConfig(minimal) error = %v", err)
	}
	minimalDec, err := DecryptWhatsAppConfig(oldCtx, minimalEnc)
	if err != nil {
		t.Fatalf("DecryptWhatsAppConfig(minimal) error = %v", err)
	}
	if minimalDec.APIVersion != "v21.0" || minimalDec.WABAID != "" || minimalDec.AppSecret != "" {
		t.Fatalf("unexpected minimal WhatsAppConfig: %+v", minimalDec)
	}

	// Key rotation: APP_PREVIOUS_KEYS decrypts old payload, re-encryption upgrades to new APP_KEY.
	rotatedClient := newCryptTestClient(t, newKey, oldKey)
	rotatedCtx := rotatedClient.Context()

	decryptedRotated, err := DecryptWhatsAppConfig(rotatedCtx, in.EncryptedConfig)
	if err != nil {
		t.Fatalf("DecryptWhatsAppConfig with APP_PREVIOUS_KEYS error = %v", err)
	}
	if decryptedRotated.AccessToken != "EAA-secret-access-token" || decryptedRotated.AppSecret != "meta-app-secret-123" {
		t.Fatalf("unexpected rotated decryption: %+v", decryptedRotated)
	}

	reencrypted := in
	if err := PrepareReencryptSecrets(rotatedCtx, &reencrypted); err != nil {
		t.Fatalf("PrepareReencryptSecrets error = %v", err)
	}

	newOnlyClient := newCryptTestClient(t, newKey)
	newOnlyCtx := newOnlyClient.Context()
	if _, err := DecryptWhatsAppConfig(newOnlyCtx, in.EncryptedConfig); !errors.Is(err, crypt.ErrInvalidMAC) {
		t.Fatalf("expected ErrInvalidMAC without APP_PREVIOUS_KEYS, got %v", err)
	}
	afterReencrypt, err := DecryptWhatsAppConfig(newOnlyCtx, reencrypted.EncryptedConfig)
	if err != nil {
		t.Fatalf("DecryptWhatsAppConfig(reencrypted) error = %v", err)
	}
	if afterReencrypt.AccessToken != "EAA-secret-access-token" || afterReencrypt.VerifyToken != "verify-secret-token" || afterReencrypt.AppSecret != "meta-app-secret-123" {
		t.Fatalf("re-encrypted WhatsAppConfig mismatch: %+v", afterReencrypt)
	}
}

func TestWhatsAppConfigValidation(t *testing.T) {
	client := newCryptTestClient(t, crypt.GenerateKey(crypt.AES256CBC))
	ctx := client.Context()

	cases := []struct {
		name      string
		cfg       WhatsAppConfig
		wantField string
	}{
		{
			name: "missing phone_number_id",
			cfg: WhatsAppConfig{
				PhoneNumberID: "   ",
				AccessToken:   "tok",
				VerifyToken:   "ver",
			},
			wantField: "phone_number_id",
		},
		{
			name: "missing access_token",
			cfg: WhatsAppConfig{
				PhoneNumberID: "123",
				AccessToken:   "",
				VerifyToken:   "ver",
			},
			wantField: "access_token",
		},
		{
			name: "missing verify_token",
			cfg: WhatsAppConfig{
				PhoneNumberID: "123",
				AccessToken:   "tok",
				VerifyToken:   "   ",
			},
			wantField: "verify_token",
		},
		{
			name: "invalid api_version",
			cfg: WhatsAppConfig{
				PhoneNumberID: "123",
				AccessToken:   "tok",
				VerifyToken:   "ver",
				APIVersion:    "v21.0/../../me",
			},
			wantField: "api_version",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := EncryptWhatsAppConfig(ctx, tc.cfg)
			var inputErr *web.InputError
			if !errors.As(err, &inputErr) {
				t.Fatalf("expected *web.InputError, got %v", err)
			}
			if len(inputErr.Fields.Messages(tc.wantField)) == 0 {
				t.Fatalf("expected error on %q, got %+v", tc.wantField, inputErr.Fields)
			}
		})
	}

	if _, err := WhatsAppConfigFromConfig(Config{"phone_number_id": 12345}); err == nil {
		t.Fatal("expected WhatsAppConfigFromConfig to reject non-string phone_number_id")
	}
	if _, err := WhatsAppConfigUpdateFromConfig(Config{"access_token": true}); err == nil {
		t.Fatal("expected WhatsAppConfigUpdateFromConfig to reject non-string access_token")
	}
}

func TestWhatsAppConfigMergingPreservesOmittedAndEmptySecrets(t *testing.T) {
	oldKey := crypt.GenerateKey(crypt.AES256CBC)
	newKey := crypt.GenerateKey(crypt.AES256CBC)

	oldClient := newCryptTestClient(t, oldKey)
	oldCtx := oldClient.Context()

	in := models.Inbox{
		TenantID: 1,
		UUID:     "00000000-0000-4000-8000-000000000022",
		Name:     "WA Merge",
		Channel:  ChannelWhatsApp,
	}
	originalWebhookSecret, err := PrepareCreateWhatsApp(oldCtx, &in, WhatsAppConfig{
		PhoneNumberID: "phone-1",
		AccessToken:   "access-secret-1",
		VerifyToken:   "verify-secret-1",
		WABAID:        "waba-1",
		APIVersion:    "v21.0",
		AppSecret:     "app-secret-1",
	})
	if err != nil {
		t.Fatalf("PrepareCreateWhatsApp error = %v", err)
	}
	initialEncryptedConfig := in.EncryptedConfig
	initialWebhookSecret := in.WebhookSecret

	type putPayload struct {
		Config validation.Sometimes[WhatsAppConfigUpdate] `json:"config"`
	}

	// 1. Omitted config field preserves encrypted_config verbatim.
	var omittedConfigForm putPayload
	if err := json.Unmarshal([]byte(`{}`), &omittedConfigForm); err != nil {
		t.Fatalf("unmarshal omitted config: %v", err)
	}
	updated, err := ApplyWhatsAppConfigUpdate(oldCtx, &in, omittedConfigForm.Config)
	if err != nil || updated {
		t.Fatalf("ApplyWhatsAppConfigUpdate(omitted) updated=%v, err=%v", updated, err)
	}
	if in.EncryptedConfig != initialEncryptedConfig {
		t.Fatal("omitted config mutated encrypted_config")
	}

	// 2. PUT with omitted secrets and empty/whitespace/null secrets preserves all previously encrypted secrets.
	rotatedClient := newCryptTestClient(t, newKey, oldKey)
	rotatedCtx := rotatedClient.Context()

	var emptySecretsForm putPayload
	if err := json.Unmarshal([]byte(`{
		"config": {
			"phone_number_id": "phone-2",
			"access_token": "",
			"verify_token": "   ",
			"app_secret": null
		}
	}`), &emptySecretsForm); err != nil {
		t.Fatalf("unmarshal empty secrets payload: %v", err)
	}

	updated, err = ApplyWhatsAppConfigUpdate(rotatedCtx, &in, emptySecretsForm.Config)
	if err != nil || !updated {
		t.Fatalf("ApplyWhatsAppConfigUpdate(empty secrets) updated=%v, err=%v", updated, err)
	}

	// New ciphertext must be decryptable using newKey alone (re-encrypted under APP_KEY).
	newOnlyClient := newCryptTestClient(t, newKey)
	newOnlyCtx := newOnlyClient.Context()
	merged, err := DecryptWhatsAppConfig(newOnlyCtx, in.EncryptedConfig)
	if err != nil {
		t.Fatalf("DecryptWhatsAppConfig after merge error = %v", err)
	}
	if merged.PhoneNumberID != "phone-2" {
		t.Fatalf("PhoneNumberID = %q, want phone-2", merged.PhoneNumberID)
	}
	if merged.AccessToken != "access-secret-1" {
		t.Fatalf("AccessToken = %q, want access-secret-1 preserved", merged.AccessToken)
	}
	if merged.VerifyToken != "verify-secret-1" {
		t.Fatalf("VerifyToken = %q, want verify-secret-1 preserved", merged.VerifyToken)
	}
	if merged.AppSecret != "app-secret-1" {
		t.Fatalf("AppSecret = %q, want app-secret-1 preserved", merged.AppSecret)
	}
	if merged.WABAID != "waba-1" || merged.APIVersion != "v21.0" {
		t.Fatalf("expected non-secret omitted fields preserved, got waba_id=%q api_version=%q", merged.WABAID, merged.APIVersion)
	}

	// 3. PUT with omitted secrets, clearing waba_id, updating api_version, and rotating only access_token.
	var partialRotateForm putPayload
	if err := json.Unmarshal([]byte(`{
		"config": {
			"access_token": "access-secret-2",
			"waba_id": "",
			"api_version": "v22.0"
		}
	}`), &partialRotateForm); err != nil {
		t.Fatalf("unmarshal partial rotate payload: %v", err)
	}

	updated, err = ApplyWhatsAppConfigUpdate(newOnlyCtx, &in, partialRotateForm.Config)
	if err != nil || !updated {
		t.Fatalf("ApplyWhatsAppConfigUpdate(partial rotate) updated=%v, err=%v", updated, err)
	}
	afterRotate, err := DecryptWhatsAppConfig(newOnlyCtx, in.EncryptedConfig)
	if err != nil {
		t.Fatalf("DecryptWhatsAppConfig after partial rotate error = %v", err)
	}
	if afterRotate.PhoneNumberID != "phone-2" ||
		afterRotate.AccessToken != "access-secret-2" ||
		afterRotate.VerifyToken != "verify-secret-1" ||
		afterRotate.AppSecret != "app-secret-1" ||
		afterRotate.WABAID != "" ||
		afterRotate.APIVersion != "v22.0" {
		t.Fatalf("unexpected merged config after partial rotate: %+v", afterRotate)
	}

	// 4. Generic ConfigUpdate map merge preserves secrets when omitted or empty.
	resolvedMapEnc, err := ResolveWhatsAppConfigMapUpdate(newOnlyCtx, in.EncryptedConfig, SuppliedConfig(Config{
		"phone_number_id": "phone-3",
		"access_token":    "",
		"app_secret":      nil,
	}))
	if err != nil {
		t.Fatalf("ResolveWhatsAppConfigMapUpdate error = %v", err)
	}
	afterMap, err := DecryptWhatsAppConfig(newOnlyCtx, resolvedMapEnc)
	if err != nil {
		t.Fatalf("DecryptWhatsAppConfig(map merge) error = %v", err)
	}
	if afterMap.PhoneNumberID != "phone-3" ||
		afterMap.AccessToken != "access-secret-2" ||
		afterMap.VerifyToken != "verify-secret-1" ||
		afterMap.AppSecret != "app-secret-1" {
		t.Fatalf("unexpected map-merged WhatsAppConfig: %+v", afterMap)
	}

	// 5. Explicit empty api_version resets to the default v21.0 while preserving secrets.
	var resetVersionForm putPayload
	if err := json.Unmarshal([]byte(`{"config":{"api_version":""}}`), &resetVersionForm); err != nil {
		t.Fatalf("unmarshal reset version form: %v", err)
	}
	if updated, err := ApplyWhatsAppConfigUpdate(newOnlyCtx, &in, resetVersionForm.Config); err != nil || !updated {
		t.Fatalf("ApplyWhatsAppConfigUpdate(reset api_version) updated=%v, err=%v", updated, err)
	}
	afterReset, err := DecryptWhatsAppConfig(newOnlyCtx, in.EncryptedConfig)
	if err != nil {
		t.Fatalf("DecryptWhatsAppConfig after api_version reset error = %v", err)
	}
	if afterReset.APIVersion != "v21.0" || afterReset.AccessToken != "access-secret-2" || afterReset.VerifyToken != "verify-secret-1" {
		t.Fatalf("unexpected config after api_version reset: %+v", afterReset)
	}

	// 6. Explicit empty phone_number_id fails with 422 InputError.
	var badPhoneForm putPayload
	if err := json.Unmarshal([]byte(`{"config":{"phone_number_id":""}}`), &badPhoneForm); err != nil {
		t.Fatalf("unmarshal bad phone form: %v", err)
	}
	_, err = ResolveWhatsAppConfigUpdate(newOnlyCtx, in.EncryptedConfig, badPhoneForm.Config)
	var inputErr *web.InputError
	if !errors.As(err, &inputErr) || len(inputErr.Fields.Messages("phone_number_id")) == 0 {
		t.Fatalf("expected *web.InputError on phone_number_id, got %v", err)
	}

	// Webhook secret must remain untouched by config merges.
	if in.WebhookSecret != initialWebhookSecret {
		t.Fatal("WhatsApp config merge unexpectedly modified webhook_secret")
	}
	gotSec, err := DecryptWebhookSecret(rotatedCtx, in.WebhookSecret)
	if err != nil || gotSec != originalWebhookSecret {
		t.Fatalf("DecryptWebhookSecret = %q, err = %v; want %q", gotSec, err, originalWebhookSecret)
	}
}

func TestWhatsAppConfigSecretFreeProjection(t *testing.T) {
	oldKey := crypt.GenerateKey(crypt.AES256CBC)
	newKey := crypt.GenerateKey(crypt.AES256CBC)

	oldClient := newCryptTestClient(t, oldKey)
	oldCtx := oldClient.Context()

	full := WhatsAppConfig{
		PhoneNumberID: " 10987654321 ",
		AccessToken:   " EAA-projection-access-secret ",
		VerifyToken:   " projection-verify-secret ",
		WABAID:        " 2233445566 ",
		APIVersion:    " v22.0 ",
		AppSecret:     " projection-app-secret ",
	}

	pub := full.PublicResponse()
	if pub.PhoneNumberID != "10987654321" ||
		pub.WABAID != "2233445566" ||
		pub.APIVersion != "v22.0" ||
		!pub.HasAccessToken ||
		!pub.HasVerifyToken ||
		!pub.HasAppSecret {
		t.Fatalf("unexpected WhatsAppConfig.PublicResponse(): %+v", pub)
	}

	rawPub, err := json.Marshal(pub)
	if err != nil {
		t.Fatalf("json.Marshal(PublicResponse) error = %v", err)
	}
	for _, secret := range []string{
		"EAA-projection-access-secret",
		"projection-verify-secret",
		"projection-app-secret",
	} {
		if strings.Contains(string(rawPub), secret) {
			t.Fatalf("PublicResponse JSON leaked plaintext secret %q: %s", secret, rawPub)
		}
	}

	var pubMap map[string]any
	if err := json.Unmarshal(rawPub, &pubMap); err != nil {
		t.Fatalf("json.Unmarshal(PublicResponse) error = %v", err)
	}
	for _, forbidden := range []string{"access_token", "verify_token", "app_secret"} {
		if _, exists := pubMap[forbidden]; exists {
			t.Fatalf("PublicResponse JSON exposed forbidden key %q: %s", forbidden, rawPub)
		}
	}

	// Whitespace-only or empty secrets project false flags.
	blankSecrets := WhatsAppConfig{
		PhoneNumberID: "12345",
		AccessToken:   "   ",
		VerifyToken:   "",
		APIVersion:    "v21.0",
		AppSecret:     "\t",
	}
	blankPub := blankSecrets.PublicResponse()
	if blankPub.HasAccessToken || blankPub.HasVerifyToken || blankPub.HasAppSecret {
		t.Fatalf("expected false presence flags for blank secrets, got %+v", blankPub)
	}

	// PrepareCreateWhatsApp defaults blank channel and rejects non-whatsapp channels.
	wrongChannel := models.Inbox{Channel: ChannelEmail}
	if _, err := PrepareCreateWhatsApp(oldCtx, &wrongChannel, full); err == nil {
		t.Fatal("expected PrepareCreateWhatsApp to reject non-whatsapp channel")
	}

	in := models.Inbox{
		ID:       9,
		TenantID: 2,
		UUID:     "00000000-0000-4000-8000-000000000023",
		Name:     "WA Projection",
	}
	webhookPlaintext, err := PrepareCreateWhatsApp(oldCtx, &in, full)
	if err != nil {
		t.Fatalf("PrepareCreateWhatsApp error = %v", err)
	}
	if in.Channel != ChannelWhatsApp {
		t.Fatalf("expected PrepareCreateWhatsApp to default Channel to %q, got %q", ChannelWhatsApp, in.Channel)
	}

	// Project model using APP_PREVIOUS_KEYS and verify serialized JSON is secret-free.
	rotatedClient := newCryptTestClient(t, newKey, oldKey)
	rotatedCtx := rotatedClient.Context()
	projected, err := in.WithSafeWhatsAppConfig(rotatedCtx)
	if err != nil {
		t.Fatalf("WithSafeWhatsAppConfig error = %v", err)
	}
	rawInbox, err := json.Marshal(projected)
	if err != nil {
		t.Fatalf("json.Marshal(projected) error = %v", err)
	}
	for _, secret := range []string{
		"EAA-projection-access-secret",
		"projection-verify-secret",
		"projection-app-secret",
		webhookPlaintext,
		in.EncryptedConfig,
		in.WebhookSecret,
	} {
		if strings.Contains(string(rawInbox), secret) {
			t.Fatalf("projected Inbox JSON leaked secret %q: %s", secret, rawInbox)
		}
	}
}

func TestWhatsAppConfigUsesConfiguredDefaultAPIVersion(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	env := baseTestEnv(appKey)
	env["WHATSAPP_API_VERSION"] = "v22.0"

	client := laraveltest.New(t, laravel.Options{
		Register: appconfig.RegisterMedia,
	}, laraveltest.Env(env))
	ctx := client.Context()

	if media := appconfig.MediaFrom(ctx); media == nil || media.WhatsAppAPIVersion != "v22.0" {
		t.Fatalf("MediaFrom(ctx).WhatsAppAPIVersion = %+v, want v22.0", media)
	}

	// Create with omitted api_version uses configured WHATSAPP_API_VERSION.
	in := models.Inbox{
		TenantID: 1,
		UUID:     "00000000-0000-4000-8000-000000000024",
		Name:     "WA Configured Default",
		Channel:  ChannelWhatsApp,
	}
	if _, err := PrepareCreateWhatsApp(ctx, &in, WhatsAppConfig{
		PhoneNumberID: "10987654321",
		AccessToken:   "EAA-access-token",
		VerifyToken:   "verify-token",
	}); err != nil {
		t.Fatalf("PrepareCreateWhatsApp error = %v", err)
	}

	created, err := DecryptWhatsAppConfig(ctx, in.EncryptedConfig)
	if err != nil {
		t.Fatalf("DecryptWhatsAppConfig error = %v", err)
	}
	if created.APIVersion != "v22.0" {
		t.Fatalf("created APIVersion = %q, want v22.0", created.APIVersion)
	}

	// Explicit override persists while blank/null reset reverts to configured WHATSAPP_API_VERSION.
	type putPayload struct {
		Config validation.Sometimes[WhatsAppConfigUpdate] `json:"config"`
	}

	var overrideForm putPayload
	if err := json.Unmarshal([]byte(`{"config":{"api_version":"v20.0"}}`), &overrideForm); err != nil {
		t.Fatalf("unmarshal override payload: %v", err)
	}
	updated, err := ApplyWhatsAppConfigUpdate(ctx, &in, overrideForm.Config)
	if err != nil || !updated {
		t.Fatalf("ApplyWhatsAppConfigUpdate(override) updated=%v, err=%v", updated, err)
	}
	overridden, err := DecryptWhatsAppConfig(ctx, in.EncryptedConfig)
	if err != nil {
		t.Fatalf("DecryptWhatsAppConfig(override) error = %v", err)
	}
	if overridden.APIVersion != "v20.0" {
		t.Fatalf("overridden APIVersion = %q, want v20.0", overridden.APIVersion)
	}

	for _, payload := range []string{
		`{"config":{"api_version":""}}`,
		`{"config":{"api_version":null}}`,
	} {
		if _, err := ApplyWhatsAppConfigUpdate(ctx, &in, overrideForm.Config); err != nil {
			t.Fatalf("reset setup override error = %v", err)
		}
		var resetForm putPayload
		if err := json.Unmarshal([]byte(payload), &resetForm); err != nil {
			t.Fatalf("unmarshal reset payload %s: %v", payload, err)
		}
		updated, err := ApplyWhatsAppConfigUpdate(ctx, &in, resetForm.Config)
		if err != nil || !updated {
			t.Fatalf("ApplyWhatsAppConfigUpdate(%s) updated=%v, err=%v", payload, updated, err)
		}
		afterReset, err := DecryptWhatsAppConfig(ctx, in.EncryptedConfig)
		if err != nil {
			t.Fatalf("DecryptWhatsAppConfig(%s) error = %v", payload, err)
		}
		if afterReset.APIVersion != "v22.0" {
			t.Fatalf("afterReset APIVersion for %s = %q, want v22.0", payload, afterReset.APIVersion)
		}
	}

	// Blank WHATSAPP_API_VERSION falls back to appconfig.DefaultWhatsAppAPIVersion.
	defaultClient := laraveltest.New(t, laravel.Options{
		Register: appconfig.RegisterMedia,
	}, laraveltest.Env(baseTestEnv(appKey)))
	defaultValidated, err := ValidateWhatsAppConfig(defaultClient.Context(), WhatsAppConfig{
		PhoneNumberID: "10987654321",
		AccessToken:   "EAA-access-token",
		VerifyToken:   "verify-token",
	})
	if err != nil {
		t.Fatalf("ValidateWhatsAppConfig(default) error = %v", err)
	}
	if defaultValidated.APIVersion != appconfig.DefaultWhatsAppAPIVersion {
		t.Fatalf("defaultValidated.APIVersion = %q, want %q", defaultValidated.APIVersion, appconfig.DefaultWhatsAppAPIVersion)
	}
}

// TestMergeWhatsAppConfigPhoneNumberIDPresenceSemantics verifies that
// phone_number_id is treated as a nonsecret Present-based field: omitted
// preserves the stored value, explicit null/empty/whitespace clears it and
// surfaces a 422 *web.InputError on phone_number_id, and a nonempty value is
// stored trimmed. Secret fields (access_token, verify_token, app_secret) keep
// the omitted/empty-preserve behavior, and waba_id clearing plus api_version
// default-reset remain unchanged.
func TestMergeWhatsAppConfigPhoneNumberIDPresenceSemantics(t *testing.T) {
	ctx := newCryptTestClient(t, crypt.GenerateKey(crypt.AES256CBC)).Context()

	existing := WhatsAppConfig{
		PhoneNumberID: "phone-old",
		AccessToken:   "access-secret",
		VerifyToken:   "verify-secret",
		WABAID:        "waba-old",
		APIVersion:    "v21.0",
		AppSecret:     "app-secret",
	}

	requirePhoneInputError := func(t *testing.T, err error) {
		t.Helper()
		var inputErr *web.InputError
		if !errors.As(err, &inputErr) {
			t.Fatalf("expected *web.InputError, got %v", err)
		}
		if len(inputErr.Fields.Messages("phone_number_id")) == 0 {
			t.Fatalf("expected validation messages on phone_number_id, got %v", inputErr.Fields)
		}
	}

	assertSecretsPreserved := func(t *testing.T, merged WhatsAppConfig) {
		t.Helper()
		if merged.AccessToken != "access-secret" {
			t.Fatalf("AccessToken = %q, want access-secret preserved", merged.AccessToken)
		}
		if merged.VerifyToken != "verify-secret" {
			t.Fatalf("VerifyToken = %q, want verify-secret preserved", merged.VerifyToken)
		}
		if merged.AppSecret != "app-secret" {
			t.Fatalf("AppSecret = %q, want app-secret preserved", merged.AppSecret)
		}
	}

	// JSON-driven cases: omitted vs explicit empty vs whitespace vs null vs nonempty.
	for _, tc := range []struct {
		name      string
		payload   string
		wantPhone string
		wantErr   bool
	}{
		{"omitted preserves stored value", `{}`, "phone-old", false},
		{"explicit empty clears and fails required", `{"phone_number_id":""}`, "", true},
		{"whitespace only clears and fails required", `{"phone_number_id":"   "}`, "", true},
		{"explicit null clears and fails required", `{"phone_number_id":null}`, "", true},
		{"nonempty value stored trimmed", `{"phone_number_id":"  phone-new  "}`, "phone-new", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var update WhatsAppConfigUpdate
			if err := json.Unmarshal([]byte(tc.payload), &update); err != nil {
				t.Fatalf("unmarshal %s: %v", tc.payload, err)
			}
			merged, err := MergeWhatsAppConfig(ctx, existing, update)
			if tc.wantErr {
				requirePhoneInputError(t, err)
				if merged != (WhatsAppConfig{}) {
					t.Fatalf("expected zero-value config on validation failure, got %+v", merged)
				}
				return
			}
			if err != nil {
				t.Fatalf("MergeWhatsAppConfig(%s) error = %v", tc.payload, err)
			}
			if merged.PhoneNumberID != tc.wantPhone {
				t.Fatalf("PhoneNumberID = %q, want %q", merged.PhoneNumberID, tc.wantPhone)
			}
			assertSecretsPreserved(t, merged)
			if merged.WABAID != "waba-old" || merged.APIVersion != "v21.0" {
				t.Fatalf("omitted nonsecret fields not preserved: waba_id=%q api_version=%q", merged.WABAID, merged.APIVersion)
			}
		})
	}

	// Direct Sometimes values exercise the merge branches without JSON decoding.
	t.Run("direct present null and empty pointers fail required", func(t *testing.T) {
		empty := ""
		for _, field := range []validation.Sometimes[*string]{
			{Present: true, Value: nil},
			{Present: true, Value: &empty},
		} {
			merged, err := MergeWhatsAppConfig(ctx, existing, WhatsAppConfigUpdate{PhoneNumberID: field})
			requirePhoneInputError(t, err)
			if merged != (WhatsAppConfig{}) {
				t.Fatalf("expected zero-value config on validation failure, got %+v", merged)
			}
		}
	})

	t.Run("omitted Sometimes preserves stored phone", func(t *testing.T) {
		merged, err := MergeWhatsAppConfig(ctx, existing, WhatsAppConfigUpdate{
			PhoneNumberID: validation.Sometimes[*string]{Present: false},
		})
		if err != nil {
			t.Fatalf("MergeWhatsAppConfig(omitted) error = %v", err)
		}
		if merged.PhoneNumberID != "phone-old" {
			t.Fatalf("PhoneNumberID = %q, want phone-old preserved", merged.PhoneNumberID)
		}
		assertSecretsPreserved(t, merged)
	})

	t.Run("nonempty phone with empty and null secrets preserves secrets", func(t *testing.T) {
		var update WhatsAppConfigUpdate
		payload := `{"phone_number_id":"phone-new","access_token":"","verify_token":"   ","app_secret":null}`
		if err := json.Unmarshal([]byte(payload), &update); err != nil {
			t.Fatalf("unmarshal %s: %v", payload, err)
		}
		merged, err := MergeWhatsAppConfig(ctx, existing, update)
		if err != nil {
			t.Fatalf("MergeWhatsAppConfig(empty secrets) error = %v", err)
		}
		if merged.PhoneNumberID != "phone-new" {
			t.Fatalf("PhoneNumberID = %q, want phone-new", merged.PhoneNumberID)
		}
		assertSecretsPreserved(t, merged)
	})

	t.Run("secret rotation waba clearing and api version reset unchanged", func(t *testing.T) {
		var update WhatsAppConfigUpdate
		payload := `{"phone_number_id":"phone-new","access_token":"access-rotated","waba_id":"","api_version":""}`
		if err := json.Unmarshal([]byte(payload), &update); err != nil {
			t.Fatalf("unmarshal %s: %v", payload, err)
		}
		merged, err := MergeWhatsAppConfig(ctx, existing, update)
		if err != nil {
			t.Fatalf("MergeWhatsAppConfig(partial rotate) error = %v", err)
		}
		if merged.PhoneNumberID != "phone-new" || merged.AccessToken != "access-rotated" {
			t.Fatalf("unexpected phone/access after rotate: %+v", merged)
		}
		if merged.VerifyToken != "verify-secret" || merged.AppSecret != "app-secret" {
			t.Fatalf("omitted secrets not preserved: %+v", merged)
		}
		if merged.WABAID != "" {
			t.Fatalf("WABAID = %q, want cleared by explicit empty", merged.WABAID)
		}
		if merged.APIVersion != appconfig.DefaultWhatsAppAPIVersion {
			t.Fatalf("APIVersion = %q, want default %q after explicit empty", merged.APIVersion, appconfig.DefaultWhatsAppAPIVersion)
		}

		// Explicit null waba_id also clears (unchanged Present-based behavior).
		var nullWABA WhatsAppConfigUpdate
		if err := json.Unmarshal([]byte(`{"waba_id":null}`), &nullWABA); err != nil {
			t.Fatalf("unmarshal null waba payload: %v", err)
		}
		mergedNull, err := MergeWhatsAppConfig(ctx, existing, nullWABA)
		if err != nil {
			t.Fatalf("MergeWhatsAppConfig(null waba) error = %v", err)
		}
		if mergedNull.WABAID != "" || mergedNull.PhoneNumberID != "phone-old" {
			t.Fatalf("unexpected config after null waba: %+v", mergedNull)
		}
		assertSecretsPreserved(t, mergedNull)
	})

	// Generic Config map path must distinguish omitted vs null vs empty keys.
	t.Run("config map distinguishes omitted null empty and nonempty", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			cfg       Config
			wantPhone string
			wantErr   bool
		}{
			{"omitted key", Config{}, "phone-old", false},
			{"null value", Config{"phone_number_id": nil}, "", true},
			{"empty value", Config{"phone_number_id": ""}, "", true},
			{"nonempty trimmed", Config{"phone_number_id": "  phone-map  "}, "phone-map", false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				update, err := WhatsAppConfigUpdateFromConfig(tc.cfg)
				if err != nil {
					t.Fatalf("WhatsAppConfigUpdateFromConfig error = %v", err)
				}
				merged, err := MergeWhatsAppConfig(ctx, existing, update)
				if tc.wantErr {
					requirePhoneInputError(t, err)
					return
				}
				if err != nil {
					t.Fatalf("MergeWhatsAppConfig(map %v) error = %v", tc.cfg, err)
				}
				if merged.PhoneNumberID != tc.wantPhone {
					t.Fatalf("PhoneNumberID = %q, want %q", merged.PhoneNumberID, tc.wantPhone)
				}
				assertSecretsPreserved(t, merged)
			})
		}
	})
}
