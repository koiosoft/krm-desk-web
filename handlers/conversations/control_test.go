package conversations_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/conversation"
	"app/middleware"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

func newControlTestClient(t *testing.T) *laraveltest.Client {
	t.Helper()

	return tests.New(t)
}

func TestTakeControlHandler(t *testing.T) {
	t.Run("requires active human agent and RLS-scoped conversation", func(t *testing.T) {
		client := newControlTestClient(t)
		ctx := client.Context()

		fixNoAgent := seedActionsFixture(t, client, "ctrl-no-agent", "ctrl-no-agent@example.test", false, false)
		fixInactive := seedActionsFixture(t, client, "ctrl-inactive", "ctrl-inactive@example.test", true, false)
		fixOtherTenant := seedActionsFixture(t, client, "ctrl-other", "ctrl-other@example.test", true, true)
		grantActionPrivileges(t, ctx)

		recorder := useRecordingBroadcaster(t)
		dispatched := eventtest.New(client)

		// Missing human agent -> sanitized 403.
		res := client.WithoutRedirects().
			ActingAs(&fixNoAgent.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fixNoAgent.tenant.ID}).
			PostJSON("/conversations/"+fixNoAgent.conv.UUID+"/take-control", nil)
		res.AssertStatus(http.StatusForbidden)
		if !strings.Contains(res.Body, "active human agent") {
			t.Fatalf("expected sanitized 403 message, got: %s", res.Body)
		}

		// Inactive human agent -> sanitized 403.
		resInactive := client.WithoutRedirects().
			ActingAs(&fixInactive.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fixInactive.tenant.ID}).
			PostJSON("/conversations/"+fixInactive.conv.UUID+"/take-control", nil)
		resInactive.AssertStatus(http.StatusForbidden)

		// Cross-tenant or missing conversation -> RLS-safe 404.
		client.WithoutRedirects().
			ActingAs(&fixOtherTenant.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fixOtherTenant.tenant.ID}).
			PostJSON("/conversations/"+fixNoAgent.conv.UUID+"/take-control", nil).
			AssertStatus(http.StatusNotFound)

		client.WithoutRedirects().
			ActingAs(&fixOtherTenant.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fixOtherTenant.tenant.ID}).
			PostJSON("/conversations/"+str.UUID7()+"/take-control", nil).
			AssertStatus(http.StatusNotFound)

		assertNothingRecorded(t, recorder)
		dispatched.AssertNotDispatched[conversation.ConversationAssigned]()
		dispatched.AssertNotDispatched[conversation.ConversationUpdated]()
		dispatched.AssertNotDispatched[conversation.MessageSent]()
	})

	t.Run("assigns human agent pauses AI resets unread_count creates system note and publishes post-commit", func(t *testing.T) {
		client := newControlTestClient(t)
		ctx := client.Context()

		fix := seedActionsFixture(t, client, "ctrl-take", "ctrl-take@example.test", true, true)
		aiAgent := seedSimulateInboundAIRuntime(t, ctx, fix, 1000, true, true)
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conv, db.Values{"unread_count": 4})
		}); err != nil {
			t.Fatalf("seed unread_count: %v", err)
		}
		grantActionPrivileges(t, ctx)

		frozen := time.Date(2026, 12, 29, 14, 15, 0, 0, time.UTC)
		client.TravelTo(frozen)

		probe := useCommitProbe(t)
		dispatched := eventtest.New(client)

		res := client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
			PostJSON("/conversations/"+fix.conv.UUID+"/take-control", nil)
		res.AssertOK()

		var body map[string]any
		if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
			t.Fatalf("unmarshal take-control response: %v", err)
		}
		if body["uuid"] != fix.conv.UUID ||
			body["ai_paused"] != true ||
			body["ai_pause_reason"] != "human_takeover" ||
			body["assigned_agent_uuid"] != fix.humanAgent.UUID ||
			body["unread_count"] != float64(0) {
			t.Fatalf("unexpected take-control response body: %v", body)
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

		if stored.AssignedAgentID == nil || *stored.AssignedAgentID != fix.humanAgent.ID {
			t.Fatalf("assigned_agent_id = %v, want %d", stored.AssignedAgentID, fix.humanAgent.ID)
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
		if len(notes) != 1 || notes[0].SenderType != models.MessageSenderTypeSystem || notes[0].SenderAgentID != nil {
			t.Fatalf("unexpected system notes: %+v", notes)
		}
		if notes[0].Body != "Human agent took control of the conversation." {
			t.Fatalf("note body = %q", notes[0].Body)
		}
		assertControlSystemNoteMetadata(t, notes[0], "human_takeover", models.SystemEventHumanTakeover, map[string]any{
			"ai_pause_reason": "human_takeover",
		}, map[string]string{
			models.SystemParamAgentName: fix.humanAgent.DisplayName,
		})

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
		if events[0].Payload["agent_uuid"] != fix.humanAgent.UUID ||
			events[0].Payload["previous_agent_uuid"] != aiAgent.UUID ||
			events[0].Payload["previous_agent_kind"] != models.AgentKindAI {
			t.Fatalf("unexpected conversation.assigned payload: %v", events[0].Payload)
		}
		wantFields := []any{"ai_paused", "ai_paused_at", "ai_pause_reason", "assigned_agent_id", "unread_count"}
		if !reflect.DeepEqual(events[1].Payload["updated_fields"], wantFields) {
			t.Fatalf("updated_fields = %v, want %v", events[1].Payload["updated_fields"], wantFields)
		}
		if events[1].Payload["agent_uuid"] != fix.humanAgent.UUID || events[1].Payload["agent_kind"] != models.AgentKindHuman {
			t.Fatalf("unexpected conversation.updated agent payload: %v", events[1].Payload)
		}
		if events[2].Payload["sender_type"] != models.MessageSenderTypeSystem {
			t.Fatalf("internal note sender_type = %v, want system", events[2].Payload["sender_type"])
		}

		dispatched.AssertDispatchedTimes[conversation.ConversationAssigned](1)
		dispatched.AssertDispatchedTimes[conversation.ConversationUpdated](1)
		dispatched.AssertDispatchedTimes[conversation.MessageSent](1)
	})

	t.Run("preserves existing pause audit history while initializing missing fields and sanitizing system_params", func(t *testing.T) {
		earlierPausedAt := time.Date(2026, 12, 28, 9, 30, 0, 0, time.UTC)
		frozen := time.Date(2026, 12, 29, 14, 45, 0, 0, time.UTC)

		cases := []struct {
			name            string
			slug            string
			displayName     string
			aiPaused        bool
			aiPausedAt      *time.Time
			aiPauseReason   *string
			wantPausedAt    time.Time
			wantPauseReason string
			wantAgentParam  string
		}{
			{
				name:            "already paused with jev_handoff preserves timestamp and reason",
				slug:            "ctrl-preserve-jev",
				displayName:     "  Elena\tVega\nSupport  ",
				aiPaused:        true,
				aiPausedAt:      &earlierPausedAt,
				aiPauseReason:   new("jev_handoff"),
				wantPausedAt:    earlierPausedAt,
				wantPauseReason: "jev_handoff",
				wantAgentParam:  "Elena Vega Support",
			},
			{
				name:            "paused with whitespace reason preserves timestamp and sets human_takeover",
				slug:            "ctrl-preserve-ws",
				displayName:     "Mateo",
				aiPaused:        true,
				aiPausedAt:      &earlierPausedAt,
				aiPauseReason:   new("   \t\n "),
				wantPausedAt:    earlierPausedAt,
				wantPauseReason: "human_takeover",
				wantAgentParam:  "Mateo",
			},
			{
				name:            "paused without timestamp or reason initializes both",
				slug:            "ctrl-init-paused",
				displayName:     "Lucía",
				aiPaused:        true,
				aiPausedAt:      nil,
				aiPauseReason:   nil,
				wantPausedAt:    frozen,
				wantPauseReason: "human_takeover",
				wantAgentParam:  "Lucía",
			},
			{
				name:            "unpaused with stale timestamp and existing reason updates timestamp and preserves reason",
				slug:            "ctrl-init-unpaused",
				displayName:     "Sofía",
				aiPaused:        false,
				aiPausedAt:      &earlierPausedAt,
				aiPauseReason:   new("media_policy_handoff"),
				wantPausedAt:    frozen,
				wantPauseReason: "media_policy_handoff",
				wantAgentParam:  "Sofía",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				client := newControlTestClient(t)
				ctx := client.Context()

				fix := seedActionsFixture(t, client, tc.slug, tc.slug+"@example.test", true, true)
				if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
					if err := model.Update(txCtx, &fix.humanAgent, db.Values{
						"display_name": tc.displayName,
					}); err != nil {
						return err
					}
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
					PostJSON("/conversations/"+fix.conv.UUID+"/take-control", nil)
				res.AssertOK()

				var body map[string]any
				if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
					t.Fatalf("unmarshal take-control response: %v", err)
				}
				if body["ai_paused"] != true || body["ai_pause_reason"] != tc.wantPauseReason {
					t.Fatalf("response body = %v, want ai_paused=true ai_pause_reason=%q", body, tc.wantPauseReason)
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

				if !stored.AIPaused || stored.AIPausedAt == nil || !stored.AIPausedAt.Equal(tc.wantPausedAt) {
					t.Fatalf("ai_paused=%v ai_paused_at=%v, want true @ %v", stored.AIPaused, stored.AIPausedAt, tc.wantPausedAt)
				}
				if stored.AIPauseReason == nil || *stored.AIPauseReason != tc.wantPauseReason {
					t.Fatalf("ai_pause_reason = %v, want %q", stored.AIPauseReason, tc.wantPauseReason)
				}
				if stored.UnreadCount != 0 {
					t.Fatalf("unread_count = %d, want 0", stored.UnreadCount)
				}
				if len(notes) != 1 || notes[0].SenderType != models.MessageSenderTypeSystem || notes[0].SenderAgentID != nil {
					t.Fatalf("unexpected system notes: %+v", notes)
				}
				if notes[0].Body != "Human agent took control of the conversation." {
					t.Fatalf("note body = %q", notes[0].Body)
				}
				assertControlSystemNoteMetadata(t, notes[0], "human_takeover", models.SystemEventHumanTakeover, map[string]any{
					"ai_pause_reason": "human_takeover",
				}, map[string]string{
					models.SystemParamAgentName: tc.wantAgentParam,
				})

				if events := probe.Events(); len(events) != 3 {
					t.Fatalf("recorded %d events, want 3", len(events))
				}
			})
		}
	})

	t.Run("propagates broadcast publication failure explicitly", func(t *testing.T) {
		client := newControlTestClient(t)
		ctx := client.Context()

		fix := seedActionsFixture(t, client, "ctrl-take-err", "ctrl-take-err@example.test", true, true)
		grantActionPrivileges(t, ctx)

		recorder := useRecordingBroadcaster(t)
		recorder.SetCallError(ws.EventConversationUpdated, errors.New("reverb down"))

		client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
			PostJSON("/conversations/"+fix.conv.UUID+"/take-control", nil).
			AssertStatus(http.StatusOK)

		// ConversationAssigned fired before ConversationUpdated failed, and
		// InternalNoteCreated must not fire after ConversationUpdated errors.
		events := recorder.Events()
		if len(events) != 1 || events[0].EventName != ws.EventConversationAssigned {
			t.Fatalf("expected only conversation.assigned before failure, got %+v", events)
		}
	})
}

func TestReturnToAIHandler(t *testing.T) {
	t.Run("rejects non-open status and missing or inactive default_ai_agent_id with sanitized 422", func(t *testing.T) {
		client := newControlTestClient(t)
		ctx := client.Context()

		fixNoAI := seedActionsFixture(t, client, "ctrl-ret-noai", "ctrl-ret-noai@example.test", true, true)
		fixInactiveAI := seedActionsFixture(t, client, "ctrl-ret-inact", "ctrl-ret-inact@example.test", true, true)
		fixHumanDefault := seedActionsFixture(t, client, "ctrl-ret-hum", "ctrl-ret-hum@example.test", true, true)
		fixResolved := seedActionsFixture(t, client, "ctrl-ret-res", "ctrl-ret-res@example.test", true, true)
		otherFix := seedActionsFixture(t, client, "ctrl-ret-other", "ctrl-ret-other@example.test", true, true)

		inactiveAI := seedSimulateInboundAIRuntime(t, ctx, fixInactiveAI, 1000, true, false)
		if err := (services.TenantContext{}).WithTenantTx(ctx, fixInactiveAI.tenant.ID, fixInactiveAI.user.ID, func(txCtx context.Context) error {
			return model.Update(txCtx, &inactiveAI, db.Values{"is_active": false})
		}); err != nil {
			t.Fatalf("deactivate AI agent: %v", err)
		}

		if err := (services.TenantContext{}).WithTenantTx(ctx, fixHumanDefault.tenant.ID, fixHumanDefault.user.ID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fixHumanDefault.inbox, db.Values{"default_ai_agent_id": fixHumanDefault.humanAgent.ID})
		}); err != nil {
			t.Fatalf("set human default agent: %v", err)
		}

		seedSimulateInboundAIRuntime(t, ctx, fixResolved, 1000, true, false)
		if err := (services.TenantContext{}).WithTenantTx(ctx, fixResolved.tenant.ID, fixResolved.user.ID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fixResolved.conv, db.Values{"status": models.ConversationStatusResolved})
		}); err != nil {
			t.Fatalf("resolve conversation: %v", err)
		}

		grantActionPrivileges(t, ctx)

		recorder := useRecordingBroadcaster(t)

		// Missing default_ai_agent_id -> 422.
		client.WithoutRedirects().
			ActingAs(&fixNoAI.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fixNoAI.tenant.ID}).
			PostJSON("/conversations/"+fixNoAI.conv.UUID+"/return-to-ai", nil).
			AssertStatus(http.StatusUnprocessableEntity)

		// Inactive AI agent -> 422.
		client.WithoutRedirects().
			ActingAs(&fixInactiveAI.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fixInactiveAI.tenant.ID}).
			PostJSON("/conversations/"+fixInactiveAI.conv.UUID+"/return-to-ai", nil).
			AssertStatus(http.StatusUnprocessableEntity)

		// Non-AI default_ai_agent_id -> 422.
		client.WithoutRedirects().
			ActingAs(&fixHumanDefault.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fixHumanDefault.tenant.ID}).
			PostJSON("/conversations/"+fixHumanDefault.conv.UUID+"/return-to-ai", nil).
			AssertStatus(http.StatusUnprocessableEntity)

		// Non-open status -> 422.
		client.WithoutRedirects().
			ActingAs(&fixResolved.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fixResolved.tenant.ID}).
			PostJSON("/conversations/"+fixResolved.conv.UUID+"/return-to-ai", nil).
			AssertStatus(http.StatusUnprocessableEntity)

		// Cross-tenant conversation -> RLS-safe 404.
		client.WithoutRedirects().
			ActingAs(&otherFix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: otherFix.tenant.ID}).
			PostJSON("/conversations/"+fixNoAI.conv.UUID+"/return-to-ai", nil).
			AssertStatus(http.StatusNotFound)

		assertNothingRecorded(t, recorder)
	})

	t.Run("assigns default AI agent clears pause fields creates system note and publishes post-commit", func(t *testing.T) {
		client := newControlTestClient(t)
		ctx := client.Context()

		fix := seedActionsFixture(t, client, "ctrl-ret-ok", "ctrl-ret-ok@example.test", true, true)
		aiAgent := seedSimulateInboundAIRuntime(t, ctx, fix, 1000, true, false)

		pausedAt := time.Date(2026, 12, 29, 13, 0, 0, 0, time.UTC)
		reason := "human_takeover"
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conv, db.Values{
				"assigned_agent_id": fix.humanAgent.ID,
				"ai_paused":         true,
				"ai_paused_at":      &pausedAt,
				"ai_pause_reason":   &reason,
				"unread_count":      3,
			})
		}); err != nil {
			t.Fatalf("seed paused conversation: %v", err)
		}
		grantActionPrivileges(t, ctx)

		frozen := time.Date(2026, 12, 29, 15, 0, 0, 0, time.UTC)
		client.TravelTo(frozen)

		probe := useCommitProbe(t)
		dispatched := eventtest.New(client)

		res := client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
			PostJSON("/conversations/"+fix.conv.UUID+"/return-to-ai", nil)
		res.AssertOK()

		var body map[string]any
		if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
			t.Fatalf("unmarshal return-to-ai response: %v", err)
		}
		if body["uuid"] != fix.conv.UUID ||
			body["ai_paused"] != false ||
			body["ai_pause_reason"] != nil ||
			body["assigned_agent_uuid"] != aiAgent.UUID ||
			body["unread_count"] != float64(3) {
			t.Fatalf("unexpected return-to-ai response body: %v", body)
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

		if stored.AssignedAgentID == nil || *stored.AssignedAgentID != aiAgent.ID {
			t.Fatalf("assigned_agent_id = %v, want %d", stored.AssignedAgentID, aiAgent.ID)
		}
		if stored.AIPaused || stored.AIPausedAt != nil || stored.AIPauseReason != nil {
			t.Fatalf("expected ai_paused fields cleared, got ai_paused=%v at=%v reason=%v", stored.AIPaused, stored.AIPausedAt, stored.AIPauseReason)
		}
		if stored.UnreadCount != 3 {
			t.Fatalf("unread_count = %d, want 3 preserved", stored.UnreadCount)
		}
		if len(notes) != 1 || notes[0].SenderType != models.MessageSenderTypeSystem || notes[0].SenderAgentID != nil {
			t.Fatalf("unexpected system notes: %+v", notes)
		}
		if notes[0].Body != "Conversation returned to AI automation." {
			t.Fatalf("note body = %q", notes[0].Body)
		}
		assertControlSystemNoteMetadata(t, notes[0], "return_to_ai", models.SystemEventReturnToAI, nil, map[string]string{
			models.SystemParamAgentName: aiAgent.DisplayName,
		})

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
		if events[0].Payload["agent_uuid"] != aiAgent.UUID ||
			events[0].Payload["agent_kind"] != models.AgentKindAI ||
			events[0].Payload["previous_agent_uuid"] != fix.humanAgent.UUID ||
			events[0].Payload["previous_agent_kind"] != models.AgentKindHuman {
			t.Fatalf("unexpected conversation.assigned payload: %v", events[0].Payload)
		}
		wantFields := []any{"ai_paused", "ai_paused_at", "ai_pause_reason", "assigned_agent_id"}
		if !reflect.DeepEqual(events[1].Payload["updated_fields"], wantFields) {
			t.Fatalf("updated_fields = %v, want %v", events[1].Payload["updated_fields"], wantFields)
		}
		if events[1].Payload["agent_uuid"] != aiAgent.UUID || events[1].Payload["agent_kind"] != models.AgentKindAI {
			t.Fatalf("unexpected conversation.updated agent payload: %v", events[1].Payload)
		}
		if events[1].Payload["unread_count"] != float64(3) {
			t.Fatalf("conversation.updated unread_count = %v, want 3", events[1].Payload["unread_count"])
		}

		dispatched.AssertDispatchedTimes[conversation.ConversationAssigned](1)
		dispatched.AssertDispatchedTimes[conversation.ConversationUpdated](1)
		dispatched.AssertDispatchedTimes[conversation.MessageSent](1)
	})

	t.Run("propagates broadcast publication failure explicitly", func(t *testing.T) {
		client := newControlTestClient(t)
		ctx := client.Context()

		fix := seedActionsFixture(t, client, "ctrl-ret-err", "ctrl-ret-err@example.test", true, true)
		seedSimulateInboundAIRuntime(t, ctx, fix, 1000, true, false)
		grantActionPrivileges(t, ctx)

		recorder := useRecordingBroadcaster(t)
		recorder.SetCallError(ws.EventInternalNoteCreated, errors.New("reverb down"))

		client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
			PostJSON("/conversations/"+fix.conv.UUID+"/return-to-ai", nil).
			AssertStatus(http.StatusOK)

		events := recorder.Events()
		if len(events) != 2 ||
			events[0].EventName != ws.EventConversationAssigned ||
			events[1].EventName != ws.EventConversationUpdated {
			t.Fatalf("expected only assigned and updated before internal_note.created failure, got %+v", events)
		}
	})
}

func assertControlSystemNoteMetadata(
	t *testing.T,
	note models.Message,
	wantControlEvent string,
	wantSystemEvent string,
	wantExtra map[string]any,
	wantParams map[string]string,
) {
	t.Helper()

	meta := note.ChannelMetadata.V
	if meta["control_event"] != wantControlEvent {
		t.Fatalf("control_event = %v, want %q", meta["control_event"], wantControlEvent)
	}
	for k, wantVal := range wantExtra {
		if meta[k] != wantVal {
			t.Fatalf("metadata[%q] = %v, want %v", k, meta[k], wantVal)
		}
	}

	gotEvent, gotParams := models.ExtractSystemEvent(meta)
	if gotEvent == nil || *gotEvent != wantSystemEvent {
		t.Fatalf("system_event = %v (raw=%v), want %q", gotEvent, meta["system_event"], wantSystemEvent)
	}
	if !reflect.DeepEqual(gotParams, wantParams) {
		t.Fatalf("system_params = %v, want %v", gotParams, wantParams)
	}
}
