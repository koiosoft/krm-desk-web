package feature_test

import (
	"net/http"
	"net/url"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/urls"
	"go.laravel.com/web"

	"app/middleware"
	"app/tests"
)

func TestWebRoutesNamedResolutionAndMiddlewareWiring(t *testing.T) {
	client := tests.New(t, laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
		origWeb := options.Routes.Web
		options.Routes.Web = func(route *routing.Router, cfg *config.Config) {
			if origWeb != nil {
				origWeb(route, cfg)
			}
			route.Get("/probe-route-names", func(r *web.Request) *web.Response {
				names := []struct {
					key    string
					name   string
					params []any
				}{
					{key: "login", name: "login"},
					{key: "logout", name: "logout"},
					{key: "dashboard", name: "dashboard"},
					{key: "tenant_switch", name: "tenant.switch"},
					{key: "locale_update", name: "locale.update"},
					{key: "conversations_assign", name: "conversations.assign", params: []any{"550e8400-e29b-41d4-a716-446655440000"}},
					{key: "presence_availability", name: "presence.availability"},
				}
				out := make(map[string]string, len(names))
				for _, entry := range names {
					link, err := urls.Route(r, entry.name, entry.params...)
					if err != nil {
						return web.Fail(err)
					}
					out[entry.key] = link
				}

				return web.JSON(out)
			})
		}
	}))

	client.Get("/probe-route-names").
		AssertOK().
		AssertJSONPath("login", "http://example.com/login").
		AssertJSONPath("logout", "http://example.com/logout").
		AssertJSONPath("dashboard", "http://example.com/dashboard").
		AssertJSONPath("tenant_switch", "http://example.com/tenant/switch").
		AssertJSONPath("locale_update", "http://example.com/locale").
		AssertJSONPath("conversations_assign", "http://example.com/conversations/550e8400-e29b-41d4-a716-446655440000/assign").
		AssertJSONPath("presence_availability", "http://example.com/presence/availability")

	// Guest requests to auth-protected routes redirect to /login.
	client.WithoutRedirects().Post("/logout", nil).AssertRedirect("/login")
	client.WithoutRedirects().Get("/dashboard").AssertRedirect("/login")
	client.WithoutRedirects().Post("/tenant/switch", url.Values{
		"tenant_uuid": {"550e8400-e29b-41d4-a716-446655440000"},
	}).AssertRedirect("/login")
	client.WithoutRedirects().Post("/locale", url.Values{
		"locale": {"en"},
	}).AssertRedirect("/login")
	client.WithoutRedirects().Post("/conversations/550e8400-e29b-41d4-a716-446655440000/assign", url.Values{
		"agent_uuid": {"550e8400-e29b-41d4-a716-446655440001"},
	}).AssertRedirect("/login")
	client.WithoutRedirects().Post("/presence/availability", url.Values{
		"availability": {"away"},
	}).AssertRedirect("/login")

	// Non-UUID conversation assignment paths do not match the UUID constraint.
	client.WithoutRedirects().Post("/conversations/not-a-uuid/assign", url.Values{
		"agent_uuid": {"550e8400-e29b-41d4-a716-446655440001"},
	}).AssertStatus(http.StatusNotFound)

	// Cross-site POST mutations enforce native web CSRF protection.
	for _, path := range []string{
		"/login",
		"/logout",
		"/tenant/switch",
		"/locale",
		"/conversations/550e8400-e29b-41d4-a716-446655440000/assign",
		"/presence/availability",
	} {
		client.WithHeader("Sec-Fetch-Site", "cross-site").
			Post(path, nil).
			AssertStatus(http.StatusForbidden)
	}
}

func TestAuthenticatedUserWithDeactivatedActiveTenantCanSwitchOrLogout(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	user := seedDashboardUser(t, client, "Switch Or Logout", "deactivated-active@example.test")
	inactiveTenant := seedDashboardTenant(t, ctx, "Deactivated", "deactivated-t", "#111111", "#222222", nil, false)
	activeTenant := seedDashboardTenant(t, ctx, "Active", "active-t", "#333333", "#444444", nil, true)

	seedDashboardMembership(t, ctx, inactiveTenant.ID, user.ID, "agent", "offline", nil)
	seedDashboardMembership(t, ctx, activeTenant.ID, user.ID, "agent", "online", nil)

	// Authenticated user on guest-only POST /login is redirected to /dashboard.
	client.WithoutRedirects().
		ActingAs(&user).
		Post("/login", url.Values{"email": {user.Email}, "password": {"valid-password-123"}}).
		AssertRedirect("/dashboard")

	// Enforce RLS via least-privilege runtime role.
	if _, err := db.Exec(ctx, "GRANT SELECT ON tenants, tenant_users TO krm_app"); err != nil {
		t.Fatalf("grant select on tenants/tenant_users to krm_app: %v", err)
	}
	if _, err := db.Exec(ctx, "GRANT SELECT, UPDATE ON users TO krm_app"); err != nil {
		t.Fatalf("grant select/update on users to krm_app: %v", err)
	}
	if _, err := db.Exec(ctx, "SET LOCAL ROLE krm_app"); err != nil {
		t.Fatalf("set local role krm_app: %v", err)
	}

	// Switch from a deactivated active_tenant_id succeeds (no TenantContextTx blocking it).
	client.WithoutRedirects().
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: inactiveTenant.ID}).
		Post("/tenant/switch", url.Values{"tenant_uuid": {activeTenant.UUID}}).
		AssertRedirect("/dashboard").
		AssertSessionHas(middleware.ActiveTenantSessionKey, activeTenant.ID)

	// Locale update with a deactivated active_tenant_id succeeds (no TenantContextTx blocking it).
	client.WithoutRedirects().
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: inactiveTenant.ID}).
		PostJSON("/locale", map[string]any{"locale": "en"}).
		AssertOK().
		AssertJSONPath("locale", "en")

	// Tenant-scoped routes with a deactivated active_tenant_id are blocked by TenantContextTx.
	client.WithoutRedirects().
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: inactiveTenant.ID}).
		PostJSON("/conversations/550e8400-e29b-41d4-a716-446655440000/assign", map[string]any{
			"agent_uuid": "550e8400-e29b-41d4-a716-446655440001",
		}).
		AssertRedirect("/login")
	client.WithoutRedirects().
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: inactiveTenant.ID}).
		PostJSON("/presence/availability", map[string]any{"availability": "away"}).
		AssertRedirect("/login")

	// Logout with a deactivated active_tenant_id succeeds (no TenantContextTx blocking it).
	client.WithoutRedirects().
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: inactiveTenant.ID}).
		Post("/logout", nil).
		AssertRedirect("/login")
}
