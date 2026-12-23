package feature_test

import (
	"os"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/redis"

	"app/services"
	"app/tests"
)

func TestAgentCacheKeyFormatsAndTTLs(t *testing.T) {
	var ac services.AgentCache

	if got, want := ac.PresenceKey(7, 42), "tenant:7:agent:42"; got != want {
		t.Fatalf("PresenceKey = %q, want %q", got, want)
	}
	if got, want := ac.LastActiveDebounceKey(7, 42), "tenant:7:agent:42:last_active_debounce"; got != want {
		t.Fatalf("LastActiveDebounceKey = %q, want %q", got, want)
	}
	if services.AgentPresenceTTL != 10*time.Minute {
		t.Fatalf("AgentPresenceTTL = %v, want 10m", services.AgentPresenceTTL)
	}
	if services.LastActiveDebounceTTL != 30*time.Second {
		t.Fatalf("LastActiveDebounceTTL = %v, want 30s", services.LastActiveDebounceTTL)
	}
}

func TestAgentCachePresenceLifecycleAndTenantIsolation(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	var ac services.AgentCache

	if err := ac.SetPresence(ctx, 1, 42, services.AgentPresence{Availability: "online"}); err != nil {
		t.Fatalf("SetPresence tenant 1 failed: %v", err)
	}
	if err := ac.SetPresence(ctx, 2, 42, services.AgentPresence{Availability: "away"}); err != nil {
		t.Fatalf("SetPresence tenant 2 failed: %v", err)
	}

	p1, ok, err := ac.GetPresence(ctx, 1, 42)
	if err != nil || !ok {
		t.Fatalf("GetPresence tenant 1 failed: ok=%v err=%v", ok, err)
	}
	if p1.TenantID != 1 || p1.UserID != 42 || p1.Availability != "online" || p1.LastActiveAt.IsZero() {
		t.Fatalf("unexpected tenant 1 presence: %+v", p1)
	}

	p2, ok, err := ac.GetPresence(ctx, 2, 42)
	if err != nil || !ok {
		t.Fatalf("GetPresence tenant 2 failed: ok=%v err=%v", ok, err)
	}
	if p2.TenantID != 2 || p2.UserID != 42 || p2.Availability != "away" {
		t.Fatalf("unexpected tenant 2 presence: %+v", p2)
	}

	if err := ac.SetPresence(ctx, 1, 99, services.AgentPresence{Availability: "offline"}); err != nil {
		t.Fatalf("SetPresence tenant 1 user 99 failed: %v", err)
	}
	many, err := ac.GetManyPresence(ctx, 1, []int64{42, 99, 42, 1000})
	if err != nil {
		t.Fatalf("GetManyPresence failed: %v", err)
	}
	if len(many) != 2 || many[42].Availability != "online" || many[99].Availability != "offline" {
		t.Fatalf("unexpected GetManyPresence result: %+v", many)
	}

	// Touch refreshes the 10-minute TTL after 6 minutes so it survives past the original window.
	client.Travel(6 * time.Minute)
	touched, err := ac.TouchPresence(ctx, 1, 42)
	if err != nil || !touched {
		t.Fatalf("TouchPresence failed: touched=%v err=%v", touched, err)
	}

	client.Travel(5 * time.Minute)
	if _, ok, err := ac.GetPresence(ctx, 1, 42); err != nil || !ok {
		t.Fatalf("expected touched presence to stay alive, ok=%v err=%v", ok, err)
	}
	if _, ok, err := ac.GetPresence(ctx, 2, 42); err != nil || ok {
		t.Fatalf("expected untouched tenant 2 presence to expire after 11m, ok=%v err=%v", ok, err)
	}

	client.Travel(11 * time.Minute)
	if _, ok, err := ac.GetPresence(ctx, 1, 42); err != nil || ok {
		t.Fatalf("expected presence to expire after 10m without touch, ok=%v err=%v", ok, err)
	}

	if err := ac.SetPresence(ctx, 1, 42, services.AgentPresence{Availability: "online"}); err != nil {
		t.Fatalf("SetPresence failed: %v", err)
	}
	if err := ac.ForgetPresence(ctx, 1, 42); err != nil {
		t.Fatalf("ForgetPresence failed: %v", err)
	}
	if _, ok, err := ac.GetPresence(ctx, 1, 42); err != nil || ok {
		t.Fatalf("expected forgotten presence to be absent, ok=%v err=%v", ok, err)
	}
}

func TestAgentCacheLastActiveDebounceAndTenantIsolation(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	var ac services.AgentCache

	acquired, err := ac.AcquireLastActiveDebounce(ctx, 1, 42)
	if err != nil || !acquired {
		t.Fatalf("first AcquireLastActiveDebounce failed: acquired=%v err=%v", acquired, err)
	}

	// Second attempt within 30s for the same tenant+user is throttled.
	acquired, err = ac.AcquireLastActiveDebounce(ctx, 1, 42)
	if err != nil || acquired {
		t.Fatalf("expected throttled AcquireLastActiveDebounce=false, got acquired=%v err=%v", acquired, err)
	}

	debounced, err := ac.IsLastActiveDebounced(ctx, 1, 42)
	if err != nil || !debounced {
		t.Fatalf("expected IsLastActiveDebounced=true, got %v (err=%v)", debounced, err)
	}

	// Same user in a different tenant has an independent debounce key.
	otherTenantAcquired, err := ac.AcquireLastActiveDebounce(ctx, 2, 42)
	if err != nil || !otherTenantAcquired {
		t.Fatalf("expected tenant 2 debounce acquisition to succeed independently, acquired=%v err=%v", otherTenantAcquired, err)
	}

	// After 30s TTL elapses, debounce can be acquired again.
	client.Travel(31 * time.Second)
	debounced, err = ac.IsLastActiveDebounced(ctx, 1, 42)
	if err != nil || debounced {
		t.Fatalf("expected debounce to expire after 31s, debounced=%v err=%v", debounced, err)
	}
	acquired, err = ac.AcquireLastActiveDebounce(ctx, 1, 42)
	if err != nil || !acquired {
		t.Fatalf("expected AcquireLastActiveDebounce to succeed after expiry, acquired=%v err=%v", acquired, err)
	}

	if err := ac.ForgetLastActiveDebounce(ctx, 1, 42); err != nil {
		t.Fatalf("ForgetLastActiveDebounce failed: %v", err)
	}
	debounced, err = ac.IsLastActiveDebounced(ctx, 1, 42)
	if err != nil || debounced {
		t.Fatalf("expected forgotten debounce to be absent, debounced=%v err=%v", debounced, err)
	}
}

func TestAgentCacheValidatesInputs(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	var ac services.AgentCache

	if err := ac.SetPresence(ctx, 0, 1, services.AgentPresence{Availability: "online"}); err == nil {
		t.Error("expected error for non-positive tenantID in SetPresence")
	}
	if err := ac.SetPresence(ctx, 1, 0, services.AgentPresence{Availability: "online"}); err == nil {
		t.Error("expected error for non-positive userID in SetPresence")
	}
	if err := ac.SetPresence(ctx, 1, 1, services.AgentPresence{Availability: "busy"}); err == nil {
		t.Error("expected error for invalid availability")
	}
	if _, _, err := ac.GetPresence(ctx, -1, 1); err == nil {
		t.Error("expected error for non-positive tenantID in GetPresence")
	}
	if _, err := ac.GetManyPresence(ctx, 0, []int64{1}); err == nil {
		t.Error("expected error for non-positive tenantID in GetManyPresence")
	}
	if _, err := ac.GetManyPresence(ctx, 1, []int64{1, -5}); err == nil {
		t.Error("expected error for non-positive userID in GetManyPresence")
	}
	if _, err := ac.TouchPresence(ctx, 1, 0); err == nil {
		t.Error("expected error for non-positive userID in TouchPresence")
	}
	if err := ac.ForgetPresence(ctx, 0, 1); err == nil {
		t.Error("expected error for non-positive tenantID in ForgetPresence")
	}
	if _, err := ac.AcquireLastActiveDebounce(ctx, 0, 1); err == nil {
		t.Error("expected error for non-positive tenantID in AcquireLastActiveDebounce")
	}
	if _, err := ac.IsLastActiveDebounced(ctx, 1, 0); err == nil {
		t.Error("expected error for non-positive userID in IsLastActiveDebounced")
	}
	if err := ac.ForgetLastActiveDebounce(ctx, 1, -1); err == nil {
		t.Error("expected error for non-positive userID in ForgetLastActiveDebounce")
	}
}

func TestAgentCacheRedisStoreIntegration(t *testing.T) {
	redisURL := os.Getenv("REDIS_URL")
	if redisURL == "" {
		redisURL = "redis://127.0.0.1:6379"
	}

	cfg := laraveltest.Config()
	cfg.Cache.Store = "redis"
	cfg.Cache.Prefix = "agentcache_" + strings.NewReplacer("/", "_", " ", "_").Replace(t.Name()) + "_"
	cfg.Redis.Connections["cache"] = config.RedisConnection{URL: redisURL, DB: 11}
	cfg.Redis.Connections["default"] = config.RedisConnection{URL: redisURL, DB: 10}

	client := laraveltest.New(t, laravel.Options{Config: cfg})
	ctx := client.Context()

	cacheRDB := redis.Connection(ctx, "cache")
	if err := cacheRDB.Ping(t.Context()).Err(); err != nil {
		t.Skipf("redis unavailable: %v", err)
	}

	cleanup := func() {
		if keys := cacheRDB.Keys(t.Context(), cfg.Cache.Prefix+"*").Val(); len(keys) > 0 {
			cacheRDB.Del(t.Context(), keys...)
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	var ac services.AgentCache
	if err := ac.SetPresence(ctx, 15, 88, services.AgentPresence{Availability: "online"}); err != nil {
		t.Fatalf("SetPresence on redis failed: %v", err)
	}

	presenceRedisKey := cfg.Cache.Prefix + "tenant:15:agent:88"
	presenceTTL, err := cacheRDB.TTL(t.Context(), presenceRedisKey).Result()
	if err != nil {
		t.Fatalf("TTL %q: %v", presenceRedisKey, err)
	}
	if presenceTTL <= 9*time.Minute || presenceTTL > 10*time.Minute {
		t.Fatalf("expected presence TTL ~10m, got %v", presenceTTL)
	}

	acquired, err := ac.AcquireLastActiveDebounce(ctx, 15, 88)
	if err != nil || !acquired {
		t.Fatalf("first AcquireLastActiveDebounce on redis failed: acquired=%v err=%v", acquired, err)
	}
	acquiredAgain, err := ac.AcquireLastActiveDebounce(ctx, 15, 88)
	if err != nil || acquiredAgain {
		t.Fatalf("expected second AcquireLastActiveDebounce on redis to return false, got %v (%v)", acquiredAgain, err)
	}

	debounceRedisKey := cfg.Cache.Prefix + "tenant:15:agent:88:last_active_debounce"
	debounceTTL, err := cacheRDB.TTL(t.Context(), debounceRedisKey).Result()
	if err != nil {
		t.Fatalf("TTL %q: %v", debounceRedisKey, err)
	}
	if debounceTTL <= 20*time.Second || debounceTTL > 30*time.Second {
		t.Fatalf("expected debounce TTL ~30s, got %v", debounceTTL)
	}
}
