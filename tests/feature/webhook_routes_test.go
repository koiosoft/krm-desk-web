package feature_test

import (
	"encoding/json/v2"
	"net/http"
	"net/url"
	"slices"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/middleware"
	"app/tests"
)

func TestWebhookRoutesMountedAtRootWithoutAPIPrefixOrWebMiddleware(t *testing.T) {
	client := tests.New(t)

	type listedRoute struct {
		Methods    []string `json:"methods"`
		URI        string   `json:"uri"`
		Middleware []string `json:"middleware"`
	}

	res := client.Command("route:list --json --path=webhooks").AssertSuccessful()
	var routes []listedRoute
	if err := json.Unmarshal([]byte(res.Stdout), &routes); err != nil {
		t.Fatalf("unmarshal route:list output %q: %v", res.Stdout, err)
	}

	const wantURI = "/webhooks/{channel}/{tenant_uuid}/{inbox_uuid}"
	if len(routes) != 2 {
		t.Fatalf("expected 2 webhook routes, got %d: %+v", len(routes), routes)
	}

	var hasGet, hasPost bool
	for _, r := range routes {
		if r.URI != wantURI {
			t.Fatalf("webhook route uri = %q, want %q", r.URI, wantURI)
		}
		if len(r.Middleware) != 0 {
			t.Fatalf("expected stateless webhook route %v %s to have no route/web/auth/tenant middleware, got %v", r.Methods, r.URI, r.Middleware)
		}
		if slices.Contains(r.Methods, http.MethodGet) {
			hasGet = true
		}
		if slices.Contains(r.Methods, http.MethodPost) {
			hasPost = true
		}
	}
	if !hasGet || !hasPost {
		t.Fatalf("expected both GET and POST webhook routes, got %+v", routes)
	}

	webhookPath := "/webhooks/whatsapp/11111111-1111-4111-8111-111111111111/22222222-2222-4222-8222-222222222222"

	// Root GET and POST routes match without auth redirect or session cookie
	// (returning 404 when the tenant/inbox pair does not exist).
	client.WithoutRedirects().
		Get(webhookPath).
		AssertNotFound().
		AssertHeaderMissing("Set-Cookie")

	// Cross-site POST bypasses web CSRF protection and sessions.
	client.WithoutRedirects().
		WithHeader("Sec-Fetch-Site", "cross-site").
		PostJSON(webhookPath, map[string]any{"object": "whatsapp_business_account"}).
		AssertNotFound().
		AssertHeaderMissing("Set-Cookie")

	// /api prefix is excluded.
	client.Get("/api" + webhookPath).AssertNotFound()
	client.PostJSON("/api"+webhookPath, map[string]any{}).AssertNotFound()

	// Unsupported methods on the webhook path return 405 with Allow: GET, HEAD, POST.
	client.Delete(webhookPath).
		AssertStatus(http.StatusMethodNotAllowed).
		AssertHeader("Allow", "GET, HEAD, POST")
}

func TestWebhookRoutesRemainStatelessAndSkipTenantContextTx(t *testing.T) {
	probeClient := tests.New(t, laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
		origBare := options.Routes.Bare
		options.Routes.Bare = func(route *routing.Router, cfg *config.Config) {
			if origBare != nil {
				origBare(route, cfg)
			}
			route.Prefix("/webhooks").JSON().Group(func(route *routing.Router) {
				route.Post("/probe/{channel}/{tenant_uuid}/{inbox_uuid}", func(r *web.Request) *web.Response {
					return web.JSON(map[string]any{
						"has_session": r.HasSession(),
						"auth_id":     auth.ID(r),
						"channel":     r.PathValue("channel"),
						"tenant_uuid": r.PathValue("tenant_uuid"),
						"inbox_uuid":  r.PathValue("inbox_uuid"),
					})
				})
			})
		}
	}))

	ctx := probeClient.Context()
	user := seedDashboardUser(t, probeClient, "Webhook Probe User", "webhook-probe@example.test")
	tenant := seedDashboardTenant(t, ctx, "Webhook Probe Tenant", "webhook-probe-tenant", "#111111", "#222222", nil, true)
	seedDashboardMembership(t, ctx, tenant.ID, user.ID, "agent", "online", nil)

	// Sign in via /login so the client holds a real authenticated session cookie.
	probeClient.WithoutRedirects().
		Post("/login", url.Values{
			"email":    {user.Email},
			"password": {"valid-password-123"},
		}).
		AssertRedirect("/dashboard")

	// Even with a valid browser session cookie, the Bare webhook group skips
	// EncryptCookies, StartSession, auth.Session, CSRF, and TenantContextTx.
	probeClient.WithoutRedirects().
		WithHeader("Sec-Fetch-Site", "cross-site").
		PostJSON("/webhooks/probe/whatsapp/11111111-1111-4111-8111-111111111111/22222222-2222-4222-8222-222222222222", map[string]any{}).
		AssertOK().
		AssertHeaderMissing("Set-Cookie").
		AssertJSON(map[string]any{
			"has_session": false,
			"auth_id":     "",
			"channel":     "whatsapp",
			"tenant_uuid": "11111111-1111-4111-8111-111111111111",
			"inbox_uuid":  "22222222-2222-4222-8222-222222222222",
		})

	// Even with an ActingAs user and invalid active_tenant_id (which causes
	// TenantContextTx on web routes to redirect to /login), the mounted webhook
	// route skips TenantContextTx and returns directly.
	probeClient.WithoutRedirects().
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: int64(-1)}).
		WithHeader("Sec-Fetch-Site", "cross-site").
		PostJSON("/webhooks/whatsapp/11111111-1111-4111-8111-111111111111/22222222-2222-4222-8222-222222222222", map[string]any{}).
		AssertNotFound().
		AssertHeaderMissing("Set-Cookie")
}
