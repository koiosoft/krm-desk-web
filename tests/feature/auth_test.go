package feature_test

import (
	"context"
	"errors"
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
	"go.laravel.com/web"

	"app/database/seeders"
	"app/middleware"
	"app/models"
	"app/tests"
)

const authFeatureTestRedisDB = 10

type authFeatureSeedTenant struct {
	ID   int64
	UUID string
}

func newAuthFeatureTestClient(t *testing.T) (*laraveltest.Client, *config.Config) {
	t.Helper()

	redisURL := os.Getenv("REDIS_URL")
	if redisURL == "" {
		redisURL = "redis://127.0.0.1:6379"
	}
	prefix := "authfeat_" + strings.NewReplacer("/", "_", " ", "_").Replace(t.Name()) + "_"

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
				cfg.Redis.Connections["default"] = config.RedisConnection{URL: redisURL, DB: authFeatureTestRedisDB}
				capturedCfg = cfg
			}

			origWeb := options.Routes.Web
			options.Routes.Web = func(route *routing.Router, cfg *config.Config) {
				if origWeb != nil {
					origWeb(route, cfg)
				}

				route.Get("/test-auth-feature/session-state", func(r *web.Request) *web.Response {
					tenantID, hasTenant := r.Session().Value[int64](middleware.ActiveTenantSessionKey)
					user := models.CurrentUser(r)
					if user == nil {
						return web.Text(fmt.Sprintf("guest|has_tenant:%t|tenant:%d", hasTenant, tenantID))
					}

					return web.Text(fmt.Sprintf("user:%d|has_tenant:%t|tenant:%d", user.ID, hasTenant, tenantID))
				})
			}
		}),
	)

	return client, capturedCfg
}

func requireAuthFeatureRedis(t *testing.T, client *laraveltest.Client, prefix string, userIDs ...int64) {
	t.Helper()

	rdb := redis.Connection(client.Context(), "default")
	if err := rdb.Ping(t.Context()).Err(); err != nil {
		t.Skipf("redis unavailable: %v", err)
	}

	cleanup := func() {
		ctx := t.Context()
		if keys := rdb.Keys(ctx, prefix+"*").Val(); len(keys) > 0 {
			rdb.Del(ctx, keys...)
		}
		for _, id := range userIDs {
			rdb.Del(ctx, fmt.Sprintf("user_sessions:%d", id))
		}
	}
	cleanup()
	t.Cleanup(cleanup)
}

func insertAuthFeatureUser(t *testing.T, client *laraveltest.Client, email, password string) models.User {
	t.Helper()

	hashed, err := hash.Make(client.Context(), password)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}

	userID, err := db.SelectOne[int64](client.Context(), `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES (?, ?, ?, NOW(), NOW())
		RETURNING id
	`, "Auth Feature User", email, hashed)
	if err != nil {
		t.Fatalf("insert user %q: %v", email, err)
	}

	return models.User{
		ID:       userID,
		Name:     "Auth Feature User",
		Email:    email,
		Password: hashed,
	}
}

func insertAuthFeatureTenant(t *testing.T, ctx context.Context, slug string, isActive bool) authFeatureSeedTenant {
	t.Helper()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	var out authFeatureSeedTenant
	err := db.SelectOneInto(ctx, &out, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#0f172a', '#2563eb', ?, NOW(), NOW())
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

func insertAuthFeatureMembership(t *testing.T, ctx context.Context, tenantID, userID int64) {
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

func TestAuthValidLoginRedirectsToDashboardAndStoresActiveTenantID(t *testing.T) {
	client, cfg := newAuthFeatureTestClient(t)

	const password = "valid-password-123"
	user := insertAuthFeatureUser(t, client, "valid-login@example.test", password)
	requireAuthFeatureRedis(t, client, cfg.Cache.Prefix, user.ID)

	inactiveTenant := insertAuthFeatureTenant(t, client.Context(), "auth-inactive-first", false)
	insertAuthFeatureMembership(t, client.Context(), inactiveTenant.ID, user.ID)

	activeTenant := insertAuthFeatureTenant(t, client.Context(), "auth-active-main", true)
	insertAuthFeatureMembership(t, client.Context(), activeTenant.ID, user.ID)

	res := client.WithoutRedirects().
		From("/login").
		Post("/login", url.Values{
			"email":    {"Valid-Login@Example.Test"},
			"password": {password},
		})
	res.AssertRedirect("/dashboard")
	res.AssertSessionHas(middleware.ActiveTenantSessionKey, activeTenant.ID)

	sessionCookie := res.Cookie(cfg.Session.Cookie)
	if sessionCookie == nil || sessionCookie.Value == "" {
		t.Fatalf("expected session cookie %q to be set", cfg.Session.Cookie)
	}

	rdb := redis.Connection(client.Context(), "default")
	members, err := rdb.SMembers(t.Context(), fmt.Sprintf("user_sessions:%d", user.ID)).Result()
	if err != nil {
		t.Fatalf("read user_sessions:%d: %v", user.ID, err)
	}
	if len(members) != 1 || members[0] == "" {
		t.Fatalf("expected 1 tracked session in user_sessions:%d, got %v", user.ID, members)
	}
	if exists := rdb.Exists(t.Context(), cfg.Cache.Prefix+members[0]).Val(); exists != 1 {
		t.Fatalf("expected Redis session key %q to exist", cfg.Cache.Prefix+members[0])
	}

	client.WithoutRedirects().
		WithCookie(sessionCookie.Name, sessionCookie.Value).
		Get("/dashboard").
		AssertOK()

	client.WithCookie(sessionCookie.Name, sessionCookie.Value).
		Get("/test-auth-feature/session-state").
		AssertOK().
		AssertSee(fmt.Sprintf("user:%d|has_tenant:true|tenant:%d", user.ID, activeTenant.ID))
}

func TestAuthInvalidCredentialsReturnFieldLevelError(t *testing.T) {
	client, cfg := newAuthFeatureTestClient(t)

	user := insertAuthFeatureUser(t, client, "invalid-creds@example.test", "valid-password-123")
	requireAuthFeatureRedis(t, client, cfg.Cache.Prefix, user.ID)

	activeTenant := insertAuthFeatureTenant(t, client.Context(), "invalid-creds-tenant", true)
	insertAuthFeatureMembership(t, client.Context(), activeTenant.ID, user.ID)

	t.Run("wrong password returns field error on email", func(t *testing.T) {
		browser := client.NewBrowser()
		res := browser.WithoutRedirects().
			From("/login").
			Post("/login", url.Values{
				"email":    {user.Email},
				"password": {"wrong-password-123"},
			})

		res.AssertRedirect("/login")
		res.AssertInvalid("email")
		res.AssertSessionMissing(middleware.ActiveTenantSessionKey)

		rdb := redis.Connection(client.Context(), "default")
		if count := rdb.SCard(t.Context(), fmt.Sprintf("user_sessions:%d", user.ID)).Val(); count != 0 {
			t.Fatalf("expected 0 tracked sessions after failed login, got %d", count)
		}

		browser.WithoutRedirects().Get("/dashboard").AssertRedirect("/login")
	})

	t.Run("unknown email returns field error on email", func(t *testing.T) {
		browser := client.NewBrowser()
		res := browser.WithoutRedirects().
			From("/login").
			Post("/login", url.Values{
				"email":    {"nonexistent@example.test"},
				"password": {"valid-password-123"},
			})

		res.AssertRedirect("/login")
		res.AssertInvalid("email")
		res.AssertSessionMissing(middleware.ActiveTenantSessionKey)
		browser.WithoutRedirects().Get("/dashboard").AssertRedirect("/login")
	})

	t.Run("invalid input returns field-level validation errors", func(t *testing.T) {
		browser := client.NewBrowser()
		res := browser.WithoutRedirects().
			From("/login").
			Post("/login", url.Values{
				"email":    {"not-an-email"},
				"password": {""},
			})

		res.AssertRedirect("/login")
		res.AssertInvalid("email", "password")
		res.AssertSessionMissing(middleware.ActiveTenantSessionKey)
	})
}

func TestAuthLoginRejectsZeroActiveTenantMembershipsWithoutLeavingSession(t *testing.T) {
	cases := []struct {
		name               string
		attachInactiveOnly bool
	}{
		{name: "no tenant memberships at all", attachInactiveOnly: false},
		{name: "only inactive tenant membership", attachInactiveOnly: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, cfg := newAuthFeatureTestClient(t)

			const password = "valid-password-123"
			email := fmt.Sprintf("zero-active-%t@example.test", tc.attachInactiveOnly)
			user := insertAuthFeatureUser(t, client, email, password)
			requireAuthFeatureRedis(t, client, cfg.Cache.Prefix, user.ID)

			if tc.attachInactiveOnly {
				inactiveTenant := insertAuthFeatureTenant(t, client.Context(), "suspended-only", false)
				insertAuthFeatureMembership(t, client.Context(), inactiveTenant.ID, user.ID)
			}

			res := client.WithoutRedirects().
				From("/login").
				Post("/login", url.Values{
					"email":    {user.Email},
					"password": {password},
					"remember": {"1"},
				})

			res.AssertRedirect("/login")
			res.AssertInvalidMessage("email", "No active workspace is available for this account.")
			res.AssertSessionMissing(middleware.ActiveTenantSessionKey)

			rdb := redis.Connection(client.Context(), "default")
			if count := rdb.SCard(t.Context(), fmt.Sprintf("user_sessions:%d", user.ID)).Val(); count != 0 {
				t.Fatalf("expected 0 tracked sessions for user with 0 active tenants, got %d", count)
			}

			// Verify any session created by AttemptThrottled was explicitly revoked
			// and no authenticated or active_tenant_id = 0 session remains.
			if cookie := res.Cookie(cfg.Session.Cookie); cookie != nil && cookie.Value != "" {
				client.WithCookie(cookie.Name, cookie.Value).
					Get("/test-auth-feature/session-state").
					AssertOK().
					AssertSee("guest|has_tenant:false|tenant:0")

				client.WithoutRedirects().
					WithCookie(cookie.Name, cookie.Value).
					Get("/dashboard").
					AssertRedirect("/login")
			}

			client.Get("/test-auth-feature/session-state").
				AssertOK().
				AssertSee("guest|has_tenant:false|tenant:0")
			client.WithoutRedirects().
				Get("/dashboard").
				AssertRedirect("/login")
		})
	}
}

func TestAuthPasswordPolicyEnforcedOnCreationAndUpdateNotOnLoginFormat(t *testing.T) {
	t.Run("user creation and password change enforce 12-72 byte bcrypt policy", func(t *testing.T) {
		client := tests.New(t)
		ctx := client.Context()

		rejected := []struct {
			name     string
			password string
		}{
			{name: "11 bytes is too short", password: "eleven-byte"},
			{name: "73 bytes exceeds bcrypt 72-byte limit", password: strings.Repeat("a", 73)},
		}

		for _, tc := range rejected {
			t.Setenv("KRM_ADMIN_EMAIL", "policy-admin@example.test")
			t.Setenv("KRM_ADMIN_PASSWORD", tc.password)
			t.Setenv("KRM_ADMIN_NAME", "Policy Admin")

			if err := seeders.SeedKoiosoft(ctx); err == nil {
				t.Fatalf("%s: expected SeedKoiosoft to reject password of %d bytes", tc.name, len(tc.password))
			}
		}
		client.AssertDatabaseCount("users", 0)

		if _, err := hash.Make(ctx, strings.Repeat("a", 73)); !errors.Is(err, hash.ErrTooLong) {
			t.Fatalf("expected hash.Make(>72 bytes) to return hash.ErrTooLong, got %v", err)
		}

		minBoundaryPassword := "123456789012"
		if len(minBoundaryPassword) != 12 {
			t.Fatalf("test setup error: expected 12 bytes, got %d", len(minBoundaryPassword))
		}
		t.Setenv("KRM_ADMIN_EMAIL", "policy-admin@example.test")
		t.Setenv("KRM_ADMIN_PASSWORD", minBoundaryPassword)
		t.Setenv("KRM_ADMIN_NAME", "Policy Admin")
		if err := seeders.SeedKoiosoft(ctx); err != nil {
			t.Fatalf("expected 12-byte password to pass creation policy: %v", err)
		}

		created, err := db.SelectOne[models.User](ctx, "SELECT * FROM users WHERE email = ?", "policy-admin@example.test")
		if err != nil {
			t.Fatalf("query created user: %v", err)
		}
		if !strings.HasPrefix(created.Password, "$2y$") {
			t.Fatalf("expected bcrypt $2y$ hash, got %q", created.Password)
		}
		if !hash.Check(minBoundaryPassword, created.Password) {
			t.Fatalf("expected stored bcrypt hash to verify 12-byte password")
		}

		maxBoundaryPassword := strings.Repeat("b", 72)
		t.Setenv("KRM_ADMIN_PASSWORD", maxBoundaryPassword)
		if err := seeders.SeedKoiosoft(ctx); err != nil {
			t.Fatalf("expected 72-byte password to pass password update policy: %v", err)
		}

		updated, err := db.SelectOne[models.User](ctx, "SELECT * FROM users WHERE email = ?", "policy-admin@example.test")
		if err != nil {
			t.Fatalf("query updated user: %v", err)
		}
		if !strings.HasPrefix(updated.Password, "$2y$") {
			t.Fatalf("expected updated bcrypt $2y$ hash, got %q", updated.Password)
		}
		if !hash.Check(maxBoundaryPassword, updated.Password) {
			t.Fatalf("expected updated bcrypt hash to verify 72-byte password")
		}
		if hash.Check("wrong-password-123", updated.Password) {
			t.Fatalf("expected wrong password not to match updated bcrypt hash")
		}
	})

	t.Run("login does not pre-block short or over-72-byte passwords", func(t *testing.T) {
		client, cfg := newAuthFeatureTestClient(t)

		const shortPassword = "short"
		shortUser := insertAuthFeatureUser(t, client, "short-login@example.test", shortPassword)
		maxUser := insertAuthFeatureUser(t, client, "max-login@example.test", strings.Repeat("b", 72))
		requireAuthFeatureRedis(t, client, cfg.Cache.Prefix, shortUser.ID, maxUser.ID)

		tenant := insertAuthFeatureTenant(t, client.Context(), "policy-login-tenant", true)
		insertAuthFeatureMembership(t, client.Context(), tenant.ID, shortUser.ID)
		insertAuthFeatureMembership(t, client.Context(), tenant.ID, maxUser.ID)

		// Pre-existing/legacy user with <12 byte password is allowed to authenticate.
		resShort := client.NewBrowser().
			WithoutRedirects().
			From("/login").
			Post("/login", url.Values{
				"email":    {shortUser.Email},
				"password": {shortPassword},
			})
		resShort.AssertRedirect("/dashboard")
		resShort.AssertSessionHas(middleware.ActiveTenantSessionKey, tenant.ID)

		// A wrong 73-byte password reaches credential verification rather than failing
		// a pre-check on the password field, and fails with a credential error on email.
		resLong := client.NewBrowser().
			WithoutRedirects().
			From("/login").
			Post("/login", url.Values{
				"email":    {maxUser.Email},
				"password": {strings.Repeat("x", 73)},
			})
		resLong.AssertRedirect("/login")
		resLong.AssertInvalid("email")
		resLong.AssertSessionMissing(middleware.ActiveTenantSessionKey)
	})
}

func TestAuthCSRFEnforcedOnLoginLogoutAndTenantSwitch(t *testing.T) {
	client, cfg := newAuthFeatureTestClient(t)
	user := insertAuthFeatureUser(t, client, "csrf-user@example.test", "valid-password-123")
	requireAuthFeatureRedis(t, client, cfg.Cache.Prefix, user.ID)

	tenant := insertAuthFeatureTenant(t, client.Context(), "csrf-tenant", true)
	insertAuthFeatureMembership(t, client.Context(), tenant.ID, user.ID)

	endpoints := []struct {
		path string
		form url.Values
		auth bool
	}{
		{
			path: "/login",
			form: url.Values{"email": {user.Email}, "password": {"valid-password-123"}},
			auth: false,
		},
		{
			path: "/logout",
			form: nil,
			auth: true,
		},
		{
			path: "/tenant/switch",
			form: url.Values{"tenant_uuid": {tenant.UUID}},
			auth: true,
		},
	}

	for _, ep := range endpoints {
		t.Run("cross-site rejected on "+ep.path, func(t *testing.T) {
			reqClient := client.WithHeader("Sec-Fetch-Site", "cross-site")
			if ep.auth {
				reqClient = reqClient.ActingAs(&user).
					WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})
			}

			reqClient.WithoutRedirects().
				Post(ep.path, ep.form).
				AssertStatus(http.StatusForbidden).
				AssertHeader("X-CSRF-Error", "token-mismatch")
		})

		t.Run("missing origin and missing token rejected on "+ep.path, func(t *testing.T) {
			reqClient := client.WithHeader("Sec-Fetch-Site", "")
			if ep.auth {
				reqClient = reqClient.ActingAs(&user).
					WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})
			}

			reqClient.WithoutRedirects().
				Post(ep.path, ep.form).
				AssertStatus(http.StatusForbidden).
				AssertHeader("X-CSRF-Error", "token-mismatch")
		})
	}
}

func TestAuthLogoutRemovesSessionAndSubsequentCookieRedirectsToLogin(t *testing.T) {
	client, cfg := newAuthFeatureTestClient(t)

	const password = "valid-password-123"
	user := insertAuthFeatureUser(t, client, "logout-redirect@example.test", password)
	requireAuthFeatureRedis(t, client, cfg.Cache.Prefix, user.ID)

	tenant := insertAuthFeatureTenant(t, client.Context(), "logout-redirect-tenant", true)
	insertAuthFeatureMembership(t, client.Context(), tenant.ID, user.ID)

	loginRes := client.WithoutRedirects().
		From("/login").
		Post("/login", url.Values{
			"email":    {user.Email},
			"password": {password},
		})
	loginRes.AssertRedirect("/dashboard")

	sessionCookie := loginRes.Cookie(cfg.Session.Cookie)
	if sessionCookie == nil || sessionCookie.Value == "" {
		t.Fatalf("expected session cookie %q after login", cfg.Session.Cookie)
	}

	rdb := redis.Connection(client.Context(), "default")
	indexKey := fmt.Sprintf("user_sessions:%d", user.ID)
	membersBefore, err := rdb.SMembers(t.Context(), indexKey).Result()
	if err != nil {
		t.Fatalf("read %s before logout: %v", indexKey, err)
	}
	if len(membersBefore) != 1 {
		t.Fatalf("expected 1 tracked session before logout, got %v", membersBefore)
	}
	trackedSessionID := membersBefore[0]

	client.WithoutRedirects().
		WithCookie(sessionCookie.Name, sessionCookie.Value).
		Get("/dashboard").
		AssertOK()

	logoutRes := client.WithoutRedirects().
		WithCookie(sessionCookie.Name, sessionCookie.Value).
		Post("/logout", nil)
	logoutRes.AssertRedirect("/login")

	if isMember := rdb.SIsMember(t.Context(), indexKey, trackedSessionID).Val(); isMember {
		t.Fatalf("expected session %q removed from %s on logout", trackedSessionID, indexKey)
	}
	if exists := rdb.Exists(t.Context(), cfg.Cache.Prefix+trackedSessionID).Val(); exists != 0 {
		t.Fatalf("expected Redis session key %q deleted on logout", cfg.Cache.Prefix+trackedSessionID)
	}

	// Subsequent HTTP request presenting the revoked cookie must redirect to /login.
	client.WithoutRedirects().
		WithCookie(sessionCookie.Name, sessionCookie.Value).
		Get("/dashboard").
		AssertRedirect("/login")

	if rotatedCookie := logoutRes.Cookie(cfg.Session.Cookie); rotatedCookie != nil && rotatedCookie.Value != "" {
		client.WithoutRedirects().
			WithCookie(rotatedCookie.Name, rotatedCookie.Value).
			Get("/dashboard").
			AssertRedirect("/login")
	}
}
