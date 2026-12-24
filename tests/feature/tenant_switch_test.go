package feature_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/laraveltest"
	"go.laravel.com/redis"
	"go.laravel.com/routing"
	"go.laravel.com/urls"
	"go.laravel.com/web"

	"app/middleware"
	"app/models"
	"app/services"
	"app/tests"
)

type tenantSwitchSeedTenant struct {
	ID   int64
	UUID string
}

func newTenantSwitchTestClient(t *testing.T) (*laraveltest.Client, *config.Config) {
	t.Helper()

	redisURL := os.Getenv("REDIS_URL")
	if redisURL == "" {
		redisURL = "redis://127.0.0.1:6379"
	}
	prefix := "tenantswitch_" + strings.NewReplacer("/", "_", " ", "_").Replace(t.Name()) + "_"

	var capturedCfg *config.Config
	client := tests.New(t,
		laraveltest.Env(map[string]string{
			"SESSION_DRIVER": "redis",
		}),
		laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
			origConfigure := options.Configure
			options.Configure = func(cfg *config.Config, env *config.Env) {
				if origConfigure != nil {
					origConfigure(cfg, env)
				}
				cfg.Session.Driver = "redis"
				cfg.Cache.Prefix = prefix
				cfg.Redis.Connections["default"] = config.RedisConnection{URL: redisURL, DB: 10}
				capturedCfg = cfg
			}

			origWeb := options.Routes.Web
			options.Routes.Web = func(route *routing.Router, cfg *config.Config) {
				if origWeb != nil {
					origWeb(route, cfg)
				}
				route.Get("/test-tenant-switch/session", func(r *web.Request) *web.Response {
					tenantID, _ := r.Session().Value[int64](middleware.ActiveTenantSessionKey)
					return web.Text(fmt.Sprintf("tenant:%d", tenantID))
				})
			}
		}),
	)

	rdb := redis.Connection(client.Context(), "default")
	if err := rdb.Ping(t.Context()).Err(); err != nil {
		t.Skipf("redis unavailable: %v", err)
	}
	t.Cleanup(func() {
		if keys := rdb.Keys(t.Context(), prefix+"*").Val(); len(keys) > 0 {
			rdb.Del(t.Context(), keys...)
		}
	})

	return client, capturedCfg
}

func seedTenantSwitchUser(t *testing.T, client *laraveltest.Client, email string) models.User {
	t.Helper()

	hashed, err := hash.Make(client.Context(), "valid-password-123")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}

	userID, err := db.SelectOne[int64](client.Context(), `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES (?, ?, ?, NOW(), NOW())
		RETURNING id
	`, "Switch User", email, hashed)
	if err != nil {
		t.Fatalf("insert user %q: %v", email, err)
	}

	return models.User{
		ID:    userID,
		Name:  "Switch User",
		Email: email,
	}
}

func seedTenantSwitchTenant(t *testing.T, ctx context.Context, slug string, isActive bool) tenantSwitchSeedTenant {
	t.Helper()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	var out tenantSwitchSeedTenant
	err := db.SelectOneInto(ctx, &out, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', ?, NOW(), NOW())
		RETURNING id, uuid
	`, "Tenant "+slug, slug, isActive)
	if err != nil {
		t.Fatalf("insert tenant %q: %v", slug, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	return out
}

func seedTenantSwitchMembership(t *testing.T, ctx context.Context, tenantID, userID int64) {
	t.Helper()

	err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(tenantID, 10)); err != nil {
			return err
		}
		_, err := db.Exec(txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
			VALUES (?, ?, 'agent', 'offline', NOW(), NOW())
		`, tenantID, userID)

		return err
	})
	if err != nil {
		t.Fatalf("insert membership (%d, %d): %v", tenantID, userID, err)
	}
}

func TestTenantSwitchNamedRouteAndCSRFAndAuthGuards(t *testing.T) {
	client, _ := newTenantSwitchTestClient(t)

	client.WithHeader("Sec-Fetch-Site", "cross-site").
		Post("/tenant/switch", url.Values{
			"tenant_uuid": {"550e8400-e29b-41d4-a716-446655440000"},
		}).
		AssertStatus(http.StatusForbidden)

	client.WithoutRedirects().
		Post("/tenant/switch", url.Values{
			"tenant_uuid": {"550e8400-e29b-41d4-a716-446655440000"},
		}).
		AssertRedirect("/login")

	user := seedTenantSwitchUser(t, client, "route-probe@example.test")
	client.ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: int64(1)}).
		Get("/test-tenant-switch/session").
		AssertOK().
		AssertSee("tenant:1")

	routeClient := tests.New(t, laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
		origWeb := options.Routes.Web
		options.Routes.Web = func(route *routing.Router, cfg *config.Config) {
			if origWeb != nil {
				origWeb(route, cfg)
			}
			route.Get("/probe-tenant-switch-route", func(r *web.Request) *web.Response {
				link, err := urls.Route(r, "tenant.switch")
				if err != nil {
					return web.Fail(err)
				}
				return web.Text(link)
			})
		}
	}))
	routeClient.Get("/probe-tenant-switch-route").
		AssertOK().
		AssertSee("/tenant/switch")
}

func TestTenantSwitchValidatesTenantUUIDFormat(t *testing.T) {
	client, _ := newTenantSwitchTestClient(t)
	ctx := client.Context()

	user := seedTenantSwitchUser(t, client, "validate@example.test")
	tenant1 := seedTenantSwitchTenant(t, ctx, "val-tenant-1", true)
	seedTenantSwitchMembership(t, ctx, tenant1.ID, user.ID)

	invalidPayloads := []url.Values{
		{},
		{"tenant_uuid": {""}},
		{"tenant_uuid": {"not-a-uuid"}},
		{"tenant_uuid": {"550e8400e29b41d4a716446655440000"}},
	}

	for _, payload := range invalidPayloads {
		res := client.WithoutRedirects().
			ActingAs(&user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant1.ID}).
			From("/dashboard").
			Post("/tenant/switch", payload)

		res.AssertInvalid("tenant_uuid")
		res.AssertSessionHas(middleware.ActiveTenantSessionKey, tenant1.ID)
	}
}

func TestTenantSwitchRejectsUnauthorizedOrInactiveTenantWithoutModifyingSession(t *testing.T) {
	client, cfg := newTenantSwitchTestClient(t)
	ctx := client.Context()

	user := seedTenantSwitchUser(t, client, "member@example.test")
	otherUser := seedTenantSwitchUser(t, client, "other@example.test")

	activeTenant := seedTenantSwitchTenant(t, ctx, "active-current", true)
	inactiveTenant := seedTenantSwitchTenant(t, ctx, "inactive-target", false)
	otherTenant := seedTenantSwitchTenant(t, ctx, "other-user-tenant", true)

	seedTenantSwitchMembership(t, ctx, activeTenant.ID, user.ID)
	seedTenantSwitchMembership(t, ctx, inactiveTenant.ID, user.ID)
	seedTenantSwitchMembership(t, ctx, otherTenant.ID, otherUser.ID)

	// Enforce RLS via least-privilege runtime role.
	if _, err := db.Exec(ctx, "GRANT SELECT ON users, tenants, tenant_users TO krm_app"); err != nil {
		t.Fatalf("grant select to krm_app: %v", err)
	}
	if _, err := db.Exec(ctx, "SET LOCAL ROLE krm_app"); err != nil {
		t.Fatalf("set local role krm_app: %v", err)
	}

	cases := []struct {
		name       string
		targetUUID string
	}{
		{name: "unknown uuid", targetUUID: "550e8400-e29b-41d4-a716-446655440000"},
		{name: "inactive tenant membership", targetUUID: inactiveTenant.UUID},
		{name: "cross-tenant without membership", targetUUID: otherTenant.UUID},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := client.WithoutRedirects().
				ActingAs(&user).
				WithSession(map[string]any{middleware.ActiveTenantSessionKey: activeTenant.ID}).
				Post("/tenant/switch", url.Values{"tenant_uuid": {tc.targetUUID}})

			res.AssertStatus(http.StatusForbidden)
			res.AssertSessionHas(middleware.ActiveTenantSessionKey, activeTenant.ID)

			if cookie := res.Cookie(cfg.Session.Cookie); cookie != nil && cookie.Value != "" {
				client.WithCookie(cookie.Name, cookie.Value).
					Get("/test-tenant-switch/session").
					AssertOK().
					AssertSee(fmt.Sprintf("tenant:%d", activeTenant.ID))
			}
		})
	}
}

func TestTenantSwitchUpdatesRedisSessionLogsAuditEventAndRedirects(t *testing.T) {
	var logBuf bytes.Buffer
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(web.LogHandler(slog.NewJSONHandler(&logBuf, nil))))
	t.Cleanup(func() {
		slog.SetDefault(prevLogger)
	})

	client, cfg := newTenantSwitchTestClient(t)
	ctx := client.Context()

	fixedNow := time.Date(2026, 12, 22, 22, 15, 30, 0, time.UTC)
	client.TravelTo(fixedNow)

	user := seedTenantSwitchUser(t, client, "switcher@example.test")
	tenant1 := seedTenantSwitchTenant(t, ctx, "switch-from", true)
	tenant2 := seedTenantSwitchTenant(t, ctx, "switch-to", true)
	seedTenantSwitchMembership(t, ctx, tenant1.ID, user.ID)
	seedTenantSwitchMembership(t, ctx, tenant2.ID, user.ID)

	// Enforce RLS via least-privilege runtime role and verify WithUserTx succeeds
	// even when no active_tenant_id exists yet in the session.
	if _, err := db.Exec(ctx, "GRANT SELECT ON users, tenants, tenant_users TO krm_app"); err != nil {
		t.Fatalf("grant select to krm_app: %v", err)
	}
	if _, err := db.Exec(ctx, "SET LOCAL ROLE krm_app"); err != nil {
		t.Fatalf("set local role krm_app: %v", err)
	}

	// Switch with Referer header: should redirect back to /inbox.
	resBack := client.WithoutRedirects().
		ActingAs(&user).
		WithIP("203.0.113.42").
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant1.ID}).
		From("/inbox").
		Post("/tenant/switch", url.Values{"tenant_uuid": {tenant2.UUID}})

	resBack.AssertRedirect("/inbox")
	resBack.AssertSessionHas(middleware.ActiveTenantSessionKey, tenant2.ID)

	sessionCookie := resBack.Cookie(cfg.Session.Cookie)
	if sessionCookie == nil || sessionCookie.Value == "" {
		t.Fatalf("expected session cookie %q to be set", cfg.Session.Cookie)
	}
	client.WithCookie(sessionCookie.Name, sessionCookie.Value).
		Get("/test-tenant-switch/session").
		AssertOK().
		AssertSee(fmt.Sprintf("tenant:%d", tenant2.ID))

	// Verify structured audit log entry fields.
	var foundAuditLog bool
	for _, line := range strings.Split(strings.TrimSpace(logBuf.String()), "\n") {
		if line == "" {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			continue
		}
		if entry["msg"] != "Tenant switched." {
			continue
		}
		foundAuditLog = true
		if got, _ := entry["user_id"].(float64); int64(got) != user.ID {
			t.Fatalf("expected log user_id=%d, got %#v", user.ID, entry["user_id"])
		}
		if got, _ := entry["from_tenant_id"].(float64); int64(got) != tenant1.ID {
			t.Fatalf("expected log from_tenant_id=%d, got %#v", tenant1.ID, entry["from_tenant_id"])
		}
		if got, _ := entry["to_tenant_id"].(float64); int64(got) != tenant2.ID {
			t.Fatalf("expected log to_tenant_id=%d, got %#v", tenant2.ID, entry["to_tenant_id"])
		}
		if entry["ip"] != "203.0.113.42" {
			t.Fatalf("expected log ip=203.0.113.42, got %#v", entry["ip"])
		}
		tsStr, _ := entry["timestamp"].(string)
		parsedTS, err := time.Parse(time.RFC3339, tsStr)
		if err != nil || !parsedTS.Equal(fixedNow) {
			t.Fatalf("expected log timestamp=%s, got %#v (err=%v)", fixedNow.Format(time.RFC3339), entry["timestamp"], err)
		}
	}
	if !foundAuditLog {
		t.Fatalf("expected structured audit log entry, got logs:\n%s", logBuf.String())
	}

	// Switch without Referer or PreviousURL in a fresh browser: should redirect to /dashboard.
	freshBrowser := client.NewBrowser()
	resDashboard := freshBrowser.WithoutRedirects().
		ActingAs(&user).
		Post("/tenant/switch", url.Values{"tenant_uuid": {tenant1.UUID}})
	resDashboard.AssertRedirect("/dashboard")
	resDashboard.AssertSessionHas(middleware.ActiveTenantSessionKey, tenant1.ID)
}

func TestTenantSwitchBulkSessionRevocationRedirectsAllSessionsToLogin(t *testing.T) {
	client, cfg := newTenantSwitchTestClient(t)
	ctx := client.Context()

	user := seedTenantSwitchUser(t, client, "bulk-revoke@example.test")
	otherUser := seedTenantSwitchUser(t, client, "bulk-revoke-other@example.test")

	tenant1 := seedTenantSwitchTenant(t, ctx, "bulk-tenant-1", true)
	tenant2 := seedTenantSwitchTenant(t, ctx, "bulk-tenant-2", true)
	seedTenantSwitchMembership(t, ctx, tenant1.ID, user.ID)
	seedTenantSwitchMembership(t, ctx, tenant2.ID, user.ID)
	seedTenantSwitchMembership(t, ctx, tenant1.ID, otherUser.ID)

	rdb := redis.Connection(ctx, "default")

	indexKey := fmt.Sprintf("user_sessions:%d", user.ID)
	otherIndexKey := fmt.Sprintf("user_sessions:%d", otherUser.ID)

	// Seed stale colliding session entries left behind by an aborted run so this
	// test proves the pre-delete below makes the tracked-session count deterministic.
	// Without clearing these, len(sessionIDs) would exceed 2 and the assertion fails.
	if err := rdb.SAdd(t.Context(), indexKey, "stale-colliding-session").Err(); err != nil {
		t.Fatalf("seed stale session for %s: %v", indexKey, err)
	}
	if err := rdb.SAdd(t.Context(), otherIndexKey, "stale-colliding-session-other").Err(); err != nil {
		t.Fatalf("seed stale session for %s: %v", otherIndexKey, err)
	}

	// Retain the existing t.Cleanup so the seeded/tracked keys are removed on exit.
	t.Cleanup(func() {
		rdb.Del(t.Context(), indexKey, otherIndexKey)
	})

	// Ensure clean state by deleting any existing (stale) session index keys before loginBrowser.
	rdb.Del(t.Context(), indexKey, otherIndexKey)
	loginBrowser := func(email string) (*laraveltest.Client, *http.Cookie) {
		browser := client.NewBrowser()
		res := browser.WithoutRedirects().
			From("/login").
			Post("/login", url.Values{
				"email":    {email},
				"password": {"valid-password-123"},
			})
		res.AssertRedirect("/dashboard")
		cookie := res.Cookie(cfg.Session.Cookie)
		if cookie == nil || cookie.Value == "" {
			t.Fatalf("expected session cookie %q for %s", cfg.Session.Cookie, email)
		}
		return browser, cookie
	}

	browser1, cookie1 := loginBrowser(user.Email)
	browser2, cookie2 := loginBrowser(user.Email)
	_, cookieOther := loginBrowser(otherUser.Email)

	// Switch tenant on the first browser session; session remains tracked under user_sessions:<id>.
	switchRes := browser1.WithoutRedirects().
		From("/dashboard").
		Post("/tenant/switch", url.Values{"tenant_uuid": {tenant2.UUID}})
	switchRes.AssertRedirect("/dashboard")
	switchRes.AssertSessionHas(middleware.ActiveTenantSessionKey, tenant2.ID)
	if updated := switchRes.Cookie(cfg.Session.Cookie); updated != nil && updated.Value != "" {
		cookie1 = updated
	}

	// Both sessions for user can access protected routes before revocation.
	browser1.WithoutRedirects().Get("/dashboard").AssertOK()
	browser2.WithoutRedirects().Get("/dashboard").AssertOK()

	sessionIDs, err := rdb.SMembers(t.Context(), indexKey).Result()
	if err != nil {
		t.Fatalf("read %s: %v", indexKey, err)
	}
	if len(sessionIDs) != 2 {
		t.Fatalf("expected 2 tracked sessions in %s, got %v", indexKey, sessionIDs)
	}
	for _, sid := range sessionIDs {
		if exists := rdb.Exists(t.Context(), cfg.Cache.Prefix+sid).Val(); exists != 1 {
			t.Fatalf("expected session key %q to exist before RevokeAll", cfg.Cache.Prefix+sid)
		}
	}

	if err := (services.SessionIndex{}).RevokeAll(ctx, user.ID); err != nil {
		t.Fatalf("RevokeAll failed: %v", err)
	}

	if exists := rdb.Exists(t.Context(), indexKey).Val(); exists != 0 {
		t.Fatalf("expected %s to be deleted after RevokeAll", indexKey)
	}
	for _, sid := range sessionIDs {
		if exists := rdb.Exists(t.Context(), cfg.Cache.Prefix+sid).Val(); exists != 0 {
			t.Fatalf("expected underlying session key %q to be deleted after RevokeAll", cfg.Cache.Prefix+sid)
		}
	}

	// Subsequent requests presenting any of the revoked cookies must redirect to /login.
	for i, cookie := range []*http.Cookie{cookie1, cookie2} {
		client.WithoutRedirects().
			WithCookie(cookie.Name, cookie.Value).
			Get("/dashboard").
			AssertRedirect("/login")

		client.WithoutRedirects().
			WithCookie(cookie.Name, cookie.Value).
			Post("/tenant/switch", url.Values{"tenant_uuid": {tenant1.UUID}}).
			AssertRedirect("/login")

		if i == 0 {
			browser1.WithoutRedirects().Get("/dashboard").AssertRedirect("/login")
		} else {
			browser2.WithoutRedirects().Get("/dashboard").AssertRedirect("/login")
		}
	}

	// Other user's session remains intact.
	client.WithoutRedirects().
		WithCookie(cookieOther.Name, cookieOther.Value).
		Get("/dashboard").
		AssertOK()
}
