package conversations_test

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/str"
	"go.laravel.com/urls"
	"go.laravel.com/web"

	"app/conversation"
	"app/middleware"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

func TestMarkReadHandler(t *testing.T) {
	t.Run("requires authentication active tenant CSRF and RLS-safe 404", func(t *testing.T) {
		client := tests.New(t)
		ctx := client.Context()

		fix := seedActionsFixture(t, client, "read-auth", "read-auth@example.test", true, true)
		otherFix := seedActionsFixture(t, client, "read-other", "read-other@example.test", true, true)
		grantActionPrivileges(t, ctx)

		recorder := useRecordingBroadcaster(t)
		dispatched := eventtest.New(client)

		path := "/conversations/" + fix.conv.UUID + "/read"
		client.WithoutRedirects().Post(path, nil).AssertRedirect("/login")
		client.WithoutRedirects().ActingAs(&fix.user).Post(path, nil).AssertRedirect("/login")
		client.WithHeader("Sec-Fetch-Site", "cross-site").Post(path, nil).AssertStatus(http.StatusForbidden)

		authedOther := client.WithoutRedirects().
			ActingAs(&otherFix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: otherFix.tenant.ID})

		authedOther.PostJSON(path, nil).AssertStatus(http.StatusNotFound)
		authedOther.PostJSON("/conversations/"+str.UUID7()+"/read", nil).AssertStatus(http.StatusNotFound)
		authedOther.PostJSON("/conversations/not-a-uuid/read", nil).AssertStatus(http.StatusNotFound)

		assertNothingRecorded(t, recorder)
		dispatched.AssertNotDispatched[conversation.ConversationUpdated]()
	})

	t.Run("clears positive unread_count updates updated_at and publishes post-commit idempotently", func(t *testing.T) {
		client := tests.New(t)
		ctx := client.Context()

		fix := seedActionsFixture(t, client, "read-ok", "read-ok@example.test", true, true)
		initialUpdatedAt := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conv, db.Values{
				"assigned_agent_id": fix.humanAgent.ID,
				"unread_count":      5,
				"updated_at":        initialUpdatedAt,
			})
		}); err != nil {
			t.Fatalf("seed unread conversation: %v", err)
		}
		grantActionPrivileges(t, ctx)

		readAt := time.Date(2026, 12, 29, 16, 30, 0, 0, time.UTC)
		client.TravelTo(readAt)

		probe := useCommitProbe(t)
		dispatched := eventtest.New(client)

		authed := client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID})

		// First mark-read transitions unread_count 5 -> 0 and emits post-commit.
		res := authed.PostJSON("/conversations/"+fix.conv.UUID+"/read", nil)
		res.AssertOK()

		var body map[string]any
		if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
			t.Fatalf("unmarshal read response: %v", err)
		}
		wantBody := map[string]any{
			"uuid":         fix.conv.UUID,
			"unread_count": float64(0),
		}
		if !reflect.DeepEqual(body, wantBody) {
			t.Fatalf("response body = %v, want %v", body, wantBody)
		}

		var stored models.Conversation
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			var err error
			stored, err = model.Query[models.Conversation]().WhereEq("id", fix.conv.ID).First(txCtx)
			return err
		}); err != nil {
			t.Fatalf("reload conversation: %v", err)
		}
		if stored.UnreadCount != 0 {
			t.Fatalf("unread_count = %d, want 0", stored.UnreadCount)
		}
		if !stored.UpdatedAt.Equal(readAt) {
			t.Fatalf("updated_at = %v, want %v", stored.UpdatedAt, readAt)
		}

		inTx := probe.InTx()
		if len(inTx) != 1 || inTx[0] {
			t.Fatalf("expected 1 post-commit publish, got inTx=%v", inTx)
		}
		events := probe.Events()
		if len(events) != 1 || events[0].EventName != ws.EventConversationUpdated {
			t.Fatalf("expected 1 conversation.updated event, got %+v", events)
		}
		wantFields := []any{"unread_count"}
		if !reflect.DeepEqual(events[0].Payload["updated_fields"], wantFields) {
			t.Fatalf("updated_fields = %v, want %v", events[0].Payload["updated_fields"], wantFields)
		}
		if events[0].Payload["unread_count"] != float64(0) {
			t.Fatalf("unread_count payload = %v, want 0", events[0].Payload["unread_count"])
		}
		if events[0].Payload["agent_uuid"] != fix.humanAgent.UUID || events[0].Payload["agent_kind"] != models.AgentKindHuman {
			t.Fatalf("unexpected agent payload: %v", events[0].Payload)
		}
		dispatched.AssertDispatchedTimes[conversation.ConversationUpdated](1)

		// Second mark-read at a later time is a no-op on DB and emits nothing.
		later := readAt.Add(10 * time.Minute)
		client.TravelTo(later)

		res2 := authed.PostJSON("/conversations/"+fix.conv.UUID+"/read", nil)
		res2.AssertOK()
		var body2 map[string]any
		if err := json.Unmarshal([]byte(res2.Body), &body2); err != nil {
			t.Fatalf("unmarshal idempotent read response: %v", err)
		}
		if !reflect.DeepEqual(body2, wantBody) {
			t.Fatalf("idempotent response body = %v, want %v", body2, wantBody)
		}

		var storedAfter models.Conversation
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			var err error
			storedAfter, err = model.Query[models.Conversation]().WhereEq("id", fix.conv.ID).First(txCtx)
			return err
		}); err != nil {
			t.Fatalf("reload conversation after idempotent read: %v", err)
		}
		if !storedAfter.UpdatedAt.Equal(readAt) {
			t.Fatalf("idempotent read changed updated_at to %v, want unchanged %v", storedAfter.UpdatedAt, readAt)
		}
		if len(probe.Events()) != 1 {
			t.Fatalf("expected still 1 broadcast event after idempotent read, got %d", len(probe.Events()))
		}
		dispatched.AssertDispatchedTimes[conversation.ConversationUpdated](1)
	})

	t.Run("leaves initially unread_count=0 conversation unchanged without broadcasting", func(t *testing.T) {
		client := tests.New(t)
		ctx := client.Context()

		fix := seedActionsFixture(t, client, "read-zero", "read-zero@example.test", true, true)
		initialUpdatedAt := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conv, db.Values{
				"unread_count": 0,
				"updated_at":   initialUpdatedAt,
			})
		}); err != nil {
			t.Fatalf("seed already-read conversation: %v", err)
		}
		grantActionPrivileges(t, ctx)

		client.TravelTo(initialUpdatedAt.Add(time.Hour))
		recorder := useRecordingBroadcaster(t)
		dispatched := eventtest.New(client)

		res := client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
			PostJSON("/conversations/"+fix.conv.UUID+"/read", nil)
		res.AssertOK()

		var stored models.Conversation
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			var err error
			stored, err = model.Query[models.Conversation]().WhereEq("id", fix.conv.ID).First(txCtx)
			return err
		}); err != nil {
			t.Fatalf("reload conversation: %v", err)
		}
		if stored.UnreadCount != 0 || !stored.UpdatedAt.Equal(initialUpdatedAt) {
			t.Fatalf("expected unread_count=0 and updated_at=%v unchanged, got %d @ %v", initialUpdatedAt, stored.UnreadCount, stored.UpdatedAt)
		}

		assertNothingRecorded(t, recorder)
		dispatched.AssertNotDispatched[conversation.ConversationUpdated]()
	})

	t.Run("redirects with 303 SeeOther for Inertia requests", func(t *testing.T) {
		client := tests.New(t)
		ctx := client.Context()

		fix := seedActionsFixture(t, client, "read-inertia", "read-inertia@example.test", true, true)
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conv, db.Values{"unread_count": 2})
		}); err != nil {
			t.Fatalf("seed unread conversation: %v", err)
		}
		grantActionPrivileges(t, ctx)

		recorder := useRecordingBroadcaster(t)
		dispatched := eventtest.New(client)

		authed := client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID})

		inertiaRes := authed.WithHeader("X-Inertia", "true").
			Post("/conversations/"+fix.conv.UUID+"/read", nil)
		inertiaRes.AssertStatus(http.StatusSeeOther)
		if loc := inertiaRes.Header.Get("Location"); !strings.HasSuffix(loc, "/conversations/"+fix.conv.UUID) {
			t.Fatalf("expected 303 Location ending in /conversations/%s, got %q", fix.conv.UUID, loc)
		}

		assertRecordedTimes(t, recorder, ws.EventConversationUpdated, 1)
		dispatched.AssertDispatchedTimes[conversation.ConversationUpdated](1)

		// Repeating via Inertia when already read still redirects cleanly without extra events.
		inertiaRes2 := authed.WithHeader("X-Inertia", "true").
			Post("/conversations/"+fix.conv.UUID+"/read", nil)
		inertiaRes2.AssertStatus(http.StatusSeeOther)
		assertRecordedTimes(t, recorder, ws.EventConversationUpdated, 1)
		dispatched.AssertDispatchedTimes[conversation.ConversationUpdated](1)
	})

	t.Run("registers control and read routes under auth and TenantContextTx", func(t *testing.T) {
		client := tests.New(t, laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
			origWeb := options.Routes.Web
			options.Routes.Web = func(route *routing.Router, cfg *config.Config) {
				if origWeb != nil {
					origWeb(route, cfg)
				}
				route.Get("/probe-control-route-names/{uuid}", func(r *web.Request) *web.Response {
					conv := models.Conversation{UUID: r.PathValue("uuid")}
					out := map[string]string{}
					for key, name := range map[string]string{
						"take_control": "conversations.take_control",
						"return_to_ai": "conversations.return_to_ai",
						"read":         "conversations.read",
					} {
						link, err := urls.Route(r, name, &conv)
						if err != nil {
							return web.Fail(err)
						}
						out[key] = link
					}

					return web.JSON(out)
				}).Where("uuid", routing.UUID)
			}
		}))

		fix := seedActionsFixture(t, client, "read-routes", "read-routes@example.test", true, true)
		grantActionPrivileges(t, client.Context())
		useRecordingBroadcaster(t)

		client.Get("/probe-control-route-names/"+fix.conv.UUID).
			AssertOK().
			AssertJSONPath("take_control", "http://example.com/conversations/"+fix.conv.UUID+"/take-control").
			AssertJSONPath("return_to_ai", "http://example.com/conversations/"+fix.conv.UUID+"/return-to-ai").
			AssertJSONPath("read", "http://example.com/conversations/"+fix.conv.UUID+"/read")

		for _, suffix := range []string{"/take-control", "/return-to-ai", "/read"} {
			path := "/conversations/" + fix.conv.UUID + suffix
			// Auth middleware redirects guests to /login.
			client.WithoutRedirects().Post(path, nil).AssertRedirect("/login")
			// TenantContextTx redirects authenticated users missing active_tenant_id to /login.
			client.WithoutRedirects().ActingAs(&fix.user).Post(path, nil).AssertRedirect("/login")
		}

		authed := client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID})

		authed.PostJSON("/conversations/"+fix.conv.UUID+"/take-control", nil).AssertOK()
		authed.PostJSON("/conversations/"+fix.conv.UUID+"/read", nil).AssertOK()
		authed.PostJSON("/conversations/"+fix.conv.UUID+"/return-to-ai", nil).AssertStatus(http.StatusUnprocessableEntity)
	})
}
