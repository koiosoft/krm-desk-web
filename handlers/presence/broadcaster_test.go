package presence_test

import (
	"errors"
	"net/http"
	"reflect"
	"sync"
	"testing"
	"time"

	"go.laravel.com/broadcasttest"

	"app/handlers/presence"
	"app/middleware"
	"app/models"

	"app/ws"
)

// useRecordingBroadcaster swaps the presence handler broadcaster for a
// ws.RecordingBroadcaster and restores the previous override when the test
// finishes. The swap and the restore both go through the synchronized
// presence.WithBroadcaster closure contract.
func useRecordingBroadcaster(t *testing.T) *ws.RecordingBroadcaster {
	t.Helper()

	recorder := ws.NewRecordingBroadcaster()
	restore := presence.WithBroadcaster(recorder)
	t.Cleanup(restore)

	return recorder
}

// resetBroadcasterOverrideForTest clears any broadcaster override left behind
// by another test in the package so resolver tests start from the default
// fallback. The discarded closure is intentional: nothing is restored.
func resetBroadcasterOverrideForTest() {
	presence.WithBroadcaster(nil)
}

// sameInstant reports whether two payload values are RFC 3339 timestamps
// naming the same instant, so a local-zone serialization matches a UTC one.
func sameInstant(got, want any) bool {
	gotStr, gotOK := got.(string)
	wantStr, wantOK := want.(string)
	if !gotOK || !wantOK {
		return false
	}

	gotTime, gotErr := time.Parse(time.RFC3339Nano, gotStr)
	wantTime, wantErr := time.Parse(time.RFC3339Nano, wantStr)
	if gotErr != nil || wantErr != nil {
		return false
	}

	return gotTime.Equal(wantTime)
}

// TestPresenceBroadcasterResolverFallsBackToReverb guards that a nil override
// resolves to the safe Reverb default.
func TestPresenceBroadcasterResolverFallsBackToReverb(t *testing.T) {
	resetBroadcasterOverrideForTest()

	restore := presence.WithBroadcaster(nil)
	defer restore()

	if _, ok := presence.ResolveBroadcasterForTest().(*ws.ReverbBroadcaster); !ok {
		t.Fatalf("expected *ws.ReverbBroadcaster fallback, got %T", presence.ResolveBroadcasterForTest())
	}
}

// TestPresenceBroadcasterOverrideWins guards that an injected broadcaster wins
// over the default.
func TestPresenceBroadcasterOverrideWins(t *testing.T) {
	resetBroadcasterOverrideForTest()

	recorder := ws.NewRecordingBroadcaster()
	restore := presence.WithBroadcaster(recorder)
	defer restore()

	if got := presence.ResolveBroadcasterForTest(); got != recorder {
		t.Fatalf("resolver = %T, want the injected recorder", got)
	}
}

// TestPresenceBroadcasterRestoreClosureRestoresPreviousOverride guards the
// restore-closure contract: each closure restores exactly the override that
// was active when it was created, so nesting unwinds in order.
func TestPresenceBroadcasterRestoreClosureRestoresPreviousOverride(t *testing.T) {
	resetBroadcasterOverrideForTest()

	outer := ws.NewRecordingBroadcaster()
	inner := ws.NewRecordingBroadcaster()

	restoreOuter := presence.WithBroadcaster(outer)
	defer restoreOuter()

	restoreInner := presence.WithBroadcaster(inner)
	if got := presence.ResolveBroadcasterForTest(); got != inner {
		t.Fatalf("resolver = %T while nested, want inner", got)
	}

	restoreInner()
	if got := presence.ResolveBroadcasterForTest(); got != outer {
		t.Fatalf("resolver = %T after inner restore, want outer", got)
	}

	// Restoring twice is a no-op: the closure always stores the same previous
	// override, so a double call must not clear the outer override.
	restoreInner()
	if got := presence.ResolveBroadcasterForTest(); got != outer {
		t.Fatalf("resolver = %T after repeated restore, want outer", got)
	}

	restoreOuter()
	if _, ok := presence.ResolveBroadcasterForTest().(*ws.ReverbBroadcaster); !ok {
		t.Fatalf("resolver = %T after outer restore, want *ws.ReverbBroadcaster", presence.ResolveBroadcasterForTest())
	}
}

// TestPresenceBroadcasterResolverIsRaceFreeUnderConcurrentSwaps guards that
// concurrent override swaps, restores, and resolutions never race and never
// yield a nil broadcaster.
func TestPresenceBroadcasterResolverIsRaceFreeUnderConcurrentSwaps(t *testing.T) {
	resetBroadcasterOverrideForTest()

	const workers = 8
	const iterations = 200

	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range iterations {
				if presence.ResolveBroadcasterForTest() == nil {
					t.Error("resolver returned nil")
					return
				}
			}
		}()
	}
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range iterations {
				restore := presence.WithBroadcaster(ws.NewRecordingBroadcaster())
				restore()
			}
		}()
	}
	wg.Wait()

	// Concurrent overlapping swap/restore pairs may legitimately leave the
	// last-restored override in place (the closures are not re-entrant across
	// goroutines), so reset the override explicitly to leave the package in
	// the default state for the tests that follow.
	presence.WithBroadcaster(nil)

	if _, ok := presence.ResolveBroadcasterForTest().(*ws.ReverbBroadcaster); !ok {
		t.Fatalf("resolver = %T after reset, want *ws.ReverbBroadcaster", presence.ResolveBroadcasterForTest())
	}
}

// TestHeartbeatRecordsExactAvailabilityUpdated drives POST /presence/heartbeat
// through the recorder and asserts the exact event name, the single tenant
// inboxes channel, and the exact payload of availability.updated. The presence
// handler has no Typing emitter, so only availability.updated may be recorded.
func TestHeartbeatRecordsExactAvailabilityUpdated(t *testing.T) {
	client, _ := newPresenceUnitClient(t)
	ctx := client.Context()

	t0 := time.Date(2026, 12, 29, 13, 0, 0, 0, time.UTC)
	client.TravelTo(t0)

	user := seedPresenceUnitUser(t, client, "Recorder Agent", "unit-bc-agent@example.test")
	tenant := seedPresenceUnitTenant(t, ctx, "Recorder Tenant", "unit-bc-tenant")

	seedPresenceUnitMembership(t, ctx, tenant.ID, user.ID, "offline", nil)
	agent := seedPresenceUnitAgent(t, ctx, tenant.ID, user.ID, "Recorder Agent")

	grantPresenceUnitPrivileges(t, ctx)

	broadcasts := broadcasttest.New(client)
	recorder := useRecordingBroadcaster(t)

	authed := client.WithoutRedirects().
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})

	res := authed.PostJSON("/presence/heartbeat", map[string]any{
		"socket_id": "sock-bc-1",
	})
	res.AssertOK()

	events := recorder.Events()
	if len(events) != 1 {
		t.Fatalf("recorded %d events, want exactly 1: %+v", len(events), events)
	}
	ev := events[0]

	if ev.EventName != ws.EventAvailabilityUpdated {
		t.Fatalf("event name = %q, want %q", ev.EventName, ws.EventAvailabilityUpdated)
	}
	wantChannels := []string{"private-tenant." + tenant.UUID + ".inboxes"}
	if !reflect.DeepEqual(ev.Channels, wantChannels) {
		t.Fatalf("channels = %v, want %v (availability stays on the tenant inboxes channel only)", ev.Channels, wantChannels)
	}

	want := map[string]any{
		"tenant_uuid":    tenant.UUID,
		"agent_uuid":     agent.UUID,
		"agent_kind":     models.AgentKindHuman,
		"availability":   "online",
		"last_active_at": t0.Format(time.RFC3339Nano),
	}
	for key, wantVal := range want {
		gotVal, ok := ev.Payload[key]
		if !ok {
			t.Fatalf("payload missing key %q (payload=%v)", key, ev.Payload)
		}
		if !reflect.DeepEqual(gotVal, wantVal) && !sameInstant(gotVal, wantVal) {
			t.Fatalf("payload key %q = %#v, want %#v", key, gotVal, wantVal)
		}
	}
	if _, ok := ev.Payload["user_id"]; ok {
		t.Fatalf("availability.updated must not expose user_id: %v", ev.Payload)
	}
	if _, ok := ev.Payload["updated_at"]; !ok {
		t.Fatalf("availability.updated payload missing updated_at: %v", ev.Payload)
	}

	broadcasts.AssertNothingBroadcasted()

	// A second heartbeat inside the debounce window changes nothing: no
	// availability change, so no further emission.
	authed.PostJSON("/presence/heartbeat", map[string]any{
		"socket_id": "sock-bc-1",
	}).AssertOK()

	if got := len(recorder.Events()); got != 1 {
		t.Fatalf("recorded %d events after a debounced heartbeat, want 1: %+v", got, recorder.Events())
	}
}

// TestDisconnectEmitsNothingThroughBroadcaster guards that the presence
// disconnect handler has no broadcaster emission of its own; it only queues
// the offline check job.
func TestDisconnectEmitsNothingThroughBroadcaster(t *testing.T) {
	client, _ := newPresenceUnitClient(t)
	ctx := client.Context()

	now := time.Date(2026, 12, 29, 13, 15, 0, 0, time.UTC)
	client.TravelTo(now)

	user := seedPresenceUnitUser(t, client, "Recorder DC Agent", "unit-bc-dc-agent@example.test")
	tenant := seedPresenceUnitTenant(t, ctx, "Recorder DC Tenant", "unit-bc-dc-tenant")

	seedPresenceUnitMembership(t, ctx, tenant.ID, user.ID, "online", &now)
	seedPresenceUnitAgent(t, ctx, tenant.ID, user.ID, "Recorder DC Agent")

	grantPresenceUnitPrivileges(t, ctx)

	recorder := useRecordingBroadcaster(t)

	authed := client.WithoutRedirects().
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})

	authed.PostJSON("/presence/disconnect", map[string]any{
		"socket_id": "sock-bc-dc-1",
	}).AssertOK()

	if got := len(recorder.Events()); got != 0 {
		t.Fatalf("disconnect emitted %d events, want 0: %+v", got, recorder.Events())
	}
}

// TestHeartbeatPropagatesControlledBroadcastErrors injects errors into the
// recorder and asserts the heartbeat's existing error contract: the
// availability broadcast runs after COMMIT, so a failed broadcast is logged
// by the after-commit hook rather than surfaced to the client (the response
// stays 200 and the membership write stays committed), nothing is recorded
// while an error is injected, and clearing the error restores the emission.
func TestHeartbeatPropagatesControlledBroadcastErrors(t *testing.T) {
	client, _ := newPresenceUnitClient(t)
	ctx := client.Context()

	t0 := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)
	client.TravelTo(t0)

	// Seed every fixture before the session switches to the restricted
	// krm_app role.
	user := seedPresenceUnitUser(t, client, "Recorder Fail Agent", "unit-bc-fail-agent@example.test")
	other := seedPresenceUnitUser(t, client, "Recorder Fail Other", "unit-bc-fail-other@example.test")
	third := seedPresenceUnitUser(t, client, "Recorder Fail Third", "unit-bc-fail-third@example.test")
	tenant := seedPresenceUnitTenant(t, ctx, "Recorder Fail Tenant", "unit-bc-fail-tenant")

	seedPresenceUnitMembership(t, ctx, tenant.ID, user.ID, "offline", nil)
	seedPresenceUnitAgent(t, ctx, tenant.ID, user.ID, "Recorder Fail Agent")
	seedPresenceUnitMembership(t, ctx, tenant.ID, other.ID, "offline", nil)
	seedPresenceUnitAgent(t, ctx, tenant.ID, other.ID, "Recorder Fail Other")
	seedPresenceUnitMembership(t, ctx, tenant.ID, third.ID, "offline", nil)

	grantPresenceUnitPrivileges(t, ctx)

	recorder := useRecordingBroadcaster(t)
	sentinel := errors.New("injected presence broadcast outage")

	authed := client.WithoutRedirects().
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})

	// Global error blocks the availability emission.
	recorder.SetGlobalError(sentinel)

	res := authed.PostJSON("/presence/heartbeat", map[string]any{
		"socket_id": "sock-bc-fail-1",
	})
	res.AssertStatus(http.StatusOK)

	if got := len(recorder.Events()); got != 0 {
		t.Fatalf("recorder captured %d events under a global error, want 0: %+v", got, recorder.Events())
	}

	// The membership write committed before the after-commit broadcast ran.
	member := loadPresenceUnitMembership(t, ctx, tenant.ID, user.ID)
	if member.Availability != "online" {
		t.Fatalf("membership availability after failed broadcast = %q, want online (write must stay committed)", member.Availability)
	}

	recorder.ClearGlobalError()

	// Availability is already online, so the next heartbeat has nothing to
	// broadcast: it must succeed without emitting.
	authed.PostJSON("/presence/heartbeat", map[string]any{
		"socket_id": "sock-bc-fail-1",
	}).AssertStatus(http.StatusOK)

	if got := len(recorder.Events()); got != 0 {
		t.Fatalf("recorder captured %d events for an already-online member, want 0: %+v", got, recorder.Events())
	}

	// A fresh member with a per-event error is blocked for
	// availability.updated only; clearing it restores the emission.
	recorder.SetCallError(ws.EventAvailabilityUpdated, sentinel)

	otherAuthed := client.WithoutRedirects().
		ActingAs(&other).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})

	otherAuthed.PostJSON("/presence/heartbeat", map[string]any{
		"socket_id": "sock-bc-fail-2",
	}).AssertStatus(http.StatusOK)
	if got := len(recorder.Events()); got != 0 {
		t.Fatalf("recorder captured %d events under a per-event error, want 0: %+v", got, recorder.Events())
	}

	recorder.ClearCallError(ws.EventAvailabilityUpdated)

	client.WithoutRedirects().
		ActingAs(&third).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID}).
		PostJSON("/presence/heartbeat", map[string]any{
			"socket_id": "sock-bc-fail-3",
		}).AssertStatus(http.StatusOK)

	events := recorder.Events()
	if len(events) != 1 {
		t.Fatalf("recorded %d events after clearing the error, want 1: %+v", len(events), events)
	}
	ev := events[0]
	if ev.EventName != ws.EventAvailabilityUpdated {
		t.Fatalf("event name = %q, want %q", ev.EventName, ws.EventAvailabilityUpdated)
	}
	if ev.Payload["availability"] != "online" || ev.Payload["tenant_uuid"] != tenant.UUID {
		t.Fatalf("unexpected availability.updated payload: %v", ev.Payload)
	}
	// A member with no agents row emits no agent identity.
	if _, ok := ev.Payload["agent_uuid"]; ok {
		t.Fatalf("availability.updated must omit agent_uuid for a member without an agents row: %v", ev.Payload)
	}

}
