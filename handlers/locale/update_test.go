package locale_test

import (
	"encoding/json/v2"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/hash"
	"go.laravel.com/inertia"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/vite"
	"go.laravel.com/web"

	"app/conversation"
	"app/handlers/locale"
	"app/models"
	"app/tests"
)

type inertiaProbePayload struct {
	Component    string         `json:"component"`
	Props        map[string]any `json:"props"`
	ClearHistory bool           `json:"clearHistory"`
}

func newLocaleTestClient(t *testing.T) *laraveltest.Client {
	t.Helper()

	return tests.New(t, laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
		origWeb := options.Routes.Web
		options.Routes.Web = func(route *routing.Router, cfg *config.Config) {
			if origWeb != nil {
				origWeb(route, cfg)
			}

			route.Any("/locale-direct", locale.Update)
			route.Middleware(auth.Authenticate{}).Group(func(route *routing.Router) {
				route.Post("/locale-authed", locale.Update)
				route.Get("/locale-probe", func(r *web.Request) *web.Response {
					return inertia.Render("Welcome", nil)
				})
			})
		}
	}))
}

func seedLocaleUser(t *testing.T, client *laraveltest.Client, email string, initialLocale *string) models.User {
	t.Helper()

	hashed, err := hash.Make(client.Context(), "valid-password-123")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}

	userID, err := db.SelectOne[int64](client.Context(), `
		INSERT INTO users (name, email, password, locale, created_at, updated_at)
		VALUES (?, ?, ?, ?, NOW(), NOW())
		RETURNING id
	`, "Locale User", email, hashed, initialLocale)
	if err != nil {
		t.Fatalf("insert user %q: %v", email, err)
	}

	return models.User{
		ID:     userID,
		Name:   "Locale User",
		Email:  email,
		Locale: initialLocale,
	}
}

func fetchUserLocale(t *testing.T, client *laraveltest.Client, userID int64) *string {
	t.Helper()

	loc, err := db.SelectOne[*string](client.Context(), "SELECT locale FROM users WHERE id = ?", userID)
	if err != nil {
		t.Fatalf("query user %d locale: %v", userID, err)
	}

	return loc
}

func TestLocaleUpdateHandler(t *testing.T) {
	t.Run("rejects non-POST methods with 405 and requires authentication", func(t *testing.T) {
		client := newLocaleTestClient(t)
		user := seedLocaleUser(t, client, "locale-auth@example.test", nil)

		for _, tc := range []struct {
			name string
			send func()
		}{
			{
				name: http.MethodGet,
				send: func() { client.ActingAs(&user).Get("/locale-direct").AssertStatus(http.StatusMethodNotAllowed) },
			},
			{
				name: http.MethodPut,
				send: func() {
					client.ActingAs(&user).PutJSON("/locale-direct", map[string]any{"locale": "en"}).AssertStatus(http.StatusMethodNotAllowed)
				},
			},
			{
				name: http.MethodPatch,
				send: func() {
					client.ActingAs(&user).PatchJSON("/locale-direct", map[string]any{"locale": "en"}).AssertStatus(http.StatusMethodNotAllowed)
				},
			},
			{
				name: http.MethodDelete,
				send: func() { client.ActingAs(&user).Delete("/locale-direct").AssertStatus(http.StatusMethodNotAllowed) },
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				tc.send()
			})
		}

		client.WithoutRedirects().PostJSON("/locale-direct", map[string]any{"locale": "en"}).
			AssertStatus(http.StatusUnauthorized)
		client.WithoutRedirects().Post("/locale-direct", url.Values{"locale": {"en"}}).
			AssertRedirect("/login")

		if got := fetchUserLocale(t, client, user.ID); got != nil {
			t.Fatalf("unauthenticated/non-POST mutated user locale to %q", *got)
		}
	})

	t.Run("returns sanitized 422 on empty or unsupported locale without mutating DB", func(t *testing.T) {
		client := newLocaleTestClient(t)
		initial := models.LocaleES
		user := seedLocaleUser(t, client, "locale-invalid@example.test", &initial)

		authed := client.WithoutRedirects().ActingAs(&user)

		invalidPayloads := []struct {
			name      string
			payload   map[string]any
			forbidden string
		}{
			{name: "missing field", payload: map[string]any{}},
			{name: "empty string", payload: map[string]any{"locale": ""}},
			{name: "whitespace only", payload: map[string]any{"locale": "   "}},
			{name: "null value", payload: map[string]any{"locale": nil}},
			{name: "unsupported locale", payload: map[string]any{"locale": "fr"}, forbidden: "fr"},
			{name: "unsupported regional tag", payload: map[string]any{"locale": "es-MX"}, forbidden: "es-MX"},
			{name: "xss payload", payload: map[string]any{"locale": "<script>alert(1)</script>"}, forbidden: "<script>"},
			{name: "non-string value", payload: map[string]any{"locale": 123}},
		}

		for _, tc := range invalidPayloads {
			t.Run(tc.name, func(t *testing.T) {
				res := authed.PostJSON("/locale-authed", tc.payload).
					AssertStatus(http.StatusUnprocessableEntity).
					AssertInvalid("locale")

				if tc.forbidden != "" && strings.Contains(res.Body, tc.forbidden) {
					t.Fatalf("422 response echoed raw input %q: %s", tc.forbidden, res.Body)
				}
				if strings.Contains(res.Body, "SQL") || strings.Contains(res.Body, "users_locale_check") {
					t.Fatalf("422 response leaked internal detail: %s", res.Body)
				}
			})
		}

		got := fetchUserLocale(t, client, user.ID)
		if got == nil || *got != models.LocaleES {
			t.Fatalf("user locale after invalid requests = %v, want %q", got, models.LocaleES)
		}
	})

	t.Run("persists normalized locale for authenticated user only without tenant context and returns 200 JSON", func(t *testing.T) {
		client := newLocaleTestClient(t)
		es := models.LocaleES
		user := seedLocaleUser(t, client, "locale-json@example.test", nil)
		otherUser := seedLocaleUser(t, client, "locale-other@example.test", &es)
		dispatched := eventtest.New(client)

		travelAt := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
		client.TravelTo(travelAt)

		// User has zero tenant memberships and no active_tenant_id in session.
		authed := client.WithoutRedirects().ActingAs(&user)

		res := authed.PostJSON("/locale-authed", map[string]any{"locale": " EN "}).
			AssertOK()

		var body map[string]string
		if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
			t.Fatalf("unmarshal JSON response: %v", err)
		}
		if body["locale"] != models.LocaleEN {
			t.Fatalf("response locale = %q, want %q", body["locale"], models.LocaleEN)
		}

		if got := fetchUserLocale(t, client, user.ID); got == nil || *got != models.LocaleEN {
			t.Fatalf("user locale = %v, want %q", got, models.LocaleEN)
		}
		updatedAt, err := db.SelectOne[time.Time](client.Context(), "SELECT updated_at FROM users WHERE id = ?", user.ID)
		if err != nil {
			t.Fatalf("query user updated_at: %v", err)
		}
		if !updatedAt.UTC().Equal(travelAt) {
			t.Fatalf("user updated_at = %v, want %v", updatedAt.UTC(), travelAt)
		}
		if otherGot := fetchUserLocale(t, client, otherUser.ID); otherGot == nil || *otherGot != models.LocaleES {
			t.Fatalf("otherUser locale mutated to %v, want %q", otherGot, models.LocaleES)
		}

		// Also accepts form-encoded body with XHR/Accept JSON header.
		formRes := authed.
			WithHeader("Accept", "application/json").
			WithHeader("X-Requested-With", "XMLHttpRequest").
			Post("/locale-authed", url.Values{"locale": {" Es "}}).
			AssertOK()

		var formBody map[string]string
		if err := json.Unmarshal([]byte(formRes.Body), &formBody); err != nil {
			t.Fatalf("unmarshal form JSON response: %v", err)
		}
		if formBody["locale"] != models.LocaleES {
			t.Fatalf("form response locale = %q, want %q", formBody["locale"], models.LocaleES)
		}

		// X-Inertia combined with ExpectsJSON returns 200 JSON rather than 303 redirect.
		jsonInertiaRes := authed.
			WithHeader("X-Inertia", "true").
			PostJSON("/locale-authed", map[string]any{"locale": "en"}).
			AssertOK()
		var jsonInertiaBody map[string]string
		if err := json.Unmarshal([]byte(jsonInertiaRes.Body), &jsonInertiaBody); err != nil {
			t.Fatalf("unmarshal X-Inertia JSON response: %v", err)
		}
		if jsonInertiaBody["locale"] != models.LocaleEN {
			t.Fatalf("X-Inertia JSON locale = %q, want %q", jsonInertiaBody["locale"], models.LocaleEN)
		}

		if got := fetchUserLocale(t, client, user.ID); got == nil || *got != models.LocaleEN {
			t.Fatalf("user locale after form/JSON updates = %v, want %q", got, models.LocaleEN)
		}
		dispatched.AssertNotDispatched[conversation.ConversationCreated]()
		dispatched.AssertNotDispatched[conversation.ConversationUpdated]()
	})

	t.Run("returns 303 SeeOther redirect back with inertia.ClearHistory for Inertia requests", func(t *testing.T) {
		client := newLocaleTestClient(t)
		user := seedLocaleUser(t, client, "locale-inertia@example.test", nil)

		tenantID, err := db.SelectOne[int64](client.Context(), `
			INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
			VALUES (gen_random_uuid(), 'Locale Tenant', 'locale-tenant', '#0f172a', '#38bdf8', TRUE, NOW(), NOW())
			RETURNING id
		`)
		if err != nil {
			t.Fatalf("insert tenant: %v", err)
		}
		if _, err := db.Exec(client.Context(), `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
			VALUES (?, ?, 'admin', 'online', NOW(), NOW())
		`, tenantID, user.ID); err != nil {
			t.Fatalf("insert tenant_user: %v", err)
		}

		version, err := vite.From(client.Context()).ManifestHash()
		if err != nil {
			t.Fatalf("read vite manifest hash: %v", err)
		}

		// Sign in through /login so subsequent requests load users.locale from PostgreSQL via auth.Session.
		authed := client.WithoutRedirects()
		authed.Post("/login", url.Values{
			"email":    {user.Email},
			"password": {"valid-password-123"},
		}).AssertRedirect("/dashboard")

		res := authed.
			WithHeader("X-Inertia", "true").
			WithHeader("X-Inertia-Version", version).
			WithHeader("X-Requested-With", "XMLHttpRequest").
			WithHeader("Accept", "text/html, application/xhtml+xml").
			WithHeader("Referer", "/locale-probe").
			Post("/locale-authed", url.Values{"locale": {"en"}})

		res.AssertStatus(http.StatusSeeOther)
		res.AssertRedirect("/locale-probe")

		if got := fetchUserLocale(t, client, user.ID); got == nil || *got != models.LocaleEN {
			t.Fatalf("user locale after Inertia update = %v, want %q", got, models.LocaleEN)
		}

		probeRes := authed.
			WithHeader("X-Inertia", "true").
			WithHeader("X-Inertia-Version", version).
			Get("/locale-probe").
			AssertOK().
			AssertHeader("X-Inertia", "true")

		var payload inertiaProbePayload
		if err := json.Unmarshal([]byte(probeRes.Body), &payload); err != nil {
			t.Fatalf("unmarshal probe payload: %v", err)
		}
		if !payload.ClearHistory {
			t.Fatal("expected clearHistory=true on next Inertia response after locale change")
		}
		if got, _ := payload.Props["locale"].(string); got != models.LocaleEN {
			t.Fatalf("probe props.locale = %#v, want %q", payload.Props["locale"], models.LocaleEN)
		}
	})
}
