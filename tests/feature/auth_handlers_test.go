package feature_test

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/laraveltest"
	"go.laravel.com/redis"
	"go.laravel.com/routing"
	"go.laravel.com/vite"
	"go.laravel.com/web"

	"app/middleware"
	"app/models"
	"app/tests"
)

func newAuthHandlersTestClient(t *testing.T) (*laraveltest.Client, *config.Config) {
	t.Helper()

	redisURL := os.Getenv("REDIS_URL")
	if redisURL == "" {
		redisURL = "redis://127.0.0.1:6379"
	}
	prefix := "authhandler_" + strings.NewReplacer("/", "_", " ", "_").Replace(t.Name()) + "_"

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
				cfg.Redis.Connections["default"] = config.RedisConnection{URL: redisURL, DB: sessionIndexTestDefaultDB}
				capturedCfg = cfg
			}

			origWeb := options.Routes.Web
			options.Routes.Web = func(route *routing.Router, cfg *config.Config) {
				if origWeb != nil {
					origWeb(route, cfg)
				}

				route.Get("/test-auth/whoami", func(r *web.Request) *web.Response {
					user := models.CurrentUser(r)
					if user == nil {
						return web.Text("guest")
					}
					tenantID, _ := r.Session().Value[int64](middleware.ActiveTenantSessionKey)

					return web.Text(fmt.Sprintf("user:%d|tenant:%d", user.ID, tenantID))
				})
			}
		}),
	)

	return client, capturedCfg
}

func seedAuthUser(t *testing.T, client *laraveltest.Client, email, password string) int64 {
	t.Helper()

	hashed, err := hash.Make(client.Context(), password)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}

	userID, err := db.SelectOne[int64](client.Context(), `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES (?, ?, ?, NOW(), NOW())
		RETURNING id
	`, "Auth User", email, hashed)
	if err != nil {
		t.Fatalf("insert user %q: %v", email, err)
	}

	return userID
}

func seedAuthTenantMembership(t *testing.T, client *laraveltest.Client, userID int64, slug string, isActive bool) int64 {
	t.Helper()
	ctx := client.Context()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	tenantID, err := db.SelectOne[int64](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', ?, NOW(), NOW())
		RETURNING id
	`, "Tenant "+slug, slug, isActive)
	if err != nil {
		t.Fatalf("insert tenant %q: %v", slug, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	err = db.Transaction(ctx, func(txCtx context.Context) error {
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
		t.Fatalf("insert tenant_user (%d, %d): %v", tenantID, userID, err)
	}

	return tenantID
}

func TestAuthGetLoginRendersForGuestsAndRedirectsAuthenticatedUsers(t *testing.T) {
	client, cfg := newAuthHandlersTestClient(t)
	requireRedisAvailable(t, client, "default", cfg.Cache.Prefix)

	version, err := vite.From(client.Context()).ManifestHash()
	if err != nil {
		t.Fatalf("read vite manifest hash: %v", err)
	}

	client.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", version).
		Get("/login").
		AssertOK().
		AssertHeader("X-Inertia", "true").
		AssertJSONPath("component", "Auth/Login")

	userID := seedAuthUser(t, client, "authed-get@example.test", "valid-password-123")
	user := models.User{ID: userID, Name: "Auth User", Email: "authed-get@example.test"}

	client.WithoutRedirects().
		ActingAs(&user).
		Get("/login").
		AssertRedirect("/dashboard")
}

func TestAuthLoginSuccessStoresActiveTenantAndTracksSessionInRedis(t *testing.T) {
	client, cfg := newAuthHandlersTestClient(t)

	const password = "valid-password-123"
	userID := seedAuthUser(t, client, "agent@example.test", password)
	requireRedisAvailable(t, client, "default", cfg.Cache.Prefix, userID)

	_ = seedAuthTenantMembership(t, client, userID, "inactive-first", false)
	activeTenantID := seedAuthTenantMembership(t, client, userID, "active-workspace", true)

	res := client.WithoutRedirects().Post("/login", url.Values{
		"email":    {"Agent@Example.test"},
		"password": {password},
	})
	res.AssertRedirect("/dashboard")
	res.AssertSessionHas(middleware.ActiveTenantSessionKey, activeTenantID)

	sessionCookie := res.Cookie(cfg.Session.Cookie)
	if sessionCookie == nil || sessionCookie.Value == "" {
		t.Fatalf("expected session cookie %q to be set", cfg.Session.Cookie)
	}

	rdb := redis.Connection(client.Context(), "default")
	members, err := rdb.SMembers(t.Context(), fmt.Sprintf("user_sessions:%d", userID)).Result()
	if err != nil {
		t.Fatalf("read user_sessions:%d: %v", userID, err)
	}
	if len(members) != 1 || members[0] == "" {
		t.Fatalf("expected 1 tracked session in user_sessions:%d, got %v", userID, members)
	}

	client.WithCookie(sessionCookie.Name, sessionCookie.Value).
		Get("/test-auth/whoami").
		AssertOK().
		AssertSee(fmt.Sprintf("user:%d|tenant:%d", userID, activeTenantID))
}

func TestAuthLoginRejectsUserWithZeroActiveTenantMembershipsAndClearsSession(t *testing.T) {
	client, cfg := newAuthHandlersTestClient(t)

	const password = "valid-password-123"
	userID := seedAuthUser(t, client, "no-tenant@example.test", password)
	requireRedisAvailable(t, client, "default", cfg.Cache.Prefix, userID)
	_ = seedAuthTenantMembership(t, client, userID, "suspended-tenant", false)

	res := client.WithoutRedirects().Post("/login", url.Values{
		"email":    {"no-tenant@example.test"},
		"password": {password},
		"remember": {"1"},
	})
	res.AssertInvalid("email")
	res.AssertSessionMissing(middleware.ActiveTenantSessionKey)

	rdb := redis.Connection(client.Context(), "default")
	if count := rdb.SCard(t.Context(), fmt.Sprintf("user_sessions:%d", userID)).Val(); count != 0 {
		t.Fatalf("expected 0 tracked sessions for user with no active tenants, got %d", count)
	}

	if cookie := res.Cookie(cfg.Session.Cookie); cookie != nil && cookie.Value != "" {
		client.WithCookie(cookie.Name, cookie.Value).
			Get("/test-auth/whoami").
			AssertOK().
			AssertSee("guest")
	} else {
		client.Get("/test-auth/whoami").
			AssertOK().
			AssertSee("guest")
	}
}

func TestAuthLoginAllowsShortAndLongPasswordsToReachCredentialCheckAndThrottles(t *testing.T) {
	client, cfg := newAuthHandlersTestClient(t)

	const shortPassword = "short"
	userID := seedAuthUser(t, client, "short-pass@example.test", shortPassword)
	requireRedisAvailable(t, client, "default", cfg.Cache.Prefix, userID)
	activeTenantID := seedAuthTenantMembership(t, client, userID, "short-pass-tenant", true)

	// A 5-byte password is shorter than 12 bytes, yet login must not pre-block it.
	res := client.WithoutRedirects().Post("/login", url.Values{
		"email":    {"short-pass@example.test"},
		"password": {shortPassword},
	})
	res.AssertRedirect("/dashboard")
	res.AssertSessionHas(middleware.ActiveTenantSessionKey, activeTenantID)

	// A 73-byte password is longer than 72 bytes; it should fail credentials cleanly
	// and trigger throttling after 5 failed attempts from a guest browser.
	guest := client.NewBrowser()
	longPassword := strings.Repeat("x", 73)
	for range 5 {
		guest.WithoutRedirects().Post("/login", url.Values{
			"email":    {"throttle@example.test"},
			"password": {longPassword},
		}).AssertInvalid("email")
	}

	throttledRes := guest.WithoutRedirects().Post("/login", url.Values{
		"email":    {"throttle@example.test"},
		"password": {longPassword},
	})
	throttledRes.AssertInvalidMessage("email", "Too many login attempts")
}

func TestAuthLogoutRevokesSessionFromRedisIndexInvalidatesSessionAndRedirects(t *testing.T) {
	client, cfg := newAuthHandlersTestClient(t)

	const password = "valid-password-123"
	userID := seedAuthUser(t, client, "logout@example.test", password)
	requireRedisAvailable(t, client, "default", cfg.Cache.Prefix, userID)
	_ = seedAuthTenantMembership(t, client, userID, "logout-tenant", true)

	loginRes := client.WithoutRedirects().Post("/login", url.Values{
		"email":    {"logout@example.test"},
		"password": {password},
	})
	loginRes.AssertRedirect("/dashboard")

	sessionCookie := loginRes.Cookie(cfg.Session.Cookie)
	if sessionCookie == nil || sessionCookie.Value == "" {
		t.Fatalf("expected session cookie after login")
	}

	rdb := redis.Connection(client.Context(), "default")
	membersBefore, err := rdb.SMembers(t.Context(), fmt.Sprintf("user_sessions:%d", userID)).Result()
	if err != nil {
		t.Fatalf("read user_sessions:%d before logout: %v", userID, err)
	}
	if len(membersBefore) != 1 {
		t.Fatalf("expected 1 tracked session before logout, got %v", membersBefore)
	}
	trackedSessionID := membersBefore[0]

	logoutRes := client.WithoutRedirects().
		WithCookie(sessionCookie.Name, sessionCookie.Value).
		Post("/logout", nil)
	logoutRes.AssertRedirect("/login")

	if isMember := rdb.SIsMember(t.Context(), fmt.Sprintf("user_sessions:%d", userID), trackedSessionID).Val(); isMember {
		t.Fatalf("expected session %q removed from user_sessions:%d on logout", trackedSessionID, userID)
	}
	if exists := rdb.Exists(t.Context(), cfg.Cache.Prefix+trackedSessionID).Val(); exists != 0 {
		t.Fatalf("expected Redis session key %q deleted on logout", cfg.Cache.Prefix+trackedSessionID)
	}

	// Presenting the old session cookie or the rotated post-logout cookie must both be guests.
	client.WithCookie(sessionCookie.Name, sessionCookie.Value).
		Get("/test-auth/whoami").
		AssertOK().
		AssertSee("guest")

	if rotatedCookie := logoutRes.Cookie(cfg.Session.Cookie); rotatedCookie != nil && rotatedCookie.Value != "" {
		client.WithCookie(rotatedCookie.Name, rotatedCookie.Value).
			Get("/test-auth/whoami").
			AssertOK().
			AssertSee("guest")
	}
}

func TestAuthPostRoutesEnforceCSRF(t *testing.T) {
	client, cfg := newAuthHandlersTestClient(t)
	requireRedisAvailable(t, client, "default", cfg.Cache.Prefix)

	client.WithHeader("Sec-Fetch-Site", "cross-site").
		Post("/login", url.Values{
			"email":    {"csrf@example.test"},
			"password": {"valid-password-123"},
		}).
		AssertStatus(http.StatusForbidden)

	client.WithHeader("Sec-Fetch-Site", "cross-site").
		Post("/logout", nil).
		AssertStatus(http.StatusForbidden)
}
