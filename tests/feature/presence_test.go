package feature_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	laravel "go.laravel.com"
	"go.laravel.com/broadcasttest"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"
	"go.laravel.com/redis"
	"go.laravel.com/routing"
	"go.laravel.com/urls"
	"go.laravel.com/web"

	"app/handlers/presence"
	"app/jobs"
	"app/middleware"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

func newPresenceTestClient(t *testing.T, extra ...laraveltest.Option) (*laraveltest.Client, *miniredis.Miniredis) {
	t.Helper()

	mr := miniredis.RunT(t)
	opts := append([]laraveltest.Option{
		laraveltest.Env(map[string]string{
			"REDIS_URL": "redis://" + mr.Addr(),
		}),
	}, extra...)

	return tests.New(t, opts...), mr
}

func grantPresenceRuntimePrivileges(t *testing.T, ctx context.Context) {
	t.Helper()

	for _, stmt := range []string{
		"GRANT USAGE ON SCHEMA public TO krm_app",
		"GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO krm_app",
		"GRANT SELECT ON users, tenants, agents TO krm_app",
		"GRANT SELECT, UPDATE ON tenant_users TO krm_app",
		"SET LOCAL ROLE krm_app",
	} {
		if _, err := db.Exec(ctx, stmt); err != nil {
			t.Fatalf("execute (%s): %v", stmt, err)
		}
	}
}

func seedPresenceAgent(t *testing.T, ctx context.Context, tenantID, userID int64, agentUUID, name string) models.Agent {
	t.Helper()

	var agent models.Agent
	if err := (services.TenantContext{}).WithTenantTx(ctx, tenantID, userID, func(txCtx context.Context) error {
		agent = models.Agent{
			TenantID:    tenantID,
			UUID:        agentUUID,
			Kind:        models.AgentKindHuman,
			UserID:      &userID,
			DisplayName: name,
			IsActive:    true,
		}
		return model.Create(txCtx, &agent)
	}); err != nil {
		t.Fatalf("seed presence agent: %v", err)
	}

	return agent
}

func loadPresenceMembership(t *testing.T, ctx context.Context, tenantID, userID int64) models.TenantUser {
	t.Helper()

	var member models.TenantUser
	if err := (services.TenantContext{}).WithTenantTx(ctx, tenantID, userID, func(txCtx context.Context) error {
		var err error
		member, err = model.Query[models.TenantUser]().
			WhereEq("tenant_id", tenantID).
			WhereEq("user_id", userID).
			First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("load presence membership: %v", err)
	}

	return member
}

func TestPresenceRoutesRequireAuthActiveTenantAndCSRF(t *testing.T) {
	client, _ := newPresenceTestClient(t, laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
		origWeb := options.Routes.Web
		options.Routes.Web = func(route *routing.Router, cfg *config.Config) {
			if origWeb != nil {
				origWeb(route, cfg)
			}
			route.Get("/probe-presence-route-names", func(r *web.Request) *web.Response {
				hb, err := urls.Route(r, "presence.heartbeat")
				if err != nil {
					return web.Fail(err)
				}
				dc, err := urls.Route(r, "presence.disconnect")
				if err != nil {
					return web.Fail(err)
				}

				return web.JSON(map[string]string{
					"heartbeat":  hb,
					"disconnect": dc,
				})
			})
		}
	}))

	client.Get("/probe-presence-route-names").
		AssertOK().
		AssertJSONPath("heartbeat", "http://example.com/presence/heartbeat").
		AssertJSONPath("disconnect", "http://example.com/presence/disconnect")

	ctx := client.Context()
	user := seedDashboardUser(t, client, "Presence Auth User", "presence-auth@example.test")
	otherUser := seedDashboardUser(t, client, "Presence Other User", "presence-other@example.test")
	inactiveTenant := seedDashboardTenant(t, ctx, "Inactive Presence", "inactive-pres", "#111111", "#222222", nil, false)
	otherTenant := seedDashboardTenant(t, ctx, "Other Presence", "other-pres", "#333333", "#444444", nil, true)
	seedDashboardMembership(t, ctx, inactiveTenant.ID, user.ID, "agent", "offline", nil)
	seedDashboardMembership(t, ctx, otherTenant.ID, otherUser.ID, "agent", "online", nil)

	for _, path := range []string{"/presence/heartbeat", "/presence/disconnect"} {
		client.WithoutRedirects().Post(path, nil).AssertRedirect("/login")
		client.WithoutRedirects().ActingAs(&user).Post(path, nil).AssertRedirect("/login")
		client.WithHeader("Sec-Fetch-Site", "cross-site").Post(path, nil).AssertStatus(http.StatusForbidden)

		for _, forbiddenTenantID := range []int64{inactiveTenant.ID, otherTenant.ID} {
			client.WithoutRedirects().
				ActingAs(&user).
				WithSession(map[string]any{middleware.ActiveTenantSessionKey: forbiddenTenantID}).
				PostJSON(path, map[string]any{"socket_id": "sock-blocked"}).
				AssertRedirect("/login")
		}
	}
}

func TestPresenceHeartbeatRefreshesZSETMarksOnlineDebouncesLastActiveAndIgnoresUntrustedIdentity(t *testing.T) {
	client, _ := newPresenceTestClient(t)
	ctx := client.Context()
	broadcasts := broadcasttest.New(client)

	now := time.Date(2026, 12, 23, 22, 0, 0, 0, time.UTC)
	client.TravelTo(now)

	user := seedDashboardUser(t, client, "Heartbeat Agent", "hb-agent@example.test")
	otherUser := seedDashboardUser(t, client, "Other Tenant Agent", "hb-other@example.test")
	tenantA := seedDashboardTenant(t, ctx, "Tenant A", "hb-tenant-a", "#111111", "#222222", nil, true)
	tenantB := seedDashboardTenant(t, ctx, "Tenant B", "hb-tenant-b", "#333333", "#444444", nil, true)

	seedDashboardMembership(t, ctx, tenantA.ID, user.ID, "agent", "offline", nil)
	seedDashboardMembership(t, ctx, tenantB.ID, user.ID, "agent", "offline", nil)
	seedDashboardMembership(t, ctx, tenantB.ID, otherUser.ID, "agent", "offline", nil)
	agentA := seedPresenceAgent(t, ctx, tenantA.ID, user.ID, "91000000-0000-4000-8000-000000000001", "Heartbeat Agent")

	// Seed an expired socket to confirm Heartbeat purges stale entries.
	socketsKeyA := ws.AgentSocketsKey(tenantA.ID, user.ID)
	if err := redis.From(ctx).ZAdd(ctx, socketsKeyA, redis.Z{
		Score:  float64(now.Add(-5 * time.Second).UnixMilli()),
		Member: "sock-expired",
	}).Err(); err != nil {
		t.Fatalf("seed expired socket: %v", err)
	}

	grantPresenceRuntimePrivileges(t, ctx)

	authedA := client.WithoutRedirects().
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenantA.ID})

	// Missing or invalid socket_id returns 422 without modifying DB or Redis.
	for _, invalidPayload := range []map[string]any{
		{},
		{"socket_id": ""},
		{"socket_id": "   "},
		{"socket_id": strings.Repeat("x", 256)},
	} {
		authedA.PostJSON("/presence/heartbeat", invalidPayload).AssertStatus(http.StatusUnprocessableEntity)
	}
	broadcasts.AssertNothingBroadcasted()

	// First heartbeat transitions offline -> online, sets last_active_at, ignores untrusted tenant/user IDs, and broadcasts AvailabilityUpdated.
	res1 := authedA.PostJSON("/presence/heartbeat", map[string]any{
		"socket_id":  "sock-tab-1",
		"tenant_id":  tenantB.ID,
		"user_id":    otherUser.ID,
		"agent_uuid": "99999999-9999-4999-8999-999999999999",
	})
	res1.AssertOK()
	if ct := res1.Header.Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("heartbeat Content-Type = %q, want application/json", ct)
	}

	var respBody map[string]any
	if err := json.Unmarshal([]byte(res1.Body), &respBody); err != nil {
		t.Fatalf("unmarshal heartbeat response: %v", err)
	}
	if respBody["availability"] != "online" {
		t.Fatalf("response availability = %v, want online", respBody["availability"])
	}
	if _, hasTenantID := respBody["tenant_id"]; hasTenantID {
		t.Fatal("heartbeat response must not expose tenant_id")
	}
	if _, hasUserID := respBody["user_id"]; hasUserID {
		t.Fatal("heartbeat response must not expose user_id")
	}

	memberA := loadPresenceMembership(t, ctx, tenantA.ID, user.ID)
	if memberA.Availability != "online" {
		t.Fatalf("memberA availability = %q, want online", memberA.Availability)
	}
	if memberA.LastActiveAt == nil || !memberA.LastActiveAt.UTC().Equal(now) {
		t.Fatalf("memberA last_active_at = %v, want %v", memberA.LastActiveAt, now)
	}

	// Untrusted tenant_id / user_id in payload must not affect Tenant B or otherUser.
	memberBUser := loadPresenceMembership(t, ctx, tenantB.ID, user.ID)
	if memberBUser.Availability != "offline" || memberBUser.LastActiveAt != nil {
		t.Fatalf("expected tenantB membership untouched, got %+v", memberBUser)
	}
	memberBOther := loadPresenceMembership(t, ctx, tenantB.ID, otherUser.ID)
	if memberBOther.Availability != "offline" || memberBOther.LastActiveAt != nil {
		t.Fatalf("expected otherUser membership untouched, got %+v", memberBOther)
	}

	// Expired socket was purged and sock-tab-1 has score now + 90s.
	entries, err := redis.From(ctx).ZRangeWithScores(ctx, socketsKeyA, 0, -1).Result()
	if err != nil {
		t.Fatalf("zrangewithscores: %v", err)
	}
	if len(entries) != 1 || entries[0].Member != "sock-tab-1" {
		t.Fatalf("unexpected ZSET entries after first heartbeat: %+v", entries)
	}
	wantScore1 := float64(now.Add(ws.SocketPresenceTTL).UnixMilli())
	if math.Abs(entries[0].Score-wantScore1) > 1 {
		t.Fatalf("sock-tab-1 score = %.0f, want %.0f", entries[0].Score, wantScore1)
	}

	broadcasts.AssertBroadcastedTimes[ws.AvailabilityUpdated](1)
	broadcasts.AssertBroadcasted(func(ev ws.AvailabilityUpdated, b broadcasttest.Broadcast) bool {
		return len(b.Channels) == 1 &&
			b.Channels[0].String() == "private-tenant."+tenantA.UUID+".inboxes" &&
			ev.TenantUUID == tenantA.UUID &&
			ev.Availability == "online" &&
			ev.AgentUUID != nil && *ev.AgentUUID == agentA.UUID
	})

	// Second heartbeat within 30s debounce window refreshes ZSET score but keeps last_active_at debounced and emits no duplicate broadcast.
	t1 := now.Add(15 * time.Second)
	client.TravelTo(t1)
	authedA.PostJSON("/presence/heartbeat", map[string]any{
		"socket_id": "sock-tab-1",
	}).AssertOK()

	memberAAfterDebounce := loadPresenceMembership(t, ctx, tenantA.ID, user.ID)
	if memberAAfterDebounce.LastActiveAt == nil || !memberAAfterDebounce.LastActiveAt.UTC().Equal(now) {
		t.Fatalf("expected last_active_at debounced at %v, got %v", now, memberAAfterDebounce.LastActiveAt)
	}

	scoreAfterDebounce, err := redis.From(ctx).ZScore(ctx, socketsKeyA, "sock-tab-1").Result()
	if err != nil {
		t.Fatalf("zscore after debounce: %v", err)
	}
	wantScore2 := float64(t1.Add(ws.SocketPresenceTTL).UnixMilli())
	if math.Abs(scoreAfterDebounce-wantScore2) > 1 {
		t.Fatalf("sock-tab-1 score = %.0f, want %.0f", scoreAfterDebounce, wantScore2)
	}
	broadcasts.AssertBroadcastedTimes[ws.AvailabilityUpdated](1)

	// Heartbeat after 30s debounce expiry updates last_active_at again.
	t2 := now.Add(31 * time.Second)
	client.TravelTo(t2)
	authedA.PostJSON("/presence/heartbeat", map[string]any{
		"socket_id": "sock-tab-1",
	}).AssertOK()

	memberAAfterWindow := loadPresenceMembership(t, ctx, tenantA.ID, user.ID)
	if memberAAfterWindow.LastActiveAt == nil || !memberAAfterWindow.LastActiveAt.UTC().Equal(t2) {
		t.Fatalf("expected last_active_at updated to %v after debounce expiry, got %v", t2, memberAAfterWindow.LastActiveAt)
	}
	broadcasts.AssertBroadcastedTimes[ws.AvailabilityUpdated](1)

	// Tenant B member without an agents row transitions offline -> online cleanly and omits agent_uuid in broadcast.
	authedB := client.WithoutRedirects().
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenantB.ID})

	authedB.PostJSON("/presence/heartbeat", map[string]any{
		"socket_id": "sock-tenant-b",
	}).AssertOK()

	memberB := loadPresenceMembership(t, ctx, tenantB.ID, user.ID)
	if memberB.Availability != "online" {
		t.Fatalf("memberB availability = %q, want online", memberB.Availability)
	}

	recorded := broadcasts.Named(ws.EventAvailabilityUpdated)
	if len(recorded) != 2 {
		t.Fatalf("got %d availability broadcasts, want 2", len(recorded))
	}
	var payloadB map[string]any
	if err := json.Unmarshal(recorded[1].Data, &payloadB); err != nil {
		t.Fatalf("unmarshal tenant B broadcast: %v", err)
	}
	if payloadB["tenant_uuid"] != tenantB.UUID || payloadB["availability"] != "online" {
		t.Fatalf("unexpected tenant B broadcast payload: %+v", payloadB)
	}
	if val, exists := payloadB["agent_uuid"]; exists && val != nil {
		t.Fatalf("expected agent_uuid omitted/null for member without agent row, got %v", val)
	}
}

func TestPresenceDisconnectHandlesMultiSocketPurgesExpiredAndDispatchesDelayedOfflineJobAfterCommit(t *testing.T) {
	t.Run("multi-socket disconnect skips job until last active socket disconnects and supports members without agent rows", func(t *testing.T) {
		client, _ := newPresenceTestClient(t)
		ctx := client.Context()
		queued := queuetest.New(client)

		now := time.Date(2026, 12, 23, 22, 30, 0, 0, time.UTC)
		client.TravelTo(now)

		userWithAgent := seedDashboardUser(t, client, "Disconnect Agent", "dc-agent@example.test")
		userNoAgent := seedDashboardUser(t, client, "Disconnect Member", "dc-member@example.test")
		tenant := seedDashboardTenant(t, ctx, "Disconnect Tenant", "dc-tenant", "#111111", "#222222", nil, true)

		seedDashboardMembership(t, ctx, tenant.ID, userWithAgent.ID, "agent", "online", &now)
		seedDashboardMembership(t, ctx, tenant.ID, userNoAgent.ID, "admin", "online", &now)
		agent := seedPresenceAgent(t, ctx, tenant.ID, userWithAgent.ID, "92000000-0000-4000-8000-000000000001", "Disconnect Agent")

		socketsKey := ws.AgentSocketsKey(tenant.ID, userWithAgent.ID)
		for _, entry := range []redis.Z{
			{Score: float64(now.Add(-2 * time.Second).UnixMilli()), Member: "sock-stale"},
			{Score: float64(now.Add(60 * time.Second).UnixMilli()), Member: "sock-1"},
			{Score: float64(now.Add(75 * time.Second).UnixMilli()), Member: "sock-2"},
		} {
			if err := redis.From(ctx).ZAdd(ctx, socketsKey, entry).Err(); err != nil {
				t.Fatalf("seed socket %v: %v", entry.Member, err)
			}
		}

		grantPresenceRuntimePrivileges(t, ctx)

		authedAgent := client.WithoutRedirects().
			ActingAs(&userWithAgent).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})

		// Validation error on missing/empty socket_id.
		authedAgent.PostJSON("/presence/disconnect", map[string]any{}).AssertStatus(http.StatusUnprocessableEntity)
		queued.AssertNothingPushed()

		// Disconnecting sock-1 purges sock-stale, keeps sock-2, and does NOT dispatch CheckAgentOfflineJob.
		res1 := authedAgent.PostJSON("/presence/disconnect", map[string]any{
			"socket_id": "sock-1",
			"tenant_id": int64(99999),
			"user_id":   userNoAgent.ID,
		})
		res1.AssertOK()
		res1.AssertJSONPath("remaining_sockets", float64(1))
		res1.AssertJSONPath("offline_check_dispatched", false)

		remainingMembers, err := redis.From(ctx).ZRange(ctx, socketsKey, 0, -1).Result()
		if err != nil {
			t.Fatalf("zrange remaining sockets: %v", err)
		}
		if len(remainingMembers) != 1 || remainingMembers[0] != "sock-2" {
			t.Fatalf("remaining sockets = %v, want [sock-2]", remainingMembers)
		}
		queued.AssertNothingPushed()

		// Disconnecting last socket (sock-2) dispatches CheckAgentOfflineJob delayed by 30s with expected payload.
		res2 := authedAgent.PostJSON("/presence/disconnect", map[string]any{
			"socket_id": "sock-2",
		})
		res2.AssertOK()
		res2.AssertJSONPath("remaining_sockets", float64(0))
		res2.AssertJSONPath("offline_check_dispatched", true)

		queued.AssertPushedTimes[jobs.CheckAgentOfflineJob](1)
		queued.AssertPushed(func(job queuetest.Job[jobs.CheckAgentOfflineJob]) bool {
			return job.Delay == jobs.AgentOfflineGraceDelay &&
				job.Job.TenantID == tenant.ID &&
				job.Job.TenantUUID == tenant.UUID &&
				job.Job.UserID == userWithAgent.ID &&
				job.Job.AgentUUID != nil &&
				*job.Job.AgentUUID == agent.UUID
		})

		// Member without an agents row also dispatches CheckAgentOfflineJob with nil AgentUUID.
		authedNoAgent := client.WithoutRedirects().
			ActingAs(&userNoAgent).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})

		noAgentKey := ws.AgentSocketsKey(tenant.ID, userNoAgent.ID)
		if err := redis.From(ctx).ZAdd(ctx, noAgentKey, redis.Z{
			Score:  float64(now.Add(60 * time.Second).UnixMilli()),
			Member: "sock-no-agent",
		}).Err(); err != nil {
			t.Fatalf("seed no-agent socket: %v", err)
		}

		authedNoAgent.PostJSON("/presence/disconnect", map[string]any{
			"socket_id": "sock-no-agent",
		}).AssertOK()

		queued.AssertPushedTimes[jobs.CheckAgentOfflineJob](2)
		queued.AssertPushed(func(job queuetest.Job[jobs.CheckAgentOfflineJob]) bool {
			return job.Delay == jobs.AgentOfflineGraceDelay &&
				job.Job.TenantID == tenant.ID &&
				job.Job.TenantUUID == tenant.UUID &&
				job.Job.UserID == userNoAgent.ID &&
				job.Job.AgentUUID == nil
		})
	})

	t.Run("enqueues delayed job only after enclosing transaction commits", func(t *testing.T) {
		client, _ := newPresenceTestClient(t, laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
			origWeb := options.Routes.Web
			options.Routes.Web = func(route *routing.Router, cfg *config.Config) {
				if origWeb != nil {
					origWeb(route, cfg)
				}
				route.Middleware(middleware.TenantContextTx{}).Post("/test-presence/disconnect-abort", func(r *web.Request) *web.Response {
					res := presence.Disconnect(r)
					if res.Status >= http.StatusBadRequest {
						return res
					}
					return web.Fail(errors.New("force rollback after disconnect"))
				})
			}
		}))
		ctx := client.Context()
		queued := queuetest.New(client)

		now := time.Date(2026, 12, 23, 22, 40, 0, 0, time.UTC)
		client.TravelTo(now)

		user := seedDashboardUser(t, client, "Tx Commit Agent", "dc-tx@example.test")
		failUser := seedDashboardUser(t, client, "Tx Rollback Agent", "dc-rollback@example.test")
		tenant := seedDashboardTenant(t, ctx, "Tx Tenant", "dc-tx-tenant", "#111111", "#222222", nil, true)
		seedDashboardMembership(t, ctx, tenant.ID, user.ID, "agent", "online", &now)
		seedDashboardMembership(t, ctx, tenant.ID, failUser.ID, "agent", "online", &now)

		for _, uID := range []int64{user.ID, failUser.ID} {
			key := ws.AgentSocketsKey(tenant.ID, uID)
			if err := redis.From(ctx).ZAdd(ctx, key, redis.Z{
				Score:  float64(now.Add(60 * time.Second).UnixMilli()),
				Member: "sock-tx",
			}).Err(); err != nil {
				t.Fatalf("seed sock-tx for user %d: %v", uID, err)
			}
		}

		grantPresenceRuntimePrivileges(t, ctx)

		// Enclose a failing handler response in TenantContextTx -> rollback suppresses AfterCommit dispatch.
		client.WithoutRedirects().
			ActingAs(&failUser).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID}).
			PostJSON("/test-presence/disconnect-abort", map[string]any{"socket_id": "sock-tx"}).
			AssertStatus(http.StatusInternalServerError)

		queued.AssertNothingPushed()

		// Normal committed request enqueues after commit.
		client.WithoutRedirects().
			ActingAs(&user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID}).
			PostJSON("/presence/disconnect", map[string]any{"socket_id": "sock-tx"}).
			AssertOK()

		queued.AssertPushedTimes[jobs.CheckAgentOfflineJob](1)
	})

	t.Run("database queue round-trip marks offline after 30s unless heartbeat arrives during grace window", func(t *testing.T) {
		client, _ := newPresenceTestClient(t, laraveltest.Queue("database"))
		ctx := client.Context()
		broadcasts := broadcasttest.New(client)

		start := time.Date(2026, 12, 23, 23, 0, 0, 0, time.UTC)
		client.TravelTo(start)

		userOffline := seedDashboardUser(t, client, "Grace Expired", "grace-offline@example.test")
		userReconnect := seedDashboardUser(t, client, "Grace Reconnect", "grace-online@example.test")
		tenant := seedDashboardTenant(t, ctx, "Grace Tenant", "grace-tenant", "#111111", "#222222", nil, true)

		seedDashboardMembership(t, ctx, tenant.ID, userOffline.ID, "agent", "online", &start)
		seedDashboardMembership(t, ctx, tenant.ID, userReconnect.ID, "agent", "online", &start)
		seedPresenceAgent(t, ctx, tenant.ID, userOffline.ID, "93000000-0000-4000-8000-000000000001", "Grace Expired")

		// Seed initial sockets for both users.
		if err := ws.HeartbeatSocket(ctx, tenant.ID, userOffline.ID, "sock-drop"); err != nil {
			t.Fatalf("seed userOffline socket: %v", err)
		}
		if err := ws.HeartbeatSocket(ctx, tenant.ID, userReconnect.ID, "sock-drop-2"); err != nil {
			t.Fatalf("seed userReconnect socket: %v", err)
		}

		// Both users disconnect their only socket.
		client.WithoutRedirects().
			ActingAs(&userOffline).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID}).
			PostJSON("/presence/disconnect", map[string]any{"socket_id": "sock-drop"}).
			AssertOK()

		client.WithoutRedirects().
			ActingAs(&userReconnect).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID}).
			PostJSON("/presence/disconnect", map[string]any{"socket_id": "sock-drop-2"}).
			AssertOK()

		client.AssertDatabaseCount("jobs", 2)

		// userReconnect reconnects within the 30s grace window.
		client.Travel(10 * time.Second)
		client.WithoutRedirects().
			ActingAs(&userReconnect).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID}).
			PostJSON("/presence/heartbeat", map[string]any{"socket_id": "sock-reconnected"}).
			AssertOK()

		// Before 30s expires, queued jobs do not run.
		client.Command("queue:work --stop-when-empty").AssertSuccessful()
		client.AssertDatabaseCount("jobs", 2)

		// After the 30s grace window elapses, worker processes both jobs.
		client.Travel(21 * time.Second)
		client.Command("queue:work --stop-when-empty").AssertSuccessful()
		client.AssertDatabaseCount("jobs", 0)

		memberOffline := loadPresenceMembership(t, ctx, tenant.ID, userOffline.ID)
		if memberOffline.Availability != "offline" {
			t.Fatalf("userOffline availability = %q, want offline", memberOffline.Availability)
		}

		memberReconnect := loadPresenceMembership(t, ctx, tenant.ID, userReconnect.ID)
		if memberReconnect.Availability != "online" {
			t.Fatalf("userReconnect availability = %q, want online", memberReconnect.Availability)
		}

		broadcasts.AssertBroadcastedTimes[ws.AvailabilityUpdated](1)
	})
}
