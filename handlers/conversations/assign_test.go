package conversations_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/str"

	"app/conversation"
	"app/handlers/conversations"
	"app/middleware"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

func newAssignTestClient(t *testing.T) *laraveltest.Client {
	t.Helper()

	return tests.New(t, laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
		origWeb := options.Routes.Web
		options.Routes.Web = func(route *routing.Router, cfg *config.Config) {
			if origWeb != nil {
				origWeb(route, cfg)
			}

			route.Middleware(auth.Authenticate{}, middleware.TenantContextTx{}).Group(func(route *routing.Router) {
				route.Get("/conversations/{uuid}/assign-method-probe", conversations.Assign).Where("uuid", routing.UUID)
				route.Put("/conversations/{uuid}/assign-method-probe", conversations.Assign).Where("uuid", routing.UUID)
				route.Delete("/conversations/{uuid}/assign-method-probe", conversations.Assign).Where("uuid", routing.UUID)
			})
		}
	}))
}

func seedAdditionalHumanAgent(
	t *testing.T,
	ctx context.Context,
	tenantID int64,
	actorUserID int64,
	slug string,
	displayName string,
	isActive bool,
) models.Agent {
	t.Helper()

	userID, err := db.SelectOne[int64](ctx, `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES (?, ?, 'hashed-password', NOW(), NOW())
		RETURNING id
	`, "Agent "+slug, slug+"@example.test")
	if err != nil {
		t.Fatalf("insert agent user %q: %v", slug, err)
	}

	var agent models.Agent
	if err := (services.TenantContext{}).WithTenantTx(ctx, tenantID, actorUserID, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
			VALUES (?, ?, 'agent', 'online', NOW(), NOW())
		`, tenantID, userID); err != nil {
			return err
		}

		agent = models.Agent{
			TenantID:    tenantID,
			UUID:        str.UUID7(),
			Kind:        models.AgentKindHuman,
			UserID:      &userID,
			DisplayName: displayName,
			IsActive:    true,
		}
		if err := model.Create(txCtx, &agent); err != nil {
			return err
		}
		if !isActive {
			if err := model.Update(txCtx, &agent, db.Values{"is_active": false}); err != nil {
				return err
			}
			agent.IsActive = false
		}
		return nil
	}); err != nil {
		t.Fatalf("seed additional human agent %q: %v", slug, err)
	}

	return agent
}

func TestAssignHandler(t *testing.T) {
	t.Run("returns 405 for non-POST methods and 404 for missing or out-of-tenant conversations", func(t *testing.T) {
		client := newAssignTestClient(t)
		ctx := client.Context()

		fix := seedActionsFixture(t, client, "assign-405-404", "assign-405-404@example.test", true, true)
		otherFix := seedActionsFixture(t, client, "assign-other-404", "assign-other-404@example.test", true, true)
		grantActionPrivileges(t, ctx)

		recorder := useRecordingBroadcaster(t)
		dispatched := eventtest.New(client)

		authed := client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID})

		authed.Get("/conversations/" + fix.conv.UUID + "/assign-method-probe").AssertStatus(http.StatusMethodNotAllowed)
		authed.PutJSON("/conversations/"+fix.conv.UUID+"/assign-method-probe", map[string]any{
			"agent_uuid": fix.humanAgent.UUID,
		}).AssertStatus(http.StatusMethodNotAllowed)
		authed.Delete("/conversations/" + fix.conv.UUID + "/assign-method-probe").AssertStatus(http.StatusMethodNotAllowed)

		// Missing conversation -> sanitized 404.
		authed.PostJSON("/conversations/"+str.UUID7()+"/assign", map[string]any{
			"agent_uuid": fix.humanAgent.UUID,
		}).AssertStatus(http.StatusNotFound)

		// Out-of-tenant conversation -> sanitized 404 (even with an invalid body).
		client.WithoutRedirects().
			ActingAs(&otherFix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: otherFix.tenant.ID}).
			PostJSON("/conversations/"+fix.conv.UUID+"/assign", map[string]any{
				"agent_uuid": "not-a-uuid",
			}).
			AssertStatus(http.StatusNotFound)

		assertNothingRecorded(t, recorder)
		dispatched.AssertNotDispatched[conversation.ConversationAssigned]()
		dispatched.AssertNotDispatched[conversation.ConversationUpdated]()
		dispatched.AssertNotDispatched[conversation.MessageSent]()
	})

	t.Run("rejects malformed missing other-tenant AI and inactive agent targets with sanitized 422", func(t *testing.T) {
		client := newAssignTestClient(t)
		ctx := client.Context()

		fix := seedActionsFixture(t, client, "assign-reject", "assign-reject@example.test", true, true)
		inactiveHuman := seedAdditionalHumanAgent(t, ctx, fix.tenant.ID, fix.user.ID, "assign-inactive", "Inactive Human", false)
		aiAgent := seedSimulateInboundAIRuntime(t, ctx, fix, 1000, true, false)
		otherFix := seedActionsFixture(t, client, "assign-other-agent", "assign-other-agent@example.test", true, true)
		grantActionPrivileges(t, ctx)

		recorder := useRecordingBroadcaster(t)
		dispatched := eventtest.New(client)

		authed := client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID})

		cases := []struct {
			name      string
			payload   map[string]any
			forbidden string
		}{
			{name: "missing field", payload: map[string]any{}},
			{name: "empty string", payload: map[string]any{"agent_uuid": ""}},
			{name: "whitespace", payload: map[string]any{"agent_uuid": "   "}},
			{name: "null value", payload: map[string]any{"agent_uuid": nil}},
			{name: "non-string", payload: map[string]any{"agent_uuid": 123}},
			{name: "malformed uuid", payload: map[string]any{"agent_uuid": "not-a-uuid"}, forbidden: "not-a-uuid"},
			{name: "compact uuid without hyphens", payload: map[string]any{"agent_uuid": "550e8400e29b41d4a716446655440000"}, forbidden: "550e8400e29b41d4a716446655440000"},
			{name: "xss payload", payload: map[string]any{"agent_uuid": "<script>alert(1)</script>"}, forbidden: "<script>"},
			{name: "missing agent uuid", payload: map[string]any{"agent_uuid": str.UUID7()}},
			{name: "other tenant agent", payload: map[string]any{"agent_uuid": otherFix.humanAgent.UUID}, forbidden: otherFix.humanAgent.UUID},
			{name: "ai agent", payload: map[string]any{"agent_uuid": aiAgent.UUID}, forbidden: aiAgent.UUID},
			{name: "inactive human agent", payload: map[string]any{"agent_uuid": inactiveHuman.UUID}, forbidden: inactiveHuman.UUID},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				res := authed.PostJSON("/conversations/"+fix.conv.UUID+"/assign", tc.payload).
					AssertStatus(http.StatusUnprocessableEntity).
					AssertInvalid("agent_uuid")

				if tc.forbidden != "" && strings.Contains(res.Body, tc.forbidden) {
					t.Fatalf("422 response echoed raw input %q: %s", tc.forbidden, res.Body)
				}
				if strings.Contains(res.Body, "SQL") || strings.Contains(res.Body, "agents") {
					t.Fatalf("422 response leaked internal detail: %s", res.Body)
				}
			})
		}

		// Inertia requests redirect back with validation errors instead of raw JSON 422.
		inertiaRes := authed.WithHeader("X-Inertia", "true").
			Post("/conversations/"+fix.conv.UUID+"/assign", url.Values{
				"agent_uuid": {inactiveHuman.UUID},
			})
		inertiaRes.AssertInvalid("agent_uuid")

		assertNothingRecorded(t, recorder)
		dispatched.AssertNotDispatched[conversation.ConversationAssigned]()
		dispatched.AssertNotDispatched[conversation.ConversationUpdated]()
		dispatched.AssertNotDispatched[conversation.MessageSent]()
	})

	t.Run("assigns active human agent pauses AI resets unread_count creates single agent_assigned note and publishes post-commit", func(t *testing.T) {
		client := newAssignTestClient(t)
		ctx := client.Context()

		fix := seedActionsFixture(t, client, "assign-ok", "assign-ok@example.test", true, true)
		targetAgent := seedAdditionalHumanAgent(t, ctx, fix.tenant.ID, fix.user.ID, "assign-target", "  Mateo\tSilva\nSupport  ", true)
		aiAgent := seedSimulateInboundAIRuntime(t, ctx, fix, 1000, true, true)
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conv, db.Values{"unread_count": 5})
		}); err != nil {
			t.Fatalf("seed unread_count: %v", err)
		}
		grantActionPrivileges(t, ctx)

		frozen := time.Date(2026, 12, 30, 12, 30, 0, 0, time.UTC)
		client.TravelTo(frozen)

		probe := useCommitProbe(t)
		dispatched := eventtest.New(client)

		res := client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
			PostJSON("/conversations/"+fix.conv.UUID+"/assign", map[string]any{
				"agent_uuid": strings.ToUpper(targetAgent.UUID),
			})
		res.AssertOK()

		var body map[string]any
		if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
			t.Fatalf("unmarshal assign response: %v", err)
		}
		if body["uuid"] != fix.conv.UUID ||
			body["ai_paused"] != true ||
			body["ai_pause_reason"] != "human_takeover" ||
			body["assigned_agent_uuid"] != targetAgent.UUID ||
			body["unread_count"] != float64(0) {
			t.Fatalf("unexpected assign response body: %v", body)
		}

		var stored models.Conversation
		var notes []models.Message
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			var err error
			stored, err = model.Query[models.Conversation]().WhereEq("id", fix.conv.ID).First(txCtx)
			if err != nil {
				return err
			}
			notes, err = model.Query[models.Message]().
				WhereEq("tenant_id", fix.tenant.ID).
				WhereEq("conversation_id", fix.conv.ID).
				WhereEq("direction", models.MessageDirectionInternalNote).
				Get(txCtx)
			return err
		}); err != nil {
			t.Fatalf("load persisted state: %v", err)
		}

		if stored.AssignedAgentID == nil || *stored.AssignedAgentID != targetAgent.ID {
			t.Fatalf("assigned_agent_id = %v, want %d", stored.AssignedAgentID, targetAgent.ID)
		}
		if !stored.AIPaused || stored.AIPausedAt == nil || !stored.AIPausedAt.Equal(frozen) {
			t.Fatalf("ai_paused=%v ai_paused_at=%v, want true @ %v", stored.AIPaused, stored.AIPausedAt, frozen)
		}
		if stored.AIPauseReason == nil || *stored.AIPauseReason != "human_takeover" {
			t.Fatalf("ai_pause_reason = %v, want human_takeover", stored.AIPauseReason)
		}
		if stored.UnreadCount != 0 {
			t.Fatalf("unread_count = %d, want 0", stored.UnreadCount)
		}
		if !stored.UpdatedAt.Equal(frozen) {
			t.Fatalf("updated_at = %v, want %v", stored.UpdatedAt, frozen)
		}

		if len(notes) != 1 || notes[0].SenderType != models.MessageSenderTypeSystem || notes[0].SenderAgentID != nil {
			t.Fatalf("unexpected system notes: %+v", notes)
		}
		if notes[0].Body != "Conversation assigned to a human agent." {
			t.Fatalf("note body = %q", notes[0].Body)
		}
		meta := notes[0].ChannelMetadata.V
		if _, hasControlEvent := meta["control_event"]; hasControlEvent {
			t.Fatalf("did not expect control_event in metadata: %v", meta)
		}
		gotEvent, gotParams := models.ExtractSystemEvent(meta)
		if gotEvent == nil || *gotEvent != models.SystemEventAgentAssigned {
			t.Fatalf("system_event = %v (raw=%v), want %q", gotEvent, meta["system_event"], models.SystemEventAgentAssigned)
		}
		wantParams := map[string]string{models.SystemParamAgentName: "Mateo Silva Support"}
		if !reflect.DeepEqual(gotParams, wantParams) {
			t.Fatalf("system_params = %v, want %v", gotParams, wantParams)
		}

		inTx := probe.InTx()
		if len(inTx) != 3 {
			t.Fatalf("probe recorded %d publishes, want 3", len(inTx))
		}
		for i, txActive := range inTx {
			if txActive {
				t.Fatalf("publish %d observed an active transaction", i)
			}
		}

		events := probe.Events()
		if len(events) != 3 {
			t.Fatalf("recorded %d events, want 3: %+v", len(events), events)
		}
		if events[0].EventName != ws.EventConversationAssigned ||
			events[1].EventName != ws.EventConversationUpdated ||
			events[2].EventName != ws.EventInternalNoteCreated {
			t.Fatalf("unexpected event order: %+v", events)
		}
		if events[0].Payload["agent_uuid"] != targetAgent.UUID ||
			events[0].Payload["agent_kind"] != models.AgentKindHuman ||
			events[0].Payload["previous_agent_uuid"] != aiAgent.UUID ||
			events[0].Payload["previous_agent_kind"] != models.AgentKindAI {
			t.Fatalf("unexpected conversation.assigned payload: %v", events[0].Payload)
		}
		wantFields := []any{"ai_paused", "ai_paused_at", "ai_pause_reason", "assigned_agent_id", "unread_count"}
		if !reflect.DeepEqual(events[1].Payload["updated_fields"], wantFields) {
			t.Fatalf("updated_fields = %v, want %v", events[1].Payload["updated_fields"], wantFields)
		}
		if events[1].Payload["agent_uuid"] != targetAgent.UUID || events[1].Payload["agent_kind"] != models.AgentKindHuman {
			t.Fatalf("unexpected conversation.updated agent payload: %v", events[1].Payload)
		}
		if events[2].Payload["sender_type"] != models.MessageSenderTypeSystem {
			t.Fatalf("internal note sender_type = %v, want system", events[2].Payload["sender_type"])
		}

		dispatched.AssertDispatchedTimes[conversation.ConversationAssigned](1)
		dispatched.AssertDispatchedTimes[conversation.ConversationUpdated](1)
		dispatched.AssertDispatchedTimes[conversation.MessageSent](1)
	})

	t.Run("preserves existing pause audit history and initializes missing fields", func(t *testing.T) {
		earlierPausedAt := time.Date(2026, 12, 28, 9, 30, 0, 0, time.UTC)
		frozen := time.Date(2026, 12, 30, 13, 15, 0, 0, time.UTC)

		cases := []struct {
			name            string
			slug            string
			aiPaused        bool
			aiPausedAt      *time.Time
			aiPauseReason   *string
			wantPausedAt    time.Time
			wantPauseReason string
		}{
			{
				name:            "already paused with jev_handoff preserves timestamp and reason",
				slug:            "assign-preserve-jev",
				aiPaused:        true,
				aiPausedAt:      &earlierPausedAt,
				aiPauseReason:   new("jev_handoff"),
				wantPausedAt:    earlierPausedAt,
				wantPauseReason: "jev_handoff",
			},
			{
				name:            "paused with whitespace reason preserves timestamp and sets human_takeover",
				slug:            "assign-preserve-ws",
				aiPaused:        true,
				aiPausedAt:      &earlierPausedAt,
				aiPauseReason:   new("   \t\n "),
				wantPausedAt:    earlierPausedAt,
				wantPauseReason: "human_takeover",
			},
			{
				name:            "paused without timestamp or reason initializes both",
				slug:            "assign-init-paused",
				aiPaused:        true,
				aiPausedAt:      nil,
				aiPauseReason:   nil,
				wantPausedAt:    frozen,
				wantPauseReason: "human_takeover",
			},
			{
				name:            "unpaused with stale timestamp and existing reason updates timestamp and preserves reason",
				slug:            "assign-init-unpaused",
				aiPaused:        false,
				aiPausedAt:      &earlierPausedAt,
				aiPauseReason:   new("media_policy_handoff"),
				wantPausedAt:    frozen,
				wantPauseReason: "media_policy_handoff",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				client := newAssignTestClient(t)
				ctx := client.Context()

				fix := seedActionsFixture(t, client, tc.slug, tc.slug+"@example.test", true, true)
				targetAgent := seedAdditionalHumanAgent(t, ctx, fix.tenant.ID, fix.user.ID, tc.slug+"-target", "Lucía Pérez", true)
				if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
					return model.Update(txCtx, &fix.conv, db.Values{
						"ai_paused":       tc.aiPaused,
						"ai_paused_at":    tc.aiPausedAt,
						"ai_pause_reason": tc.aiPauseReason,
						"unread_count":    2,
					})
				}); err != nil {
					t.Fatalf("seed case state: %v", err)
				}
				grantActionPrivileges(t, ctx)

				client.TravelTo(frozen)
				probe := useCommitProbe(t)

				res := client.WithoutRedirects().
					ActingAs(&fix.user).
					WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
					PostJSON("/conversations/"+fix.conv.UUID+"/assign", map[string]any{
						"agent_uuid": targetAgent.UUID,
					})
				res.AssertOK()

				var stored models.Conversation
				var notes []models.Message
				if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
					var err error
					stored, err = model.Query[models.Conversation]().WhereEq("id", fix.conv.ID).First(txCtx)
					if err != nil {
						return err
					}
					notes, err = model.Query[models.Message]().
						WhereEq("tenant_id", fix.tenant.ID).
						WhereEq("conversation_id", fix.conv.ID).
						WhereEq("direction", models.MessageDirectionInternalNote).
						Get(txCtx)
					return err
				}); err != nil {
					t.Fatalf("load persisted state: %v", err)
				}

				if stored.AssignedAgentID == nil || *stored.AssignedAgentID != targetAgent.ID {
					t.Fatalf("assigned_agent_id = %v, want %d", stored.AssignedAgentID, targetAgent.ID)
				}
				if !stored.AIPaused || stored.AIPausedAt == nil || !stored.AIPausedAt.Equal(tc.wantPausedAt) {
					t.Fatalf("ai_paused=%v ai_paused_at=%v, want true @ %v", stored.AIPaused, stored.AIPausedAt, tc.wantPausedAt)
				}
				if stored.AIPauseReason == nil || *stored.AIPauseReason != tc.wantPauseReason {
					t.Fatalf("ai_pause_reason = %v, want %q", stored.AIPauseReason, tc.wantPauseReason)
				}
				if stored.UnreadCount != 0 {
					t.Fatalf("unread_count = %d, want 0", stored.UnreadCount)
				}
				if len(notes) != 1 {
					t.Fatalf("note count = %d, want 1", len(notes))
				}
				if _, hasControlEvent := notes[0].ChannelMetadata.V["control_event"]; hasControlEvent {
					t.Fatalf("did not expect control_event in metadata: %v", notes[0].ChannelMetadata.V)
				}
				if events := probe.Events(); len(events) != 3 {
					t.Fatalf("recorded %d events, want 3", len(events))
				}
			})
		}
	})

	t.Run("redirects Inertia submissions and propagates broadcast publication errors", func(t *testing.T) {
		client := newAssignTestClient(t)
		ctx := client.Context()

		fix := seedActionsFixture(t, client, "assign-inertia-err", "assign-inertia-err@example.test", true, true)
		grantActionPrivileges(t, ctx)

		recorder := useRecordingBroadcaster(t)
		inertiaRes := client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
			WithHeader("X-Inertia", "true").
			Post("/conversations/"+fix.conv.UUID+"/assign", url.Values{
				"agent_uuid": {fix.humanAgent.UUID},
			})
		inertiaRes.AssertStatus(http.StatusSeeOther)
		if loc := inertiaRes.Header.Get("Location"); !strings.HasSuffix(loc, "/conversations/"+fix.conv.UUID) {
			t.Fatalf("expected 303 Location ending in /conversations/%s, got %q", fix.conv.UUID, loc)
		}
		if got := len(recorder.Events()); got != 3 {
			t.Fatalf("recorded %d events on Inertia assign, want 3", got)
		}

		recorder2 := useRecordingBroadcaster(t)
		recorder2.SetCallError(ws.EventConversationUpdated, errors.New("reverb down"))

		client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
			PostJSON("/conversations/"+fix.conv.UUID+"/assign", map[string]any{
				"agent_uuid": fix.humanAgent.UUID,
			}).
			AssertStatus(http.StatusOK)

		events := recorder2.Events()
		if len(events) != 1 || events[0].EventName != ws.EventConversationAssigned {
			t.Fatalf("expected only conversation.assigned before failure, got %+v", events)
		}
	})
}
