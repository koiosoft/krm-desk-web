package ws_test

import (
	"context"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/redis"

	"app/ws"
)

func newPresenceStoreTestApp(t *testing.T) (*laraveltest.Client, *miniredis.Miniredis) {
	t.Helper()

	mr := miniredis.RunT(t)
	env := config.NewEnv(map[string]string{
		"APP_ENV":              "testing",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SESSION_DRIVER":       "memory",
		"REDIS_URL":            "redis://" + mr.Addr(),
	})
	cfg := config.FromEnv(env)
	cfg.Redis.Connections = map[string]config.RedisConnection{
		"default": {URL: "redis://" + mr.Addr()},
	}

	client := laraveltest.New(t, laravel.Options{
		Env:    env,
		Config: cfg,
	})

	return client, mr
}

func TestPresenceStorePerSocketRefreshAndExpirationPurge(t *testing.T) {
	client, mr := newPresenceStoreTestApp(t)
	ctx := client.Context()

	now := time.Date(2026, 12, 24, 1, 0, 0, 0, time.UTC)
	store := ws.PresenceStore{
		Client: redis.From(ctx),
		Now: func(context.Context) time.Time {
			return now
		},
	}

	const (
		tenantID int64 = 10
		userID   int64 = 200
	)
	key := ws.AgentSocketsKey(tenantID, userID)

	// Heartbeat sock-1 at t0 -> expires at t0 + 90s.
	if err := store.Heartbeat(ctx, tenantID, userID, "sock-1"); err != nil {
		t.Fatalf("Heartbeat sock-1: %v", err)
	}

	score1, err := mr.ZScore(key, "sock-1")
	if err != nil {
		t.Fatalf("ZScore sock-1: %v", err)
	}
	wantScore1 := float64(now.Add(ws.SocketPresenceTTL).UnixMilli())
	if math.Abs(score1-wantScore1) > 1 {
		t.Fatalf("sock-1 score = %.0f, want %.0f", score1, wantScore1)
	}
	if ttl := mr.TTL(key); ttl != 2*ws.SocketPresenceTTL {
		t.Fatalf("key TTL = %v, want %v", ttl, 2*ws.SocketPresenceTTL)
	}

	// Heartbeat sock-2 at t0 + 30s -> sock-2 expires at t0 + 120s, sock-1 remains at t0 + 90s.
	t1 := now.Add(30 * time.Second)
	now = t1
	if err := store.Heartbeat(ctx, tenantID, userID, "sock-2"); err != nil {
		t.Fatalf("Heartbeat sock-2: %v", err)
	}

	score1AfterSock2, err := mr.ZScore(key, "sock-1")
	if err != nil {
		t.Fatalf("ZScore sock-1 after sock-2 heartbeat: %v", err)
	}
	if math.Abs(score1AfterSock2-wantScore1) > 1 {
		t.Fatalf("sock-1 score unexpectedly changed from %.0f to %.0f", wantScore1, score1AfterSock2)
	}

	score2, err := mr.ZScore(key, "sock-2")
	if err != nil {
		t.Fatalf("ZScore sock-2: %v", err)
	}
	wantScore2 := float64(t1.Add(ws.SocketPresenceTTL).UnixMilli())
	if math.Abs(score2-wantScore2) > 1 {
		t.Fatalf("sock-2 score = %.0f, want %.0f", score2, wantScore2)
	}

	// Refresh sock-1 at t0 + 50s -> sock-1 moves to t0 + 140s while sock-2 stays at t0 + 120s.
	t2 := t1.Add(20 * time.Second)
	now = t2
	if err := store.Heartbeat(ctx, tenantID, userID, "sock-1"); err != nil {
		t.Fatalf("refresh sock-1: %v", err)
	}

	score1Refreshed, err := mr.ZScore(key, "sock-1")
	if err != nil {
		t.Fatalf("ZScore sock-1 after refresh: %v", err)
	}
	wantScore1Refreshed := float64(t2.Add(ws.SocketPresenceTTL).UnixMilli())
	if math.Abs(score1Refreshed-wantScore1Refreshed) > 1 {
		t.Fatalf("refreshed sock-1 score = %.0f, want %.0f", score1Refreshed, wantScore1Refreshed)
	}

	score2Unchanged, err := mr.ZScore(key, "sock-2")
	if err != nil {
		t.Fatalf("ZScore sock-2 after sock-1 refresh: %v", err)
	}
	if math.Abs(score2Unchanged-wantScore2) > 1 {
		t.Fatalf("sock-2 score unexpectedly changed from %.0f to %.0f", wantScore2, score2Unchanged)
	}

	// Advance clock to t0 + 120s (exact expiration of sock-2, while sock-1 still has 20s left).
	now = t1.Add(ws.SocketPresenceTTL)
	count, err := store.ActiveSocketCount(ctx, tenantID, userID)
	if err != nil {
		t.Fatalf("ActiveSocketCount after sock-2 expiry: %v", err)
	}
	if count != 1 {
		t.Fatalf("ActiveSocketCount = %d, want 1", count)
	}

	members, err := mr.ZMembers(key)
	if err != nil {
		t.Fatalf("ZMembers after purge: %v", err)
	}
	if !slices.Equal(members, []string{"sock-1"}) {
		t.Fatalf("remaining ZSET members = %v, want [sock-1]", members)
	}

	// Advance clock past sock-1 expiry -> purged to 0 active sockets.
	now = t2.Add(ws.SocketPresenceTTL + time.Millisecond)
	hasActive, err := store.HasActiveSockets(ctx, tenantID, userID)
	if err != nil {
		t.Fatalf("HasActiveSockets after all expired: %v", err)
	}
	if hasActive {
		t.Fatal("expected HasActiveSockets to be false once all sockets expired")
	}

	membersAfterExpiry, err := mr.ZMembers(key)
	if err != nil && err.Error() != "ERR no such key" {
		t.Fatalf("ZMembers after all expired: %v", err)
	}
	if len(membersAfterExpiry) != 0 {
		t.Fatalf("expected 0 remaining members, got %v", membersAfterExpiry)
	}
}

func TestPresenceStoreTenantAndUserKeyIsolation(t *testing.T) {
	client, mr := newPresenceStoreTestApp(t)
	ctx := client.Context()

	now := time.Date(2026, 12, 24, 1, 15, 0, 0, time.UTC)
	store := ws.PresenceStore{
		Client: redis.From(ctx),
		Now: func(context.Context) time.Time {
			return now
		},
	}

	if got, want := ws.AgentSocketsKey(11, 22), "tenant:11:agent:22:sockets"; got != want {
		t.Fatalf("AgentSocketsKey = %q, want %q", got, want)
	}

	if err := store.Heartbeat(ctx, 1, 100, "shared-sock-id"); err != nil {
		t.Fatalf("Heartbeat (1, 100): %v", err)
	}
	if err := store.Heartbeat(ctx, 2, 100, "shared-sock-id"); err != nil {
		t.Fatalf("Heartbeat (2, 100): %v", err)
	}
	if err := store.Heartbeat(ctx, 1, 200, "shared-sock-id"); err != nil {
		t.Fatalf("Heartbeat (1, 200): %v", err)
	}

	// Disconnect (1, 100) only; (2, 100) and (1, 200) must remain active.
	remaining, err := store.Disconnect(ctx, 1, 100, "shared-sock-id")
	if err != nil {
		t.Fatalf("Disconnect (1, 100): %v", err)
	}
	if remaining != 0 {
		t.Fatalf("remaining for (1, 100) = %d, want 0", remaining)
	}

	for _, pair := range []struct {
		tenantID int64
		userID   int64
		want     int64
	}{
		{tenantID: 1, userID: 100, want: 0},
		{tenantID: 2, userID: 100, want: 1},
		{tenantID: 1, userID: 200, want: 1},
	} {
		got, countErr := store.ActiveSocketCount(ctx, pair.tenantID, pair.userID)
		if countErr != nil {
			t.Fatalf("ActiveSocketCount (%d, %d): %v", pair.tenantID, pair.userID, countErr)
		}
		if got != pair.want {
			t.Fatalf("ActiveSocketCount (%d, %d) = %d, want %d", pair.tenantID, pair.userID, got, pair.want)
		}
	}

	for _, pair := range []struct {
		tenantID int64
		userID   int64
	}{
		{tenantID: 2, userID: 100},
		{tenantID: 1, userID: 200},
	} {
		members, membersErr := mr.ZMembers(ws.AgentSocketsKey(pair.tenantID, pair.userID))
		if membersErr != nil {
			t.Fatalf("ZMembers (%d, %d): %v", pair.tenantID, pair.userID, membersErr)
		}
		if !slices.Equal(members, []string{"shared-sock-id"}) {
			t.Fatalf("ZMembers (%d, %d) = %v, want [shared-sock-id]", pair.tenantID, pair.userID, members)
		}
	}
}

func TestPresenceStoreMultiTabActiveCountsAndPackageHelpers(t *testing.T) {
	client, _ := newPresenceStoreTestApp(t)
	ctx := client.Context()

	start := time.Date(2026, 12, 24, 1, 30, 0, 0, time.UTC)
	client.TravelTo(start)

	const (
		tenantID int64 = 55
		userID   int64 = 77
	)

	// Open three browser tabs for the same tenant member, including duplicate heartbeats on tab-1.
	for _, sock := range []string{"tab-1", "tab-2", "tab-1", "tab-3"} {
		if err := ws.HeartbeatSocket(ctx, tenantID, userID, sock); err != nil {
			t.Fatalf("HeartbeatSocket(%s): %v", sock, err)
		}
	}

	count, err := ws.ActiveSocketCount(ctx, tenantID, userID)
	if err != nil {
		t.Fatalf("ActiveSocketCount: %v", err)
	}
	if count != 3 {
		t.Fatalf("ActiveSocketCount = %d, want 3", count)
	}

	// Let tab-2 and tab-3 expire while keeping tab-1 refreshed.
	client.Travel(60 * time.Second)
	if err := ws.HeartbeatSocket(ctx, tenantID, userID, "tab-1"); err != nil {
		t.Fatalf("refresh tab-1: %v", err)
	}

	// At start+80s all three tabs are still active.
	client.Travel(20 * time.Second)
	if got, err := ws.ActiveSocketCount(ctx, tenantID, userID); err != nil || got != 3 {
		t.Fatalf("ActiveSocketCount at +80s = %d (err=%v), want 3", got, err)
	}

	// Disconnect tab-2 explicitly -> 2 remain.
	remaining, err := ws.DisconnectSocket(ctx, tenantID, userID, "tab-2")
	if err != nil {
		t.Fatalf("DisconnectSocket(tab-2): %v", err)
	}
	if remaining != 2 {
		t.Fatalf("remaining after tab-2 disconnect = %d, want 2", remaining)
	}

	// Travel past start+90s so tab-3 expires; disconnecting tab-1 purges expired tab-3 and returns 0.
	client.Travel(15 * time.Second)
	remaining, err = ws.DisconnectSocket(ctx, tenantID, userID, "tab-1")
	if err != nil {
		t.Fatalf("DisconnectSocket(tab-1): %v", err)
	}
	if remaining != 0 {
		t.Fatalf("remaining after tab-1 disconnect with expired tab-3 = %d, want 0", remaining)
	}

	active, err := ws.HasActiveSockets(ctx, tenantID, userID)
	if err != nil {
		t.Fatalf("HasActiveSockets: %v", err)
	}
	if active {
		t.Fatal("expected HasActiveSockets to be false after final active socket disconnected")
	}
}

func TestPresenceStoreRejectsInvalidInputs(t *testing.T) {
	client, _ := newPresenceStoreTestApp(t)
	ctx := client.Context()
	store := ws.PresenceStore{
		Client: redis.From(ctx),
		Now: func(context.Context) time.Time {
			return time.Unix(1700000000, 0).UTC()
		},
	}

	if err := store.Heartbeat(nil, 1, 1, "sock"); err == nil {
		t.Fatal("expected error for nil context")
	}

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if err := store.Heartbeat(canceledCtx, 1, 1, "sock"); err == nil {
		t.Fatal("expected error for canceled context")
	}

	for _, bad := range []struct {
		name     string
		tenantID int64
		userID   int64
		socketID string
	}{
		{name: "zero tenant", tenantID: 0, userID: 1, socketID: "sock"},
		{name: "negative user", tenantID: 1, userID: -5, socketID: "sock"},
		{name: "empty socket", tenantID: 1, userID: 1, socketID: ""},
		{name: "whitespace socket", tenantID: 1, userID: 1, socketID: " sock "},
	} {
		t.Run(bad.name, func(t *testing.T) {
			if err := store.Heartbeat(ctx, bad.tenantID, bad.userID, bad.socketID); err == nil {
				t.Fatalf("Heartbeat(%d, %d, %q) expected error", bad.tenantID, bad.userID, bad.socketID)
			}
			if _, err := store.Disconnect(ctx, bad.tenantID, bad.userID, bad.socketID); err == nil {
				t.Fatalf("Disconnect(%d, %d, %q) expected error", bad.tenantID, bad.userID, bad.socketID)
			}
		})
	}
}
