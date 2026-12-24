package feature_test

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/inbox"
	"app/middleware"
	"app/models"
	"app/services"
	"app/tests"
)

type inboxesInertiaPayload struct {
	Component string         `json:"component"`
	Props     map[string]any `json:"props"`
}

func newInboxesTestClient(t *testing.T) *laraveltest.Client {
	t.Helper()

	return tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY": crypt.GenerateKey(crypt.AES256CBC),
	}))
}

func grantInboxRuntimePrivileges(t *testing.T, ctx context.Context) {
	t.Helper()

	for _, stmt := range []string{
		"GRANT USAGE ON SCHEMA public TO krm_app",
		"GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO krm_app",
		"GRANT SELECT ON users, tenants, tenant_users TO krm_app",
		"GRANT SELECT, INSERT, UPDATE ON inboxes TO krm_app",
		"SET LOCAL ROLE krm_app",
	} {
		if _, err := db.Exec(ctx, stmt); err != nil {
			t.Fatalf("execute (%s): %v", stmt, err)
		}
	}
}

func TestInboxesRoutesRequireAuthTenantAndCSRF(t *testing.T) {
	client := newInboxesTestClient(t)

	client.WithoutRedirects().Get("/inboxes").AssertRedirect("/login")
	client.WithoutRedirects().Post("/inboxes", nil).AssertRedirect("/login")

	user := seedDashboardUser(t, client, "No Tenant Inbox User", "no-tenant-inbox@example.test")
	client.WithoutRedirects().ActingAs(&user).Get("/inboxes").AssertRedirect("/login")
	client.WithoutRedirects().ActingAs(&user).Post("/inboxes", nil).AssertRedirect("/login")

	client.WithHeader("Sec-Fetch-Site", "cross-site").
		Post("/inboxes", nil).
		AssertStatus(http.StatusForbidden)

	ctx := client.Context()
	otherUser := seedDashboardUser(t, client, "Other Tenant User", "other-tenant-inbox@example.test")
	inactiveTenant := seedDashboardTenant(t, ctx, "Inactive", "inactive-inbox-t", "#111111", "#222222", nil, false)
	otherTenant := seedDashboardTenant(t, ctx, "Other", "other-inbox-t", "#333333", "#444444", nil, true)
	seedDashboardMembership(t, ctx, inactiveTenant.ID, user.ID, "admin", "online", nil)
	seedDashboardMembership(t, ctx, otherTenant.ID, otherUser.ID, "admin", "online", nil)

	for _, forbiddenTenantID := range []int64{inactiveTenant.ID, otherTenant.ID} {
		client.WithoutRedirects().
			ActingAs(&user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: forbiddenTenantID}).
			Get("/inboxes").
			AssertRedirect("/login")

		client.WithoutRedirects().
			ActingAs(&user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: forbiddenTenantID}).
			PostJSON("/inboxes", map[string]any{"name": "Blocked", "channel": "whatsapp"}).
			AssertRedirect("/login")
	}
}

func TestInboxesStoreCreatesEncryptedInboxAndFlashesSecretOnceWith303(t *testing.T) {
	client := newInboxesTestClient(t)
	ctx := client.Context()

	user := seedDashboardUser(t, client, "Admin Alice", "inboxes-admin@example.test")
	tenant := seedDashboardTenant(t, ctx, "KOIOSOFT", "koiosoft-inbox", "#0f172a", "#38bdf8", nil, true)
	seedDashboardMembership(t, ctx, tenant.ID, user.ID, "admin", "online", nil)

	grantInboxRuntimePrivileges(t, ctx)

	authed := client.WithoutRedirects().
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})

	res := authed.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
		PostJSON("/inboxes", map[string]any{
			"name":               "  Support Email  ",
			"channel":            "email",
			"from_address":       "  Support+Desk@Example.COM  ",
			"from_name_template": "{{agent.name}} | Support",
			"reply_to_address":   "  Reply@Example.ORG ",
			"config": map[string]any{
				"smtp_host": "smtp.example.test",
				"smtp_pass": "super-secret-smtp-password",
			},
		})
	res.AssertStatus(http.StatusSeeOther)
	if loc := res.Header.Get("Location"); !strings.HasSuffix(loc, "/inboxes") {
		t.Fatalf("expected 303 Location ending in /inboxes, got %q", loc)
	}

	// Next Inertia GET /inboxes receives revealed_webhook_secret in one-time flash and NOT in props.
	firstList := authed.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
		Get("/inboxes").
		AssertOK().
		AssertJSONPath("component", "Inboxes/Index")

	revealedSecret := firstList.Flash[string](inbox.RevealedWebhookSecretFlashKey)
	if revealedSecret == "" {
		t.Fatal("expected revealed_webhook_secret flash on first GET /inboxes after POST /inboxes")
	}
	if strings.Contains(firstList.Body, `"props":{`) && strings.Contains(firstList.Body, revealedSecret) {
		var payload inboxesInertiaPayload
		if err := json.Unmarshal([]byte(firstList.Body), &payload); err == nil {
			propsRaw, _ := json.Marshal(payload.Props)
			if strings.Contains(string(propsRaw), revealedSecret) {
				t.Fatalf("plaintext secret leaked into persisted Inertia props: %s", propsRaw)
			}
		}
	}

	// Subsequent GET /inboxes no longer contains the one-time flash.
	authed.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
		Get("/inboxes").
		AssertOK().
		AssertFlashMissing(inbox.RevealedWebhookSecretFlashKey)

	// Verify DB row stores encrypted config and encrypted webhook secret under tenant RLS.
	var tc services.TenantContext
	if err := tc.WithTenantTx(ctx, tenant.ID, user.ID, func(txCtx context.Context) error {
		rows, err := model.Query[models.Inbox]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(rows) != 1 {
			return fmt.Errorf("expected 1 inbox row, got %d", len(rows))
		}
		row := rows[0]
		if row.UUID == "" {
			return fmt.Errorf("expected generated inbox uuid")
		}
		if row.Name != "Support Email" {
			return fmt.Errorf("expected trimmed name 'Support Email', got %q", row.Name)
		}
		if row.Category != models.InboxCategoryGeneral {
			return fmt.Errorf("expected default category %q, got %q", models.InboxCategoryGeneral, row.Category)
		}
		if !row.IsActive {
			return fmt.Errorf("expected is_active=true by default")
		}
		if row.FromAddress == nil || *row.FromAddress != "support+desk@example.com" {
			return fmt.Errorf("expected normalized from_address, got %v", row.FromAddress)
		}
		if row.FromNameTemplate == nil || *row.FromNameTemplate != "{{agent.name}} | Support" {
			return fmt.Errorf("expected preserved from_name_template, got %v", row.FromNameTemplate)
		}
		if row.ReplyToAddress == nil || *row.ReplyToAddress != "reply@example.org" {
			return fmt.Errorf("expected normalized reply_to_address, got %v", row.ReplyToAddress)
		}
		if strings.Contains(row.EncryptedConfig, "super-secret-smtp-password") {
			return fmt.Errorf("encrypted_config leaked plaintext")
		}
		if row.WebhookSecret == revealedSecret || strings.Contains(row.WebhookSecret, revealedSecret) {
			return fmt.Errorf("webhook_secret leaked plaintext")
		}
		cfg, err := inbox.DecryptConfig(txCtx, row.EncryptedConfig)
		if err != nil || cfg["smtp_pass"] != "super-secret-smtp-password" {
			return fmt.Errorf("DecryptConfig = %+v, err = %v", cfg, err)
		}
		sec, err := inbox.DecryptWebhookSecret(txCtx, row.WebhookSecret)
		if err != nil || sec != revealedSecret {
			return fmt.Errorf("DecryptWebhookSecret = %q, err = %v; want %q", sec, err, revealedSecret)
		}

		return nil
	}); err != nil {
		t.Fatalf("verify persisted inbox: %v", err)
	}

	// Non-email channel with omitted config and category succeeds with 303.
	authed.PostJSON("/inboxes", map[string]any{
		"name":    "WhatsApp Main",
		"channel": "whatsapp",
	}).AssertStatus(http.StatusSeeOther)

	// Email channel with blank optional addresses normalizes to null and succeeds with 303.
	authed.PostJSON("/inboxes", map[string]any{
		"name":             "Blank Optional Email",
		"channel":          "email",
		"from_address":     "   ",
		"reply_to_address": "",
	}).AssertStatus(http.StatusSeeOther)
}

func TestInboxesStoreReturns422ForInvalidChannelOrEmail(t *testing.T) {
	client := newInboxesTestClient(t)
	ctx := client.Context()

	user := seedDashboardUser(t, client, "Validator User", "inboxes-val@example.test")
	tenant := seedDashboardTenant(t, ctx, "Acme", "acme-val", "#111111", "#222222", nil, true)
	seedDashboardMembership(t, ctx, tenant.ID, user.ID, "admin", "online", nil)

	grantInboxRuntimePrivileges(t, ctx)

	authed := client.WithoutRedirects().
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})

	cases := []struct {
		name      string
		payload   map[string]any
		wantField string
	}{
		{
			name: "missing name",
			payload: map[string]any{
				"channel": "email",
			},
			wantField: "name",
		},
		{
			name: "unsupported channel",
			payload: map[string]any{
				"name":    "SMS Inbox",
				"channel": "sms",
			},
			wantField: "channel",
		},
		{
			name: "invalid from_address on email channel",
			payload: map[string]any{
				"name":         "Bad From",
				"channel":      "email",
				"from_address": "not-an-email",
			},
			wantField: "from_address",
		},
		{
			name: "display name in from_address on email channel",
			payload: map[string]any{
				"name":         "Display From",
				"channel":      "email",
				"from_address": "Support <support@example.com>",
			},
			wantField: "from_address",
		},
		{
			name: "invalid reply_to_address on email channel",
			payload: map[string]any{
				"name":             "Bad Reply",
				"channel":          "email",
				"from_address":     "valid@example.com",
				"reply_to_address": "bad@",
			},
			wantField: "reply_to_address",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			authed.PostJSON("/inboxes", tc.payload).
				AssertStatus(http.StatusUnprocessableEntity).
				AssertInvalid(tc.wantField)
		})
	}

	// Ensure no rows were created on validation failures.
	var tc services.TenantContext
	if err := tc.WithTenantTx(ctx, tenant.ID, user.ID, func(txCtx context.Context) error {
		rows, err := model.Query[models.Inbox]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(rows) != 0 {
			return fmt.Errorf("expected 0 rows after 422 failures, got %d", len(rows))
		}
		return nil
	}); err != nil {
		t.Fatalf("verify zero rows created: %v", err)
	}
}

func TestInboxesIndexListsOnlyActiveTenantNonDeletedInboxesWithoutSecrets(t *testing.T) {
	client := newInboxesTestClient(t)
	ctx := client.Context()

	user := seedDashboardUser(t, client, "List User", "inboxes-list@example.test")
	otherUser := seedDashboardUser(t, client, "Other User", "inboxes-other@example.test")

	tenant1 := seedDashboardTenant(t, ctx, "Tenant One", "t1-inboxes", "#0f172a", "#38bdf8", nil, true)
	tenant2 := seedDashboardTenant(t, ctx, "Tenant Two", "t2-inboxes", "#111111", "#222222", nil, true)
	seedDashboardMembership(t, ctx, tenant1.ID, user.ID, "admin", "online", nil)
	seedDashboardMembership(t, ctx, tenant2.ID, otherUser.ID, "admin", "online", nil)

	var (
		activeUUID   string
		inactiveUUID string
	)
	var tc services.TenantContext
	if err := tc.WithTenantTx(ctx, tenant1.ID, user.ID, func(txCtx context.Context) error {
		inactive := models.Inbox{
			TenantID: tenant1.ID,
			UUID:     "00000000-0000-4000-8000-000000000010",
			Name:     "Paused WhatsApp",
			Channel:  inbox.ChannelWhatsApp,
			Category: "support",
		}
		if _, err := inbox.Create(txCtx, &inactive, inbox.Config{"token": "wa-secret-token"}); err != nil {
			return err
		}
		if err := model.Update(txCtx, &inactive, db.Values{"is_active": false}); err != nil {
			return err
		}
		inactiveUUID = inactive.UUID

		active := models.Inbox{
			TenantID: tenant1.ID,
			UUID:     "00000000-0000-4000-8000-000000000011",
			Name:     "Active Email",
			Channel:  inbox.ChannelEmail,
			Category: models.InboxCategoryGeneral,
		}
		if _, err := inbox.Create(txCtx, &active, inbox.Config{"smtp_pass": "secret-smtp-pass"}); err != nil {
			return err
		}
		activeUUID = active.UUID

		deleted := models.Inbox{
			TenantID: tenant1.ID,
			UUID:     "00000000-0000-4000-8000-000000000012",
			Name:     "Deleted Meta",
			Channel:  inbox.ChannelMeta,
		}
		if _, err := inbox.Create(txCtx, &deleted, inbox.Config{"app_secret": "meta-secret"}); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "UPDATE inboxes SET deleted_at = NOW() WHERE id = ?", deleted.ID); err != nil {
			return err
		}

		return nil
	}); err != nil {
		t.Fatalf("seed tenant1 inboxes: %v", err)
	}

	if err := tc.WithTenantTx(ctx, tenant2.ID, otherUser.ID, func(txCtx context.Context) error {
		other := models.Inbox{
			TenantID: tenant2.ID,
			UUID:     "00000000-0000-4000-8000-000000000020",
			Name:     "Tenant Two Inbox",
			Channel:  inbox.ChannelLivechat,
		}
		_, err := inbox.Create(txCtx, &other, inbox.Config{"widget_secret": "t2-secret"})
		return err
	}); err != nil {
		t.Fatalf("seed tenant2 inbox: %v", err)
	}

	grantInboxRuntimePrivileges(t, ctx)

	authed := client.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant1.ID})

	res := authed.Get("/inboxes").
		AssertOK().
		AssertHeader("X-Inertia", "true").
		AssertJSONPath("component", "Inboxes/Index")

	for _, leaked := range []string{"wa-secret-token", "secret-smtp-pass", "meta-secret", "t2-secret", "Tenant Two Inbox", "Deleted Meta"} {
		if strings.Contains(res.Body, leaked) {
			t.Fatalf("response leaked forbidden value %q: %s", leaked, res.Body)
		}
	}

	var payload inboxesInertiaPayload
	if err := json.Unmarshal([]byte(res.Body), &payload); err != nil {
		t.Fatalf("unmarshal Inertia payload: %v", err)
	}

	items, ok := payload.Props["inboxes"].([]any)
	if !ok {
		t.Fatalf("expected inboxes array prop, got %T", payload.Props["inboxes"])
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 non-deleted inboxes for tenant1, got %d (%#v)", len(items), items)
	}

	first, _ := items[0].(map[string]any)
	second, _ := items[1].(map[string]any)

	if first["uuid"] != activeUUID || first["is_active"] != true || first["has_secret"] != true {
		t.Fatalf("unexpected first inbox item (expected active first): %#v", first)
	}
	if wantURL := fmt.Sprintf("/webhooks/email/%s/%s", tenant1.UUID, activeUUID); first["webhook_url"] != wantURL {
		t.Fatalf("first webhook_url = %#v, want %q", first["webhook_url"], wantURL)
	}
	if second["uuid"] != inactiveUUID || second["is_active"] != false || second["has_secret"] != true {
		t.Fatalf("unexpected second inbox item (expected inactive second): %#v", second)
	}
	if wantURL := fmt.Sprintf("/webhooks/whatsapp/%s/%s", tenant1.UUID, inactiveUUID); second["webhook_url"] != wantURL {
		t.Fatalf("second webhook_url = %#v, want %q", second["webhook_url"], wantURL)
	}

	for _, item := range []map[string]any{first, second} {
		for _, forbidden := range []string{"id", "tenant_id", "encrypted_config", "webhook_secret"} {
			if _, exists := item[forbidden]; exists {
				t.Fatalf("forbidden field %q exposed in inbox item: %#v", forbidden, item)
			}
		}
	}

	// Optional ?active=true and ?active=false query filters narrow non-deleted listing.
	activeOnly := authed.Get("/inboxes?active=true").AssertOK()
	var activePayload inboxesInertiaPayload
	if err := json.Unmarshal([]byte(activeOnly.Body), &activePayload); err != nil {
		t.Fatalf("unmarshal activeOnly payload: %v", err)
	}
	activeItems, _ := activePayload.Props["inboxes"].([]any)
	if len(activeItems) != 1 || activeItems[0].(map[string]any)["uuid"] != activeUUID {
		t.Fatalf("expected only active inbox with ?active=true, got %#v", activeItems)
	}

	inactiveOnly := authed.Get("/inboxes?active=false").AssertOK()
	var inactivePayload inboxesInertiaPayload
	if err := json.Unmarshal([]byte(inactiveOnly.Body), &inactivePayload); err != nil {
		t.Fatalf("unmarshal inactiveOnly payload: %v", err)
	}
	inactiveItems, _ := inactivePayload.Props["inboxes"].([]any)
	if len(inactiveItems) != 1 || inactiveItems[0].(map[string]any)["uuid"] != inactiveUUID {
		t.Fatalf("expected only inactive inbox with ?active=false, got %#v", inactiveItems)
	}
}

func TestInboxesMutationRoutesRequireAuthTenantAndCSRF(t *testing.T) {
	client := newInboxesTestClient(t)
	targetUUID := "00000000-0000-4000-8000-000000000101"

	// Unauthenticated browser requests redirect to /login; JSON requests return 401.
	client.WithoutRedirects().PutJSON("/inboxes/"+targetUUID, map[string]any{"name": "X"}).AssertStatus(http.StatusUnauthorized)
	client.WithoutRedirects().Post("/inboxes/"+targetUUID+"/toggle", nil).AssertRedirect("/login")
	client.WithoutRedirects().Delete("/inboxes/" + targetUUID).AssertRedirect("/login")
	client.WithoutRedirects().Post("/inboxes/"+targetUUID+"/rotate-secret", nil).AssertRedirect("/login")

	// Missing active_tenant_id redirects to /login.
	user := seedDashboardUser(t, client, "No Tenant Mutate", "no-tenant-mutate@example.test")
	client.WithoutRedirects().ActingAs(&user).PutJSON("/inboxes/"+targetUUID, map[string]any{"name": "X"}).AssertRedirect("/login")
	client.WithoutRedirects().ActingAs(&user).Post("/inboxes/"+targetUUID+"/toggle", nil).AssertRedirect("/login")
	client.WithoutRedirects().ActingAs(&user).Delete("/inboxes/" + targetUUID).AssertRedirect("/login")
	client.WithoutRedirects().ActingAs(&user).Post("/inboxes/"+targetUUID+"/rotate-secret", nil).AssertRedirect("/login")

	// Cross-site requests are blocked by CSRF protection.
	client.WithHeader("Sec-Fetch-Site", "cross-site").PutJSON("/inboxes/"+targetUUID, map[string]any{"name": "X"}).AssertStatus(http.StatusForbidden)
	client.WithHeader("Sec-Fetch-Site", "cross-site").Post("/inboxes/"+targetUUID+"/toggle", nil).AssertStatus(http.StatusForbidden)
	client.WithHeader("Sec-Fetch-Site", "cross-site").Delete("/inboxes/" + targetUUID).AssertStatus(http.StatusForbidden)
	client.WithHeader("Sec-Fetch-Site", "cross-site").Post("/inboxes/"+targetUUID+"/rotate-secret", nil).AssertStatus(http.StatusForbidden)

	// Inactive or non-member active_tenant_id redirects to /login.
	ctx := client.Context()
	otherUser := seedDashboardUser(t, client, "Other Mutate User", "other-mutate@example.test")
	inactiveTenant := seedDashboardTenant(t, ctx, "Inactive Mutate", "inactive-mutate", "#111111", "#222222", nil, false)
	otherTenant := seedDashboardTenant(t, ctx, "Other Mutate", "other-mutate", "#333333", "#444444", nil, true)
	seedDashboardMembership(t, ctx, inactiveTenant.ID, user.ID, "admin", "online", nil)
	seedDashboardMembership(t, ctx, otherTenant.ID, otherUser.ID, "admin", "online", nil)

	for _, forbiddenTenantID := range []int64{inactiveTenant.ID, otherTenant.ID} {
		sessionClient := client.WithoutRedirects().
			ActingAs(&user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: forbiddenTenantID})

		sessionClient.PutJSON("/inboxes/"+targetUUID, map[string]any{"name": "X"}).AssertRedirect("/login")
		sessionClient.Post("/inboxes/"+targetUUID+"/toggle", nil).AssertRedirect("/login")
		sessionClient.Delete("/inboxes/" + targetUUID).AssertRedirect("/login")
		sessionClient.Post("/inboxes/"+targetUUID+"/rotate-secret", nil).AssertRedirect("/login")
	}
}

func TestInboxesUpdateMetadataConfigAndEmailValidation(t *testing.T) {
	client := newInboxesTestClient(t)
	ctx := client.Context()

	user := seedDashboardUser(t, client, "Updater", "inboxes-update@example.test")
	otherUser := seedDashboardUser(t, client, "Foreign", "inboxes-foreign@example.test")
	tenant := seedDashboardTenant(t, ctx, "Tenant Update", "t-update", "#0f172a", "#38bdf8", nil, true)
	otherTenant := seedDashboardTenant(t, ctx, "Foreign Tenant", "t-foreign", "#111111", "#222222", nil, true)
	seedDashboardMembership(t, ctx, tenant.ID, user.ID, "admin", "online", nil)
	seedDashboardMembership(t, ctx, otherTenant.ID, otherUser.ID, "admin", "online", nil)

	var (
		emailInbox    models.Inbox
		waInbox       models.Inbox
		foreignInbox  models.Inbox
		initialCfgEnc string
		initialSecEnc string
		tc            services.TenantContext
	)
	if err := tc.WithTenantTx(ctx, tenant.ID, user.ID, func(txCtx context.Context) error {
		emailInbox = models.Inbox{
			TenantID: tenant.ID,
			UUID:     "00000000-0000-4000-8000-000000000201",
			Name:     "Original Email",
			Channel:  inbox.ChannelEmail,
			Category: models.InboxCategoryGeneral,
		}
		if _, err := inbox.Create(txCtx, &emailInbox, inbox.Config{
			"smtp_host": "smtp.original.test",
			"smtp_pass": "original-secret",
		}); err != nil {
			return err
		}
		initialCfgEnc = emailInbox.EncryptedConfig
		initialSecEnc = emailInbox.WebhookSecret

		placeholder := "wa-not-an-email"
		waInbox = models.Inbox{
			TenantID:    tenant.ID,
			UUID:        "00000000-0000-4000-8000-000000000202",
			Name:        "Original WhatsApp",
			Channel:     inbox.ChannelWhatsApp,
			Category:    "support",
			FromAddress: &placeholder,
		}
		_, err := inbox.Create(txCtx, &waInbox, inbox.Config{"token": "wa-token"})
		return err
	}); err != nil {
		t.Fatalf("seed tenant inboxes: %v", err)
	}

	if err := tc.WithTenantTx(ctx, otherTenant.ID, otherUser.ID, func(txCtx context.Context) error {
		foreignInbox = models.Inbox{
			TenantID: otherTenant.ID,
			UUID:     "00000000-0000-4000-8000-000000000299",
			Name:     "Foreign Inbox",
			Channel:  inbox.ChannelLivechat,
		}
		_, err := inbox.Create(txCtx, &foreignInbox, inbox.Config{"secret": "foreign-secret"})
		return err
	}); err != nil {
		t.Fatalf("seed foreign inbox: %v", err)
	}

	grantInboxRuntimePrivileges(t, ctx)

	authed := client.WithoutRedirects().
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})

	// 1. Metadata & email fields update without "config" preserves encrypted_config and webhook_secret verbatim.
	res := authed.PutJSON("/inboxes/"+emailInbox.UUID, map[string]any{
		"name":               "  Updated Email Support  ",
		"category":           "billing",
		"from_address":       "  Billing+Team@Example.COM ",
		"from_name_template": "{{agent.name}} | Billing",
		"reply_to_address":   "  Replies@Example.ORG ",
	})
	res.AssertStatus(http.StatusSeeOther)
	if loc := res.Header.Get("Location"); !strings.HasSuffix(loc, "/inboxes") {
		t.Fatalf("expected 303 Location ending in /inboxes, got %q", loc)
	}

	if err := tc.WithTenantTx(ctx, tenant.ID, user.ID, func(txCtx context.Context) error {
		got, err := model.Query[models.Inbox]().WhereEq("uuid", emailInbox.UUID).First(txCtx)
		if err != nil {
			return err
		}
		if got.Name != "Updated Email Support" || got.Category != "billing" {
			return fmt.Errorf("unexpected metadata: name=%q category=%q", got.Name, got.Category)
		}
		if got.FromAddress == nil || *got.FromAddress != "billing+team@example.com" {
			return fmt.Errorf("unexpected from_address: %v", got.FromAddress)
		}
		if got.FromNameTemplate == nil || *got.FromNameTemplate != "{{agent.name}} | Billing" {
			return fmt.Errorf("unexpected from_name_template: %v", got.FromNameTemplate)
		}
		if got.ReplyToAddress == nil || *got.ReplyToAddress != "replies@example.org" {
			return fmt.Errorf("unexpected reply_to_address: %v", got.ReplyToAddress)
		}
		if got.EncryptedConfig != initialCfgEnc {
			return fmt.Errorf("encrypted_config changed when config was omitted")
		}
		if got.WebhookSecret != initialSecEnc {
			return fmt.Errorf("webhook_secret unexpectedly mutated on PUT update")
		}
		return nil
	}); err != nil {
		t.Fatalf("verify metadata-only update: %v", err)
	}

	// 2. Supplying "config" replaces encrypted_config and explicit null clears nullable email fields.
	authed.PutJSON("/inboxes/"+emailInbox.UUID, map[string]any{
		"reply_to_address": nil,
		"config": map[string]any{
			"smtp_host": "smtp.rotated.test",
		},
	}).AssertStatus(http.StatusSeeOther)

	if err := tc.WithTenantTx(ctx, tenant.ID, user.ID, func(txCtx context.Context) error {
		got, err := model.Query[models.Inbox]().WhereEq("uuid", emailInbox.UUID).First(txCtx)
		if err != nil {
			return err
		}
		if got.ReplyToAddress != nil {
			return fmt.Errorf("expected reply_to_address to be cleared to nil, got %v", *got.ReplyToAddress)
		}
		if got.EncryptedConfig == initialCfgEnc {
			return fmt.Errorf("expected encrypted_config to change when config supplied")
		}
		cfg, err := inbox.DecryptConfig(txCtx, got.EncryptedConfig)
		if err != nil {
			return err
		}
		if cfg["smtp_host"] != "smtp.rotated.test" {
			return fmt.Errorf("unexpected decrypted smtp_host: %+v", cfg)
		}
		if _, hasOldKey := cfg["smtp_pass"]; hasOldKey {
			return fmt.Errorf("expected old config key smtp_pass to be replaced, got %+v", cfg)
		}
		if got.WebhookSecret != initialSecEnc {
			return fmt.Errorf("webhook_secret unexpectedly mutated on config update")
		}
		return nil
	}); err != nil {
		t.Fatalf("verify config update: %v", err)
	}

	// 3. Invalid channel or email inputs return 422 without mutating DB state.
	authed.PutJSON("/inboxes/"+emailInbox.UUID, map[string]any{
		"channel": "sms",
	}).AssertStatus(http.StatusUnprocessableEntity).AssertInvalid("channel")

	authed.PutJSON("/inboxes/"+emailInbox.UUID, map[string]any{
		"from_address": "not-an-email",
	}).AssertStatus(http.StatusUnprocessableEntity).AssertInvalid("from_address")

	authed.PutJSON("/inboxes/"+emailInbox.UUID, map[string]any{
		"channel":          "email",
		"reply_to_address": "bad@",
	}).AssertStatus(http.StatusUnprocessableEntity).AssertInvalid("reply_to_address")

	authed.PutJSON("/inboxes/"+emailInbox.UUID, map[string]any{
		"name": "   ",
	}).AssertStatus(http.StatusUnprocessableEntity).AssertInvalid("name")

	// Non-email channel skips email format validation unless switching to email channel.
	authed.PutJSON("/inboxes/"+waInbox.UUID, map[string]any{
		"name":         "Renamed WhatsApp",
		"from_address": "still-not-an-email",
	}).AssertStatus(http.StatusSeeOther)

	authed.PutJSON("/inboxes/"+waInbox.UUID, map[string]any{
		"channel": "email",
	}).AssertStatus(http.StatusUnprocessableEntity).AssertInvalid("from_address")

	// 4. Missing, malformed, and foreign-tenant UUIDs return 404.
	authed.PutJSON("/inboxes/not-a-uuid", map[string]any{"name": "X"}).AssertStatus(http.StatusNotFound)
	authed.PutJSON("/inboxes/00000000-0000-4000-8000-000000000999", map[string]any{"name": "X"}).AssertStatus(http.StatusNotFound)
	authed.PutJSON("/inboxes/"+foreignInbox.UUID, map[string]any{"name": "Hijack"}).AssertStatus(http.StatusNotFound)
}

func TestInboxesToggleSoftDeleteAndRotateSecret(t *testing.T) {
	client := newInboxesTestClient(t)
	ctx := client.Context()

	user := seedDashboardUser(t, client, "Actor", "inboxes-actor@example.test")
	otherUser := seedDashboardUser(t, client, "Foreign Actor", "inboxes-foreign-actor@example.test")
	tenant := seedDashboardTenant(t, ctx, "Tenant Actions", "t-actions", "#0f172a", "#38bdf8", nil, true)
	otherTenant := seedDashboardTenant(t, ctx, "Foreign Actions", "t-foreign-actions", "#111111", "#222222", nil, true)
	seedDashboardMembership(t, ctx, tenant.ID, user.ID, "admin", "online", nil)
	seedDashboardMembership(t, ctx, otherTenant.ID, otherUser.ID, "admin", "online", nil)

	var (
		targetInbox    models.Inbox
		foreignInbox   models.Inbox
		conversationID int64
		initialSec     string
		initialSecEnc  string
		initialCfgEnc  string
		tc             services.TenantContext
	)
	if err := tc.WithTenantTx(ctx, tenant.ID, user.ID, func(txCtx context.Context) error {
		targetInbox = models.Inbox{
			TenantID: tenant.ID,
			UUID:     "00000000-0000-4000-8000-000000000301",
			Name:     "Lifecycle Inbox",
			Channel:  inbox.ChannelLivechat,
		}
		sec, err := inbox.Create(txCtx, &targetInbox, inbox.Config{"widget_key": "keep-me"})
		if err != nil {
			return err
		}
		initialSec = sec
		initialSecEnc = targetInbox.WebhookSecret
		initialCfgEnc = targetInbox.EncryptedConfig

		contact := models.Contact{
			TenantID: tenant.ID,
			UUID:     "00000000-0000-4000-8000-000000000310",
			Name:     "Customer History",
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return err
		}
		conv := models.Conversation{
			TenantID:  tenant.ID,
			UUID:      "00000000-0000-4000-8000-000000000311",
			InboxID:   targetInbox.ID,
			ContactID: contact.ID,
		}
		if err := model.Create(txCtx, &conv); err != nil {
			return err
		}
		conversationID = conv.ID

		return nil
	}); err != nil {
		t.Fatalf("seed target inbox and conversation: %v", err)
	}

	if err := tc.WithTenantTx(ctx, otherTenant.ID, otherUser.ID, func(txCtx context.Context) error {
		foreignInbox = models.Inbox{
			TenantID: otherTenant.ID,
			UUID:     "00000000-0000-4000-8000-000000000399",
			Name:     "Foreign Lifecycle",
			Channel:  inbox.ChannelMeta,
		}
		_, err := inbox.Create(txCtx, &foreignInbox, inbox.Config{"app": "other"})
		return err
	}); err != nil {
		t.Fatalf("seed foreign inbox: %v", err)
	}

	if _, err := db.Exec(ctx, "GRANT SELECT ON conversations TO krm_app"); err != nil {
		t.Fatalf("grant select on conversations to krm_app: %v", err)
	}
	grantInboxRuntimePrivileges(t, ctx)

	authed := client.WithoutRedirects().
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})

	// 1. Toggle is_active true -> false -> true with 303 redirect.
	toggleRes := authed.Post("/inboxes/"+targetInbox.UUID+"/toggle", nil)
	toggleRes.AssertStatus(http.StatusSeeOther)
	if loc := toggleRes.Header.Get("Location"); !strings.HasSuffix(loc, "/inboxes") {
		t.Fatalf("expected 303 Location ending in /inboxes, got %q", loc)
	}
	if err := tc.WithTenantTx(ctx, tenant.ID, user.ID, func(txCtx context.Context) error {
		got, err := model.Query[models.Inbox]().WhereEq("uuid", targetInbox.UUID).First(txCtx)
		if err != nil {
			return err
		}
		if got.IsActive {
			return fmt.Errorf("expected is_active=false after first toggle")
		}
		return nil
	}); err != nil {
		t.Fatalf("verify first toggle: %v", err)
	}

	authed.Post("/inboxes/"+targetInbox.UUID+"/toggle", nil).AssertStatus(http.StatusSeeOther)
	if err := tc.WithTenantTx(ctx, tenant.ID, user.ID, func(txCtx context.Context) error {
		got, err := model.Query[models.Inbox]().WhereEq("uuid", targetInbox.UUID).First(txCtx)
		if err != nil {
			return err
		}
		if !got.IsActive {
			return fmt.Errorf("expected is_active=true after second toggle")
		}
		return nil
	}); err != nil {
		t.Fatalf("verify second toggle: %v", err)
	}

	// 2. Rotate secret replaces encrypted webhook_secret and flashes revealed_webhook_secret once with 303.
	rotateRes := authed.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
		Post("/inboxes/"+targetInbox.UUID+"/rotate-secret", nil)
	rotateRes.AssertStatus(http.StatusSeeOther)
	if loc := rotateRes.Header.Get("Location"); !strings.HasSuffix(loc, "/inboxes") {
		t.Fatalf("expected 303 Location ending in /inboxes, got %q", loc)
	}

	firstList := authed.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
		Get("/inboxes").
		AssertOK().
		AssertJSONPath("component", "Inboxes/Index")

	rotatedSecret := firstList.Flash[string](inbox.RevealedWebhookSecretFlashKey)
	if rotatedSecret == "" || rotatedSecret == initialSec {
		t.Fatalf("expected new revealed_webhook_secret flash, got %q (initial=%q)", rotatedSecret, initialSec)
	}
	var payload inboxesInertiaPayload
	if err := json.Unmarshal([]byte(firstList.Body), &payload); err == nil {
		propsRaw, _ := json.Marshal(payload.Props)
		if strings.Contains(string(propsRaw), rotatedSecret) {
			t.Fatalf("rotated secret leaked into persisted Inertia props: %s", propsRaw)
		}
	}

	authed.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
		Get("/inboxes").
		AssertOK().
		AssertFlashMissing(inbox.RevealedWebhookSecretFlashKey)

	if err := tc.WithTenantTx(ctx, tenant.ID, user.ID, func(txCtx context.Context) error {
		got, err := model.Query[models.Inbox]().WhereEq("uuid", targetInbox.UUID).First(txCtx)
		if err != nil {
			return err
		}
		if got.WebhookSecret == initialSecEnc || strings.Contains(got.WebhookSecret, rotatedSecret) {
			return fmt.Errorf("webhook_secret not rotated or leaked plaintext")
		}
		if got.EncryptedConfig != initialCfgEnc {
			return fmt.Errorf("rotate-secret unexpectedly modified encrypted_config")
		}
		decrypted, err := inbox.DecryptWebhookSecret(txCtx, got.WebhookSecret)
		if err != nil || decrypted != rotatedSecret {
			return fmt.Errorf("DecryptWebhookSecret = %q, err = %v; want %q", decrypted, err, rotatedSecret)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify rotated secret: %v", err)
	}

	// 3. Missing, malformed, and foreign-tenant UUIDs return 404 for toggle, rotate-secret, and delete.
	for _, badUUID := range []string{"not-a-uuid", "00000000-0000-4000-8000-000000000999", foreignInbox.UUID} {
		authed.Post("/inboxes/"+badUUID+"/toggle", nil).AssertStatus(http.StatusNotFound)
		authed.Post("/inboxes/"+badUUID+"/rotate-secret", nil).AssertStatus(http.StatusNotFound)
		authed.Delete("/inboxes/" + badUUID).AssertStatus(http.StatusNotFound)
	}

	// 4. DELETE /inboxes/{uuid} soft-deletes via deleted_at without removing inbox or conversation history.
	delRes := authed.Delete("/inboxes/" + targetInbox.UUID)
	delRes.AssertStatus(http.StatusSeeOther)
	if loc := delRes.Header.Get("Location"); !strings.HasSuffix(loc, "/inboxes") {
		t.Fatalf("expected 303 Location ending in /inboxes, got %q", loc)
	}

	if err := tc.WithTenantTx(ctx, tenant.ID, user.ID, func(txCtx context.Context) error {
		got, err := model.Query[models.Inbox]().WhereEq("uuid", targetInbox.UUID).First(txCtx)
		if err != nil {
			return fmt.Errorf("soft-deleted inbox row was physically removed: %w", err)
		}
		if got.DeletedAt == nil {
			return fmt.Errorf("expected deleted_at to be set on soft-deleted inbox")
		}

		convCount, err := model.Query[models.Conversation]().WhereEq("id", conversationID).Count(txCtx)
		if err != nil {
			return err
		}
		if convCount != 1 {
			return fmt.Errorf("expected conversation history to remain intact, count=%d", convCount)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify soft delete preserved history: %v", err)
	}

	// Soft-deleted inbox is excluded from index and subsequent mutations return 404.
	afterDeleteList := authed.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
		Get("/inboxes").
		AssertOK()
	if strings.Contains(afterDeleteList.Body, targetInbox.UUID) {
		t.Fatalf("soft-deleted inbox appeared in GET /inboxes: %s", afterDeleteList.Body)
	}

	authed.PutJSON("/inboxes/"+targetInbox.UUID, map[string]any{"name": "Ghost"}).AssertStatus(http.StatusNotFound)
	authed.Post("/inboxes/"+targetInbox.UUID+"/toggle", nil).AssertStatus(http.StatusNotFound)
	authed.Post("/inboxes/"+targetInbox.UUID+"/rotate-secret", nil).AssertStatus(http.StatusNotFound)
	authed.Delete("/inboxes/" + targetInbox.UUID).AssertStatus(http.StatusNotFound)
}
