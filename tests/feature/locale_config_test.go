package feature_test

import (
	"context"
	"encoding/json/v2"
	"slices"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/inertia"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	appconfig "app/config"
	"app/inbox"
	"app/middleware"
	"app/models"
	"app/services"
	"app/tests"
)

func TestLocaleConfigWiredInBootstrapAndOverridableInTests(t *testing.T) {
	defaultClient := tests.New(t)
	defaultLocale := appconfig.LocaleFrom(defaultClient.Context())
	if defaultLocale == nil {
		t.Fatal("LocaleFrom returned nil on default client")
	}
	if defaultLocale.Default != models.LocaleES {
		t.Fatalf("default Locale.Default = %q, want %q", defaultLocale.Default, models.LocaleES)
	}

	enClient := tests.New(t, laraveltest.Env(map[string]string{
		"APP_LOCALE": " EN ",
	}))
	enLocale := appconfig.LocaleFrom(enClient.Context())
	if enLocale == nil || enLocale.Default != models.LocaleEN {
		t.Fatalf("overridden Locale.Default = %v, want %q", enLocale, models.LocaleEN)
	}

	invalidClient := tests.New(t, laraveltest.Env(map[string]string{
		"APP_LOCALE": "fr",
	}))
	invalidLocale := appconfig.LocaleFrom(invalidClient.Context())
	if invalidLocale == nil || invalidLocale.Default != models.LocaleES {
		t.Fatalf("invalid APP_LOCALE fallback = %v, want %q", invalidLocale, models.LocaleES)
	}
}

func TestSharedLocalePropsForGuestWelcomeAndLoginRoutes(t *testing.T) {
	cases := []struct {
		name       string
		env        map[string]string
		acceptLang string
		wantLocale string
	}{
		{
			name:       "default APP_LOCALE falls back to es ignoring Accept-Language",
			env:        nil,
			acceptLang: "en-US,en;q=0.9",
			wantLocale: models.LocaleES,
		},
		{
			name:       "APP_LOCALE en resolves en on guest pages",
			env:        map[string]string{"APP_LOCALE": "en"},
			acceptLang: "es-MX,es;q=0.9",
			wantLocale: models.LocaleEN,
		},
		{
			name:       "unsupported APP_LOCALE falls back to es",
			env:        map[string]string{"APP_LOCALE": "pt"},
			acceptLang: "en",
			wantLocale: models.LocaleES,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var opts []laraveltest.Option
			if tc.env != nil {
				opts = append(opts, laraveltest.Env(tc.env))
			}
			client := tests.New(t, opts...)

			for _, route := range []struct {
				path      string
				component string
			}{
				{path: "/", component: "Welcome"},
				{path: "/login", component: "Auth/Login"},
			} {
				res := client.WithHeader("X-Inertia", "true").
					WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
					WithHeader("Accept-Language", tc.acceptLang).
					Get(route.path).
					AssertOK().
					AssertHeader("X-Inertia", "true").
					AssertJSONPath("component", route.component)

				var payload dashboardInertiaPayload
				if err := json.Unmarshal([]byte(res.Body), &payload); err != nil {
					t.Fatalf("unmarshal %s payload: %v", route.path, err)
				}

				if got, _ := payload.Props["locale"].(string); got != tc.wantLocale {
					t.Fatalf("%s props.locale = %#v, want %q", route.path, payload.Props["locale"], tc.wantLocale)
				}
				assertSupportedLocalesProp(t, payload.Props["supported_locales"])
			}
		})
	}
}

func TestSharedLocalePropsResolveUserPreferenceOverAppLocaleWithoutTenantReads(t *testing.T) {
	strPtr := func(s string) *string { return &s }

	cases := []struct {
		name       string
		appLocale  string
		userLocale *string
		wantLocale string
	}{
		{
			name:       "user nil falls back to APP_LOCALE en",
			appLocale:  "en",
			userLocale: nil,
			wantLocale: models.LocaleEN,
		},
		{
			name:       "user es overrides APP_LOCALE en",
			appLocale:  "en",
			userLocale: strPtr("es"),
			wantLocale: models.LocaleES,
		},
		{
			name:       "user en overrides APP_LOCALE es",
			appLocale:  "es",
			userLocale: strPtr("en"),
			wantLocale: models.LocaleEN,
		},
		{
			name:       "user nil with unsupported APP_LOCALE falls back to es",
			appLocale:  "fr",
			userLocale: nil,
			wantLocale: models.LocaleES,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := tests.New(t,
				laraveltest.Env(map[string]string{"APP_LOCALE": tc.appLocale}),
				laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
					origWeb := options.Routes.Web
					options.Routes.Web = func(route *routing.Router, cfg *config.Config) {
						if origWeb != nil {
							origWeb(route, cfg)
						}
						route.Get("/probe-shared-locale", func(r *web.Request) *web.Response {
							return inertia.Render("Welcome", nil)
						})
					}
				}),
			)

			hashed, err := hash.Make(client.Context(), "valid-password-123")
			if err != nil {
				t.Fatalf("hash password: %v", err)
			}

			userID, err := db.SelectOne[int64](client.Context(), `
				INSERT INTO users (name, email, password, locale, created_at, updated_at)
				VALUES (?, ?, ?, ?, NOW(), NOW())
				RETURNING id
			`, "Locale User", "locale-user@example.test", hashed, tc.userLocale)
			if err != nil {
				t.Fatalf("insert user: %v", err)
			}

			user := models.User{
				ID:     userID,
				Name:   "Locale User",
				Email:  "locale-user@example.test",
				Locale: tc.userLocale,
			}

			// User has no tenant memberships and no active tenant in session; shared props must still resolve.
			res := client.WithHeader("X-Inertia", "true").
				WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
				ActingAs(&user).
				Get("/probe-shared-locale").
				AssertOK().
				AssertHeader("X-Inertia", "true")

			var payload dashboardInertiaPayload
			if err := json.Unmarshal([]byte(res.Body), &payload); err != nil {
				t.Fatalf("unmarshal payload: %v", err)
			}

			if got, _ := payload.Props["locale"].(string); got != tc.wantLocale {
				t.Fatalf("props.locale = %#v, want %q", payload.Props["locale"], tc.wantLocale)
			}
			assertSupportedLocalesProp(t, payload.Props["supported_locales"])
		})
	}
}

func assertSupportedLocalesProp(t *testing.T, raw any) {
	t.Helper()

	items, ok := raw.([]any)
	if !ok {
		t.Fatalf("supported_locales = %T (%#v), want []any", raw, raw)
	}

	got := make([]string, 0, len(items))
	for _, item := range items {
		s, ok := item.(string)
		if !ok {
			t.Fatalf("supported_locales item = %T (%#v), want string", item, item)
		}
		got = append(got, s)
	}

	want := []string{models.LocaleES, models.LocaleEN}
	if !slices.Equal(got, want) {
		t.Fatalf("supported_locales = %v, want %v", got, want)
	}
}

func TestDashboardAndInboxesResolveThreeLevelLocaleUnderTenantRLS(t *testing.T) {
	strPtr := func(s string) *string { return &s }

	cases := []struct {
		name         string
		appLocale    string
		tenantLocale string
		userLocale   *string
		wantLocale   string
	}{
		{
			name:         "tenant default en overrides APP_LOCALE es when user locale is NULL",
			appLocale:    models.LocaleES,
			tenantLocale: models.LocaleEN,
			userLocale:   nil,
			wantLocale:   models.LocaleEN,
		},
		{
			name:         "tenant default es overrides APP_LOCALE en when user locale is NULL",
			appLocale:    models.LocaleEN,
			tenantLocale: models.LocaleES,
			userLocale:   nil,
			wantLocale:   models.LocaleES,
		},
		{
			name:         "user locale es overrides tenant default en",
			appLocale:    models.LocaleEN,
			tenantLocale: models.LocaleEN,
			userLocale:   strPtr(models.LocaleES),
			wantLocale:   models.LocaleES,
		},
		{
			name:         "user locale en overrides tenant default es",
			appLocale:    models.LocaleES,
			tenantLocale: models.LocaleES,
			userLocale:   strPtr(models.LocaleEN),
			wantLocale:   models.LocaleEN,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := tests.New(t, laraveltest.Env(map[string]string{
				"APP_LOCALE": tc.appLocale,
			}))
			ctx := client.Context()

			hashed, err := hash.Make(ctx, "valid-password-123")
			if err != nil {
				t.Fatalf("hash password: %v", err)
			}

			userID, err := db.SelectOne[int64](ctx, `
				INSERT INTO users (name, email, password, locale, created_at, updated_at)
				VALUES (?, ?, ?, ?, NOW(), NOW())
				RETURNING id
			`, "Tenant Locale User", "tenant-locale@example.test", hashed, tc.userLocale)
			if err != nil {
				t.Fatalf("insert user: %v", err)
			}
			user := models.User{
				ID:     userID,
				Name:   "Tenant Locale User",
				Email:  "tenant-locale@example.test",
				Locale: tc.userLocale,
			}

			tenant := seedDashboardTenant(t, ctx, "Locale Org", "locale-org", "#0f172a", "#38bdf8", nil, true)
			if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
				t.Fatalf("relax tenants force rls: %v", err)
			}
			if _, err := db.Exec(ctx, "UPDATE tenants SET default_locale = ? WHERE id = ?", tc.tenantLocale, tenant.ID); err != nil {
				t.Fatalf("update tenant default_locale: %v", err)
			}
			if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
				t.Fatalf("restore tenants force rls: %v", err)
			}

			seedDashboardMembership(t, ctx, tenant.ID, user.ID, "admin", "online", nil)

			for _, stmt := range []string{
				"GRANT SELECT ON users, tenants, tenant_users, inboxes TO krm_app",
				"SET LOCAL ROLE krm_app",
			} {
				if _, err := db.Exec(ctx, stmt); err != nil {
					t.Fatalf("execute (%s): %v", stmt, err)
				}
			}

			for _, route := range []struct {
				path      string
				component string
			}{
				{path: "/dashboard", component: "Dashboard"},
				{path: "/inboxes", component: "Inboxes/Index"},
			} {
				res := client.WithHeader("X-Inertia", "true").
					WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
					ActingAs(&user).
					WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID}).
					Get(route.path).
					AssertOK().
					AssertHeader("X-Inertia", "true").
					AssertJSONPath("component", route.component)

				var payload dashboardInertiaPayload
				if err := json.Unmarshal([]byte(res.Body), &payload); err != nil {
					t.Fatalf("unmarshal %s payload: %v", route.path, err)
				}

				if got, _ := payload.Props["locale"].(string); got != tc.wantLocale {
					t.Fatalf("%s props.locale = %#v, want %q", route.path, payload.Props["locale"], tc.wantLocale)
				}
				assertSupportedLocalesProp(t, payload.Props["supported_locales"])

				activeTenantMap, ok := payload.Props["active_tenant"].(map[string]any)
				if !ok {
					t.Fatalf("%s active_tenant = %T, want map[string]any", route.path, payload.Props["active_tenant"])
				}
				if got, _ := activeTenantMap["default_locale"].(string); got != tc.tenantLocale {
					t.Fatalf("%s active_tenant.default_locale = %#v, want %q", route.path, activeTenantMap["default_locale"], tc.tenantLocale)
				}

				tenantsSlice, ok := payload.Props["tenants"].([]any)
				if !ok || len(tenantsSlice) != 1 {
					t.Fatalf("%s tenants = %#v, want slice of len 1", route.path, payload.Props["tenants"])
				}
				firstTenant, _ := tenantsSlice[0].(map[string]any)
				if got, _ := firstTenant["default_locale"].(string); got != tc.tenantLocale {
					t.Fatalf("%s tenants[0].default_locale = %#v, want %q", route.path, firstTenant["default_locale"], tc.tenantLocale)
				}
			}
		})
	}
}

func TestConversationsResolveThreeLevelLocaleUnderTenantRLS(t *testing.T) {
	strPtr := func(s string) *string { return &s }

	cases := []struct {
		name         string
		appLocale    string
		tenantLocale string
		userLocale   *string
		wantLocale   string
	}{
		{
			name:         "tenant default en overrides APP_LOCALE es when user locale is NULL",
			appLocale:    models.LocaleES,
			tenantLocale: models.LocaleEN,
			userLocale:   nil,
			wantLocale:   models.LocaleEN,
		},
		{
			name:         "tenant default es overrides APP_LOCALE en when user locale is NULL",
			appLocale:    models.LocaleEN,
			tenantLocale: models.LocaleES,
			userLocale:   nil,
			wantLocale:   models.LocaleES,
		},
		{
			name:         "user locale es overrides tenant default en",
			appLocale:    models.LocaleEN,
			tenantLocale: models.LocaleEN,
			userLocale:   strPtr(models.LocaleES),
			wantLocale:   models.LocaleES,
		},
		{
			name:         "user locale en overrides tenant default es",
			appLocale:    models.LocaleES,
			tenantLocale: models.LocaleES,
			userLocale:   strPtr(models.LocaleEN),
			wantLocale:   models.LocaleEN,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := tests.New(t, laraveltest.Env(map[string]string{
				"APP_KEY":    crypt.GenerateKey(crypt.AES256CBC),
				"APP_LOCALE": tc.appLocale,
			}))
			ctx := client.Context()

			hashed, err := hash.Make(ctx, "valid-password-123")
			if err != nil {
				t.Fatalf("hash password: %v", err)
			}

			userID, err := db.SelectOne[int64](ctx, `
				INSERT INTO users (name, email, password, locale, created_at, updated_at)
				VALUES (?, ?, ?, ?, NOW(), NOW())
				RETURNING id
			`, "Conversations Locale User", "conv-locale@example.test", hashed, tc.userLocale)
			if err != nil {
				t.Fatalf("insert user: %v", err)
			}
			user := models.User{
				ID:     userID,
				Name:   "Conversations Locale User",
				Email:  "conv-locale@example.test",
				Locale: tc.userLocale,
			}

			tenant := seedDashboardTenant(t, ctx, "Conversations Locale Org", "conv-locale-org", "#0f172a", "#38bdf8", nil, true)
			if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
				t.Fatalf("relax tenants force rls: %v", err)
			}
			if _, err := db.Exec(ctx, "UPDATE tenants SET default_locale = ? WHERE id = ?", tc.tenantLocale, tenant.ID); err != nil {
				t.Fatalf("update tenant default_locale: %v", err)
			}
			if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
				t.Fatalf("restore tenants force rls: %v", err)
			}

			seedDashboardMembership(t, ctx, tenant.ID, user.ID, "admin", "online", nil)

			var convUUID string
			var tenantCtx services.TenantContext
			if err := tenantCtx.WithTenantTx(ctx, tenant.ID, user.ID, func(txCtx context.Context) error {
				inb := models.Inbox{
					TenantID: tenant.ID,
					UUID:     "00000000-0000-4000-8000-000000008101",
					Name:     "Locale Inbox",
					Channel:  models.InboxChannelLivechat,
					Category: "support",
				}
				if _, err := inbox.Create(txCtx, &inb, inbox.Config{"widget_key": "locale-secret"}); err != nil {
					return err
				}

				contact := models.Contact{
					TenantID: tenant.ID,
					UUID:     "00000000-0000-4000-8000-000000008201",
					Name:     "Locale Contact",
				}
				if err := model.Create(txCtx, &contact); err != nil {
					return err
				}

				conv := models.Conversation{
					TenantID:  tenant.ID,
					UUID:      "00000000-0000-4000-8000-000000008301",
					InboxID:   inb.ID,
					ContactID: contact.ID,
					Status:    models.ConversationStatusOpen,
				}
				if err := model.Create(txCtx, &conv); err != nil {
					return err
				}
				convUUID = conv.UUID

				return nil
			}); err != nil {
				t.Fatalf("seed conversation fixture: %v", err)
			}

			grantConversationRuntimePrivileges(t, ctx)
			if _, err := db.Exec(ctx, "GRANT SELECT ON ai_turn_logs, attachments TO krm_app"); err != nil {
				t.Fatalf("grant select on ai_turn_logs and attachments: %v", err)
			}

			for _, route := range []struct {
				path         string
				wantSelected bool
			}{
				{path: "/conversations", wantSelected: false},
				{path: "/conversations/" + convUUID, wantSelected: true},
			} {
				res := client.WithHeader("X-Inertia", "true").
					WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
					ActingAs(&user).
					WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID}).
					Get(route.path).
					AssertOK().
					AssertHeader("X-Inertia", "true").
					AssertJSONPath("component", "Conversations/Index")

				var payload conversationsInertiaPayload
				if err := json.Unmarshal([]byte(res.Body), &payload); err != nil {
					t.Fatalf("unmarshal %s payload: %v", route.path, err)
				}

				if got, _ := payload.Props["locale"].(string); got != tc.wantLocale {
					t.Fatalf("%s props.locale = %#v, want %q", route.path, payload.Props["locale"], tc.wantLocale)
				}
				assertSupportedLocalesProp(t, payload.Props["supported_locales"])

				activeTenantMap, ok := payload.Props["active_tenant"].(map[string]any)
				if !ok {
					t.Fatalf("%s active_tenant = %T, want map[string]any", route.path, payload.Props["active_tenant"])
				}
				if got, _ := activeTenantMap["default_locale"].(string); got != tc.tenantLocale {
					t.Fatalf("%s active_tenant.default_locale = %#v, want %q", route.path, activeTenantMap["default_locale"], tc.tenantLocale)
				}

				tenantsSlice, ok := payload.Props["tenants"].([]any)
				if !ok || len(tenantsSlice) != 1 {
					t.Fatalf("%s tenants = %#v, want slice of len 1", route.path, payload.Props["tenants"])
				}
				firstTenant, _ := tenantsSlice[0].(map[string]any)
				if got, _ := firstTenant["default_locale"].(string); got != tc.tenantLocale {
					t.Fatalf("%s tenants[0].default_locale = %#v, want %q", route.path, firstTenant["default_locale"], tc.tenantLocale)
				}

				if _, hasConversations := payload.Props["conversations"]; !hasConversations {
					t.Fatalf("%s missing conversations prop", route.path)
				}
				if route.wantSelected {
					selected, ok := payload.Props["selected_conversation"].(map[string]any)
					if !ok || selected["uuid"] != convUUID {
						t.Fatalf("%s selected_conversation = %#v, want uuid %q", route.path, payload.Props["selected_conversation"], convUUID)
					}
				} else if payload.Props["selected_conversation"] != nil {
					t.Fatalf("%s selected_conversation = %#v, want nil", route.path, payload.Props["selected_conversation"])
				}
			}
		})
	}
}
