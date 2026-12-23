package services

import (
	"context"
	"sync"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
)

type cacheWriteCall struct {
	op  string
	key string
	ttl time.Duration
}

type spyCacheStore struct {
	*cache.MemoryStore

	mu     sync.Mutex
	writes []cacheWriteCall
	gets   []string
	forget []string
}

func newSpyCacheStore() *spyCacheStore {
	return &spyCacheStore{MemoryStore: cache.NewMemoryStore()}
}

func (s *spyCacheStore) Get(ctx context.Context, key string) ([]byte, error) {
	s.mu.Lock()
	s.gets = append(s.gets, key)
	s.mu.Unlock()

	return s.MemoryStore.Get(ctx, key)
}

func (s *spyCacheStore) Put(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	s.mu.Lock()
	s.writes = append(s.writes, cacheWriteCall{op: "put", key: key, ttl: ttl})
	s.mu.Unlock()

	return s.MemoryStore.Put(ctx, key, value, ttl)
}

func (s *spyCacheStore) CompareAndSwap(ctx context.Context, key string, old, value []byte, ttl time.Duration) (bool, error) {
	s.mu.Lock()
	s.writes = append(s.writes, cacheWriteCall{op: "cas", key: key, ttl: ttl})
	s.mu.Unlock()

	return s.MemoryStore.CompareAndSwap(ctx, key, old, value, ttl)
}

func (s *spyCacheStore) Forget(ctx context.Context, key string) error {
	s.mu.Lock()
	s.forget = append(s.forget, key)
	s.mu.Unlock()

	return s.MemoryStore.Forget(ctx, key)
}

func (s *spyCacheStore) lastWrite() (cacheWriteCall, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.writes) == 0 {
		return cacheWriteCall{}, false
	}

	return s.writes[len(s.writes)-1], true
}

func (s *spyCacheStore) writeCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return len(s.writes)
}

func (s *spyCacheStore) getCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return len(s.gets)
}

func newAgentCacheTestApp(t *testing.T) (*laraveltest.Client, *spyCacheStore) {
	t.Helper()

	spy := newSpyCacheStore()
	env := config.NewEnv(map[string]string{
		"APP_ENV":              "testing",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "spy",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SESSION_DRIVER":       "memory",
	})
	cfg := config.FromEnv(env)
	cfg.Cache.Prefix = ""

	client := laraveltest.New(t, laravel.Options{
		Env:    env,
		Config: cfg,
		Register: func(app *laravel.Registrar) error {
			app.CacheStore("spy", spy)
			return nil
		},
	})
	client.Freeze()

	return client, spy
}

func TestAgentCacheKeysAndTTLConstants(t *testing.T) {
	if AgentPresenceTTL != 10*time.Minute {
		t.Fatalf("expected AgentPresenceTTL 10m, got %v", AgentPresenceTTL)
	}
	if LastActiveDebounceTTL != 30*time.Second {
		t.Fatalf("expected LastActiveDebounceTTL 30s, got %v", LastActiveDebounceTTL)
	}

	var agentCache AgentCache
	cases := []struct {
		tenantID    int64
		userID      int64
		presenceKey string
		debounceKey string
	}{
		{
			tenantID:    1,
			userID:      1,
			presenceKey: "tenant:1:agent:1",
			debounceKey: "tenant:1:agent:1:last_active_debounce",
		},
		{
			tenantID:    42,
			userID:      7,
			presenceKey: "tenant:42:agent:7",
			debounceKey: "tenant:42:agent:7:last_active_debounce",
		},
		{
			tenantID:    999,
			userID:      12345,
			presenceKey: "tenant:999:agent:12345",
			debounceKey: "tenant:999:agent:12345:last_active_debounce",
		},
	}

	for _, tc := range cases {
		if got := agentCache.PresenceKey(tc.tenantID, tc.userID); got != tc.presenceKey {
			t.Fatalf("PresenceKey(%d, %d) = %q, want %q", tc.tenantID, tc.userID, got, tc.presenceKey)
		}
		if got := agentCache.LastActiveDebounceKey(tc.tenantID, tc.userID); got != tc.debounceKey {
			t.Fatalf("LastActiveDebounceKey(%d, %d) = %q, want %q", tc.tenantID, tc.userID, got, tc.debounceKey)
		}
	}
}

func TestAgentCacheValidationGuards(t *testing.T) {
	client, spy := newAgentCacheTestApp(t)
	ctx := client.Context()
	var agentCache AgentCache

	invalidPairs := [][2]int64{
		{0, 1},
		{-1, 1},
		{1, 0},
		{1, -5},
	}

	for _, pair := range invalidPairs {
		tenantID, userID := pair[0], pair[1]

		if err := agentCache.SetPresence(ctx, tenantID, userID, AgentPresence{Availability: "online"}); err == nil {
			t.Fatalf("SetPresence(%d, %d) expected error", tenantID, userID)
		}
		if _, _, err := agentCache.GetPresence(ctx, tenantID, userID); err == nil {
			t.Fatalf("GetPresence(%d, %d) expected error", tenantID, userID)
		}
		if _, err := agentCache.TouchPresence(ctx, tenantID, userID); err == nil {
			t.Fatalf("TouchPresence(%d, %d) expected error", tenantID, userID)
		}
		if err := agentCache.ForgetPresence(ctx, tenantID, userID); err == nil {
			t.Fatalf("ForgetPresence(%d, %d) expected error", tenantID, userID)
		}
		if _, err := agentCache.AcquireLastActiveDebounce(ctx, tenantID, userID); err == nil {
			t.Fatalf("AcquireLastActiveDebounce(%d, %d) expected error", tenantID, userID)
		}
		if _, err := agentCache.IsLastActiveDebounced(ctx, tenantID, userID); err == nil {
			t.Fatalf("IsLastActiveDebounced(%d, %d) expected error", tenantID, userID)
		}
		if err := agentCache.ForgetLastActiveDebounce(ctx, tenantID, userID); err == nil {
			t.Fatalf("ForgetLastActiveDebounce(%d, %d) expected error", tenantID, userID)
		}
	}

	if _, err := agentCache.GetManyPresence(ctx, 0, []int64{1}); err == nil {
		t.Fatal("GetManyPresence with non-positive tenantID expected error")
	}
	if _, err := agentCache.GetManyPresence(ctx, 1, []int64{2, 0}); err == nil {
		t.Fatal("GetManyPresence with non-positive userID expected error")
	}

	for _, badAvailability := range []string{"", "busy", "ONLINE", "invisible"} {
		if err := agentCache.SetPresence(ctx, 1, 2, AgentPresence{Availability: badAvailability}); err == nil {
			t.Fatalf("SetPresence with availability %q expected error", badAvailability)
		}
	}

	if spy.writeCount() != 0 || spy.getCount() != 0 {
		t.Fatalf("expected zero cache operations on validation failure, got writes=%d gets=%d", spy.writeCount(), spy.getCount())
	}
}

func TestAgentCachePresenceKeyTTLAndLifecycle(t *testing.T) {
	t.Run("SetPresence stores expected key, 10m TTL, and UTC timestamp", func(t *testing.T) {
		client, spy := newAgentCacheTestApp(t)
		ctx := client.Context()
		var agentCache AgentCache

		loc := time.FixedZone("UTC-5", -5*3600)
		customActive := time.Date(2026, 12, 22, 10, 15, 0, 0, loc)

		err := agentCache.SetPresence(ctx, 42, 7, AgentPresence{
			TenantID:     999,
			UserID:       888,
			Availability: "away",
			LastActiveAt: customActive,
		})
		if err != nil {
			t.Fatalf("SetPresence failed: %v", err)
		}

		write, ok := spy.lastWrite()
		if !ok {
			t.Fatal("expected cache write")
		}
		if write.op != "put" || write.key != "tenant:42:agent:7" || write.ttl != 10*time.Minute {
			t.Fatalf("unexpected cache write: %+v", write)
		}

		got, found, err := agentCache.GetPresence(ctx, 42, 7)
		if err != nil {
			t.Fatalf("GetPresence failed: %v", err)
		}
		if !found {
			t.Fatal("expected presence to be found")
		}
		if got.TenantID != 42 || got.UserID != 7 || got.Availability != "away" {
			t.Fatalf("unexpected presence payload: %+v", got)
		}
		if got.LastActiveAt.Location() != time.UTC || !got.LastActiveAt.Equal(customActive) {
			t.Fatalf("expected UTC LastActiveAt equal to %v, got %v (%v)", customActive, got.LastActiveAt, got.LastActiveAt.Location())
		}
	})

	t.Run("SetPresence defaults zero LastActiveAt to clock now and expires after 10m", func(t *testing.T) {
		client, _ := newAgentCacheTestApp(t)
		ctx := client.Context()
		var agentCache AgentCache

		expectedNow := client.Now().UTC()
		if err := agentCache.SetPresence(ctx, 10, 20, AgentPresence{Availability: "online"}); err != nil {
			t.Fatalf("SetPresence failed: %v", err)
		}

		got, found, err := agentCache.GetPresence(ctx, 10, 20)
		if err != nil || !found {
			t.Fatalf("expected presence hit, found=%v err=%v", found, err)
		}
		if !got.LastActiveAt.Equal(expectedNow) || got.LastActiveAt.Location() != time.UTC {
			t.Fatalf("expected default LastActiveAt %v UTC, got %v", expectedNow, got.LastActiveAt)
		}

		client.Travel(9*time.Minute + 59*time.Second)
		if _, found, err := agentCache.GetPresence(ctx, 10, 20); err != nil || !found {
			t.Fatalf("expected presence still live at 9m59s, found=%v err=%v", found, err)
		}

		client.Travel(time.Second)
		if _, found, err := agentCache.GetPresence(ctx, 10, 20); err != nil || found {
			t.Fatalf("expected presence expired at 10m, found=%v err=%v", found, err)
		}
	})

	t.Run("TouchPresence refreshes 10m TTL and returns false when missing", func(t *testing.T) {
		client, spy := newAgentCacheTestApp(t)
		ctx := client.Context()
		var agentCache AgentCache

		touched, err := agentCache.TouchPresence(ctx, 5, 9)
		if err != nil || touched {
			t.Fatalf("expected TouchPresence on missing key to return false, nil; got %v, %v", touched, err)
		}

		if err := agentCache.SetPresence(ctx, 5, 9, AgentPresence{Availability: "offline"}); err != nil {
			t.Fatalf("SetPresence failed: %v", err)
		}

		client.Travel(8 * time.Minute)
		touched, err = agentCache.TouchPresence(ctx, 5, 9)
		if err != nil || !touched {
			t.Fatalf("expected TouchPresence to succeed, got %v, %v", touched, err)
		}

		write, ok := spy.lastWrite()
		if !ok || write.op != "cas" || write.key != "tenant:5:agent:9" || write.ttl != 10*time.Minute {
			t.Fatalf("unexpected TouchPresence write: %+v (ok=%v)", write, ok)
		}

		// 9 minutes after touch (17 minutes total): still alive because TTL reset to 10m.
		client.Travel(9 * time.Minute)
		if _, found, err := agentCache.GetPresence(ctx, 5, 9); err != nil || !found {
			t.Fatalf("expected touched presence to remain live at +9m, found=%v err=%v", found, err)
		}

		// 10 minutes after touch: expired.
		client.Travel(time.Minute)
		if _, found, err := agentCache.GetPresence(ctx, 5, 9); err != nil || found {
			t.Fatalf("expected touched presence to expire at +10m, found=%v err=%v", found, err)
		}
	})

	t.Run("ForgetPresence removes only targeted tenant and user key", func(t *testing.T) {
		client, _ := newAgentCacheTestApp(t)
		ctx := client.Context()
		var agentCache AgentCache

		if err := agentCache.SetPresence(ctx, 1, 7, AgentPresence{Availability: "online"}); err != nil {
			t.Fatal(err)
		}
		if err := agentCache.SetPresence(ctx, 2, 7, AgentPresence{Availability: "away"}); err != nil {
			t.Fatal(err)
		}

		if err := agentCache.ForgetPresence(ctx, 1, 7); err != nil {
			t.Fatalf("ForgetPresence failed: %v", err)
		}

		if _, found, err := agentCache.GetPresence(ctx, 1, 7); err != nil || found {
			t.Fatalf("expected tenant 1 presence forgotten, found=%v err=%v", found, err)
		}
		if got, found, err := agentCache.GetPresence(ctx, 2, 7); err != nil || !found || got.Availability != "away" {
			t.Fatalf("expected tenant 2 presence untouched, got=%+v found=%v err=%v", got, found, err)
		}
	})
}

func TestAgentCachePresenceTenantIsolationAndGetMany(t *testing.T) {
	client, spy := newAgentCacheTestApp(t)
	ctx := client.Context()
	var agentCache AgentCache

	empty, err := agentCache.GetManyPresence(ctx, 42, nil)
	if err != nil {
		t.Fatalf("GetManyPresence empty failed: %v", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Fatalf("expected non-nil empty map, got %#v", empty)
	}
	if spy.getCount() != 0 {
		t.Fatalf("expected no cache reads for empty userIDs, got %d", spy.getCount())
	}

	if err := agentCache.SetPresence(ctx, 42, 1, AgentPresence{Availability: "online"}); err != nil {
		t.Fatal(err)
	}
	if err := agentCache.SetPresence(ctx, 42, 2, AgentPresence{Availability: "away"}); err != nil {
		t.Fatal(err)
	}
	// Poison keys with mismatched tenant/user metadata to verify guard.
	if err := cache.Put(ctx, agentCache.PresenceKey(42, 3), AgentPresence{
		TenantID:     99,
		UserID:       3,
		Availability: "online",
		LastActiveAt: client.Now().UTC(),
	}, AgentPresenceTTL); err != nil {
		t.Fatal(err)
	}
	if err := cache.Put(ctx, agentCache.PresenceKey(42, 5), AgentPresence{
		TenantID:     42,
		UserID:       99,
		Availability: "online",
		LastActiveAt: client.Now().UTC(),
	}, AgentPresenceTTL); err != nil {
		t.Fatal(err)
	}

	if _, found, err := agentCache.GetPresence(ctx, 42, 3); err != nil || found {
		t.Fatalf("expected mismatched tenant payload to be rejected, found=%v err=%v", found, err)
	}
	if _, found, err := agentCache.GetPresence(ctx, 42, 5); err != nil || found {
		t.Fatalf("expected mismatched user payload to be rejected, found=%v err=%v", found, err)
	}

	getsBefore := spy.getCount()
	gotMany, err := agentCache.GetManyPresence(ctx, 42, []int64{1, 1, 2, 3, 4, 5})
	if err != nil {
		t.Fatalf("GetManyPresence failed: %v", err)
	}
	if got := spy.getCount() - getsBefore; got != 5 {
		t.Fatalf("expected 5 deduplicated cache reads, got %d", got)
	}
	if len(gotMany) != 2 {
		t.Fatalf("expected 2 valid presences, got %d: %+v", len(gotMany), gotMany)
	}
	if gotMany[1].Availability != "online" || gotMany[2].Availability != "away" {
		t.Fatalf("unexpected GetManyPresence values: %+v", gotMany)
	}
}

func TestAgentCacheLastActiveDebounceKeyTTLAndLifecycle(t *testing.T) {
	client, spy := newAgentCacheTestApp(t)
	ctx := client.Context()
	var agentCache AgentCache

	if err := agentCache.SetPresence(ctx, 42, 7, AgentPresence{Availability: "online"}); err != nil {
		t.Fatal(err)
	}

	debounced, err := agentCache.IsLastActiveDebounced(ctx, 42, 7)
	if err != nil || debounced {
		t.Fatalf("expected initial debounce state false, got %v, %v", debounced, err)
	}

	acquired, err := agentCache.AcquireLastActiveDebounce(ctx, 42, 7)
	if err != nil || !acquired {
		t.Fatalf("expected first AcquireLastActiveDebounce to succeed, got %v, %v", acquired, err)
	}

	write, ok := spy.lastWrite()
	if !ok || write.op != "cas" || write.key != "tenant:42:agent:7:last_active_debounce" || write.ttl != 30*time.Second {
		t.Fatalf("unexpected debounce cache write: %+v (ok=%v)", write, ok)
	}

	// Same user in a different tenant is independent.
	otherAcquired, err := agentCache.AcquireLastActiveDebounce(ctx, 43, 7)
	if err != nil || !otherAcquired {
		t.Fatalf("expected separate tenant debounce acquire to succeed, got %v, %v", otherAcquired, err)
	}

	client.Travel(29 * time.Second)
	if debounced, err := agentCache.IsLastActiveDebounced(ctx, 42, 7); err != nil || !debounced {
		t.Fatalf("expected still debounced at 29s, got %v, %v", debounced, err)
	}
	if acquired, err := agentCache.AcquireLastActiveDebounce(ctx, 42, 7); err != nil || acquired {
		t.Fatalf("expected acquire blocked while debounced, got %v, %v", acquired, err)
	}

	client.Travel(time.Second)
	if debounced, err := agentCache.IsLastActiveDebounced(ctx, 42, 7); err != nil || debounced {
		t.Fatalf("expected debounce expired at 30s, got %v, %v", debounced, err)
	}

	reacquired, err := agentCache.AcquireLastActiveDebounce(ctx, 42, 7)
	if err != nil || !reacquired {
		t.Fatalf("expected acquire to succeed after 30s expiration, got %v, %v", reacquired, err)
	}

	if err := agentCache.ForgetLastActiveDebounce(ctx, 42, 7); err != nil {
		t.Fatalf("ForgetLastActiveDebounce failed: %v", err)
	}
	if debounced, err := agentCache.IsLastActiveDebounced(ctx, 42, 7); err != nil || debounced {
		t.Fatalf("expected debounce cleared after forget, got %v, %v", debounced, err)
	}
	if _, found, err := agentCache.GetPresence(ctx, 42, 7); err != nil || !found {
		t.Fatalf("expected presence key unaffected by ForgetLastActiveDebounce, found=%v err=%v", found, err)
	}
}
