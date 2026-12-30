package feature_test

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.laravel.com/broadcast"
	"go.laravel.com/broadcasttest"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"
	"go.laravel.com/webtest"

	appconfig "app/config"
	"app/conversation"
	"app/inbox"
	"app/jobs"
	"app/middleware"
	"app/models"
	"app/services"
	"app/ws"
)

type conversationMessageFixture struct {
	tenant     dashboardSeedTenant
	user       models.User
	humanAgent models.Agent
	inbox      models.Inbox
	contact    models.Contact
	conv       models.Conversation
}

func seedConversationMessageFixture(
	t *testing.T,
	client *laraveltest.Client,
	slug string,
	email string,
	withHumanAgent bool,
	agentActive bool,
) conversationMessageFixture {
	t.Helper()

	ctx := client.Context()
	user := seedDashboardUser(t, client, "Agent "+slug, email)
	tenant := seedDashboardTenant(t, ctx, "Tenant "+slug, slug, "#0f172a", "#38bdf8", nil, true)
	seedDashboardMembership(t, ctx, tenant.ID, user.ID, "agent", "online", nil)

	var (
		fix = conversationMessageFixture{
			tenant: tenant,
			user:   user,
		}
		tc services.TenantContext
	)
	if err := tc.WithTenantTx(ctx, tenant.ID, user.ID, func(txCtx context.Context) error {
		if withHumanAgent {
			fix.humanAgent = models.Agent{
				TenantID:    tenant.ID,
				UUID:        "10000000-0000-4000-8000-000000000" + slug[len(slug)-3:],
				Kind:        models.AgentKindHuman,
				UserID:      &user.ID,
				DisplayName: user.Name,
				IsActive:    true,
			}
			if err := model.Create(txCtx, &fix.humanAgent); err != nil {
				return err
			}
			if !agentActive {
				if err := model.Update(txCtx, &fix.humanAgent, db.Values{"is_active": false}); err != nil {
					return err
				}
				fix.humanAgent.IsActive = false
			}
		}

		fix.inbox = models.Inbox{
			TenantID: tenant.ID,
			UUID:     "20000000-0000-4000-8000-000000000" + slug[len(slug)-3:],
			Name:     "Support " + slug,
			Channel:  models.InboxChannelWhatsApp,
			Category: "support",
		}
		if _, err := inbox.Create(txCtx, &fix.inbox, inbox.Config{"token": "secret-token-" + slug}); err != nil {
			return err
		}

		fix.contact = models.Contact{
			TenantID: tenant.ID,
			UUID:     "30000000-0000-4000-8000-000000000" + slug[len(slug)-3:],
			Name:     "Contact " + slug,
		}
		if err := model.Create(txCtx, &fix.contact); err != nil {
			return err
		}

		fix.conv = models.Conversation{
			TenantID:  tenant.ID,
			UUID:      "40000000-0000-4000-8000-000000000" + slug[len(slug)-3:],
			InboxID:   fix.inbox.ID,
			ContactID: fix.contact.ID,
			Status:    models.ConversationStatusOpen,
		}
		return model.Create(txCtx, &fix.conv)
	}); err != nil {
		t.Fatalf("seed conversation message fixture %s: %v", slug, err)
	}

	return fix
}

func grantMessageWritePrivileges(t *testing.T, ctx context.Context) {
	t.Helper()

	for _, stmt := range []string{
		"GRANT USAGE ON SCHEMA public TO krm_app",
		"GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO krm_app",
		"GRANT SELECT ON users, tenants, tenant_users, inboxes, contacts, agents TO krm_app",
		"GRANT SELECT, UPDATE ON conversations TO krm_app",
		"GRANT SELECT, INSERT ON messages, attachments TO krm_app",
		"SET LOCAL ROLE krm_app",
	} {
		if _, err := db.Exec(ctx, stmt); err != nil {
			t.Fatalf("execute (%s): %v", stmt, err)
		}
	}
}

func TestConversationMessagesRequireAuthActiveTenantAndCSRF(t *testing.T) {
	client := newConversationsTestClient(t)
	queued := queuetest.New(client)
	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	const targetPath = "/conversations/00000000-0000-4000-8000-000000000001/messages"

	client.WithoutRedirects().Post(targetPath, nil).AssertRedirect("/login")

	user := seedDashboardUser(t, client, "No Tenant Msg User", "no-tenant-msg@example.test")
	client.WithoutRedirects().ActingAs(&user).Post(targetPath, nil).AssertRedirect("/login")

	client.WithHeader("Sec-Fetch-Site", "cross-site").
		Post(targetPath, nil).
		AssertStatus(http.StatusForbidden)

	ctx := client.Context()
	otherUser := seedDashboardUser(t, client, "Other Msg User", "other-msg@example.test")
	inactiveTenant := seedDashboardTenant(t, ctx, "Inactive Msg", "inactive-msg-t", "#111111", "#222222", nil, false)
	otherTenant := seedDashboardTenant(t, ctx, "Other Msg", "other-msg-t", "#333333", "#444444", nil, true)
	seedDashboardMembership(t, ctx, inactiveTenant.ID, user.ID, "agent", "online", nil)
	seedDashboardMembership(t, ctx, otherTenant.ID, otherUser.ID, "agent", "online", nil)

	for _, forbiddenTenantID := range []int64{inactiveTenant.ID, otherTenant.ID} {
		client.WithoutRedirects().
			ActingAs(&user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: forbiddenTenantID}).
			PostJSON(targetPath, map[string]any{
				"direction": models.MessageDirectionOutbound,
				"body":      "Blocked",
			}).
			AssertRedirect("/login")
	}

	queued.AssertNothingPushed()
	dispatched.AssertNotDispatched[conversation.MessageSent]()
	broadcasts.AssertNothingBroadcasted()
}

func TestConversationMessagesAuthorizationAndIsolation(t *testing.T) {
	client := newConversationsTestClient(t)
	ctx := client.Context()

	fixNoAgent := seedConversationMessageFixture(t, client, "msg-001", "no-agent@example.test", false, false)
	fixInactive := seedConversationMessageFixture(t, client, "msg-002", "inactive-agent@example.test", true, false)
	fixForeign := seedConversationMessageFixture(t, client, "msg-003", "foreign-agent@example.test", true, true)
	fixActive := seedConversationMessageFixture(t, client, "msg-004", "active-agent@example.test", true, true)

	// Give fixNoAgent's user an active human agent in tenant2 (fixForeign) to verify
	// agent membership is strictly scoped to the active tenant.
	seedDashboardMembership(t, ctx, fixForeign.tenant.ID, fixNoAgent.user.ID, "agent", "online", nil)
	if err := (services.TenantContext{}).WithTenantTx(ctx, fixForeign.tenant.ID, fixNoAgent.user.ID, func(txCtx context.Context) error {
		foreignAgent := models.Agent{
			TenantID:    fixForeign.tenant.ID,
			UUID:        "10000000-0000-4000-8000-000000000999",
			Kind:        models.AgentKindHuman,
			UserID:      &fixNoAgent.user.ID,
			DisplayName: fixNoAgent.user.Name,
			IsActive:    true,
		}
		return model.Create(txCtx, &foreignAgent)
	}); err != nil {
		t.Fatalf("seed cross-tenant agent: %v", err)
	}

	// Seed a non-human (AI) agent row linked to a user inside the rolled-back
	// test transaction by temporarily suspending the check constraint so the
	// handler's kind != 'human' guard is directly verified.
	aiLinkedUser := seedDashboardUser(t, client, "AI Linked User", "ai-linked@example.test")
	seedDashboardMembership(t, ctx, fixActive.tenant.ID, aiLinkedUser.ID, "agent", "online", nil)
	if _, err := db.Exec(ctx, "ALTER TABLE agents DROP CONSTRAINT agents_kind_user_check"); err != nil {
		t.Fatalf("drop agents_kind_user_check: %v", err)
	}
	if err := (services.TenantContext{}).WithTenantTx(ctx, fixActive.tenant.ID, aiLinkedUser.ID, func(txCtx context.Context) error {
		aiAgent := models.Agent{
			TenantID:    fixActive.tenant.ID,
			UUID:        "10000000-0000-4000-8000-000000000998",
			Kind:        models.AgentKindAI,
			UserID:      &aiLinkedUser.ID,
			DisplayName: "JEV Linked",
			IsActive:    true,
		}
		return model.Create(txCtx, &aiAgent)
	}); err != nil {
		t.Fatalf("seed non-human user agent: %v", err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE agents ADD CONSTRAINT agents_kind_user_check CHECK ((kind = 'human' AND user_id IS NOT NULL) OR (kind = 'ai' AND user_id IS NULL)) NOT VALID"); err != nil {
		t.Fatalf("restore agents_kind_user_check: %v", err)
	}

	grantMessageWritePrivileges(t, ctx)

	queued := queuetest.New(client)
	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	// 1. Foreign, nonexistent, and malformed conversation UUIDs return 404.
	activeClient := client.WithoutRedirects().
		ActingAs(&fixActive.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fixActive.tenant.ID})

	activeClient.PostJSON("/conversations/"+fixForeign.conv.UUID+"/messages", map[string]any{
		"direction": models.MessageDirectionOutbound,
		"body":      "Should not find foreign conversation",
	}).AssertStatus(http.StatusNotFound)

	activeClient.PostJSON("/conversations/00000000-0000-4000-8000-000000000999/messages", map[string]any{
		"direction": models.MessageDirectionOutbound,
		"body":      "Should not find missing conversation",
	}).AssertStatus(http.StatusNotFound)

	activeClient.PostJSON("/conversations/not-a-uuid/messages", map[string]any{
		"direction": models.MessageDirectionOutbound,
		"body":      "Malformed UUID",
	}).AssertStatus(http.StatusNotFound)

	// 2. Missing, inactive, and non-human agent rows return JSON-compatible 403
	// even when X-Inertia or non-JSON Accept headers are used (avoiding
	// Inertia's raw error overlay on the fetch-based composer).
	assertForbiddenJSON := func(t *testing.T, label string, actor models.User, tenantID int64, convUUID string) {
		t.Helper()

		c := client.WithoutRedirects().
			ActingAs(&actor).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenantID})

		jsonRes := c.PostJSON("/conversations/"+convUUID+"/messages", map[string]any{
			"direction": models.MessageDirectionOutbound,
			"body":      "Blocked reply",
		})
		jsonRes.AssertStatus(http.StatusForbidden)
		if ct := jsonRes.Header.Get("Content-Type"); !strings.Contains(ct, "application/json") {
			t.Fatalf("%s (PostJSON): Content-Type = %q, want application/json", label, ct)
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(jsonRes.Body), &payload); err != nil {
			t.Fatalf("%s (PostJSON): expected JSON 403 body, got %q (%v)", label, jsonRes.Body, err)
		}
		if msg, _ := payload["message"].(string); strings.TrimSpace(msg) == "" {
			t.Fatalf("%s (PostJSON): expected non-empty JSON message, got %#v", label, payload)
		}

		// Simulate a fetch/Inertia request without Accept: application/json.
		inertiaRes := c.WithHeader("X-Inertia", "true").
			WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
			Post("/conversations/"+convUUID+"/messages", url.Values{
				"direction": {models.MessageDirectionOutbound},
				"body":      {"Blocked reply"},
			})
		inertiaRes.AssertStatus(http.StatusForbidden)
		if ct := inertiaRes.Header.Get("Content-Type"); !strings.Contains(ct, "application/json") {
			t.Fatalf("%s (no Accept JSON): Content-Type = %q, want application/json", label, ct)
		}
		if inertiaRes.Header.Get("X-Inertia") != "" {
			t.Fatalf("%s: expected JSON 403 instead of Inertia Error page overlay", label)
		}
		if err := json.Unmarshal([]byte(inertiaRes.Body), &payload); err != nil {
			t.Fatalf("%s (no Accept JSON): expected JSON 403 body, got %q (%v)", label, inertiaRes.Body, err)
		}
	}

	assertForbiddenJSON(t, "missing agent row in active tenant", fixNoAgent.user, fixNoAgent.tenant.ID, fixNoAgent.conv.UUID)
	assertForbiddenJSON(t, "inactive human agent row", fixInactive.user, fixInactive.tenant.ID, fixInactive.conv.UUID)
	assertForbiddenJSON(t, "non-human agent row", aiLinkedUser, fixActive.tenant.ID, fixActive.conv.UUID)

	queued.AssertNothingPushed()
	dispatched.AssertNotDispatched[conversation.MessageSent]()
	broadcasts.AssertNothingBroadcasted()
}

func TestConversationMessagesOutboundCreationAndAfterCommitJobDispatch(t *testing.T) {
	client := newConversationsTestClient(t)
	ctx := client.Context()

	fix := seedConversationMessageFixture(t, client, "msg-005", "outbound-agent@example.test", true, true)
	grantMessageWritePrivileges(t, ctx)

	queued := queuetest.New(client)
	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	authed := client.WithoutRedirects().
		ActingAs(&fix.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID})

	// Invalid payloads return 422 and do not persist or dispatch.
	for _, invalidPayload := range []map[string]any{
		{"direction": models.MessageDirectionInbound, "body": "Cannot forge inbound"},
		{"direction": "invalid", "body": "Bad direction"},
		{"direction": models.MessageDirectionOutbound, "body": "   "},
		{"body": "Missing direction"},
	} {
		authed.PostJSON("/conversations/"+fix.conv.UUID+"/messages", invalidPayload).
			AssertStatus(http.StatusUnprocessableEntity)
	}
	queued.AssertNothingPushed()

	// Valid outbound message inserts pending agent message and dispatches SendOutgoingMessageJob after COMMIT.
	res := authed.PostJSON("/conversations/"+fix.conv.UUID+"/messages", map[string]any{
		"direction":        models.MessageDirectionOutbound,
		"body":             "  Hello from human agent!  ",
		"sender_type":      models.MessageSenderTypeSystem, // mass-assignment attempt must be ignored
		"delivery_status":  models.MessageDeliveryStatusSent,
		"channel_metadata": map[string]any{"composer": "web"},
	})
	res.AssertStatus(http.StatusCreated)

	var bodyProp map[string]any
	if err := json.Unmarshal([]byte(res.Body), &bodyProp); err != nil {
		t.Fatalf("unmarshal created outbound response: %v (body=%s)", err, res.Body)
	}
	assertNoForbiddenSerializationKeys(t, bodyProp, "created_outbound_message")

	if bodyProp["direction"] != models.MessageDirectionOutbound {
		t.Fatalf("response direction = %v, want %q", bodyProp["direction"], models.MessageDirectionOutbound)
	}
	if bodyProp["sender_type"] != models.MessageSenderTypeAgent {
		t.Fatalf("response sender_type = %v, want %q", bodyProp["sender_type"], models.MessageSenderTypeAgent)
	}
	if bodyProp["delivery_status"] != models.MessageDeliveryStatusPending {
		t.Fatalf("response delivery_status = %v, want %q", bodyProp["delivery_status"], models.MessageDeliveryStatusPending)
	}
	if bodyProp["body"] != "Hello from human agent!" {
		t.Fatalf("response body = %v, want %q", bodyProp["body"], "Hello from human agent!")
	}
	senderAgent, ok := bodyProp["sender_agent"].(map[string]any)
	if !ok || senderAgent["uuid"] != fix.humanAgent.UUID || senderAgent["kind"] != models.AgentKindHuman {
		t.Fatalf("unexpected sender_agent in response: %#v", bodyProp["sender_agent"])
	}

	var (
		msgs        []models.Message
		updatedConv models.Conversation
		tc          services.TenantContext
	)
	if err := tc.WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		var err error
		msgs, err = model.Query[models.Message]().OrderBy("id").Get(txCtx)
		if err != nil {
			return err
		}
		updatedConv, err = model.Query[models.Conversation]().WhereEq("id", fix.conv.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("inspect outbound message in DB: %v", err)
	}

	if len(msgs) != 1 {
		t.Fatalf("expected 1 persisted message, got %d", len(msgs))
	}
	persisted := msgs[0]
	if persisted.UUID != bodyProp["uuid"] {
		t.Fatalf("persisted uuid = %q, response uuid = %v", persisted.UUID, bodyProp["uuid"])
	}
	if persisted.Direction != models.MessageDirectionOutbound {
		t.Fatalf("persisted direction = %q, want outbound", persisted.Direction)
	}
	if persisted.SenderType != models.MessageSenderTypeAgent {
		t.Fatalf("persisted sender_type = %q, want agent", persisted.SenderType)
	}
	if persisted.SenderAgentID == nil || *persisted.SenderAgentID != fix.humanAgent.ID {
		t.Fatalf("persisted sender_agent_id = %v, want %d", persisted.SenderAgentID, fix.humanAgent.ID)
	}
	if persisted.DeliveryStatus != models.MessageDeliveryStatusPending {
		t.Fatalf("persisted delivery_status = %q, want pending", persisted.DeliveryStatus)
	}
	if persisted.Body != "Hello from human agent!" {
		t.Fatalf("persisted body = %q, want trimmed body", persisted.Body)
	}
	if updatedConv.LastMessageAt == nil {
		t.Fatalf("expected conversation last_message_at to be updated on outbound message")
	}

	queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
	queued.AssertPushed(func(job queuetest.Job[jobs.SendOutgoingMessageJob]) bool {
		return job.Job.TenantID == fix.tenant.ID &&
			job.Job.TenantUUID == fix.tenant.UUID &&
			job.Job.MessageID == persisted.ID
	})

	// Handler defers MessageSent event and Reverb broadcast to SendOutgoingMessageJob,
	// while initial human outbound reply on an unassigned conversation broadcasts takeover events.
	dispatched.AssertNotDispatched[conversation.MessageSent]()
	broadcasts.AssertNotBroadcasted[ws.MessageSent]()
	broadcasts.AssertBroadcastedTimes[ws.ConversationAssigned](1)
	broadcasts.AssertBroadcastedTimes[ws.ConversationUpdated](1)

	// Inertia form submission without Accept: application/json redirects 303 cleanly.
	inertiaRes := authed.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
		Post("/conversations/"+fix.conv.UUID+"/messages", url.Values{
			"direction": {models.MessageDirectionOutbound},
			"body":      {"Inertia outbound reply"},
		})
	inertiaRes.AssertStatus(http.StatusSeeOther)
	if loc := inertiaRes.Header.Get("Location"); !strings.HasSuffix(loc, "/conversations/"+fix.conv.UUID) {
		t.Fatalf("expected 303 Location ending in /conversations/%s, got %q", fix.conv.UUID, loc)
	}
	queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](2)
}

func TestConversationMessagesInternalNoteCreationAndInternalChannelBroadcast(t *testing.T) {
	client := newConversationsTestClient(t)
	ctx := client.Context()

	fix := seedConversationMessageFixture(t, client, "msg-006", "note-agent@example.test", true, true)
	grantMessageWritePrivileges(t, ctx)

	queued := queuetest.New(client)
	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	authed := client.WithoutRedirects().
		ActingAs(&fix.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID})

	res := authed.PostJSON("/conversations/"+fix.conv.UUID+"/messages", map[string]any{
		"direction":       models.MessageDirectionInternalNote,
		"body":            "  Escalate this ticket to tier 2  ",
		"delivery_status": models.MessageDeliveryStatusPending, // must remain sent for internal_note
	})
	res.AssertStatus(http.StatusCreated)

	var bodyProp map[string]any
	if err := json.Unmarshal([]byte(res.Body), &bodyProp); err != nil {
		t.Fatalf("unmarshal created internal note response: %v (body=%s)", err, res.Body)
	}
	assertNoForbiddenSerializationKeys(t, bodyProp, "created_internal_note")

	if bodyProp["direction"] != models.MessageDirectionInternalNote {
		t.Fatalf("response direction = %v, want %q", bodyProp["direction"], models.MessageDirectionInternalNote)
	}
	if bodyProp["sender_type"] != models.MessageSenderTypeAgent {
		t.Fatalf("response sender_type = %v, want %q", bodyProp["sender_type"], models.MessageSenderTypeAgent)
	}
	if bodyProp["delivery_status"] != models.MessageDeliveryStatusSent {
		t.Fatalf("response delivery_status = %v, want %q", bodyProp["delivery_status"], models.MessageDeliveryStatusSent)
	}

	var (
		msgs []models.Message
		tc   services.TenantContext
	)
	if err := tc.WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		var err error
		msgs, err = model.Query[models.Message]().OrderBy("id").Get(txCtx)
		return err
	}); err != nil {
		t.Fatalf("inspect internal note in DB: %v", err)
	}

	if len(msgs) != 1 {
		t.Fatalf("expected 1 persisted internal note, got %d", len(msgs))
	}
	persisted := msgs[0]
	if persisted.Direction != models.MessageDirectionInternalNote {
		t.Fatalf("persisted direction = %q, want internal_note", persisted.Direction)
	}
	if persisted.SenderType != models.MessageSenderTypeAgent {
		t.Fatalf("persisted sender_type = %q, want agent", persisted.SenderType)
	}
	if persisted.SenderAgentID == nil || *persisted.SenderAgentID != fix.humanAgent.ID {
		t.Fatalf("persisted sender_agent_id = %v, want %d", persisted.SenderAgentID, fix.humanAgent.ID)
	}
	if persisted.DeliveryStatus != models.MessageDeliveryStatusSent {
		t.Fatalf("persisted delivery_status = %q, want sent", persisted.DeliveryStatus)
	}
	if persisted.Body != "Escalate this ticket to tier 2" {
		t.Fatalf("persisted body = %q", persisted.Body)
	}

	// Internal notes must NEVER dispatch SendOutgoingMessageJob or invoke a channel driver.
	queued.AssertNothingPushed()

	dispatched.AssertDispatchedTimes[conversation.MessageSent](1)
	dispatched.AssertDispatched(func(ev conversation.MessageSent) bool {
		return ev.TenantUUID == fix.tenant.UUID &&
			ev.ConversationUUID == fix.conv.UUID &&
			ev.InboxUUID == fix.inbox.UUID &&
			ev.ContactUUID == fix.contact.UUID &&
			ev.MessageUUID == persisted.UUID &&
			ev.Channel == fix.inbox.Channel &&
			ev.Direction == models.MessageDirectionInternalNote &&
			ev.SenderType == models.MessageSenderTypeAgent &&
			ev.AgentUUID == fix.humanAgent.UUID &&
			ev.AgentKind == models.AgentKindHuman &&
			ev.DeliveryStatus == models.MessageDeliveryStatusSent &&
			ev.Body == "Escalate this ticket to tier 2"
	})

	wantInternalChannel := broadcast.Private("tenant." + fix.tenant.UUID + ".conversation." + fix.conv.UUID)
	broadcasts.AssertBroadcastedTimes[ws.InternalNote](1)
	broadcasts.AssertBroadcasted(func(ev ws.InternalNote, b broadcasttest.Broadcast) bool {
		return b.Queued &&
			b.Name == ws.EventInternalNoteCreated &&
			len(b.Channels) == 1 &&
			b.Channels[0] == wantInternalChannel &&
			ev.TenantUUID == fix.tenant.UUID &&
			ev.ConversationUUID == fix.conv.UUID &&
			ev.InboxUUID == fix.inbox.UUID &&
			ev.MessageUUID == persisted.UUID &&
			ev.Direction == models.MessageDirectionInternalNote &&
			ev.SenderType == models.MessageSenderTypeAgent &&
			ev.AgentUUID == fix.humanAgent.UUID &&
			ev.AgentKind == models.AgentKindHuman &&
			ev.Body == "Escalate this ticket to tier 2"
	})

	// Created internal note is immediately visible in GET /conversations/{uuid}.
	showRes := authed.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
		Get("/conversations/" + fix.conv.UUID).
		AssertOK()
	var showPayload conversationsInertiaPayload
	if err := json.Unmarshal([]byte(showRes.Body), &showPayload); err != nil {
		t.Fatalf("unmarshal show payload: %v", err)
	}
	selected := showPayload.Props["selected_conversation"].(map[string]any)
	msgsProp := selected["messages"].([]any)
	if len(msgsProp) != 1 || msgsProp[0].(map[string]any)["uuid"] != persisted.UUID {
		t.Fatalf("expected GET /conversations/{uuid} to include created internal note %s, got %#v", persisted.UUID, msgsProp)
	}
}

func countFilesInDir(t *testing.T, root string) int {
	t.Helper()

	count := 0
	err := filepath.WalkDir(root, func(_ string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() {
			count++
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk media root %s: %v", root, err)
	}

	return count
}

func assertNoSensitiveMessageOrAttachmentKeys(t *testing.T, value any, path string) {
	t.Helper()

	assertNoForbiddenSerializationKeys(t, value, path)

	switch typed := value.(type) {
	case map[string]any:
		if _, hasCreds := typed["credentials"]; hasCreds {
			t.Fatalf("forbidden key %q exposed at %s", "credentials", path)
		}
		if atts, ok := typed["attachments"].([]any); ok {
			for idx, item := range atts {
				assertNoSensitiveModelKeys(t, item, fmt.Sprintf("%s.attachments[%d]", path, idx))
			}
		}
	}
}

func TestConversationMessagesMultipartAttachmentCreationAndValidation(t *testing.T) {
	client := newConversationsTestClient(t)
	ctx := client.Context()

	mediaRoot := t.TempDir()
	localStore, err := services.NewLocalMediaStorage(mediaRoot)
	if err != nil {
		t.Fatalf("NewLocalMediaStorage: %v", err)
	}
	mediaCfg := appconfig.MediaFrom(ctx)
	mediaCfg.Disk = models.AttachmentStorageDiskLocal
	mediaCfg.LocalRootDir = mediaRoot
	mediaCfg.Storage = localStore
	mediaCfg.MaxAttachmentBytes = 4096

	fix := seedConversationMessageFixture(t, client, "msg-007", "multipart-agent@example.test", true, true)
	fixNoAgent := seedConversationMessageFixture(t, client, "msg-008", "multipart-noagent@example.test", false, false)
	fixForeign := seedConversationMessageFixture(t, client, "msg-009", "multipart-foreign@example.test", true, true)
	grantMessageWritePrivileges(t, ctx)

	queued := queuetest.New(client)
	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	authedJSON := client.WithoutRedirects().
		ActingAs(&fix.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
		WithHeader("Accept", "application/json")

	pngFile := webtest.FakeImage("attachment", "../../etc/passwd\r\nphoto.png", 4, 4)

	// Non-agent user attempting to send an attachment returns 403 and writes nothing to disk.
	client.NewBrowser().WithoutRedirects().
		ActingAs(&fixNoAgent.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fixNoAgent.tenant.ID}).
		WithHeader("Accept", "application/json").
		Upload("/conversations/"+fixNoAgent.conv.UUID+"/messages", url.Values{
			"direction": {models.MessageDirectionOutbound},
		}, pngFile).
		AssertStatus(http.StatusForbidden)

	// Foreign conversation returns 404 and writes nothing to disk.
	authedJSON.Upload("/conversations/"+fixForeign.conv.UUID+"/messages", url.Values{
		"direction": {models.MessageDirectionOutbound},
	}, pngFile).AssertStatus(http.StatusNotFound)

	// Validation failures: empty body without attachment, >1 attachment, 0-byte, disguised HTML, disguised ELF.
	authedJSON.Upload("/conversations/"+fix.conv.UUID+"/messages", url.Values{
		"direction": {models.MessageDirectionOutbound},
		"body":      {"   "},
	}).AssertStatus(http.StatusUnprocessableEntity)

	authedJSON.Upload("/conversations/"+fix.conv.UUID+"/messages", url.Values{
		"direction": {models.MessageDirectionOutbound},
		"body":      {"Two files"},
	},
		webtest.FakeImage("attachment", "one.png", 2, 2),
		webtest.FakeImage("attachment", "two.png", 2, 2),
	).AssertStatus(http.StatusUnprocessableEntity)

	authedJSON.Upload("/conversations/"+fix.conv.UUID+"/messages", url.Values{
		"direction": {models.MessageDirectionOutbound},
		"body":      {"Two files plural"},
	},
		webtest.FakeImage("attachments", "one.png", 2, 2),
		webtest.FakeImage("attachments", "two.png", 2, 2),
	).AssertStatus(http.StatusUnprocessableEntity)

	authedJSON.Upload("/conversations/"+fix.conv.UUID+"/messages", url.Values{
		"direction": {models.MessageDirectionOutbound},
		"body":      {"Two files mixed fields"},
	},
		webtest.FakeImage("attachment", "one.png", 2, 2),
		webtest.FakeImage("attachments", "two.png", 2, 2),
	).AssertStatus(http.StatusUnprocessableEntity)

	authedJSON.Upload("/conversations/"+fix.conv.UUID+"/messages", url.Values{
		"direction": {models.MessageDirectionOutbound},
	}, webtest.File{
		Field:   "attachment",
		Name:    "empty.png",
		Content: []byte{},
	}).AssertStatus(http.StatusUnprocessableEntity)

	authedJSON.Upload("/conversations/"+fix.conv.UUID+"/messages", url.Values{
		"direction": {models.MessageDirectionOutbound},
		"body":      {"Two files mixed fields"},
	},
		webtest.FakeImage("attachment", "one.png", 2, 2),
		webtest.FakeImage("attachments", "two.png", 2, 2),
	).AssertStatus(http.StatusUnprocessableEntity)

	authedJSON.Upload("/conversations/"+fix.conv.UUID+"/messages", url.Values{
		"direction": {models.MessageDirectionOutbound},
	}, webtest.File{
		Field:   "attachment",
		Name:    "receipt.png",
		Content: []byte("<html><script>alert(1)</script></html>"),
	}).AssertStatus(http.StatusUnprocessableEntity)

	authedJSON.Upload("/conversations/"+fix.conv.UUID+"/messages", url.Values{
		"direction": {models.MessageDirectionOutbound},
		"body":      {"Two files mixed fields"},
	},
		webtest.FakeImage("attachment", "one.png", 2, 2),
		webtest.FakeImage("attachments", "two.png", 2, 2),
	).AssertStatus(http.StatusUnprocessableEntity)

	authedJSON.Upload("/conversations/"+fix.conv.UUID+"/messages", url.Values{
		"direction": {models.MessageDirectionOutbound},
	}, webtest.File{
		Field:   "attachment",
		Name:    "invoice.pdf",
		Content: []byte("\x7fELF\x02\x01\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00"),
	}).AssertStatus(http.StatusUnprocessableEntity)

	// Oversized attachment exceeds MAX_ATTACHMENT_BYTES (4096) -> 413.
	oversized := make([]byte, 4097)
	copy(oversized, "%PDF-1.7\n")
	authedJSON.Upload("/conversations/"+fix.conv.UUID+"/messages", url.Values{
		"direction": {models.MessageDirectionOutbound},
		"body":      {"Two files mixed fields"},
	},
		webtest.FakeImage("attachment", "one.png", 2, 2),
		webtest.FakeImage("attachments", "two.png", 2, 2),
	).AssertStatus(http.StatusUnprocessableEntity)

	authedJSON.Upload("/conversations/"+fix.conv.UUID+"/messages", url.Values{
		"direction": {models.MessageDirectionOutbound},
	}, webtest.File{
		Field:   "attachment",
		Name:    "huge.pdf",
		Content: oversized,
	}).AssertStatus(http.StatusRequestEntityTooLarge)

	if files := countFilesInDir(t, mediaRoot); files != 0 {
		t.Fatalf("expected 0 disk files after rejected uploads, got %d", files)
	}
	queued.AssertNothingPushed()

	// Happy path 1: empty body allowed when valid attachment exists.
	res := authedJSON.Upload("/conversations/"+fix.conv.UUID+"/messages", url.Values{
		"direction": {models.MessageDirectionOutbound},
	}, pngFile)
	res.AssertStatus(http.StatusCreated)

	var created map[string]any
	if err := json.Unmarshal([]byte(res.Body), &created); err != nil {
		t.Fatalf("unmarshal multipart response: %v (body=%s)", err, res.Body)
	}
	assertNoSensitiveMessageOrAttachmentKeys(t, created, "multipart_created_message")

	if created["body"] != "" {
		t.Fatalf("expected empty body, got %#v", created["body"])
	}
	if created["direction"] != models.MessageDirectionOutbound {
		t.Fatalf("direction = %v, want outbound", created["direction"])
	}
	if created["delivery_status"] != models.MessageDeliveryStatusPending {
		t.Fatalf("delivery_status = %v, want pending", created["delivery_status"])
	}
	atts, ok := created["attachments"].([]any)
	if !ok || len(atts) != 1 {
		t.Fatalf("expected 1 attachment in response, got %#v", created["attachments"])
	}
	attProp := atts[0].(map[string]any)
	if attProp["status"] != models.AttachmentStatusReady {
		t.Fatalf("attachment status = %v, want ready", attProp["status"])
	}
	if attProp["mime_type"] != "image/png" {
		t.Fatalf("attachment mime_type = %v, want image/png", attProp["mime_type"])
	}
	origName, _ := attProp["original_filename"].(string)
	if origName == "" || strings.ContainsAny(origName, "/\\\r\n\x00") || strings.Contains(origName, "..") {
		t.Fatalf("unsafe original_filename %q", origName)
	}
	if gotSize, ok := attProp["size_bytes"].(float64); !ok || int(gotSize) != len(pngFile.Content) {
		t.Fatalf("attachment size_bytes = %v, want %d", attProp["size_bytes"], len(pngFile.Content))
	}

	// Verify DB state and private disk file + GET /attachments/{uuid} streaming.
	var (
		msgs   []models.Message
		dbAtts []models.Attachment
		tc     services.TenantContext
	)
	if err := tc.WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		var qErr error
		msgs, qErr = model.Query[models.Message]().OrderBy("id").Get(txCtx)
		if qErr != nil {
			return qErr
		}
		dbAtts, qErr = model.Query[models.Attachment]().OrderBy("id").Get(txCtx)
		return qErr
	}); err != nil {
		t.Fatalf("inspect multipart message and attachment in DB: %v", err)
	}

	if len(msgs) != 1 || len(dbAtts) != 1 {
		t.Fatalf("expected 1 message and 1 attachment in DB, got msgs=%d atts=%d", len(msgs), len(dbAtts))
	}
	persistedAtt := dbAtts[0]
	if persistedAtt.UUID != attProp["uuid"] {
		t.Fatalf("attachment uuid mismatch: db=%q resp=%v", persistedAtt.UUID, attProp["uuid"])
	}
	if persistedAtt.Status != models.AttachmentStatusReady {
		t.Fatalf("db attachment status = %q, want ready", persistedAtt.Status)
	}
	if persistedAtt.StorageDisk != models.AttachmentStorageDiskLocal {
		t.Fatalf("db attachment storage_disk = %q, want local", persistedAtt.StorageDisk)
	}
	wantPrefix := fmt.Sprintf("tenants/%d/conversations/%d/", fix.tenant.ID, fix.conv.ID)
	if !strings.HasPrefix(persistedAtt.StoragePath, wantPrefix) || !strings.HasSuffix(persistedAtt.StoragePath, ".png") {
		t.Fatalf("unexpected storage_path %q", persistedAtt.StoragePath)
	}

	rc, openErr := localStore.Open(ctx, persistedAtt.StoragePath)
	if openErr != nil {
		t.Fatalf("open stored private file %q: %v", persistedAtt.StoragePath, openErr)
	}
	diskBytes, readErr := io.ReadAll(rc)
	_ = rc.Close()
	if readErr != nil || string(diskBytes) != string(pngFile.Content) {
		t.Fatalf("disk file mismatch (err=%v len=%d want=%d)", readErr, len(diskBytes), len(pngFile.Content))
	}

	// Streamed via private attachment endpoint.
	streamRes := authedJSON.Get("/attachments/" + persistedAtt.UUID).AssertOK()
	if streamRes.Body != string(pngFile.Content) {
		t.Fatalf("streamed attachment bytes mismatch")
	}

	// Happy path 2: multipart text-only works cleanly with empty attachments slice.
	textRes := authedJSON.Upload("/conversations/"+fix.conv.UUID+"/messages", url.Values{
		"direction": {models.MessageDirectionOutbound},
		"body":      {"  Multipart text only  "},
	})
	textRes.AssertStatus(http.StatusCreated)
	var textCreated map[string]any
	if err := json.Unmarshal([]byte(textRes.Body), &textCreated); err != nil {
		t.Fatalf("unmarshal text multipart response: %v", err)
	}
	if textCreated["body"] != "Multipart text only" {
		t.Fatalf("text multipart body = %v, want trimmed", textCreated["body"])
	}
	if textAtts, ok := textCreated["attachments"].([]any); !ok || len(textAtts) != 0 {
		t.Fatalf("expected 0 attachments for text-only multipart, got %#v", textCreated["attachments"])
	}

	queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](2)
	dispatched.AssertNotDispatched[conversation.MessageSent]()
	broadcasts.AssertNotBroadcasted[ws.MessageSent]()
	broadcasts.AssertBroadcastedTimes[ws.ConversationAssigned](1)
	broadcasts.AssertBroadcastedTimes[ws.ConversationUpdated](1)
}

func TestConversationMessagesDeletesDiskFileWhenDatabaseInsertFails(t *testing.T) {
	client := newConversationsTestClient(t)
	ctx := client.Context()

	mediaRoot := t.TempDir()
	localStore, err := services.NewLocalMediaStorage(mediaRoot)
	if err != nil {
		t.Fatalf("NewLocalMediaStorage: %v", err)
	}
	mediaCfg := appconfig.MediaFrom(ctx)
	mediaCfg.Disk = models.AttachmentStorageDiskLocal
	mediaCfg.LocalRootDir = mediaRoot
	mediaCfg.Storage = localStore

	fix := seedConversationMessageFixture(t, client, "msg-010", "rollback-agent@example.test", true, true)
	grantMessageWritePrivileges(t, ctx)

	// Revoke INSERT on attachments for krm_app inside this test transaction so
	// message creation and mediaStorage.Save succeed, then attachment INSERT fails.
	if _, err := db.Exec(ctx, "RESET ROLE"); err != nil {
		t.Fatalf("RESET ROLE: %v", err)
	}
	if _, err := db.Exec(ctx, "REVOKE INSERT ON attachments FROM krm_app"); err != nil {
		t.Fatalf("REVOKE INSERT ON attachments: %v", err)
	}
	if _, err := db.Exec(ctx, "SET LOCAL ROLE krm_app"); err != nil {
		t.Fatalf("SET LOCAL ROLE krm_app: %v", err)
	}

	queued := queuetest.New(client)
	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	authedJSON := client.WithoutRedirects().
		ActingAs(&fix.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
		WithHeader("Accept", "application/json")

	res := authedJSON.Upload("/conversations/"+fix.conv.UUID+"/messages", url.Values{
		"direction": {models.MessageDirectionOutbound},
		"body":      {"Should roll back completely"},
	}, webtest.FakeImage("attachment", "rollback.png", 3, 3))
	res.AssertStatus(http.StatusInternalServerError)

	// Disk file must have been deleted.
	if files := countFilesInDir(t, mediaRoot); files != 0 {
		t.Fatalf("expected 0 files remaining on disk after DB failure, got %d", files)
	}

	// Database changes (message, attachment, conversation.last_message_at) must have rolled back.
	var (
		msgs        []models.Message
		atts        []models.Attachment
		updatedConv models.Conversation
		tc          services.TenantContext
	)
	if err := tc.WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		var qErr error
		msgs, qErr = model.Query[models.Message]().Get(txCtx)
		if qErr != nil {
			return qErr
		}
		atts, qErr = model.Query[models.Attachment]().Get(txCtx)
		if qErr != nil {
			return qErr
		}
		updatedConv, qErr = model.Query[models.Conversation]().WhereEq("id", fix.conv.ID).First(txCtx)
		return qErr
	}); err != nil {
		t.Fatalf("inspect rolled-back state: %v", err)
	}

	if len(msgs) != 0 || len(atts) != 0 {
		t.Fatalf("expected 0 messages and 0 attachments after rollback, got msgs=%d atts=%d", len(msgs), len(atts))
	}
	if updatedConv.LastMessageAt != nil {
		t.Fatalf("expected conversation last_message_at to remain nil after rollback, got %v", *updatedConv.LastMessageAt)
	}

	queued.AssertNothingPushed()
	dispatched.AssertNotDispatched[conversation.MessageSent]()
	broadcasts.AssertNothingBroadcasted()
}

func TestConversationMessagesInternalNoteWithAttachmentPermittedWhenWhatsAppWindowExpired(t *testing.T) {
	client := newConversationsTestClient(t)
	ctx := client.Context()

	mediaRoot := t.TempDir()
	localStore, err := services.NewLocalMediaStorage(mediaRoot)
	if err != nil {
		t.Fatalf("NewLocalMediaStorage: %v", err)
	}
	mediaCfg := appconfig.MediaFrom(ctx)
	mediaCfg.Disk = models.AttachmentStorageDiskLocal
	mediaCfg.LocalRootDir = mediaRoot
	mediaCfg.Storage = localStore

	fix := seedConversationMessageFixture(t, client, "msg-011", "expired-wa-note@example.test", true, true)
	expiredAt := date.Now(ctx).Add(-48 * time.Hour)
	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		return model.Update(txCtx, &fix.conv, db.Values{
			"messaging_window_expires_at": expiredAt,
		})
	}); err != nil {
		t.Fatalf("set expired messaging window: %v", err)
	}

	grantMessageWritePrivileges(t, ctx)

	queued := queuetest.New(client)
	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	authedJSON := client.WithoutRedirects().
		ActingAs(&fix.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
		WithHeader("Accept", "application/json")

	pdfPayload := []byte("%PDF-1.7\n1 0 obj\n<< /Type /Catalog >>\nendobj\n")
	res := authedJSON.Upload("/conversations/"+fix.conv.UUID+"/messages", url.Values{
		"direction": {models.MessageDirectionInternalNote},
	}, webtest.File{
		Field:   "attachments",
		Name:    "internal-brief.pdf",
		Content: pdfPayload,
	})
	res.AssertStatus(http.StatusCreated)

	var created map[string]any
	if err := json.Unmarshal([]byte(res.Body), &created); err != nil {
		t.Fatalf("unmarshal internal note attachment response: %v", err)
	}
	assertNoSensitiveMessageOrAttachmentKeys(t, created, "expired_wa_internal_note")

	if created["direction"] != models.MessageDirectionInternalNote {
		t.Fatalf("direction = %v, want internal_note", created["direction"])
	}
	if created["delivery_status"] != models.MessageDeliveryStatusSent {
		t.Fatalf("delivery_status = %v, want sent", created["delivery_status"])
	}
	atts := created["attachments"].([]any)
	if len(atts) != 1 || atts[0].(map[string]any)["mime_type"] != "application/pdf" {
		t.Fatalf("unexpected attachments payload: %#v", created["attachments"])
	}

	queued.AssertNothingPushed()
	dispatched.AssertDispatchedTimes[conversation.MessageSent](1)
	dispatched.AssertDispatched(func(ev conversation.MessageSent) bool {
		return ev.Direction == models.MessageDirectionInternalNote &&
			ev.InteractionType == fix.conv.InteractionType &&
			ev.MessagingWindowExpiresAt != nil &&
			ev.MessagingWindowExpiresAt.Equal(expiredAt) &&
			len(ev.Attachments) == 1 &&
			ev.Attachments[0].MimeType == "application/pdf" &&
			ev.Attachments[0].OriginalFilename == "internal-brief.pdf" &&
			ev.Attachments[0].Status == models.AttachmentStatusReady
	})
	broadcasts.AssertBroadcastedTimes[ws.InternalNote](1)
	broadcasts.AssertBroadcasted(func(ev ws.InternalNote, b broadcasttest.Broadcast) bool {
		return b.Queued &&
			len(b.Channels) == 1 &&
			b.Channels[0] == broadcast.Private("tenant."+fix.tenant.UUID+".conversation."+fix.conv.UUID) &&
			len(ev.Attachments) == 1 &&
			ev.Attachments[0].MimeType == "application/pdf" &&
			ev.Attachments[0].Status == models.AttachmentStatusReady
	})
}
