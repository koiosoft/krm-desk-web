package presence_test

import (
	"context"
	"encoding/json/v2"
	"strconv"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"go.laravel.com/broadcasttest"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"
	"go.laravel.com/redis"
	"go.laravel.com/str"

	"app/jobs"
	"app/middleware"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

func newPresenceUnitClient(t *testing.T) (*laraveltest.Client, *miniredis.Miniredis) {
	t.Helper()

	mr := miniredis.RunT(t)
	return tests.New(t, laraveltest.Env(map[string]string{
		"REDIS_URL": "redis://" + mr.Addr(),
	})), mr
}

func seedPresenceUnitUser(t *testing.T, client *laraveltest.Client, name, email string) models.User {
	t.Helper()

	ctx := client.Context()
	hashed, err := hash.Make(ctx, "valid-password-123")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}

	userID, err := db.SelectOne[int64](ctx, `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES (?, ?, ?, NOW(), NOW())
		RETURNING id
	`, name, email, hashed)
	if err != nil {
		t.Fatalf("insert user %q: %v", email, err)
	}

	return models.User{ID: userID, Name: name, Email: email}
}

func seedPresenceUnitTenant(t *testing.T, ctx context.Context, name, slug string) models.Tenant {
	t.Helper()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	var tenant models.Tenant
	err := db.SelectOneInto(ctx, &tenant, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id, uuid, name, slug, brand_primary, brand_accent, is_active
	`, name, slug)
	if err != nil {
		t.Fatalf("insert tenant %q: %v", slug, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	return tenant
}

func seedPresenceUnitMembership(t *testing.T, ctx context.Context, tenantID, userID int64, availability string, lastActiveAt *time.Time) {
	t.Helper()

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(tenantID, 10)); err != nil {
			return err
		}
		_, err := db.Exec(txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, last_active_at, created_at, updated_at)
			VALUES (?, ?, 'agent', ?, ?, NOW(), NOW())
		`, tenantID, userID, availability, lastActiveAt)
		return err
	}); err != nil {
		t.Fatalf("seed membership (%d, %d): %v", tenantID, userID, err)
	}
}

func seedPresenceUnitAgent(t *testing.T, ctx context.Context, tenantID, userID int64, name string) models.Agent {
	t.Helper()

	var agent models.Agent
	if err := (services.TenantContext{}).WithTenantTx(ctx, tenantID, userID, func(txCtx context.Context) error {
		agent = models.Agent{
			TenantID:    tenantID,
			UUID:        str.UUID7(),
			Kind:        models.AgentKindHuman,
			UserID:      &userID,
			DisplayName: name,
			IsActive:    true,
		}
		return model.Create(txCtx, &agent)
	}); err != nil {
		t.Fatalf("seed agent (%d, %d): %v", tenantID, userID, err)
	}

	return agent
}

func loadPresenceUnitMembership(t *testing.T, ctx context.Context, tenantID, userID int64) models.TenantUser {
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
		t.Fatalf("load membership (%d, %d): %v", tenantID, userID, err)
	}

	return member
}

func grantPresenceUnitPrivileges(t *testing.T, ctx context.Context) {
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

func TestPresenceAuthenticatedIdentitySelectionAndDebounce(t *testing.T) {
	client, mr := newPresenceUnitClient(t)
	ctx := client.Context()
	broadcasts := broadcasttest.New(client)

	t0 := time.Date(2026, 12, 24, 3, 0, 0, 0, time.UTC)
	client.TravelTo(t0)

	authUser := seedPresenceUnitUser(t, client, "Auth Agent", "unit-auth-agent@example.test")
	otherUser := seedPresenceUnitUser(t, client, "Other Agent", "unit-other-agent@example.test")
	tenantA := seedPresenceUnitTenant(t, ctx, "Unit Tenant A", "unit-pres-a")
	tenantB := seedPresenceUnitTenant(t, ctx, "Unit Tenant B", "unit-pres-b")

	seedPresenceUnitMembership(t, ctx, tenantA.ID, authUser.ID, "offline", nil)
	seedPresenceUnitMembership(t, ctx, tenantB.ID, authUser.ID, "offline", nil)
	seedPresenceUnitMembership(t, ctx, tenantB.ID, otherUser.ID, "offline", nil)
	agentA := seedPresenceUnitAgent(t, ctx, tenantA.ID, authUser.ID, "Auth Agent")

	grantPresenceUnitPrivileges(t, ctx)

	authedA := client.WithoutRedirects().
		ActingAs(&authUser).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenantA.ID})

	// Supply forged tenant_id / user_id / agent_uuid in the request body;
	// handler must ignore them and act exclusively on session identity.
	res1 := authedA.PostJSON("/presence/heartbeat", map[string]any{
		"socket_id":  "sock-auth-1",
		"tenant_id":  tenantB.ID,
		"user_id":    otherUser.ID,
		"agent_uuid": str.UUID7(),
	})
	res1.AssertOK()

	var body1 map[string]any
	if err := json.Unmarshal([]byte(res1.Body), &body1); err != nil {
		t.Fatalf("unmarshal heartbeat response: %v", err)
	}
	if body1["availability"] != "online" {
		t.Fatalf("response availability = %v, want online", body1["availability"])
	}

	// Only (tenantA, authUser) is updated; forged targets remain untouched.
	memberA := loadPresenceUnitMembership(t, ctx, tenantA.ID, authUser.ID)
	if memberA.Availability != "online" {
		t.Fatalf("memberA availability = %q, want online", memberA.Availability)
	}
	if memberA.LastActiveAt == nil || !memberA.LastActiveAt.UTC().Equal(t0) {
		t.Fatalf("memberA last_active_at = %v, want %v", memberA.LastActiveAt, t0)
	}

	for _, untouched := range []struct {
		tenantID int64
		userID   int64
	}{
		{tenantID: tenantB.ID, userID: authUser.ID},
		{tenantID: tenantB.ID, userID: otherUser.ID},
	} {
		m := loadPresenceUnitMembership(t, ctx, untouched.tenantID, untouched.userID)
		if m.Availability != "offline" || m.LastActiveAt != nil {
			t.Fatalf("expected (%d, %d) untouched, got %+v", untouched.tenantID, untouched.userID, m)
		}
	}

	if !mr.Exists(ws.AgentSocketsKey(tenantA.ID, authUser.ID)) {
		t.Fatalf("expected socket ZSET key for authenticated tenant/user")
	}
	if mr.Exists(ws.AgentSocketsKey(tenantB.ID, otherUser.ID)) {
		t.Fatalf("unexpected socket ZSET key for forged tenant/user")
	}

	broadcasts.AssertBroadcastedTimes[ws.AvailabilityUpdated](1)
	broadcasts.AssertBroadcasted(func(ev ws.AvailabilityUpdated, _ broadcasttest.Broadcast) bool {
		return ev.TenantUUID == tenantA.UUID &&
			ev.Availability == "online" &&
			ev.AgentUUID != nil &&
			*ev.AgentUUID == agentA.UUID
	})

	// Within 30s debounce window (+15s): socket refreshes, last_active_at remains at t0.
	t1 := t0.Add(15 * time.Second)
	client.TravelTo(t1)
	authedA.PostJSON("/presence/heartbeat", map[string]any{
		"socket_id": "sock-auth-1",
	}).AssertOK()

	debouncedMember := loadPresenceUnitMembership(t, ctx, tenantA.ID, authUser.ID)
	if debouncedMember.LastActiveAt == nil || !debouncedMember.LastActiveAt.UTC().Equal(t0) {
		t.Fatalf("expected last_active_at debounced at %v, got %v", t0, debouncedMember.LastActiveAt)
	}
	broadcasts.AssertBroadcastedTimes[ws.AvailabilityUpdated](1)

	// After 30s debounce window expires (+31s from t0): last_active_at updates to t2.
	t2 := t0.Add(31 * time.Second)
	client.TravelTo(t2)
	authedA.PostJSON("/presence/heartbeat", map[string]any{
		"socket_id": "sock-auth-1",
	}).AssertOK()

	refreshedMember := loadPresenceUnitMembership(t, ctx, tenantA.ID, authUser.ID)
	if refreshedMember.LastActiveAt == nil || !refreshedMember.LastActiveAt.UTC().Equal(t2) {
		t.Fatalf("expected last_active_at updated to %v after debounce expiry, got %v", t2, refreshedMember.LastActiveAt)
	}
}

func TestPresenceDisconnectJobsWithRemainingAndFinalSockets(t *testing.T) {
	client, _ := newPresenceUnitClient(t)
	ctx := client.Context()
	queued := queuetest.New(client)

	now := time.Date(2026, 12, 24, 3, 15, 0, 0, time.UTC)
	client.TravelTo(now)

	user := seedPresenceUnitUser(t, client, "Disconnect Unit Agent", "unit-dc-agent@example.test")
	otherUser := seedPresenceUnitUser(t, client, "Other Disconnect Agent", "unit-dc-other@example.test")
	tenant := seedPresenceUnitTenant(t, ctx, "Disconnect Unit Tenant", "unit-dc-tenant")

	seedPresenceUnitMembership(t, ctx, tenant.ID, user.ID, "online", &now)
	seedPresenceUnitMembership(t, ctx, tenant.ID, otherUser.ID, "online", &now)
	agent := seedPresenceUnitAgent(t, ctx, tenant.ID, user.ID, "Disconnect Unit Agent")

	socketsKey := ws.AgentSocketsKey(tenant.ID, user.ID)
	for _, entry := range []redis.Z{
		{Score: float64(now.Add(60 * time.Second).UnixMilli()), Member: "sock-tab-1"},
		{Score: float64(now.Add(75 * time.Second).UnixMilli()), Member: "sock-tab-2"},
	} {
		if err := redis.From(ctx).ZAdd(ctx, socketsKey, entry).Err(); err != nil {
			t.Fatalf("seed socket %v: %v", entry.Member, err)
		}
	}

	grantPresenceUnitPrivileges(t, ctx)

	authed := client.WithoutRedirects().
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})

	// Disconnecting one of two active sockets leaves 1 socket and dispatches NO offline job.
	res1 := authed.PostJSON("/presence/disconnect", map[string]any{
		"socket_id": "sock-tab-1",
		"user_id":   otherUser.ID,
	})
	res1.AssertOK()
	res1.AssertJSONPath("remaining_sockets", float64(1))
	res1.AssertJSONPath("offline_check_dispatched", false)

	queued.AssertNothingPushed()

	// Disconnecting the final socket dispatches CheckAgentOfflineJob with a 30-second delay
	// scoped to the authenticated tenant and user.
	res2 := authed.PostJSON("/presence/disconnect", map[string]any{
		"socket_id": "sock-tab-2",
		"user_id":   otherUser.ID,
	})
	res2.AssertOK()
	res2.AssertJSONPath("remaining_sockets", float64(0))
	res2.AssertJSONPath("offline_check_dispatched", true)

	queued.AssertPushedTimes[jobs.CheckAgentOfflineJob](1)
	queued.AssertPushed(func(job queuetest.Job[jobs.CheckAgentOfflineJob]) bool {
		return job.Delay == 30*time.Second &&
			job.Job.TenantID == tenant.ID &&
			job.Job.TenantUUID == tenant.UUID &&
			job.Job.UserID == user.ID &&
			job.Job.AgentUUID != nil &&
			*job.Job.AgentUUID == agent.UUID
	})
}
