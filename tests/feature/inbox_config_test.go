package feature_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/inbox"
	"app/middleware"
	"app/models"
	"app/services"
	"app/tests"
)

type inboxConfigPatchInput struct {
	Name   string             `json:"name"`
	Config inbox.ConfigUpdate `json:"config"`
}

func TestInboxConfigPersistenceAndOneTimeFlashWithPostgreSQL(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)

	var createdInboxID int64
	var createdPlaintext string
	var rotatedPlaintext string
	var beforeUpdateEncryptedConfig string

	client := tests.New(t,
		laraveltest.Env(map[string]string{
			"APP_KEY": appKey,
		}),
		laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
			origWeb := options.Routes.Web
			options.Routes.Web = func(route *routing.Router, cfg *config.Config) {
				if origWeb != nil {
					origWeb(route, cfg)
				}

				route.Middleware(auth.Authenticate{}, middleware.TenantContextTx{}).Group(func(route *routing.Router) {
					route.Post("/test-inboxes", func(r *web.Request) *web.Response {
						user := models.CurrentUser(r)
						tenantID, _ := r.Session().Value[int64](middleware.ActiveTenantSessionKey)

						target := models.Inbox{
							TenantID: tenantID,
							UUID:     "00000000-0000-4000-8000-000000000101",
							Name:     "Support Inbox",
							Channel:  inbox.ChannelEmail,
						}
						secret, err := inbox.Create(r, &target, inbox.Config{
							"smtp_host": "smtp.acme.test",
							"smtp_pass": "super-secret-smtp-password",
						})
						if err != nil {
							return web.Fail(err)
						}

						createdInboxID = target.ID
						createdPlaintext = secret
						beforeUpdateEncryptedConfig = target.EncryptedConfig
						_ = user

						return web.Redirect("/dashboard")
					})

					route.Patch("/test-inboxes/{id}/config", func(r *web.Request) *web.Response {
						form, err := r.Bind[inboxConfigPatchInput]()
						if err != nil {
							return web.Fail(err)
						}

						target, err := model.Find[models.Inbox](r, createdInboxID)
						if err != nil {
							return web.Fail(err)
						}

						if err := inbox.UpdateConfig(r, &target, form.Config); err != nil {
							return web.Fail(err)
						}
						if form.Name != "" {
							if err := model.Update(r, &target, db.Values{"name": form.Name}); err != nil {
								return web.Fail(err)
							}
						}

						return web.Redirect("/dashboard")
					})

					route.Post("/test-inboxes/{id}/rotate-secret", func(r *web.Request) *web.Response {
						target, err := model.Find[models.Inbox](r, createdInboxID)
						if err != nil {
							return web.Fail(err)
						}

						secret, err := inbox.RotateWebhookSecret(r, &target)
						if err != nil {
							return web.Fail(err)
						}
						rotatedPlaintext = secret

						return web.Redirect("/dashboard")
					})
				})
			}
		}),
	)

	ctx := client.Context()
	tenantID := insertInboxTestTenant(t, ctx, "inbox-config-e2e")
	hashed, err := hash.Make(ctx, "valid-password-123")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	userID, err := db.SelectOne[int64](ctx, `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES ('Inbox Config User', 'inbox-config@example.test', ?, NOW(), NOW())
		RETURNING id
	`, hashed)
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenantID)); err != nil {
			return err
		}
		_, err := db.Exec(txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
			VALUES (?, ?, 'admin', 'online', NOW(), NOW())
		`, tenantID, userID)
		return err
	}); err != nil {
		t.Fatalf("seed membership: %v", err)
	}

	user := models.User{ID: userID, Name: "Inbox Config User", Email: "inbox-config@example.test"}
	authed := client.WithoutRedirects().
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenantID})

	// 1. Create persists only encrypted forms and reveals secret in one-time flash.
	authed.Post("/test-inboxes", nil).AssertRedirect("/dashboard")
	if createdInboxID == 0 || createdPlaintext == "" {
		t.Fatalf("expected persisted inbox ID and generated secret, got id=%d secret=%q", createdInboxID, createdPlaintext)
	}

	authed.Get("/dashboard").
		AssertStatus(http.StatusOK).
		AssertFlash(inbox.RevealedWebhookSecretFlashKey, createdPlaintext)

	// One-time flash disappears on next page load.
	authed.Get("/dashboard").
		AssertStatus(http.StatusOK).
		AssertFlashMissing(inbox.RevealedWebhookSecretFlashKey)

	// Verify DB row stores only encrypted forms (no plaintext).
	var tc services.TenantContext
	if err := tc.WithTenantTx(ctx, tenantID, userID, func(txCtx context.Context) error {
		row, err := model.Find[models.Inbox](txCtx, createdInboxID)
		if err != nil {
			return err
		}
		if strings.Contains(row.EncryptedConfig, "super-secret-smtp-password") {
			return fmt.Errorf("encrypted_config leaked plaintext")
		}
		if row.WebhookSecret == createdPlaintext || strings.Contains(row.WebhookSecret, createdPlaintext) {
			return fmt.Errorf("webhook_secret leaked plaintext")
		}
		gotCfg, err := inbox.DecryptConfig(txCtx, row.EncryptedConfig)
		if err != nil || gotCfg["smtp_pass"] != "super-secret-smtp-password" {
			return fmt.Errorf("DecryptConfig = %+v, err = %v", gotCfg, err)
		}
		gotSec, err := inbox.DecryptWebhookSecret(txCtx, row.WebhookSecret)
		if err != nil || gotSec != createdPlaintext {
			return fmt.Errorf("DecryptWebhookSecret = %q, err = %v", gotSec, err)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify persisted ciphertext: %v", err)
	}

	// 2. PATCH with omitted config preserves existing encrypted_config and never flashes secret.
	authed.PatchJSON(fmt.Sprintf("/test-inboxes/%d/config", createdInboxID), map[string]any{
		"name": "Renamed Support Inbox",
	}).AssertRedirect("/dashboard")

	authed.Get("/dashboard").
		AssertStatus(http.StatusOK).
		AssertFlashMissing(inbox.RevealedWebhookSecretFlashKey)

	if err := tc.WithTenantTx(ctx, tenantID, userID, func(txCtx context.Context) error {
		row, err := model.Find[models.Inbox](txCtx, createdInboxID)
		if err != nil {
			return err
		}
		if row.Name != "Renamed Support Inbox" {
			return fmt.Errorf("expected name updated, got %q", row.Name)
		}
		if row.EncryptedConfig != beforeUpdateEncryptedConfig {
			return fmt.Errorf("omitted config update overwrote encrypted_config")
		}
		return nil
	}); err != nil {
		t.Fatalf("verify omitted config preserved: %v", err)
	}

	// 3. PATCH with supplied config replaces encrypted_config and preserves webhook_secret.
	authed.PatchJSON(fmt.Sprintf("/test-inboxes/%d/config", createdInboxID), map[string]any{
		"config": map[string]any{"smtp_host": "smtp.rotated.test"},
	}).AssertRedirect("/dashboard")

	authed.Get("/dashboard").
		AssertStatus(http.StatusOK).
		AssertFlashMissing(inbox.RevealedWebhookSecretFlashKey)

	if err := tc.WithTenantTx(ctx, tenantID, userID, func(txCtx context.Context) error {
		row, err := model.Find[models.Inbox](txCtx, createdInboxID)
		if err != nil {
			return err
		}
		if row.EncryptedConfig == beforeUpdateEncryptedConfig {
			return fmt.Errorf("supplied config update did not replace encrypted_config")
		}
		gotCfg, err := inbox.DecryptConfig(txCtx, row.EncryptedConfig)
		if err != nil || gotCfg["smtp_host"] != "smtp.rotated.test" {
			return fmt.Errorf("DecryptConfig after update = %+v, err = %v", gotCfg, err)
		}
		if _, exists := gotCfg["smtp_pass"]; exists {
			return fmt.Errorf("expected replaced config not to retain old keys: %+v", gotCfg)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify supplied config updated: %v", err)
	}

	// 4. Rotate webhook secret persists only new ciphertext and reveals plaintext once via flash.
	authed.Post(fmt.Sprintf("/test-inboxes/%d/rotate-secret", createdInboxID), nil).AssertRedirect("/dashboard")
	if rotatedPlaintext == "" || rotatedPlaintext == createdPlaintext {
		t.Fatalf("expected distinct rotated plaintext secret, got %q", rotatedPlaintext)
	}

	authed.Get("/dashboard").
		AssertStatus(http.StatusOK).
		AssertFlash(inbox.RevealedWebhookSecretFlashKey, rotatedPlaintext)

	authed.Get("/dashboard").
		AssertStatus(http.StatusOK).
		AssertFlashMissing(inbox.RevealedWebhookSecretFlashKey)

	if err := tc.WithTenantTx(ctx, tenantID, userID, func(txCtx context.Context) error {
		row, err := model.Find[models.Inbox](txCtx, createdInboxID)
		if err != nil {
			return err
		}
		gotSec, err := inbox.DecryptWebhookSecret(txCtx, row.WebhookSecret)
		if err != nil || gotSec != rotatedPlaintext {
			return fmt.Errorf("DecryptWebhookSecret after rotation = %q, err = %v; want %q", gotSec, err, rotatedPlaintext)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify rotated secret persisted encrypted: %v", err)
	}
}
