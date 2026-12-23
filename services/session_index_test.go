package services

import (
	"slices"
	"testing"

	"github.com/alicebob/miniredis/v2"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
)

func newSessionIndexTestApp(t *testing.T, prefix, sessionConn string, conns map[string]*miniredis.Miniredis) *laraveltest.Client {
	t.Helper()

	env := config.NewEnv(map[string]string{
		"APP_ENV":              "testing",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SESSION_DRIVER":       "memory",
	})
	cfg := config.FromEnv(env)
	cfg.Cache.Prefix = prefix
	cfg.Session.Connection = sessionConn
	if cfg.Redis.Connections == nil {
		cfg.Redis.Connections = map[string]config.RedisConnection{}
	}
	for name, mr := range conns {
		cfg.Redis.Connections[name] = config.RedisConnection{
			URL: "redis://" + mr.Addr(),
		}
	}

	client := laraveltest.New(t, laravel.Options{
		Env:    env,
		Config: cfg,
	})
	client.Freeze()

	return client
}

func TestSessionIndexTrack(t *testing.T) {
	mr := miniredis.RunT(t)
	client := newSessionIndexTestApp(t, "app_cache:", "", map[string]*miniredis.Miniredis{
		"default": mr,
	})
	ctx := client.Context()

	var si SessionIndex

	if err := si.Track(ctx, 42, "sess-a"); err != nil {
		t.Fatalf("Track first session: %v", err)
	}
	if err := si.Track(ctx, 42, "sess-b"); err != nil {
		t.Fatalf("Track second session: %v", err)
	}
	// Duplicate tracking should remain idempotent in the Redis set.
	if err := si.Track(ctx, 42, "sess-a"); err != nil {
		t.Fatalf("Track duplicate session: %v", err)
	}
	if err := si.Track(ctx, 99, "sess-other"); err != nil {
		t.Fatalf("Track other user session: %v", err)
	}

	members, err := mr.SMembers("user_sessions:42")
	if err != nil {
		t.Fatalf("SMembers user_sessions:42: %v", err)
	}
	slices.Sort(members)
	want := []string{"sess-a", "sess-b"}
	if !slices.Equal(members, want) {
		t.Fatalf("user_sessions:42 members = %v, want %v", members, want)
	}

	otherMembers, err := mr.SMembers("user_sessions:99")
	if err != nil {
		t.Fatalf("SMembers user_sessions:99: %v", err)
	}
	if !slices.Equal(otherMembers, []string{"sess-other"}) {
		t.Fatalf("user_sessions:99 members = %v, want [sess-other]", otherMembers)
	}
}

func TestSessionIndexRevokeOne(t *testing.T) {
	const prefix = "krm_test:"

	mr := miniredis.RunT(t)
	client := newSessionIndexTestApp(t, prefix, "", map[string]*miniredis.Miniredis{
		"default": mr,
	})
	ctx := client.Context()

	if err := mr.Set(prefix+"sess-1", `{"user_id":42}`); err != nil {
		t.Fatalf("seed sess-1: %v", err)
	}
	if err := mr.Set(prefix+"sess-2", `{"user_id":42}`); err != nil {
		t.Fatalf("seed sess-2: %v", err)
	}
	if err := mr.Set(prefix+"sess-other", `{"user_id":77}`); err != nil {
		t.Fatalf("seed sess-other: %v", err)
	}

	var si SessionIndex
	for _, id := range []string{"sess-1", "sess-2"} {
		if err := si.Track(ctx, 42, id); err != nil {
			t.Fatalf("Track %s: %v", id, err)
		}
	}
	if err := si.Track(ctx, 77, "sess-other"); err != nil {
		t.Fatalf("Track sess-other: %v", err)
	}

	if err := si.RevokeOne(ctx, 42, "sess-1"); err != nil {
		t.Fatalf("RevokeOne sess-1: %v", err)
	}

	if mr.Exists(prefix + "sess-1") {
		t.Fatalf("expected underlying session key %q to be deleted", prefix+"sess-1")
	}
	if !mr.Exists(prefix + "sess-2") {
		t.Fatalf("expected sibling session key %q to remain", prefix+"sess-2")
	}
	if !mr.Exists(prefix + "sess-other") {
		t.Fatalf("expected other user session key %q to remain", prefix+"sess-other")
	}

	isMember1, err := mr.IsMember("user_sessions:42", "sess-1")
	if err != nil {
		t.Fatalf("IsMember sess-1: %v", err)
	}
	if isMember1 {
		t.Fatal("expected sess-1 to be removed from user_sessions:42")
	}

	isMember2, err := mr.IsMember("user_sessions:42", "sess-2")
	if err != nil {
		t.Fatalf("IsMember sess-2: %v", err)
	}
	if !isMember2 {
		t.Fatal("expected sess-2 to remain in user_sessions:42")
	}

	// Revoking an already-missing session is a no-op.
	if err := si.RevokeOne(ctx, 42, "sess-missing"); err != nil {
		t.Fatalf("RevokeOne missing session: %v", err)
	}
}

func TestSessionIndexRevokeAll(t *testing.T) {
	const prefix = "krm_test:"

	mr := miniredis.RunT(t)
	client := newSessionIndexTestApp(t, prefix, "", map[string]*miniredis.Miniredis{
		"default": mr,
	})
	ctx := client.Context()

	for key, val := range map[string]string{
		prefix + "sess-1":     `{"user_id":42}`,
		prefix + "sess-2":     `{"user_id":42}`,
		prefix + "sess-other": `{"user_id":77}`,
	} {
		if err := mr.Set(key, val); err != nil {
			t.Fatalf("seed %s: %v", key, err)
		}
	}

	var si SessionIndex
	for _, id := range []string{"sess-1", "sess-2"} {
		if err := si.Track(ctx, 42, id); err != nil {
			t.Fatalf("Track %s: %v", id, err)
		}
	}
	if err := si.Track(ctx, 77, "sess-other"); err != nil {
		t.Fatalf("Track sess-other: %v", err)
	}

	if err := si.RevokeAll(ctx, 42); err != nil {
		t.Fatalf("RevokeAll user 42: %v", err)
	}

	if mr.Exists("user_sessions:42") {
		t.Fatal("expected user_sessions:42 index set to be deleted")
	}
	if mr.Exists(prefix + "sess-1") {
		t.Fatalf("expected session key %q to be deleted", prefix+"sess-1")
	}
	if mr.Exists(prefix + "sess-2") {
		t.Fatalf("expected session key %q to be deleted", prefix+"sess-2")
	}

	// Another user's index set and session key must remain untouched.
	if !mr.Exists("user_sessions:77") {
		t.Fatal("expected user_sessions:77 index set to remain")
	}
	if !mr.Exists(prefix + "sess-other") {
		t.Fatalf("expected session key %q to remain", prefix+"sess-other")
	}

	// Revoking all for a user with no tracked sessions succeeds cleanly.
	if err := si.RevokeAll(ctx, 999); err != nil {
		t.Fatalf("RevokeAll empty user: %v", err)
	}
}

func TestSessionIndexRespectsConfiguredConnectionAndPrefix(t *testing.T) {
	const prefix = "custom_sess:"

	defaultMR := miniredis.RunT(t)
	sessionsMR := miniredis.RunT(t)
	client := newSessionIndexTestApp(t, prefix, "sessions", map[string]*miniredis.Miniredis{
		"default":  defaultMR,
		"sessions": sessionsMR,
	})
	ctx := client.Context()

	if err := sessionsMR.Set(prefix+"s1", "payload-1"); err != nil {
		t.Fatalf("seed sessionsMR s1: %v", err)
	}
	if err := sessionsMR.Set(prefix+"s2", "payload-2"); err != nil {
		t.Fatalf("seed sessionsMR s2: %v", err)
	}

	var si SessionIndex
	if err := si.Track(ctx, 5, "s1"); err != nil {
		t.Fatalf("Track s1: %v", err)
	}
	if err := si.Track(ctx, 5, "s2"); err != nil {
		t.Fatalf("Track s2: %v", err)
	}

	if !sessionsMR.Exists("user_sessions:5") {
		t.Fatal("expected user_sessions:5 on configured sessions connection")
	}
	if defaultMR.Exists("user_sessions:5") {
		t.Fatal("did not expect user_sessions:5 on default connection")
	}

	if err := si.RevokeOne(ctx, 5, "s1"); err != nil {
		t.Fatalf("RevokeOne s1: %v", err)
	}
	if sessionsMR.Exists(prefix + "s1") {
		t.Fatal("expected s1 deleted from sessions connection")
	}
	if !sessionsMR.Exists(prefix + "s2") {
		t.Fatal("expected s2 to remain on sessions connection")
	}

	if err := si.RevokeAll(ctx, 5); err != nil {
		t.Fatalf("RevokeAll: %v", err)
	}
	if sessionsMR.Exists("user_sessions:5") || sessionsMR.Exists(prefix+"s2") {
		t.Fatal("expected RevokeAll to delete remaining index and session key on sessions connection")
	}
}

func TestSessionIndexValidation(t *testing.T) {
	mr := miniredis.RunT(t)
	client := newSessionIndexTestApp(t, "", "", map[string]*miniredis.Miniredis{
		"default": mr,
	})
	ctx := client.Context()

	var si SessionIndex

	for _, uid := range []int64{0, -1} {
		if err := si.Track(ctx, uid, "sess-1"); err == nil {
			t.Errorf("Track(%d, sess-1) expected error, got nil", uid)
		}
		if err := si.RevokeOne(ctx, uid, "sess-1"); err == nil {
			t.Errorf("RevokeOne(%d, sess-1) expected error, got nil", uid)
		}
		if err := si.RevokeAll(ctx, uid); err == nil {
			t.Errorf("RevokeAll(%d) expected error, got nil", uid)
		}
	}

	if err := si.Track(ctx, 1, ""); err == nil {
		t.Error("Track(1, empty) expected error, got nil")
	}
	if err := si.RevokeOne(ctx, 1, ""); err == nil {
		t.Error("RevokeOne(1, empty) expected error, got nil")
	}
}

func TestSessionIndexRedisErrors(t *testing.T) {
	mr := miniredis.RunT(t)
	client := newSessionIndexTestApp(t, "", "", map[string]*miniredis.Miniredis{
		"default": mr,
	})
	ctx := client.Context()

	mr.SetError("ERR injected failure")

	var si SessionIndex
	if err := si.Track(ctx, 1, "sess-1"); err == nil {
		t.Error("Track expected Redis error, got nil")
	}
	if err := si.RevokeOne(ctx, 1, "sess-1"); err == nil {
		t.Error("RevokeOne expected Redis error, got nil")
	}
	if err := si.RevokeAll(ctx, 1); err == nil {
		t.Error("RevokeAll expected Redis error, got nil")
	}
}
