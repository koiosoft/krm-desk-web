package feature_test

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"strconv"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/urls"
	"go.laravel.com/vite"
	"go.laravel.com/web"

	"app/middleware"
	"app/models"
	"app/tests"
)

type dashboardInertiaPayload struct {
	Component string         `json:"component"`
	Props     map[string]any `json:"props"`
}

type dashboardSeedTenant struct {
	ID            int64
	UUID          string
	Name          string
	Slug          string
	BrandPrimary  string
	BrandAccent   string
	LogoURL       *string
	DefaultLocale string
}

func seedDashboardUser(t *testing.T, client *laraveltest.Client, name, email string) models.User {
	t.Helper()

	hashed, err := hash.Make(client.Context(), "valid-password-123")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}

	userID, err := db.SelectOne[int64](client.Context(), `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES (?, ?, ?, NOW(), NOW())
		RETURNING id
	`, name, email, hashed)
	if err != nil {
		t.Fatalf("insert user %q: %v", email, err)
	}

	return models.User{
		ID:    userID,
		Name:  name,
		Email: email,
	}
}

func seedDashboardTenant(t *testing.T, ctx context.Context, name, slug, primary, accent string, logoURL *string, isActive bool) dashboardSeedTenant {
	t.Helper()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	var out dashboardSeedTenant
	err := db.SelectOneInto(ctx, &out, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, logo_url, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, ?, ?, ?, ?, NOW(), NOW())
		RETURNING id, uuid, name, slug, brand_primary, brand_accent, logo_url, default_locale
	`, name, slug, primary, accent, logoURL, isActive)
	if err != nil {
		t.Fatalf("insert tenant %q: %v", slug, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	return out
}

func seedDashboardMembership(t *testing.T, ctx context.Context, tenantID, userID int64, role, availability string, lastActiveAt *time.Time) {
	t.Helper()

	err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(tenantID, 10)); err != nil {
			return err
		}
		_, err := db.Exec(txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, last_active_at, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, NOW(), NOW())
		`, tenantID, userID, role, availability, lastActiveAt)

		return err
	})
	if err != nil {
		t.Fatalf("insert membership (%d, %d): %v", tenantID, userID, err)
	}
}

func inertiaVersion(t *testing.T, client *laraveltest.Client) string {
	t.Helper()

	version, err := vite.From(client.Context()).ManifestHash()
	if err != nil {
		t.Fatalf("read vite manifest hash: %v", err)
	}

	return version
}

func TestDashboardRouteRequiresAuthenticationAndActiveTenant(t *testing.T) {
	client := tests.New(t)

	client.WithoutRedirects().
		Get("/dashboard").
		AssertRedirect("/login")

	user := seedDashboardUser(t, client, "No Tenant Session", "no-session-tenant@example.test")
	client.WithoutRedirects().
		ActingAs(&user).
		Get("/dashboard").
		AssertRedirect("/login")
}

func TestDashboardRendersExpectedSnakeCaseSharedPropsWithoutLeakingSecrets(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	user := seedDashboardUser(t, client, "Agent Alice", "alice@example.test")
	otherUser := seedDashboardUser(t, client, "Agent Bob", "bob@example.test")

	logo := "https://cdn.example.test/koiosoft.png"
	tenant1 := seedDashboardTenant(t, ctx, "KOIOSOFT", "koiosoft", "#0f172a", "#38bdf8", &logo, true)
	tenant2 := seedDashboardTenant(t, ctx, "Acme Support", "acme", "#1e293b", "#f97316", nil, true)
	inactiveTenant := seedDashboardTenant(t, ctx, "Archived Org", "archived", "#000000", "#ffffff", nil, false)
	otherUsersTenant := seedDashboardTenant(t, ctx, "Bob Workspace", "bob-ws", "#111111", "#222222", nil, true)

	lastActive := time.Date(2026, 12, 22, 18, 30, 0, 0, time.UTC)
	seedDashboardMembership(t, ctx, tenant1.ID, user.ID, "admin", "online", &lastActive)
	seedDashboardMembership(t, ctx, tenant2.ID, user.ID, "agent", "away", nil)
	seedDashboardMembership(t, ctx, inactiveTenant.ID, user.ID, "admin", "offline", nil)
	seedDashboardMembership(t, ctx, otherUsersTenant.ID, otherUser.ID, "admin", "online", nil)

	// Enforce RLS using the least-privilege runtime role.
	if _, err := db.Exec(ctx, "GRANT SELECT ON users, tenants, tenant_users TO krm_app"); err != nil {
		t.Fatalf("grant select to krm_app: %v", err)
	}
	if _, err := db.Exec(ctx, "SET LOCAL ROLE krm_app"); err != nil {
		t.Fatalf("set local role krm_app: %v", err)
	}

	res := client.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
		ActingAs(&user).
		WithSession(map[string]any{
			middleware.ActiveTenantSessionKey: tenant1.ID,
			"status":                          "Workspace switched",
		}).
		GetRoute("dashboard").
		AssertOK().
		AssertHeader("X-Inertia", "true").
		AssertJSONPath("component", "Dashboard")

	var payload dashboardInertiaPayload
	if err := json.Unmarshal([]byte(res.Body), &payload); err != nil {
		t.Fatalf("unmarshal Inertia payload: %v", err)
	}

	// Verify status prop.
	if got, _ := payload.Props["status"].(string); got != "Workspace switched" {
		t.Fatalf("expected status %q, got %#v", "Workspace switched", payload.Props["status"])
	}

	// Verify auth.user only exposes { name, email }.
	authMap, ok := payload.Props["auth"].(map[string]any)
	if !ok {
		t.Fatalf("expected auth object in props, got %T", payload.Props["auth"])
	}
	userMap, ok := authMap["user"].(map[string]any)
	if !ok {
		t.Fatalf("expected auth.user object in props, got %T", authMap["user"])
	}
	if len(userMap) != 2 || userMap["name"] != "Agent Alice" || userMap["email"] != "alice@example.test" {
		t.Fatalf("unexpected auth.user payload: %#v", userMap)
	}
	for _, forbidden := range []string{"id", "password", "password_hash", "remember_token", "tenant_id"} {
		if _, exists := userMap[forbidden]; exists {
			t.Fatalf("forbidden field %q leaked in auth.user: %#v", forbidden, userMap)
		}
	}

	// Verify active_tenant exact shape.
	activeTenantMap, ok := payload.Props["active_tenant"].(map[string]any)
	if !ok {
		t.Fatalf("expected active_tenant object in props, got %T", payload.Props["active_tenant"])
	}
	assertTenantShape(t, activeTenantMap, tenant1)

	// Verify tenants list contains only the two active memberships for user.
	tenantsSlice, ok := payload.Props["tenants"].([]any)
	if !ok {
		t.Fatalf("expected tenants array in props, got %T", payload.Props["tenants"])
	}
	if len(tenantsSlice) != 2 {
		t.Fatalf("expected 2 active tenants, got %d (%#v)", len(tenantsSlice), tenantsSlice)
	}
	firstTenant, _ := tenantsSlice[0].(map[string]any)
	secondTenant, _ := tenantsSlice[1].(map[string]any)
	assertTenantShape(t, firstTenant, tenant1)
	assertTenantShape(t, secondTenant, tenant2)

	// Verify membership exact shape for current tenant.
	membershipMap, ok := payload.Props["membership"].(map[string]any)
	if !ok {
		t.Fatalf("expected membership object in props, got %T", payload.Props["membership"])
	}
	if len(membershipMap) != 3 || membershipMap["role"] != "admin" || membershipMap["availability"] != "online" {
		t.Fatalf("unexpected membership payload: %#v", membershipMap)
	}
	gotLastActive, _ := membershipMap["last_active_at"].(string)
	parsedLastActive, err := time.Parse(time.RFC3339, gotLastActive)
	if err != nil || !parsedLastActive.Equal(lastActive) {
		t.Fatalf("expected last_active_at=%s, got %#v (err=%v)", lastActive.Format(time.RFC3339), membershipMap["last_active_at"], err)
	}
}

func TestDashboardRejectsInactiveOrUnauthorizedActiveTenant(t *testing.T) {
	cases := []struct {
		name string
		pick func(inactiveID, otherID int64) int64
	}{
		{
			name: "inactive active_tenant_id",
			pick: func(inactiveID, _ int64) int64 { return inactiveID },
		},
		{
			name: "cross-tenant active_tenant_id without membership",
			pick: func(_, otherID int64) int64 { return otherID },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := tests.New(t)
			ctx := client.Context()

			user := seedDashboardUser(t, client, "User One", "user1@example.test")
			otherUser := seedDashboardUser(t, client, "User Two", "user2@example.test")

			inactiveTenant := seedDashboardTenant(t, ctx, "Inactive", "inactive-t", "#111111", "#222222", nil, false)
			otherTenant := seedDashboardTenant(t, ctx, "Other", "other-t", "#333333", "#444444", nil, true)

			seedDashboardMembership(t, ctx, inactiveTenant.ID, user.ID, "agent", "offline", nil)
			seedDashboardMembership(t, ctx, otherTenant.ID, otherUser.ID, "admin", "online", nil)

			targetTenantID := tc.pick(inactiveTenant.ID, otherTenant.ID)

			client.WithoutRedirects().
				ActingAs(&user).
				WithSession(map[string]any{middleware.ActiveTenantSessionKey: targetTenantID}).
				Get("/dashboard").
				AssertRedirect("/login")
		})
	}
}

func TestDashboardNamedRouteResolves(t *testing.T) {
	client := tests.New(t, laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
		origWeb := options.Routes.Web
		options.Routes.Web = func(route *routing.Router, cfg *config.Config) {
			if origWeb != nil {
				origWeb(route, cfg)
			}
			route.Get("/probe-dashboard-url", func(r *web.Request) *web.Response {
				link, err := urls.Route(r, "dashboard")
				if err != nil {
					return web.Fail(err)
				}
				return web.Text(link)
			})
		}
	}))

	client.Get("/probe-dashboard-url").
		AssertStatus(http.StatusOK).
		AssertSee("/dashboard")
}

func assertTenantShape(t *testing.T, got map[string]any, want dashboardSeedTenant) {
	t.Helper()

	if len(got) != 7 {
		t.Fatalf("expected 7 keys on tenant prop, got %d (%#v)", len(got), got)
	}
	if got["uuid"] != want.UUID ||
		got["name"] != want.Name ||
		got["slug"] != want.Slug ||
		got["brand_primary"] != want.BrandPrimary ||
		got["brand_accent"] != want.BrandAccent ||
		got["default_locale"] != want.DefaultLocale {
		t.Fatalf("tenant prop mismatch: got=%#v want=%+v", got, want)
	}
	if want.LogoURL == nil {
		if got["logo_url"] != nil {
			t.Fatalf("expected logo_url=nil, got %#v", got["logo_url"])
		}
	} else if got["logo_url"] != *want.LogoURL {
		t.Fatalf("expected logo_url=%q, got %#v", *want.LogoURL, got["logo_url"])
	}
}
