package conversations_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"sync"
	"testing"
	"time"

	"go.laravel.com/broadcasttest"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"

	"app/conversation"
	"app/handlers/conversations"
	"app/jobs"
	"app/middleware"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

// useRecordingBroadcaster swaps the conversation handler broadcaster for a
// ws.RecordingBroadcaster and restores the previous override when the test
// finishes. The swap and the restore both go through the synchronized
// conversations.WithBroadcaster closure contract.
func useRecordingBroadcaster(t *testing.T) *ws.RecordingBroadcaster {
	t.Helper()

	recorder := ws.NewRecordingBroadcaster()
	restore := conversations.WithBroadcaster(recorder)
	t.Cleanup(restore)

	return recorder
}

// resetBroadcasterOverrideForTest clears any broadcaster override left behind
// by another test in the package so resolver tests start from the default
// fallback. The discarded closure is intentional: nothing is restored.
func resetBroadcasterOverrideForTest() {
	conversations.WithBroadcaster(nil)
}

// recordedPayload maps a recorded event payload for exact comparison.
func recordedPayload(t *testing.T, ev ws.RecordedEvent) map[string]any {
	t.Helper()

	if len(ev.Payload) == 0 {
		t.Fatalf("%s: recorded payload is empty", ev.EventName)
	}

	return ev.Payload
}

// assertPayloadSubset asserts that every key in want is present in got with
// an equal value. Keys in got that are not listed are ignored.
func assertPayloadSubset(t *testing.T, ev ws.RecordedEvent, want map[string]any) {
	t.Helper()

	got := recordedPayload(t, ev)
	for key, wantVal := range want {
		gotVal, ok := got[key]
		if !ok {
			t.Fatalf("%s: payload missing key %q (payload=%v)", ev.EventName, key, got)
		}
		if !payloadValuesEqual(gotVal, wantVal) {
			t.Fatalf("%s: payload key %q = %#v, want %#v", ev.EventName, key, gotVal, wantVal)
		}
	}
}

// payloadValuesEqual compares recorded payload values, treating RFC 3339
// timestamps as instants so a local-zone serialization matches a UTC one.
func payloadValuesEqual(got, want any) bool {
	if gotStr, ok := got.(string); ok {
		if wantStr, ok := want.(string); ok {
			if gotTime, gotErr := time.Parse(time.RFC3339Nano, gotStr); gotErr == nil {
				if wantTime, wantErr := time.Parse(time.RFC3339Nano, wantStr); wantErr == nil {
					return gotTime.Equal(wantTime)
				}
			}
		}
	}

	return reflect.DeepEqual(got, want)
}

// assertPayloadExact asserts that the recorded payload equals want, key for
// key.
func assertPayloadExact(t *testing.T, ev ws.RecordedEvent, want map[string]any) {
	t.Helper()

	got := recordedPayload(t, ev)
	if len(got) != len(want) {
		t.Fatalf("%s: payload has %d keys, want %d\n got: %v\nwant: %v", ev.EventName, len(got), len(want), got, want)
	}
	for key, wantVal := range want {
		gotVal, ok := got[key]
		if !ok || !payloadValuesEqual(gotVal, wantVal) {
			t.Fatalf("%s: payload key %q = %#v (present=%v), want %#v", ev.EventName, key, gotVal, ok, wantVal)
		}
	}
}

// jsonPayload converts an event struct into the same map shape the recorder
// stores, so expected payloads are built from real event structs.
func jsonPayload(t *testing.T, ev any) map[string]any {
	t.Helper()

	data, err := json.Marshal(ev)
	if err != nil {
		t.Fatalf("marshal expected payload: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("unmarshal expected payload: %v", err)
	}

	return out
}

// singleEvent returns the only recorded event.
func singleEvent(t *testing.T, recorder *ws.RecordingBroadcaster, wantName string) ws.RecordedEvent {
	t.Helper()

	events := recorder.Events()
	if len(events) != 1 {
		t.Fatalf("recorded %d events, want exactly 1 %s: %+v", len(events), wantName, events)
	}
	if events[0].EventName != wantName {
		t.Fatalf("recorded event name = %q, want %q", events[0].EventName, wantName)
	}

	return events[0]
}

func conversationAndInboxChannels(tenantUUID, conversationUUID string) []string {
	return []string{
		"private-tenant." + tenantUUID + ".inboxes",
		"private-tenant." + tenantUUID + ".conversation." + conversationUUID,
	}
}

func conversationOnlyChannel(tenantUUID, conversationUUID string) []string {
	return []string{"private-tenant." + tenantUUID + ".conversation." + conversationUUID}
}

// -----------------------------------------------------------------------------
// Resolver contract
// -----------------------------------------------------------------------------

// TestHandlerBroadcasterResolverFallsBackToReverb guards that a nil override
// resolves to the safe Reverb default.
func TestHandlerBroadcasterResolverFallsBackToReverb(t *testing.T) {
	resetBroadcasterOverrideForTest()

	restore := conversations.WithBroadcaster(nil)
	defer restore()

	if _, ok := conversations.ResolveBroadcasterForTest().(*ws.ReverbBroadcaster); !ok {
		t.Fatalf("expected *ws.ReverbBroadcaster fallback, got %T", conversations.ResolveBroadcasterForTest())
	}
}

// TestHandlerBroadcasterOverrideWins guards that an injected broadcaster wins
// over the default.
func TestHandlerBroadcasterOverrideWins(t *testing.T) {
	resetBroadcasterOverrideForTest()

	recorder := ws.NewRecordingBroadcaster()
	restore := conversations.WithBroadcaster(recorder)
	defer restore()

	if got := conversations.ResolveBroadcasterForTest(); got != recorder {
		t.Fatalf("resolver = %T, want the injected recorder", got)
	}
}

// TestHandlerBroadcasterRestoreClosureRestoresPreviousOverride guards the
// restore-closure contract: each closure restores exactly the override that
// was active when it was created, so nesting unwinds in order.
func TestHandlerBroadcasterRestoreClosureRestoresPreviousOverride(t *testing.T) {
	resetBroadcasterOverrideForTest()

	outer := ws.NewRecordingBroadcaster()
	inner := ws.NewRecordingBroadcaster()

	restoreOuter := conversations.WithBroadcaster(outer)
	defer restoreOuter()

	restoreInner := conversations.WithBroadcaster(inner)
	if got := conversations.ResolveBroadcasterForTest(); got != inner {
		t.Fatalf("resolver = %T while nested, want inner", got)
	}

	restoreInner()
	if got := conversations.ResolveBroadcasterForTest(); got != outer {
		t.Fatalf("resolver = %T after inner restore, want outer", got)
	}

	// Restoring twice is a no-op: the closure always stores the same previous
	// override, so a double call must not clear the outer override.
	restoreInner()
	if got := conversations.ResolveBroadcasterForTest(); got != outer {
		t.Fatalf("resolver = %T after repeated restore, want outer", got)
	}

	restoreOuter()
	if _, ok := conversations.ResolveBroadcasterForTest().(*ws.ReverbBroadcaster); !ok {
		t.Fatalf("resolver = %T after outer restore, want *ws.ReverbBroadcaster", conversations.ResolveBroadcasterForTest())
	}
}

// TestHandlerBroadcasterResolverIsRaceFreeUnderConcurrentSwaps guards that
// concurrent override swaps, restores, and resolutions never race and never
// yield a nil broadcaster.
func TestHandlerBroadcasterResolverIsRaceFreeUnderConcurrentSwaps(t *testing.T) {
	resetBroadcasterOverrideForTest()

	const workers = 8
	const iterations = 200

	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range iterations {
				if conversations.ResolveBroadcasterForTest() == nil {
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
				restore := conversations.WithBroadcaster(ws.NewRecordingBroadcaster())
				restore()
			}
		}()
	}
	wg.Wait()

	// Concurrent overlapping swap/restore pairs may legitimately leave the
	// last-restored override in place (the closures are not re-entrant across
	// goroutines), so reset the override explicitly to leave the package in
	// the default state for the tests that follow.
	conversations.WithBroadcaster(nil)

	if _, ok := conversations.ResolveBroadcasterForTest().(*ws.ReverbBroadcaster); !ok {
		t.Fatalf("resolver = %T after reset, want *ws.ReverbBroadcaster", conversations.ResolveBroadcasterForTest())
	}
}

// -----------------------------------------------------------------------------
// Handler emitters, recorded offline
// -----------------------------------------------------------------------------

// TestHandlerEmittersRecordExactEvents drives every conversation handler that
// broadcasts and asserts the exact event name, channels, and payload each
// one emits, with nothing reaching the framework broadcaster.
func TestHandlerEmittersRecordExactEvents(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	frozen := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	client.TravelTo(frozen)

	fix := seedActionsFixture(t, client, "bc-emitters", "bc-emitters@example.test", true, true)
	if _, err := db.Exec(ctx, "GRANT INSERT ON conversations TO krm_app"); err != nil {
		t.Fatalf("grant conversations insert: %v", err)
	}
	grantActionPrivileges(t, ctx)

	broadcasts := broadcasttest.New(client)

	authed := client.WithoutRedirects().
		ActingAs(&fix.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
		WithHeader("Accept", "application/json")

	t.Run("store_conversation_created", func(t *testing.T) {
		recorder := useRecordingBroadcaster(t)

		res := authed.PostJSON("/conversations", map[string]any{
			"inbox_uuid":   fix.inbox.UUID,
			"contact_uuid": fix.contact.UUID,
		})
		res.AssertStatus(http.StatusSeeOther)

		ev := singleEvent(t, recorder, ws.EventConversationCreated)
		var created []models.Conversation
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			var err error
			created, err = model.Query[models.Conversation]().
				WhereEq("tenant_id", fix.tenant.ID).
				WhereEq("inbox_id", fix.inbox.ID).
				Get(txCtx)
			if err == nil && len(created) > 0 {
				created = created[len(created)-1:]
			}
			return err
		}); err != nil {
			t.Fatalf("load created conversation: %v", err)
		}
		if len(created) == 0 || created[0].ID == 0 {
			t.Fatal("no conversation was persisted for the created-conversation request")
		}
		conv := created[0]
		want := jsonPayload(t, conversation.ConversationCreated{
			TenantUUID:       fix.tenant.UUID,
			ConversationUUID: conv.UUID,
			InboxUUID:        fix.inbox.UUID,
			ContactUUID:      fix.contact.UUID,
			Channel:          fix.inbox.Channel,
			Status:           models.ConversationStatusOpen,
			InteractionType:  conv.InteractionType,
			CreatedAt:        conv.CreatedAt,
		})
		if !reflect.DeepEqual(ev.Channels, conversationAndInboxChannels(fix.tenant.UUID, conv.UUID)) {
			t.Fatalf("channels = %v, want %v", ev.Channels, conversationAndInboxChannels(fix.tenant.UUID, conv.UUID))
		}
		assertPayloadSubset(t, ev, want)
	})

	t.Run("update_status", func(t *testing.T) {
		recorder := useRecordingBroadcaster(t)

		res := authed.PostJSON("/conversations/"+fix.conv.UUID+"/status", map[string]any{
			"status": models.ConversationStatusResolved,
		})
		res.AssertOK()

		ev := singleEvent(t, recorder, ws.EventConversationUpdated)
		want := jsonPayload(t, conversation.ConversationUpdated{
			TenantUUID:       fix.tenant.UUID,
			ConversationUUID: fix.conv.UUID,
			InboxUUID:        fix.inbox.UUID,
			ContactUUID:      fix.contact.UUID,
			Status:           models.ConversationStatusResolved,
			PreviousStatus:   models.ConversationStatusOpen,
			UpdatedFields:    []string{"status"},
		})
		delete(want, "updated_at") // asserted separately below
		if !reflect.DeepEqual(ev.Channels, conversationAndInboxChannels(fix.tenant.UUID, fix.conv.UUID)) {
			t.Fatalf("channels = %v, want %v", ev.Channels, conversationAndInboxChannels(fix.tenant.UUID, fix.conv.UUID))
		}
		assertPayloadSubset(t, ev, want)
		if _, ok := ev.Payload["updated_at"]; !ok {
			t.Fatalf("conversation.updated payload missing updated_at: %v", ev.Payload)
		}
		if _, ok := ev.Payload["agent_uuid"]; ok {
			t.Fatalf("conversation.updated must omit agent_uuid for an unassigned conversation: %v", ev.Payload)
		}
	})

	t.Run("simulate_inbound", func(t *testing.T) {
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			_, err := db.Exec(txCtx, "UPDATE conversations SET status = ? WHERE tenant_id = ? AND id = ?", models.ConversationStatusOpen, fix.tenant.ID, fix.conv.ID)
			return err
		}); err != nil {
			t.Fatalf("reopen conversation before simulate_inbound: %v", err)
		}

		recorder := useRecordingBroadcaster(t)

		res := authed.PostJSON("/conversations/"+fix.conv.UUID+"/simulate-inbound", map[string]any{
			"body": "Broadcast recorder inbound",
		})
		res.AssertStatus(http.StatusAccepted)

		ev := singleEvent(t, recorder, ws.EventMessageReceived)
		var msg models.Message
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			var err error
			msg, err = model.Query[models.Message]().
				WhereEq("tenant_id", fix.tenant.ID).
				WhereEq("conversation_id", fix.conv.ID).
				First(txCtx)
			return err
		}); err != nil {
			t.Fatalf("load simulated message: %v", err)
		}
		want := jsonPayload(t, conversation.MessageReceived{
			TenantUUID:       fix.tenant.UUID,
			ConversationUUID: fix.conv.UUID,
			InboxUUID:        fix.inbox.UUID,
			ContactUUID:      fix.contact.UUID,
			MessageUUID:      msg.UUID,
			Channel:          fix.inbox.Channel,
			Direction:        models.MessageDirectionInbound,
			SenderType:       models.MessageSenderTypeContact,
			Body:             "Broadcast recorder inbound",
			UnreadCount:      1,
			CreatedAt:        frozen,
		})
		if !reflect.DeepEqual(ev.Channels, conversationAndInboxChannels(fix.tenant.UUID, fix.conv.UUID)) {
			t.Fatalf("channels = %v, want %v", ev.Channels, conversationAndInboxChannels(fix.tenant.UUID, fix.conv.UUID))
		}
		assertPayloadSubset(t, ev, want)
	})

	t.Run("internal_note", func(t *testing.T) {
		recorder := useRecordingBroadcaster(t)

		res := authed.PostJSON("/conversations/"+fix.conv.UUID+"/messages", map[string]any{
			"direction": models.MessageDirectionInternalNote,
			"body":      "Broadcast recorder note",
		})
		res.AssertStatus(http.StatusCreated)

		ev := singleEvent(t, recorder, ws.EventInternalNoteCreated)
		var msg models.Message
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			var err error
			msg, err = model.Query[models.Message]().
				WhereEq("tenant_id", fix.tenant.ID).
				WhereEq("conversation_id", fix.conv.ID).
				WhereEq("direction", models.MessageDirectionInternalNote).
				First(txCtx)
			return err
		}); err != nil {
			t.Fatalf("load internal note: %v", err)
		}
		want := jsonPayload(t, ws.InternalNote{
			TenantUUID:       fix.tenant.UUID,
			ConversationUUID: fix.conv.UUID,
			InboxUUID:        fix.inbox.UUID,
			MessageUUID:      msg.UUID,
			Direction:        models.MessageDirectionInternalNote,
			SenderType:       models.MessageSenderTypeAgent,
			AgentUUID:        fix.humanAgent.UUID,
			AgentKind:        fix.humanAgent.Kind,
			Body:             "Broadcast recorder note",
			CreatedAt:        frozen,
		})
		if !reflect.DeepEqual(ev.Channels, conversationOnlyChannel(fix.tenant.UUID, fix.conv.UUID)) {
			t.Fatalf("channels = %v, want %v (internal notes never reach the tenant inboxes channel)", ev.Channels, conversationOnlyChannel(fix.tenant.UUID, fix.conv.UUID))
		}
		assertPayloadSubset(t, ev, want)
		if _, ok := ev.Payload["attachments"]; ok {
			t.Fatalf("internal_note.created must omit attachments when none were attached: %v", ev.Payload)
		}
	})

	t.Run("typing", func(t *testing.T) {
		recorder := useRecordingBroadcaster(t)

		res := authed.PostJSON("/conversations/"+fix.conv.UUID+"/typing", map[string]any{
			"is_typing": true,
		})
		res.AssertStatus(http.StatusNoContent)

		ev := singleEvent(t, recorder, ws.EventTyping)
		want := jsonPayload(t, ws.Typing{
			TenantUUID:       fix.tenant.UUID,
			InboxUUID:        fix.inbox.UUID,
			ConversationUUID: fix.conv.UUID,
			AgentUUID:        fix.humanAgent.UUID,
			AgentKind:        fix.humanAgent.Kind,
			IsTyping:         true,
			SentAt:           frozen,
		})
		if !reflect.DeepEqual(ev.Channels, conversationOnlyChannel(fix.tenant.UUID, fix.conv.UUID)) {
			t.Fatalf("channels = %v, want %v", ev.Channels, conversationOnlyChannel(fix.tenant.UUID, fix.conv.UUID))
		}
		assertPayloadExact(t, ev, want)
	})

	broadcasts.AssertNothingBroadcasted()

	// Nothing may reach the framework broadcaster while the override is active.
	broadcasts.AssertNothingBroadcasted()
}

// TestTypingBehaviorUnchangedUnderRecordingBroadcaster guards that swapping in
// the recorder does not alter Typing semantics: 204 for allowed requests,
// is_typing=false honored, 403 and no emission without an active human agent.
func TestTypingBehaviorUnchangedUnderRecordingBroadcaster(t *testing.T) {
	client := tests.New(t)

	frozen := time.Date(2026, 12, 29, 12, 30, 0, 0, time.UTC)
	client.TravelTo(frozen)

	fixNoAgent := seedActionsFixture(t, client, "bc-typing-no-agent", "bc-typing-no-agent@example.test", false, false)
	fixActive := seedActionsFixture(t, client, "bc-typing-active", "bc-typing-active@example.test", true, true)
	grantActionPrivileges(t, client.Context())

	t.Run("missing_human_agent_is_forbidden_and_emits_nothing", func(t *testing.T) {
		recorder := useRecordingBroadcaster(t)

		client.WithoutRedirects().
			ActingAs(&fixNoAgent.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fixNoAgent.tenant.ID}).
			PostJSON("/conversations/"+fixNoAgent.conv.UUID+"/typing", map[string]any{"is_typing": true}).
			AssertStatus(http.StatusForbidden)

		if got := len(recorder.Events()); got != 0 {
			t.Fatalf("forbidden typing emitted %d events, want 0: %+v", got, recorder.Events())
		}
	})

	t.Run("active_human_agent_defaults_to_typing", func(t *testing.T) {
		recorder := useRecordingBroadcaster(t)

		client.WithoutRedirects().
			ActingAs(&fixActive.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fixActive.tenant.ID}).
			PostJSON("/conversations/"+fixActive.conv.UUID+"/typing", map[string]any{}).
			AssertStatus(http.StatusNoContent)

		ev := singleEvent(t, recorder, ws.EventTyping)
		if ev.Payload["is_typing"] != true {
			t.Fatalf("is_typing = %v, want true (default)", ev.Payload["is_typing"])
		}
	})

	t.Run("active_human_agent_honors_is_typing_false", func(t *testing.T) {
		recorder := useRecordingBroadcaster(t)

		client.WithoutRedirects().
			ActingAs(&fixActive.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fixActive.tenant.ID}).
			PostJSON("/conversations/"+fixActive.conv.UUID+"/typing", map[string]any{"is_typing": false}).
			AssertStatus(http.StatusNoContent)

		ev := singleEvent(t, recorder, ws.EventTyping)
		want := jsonPayload(t, ws.Typing{
			TenantUUID:       fixActive.tenant.UUID,
			InboxUUID:        fixActive.inbox.UUID,
			ConversationUUID: fixActive.conv.UUID,
			AgentUUID:        fixActive.humanAgent.UUID,
			AgentKind:        fixActive.humanAgent.Kind,
			IsTyping:         false,
			SentAt:           frozen,
		})
		assertPayloadExact(t, ev, want)
	})
}

// -----------------------------------------------------------------------------
// Controlled broadcast errors
// -----------------------------------------------------------------------------

// TestHandlerEmittersPropagateControlledBroadcastErrors injects errors into
// the recorder and asserts each handler's existing error contract:
//   - Typing and SimulateInbound publish synchronously and surface the
//     injected error through web.Fail as a 500;
//   - UpdateStatus and StoreMessage publish from the after-commit hook, so
//     the injected error is logged as *db.AfterCommitError while the response
//     stays successful and the committed write remains in place.
//
// Nothing is recorded while an error is injected, a per-event error is
// targeted to that event only, and clearing the error restores publishing.
func TestHandlerEmittersPropagateControlledBroadcastErrors(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	fix := seedActionsFixture(t, client, "bc-errors", "bc-errors@example.test", true, true)
	grantActionPrivileges(t, ctx)

	recorder := useRecordingBroadcaster(t)
	sentinel := errors.New("injected broadcast outage")

	authed := client.WithoutRedirects().
		ActingAs(&fix.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
		WithHeader("Accept", "application/json")

	statusPath := "/conversations/" + fix.conv.UUID + "/status"
	typingPath := "/conversations/" + fix.conv.UUID + "/typing"

	// Global error: nothing is recorded by any emitter.
	recorder.SetGlobalError(sentinel)

	// After-commit emitters: the write commits, the failed broadcast is
	// logged, and the response is the normal success response.
	authed.PostJSON(statusPath, map[string]any{"status": models.ConversationStatusResolved}).AssertStatus(http.StatusOK)
	authed.PostJSON("/conversations/"+fix.conv.UUID+"/messages", map[string]any{
		"direction": models.MessageDirectionInternalNote,
		"body":      "Blocked note",
	}).AssertStatus(http.StatusCreated)

	var stored models.Conversation
	var noteCount int
	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		var err error
		stored, err = model.Query[models.Conversation]().WhereEq("id", fix.conv.ID).First(txCtx)
		if err != nil {
			return err
		}
		noteCount, err = model.Query[models.Message]().
			WhereEq("tenant_id", fix.tenant.ID).
			WhereEq("conversation_id", fix.conv.ID).
			Count(txCtx)
		return err
	}); err != nil {
		t.Fatalf("inspect committed state: %v", err)
	}
	if stored.Status != models.ConversationStatusResolved {
		t.Fatalf("status after failed broadcast = %q, want %q (write must stay committed)", stored.Status, models.ConversationStatusResolved)
	}
	if noteCount != 1 {
		t.Fatalf("committed internal notes after failed broadcast = %d, want 1", noteCount)
	}

	// Synchronous emitters: the injected error surfaces as a 500.
	authed.PostJSON(typingPath, map[string]any{"is_typing": true}).AssertStatus(http.StatusInternalServerError)
	authed.PostJSON("/conversations/"+fix.conv.UUID+"/simulate-inbound", map[string]any{
		"body": "Blocked inbound",
	}).AssertStatus(http.StatusInternalServerError)

	if got := len(recorder.Events()); got != 0 {
		t.Fatalf("recorder captured %d events under a global error, want 0: %+v", got, recorder.Events())
	}

	recorder.ClearGlobalError()

	// Per-event error: only conversation.updated is blocked; typing still
	// publishes and is recorded.
	recorder.SetCallError(ws.EventConversationUpdated, sentinel)

	authed.PostJSON(statusPath, map[string]any{"status": models.ConversationStatusOpen}).AssertStatus(http.StatusOK)
	if got := len(recorder.Events()); got != 0 {
		t.Fatalf("recorder captured %d events under a per-event error, want 0: %+v", got, recorder.Events())
	}

	authed.PostJSON(typingPath, map[string]any{"is_typing": true}).AssertStatus(http.StatusNoContent)
	if ev := singleEvent(t, recorder, ws.EventTyping); ev.Payload["is_typing"] != true {
		t.Fatalf("typing payload = %v, want is_typing true", ev.Payload)
	}

	// Clearing the per-event error restores publishing.
	recorder.ClearCallError(ws.EventConversationUpdated)

	authed.PostJSON(statusPath, map[string]any{"status": models.ConversationStatusAbandoned}).AssertStatus(http.StatusOK)

	events := recorder.Events()
	if len(events) != 2 {
		t.Fatalf("recorded %d events after clearing the error, want 2: %+v", len(events), events)
	}
	last := events[1]
	if last.EventName != ws.EventConversationUpdated {
		t.Fatalf("last event = %q, want %q", last.EventName, ws.EventConversationUpdated)
	}
	if last.Payload["status"] != models.ConversationStatusAbandoned || last.Payload["previous_status"] != models.ConversationStatusOpen {
		t.Fatalf("unexpected conversation.updated payload: %v", last.Payload)
	}
	if !reflect.DeepEqual(last.Channels, conversationAndInboxChannels(fix.tenant.UUID, fix.conv.UUID)) {
		t.Fatalf("channels = %v, want %v", last.Channels, conversationAndInboxChannels(fix.tenant.UUID, fix.conv.UUID))
	}
}

// TestHandlerBroadcasterOverrideIsIsolatedFromFrameworkBroadcaster guards that
// while the override is active the framework broadcaster is bypassed entirely,
// and that the fallback is restored once the closure runs.
func TestHandlerBroadcasterOverrideIsIsolatedFromFrameworkBroadcaster(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	fix := seedActionsFixture(t, client, "bc-isolated", "bc-isolated@example.test", true, true)
	grantActionPrivileges(t, ctx)

	broadcasts := broadcasttest.New(client)
	recorder := useRecordingBroadcaster(t)

	client.WithoutRedirects().
		ActingAs(&fix.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
		PostJSON("/conversations/"+fix.conv.UUID+"/typing", map[string]any{"is_typing": true}).
		AssertStatus(http.StatusNoContent)

	singleEvent(t, recorder, ws.EventTyping)
	broadcasts.AssertNothingBroadcasted()
}

// -----------------------------------------------------------------------------
// Transaction boundaries
// -----------------------------------------------------------------------------

// commitProbeBroadcaster wraps a ws.RecordingBroadcaster and records, for every
// publish, whether the context it was handed was still inside an active
// database transaction. It is the ordering probe for the transaction-boundary
// cases: a committed handler emission must be observed with inTx == false.
type commitProbeBroadcaster struct {
	*ws.RecordingBroadcaster

	mu     sync.Mutex
	inTxBy []bool
}

func newCommitProbeBroadcaster() *commitProbeBroadcaster {
	return &commitProbeBroadcaster{RecordingBroadcaster: ws.NewRecordingBroadcaster()}
}

func (p *commitProbeBroadcaster) observe(ctx context.Context) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.inTxBy = append(p.inTxBy, db.InTransaction(ctx))
}

// InTx returns a copy of the observed transaction states, in publish order.
func (p *commitProbeBroadcaster) InTx() []bool {
	p.mu.Lock()
	defer p.mu.Unlock()

	return append([]bool(nil), p.inTxBy...)
}

func (p *commitProbeBroadcaster) PublishInboxUpdated(ctx context.Context, ev ws.InboxUpdated) error {
	p.observe(ctx)
	return p.RecordingBroadcaster.PublishInboxUpdated(ctx, ev)
}

func (p *commitProbeBroadcaster) PublishConversationCreated(ctx context.Context, ev conversation.ConversationCreated) error {
	p.observe(ctx)
	return p.RecordingBroadcaster.PublishConversationCreated(ctx, ev)
}

func (p *commitProbeBroadcaster) PublishConversationUpdated(ctx context.Context, ev conversation.ConversationUpdated) error {
	p.observe(ctx)
	return p.RecordingBroadcaster.PublishConversationUpdated(ctx, ev)
}

func (p *commitProbeBroadcaster) PublishConversationAssigned(ctx context.Context, ev conversation.ConversationAssigned) error {
	p.observe(ctx)
	return p.RecordingBroadcaster.PublishConversationAssigned(ctx, ev)
}

func (p *commitProbeBroadcaster) PublishMessageReceived(ctx context.Context, ev conversation.MessageReceived) error {
	p.observe(ctx)
	return p.RecordingBroadcaster.PublishMessageReceived(ctx, ev)
}

func (p *commitProbeBroadcaster) PublishMessageSent(ctx context.Context, ev conversation.MessageSent) error {
	p.observe(ctx)
	return p.RecordingBroadcaster.PublishMessageSent(ctx, ev)
}

func (p *commitProbeBroadcaster) PublishInternalNote(ctx context.Context, ev ws.InternalNote) error {
	p.observe(ctx)
	return p.RecordingBroadcaster.PublishInternalNote(ctx, ev)
}

func (p *commitProbeBroadcaster) PublishTyping(ctx context.Context, ev ws.Typing) error {
	p.observe(ctx)
	return p.RecordingBroadcaster.PublishTyping(ctx, ev)
}

func (p *commitProbeBroadcaster) PublishAvailabilityUpdated(ctx context.Context, ev ws.AvailabilityUpdated) error {
	p.observe(ctx)
	return p.RecordingBroadcaster.PublishAvailabilityUpdated(ctx, ev)
}

func (p *commitProbeBroadcaster) PublishAttachmentUpdated(ctx context.Context, ev conversation.AttachmentUpdated) error {
	p.observe(ctx)
	return p.RecordingBroadcaster.PublishAttachmentUpdated(ctx, ev)
}

var _ ws.Broadcaster = (*commitProbeBroadcaster)(nil)

// useCommitProbe swaps the handler broadcaster for a commitProbeBroadcaster and
// restores the previous override when the test finishes.
func useCommitProbe(t *testing.T) *commitProbeBroadcaster {
	t.Helper()

	probe := newCommitProbeBroadcaster()
	restore := conversations.WithBroadcaster(probe)
	t.Cleanup(restore)

	return probe
}

// TestHandlerAfterCommitEmissionsObserveCommitBeforePublication guards the
// successful-commit ordering for the handler emitters that publish from an
// after-commit hook: the request commits its transaction, and every recorded
// event was published with a context that is no longer inside a transaction.
func TestHandlerAfterCommitEmissionsObserveCommitBeforePublication(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	fix := seedActionsFixture(t, client, "bc-tx-order", "bc-tx-order@example.test", true, true)
	grantActionPrivileges(t, ctx)

	probe := useCommitProbe(t)

	authed := client.WithoutRedirects().
		ActingAs(&fix.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
		WithHeader("Accept", "application/json")

	authed.PostJSON("/conversations/"+fix.conv.UUID+"/status", map[string]any{
		"status": models.ConversationStatusResolved,
	}).AssertStatus(http.StatusOK)

	events := probe.Events()
	if len(events) != 1 {
		t.Fatalf("recorded %d events, want exactly 1: %+v", len(events), events)
	}
	if events[0].EventName != ws.EventConversationUpdated {
		t.Fatalf("event name = %q, want %q", events[0].EventName, ws.EventConversationUpdated)
	}

	inTx := probe.InTx()
	if len(inTx) != 1 {
		t.Fatalf("probe recorded %d publishes, want 1", len(inTx))
	}
	if inTx[0] {
		t.Fatal("the after-commit emission observed an active transaction: publication must follow the commit")
	}

	// The committed write is visible after the request, so commit truly preceded
	// publication rather than the event being emitted for uncommitted state.
	var stored models.Conversation
	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		var err error
		stored, err = model.Query[models.Conversation]().WhereEq("id", fix.conv.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("load committed conversation: %v", err)
	}
	if stored.Status != models.ConversationStatusResolved {
		t.Fatalf("committed status = %q, want %q", stored.Status, models.ConversationStatusResolved)
	}
}

// TestHandlerInternalNoteAfterCommitObservesCommitBeforePublication guards the
// internal-note emitter's commit ordering: the note write commits, and the
// internal_note.created event is published with a context outside the
// transaction.
func TestHandlerInternalNoteAfterCommitObservesCommitBeforePublication(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	fix := seedActionsFixture(t, client, "bc-tx-note", "bc-tx-note@example.test", true, true)
	grantActionPrivileges(t, ctx)

	probe := useCommitProbe(t)

	client.WithoutRedirects().
		ActingAs(&fix.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
		WithHeader("Accept", "application/json").
		PostJSON("/conversations/"+fix.conv.UUID+"/messages", map[string]any{
			"direction": models.MessageDirectionInternalNote,
			"body":      "boundary probe note",
		}).
		AssertStatus(http.StatusCreated)

	events := probe.Events()
	if len(events) != 1 {
		t.Fatalf("recorded %d events, want exactly 1: %+v", len(events), events)
	}
	if events[0].EventName != ws.EventInternalNoteCreated {
		t.Fatalf("event name = %q, want %q", events[0].EventName, ws.EventInternalNoteCreated)
	}

	if inTx := probe.InTx(); len(inTx) != 1 || inTx[0] {
		t.Fatalf("internal-note publish observed inTx=%v, want a single false observation", inTx)
	}

	// The note is durable: the committed row exists after the emission.
	var noteCount int
	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		var err error
		noteCount, err = model.Query[models.Message]().
			WhereEq("tenant_id", fix.tenant.ID).
			WhereEq("conversation_id", fix.conv.ID).
			WhereEq("direction", models.MessageDirectionInternalNote).
			Count(txCtx)
		return err
	}); err != nil {
		t.Fatalf("count committed internal notes: %v", err)
	}
	if noteCount != 1 {
		t.Fatalf("committed internal notes = %d, want 1", noteCount)
	}
}

// TestHandlerFailedPersistenceEmitsNoTransactionalEvent guards the failed
// persistence path: when the handler's write is rejected before commit (an
// invalid status transition value), the after-commit emission never runs and
// the broadcaster records nothing.
func TestHandlerFailedPersistenceEmitsNoTransactionalEvent(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	fix := seedActionsFixture(t, client, "bc-tx-invalid", "bc-tx-invalid@example.test", true, true)
	grantActionPrivileges(t, ctx)

	probe := useCommitProbe(t)

	// "closed" is not an allowed status, so validation fails inside the
	// tenant transaction and the status write never commits.
	client.WithoutRedirects().
		ActingAs(&fix.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
		WithHeader("Accept", "application/json").
		PostJSON("/conversations/"+fix.conv.UUID+"/status", map[string]any{
			"status": "not-a-real-status",
		}).
		AssertStatus(http.StatusUnprocessableEntity)

	if got := len(probe.Events()); got != 0 {
		t.Fatalf("failed persistence emitted %d events, want 0: %+v", got, probe.Events())
	}
	if got := len(probe.InTx()); got != 0 {
		t.Fatalf("failed persistence observed %d publishes, want 0", got)
	}

	// The conversation status is unchanged: nothing was committed.
	var stored models.Conversation
	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		var err error
		stored, err = model.Query[models.Conversation]().WhereEq("id", fix.conv.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("load conversation: %v", err)
	}
	if stored.Status != models.ConversationStatusOpen {
		t.Fatalf("status after rejected write = %q, want %q", stored.Status, models.ConversationStatusOpen)
	}
}

// TestHandlerTypingIsEphemeralBeforeAnyCommit guards the one intentional
// exception: the ephemeral typing indicator is published synchronously from
// the handler (its context is still inside the tenant transaction) and is the
// only handler emission observed with inTx == true.
func TestHandlerTypingIsEphemeralBeforeAnyCommit(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	fix := seedActionsFixture(t, client, "bc-tx-typing", "bc-tx-typing@example.test", true, true)
	grantActionPrivileges(t, ctx)

	probe := useCommitProbe(t)

	client.WithoutRedirects().
		ActingAs(&fix.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
		WithHeader("Accept", "application/json").
		PostJSON("/conversations/"+fix.conv.UUID+"/typing", map[string]any{"is_typing": true}).
		AssertStatus(http.StatusNoContent)

	events := probe.Events()
	if len(events) != 1 {
		t.Fatalf("recorded %d events, want exactly 1: %+v", len(events), events)
	}
	if events[0].EventName != ws.EventTyping {
		t.Fatalf("event name = %q, want %q", events[0].EventName, ws.EventTyping)
	}

	inTx := probe.InTx()
	if len(inTx) != 1 {
		t.Fatalf("probe recorded %d publishes, want 1", len(inTx))
	}
	if !inTx[0] {
		t.Fatal("the ephemeral typing indicator must publish synchronously from inside the handler transaction")
	}
}

// TestHandlerRolledBackWriteEmitsNoTransactionalEvent guards the rollback path
// after the write has actually been issued: a database trigger rejects the
// status update itself (not the request validation), so the tenant transaction
// rolls back after model.Update ran. The after-commit hook never fires, the
// broadcaster observes nothing, and the stored status is unchanged.
func TestHandlerRolledBackWriteEmitsNoTransactionalEvent(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	fix := seedActionsFixture(t, client, "bc-tx-rollback", "bc-tx-rollback@example.test", true, true)
	grantActionPrivileges(t, ctx)

	// Reject one specific status transition at the database level. The test
	// connection owns the table, but grantActionPrivileges left the pooled
	// session switched to krm_app (which has neither CREATE on schema public nor
	// ownership of conversations), so reset the role for the DDL and restore the
	// runtime role afterwards. The trigger is dropped when the test ends.
	const (
		fnName      = "bc_txboundary_reject_abandoned"
		triggerName = "bc_txboundary_conversations_reject_abandoned"
	)
	if _, err := db.Exec(ctx, "RESET ROLE"); err != nil {
		t.Fatalf("RESET ROLE before trigger DDL: %v", err)
	}
	if _, err := db.Exec(ctx, fmt.Sprintf(`CREATE OR REPLACE FUNCTION %s() RETURNS trigger AS $$
BEGIN
	IF NEW.status = '%s' THEN
		RAISE EXCEPTION 'injected rollback after status write';
	END IF;
	RETURN NEW;
END
$$ LANGUAGE plpgsql`, fnName, models.ConversationStatusAbandoned)); err != nil {
		t.Fatalf("create rejection function: %v", err)
	}
	if _, err := db.Exec(ctx, fmt.Sprintf(`CREATE TRIGGER %s BEFORE UPDATE ON conversations
FOR EACH ROW EXECUTE FUNCTION %s()`, triggerName, fnName)); err != nil {
		t.Fatalf("create rejection trigger: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Exec(context.WithoutCancel(ctx), "RESET ROLE")
		_, _ = db.Exec(context.WithoutCancel(ctx), "DROP TRIGGER IF EXISTS "+triggerName+" ON conversations")
		_, _ = db.Exec(context.WithoutCancel(ctx), "DROP FUNCTION IF EXISTS "+fnName+"()")
	})
	if _, err := db.Exec(ctx, "SET LOCAL ROLE krm_app"); err != nil {
		t.Fatalf("SET LOCAL ROLE krm_app after trigger DDL: %v", err)
	}

	probe := useCommitProbe(t)

	client.WithoutRedirects().
		ActingAs(&fix.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
		WithHeader("Accept", "application/json").
		PostJSON("/conversations/"+fix.conv.UUID+"/status", map[string]any{
			"status": models.ConversationStatusAbandoned,
		}).
		AssertStatus(http.StatusInternalServerError)

	if got := len(probe.Events()); got != 0 {
		t.Fatalf("rolled-back write emitted %d events, want 0: %+v", got, probe.Events())
	}
	if got := len(probe.InTx()); got != 0 {
		t.Fatalf("rolled-back write observed %d publishes, want 0", got)
	}

	var stored models.Conversation
	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		var err error
		stored, err = model.Query[models.Conversation]().WhereEq("id", fix.conv.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("load conversation: %v", err)
	}
	if stored.Status != models.ConversationStatusOpen {
		t.Fatalf("status after rolled-back write = %q, want %q", stored.Status, models.ConversationStatusOpen)
	}

	// Without the injected failure the same request commits and publishes
	// exactly once, after the commit. Dropping the trigger is DDL, so reset the
	// role again before issuing it and restore the runtime role afterwards.
	if _, err := db.Exec(ctx, "RESET ROLE"); err != nil {
		t.Fatalf("RESET ROLE before dropping trigger: %v", err)
	}
	if _, err := db.Exec(ctx, "DROP TRIGGER "+triggerName+" ON conversations"); err != nil {
		t.Fatalf("drop rejection trigger: %v", err)
	}
	if _, err := db.Exec(ctx, "SET LOCAL ROLE krm_app"); err != nil {
		t.Fatalf("SET LOCAL ROLE krm_app after dropping trigger: %v", err)
	}

	client.WithoutRedirects().
		ActingAs(&fix.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
		WithHeader("Accept", "application/json").
		PostJSON("/conversations/"+fix.conv.UUID+"/status", map[string]any{
			"status": models.ConversationStatusAbandoned,
		}).
		AssertStatus(http.StatusOK)

	events := probe.Events()
	if len(events) != 1 || events[0].EventName != ws.EventConversationUpdated {
		t.Fatalf("expected exactly 1 conversation.updated after the successful retry, got %+v", events)
	}
	if inTx := probe.InTx(); len(inTx) != 1 || inTx[0] {
		t.Fatalf("retry publish observed inTx=%v, want a single false observation", inTx)
	}
}

// TestHandlerSimulateInboundCommitOrderingAndBounceEvents guards that every
// ws.Broadcaster call emitted by SimulateInbound (including terminal reopen
// bounce events) runs after the ingest transaction has committed and carries
// the persisted post-COMMIT unread_count.
func TestHandlerSimulateInboundCommitOrderingAndBounceEvents(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	fix := seedActionsFixture(t, client, "bc-sim-bounce-order", "bc-sim-bounce-order@example.test", true, true)
	aiAgent := seedSimulateInboundAIRuntime(t, ctx, fix, 1500, true, false)
	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		return model.Update(txCtx, &fix.conv, db.Values{
			"status":            models.ConversationStatusResolved,
			"unread_count":      2,
			"ai_paused":         true,
			"assigned_agent_id": fix.humanAgent.ID,
		})
	}); err != nil {
		t.Fatalf("configure resolved conversation: %v", err)
	}
	grantActionAIPrivileges(t, ctx)

	queued := queuetest.New(client)
	probe := useCommitProbe(t)

	client.WithoutRedirects().
		ActingAs(&fix.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
		PostJSON("/conversations/"+fix.conv.UUID+"/simulate-inbound", map[string]any{
			"body": "Customer reopens resolved conversation",
		}).
		AssertStatus(http.StatusAccepted)

	queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)

	events := probe.Events()
	if len(events) != 4 {
		t.Fatalf("recorded %d events, want 4 (message.received, conversation.assigned, internal_note.created, conversation.updated): %+v", len(events), events)
	}
	wantOrder := []string{
		ws.EventMessageReceived,
		ws.EventConversationAssigned,
		ws.EventInternalNoteCreated,
		ws.EventConversationUpdated,
	}
	for i, wantName := range wantOrder {
		if events[i].EventName != wantName {
			t.Fatalf("events[%d].EventName = %q, want %q", i, events[i].EventName, wantName)
		}
	}
	for i, inTx := range probe.InTx() {
		if inTx {
			t.Fatalf("publish[%d] (%s) observed active transaction; all ws.Broadcaster calls must follow COMMIT", i, events[i].EventName)
		}
	}

	if got, ok := events[0].Payload["unread_count"].(float64); !ok || int(got) != 3 {
		t.Fatalf("message.received unread_count = %v, want 3", events[0].Payload["unread_count"])
	}
	if events[1].Payload["agent_uuid"] != aiAgent.UUID || events[1].Payload["previous_agent_uuid"] != fix.humanAgent.UUID {
		t.Fatalf("unexpected conversation.assigned payload: %+v", events[1].Payload)
	}
	if events[2].Payload["sender_type"] != models.MessageSenderTypeSystem {
		t.Fatalf("unexpected internal_note.created payload: %+v", events[2].Payload)
	}
	if got, ok := events[3].Payload["unread_count"].(float64); !ok || int(got) != 3 {
		t.Fatalf("conversation.updated unread_count = %v, want 3", events[3].Payload["unread_count"])
	}
	if events[3].Payload["status"] != models.ConversationStatusOpen || events[3].Payload["previous_status"] != models.ConversationStatusResolved {
		t.Fatalf("unexpected conversation.updated status fields: %+v", events[3].Payload)
	}
}
