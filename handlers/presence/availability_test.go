package presence_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/str"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/handlers/presence"
	"app/middleware"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

type failingPutCacheStore struct {
	*cache.MemoryStore
	putErr error
}

func (s *failingPutCacheStore) Put(_ context.Context, _ string, _ []byte, _ time.Duration) error {
	return s.putErr
}

func newAvailabilityTestClient(t *testing.T, extra ...laraveltest.Option) *laraveltest.Client {
	t.Helper()

	opts := append([]laraveltest.Option{
		laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
			origWeb := options.Routes.Web
			options.Routes.Web = func(route *routing.Router, cfg *config.Config) {
				if origWeb != nil {
					origWeb(route, cfg)
				}

				route.Any("/test-presence/availability-direct", presence.Availability)
				route.Middleware(auth.Authenticate{}, middleware.TenantContextTx{}).Group(func(route *routing.Router) {
					route.Post("/test-presence/availability", presence.Availability)
					route.Post("/test-presence/availability-abort", func(r *web.Request) *web.Response {
						res := presence.Availability(r)
						if res.Status >= http.StatusBadRequest {
							return res
						}

						return web.Fail(errors.New("force rollback after availability update"))
					})
				})
			}
		}),
	}, extra...)

	return tests.New(t, opts...)
}

func TestAvailabilityMethodAndMembershipHandling(t *testing.T) {
	t.Run("rejects non-POST methods with 405", func(t *testing.T) {
		client := newAvailabilityTestClient(t)
		ctx := client.Context()

		user := seedPresenceUnitUser(t, client, "Avail Method Agent", "avail-method@example.test")
		activeTenant := seedPresenceUnitTenant(t, ctx, "Avail Method Tenant", "avail-method")
		seedPresenceUnitMembership(t, ctx, activeTenant.ID, user.ID, "offline", nil)
		grantPresenceUnitPrivileges(t, ctx)

		authed := client.WithoutRedirects().
			ActingAs(&user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: activeTenant.ID})

		for _, tc := range []struct {
			name string
			send func()
		}{
			{
				name: http.MethodGet,
				send: func() {
					authed.Get("/test-presence/availability-direct").AssertStatus(http.StatusMethodNotAllowed)
				},
			},
			{
				name: http.MethodPut,
				send: func() {
					authed.PutJSON("/test-presence/availability-direct", map[string]any{"availability": "away"}).
						AssertStatus(http.StatusMethodNotAllowed)
				},
			},
			{
				name: http.MethodPatch,
				send: func() {
					authed.PatchJSON("/test-presence/availability-direct", map[string]any{"availability": "away"}).
						AssertStatus(http.StatusMethodNotAllowed)
				},
			},
			{
				name: http.MethodDelete,
				send: func() {
					authed.Delete("/test-presence/availability-direct").AssertStatus(http.StatusMethodNotAllowed)
				},
			},
		} {
			t.Run("rejects "+tc.name, func(t *testing.T) {
				tc.send()
			})
		}
	})

	t.Run("reuses 401 and redirect membership handling", func(t *testing.T) {
		client := newAvailabilityTestClient(t)
		ctx := client.Context()

		user := seedPresenceUnitUser(t, client, "Avail Auth Agent", "avail-auth@example.test")
		otherUser := seedPresenceUnitUser(t, client, "Avail Other Agent", "avail-other@example.test")
		activeTenant := seedPresenceUnitTenant(t, ctx, "Avail Active Tenant", "avail-active")
		inactiveTenant := seedPresenceUnitTenant(t, ctx, "Avail Inactive Tenant", "avail-inactive")
		otherTenant := seedPresenceUnitTenant(t, ctx, "Avail Other Tenant", "avail-other")

		seedPresenceUnitMembership(t, ctx, activeTenant.ID, user.ID, "offline", nil)
		seedPresenceUnitMembership(t, ctx, inactiveTenant.ID, user.ID, "offline", nil)
		seedPresenceUnitMembership(t, ctx, otherTenant.ID, otherUser.ID, "offline", nil)

		if _, err := db.Exec(ctx, "UPDATE tenants SET is_active = FALSE WHERE id = ?", inactiveTenant.ID); err != nil {
			t.Fatalf("deactivate tenant: %v", err)
		}

		// Unauthenticated requests reuse standard 401/redirect handling.
		client.WithoutRedirects().
			PostJSON("/test-presence/availability", map[string]any{"availability": "online"}).
			AssertStatus(http.StatusUnauthorized)
		client.WithoutRedirects().
			Post("/test-presence/availability", nil).
			AssertRedirect("/login")

		// Direct invocation without auth middleware redirects to /login.
		client.WithoutRedirects().
			PostJSON("/test-presence/availability-direct", map[string]any{"availability": "online"}).
			AssertRedirect("/login")

		// Missing active tenant in session redirects to /login.
		client.WithoutRedirects().
			ActingAs(&user).
			PostJSON("/test-presence/availability", map[string]any{"availability": "online"}).
			AssertRedirect("/login")

		// Inactive or non-member tenant redirects to /login and leaves DB untouched.
		for _, forbiddenTenantID := range []int64{inactiveTenant.ID, otherTenant.ID} {
			client.WithoutRedirects().
				ActingAs(&user).
				WithSession(map[string]any{middleware.ActiveTenantSessionKey: forbiddenTenantID}).
				PostJSON("/test-presence/availability", map[string]any{"availability": "online"}).
				AssertRedirect("/login")
		}

		if m := loadPresenceUnitMembership(t, ctx, activeTenant.ID, user.ID); m.Availability != "offline" {
			t.Fatalf("activeTenant membership mutated to %q, want offline", m.Availability)
		}
		if m := loadPresenceUnitMembership(t, ctx, inactiveTenant.ID, user.ID); m.Availability != "offline" {
			t.Fatalf("inactiveTenant membership mutated to %q, want offline", m.Availability)
		}
		if m := loadPresenceUnitMembership(t, ctx, otherTenant.ID, otherUser.ID); m.Availability != "offline" {
			t.Fatalf("otherTenant membership mutated to %q, want offline", m.Availability)
		}
	})
}

func TestAvailabilityValidationReturnsSanitized422(t *testing.T) {
	client := newAvailabilityTestClient(t)
	ctx := client.Context()

	for _, accepted := range []string{"online", "away", "offline"} {
		input := presence.AvailabilityInput{Availability: accepted}
		errs, valErr := validation.Validate(ctx, &input)
		if valErr != nil || len(errs) > 0 {
			t.Fatalf("expected %q to pass validation, got errs=%v err=%v", accepted, errs, valErr)
		}
	}

	for _, rejected := range []string{"", "   ", "busy", "ONLINE", "Away", " online ", "invisible"} {
		input := presence.AvailabilityInput{Availability: rejected}
		errs, valErr := validation.Validate(ctx, &input)
		if valErr != nil {
			t.Fatalf("unexpected validation error for %q: %v", rejected, valErr)
		}
		if len(errs) == 0 {
			t.Fatalf("expected %q to fail validation", rejected)
		}
	}

	user := seedPresenceUnitUser(t, client, "Avail Val Agent", "avail-val@example.test")
	tenant := seedPresenceUnitTenant(t, ctx, "Avail Val Tenant", "avail-val")
	t0 := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	seedPresenceUnitMembership(t, ctx, tenant.ID, user.ID, "away", &t0)

	grantPresenceUnitPrivileges(t, ctx)

	recorder := useRecordingBroadcaster(t)
	authed := client.WithoutRedirects().
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})

	invalidPayloads := []struct {
		name      string
		payload   map[string]any
		forbidden string
	}{
		{name: "missing field", payload: map[string]any{}},
		{name: "empty string", payload: map[string]any{"availability": ""}},
		{name: "whitespace", payload: map[string]any{"availability": "   "}},
		{name: "null value", payload: map[string]any{"availability": nil}},
		{name: "unsupported value", payload: map[string]any{"availability": "busy"}, forbidden: "busy"},
		{name: "uppercase", payload: map[string]any{"availability": "ONLINE"}, forbidden: "ONLINE"},
		{name: "xss payload", payload: map[string]any{"availability": "<script>alert(1)</script>"}, forbidden: "<script>"},
		{name: "non-string", payload: map[string]any{"availability": 123}},
	}

	for _, tc := range invalidPayloads {
		t.Run(tc.name, func(t *testing.T) {
			res := authed.PostJSON("/test-presence/availability", tc.payload).
				AssertStatus(http.StatusUnprocessableEntity).
				AssertInvalid("availability")

			if tc.forbidden != "" && strings.Contains(res.Body, tc.forbidden) {
				t.Fatalf("422 response echoed raw input %q: %s", tc.forbidden, res.Body)
			}
			if strings.Contains(res.Body, "SQL") || strings.Contains(res.Body, "tenant_users_availability_check") {
				t.Fatalf("422 response leaked internal detail: %s", res.Body)
			}
		})
	}

	member := loadPresenceUnitMembership(t, ctx, tenant.ID, user.ID)
	if member.Availability != "away" || member.LastActiveAt == nil || !member.LastActiveAt.UTC().Equal(t0) {
		t.Fatalf("expected membership unchanged after 422s, got %+v", member)
	}
	if _, found, err := (services.AgentCache{}).GetPresence(ctx, tenant.ID, user.ID); err != nil || found {
		t.Fatalf("expected no cache write on 422s, found=%v err=%v", found, err)
	}
	if events := recorder.Events(); len(events) != 0 {
		t.Fatalf("expected 0 broadcasts on 422s, got %+v", events)
	}
}

func TestAvailabilityUpdatesAllStatesSyncsCacheAndBroadcastsOnChangeOnly(t *testing.T) {
	client := newAvailabilityTestClient(t)
	ctx := client.Context()

	t0 := time.Date(2026, 12, 30, 14, 0, 0, 0, time.UTC)
	client.TravelTo(t0)

	user := seedPresenceUnitUser(t, client, "Avail Sync Agent", "avail-sync@example.test")
	otherUser := seedPresenceUnitUser(t, client, "Avail Sync Other", "avail-sync-other@example.test")
	tenantA := seedPresenceUnitTenant(t, ctx, "Avail Tenant A", "avail-a")
	tenantB := seedPresenceUnitTenant(t, ctx, "Avail Tenant B", "avail-b")

	seedPresenceUnitMembership(t, ctx, tenantA.ID, user.ID, "offline", nil)
	seedPresenceUnitMembership(t, ctx, tenantB.ID, user.ID, "offline", nil)
	seedPresenceUnitMembership(t, ctx, tenantB.ID, otherUser.ID, "offline", nil)
	agentA := seedPresenceUnitAgent(t, ctx, tenantA.ID, user.ID, "Avail Sync Agent")

	grantPresenceUnitPrivileges(t, ctx)

	recorder := useRecordingBroadcaster(t)
	authedA := client.WithoutRedirects().
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenantA.ID})

	// 1. Transition offline -> online (ignores forged tenant_id / user_id / agent_uuid).
	res1 := authedA.PostJSON("/test-presence/availability", map[string]any{
		"availability": "online",
		"tenant_id":    tenantB.ID,
		"user_id":      otherUser.ID,
		"agent_uuid":   str.UUID7(),
	})
	res1.AssertOK()
	if ct := res1.Header.Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}

	var body1 map[string]any
	if err := json.Unmarshal([]byte(res1.Body), &body1); err != nil {
		t.Fatalf("unmarshal response 1: %v", err)
	}
	if body1["availability"] != "online" || !sameInstant(body1["last_active_at"], t0.Format(time.RFC3339Nano)) {
		t.Fatalf("unexpected response 1 body: %v", body1)
	}
	if _, hasTenantID := body1["tenant_id"]; hasTenantID {
		t.Fatal("response must not expose tenant_id")
	}
	if _, hasUserID := body1["user_id"]; hasUserID {
		t.Fatal("response must not expose user_id")
	}

	// Forged targets remain untouched.
	for _, untouched := range []struct {
		tenantID int64
		userID   int64
	}{
		{tenantID: tenantB.ID, userID: user.ID},
		{tenantID: tenantB.ID, userID: otherUser.ID},
	} {
		m := loadPresenceUnitMembership(t, ctx, untouched.tenantID, untouched.userID)
		if m.Availability != "offline" || m.LastActiveAt != nil {
			t.Fatalf("expected (%d, %d) untouched, got %+v", untouched.tenantID, untouched.userID, m)
		}
	}

	// 2. Transition online -> away.
	t1 := t0.Add(20 * time.Second)
	client.TravelTo(t1)
	res2 := authedA.PostJSON("/test-presence/availability", map[string]any{"availability": "away"})
	res2.AssertOK()

	// 3. Repeat away -> away at t2: DB & cache last_active_at update, NO broadcast emitted.
	t2 := t1.Add(15 * time.Second)
	client.TravelTo(t2)
	res3 := authedA.PostJSON("/test-presence/availability", map[string]any{"availability": "away"})
	res3.AssertOK()

	var body3 map[string]any
	if err := json.Unmarshal([]byte(res3.Body), &body3); err != nil {
		t.Fatalf("unmarshal response 3: %v", err)
	}
	if body3["availability"] != "away" || !sameInstant(body3["last_active_at"], t2.Format(time.RFC3339Nano)) {
		t.Fatalf("unexpected response 3 body: %v", body3)
	}

	cachedAway, found, err := (services.AgentCache{}).GetPresence(ctx, tenantA.ID, user.ID)
	if err != nil || !found {
		t.Fatalf("GetPresence(away) found=%v err=%v", found, err)
	}
	if cachedAway.Availability != "away" || !cachedAway.LastActiveAt.UTC().Equal(t2) {
		t.Fatalf("cachedAway = %+v, want availability=away last_active_at=%v", cachedAway, t2)
	}

	// 4. Transition away -> offline.
	t3 := t2.Add(10 * time.Second)
	client.TravelTo(t3)
	res4 := authedA.PostJSON("/test-presence/availability", map[string]any{"availability": "offline"})
	res4.AssertOK()

	memberFinal := loadPresenceUnitMembership(t, ctx, tenantA.ID, user.ID)
	if memberFinal.Availability != "offline" || memberFinal.LastActiveAt == nil || !memberFinal.LastActiveAt.UTC().Equal(t3) {
		t.Fatalf("memberFinal = %+v, want availability=offline last_active_at=%v", memberFinal, t3)
	}

	cachedOffline, found, err := (services.AgentCache{}).GetPresence(ctx, tenantA.ID, user.ID)
	if err != nil || !found {
		t.Fatalf("GetPresence(offline) found=%v err=%v", found, err)
	}
	if cachedOffline.Availability != "offline" || !cachedOffline.LastActiveAt.UTC().Equal(t3) {
		t.Fatalf("cachedOffline = %+v, want availability=offline last_active_at=%v", cachedOffline, t3)
	}

	// Exactly 3 broadcasts: offline->online, online->away, away->offline (no broadcast for away->away).
	events := recorder.Events()
	if len(events) != 3 {
		t.Fatalf("recorded %d events, want 3: %+v", len(events), events)
	}

	wantTransitions := []struct {
		availability string
		lastActive   time.Time
	}{
		{availability: "online", lastActive: t0},
		{availability: "away", lastActive: t1},
		{availability: "offline", lastActive: t3},
	}
	wantChannels := []string{"private-tenant." + tenantA.UUID + ".inboxes"}
	for i, want := range wantTransitions {
		ev := events[i]
		if ev.EventName != ws.EventAvailabilityUpdated {
			t.Fatalf("events[%d].EventName = %q, want %q", i, ev.EventName, ws.EventAvailabilityUpdated)
		}
		if !reflect.DeepEqual(ev.Channels, wantChannels) {
			t.Fatalf("events[%d].Channels = %v, want %v", i, ev.Channels, wantChannels)
		}
		if ev.Payload["tenant_uuid"] != tenantA.UUID ||
			ev.Payload["agent_uuid"] != agentA.UUID ||
			ev.Payload["agent_kind"] != models.AgentKindHuman ||
			ev.Payload["availability"] != want.availability ||
			!sameInstant(ev.Payload["last_active_at"], want.lastActive.Format(time.RFC3339Nano)) {
			t.Fatalf("events[%d].Payload mismatch: %+v", i, ev.Payload)
		}
	}

	// Member without an agents row omits agent_uuid in broadcast.
	authedB := client.WithoutRedirects().
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenantB.ID})
	authedB.PostJSON("/test-presence/availability", map[string]any{"availability": "away"}).AssertOK()

	events = recorder.Events()
	if len(events) != 4 {
		t.Fatalf("recorded %d events after tenantB update, want 4", len(events))
	}
	if _, ok := events[3].Payload["agent_uuid"]; ok {
		t.Fatalf("expected agent_uuid omitted for member without agents row, got %+v", events[3].Payload)
	}
}

func TestAvailabilityRollbackAndErrorHandlingConventions(t *testing.T) {
	t.Run("rolled back transaction skips AgentCache and broadcast", func(t *testing.T) {
		client := newAvailabilityTestClient(t)
		ctx := client.Context()

		t0 := time.Date(2026, 12, 30, 15, 0, 0, 0, time.UTC)
		client.TravelTo(t0)

		user := seedPresenceUnitUser(t, client, "Avail Rollback Agent", "avail-rb@example.test")
		tenant := seedPresenceUnitTenant(t, ctx, "Avail Rollback Tenant", "avail-rb")
		seedPresenceUnitMembership(t, ctx, tenant.ID, user.ID, "offline", nil)
		seedPresenceUnitAgent(t, ctx, tenant.ID, user.ID, "Avail Rollback Agent")

		grantPresenceUnitPrivileges(t, ctx)

		recorder := useRecordingBroadcaster(t)
		authed := client.WithoutRedirects().
			ActingAs(&user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})

		authed.PostJSON("/test-presence/availability-abort", map[string]any{
			"availability": "away",
		}).AssertStatus(http.StatusInternalServerError)

		member := loadPresenceUnitMembership(t, ctx, tenant.ID, user.ID)
		if member.Availability != "offline" {
			t.Fatalf("membership availability = %q after rollback, want offline", member.Availability)
		}
		if _, found, err := (services.AgentCache{}).GetPresence(ctx, tenant.ID, user.ID); err != nil || found {
			t.Fatalf("expected no cache write after rollback, found=%v err=%v", found, err)
		}
		if events := recorder.Events(); len(events) != 0 {
			t.Fatalf("expected 0 broadcasts after rollback, got %+v", events)
		}
	})

	t.Run("post-commit cache error preserves DB commit, returns 200, and stops before broadcast", func(t *testing.T) {
		failingStore := &failingPutCacheStore{
			MemoryStore: cache.NewMemoryStore(),
			putErr:      errors.New("injected cache outage"),
		}
		client := newAvailabilityTestClient(t, laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
			origRegister := options.Register
			options.Register = func(app *laravel.Registrar) error {
				if origRegister != nil {
					if err := origRegister(app); err != nil {
						return err
					}
				}
				app.CacheStore("failing", failingStore)
				return nil
			}
		}), laraveltest.Env(map[string]string{
			"CACHE_STORE": "failing",
		}))
		ctx := client.Context()

		user := seedPresenceUnitUser(t, client, "Avail CacheFail Agent", "avail-cf@example.test")
		tenant := seedPresenceUnitTenant(t, ctx, "Avail CacheFail Tenant", "avail-cf")
		seedPresenceUnitMembership(t, ctx, tenant.ID, user.ID, "offline", nil)
		seedPresenceUnitAgent(t, ctx, tenant.ID, user.ID, "Avail CacheFail Agent")

		grantPresenceUnitPrivileges(t, ctx)

		recorder := useRecordingBroadcaster(t)
		authed := client.WithoutRedirects().
			ActingAs(&user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})

		authed.PostJSON("/test-presence/availability", map[string]any{
			"availability": "away",
		}).AssertOK()

		member := loadPresenceUnitMembership(t, ctx, tenant.ID, user.ID)
		if member.Availability != "away" {
			t.Fatalf("membership availability = %q after cache error, want away", member.Availability)
		}
		if events := recorder.Events(); len(events) != 0 {
			t.Fatalf("expected 0 broadcasts when post-commit cache sync errors, got %+v", events)
		}
	})
}
