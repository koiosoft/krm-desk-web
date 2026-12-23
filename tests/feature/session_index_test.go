package feature_test

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/redis"
	"go.laravel.com/routing"
	"go.laravel.com/session"
	"go.laravel.com/web"

	"app/services"
)

const (
	sessionIndexTestDefaultDB = 10
	sessionIndexTestCustomDB  = 11
)

func sessionIndexTestConfig(t *testing.T) *config.Config {
	t.Helper()

	redisURL := os.Getenv("REDIS_URL")
	if redisURL == "" {
		redisURL = "redis://127.0.0.1:6379"
	}

	cfg := laraveltest.Config()
	cfg.Session.Driver = "redis"
	cfg.Session.Lifetime = time.Hour
	cfg.Cache.Prefix = "sessionidx_" + strings.NewReplacer("/", "_", " ", "_").Replace(t.Name()) + "_"
	cfg.Redis.Connections["default"] = config.RedisConnection{URL: redisURL, DB: sessionIndexTestDefaultDB}
	cfg.Redis.Connections["sessions"] = config.RedisConnection{URL: redisURL, DB: sessionIndexTestCustomDB}

	return cfg
}

func requireRedisAvailable(t *testing.T, client *laraveltest.Client, connName, prefix string, userIDs ...int64) {
	t.Helper()

	r := redis.Connection(client.Context(), connName)
	if err := r.Ping(t.Context()).Err(); err != nil {
		t.Skipf("redis unavailable at %s: %v", connName, err)
	}

	cleanup := func() {
		ctx := t.Context()
		if keys := r.Keys(ctx, prefix+"*").Val(); len(keys) > 0 {
			r.Del(ctx, keys...)
		}
		for _, id := range userIDs {
			r.Del(ctx, fmt.Sprintf("user_sessions:%d", id))
		}
	}
	cleanup()
	t.Cleanup(cleanup)
}

func newSessionIndexTestApp(t *testing.T, cfg *config.Config) *laraveltest.Client {
	t.Helper()

	var si services.SessionIndex

	return laraveltest.New(t, laravel.Options{
		Config: cfg,
		Routes: laravel.Routes{
			Web: func(route *routing.Router, _ *config.Config) {
				route.Post("/test-login/{user}", func(r *web.Request) *web.Response {
					userID, err := r.PathInt("user")
					if err != nil {
						return web.Fail(err)
					}
					r.Session().Put("user_id", userID)
					if err := si.Track(r, userID, r.Session().ID()); err != nil {
						return web.Fail(err)
					}

					return web.Text(r.Session().ID())
				})

				route.Get("/test-me", func(r *web.Request) *web.Response {
					uid, ok := r.Session().Value[int64]("user_id")
					if !ok {
						return web.Text("guest")
					}

					return web.Text(fmt.Sprintf("user:%d", uid))
				})
			},
		},
	})
}

func TestSessionIndexTrackAndRevokeOne(t *testing.T) {
	cfg := sessionIndexTestConfig(t)
	client := newSessionIndexTestApp(t, cfg)
	requireRedisAvailable(t, client, "default", cfg.Cache.Prefix, 101)

	res1 := client.WithCookie(cfg.Session.Cookie, "").Post("/test-login/101", nil).AssertOK()
	sess1 := res1.Body
	cookie1 := res1.Cookie(cfg.Session.Cookie)
	if cookie1 == nil {
		t.Fatalf("missing session cookie %q on first login", cfg.Session.Cookie)
	}

	res2 := client.WithCookie(cfg.Session.Cookie, "").Post("/test-login/101", nil).AssertOK()
	sess2 := res2.Body
	cookie2 := res2.Cookie(cfg.Session.Cookie)
	if cookie2 == nil {
		t.Fatalf("missing session cookie %q on second login", cfg.Session.Cookie)
	}
	if sess1 == sess2 {
		t.Fatalf("expected distinct session IDs, got %q", sess1)
	}

	ctx := client.Context()
	rdb := redis.From(ctx)

	members, err := rdb.SMembers(t.Context(), "user_sessions:101").Result()
	if err != nil {
		t.Fatalf("read user_sessions:101: %v", err)
	}
	if len(members) != 2 {
		t.Fatalf("expected 2 tracked sessions, got %v", members)
	}

	var si services.SessionIndex
	if err := si.RevokeOne(ctx, 101, sess1); err != nil {
		t.Fatalf("RevokeOne failed: %v", err)
	}

	isMember1, err := rdb.SIsMember(t.Context(), "user_sessions:101", sess1).Result()
	if err != nil || isMember1 {
		t.Fatalf("expected %q removed from user_sessions:101 (isMember=%v, err=%v)", sess1, isMember1, err)
	}
	isMember2, err := rdb.SIsMember(t.Context(), "user_sessions:101", sess2).Result()
	if err != nil || !isMember2 {
		t.Fatalf("expected %q to remain in user_sessions:101 (isMember=%v, err=%v)", sess2, isMember2, err)
	}

	if exists := rdb.Exists(t.Context(), cfg.Cache.Prefix+sess1).Val(); exists != 0 {
		t.Fatalf("expected Redis session key %q to be deleted", cfg.Cache.Prefix+sess1)
	}
	if exists := rdb.Exists(t.Context(), cfg.Cache.Prefix+sess2).Val(); exists != 1 {
		t.Fatalf("expected Redis session key %q to remain", cfg.Cache.Prefix+sess2)
	}

	client.WithCookie(cookie1.Name, cookie1.Value).Get("/test-me").AssertOK().AssertSee("guest")
	client.WithCookie(cookie2.Name, cookie2.Value).Get("/test-me").AssertOK().AssertSee("user:101")
}

func TestSessionIndexRevokeAll(t *testing.T) {
	cfg := sessionIndexTestConfig(t)
	client := newSessionIndexTestApp(t, cfg)
	requireRedisAvailable(t, client, "default", cfg.Cache.Prefix, 101, 202, 999)

	res1 := client.WithCookie(cfg.Session.Cookie, "").Post("/test-login/101", nil).AssertOK()
	sess1 := res1.Body
	cookie1 := res1.Cookie(cfg.Session.Cookie)

	res2 := client.WithCookie(cfg.Session.Cookie, "").Post("/test-login/101", nil).AssertOK()
	sess2 := res2.Body
	cookie2 := res2.Cookie(cfg.Session.Cookie)

	resOther := client.WithCookie(cfg.Session.Cookie, "").Post("/test-login/202", nil).AssertOK()
	sessOther := resOther.Body
	cookieOther := resOther.Cookie(cfg.Session.Cookie)

	ctx := client.Context()
	rdb := redis.From(ctx)

	var si services.SessionIndex
	if err := si.RevokeAll(ctx, 101); err != nil {
		t.Fatalf("RevokeAll failed: %v", err)
	}

	if exists := rdb.Exists(t.Context(), "user_sessions:101").Val(); exists != 0 {
		t.Fatalf("expected user_sessions:101 set to be deleted, exists=%d", exists)
	}
	if exists := rdb.Exists(t.Context(), cfg.Cache.Prefix+sess1).Val(); exists != 0 {
		t.Fatalf("expected session key %q to be deleted", cfg.Cache.Prefix+sess1)
	}
	if exists := rdb.Exists(t.Context(), cfg.Cache.Prefix+sess2).Val(); exists != 0 {
		t.Fatalf("expected session key %q to be deleted", cfg.Cache.Prefix+sess2)
	}

	client.WithCookie(cookie1.Name, cookie1.Value).Get("/test-me").AssertOK().AssertSee("guest")
	client.WithCookie(cookie2.Name, cookie2.Value).Get("/test-me").AssertOK().AssertSee("guest")

	if exists := rdb.Exists(t.Context(), "user_sessions:202").Val(); exists != 1 {
		t.Fatalf("expected user_sessions:202 to remain intact")
	}
	if exists := rdb.Exists(t.Context(), cfg.Cache.Prefix+sessOther).Val(); exists != 1 {
		t.Fatalf("expected session key %q for user 202 to remain intact", cfg.Cache.Prefix+sessOther)
	}
	client.WithCookie(cookieOther.Name, cookieOther.Value).Get("/test-me").AssertOK().AssertSee("user:202")

	if err := si.RevokeAll(ctx, 999); err != nil {
		t.Fatalf("RevokeAll for user with no sessions failed: %v", err)
	}
}

func TestSessionIndexRespectsConfiguredSessionConnection(t *testing.T) {
	cfg := sessionIndexTestConfig(t)
	cfg.Session.Connection = "sessions"
	client := laraveltest.New(t, laravel.Options{Config: cfg})
	requireRedisAvailable(t, client, "sessions", cfg.Cache.Prefix, 303)
	requireRedisAvailable(t, client, "default", cfg.Cache.Prefix, 303)

	ctx := client.Context()
	sessionsRDB := redis.Connection(ctx, "sessions")
	defaultRDB := redis.Connection(ctx, "default")
	store := redis.NewSessionStore(sessionsRDB, cfg.Cache.Prefix, time.Hour)

	sessID := session.NewID()
	if err := store.Write(ctx, sessID, []byte(`{"token":"t"}`), session.Write{}); err != nil {
		t.Fatalf("write session: %v", err)
	}

	var si services.SessionIndex
	if err := si.Track(ctx, 303, sessID); err != nil {
		t.Fatalf("Track failed: %v", err)
	}
	if exists := sessionsRDB.Exists(t.Context(), "user_sessions:303").Val(); exists != 1 {
		t.Fatalf("expected index on sessions connection")
	}
	if exists := defaultRDB.Exists(t.Context(), "user_sessions:303").Val(); exists != 0 {
		t.Fatalf("did not expect index on default connection")
	}

	if err := si.RevokeOne(ctx, 303, sessID); err != nil {
		t.Fatalf("RevokeOne failed: %v", err)
	}
	payload, err := store.Read(ctx, sessID)
	if err != nil || payload != nil {
		t.Fatalf("expected session payload removed from store, got %q (%v)", payload, err)
	}
}

func TestSessionIndexValidatesInputs(t *testing.T) {
	cfg := sessionIndexTestConfig(t)
	client := laraveltest.New(t, laravel.Options{Config: cfg})
	ctx := client.Context()

	var si services.SessionIndex
	if err := si.Track(ctx, 0, "abc"); err == nil {
		t.Error("expected error for non-positive userID in Track")
	}
	if err := si.Track(ctx, 1, ""); err == nil {
		t.Error("expected error for empty sessionID in Track")
	}
	if err := si.RevokeOne(ctx, -1, "abc"); err == nil {
		t.Error("expected error for non-positive userID in RevokeOne")
	}
	if err := si.RevokeOne(ctx, 1, ""); err == nil {
		t.Error("expected error for empty sessionID in RevokeOne")
	}
	if err := si.RevokeAll(ctx, 0); err == nil {
		t.Error("expected error for non-positive userID in RevokeAll")
	}
}
