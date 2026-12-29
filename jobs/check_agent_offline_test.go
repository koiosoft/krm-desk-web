package jobs_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/queuetest"
	"go.laravel.com/redis"

	"app/jobs"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

// newOfflineJobRecorder injects a synchronized ws.RecordingBroadcaster override
// for the duration of the test. Job post-COMMIT publishes go through
// resolveBroadcaster(), bypassing the Laravel broadcast driver that
// broadcasttest intercepts, so the recorder is the only reliable observer.
func newOfflineJobRecorder(t *testing.T) *ws.RecordingBroadcaster {
	t.Helper()

	recorder := ws.NewRecordingBroadcaster()
	t.Cleanup(jobs.WithBroadcaster(recorder))
	return recorder
}

// recordedAvailabilityEvents returns the recorded availability.updated events.
func recordedAvailabilityEvents(recorder *ws.RecordingBroadcaster) []ws.RecordedEvent {
	var out []ws.RecordedEvent
	for _, ev := range recorder.Events() {
		if ev.EventName == ws.EventAvailabilityUpdated {
			out = append(out, ev)
		}
	}
	return out
}

type offlineJobFixture struct {
	tenantID   int64
	tenantUUID string
	userID     int64
	agent      *models.Agent
}

func newOfflineJobTestClient(t *testing.T, extra ...laraveltest.Option) (*laraveltest.Client, *miniredis.Miniredis) {
	t.Helper()

	mr := miniredis.RunT(t)
	opts := append([]laraveltest.Option{
		laraveltest.Env(map[string]string{
			"REDIS_URL": "redis://" + mr.Addr(),
		}),
	}, extra...)

	return tests.New(t, opts...), mr
}

func seedOfflineJobMember(
	t *testing.T,
	ctx context.Context,
	slug string,
	availability string,
	lastActiveAt *time.Time,
	withAgent bool,
) offlineJobFixture {
	t.Helper()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	tenantRow, err := db.SelectOne[struct {
		ID   int64  `db:"id"`
		UUID string `db:"uuid"`
	}](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id, uuid
	`, "Tenant "+slug, slug)
	if err != nil {
		t.Fatalf("insert tenant %s: %v", slug, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	userID, err := db.SelectOne[int64](ctx, `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES (?, ?, 'hash', NOW(), NOW())
		RETURNING id
	`, "Agent "+slug, fmt.Sprintf("%s@example.test", slug))
	if err != nil {
		t.Fatalf("insert user %s: %v", slug, err)
	}

	var agentPtr *models.Agent
	if err := (services.TenantContext{}).WithTenantTx(ctx, tenantRow.ID, userID, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, last_active_at, created_at, updated_at)
			VALUES (?, ?, 'agent', ?, ?, NOW(), NOW())
		`, tenantRow.ID, userID, availability, lastActiveAt); err != nil {
			return err
		}

		if !withAgent {
			return nil
		}

		agent := models.Agent{
			TenantID:    tenantRow.ID,
			UUID:        fmt.Sprintf("80000000-0000-4000-8000-%012d", tenantRow.ID),
			Kind:        models.AgentKindHuman,
			UserID:      &userID,
			DisplayName: "Agent " + slug,
			IsActive:    true,
		}
		if err := model.Create(txCtx, &agent); err != nil {
			return err
		}
		agentPtr = &agent
		return nil
	}); err != nil {
		t.Fatalf("seed tenant member %s: %v", slug, err)
	}

	return offlineJobFixture{
		tenantID:   tenantRow.ID,
		tenantUUID: tenantRow.UUID,
		userID:     userID,
		agent:      agentPtr,
	}
}

func seedSocketPresenceEntry(t *testing.T, ctx context.Context, tenantID, userID int64, socketID string, expiresAt time.Time) {
	t.Helper()

	key := ws.AgentSocketsKey(tenantID, userID)
	if err := redis.From(ctx).ZAdd(ctx, key, redis.Z{
		Score:  float64(expiresAt.UnixMilli()),
		Member: socketID,
	}).Err(); err != nil {
		t.Fatalf("seed socket %s: %v", socketID, err)
	}
}

func loadTenantMember(t *testing.T, ctx context.Context, tenantID, userID int64) models.TenantUser {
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
		t.Fatalf("load tenant member: %v", err)
	}

	return member
}

func TestCheckAgentOfflineJobPurgesExpiredSocketsMarksOfflineAndBroadcasts(t *testing.T) {
	client, _ := newOfflineJobTestClient(t)
	ctx := client.Context()
	recorder := newOfflineJobRecorder(t)

	now := time.Date(2026, 12, 23, 21, 0, 0, 0, time.UTC)
	lastActive := now.Add(-45 * time.Second)
	client.TravelTo(now)

	fix := seedOfflineJobMember(t, ctx, "offline-purge", "online", &lastActive, true)
	seedSocketPresenceEntry(t, ctx, fix.tenantID, fix.userID, "sock-expired-1", now.Add(-5*time.Second))
	seedSocketPresenceEntry(t, ctx, fix.tenantID, fix.userID, "sock-expired-2", now)

	client.Attempt(jobs.CheckAgentOfflineJob{
		TenantID:   fix.tenantID,
		TenantUUID: fix.tenantUUID,
		UserID:     fix.userID,
		AgentUUID:  &fix.agent.UUID,
	}).AssertSucceeded()

	key := ws.AgentSocketsKey(fix.tenantID, fix.userID)
	remaining, err := redis.From(ctx).ZCard(ctx, key).Result()
	if err != nil {
		t.Fatalf("zcard %s: %v", key, err)
	}
	if remaining != 0 {
		t.Fatalf("remaining sockets = %d, want 0 after purging expired entries", remaining)
	}

	member := loadTenantMember(t, ctx, fix.tenantID, fix.userID)
	if member.Availability != "offline" {
		t.Fatalf("availability = %q, want offline", member.Availability)
	}

	recorded := recordedAvailabilityEvents(recorder)
	if len(recorded) != 1 {
		t.Fatalf("got %d availability broadcasts, want 1", len(recorded))
	}
	if len(recorded[0].Channels) != 1 || recorded[0].Channels[0] != "private-tenant."+fix.tenantUUID+".inboxes" {
		t.Fatalf("broadcast channels = %v, want private-tenant.%s.inboxes", recorded[0].Channels, fix.tenantUUID)
	}

	decoded := recorded[0].Payload
	if decoded["availability"] != "offline" {
		t.Fatalf("payload availability = %v, want offline", decoded["availability"])
	}
	if decoded["tenant_uuid"] != fix.tenantUUID {
		t.Fatalf("payload tenant_uuid = %v, want %s", decoded["tenant_uuid"], fix.tenantUUID)
	}
	if decoded["agent_uuid"] != fix.agent.UUID {
		t.Fatalf("payload agent_uuid = %v, want %s", decoded["agent_uuid"], fix.agent.UUID)
	}
	if decoded["agent_kind"] != models.AgentKindHuman {
		t.Fatalf("payload agent_kind = %v, want %s", decoded["agent_kind"], models.AgentKindHuman)
	}
	if _, hasUserID := decoded["user_id"]; hasUserID {
		t.Fatal("broadcast payload must not expose user_id")
	}
	if _, hasAgentID := decoded["agent_id"]; hasAgentID {
		t.Fatal("broadcast payload must not expose agent_id")
	}
}

func TestCheckAgentOfflineJobKeepsOnlineWhenActiveSocketRemains(t *testing.T) {
	client, _ := newOfflineJobTestClient(t)
	ctx := client.Context()
	recorder := newOfflineJobRecorder(t)

	now := time.Date(2026, 12, 23, 21, 5, 0, 0, time.UTC)
	client.TravelTo(now)

	fix := seedOfflineJobMember(t, ctx, "offline-active", "online", nil, true)
	seedSocketPresenceEntry(t, ctx, fix.tenantID, fix.userID, "sock-expired", now.Add(-1*time.Second))
	seedSocketPresenceEntry(t, ctx, fix.tenantID, fix.userID, "sock-active", now.Add(60*time.Second))

	client.Attempt(jobs.CheckAgentOfflineJob{
		TenantID:   fix.tenantID,
		TenantUUID: fix.tenantUUID,
		UserID:     fix.userID,
	}).AssertSucceeded()

	key := ws.AgentSocketsKey(fix.tenantID, fix.userID)
	members, err := redis.From(ctx).ZRange(ctx, key, 0, -1).Result()
	if err != nil {
		t.Fatalf("zrange %s: %v", key, err)
	}
	if len(members) != 1 || members[0] != "sock-active" {
		t.Fatalf("remaining socket members = %v, want [sock-active]", members)
	}

	member := loadTenantMember(t, ctx, fix.tenantID, fix.userID)
	if member.Availability != "online" {
		t.Fatalf("availability = %q, want online", member.Availability)
	}

	if got := len(recorder.Events()); got != 0 {
		t.Fatalf("expected no broadcasts, got %d: %+v", got, recorder.Events())
	}
}

func TestCheckAgentOfflineJobOmitsAgentUUIDWhenNoAgentRowExists(t *testing.T) {
	client, _ := newOfflineJobTestClient(t)
	ctx := client.Context()
	recorder := newOfflineJobRecorder(t)

	now := time.Date(2026, 12, 23, 21, 10, 0, 0, time.UTC)
	client.TravelTo(now)

	fix := seedOfflineJobMember(t, ctx, "offline-no-agent", "away", nil, false)
	staleUUID := "99999999-9999-4999-8999-999999999999"

	client.Attempt(jobs.CheckAgentOfflineJob{
		TenantID:   fix.tenantID,
		TenantUUID: fix.tenantUUID,
		UserID:     fix.userID,
		AgentUUID:  &staleUUID,
	}).AssertSucceeded()

	member := loadTenantMember(t, ctx, fix.tenantID, fix.userID)
	if member.Availability != "offline" {
		t.Fatalf("availability = %q, want offline", member.Availability)
	}

	recorded := recordedAvailabilityEvents(recorder)
	if len(recorded) != 1 {
		t.Fatalf("got %d availability broadcasts, want 1", len(recorded))
	}

	decoded := recorded[0].Payload
	if val, exists := decoded["agent_uuid"]; exists && val != nil {
		t.Fatalf("expected agent_uuid absent or null when no agents row exists, got %v", val)
	}
	if decoded["availability"] != "offline" {
		t.Fatalf("payload availability = %v, want offline", decoded["availability"])
	}
}

func TestCheckAgentOfflineJobValidatesPayloadRejectsCrossTenantAndRollsBackBroadcast(t *testing.T) {
	client, _ := newOfflineJobTestClient(t)
	ctx := client.Context()
	recorder := newOfflineJobRecorder(t)

	fixA := seedOfflineJobMember(t, ctx, "offline-rls-a", "online", nil, true)
	fixB := seedOfflineJobMember(t, ctx, "offline-rls-b", "online", nil, true)

	client.Attempt(jobs.CheckAgentOfflineJob{
		TenantID:   0,
		TenantUUID: fixA.tenantUUID,
		UserID:     fixA.userID,
	}).AssertFailed()

	client.Attempt(jobs.CheckAgentOfflineJob{
		TenantID:   fixA.tenantID,
		TenantUUID: "   ",
		UserID:     fixA.userID,
	}).AssertFailed()

	client.Attempt(jobs.CheckAgentOfflineJob{
		TenantID:   fixA.tenantID,
		TenantUUID: fixA.tenantUUID,
		UserID:     0,
	}).AssertFailed()

	// Tenant B user cannot be updated under Tenant A RLS scope.
	client.Attempt(jobs.CheckAgentOfflineJob{
		TenantID:   fixA.tenantID,
		TenantUUID: fixA.tenantUUID,
		UserID:     fixB.userID,
	}).AssertFailed()

	// Outer transaction rollback must revert the DB update and suppress broadcast.
	err := db.Transaction(ctx, func(txCtx context.Context) error {
		if err := (jobs.CheckAgentOfflineJob{
			TenantID:   fixA.tenantID,
			TenantUUID: fixA.tenantUUID,
			UserID:     fixA.userID,
		}).Handle(txCtx); err != nil {
			return err
		}

		return errors.New("abort outer transaction")
	})
	if err == nil {
		t.Fatal("expected outer transaction rollback error")
	}

	memberA := loadTenantMember(t, ctx, fixA.tenantID, fixA.userID)
	if memberA.Availability != "online" {
		t.Fatalf("memberA availability = %q, want online after rollback", memberA.Availability)
	}
	if got := len(recorder.Events()); got != 0 {
		t.Fatalf("expected no broadcasts, got %d: %+v", got, recorder.Events())
	}
}

func TestCheckAgentOfflineJobDispatchesWithGraceDelayAndQueueRoundTrip(t *testing.T) {
	t.Run("queuetest records 30s grace delay", func(t *testing.T) {
		client, _ := newOfflineJobTestClient(t)
		ctx := client.Context()
		queued := queuetest.New(client)

		agentUUID := "77777777-7777-4777-8777-777777777777"
		if _, err := jobs.DispatchCheckAgentOffline(ctx, jobs.CheckAgentOfflineJob{
			TenantID:   42,
			TenantUUID: "11111111-1111-4111-8111-111111111111",
			UserID:     7,
			AgentUUID:  &agentUUID,
		}); err != nil {
			t.Fatalf("DispatchCheckAgentOffline error = %v", err)
		}

		queued.AssertPushed(func(job queuetest.Job[jobs.CheckAgentOfflineJob]) bool {
			return job.Delay == 30*time.Second &&
				job.Job.TenantID == 42 &&
				job.Job.UserID == 7 &&
				job.Job.AgentUUID != nil &&
				*job.Job.AgentUUID == agentUUID
		})
	})

	t.Run("database queue honors 30s delay and round-trips job", func(t *testing.T) {
		client, _ := newOfflineJobTestClient(t, laraveltest.Queue("database"))
		ctx := client.Context()
		recorder := newOfflineJobRecorder(t)

		start := time.Date(2026, 12, 23, 21, 30, 0, 0, time.UTC)
		client.TravelTo(start)

		fix := seedOfflineJobMember(t, ctx, "offline-queue", "online", nil, true)

		if _, err := queue.Delay(jobs.AgentOfflineGraceDelay).Dispatch(ctx, jobs.CheckAgentOfflineJob{
			TenantID:   fix.tenantID,
			TenantUUID: fix.tenantUUID,
			UserID:     fix.userID,
		}); err != nil {
			t.Fatalf("dispatch CheckAgentOfflineJob: %v", err)
		}

		// Before the 30s grace window elapses, the worker does not run the job.
		client.Command("queue:work --stop-when-empty").AssertSuccessful()
		client.AssertDatabaseCount("jobs", 1)
		if got := len(recorder.Events()); got != 0 {
			t.Fatalf("expected no broadcasts, got %d: %+v", got, recorder.Events())
		}

		// Once the 30s grace window elapses, the worker executes CheckAgentOfflineJob.
		client.Travel(jobs.AgentOfflineGraceDelay)
		client.Command("queue:work --stop-when-empty").AssertSuccessful()
		client.AssertDatabaseCount("jobs", 0)

		member := loadTenantMember(t, ctx, fix.tenantID, fix.userID)
		if member.Availability != "offline" {
			t.Fatalf("availability = %q, want offline", member.Availability)
		}
		if got := len(recordedAvailabilityEvents(recorder)); got != 1 {
			t.Fatalf("availability.updated broadcasts = %d, want 1", got)
		}
	})
}
