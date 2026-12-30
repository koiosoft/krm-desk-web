package feature_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/broadcast"
	"go.laravel.com/broadcasttest"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/queuetest"
	"go.laravel.com/str"

	"app/conversation"
	"app/jobs"
	"app/middleware"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

func TestConversationActionsRequireAuthActiveTenantCSRFAndTenantIsolation(t *testing.T) {
	client := newConversationsTestClient(t)
	queued := queuetest.New(client)
	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	const missingConvUUID = "00000000-0000-4000-8000-000000000001"
	actionPaths := []string{
		"/conversations/" + missingConvUUID + "/status",
		"/conversations/" + missingConvUUID + "/simulate-inbound",
		"/conversations/" + missingConvUUID + "/typing",
	}

	user := seedDashboardUser(t, client, "No Tenant Action User", "no-tenant-action@example.test")
	ctx := client.Context()
	otherUser := seedDashboardUser(t, client, "Other Action User", "other-action@example.test")
	inactiveTenant := seedDashboardTenant(t, ctx, "Inactive Action", "inactive-act-t", "#111111", "#222222", nil, false)
	otherTenant := seedDashboardTenant(t, ctx, "Other Action", "other-act-t", "#333333", "#444444", nil, true)
	seedDashboardMembership(t, ctx, inactiveTenant.ID, user.ID, "agent", "online", nil)
	seedDashboardMembership(t, ctx, otherTenant.ID, otherUser.ID, "agent", "online", nil)

	for _, path := range actionPaths {
		client.WithoutRedirects().Post(path, nil).AssertRedirect("/login")
		client.WithoutRedirects().ActingAs(&user).Post(path, nil).AssertRedirect("/login")
		client.WithHeader("Sec-Fetch-Site", "cross-site").Post(path, nil).AssertStatus(http.StatusForbidden)

		for _, forbiddenTenantID := range []int64{inactiveTenant.ID, otherTenant.ID} {
			client.WithoutRedirects().
				ActingAs(&user).
				WithSession(map[string]any{middleware.ActiveTenantSessionKey: forbiddenTenantID}).
				PostJSON(path, map[string]any{"status": models.ConversationStatusResolved, "body": "Blocked"}).
				AssertRedirect("/login")
		}
	}

	fixActive := seedConversationMessageFixture(t, client, "act-001", "active-action@example.test", true, true)
	fixForeign := seedConversationMessageFixture(t, client, "act-002", "foreign-action@example.test", true, true)
	grantMessageWritePrivileges(t, ctx)

	authed := client.WithoutRedirects().
		ActingAs(&fixActive.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fixActive.tenant.ID})

	for _, targetUUID := range []string{fixForeign.conv.UUID, "00000000-0000-4000-8000-000000000999", "not-a-uuid"} {
		authed.PostJSON("/conversations/"+targetUUID+"/status", map[string]any{
			"status": models.ConversationStatusResolved,
		}).AssertStatus(http.StatusNotFound)

		authed.PostJSON("/conversations/"+targetUUID+"/simulate-inbound", map[string]any{
			"body": "Foreign or missing",
		}).AssertStatus(http.StatusNotFound)

		authed.PostJSON("/conversations/"+targetUUID+"/typing", map[string]any{
			"is_typing": true,
		}).AssertStatus(http.StatusNotFound)
	}

	queued.AssertNothingPushed()
	dispatched.AssertNotDispatched[conversation.ConversationUpdated]()
	broadcasts.AssertNothingBroadcasted()
}

func TestConversationStatusTransitionsValidationAndAfterCommitBroadcast(t *testing.T) {
	client := newConversationsTestClient(t)
	ctx := client.Context()

	fix := seedConversationMessageFixture(t, client, "act-003", "status-agent@example.test", true, true)
	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		return model.Update(txCtx, &fix.conv, db.Values{
			"assigned_agent_id": fix.humanAgent.ID,
		})
	}); err != nil {
		t.Fatalf("assign agent on conversation: %v", err)
	}
	grantMessageWritePrivileges(t, ctx)

	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	authed := client.WithoutRedirects().
		ActingAs(&fix.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID})

	// Invalid status values return 422 and never update or broadcast.
	for _, invalidPayload := range []map[string]any{
		{},
		{"status": ""},
		{"status": "   "},
		{"status": "closed"},
		{"status": "pending"},
	} {
		authed.PostJSON("/conversations/"+fix.conv.UUID+"/status", invalidPayload).
			AssertStatus(http.StatusUnprocessableEntity)
	}
	dispatched.AssertNotDispatched[conversation.ConversationUpdated]()
	broadcasts.AssertNothingBroadcasted()

	// Idempotent same-status request (open -> open) does not emit a duplicate update.
	authed.PostJSON("/conversations/"+fix.conv.UUID+"/status", map[string]any{
		"status": models.ConversationStatusOpen,
	}).AssertOK()
	dispatched.AssertNotDispatched[conversation.ConversationUpdated]()
	broadcasts.AssertNothingBroadcasted()

	// Valid transitions: open -> resolved -> abandoned -> open.
	transitions := []struct {
		from string
		to   string
	}{
		{from: models.ConversationStatusOpen, to: models.ConversationStatusResolved},
		{from: models.ConversationStatusResolved, to: models.ConversationStatusAbandoned},
		{from: models.ConversationStatusAbandoned, to: models.ConversationStatusOpen},
	}

	for idx, tr := range transitions {
		res := authed.PostJSON("/conversations/"+fix.conv.UUID+"/status", map[string]any{
			"status": tr.to,
		})
		res.AssertOK()

		var body map[string]any
		if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
			t.Fatalf("step %d unmarshal status response: %v (body=%s)", idx, err, res.Body)
		}
		if body["uuid"] != fix.conv.UUID || body["status"] != tr.to {
			t.Fatalf("step %d unexpected response payload: %#v", idx, body)
		}
	}

	dispatched.AssertDispatchedTimes[conversation.ConversationUpdated](len(transitions))
	broadcasts.AssertBroadcastedTimes[ws.ConversationUpdated](len(transitions))

	wantInboxesChannel := broadcast.Private("tenant." + fix.tenant.UUID + ".inboxes")
	wantConvChannel := broadcast.Private("tenant." + fix.tenant.UUID + ".conversation." + fix.conv.UUID)

	for _, tr := range transitions {
		dispatched.AssertDispatched(func(ev conversation.ConversationUpdated) bool {
			return ev.TenantUUID == fix.tenant.UUID &&
				ev.ConversationUUID == fix.conv.UUID &&
				ev.InboxUUID == fix.inbox.UUID &&
				ev.ContactUUID == fix.contact.UUID &&
				ev.PreviousStatus == tr.from &&
				ev.Status == tr.to &&
				ev.AgentUUID == fix.humanAgent.UUID &&
				ev.AgentKind == models.AgentKindHuman &&
				len(ev.UpdatedFields) == 1 && ev.UpdatedFields[0] == "status"
		})

		broadcasts.AssertBroadcasted(func(ev ws.ConversationUpdated, b broadcasttest.Broadcast) bool {
			return b.Queued &&
				b.Name == ws.EventConversationUpdated &&
				len(b.Channels) == 2 &&
				b.Channels[0] == wantInboxesChannel &&
				b.Channels[1] == wantConvChannel &&
				ev.TenantUUID == fix.tenant.UUID &&
				ev.ConversationUUID == fix.conv.UUID &&
				ev.PreviousStatus == tr.from &&
				ev.Status == tr.to &&
				ev.AgentUUID == fix.humanAgent.UUID &&
				ev.AgentKind == models.AgentKindHuman
		})
	}

	// Inertia form submission returns 303 redirect to /conversations/{uuid}.
	inertiaRes := authed.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
		Post("/conversations/"+fix.conv.UUID+"/status", url.Values{
			"status": {models.ConversationStatusResolved},
		})
	inertiaRes.AssertStatus(http.StatusSeeOther)
	if loc := inertiaRes.Header.Get("Location"); !strings.HasSuffix(loc, "/conversations/"+fix.conv.UUID) {
		t.Fatalf("expected 303 Location ending in /conversations/%s, got %q", fix.conv.UUID, loc)
	}

	var persisted models.Conversation
	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		var err error
		persisted, err = model.Query[models.Conversation]().WhereEq("id", fix.conv.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload conversation status: %v", err)
	}
	if persisted.Status != models.ConversationStatusResolved {
		t.Fatalf("persisted status = %q, want resolved", persisted.Status)
	}
}

func TestConversationSimulateInboundEnvironmentRestrictionAndJobDispatch(t *testing.T) {
	// Non-local/non-testing environments (production and staging) must return 404.
	for _, envName := range []string{"production", "staging"} {
		t.Run("blocked_in_"+envName, func(t *testing.T) {
			prodClient := tests.New(t, laraveltest.Env(map[string]string{
				"APP_ENV": envName,
				"APP_URL": "http://example.com",
			}))
			fix := seedConversationMessageFixture(t, prodClient, "act-004", "sim-"+envName+"@example.test", true, true)
			queued := queuetest.New(prodClient)

			prodClient.WithoutRedirects().
				ActingAs(&fix.user).
				WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
				PostJSON("/conversations/"+fix.conv.UUID+"/simulate-inbound", map[string]any{
					"body": "Should be blocked in " + envName,
				}).
				AssertStatus(http.StatusNotFound)

			queued.AssertNothingPushed()
		})
	}

	// Local and testing environments allow simulated inbound dispatch after COMMIT.
	for _, envName := range []string{"local", "testing"} {
		t.Run("allowed_in_"+envName, func(t *testing.T) {
			client := tests.New(t, laraveltest.Env(map[string]string{
				"APP_ENV": envName,
				"APP_URL": "http://example.com",
			}))
			ctx := client.Context()

			fix := seedConversationMessageFixture(t, client, "act-005", "sim-"+envName+"@example.test", true, true)
			grantMessageWritePrivileges(t, ctx)

			queued := queuetest.New(client)
			dispatched := eventtest.New(client)
			broadcasts := broadcasttest.New(client)

			authed := client.WithoutRedirects().
				ActingAs(&fix.user).
				WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID})

			// Blank body returns 422 without persisting or queueing.
			authed.PostJSON("/conversations/"+fix.conv.UUID+"/simulate-inbound", map[string]any{
				"body": "   ",
			}).AssertStatus(http.StatusUnprocessableEntity)
			queued.AssertNothingPushed()
			dispatched.AssertNotDispatched[conversation.MessageReceived]()

			res := authed.PostJSON("/conversations/"+fix.conv.UUID+"/simulate-inbound", map[string]any{
				"body":             "  Simulated customer reply  ",
				"channel_metadata": map[string]any{"source": "simulator"},
			})
			res.AssertStatus(http.StatusAccepted)

			queued.AssertNothingPushed()
			dispatched.AssertDispatchedTimes[conversation.MessageReceived](1)
			broadcasts.AssertBroadcastedTimes[ws.MessageReceived](1)

			// Inertia form submission returns 303 redirect to /conversations/{uuid}.
			inertiaRes := authed.WithHeader("X-Inertia", "true").
				WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
				Post("/conversations/"+fix.conv.UUID+"/simulate-inbound", url.Values{
					"body": {"Second simulated message"},
				})
			inertiaRes.AssertStatus(http.StatusSeeOther)
			if loc := inertiaRes.Header.Get("Location"); !strings.HasSuffix(loc, "/conversations/"+fix.conv.UUID) {
				t.Fatalf("expected 303 Location ending in /conversations/%s, got %q", fix.conv.UUID, loc)
			}
			queued.AssertNothingPushed()
			dispatched.AssertDispatchedTimes[conversation.MessageReceived](2)
			broadcasts.AssertBroadcastedTimes[ws.MessageReceived](2)

			var msgs []models.Message
			if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
				var qErr error
				msgs, qErr = model.Query[models.Message]().
					WhereEq("tenant_id", fix.tenant.ID).
					WhereEq("conversation_id", fix.conv.ID).
					OrderBy("id").
					Get(txCtx)
				return qErr
			}); err != nil {
				t.Fatalf("load simulated messages: %v", err)
			}
			if len(msgs) != 2 {
				t.Fatalf("expected 2 simulated messages, got %d", len(msgs))
			}
			if msgs[0].Body != "Simulated customer reply" || msgs[0].ChannelMetadata.V["source"] != "simulator" {
				t.Fatalf("unexpected first simulated message: %+v", msgs[0])
			}
			if msgs[1].Body != "Second simulated message" {
				t.Fatalf("unexpected second simulated message: %+v", msgs[1])
			}
		})
	}
}

func TestConversationSimulateInboundEndToEndPersistsContactMessageWithNullAgent(t *testing.T) {
	client := newConversationsTestClient(t)
	ctx := client.Context()

	fix := seedConversationMessageFixture(t, client, "act-006", "sim-e2e@example.test", true, true)
	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		return model.Update(txCtx, &fix.conv, db.Values{
			"status": models.ConversationStatusAbandoned,
		})
	}); err != nil {
		t.Fatalf("set conversation abandoned: %v", err)
	}
	grantMessageWritePrivileges(t, ctx)

	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	authed := client.WithoutRedirects().
		ActingAs(&fix.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID})

	authed.PostJSON("/conversations/"+fix.conv.UUID+"/simulate-inbound", map[string]any{
		"body": "Customer came back",
	}).AssertStatus(http.StatusAccepted)

	var (
		msgs []models.Message
		conv models.Conversation
	)
	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		var err error
		msgs, err = model.Query[models.Message]().WhereEq("conversation_id", fix.conv.ID).OrderBy("id").Get(txCtx)
		if err != nil {
			return err
		}
		conv, err = model.Query[models.Conversation]().WhereEq("id", fix.conv.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("inspect simulated inbound message: %v", err)
	}

	if len(msgs) != 2 {
		t.Fatalf("expected 2 persisted messages (inbound + reopen system internal_note), got %d", len(msgs))
	}
	msg := msgs[0]
	if msg.Direction != models.MessageDirectionInbound {
		t.Fatalf("direction = %q, want inbound", msg.Direction)
	}
	if msg.SenderType != models.MessageSenderTypeContact {
		t.Fatalf("sender_type = %q, want contact", msg.SenderType)
	}
	if msg.SenderAgentID != nil {
		t.Fatalf("sender_agent_id = %v, want nil", msg.SenderAgentID)
	}
	if msg.Body != "Customer came back" {
		t.Fatalf("body = %q, want 'Customer came back'", msg.Body)
	}
	note := msgs[1]
	if note.Direction != models.MessageDirectionInternalNote || note.SenderType != models.MessageSenderTypeSystem || note.SenderAgentID != nil {
		t.Fatalf("unexpected reopen system note: %+v", note)
	}
	if conv.Status != models.ConversationStatusOpen || conv.UnreadCount != 1 {
		t.Fatalf("conv status=%q unread_count=%d, want open/1", conv.Status, conv.UnreadCount)
	}

	dispatched.AssertDispatchedTimes[conversation.MessageReceived](1)
	dispatched.AssertDispatchedTimes[conversation.ConversationUpdated](1)
	broadcasts.AssertBroadcastedTimes[ws.MessageReceived](1)
	broadcasts.AssertBroadcastedTimes[ws.InternalNote](1)
	broadcasts.AssertBroadcastedTimes[ws.ConversationUpdated](1)
}

func TestConversationTypingRequiresActiveHumanAgentAndBroadcastsImmediately(t *testing.T) {
	client := newConversationsTestClient(t)
	ctx := client.Context()

	fixNoAgent := seedConversationMessageFixture(t, client, "act-007", "typing-no-agent@example.test", false, false)
	fixInactive := seedConversationMessageFixture(t, client, "act-008", "typing-inactive@example.test", true, false)
	fixActive := seedConversationMessageFixture(t, client, "act-009", "typing-active@example.test", true, true)

	// Give fixNoAgent's user an active human agent in another tenant to verify strict tenant scoping.
	seedDashboardMembership(t, ctx, fixActive.tenant.ID, fixNoAgent.user.ID, "agent", "online", nil)

	// Seed an AI agent linked to a user inside the rolled-back test transaction
	// so the handler's kind == 'human' guard is directly exercised.
	aiLinkedUser := seedDashboardUser(t, client, "AI Typing User", "ai-typing@example.test")
	seedDashboardMembership(t, ctx, fixActive.tenant.ID, aiLinkedUser.ID, "agent", "online", nil)
	if _, err := db.Exec(ctx, "ALTER TABLE agents DROP CONSTRAINT agents_kind_user_check"); err != nil {
		t.Fatalf("drop agents_kind_user_check: %v", err)
	}
	if err := (services.TenantContext{}).WithTenantTx(ctx, fixActive.tenant.ID, aiLinkedUser.ID, func(txCtx context.Context) error {
		aiAgent := models.Agent{
			TenantID:    fixActive.tenant.ID,
			UUID:        "10000000-0000-4000-8000-000000000997",
			Kind:        models.AgentKindAI,
			UserID:      &aiLinkedUser.ID,
			DisplayName: "JEV Typing",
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

	broadcasts := broadcasttest.New(client)

	for _, tc := range []struct {
		label    string
		actor    models.User
		tenantID int64
		convUUID string
	}{
		{label: "missing agent row", actor: fixNoAgent.user, tenantID: fixNoAgent.tenant.ID, convUUID: fixNoAgent.conv.UUID},
		{label: "inactive human agent", actor: fixInactive.user, tenantID: fixInactive.tenant.ID, convUUID: fixInactive.conv.UUID},
		{label: "non-human agent", actor: aiLinkedUser, tenantID: fixActive.tenant.ID, convUUID: fixActive.conv.UUID},
	} {
		res := client.WithoutRedirects().
			ActingAs(&tc.actor).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: tc.tenantID}).
			WithHeader("X-Inertia", "true").
			PostJSON("/conversations/"+tc.convUUID+"/typing", map[string]any{"is_typing": true})
		res.AssertStatus(http.StatusForbidden)
		if ct := res.Header.Get("Content-Type"); !strings.Contains(ct, "application/json") {
			t.Fatalf("%s: Content-Type = %q, want application/json", tc.label, ct)
		}
	}
	broadcasts.AssertNothingBroadcasted()

	now := time.Date(2026, 12, 23, 21, 0, 0, 0, time.UTC)
	client.TravelTo(now)

	authed := client.WithoutRedirects().
		ActingAs(&fixActive.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fixActive.tenant.ID})

	// Invalid is_typing value returns 422.
	authed.PostJSON("/conversations/"+fixActive.conv.UUID+"/typing", map[string]any{
		"is_typing": "yes-please",
	}).AssertStatus(http.StatusUnprocessableEntity)

	// Default body emits ephemeral typing event with is_typing=true and X-Socket-ID exclusion.
	authed.WithHeader("X-Socket-ID", "456.789").
		PostJSON("/conversations/"+fixActive.conv.UUID+"/typing", map[string]any{}).
		AssertStatus(http.StatusNoContent)

	// Explicit is_typing=false emits stop-typing event.
	authed.PostJSON("/conversations/"+fixActive.conv.UUID+"/typing", map[string]any{
		"is_typing": false,
	}).AssertStatus(http.StatusNoContent)

	wantChannel := broadcast.Private("tenant." + fixActive.tenant.UUID + ".conversation." + fixActive.conv.UUID)
	broadcasts.AssertBroadcastedTimes[ws.Typing](2)

	broadcasts.AssertBroadcasted(func(ev ws.Typing, b broadcasttest.Broadcast) bool {
		return !b.Queued &&
			b.Socket == "456.789" &&
			b.Name == ws.EventTyping &&
			len(b.Channels) == 1 &&
			b.Channels[0] == wantChannel &&
			ev.TenantUUID == fixActive.tenant.UUID &&
			ev.InboxUUID == fixActive.inbox.UUID &&
			ev.ConversationUUID == fixActive.conv.UUID &&
			ev.AgentUUID == fixActive.humanAgent.UUID &&
			ev.AgentKind == models.AgentKindHuman &&
			ev.IsTyping &&
			ev.SentAt.Equal(now)
	})

	broadcasts.AssertBroadcasted(func(ev ws.Typing, b broadcasttest.Broadcast) bool {
		return !b.Queued &&
			b.Socket == "" &&
			b.Name == ws.EventTyping &&
			len(b.Channels) == 1 &&
			b.Channels[0] == wantChannel &&
			ev.AgentUUID == fixActive.humanAgent.UUID &&
			ev.AgentKind == models.AgentKindHuman &&
			!ev.IsTyping
	})

	// Typing is strictly ephemeral and must not persist any messages.
	client.AssertDatabaseCount("messages", 0)
}

type simulateInboundFailingDriver struct {
	match string
	err   error
	count int
}

func (d *simulateInboundFailingDriver) Push(_ context.Context, _ string, payload []byte, _ time.Duration) error {
	if strings.Contains(string(payload), d.match) {
		d.count++
		return d.err
	}
	return nil
}

func (d *simulateInboundFailingDriver) Reserve(context.Context, []string) (queue.Reserved, error) {
	return nil, nil
}

func (d *simulateInboundFailingDriver) Clear(context.Context, string) (int64, error) {
	return 0, nil
}

func seedFeatureSimulateInboundAIRuntime(
	t *testing.T,
	ctx context.Context,
	fix conversationMessageFixture,
	coalesceWindowMS int,
) {
	t.Helper()

	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		provider := models.AIProvider{
			TenantID: fix.tenant.ID,
			Name:     "Feature AI Provider",
			BaseURL:  "https://api.example.com/v1",
			IsActive: true,
		}
		if err := model.Create(txCtx, &provider); err != nil {
			return err
		}

		aiModel := models.AIModel{
			TenantID:     fix.tenant.ID,
			AIProviderID: provider.ID,
			Name:         "Feature AI Model",
			ModelSlug:    "openai/gpt-4o-mini",
			IsActive:     true,
		}
		if err := model.Create(txCtx, &aiModel); err != nil {
			return err
		}

		profile := models.AIProfile{
			TenantID:         fix.tenant.ID,
			Name:             "Feature AI Profile",
			PrimaryModelID:   aiModel.ID,
			CoalesceWindowMS: coalesceWindowMS,
			MediaPolicy:      models.AIProfileMediaPolicyHandoffHuman,
			IsActive:         true,
		}
		if err := model.Create(txCtx, &profile); err != nil {
			return err
		}

		aiAgent := models.Agent{
			TenantID:    fix.tenant.ID,
			UUID:        str.UUID7(),
			Kind:        models.AgentKindAI,
			DisplayName: "Feature AI Agent",
			IsActive:    true,
		}
		if err := model.Create(txCtx, &aiAgent); err != nil {
			return err
		}

		cfg := models.AgentAIConfig{
			TenantID:    fix.tenant.ID,
			AgentID:     aiAgent.ID,
			AIProfileID: profile.ID,
			Overrides:   db.NewJSON(map[string]any{}),
		}
		if err := model.Create(txCtx, &cfg); err != nil {
			return err
		}

		return model.Update(txCtx, &fix.inbox, db.Values{
			"default_ai_agent_id": aiAgent.ID,
		})
	}); err != nil {
		t.Fatalf("seed feature simulate-inbound AI runtime: %v", err)
	}
}

func TestConversationSimulateInboundDispatchesDelayedAITurnAndPropagatesErrors(t *testing.T) {
	t.Run("reopens abandoned eligible conversation and enqueues delayed ProcessAITurnJob", func(t *testing.T) {
		client := newConversationsTestClient(t)
		ctx := client.Context()

		fix := seedConversationMessageFixture(t, client, "act-ai-001", "sim-ai-feature@example.test", true, true)
		seedFeatureSimulateInboundAIRuntime(t, ctx, fix, 4100)
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conv, db.Values{
				"status": models.ConversationStatusAbandoned,
			})
		}); err != nil {
			t.Fatalf("set conversation abandoned: %v", err)
		}
		grantMessageWritePrivileges(t, ctx)
		if _, err := db.Exec(ctx, "GRANT SELECT ON agent_ai_configs, ai_profiles, ai_models, ai_providers TO krm_app"); err != nil {
			t.Fatalf("grant AI select privileges to krm_app: %v", err)
		}

		queued := queuetest.New(client)
		dispatched := eventtest.New(client)
		broadcasts := broadcasttest.New(client)

		frozenNow := time.Date(2026, 12, 26, 22, 15, 0, 0, time.UTC)
		client.TravelTo(frozenNow)

		res := client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
			PostJSON("/conversations/"+fix.conv.UUID+"/simulate-inbound", map[string]any{
				"body": "Customer returned to AI inbox",
			})
		res.AssertStatus(http.StatusAccepted)

		var payload map[string]any
		if err := json.Unmarshal([]byte(res.Body), &payload); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if len(payload) != 2 || payload["queued"] != true || payload["conversation_uuid"] != fix.conv.UUID {
			t.Fatalf("unexpected response payload: %#v", payload)
		}

		var (
			msg  models.Message
			conv models.Conversation
		)
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			var qErr error
			msg, qErr = model.Query[models.Message]().
				WhereEq("tenant_id", fix.tenant.ID).
				WhereEq("conversation_id", fix.conv.ID).
				WhereEq("direction", models.MessageDirectionInbound).
				First(txCtx)
			if qErr != nil {
				return qErr
			}
			conv, qErr = model.Query[models.Conversation]().
				WhereEq("tenant_id", fix.tenant.ID).
				WhereEq("id", fix.conv.ID).
				First(txCtx)
			return qErr
		}); err != nil {
			t.Fatalf("reload message and conversation: %v", err)
		}

		if conv.Status != models.ConversationStatusOpen || conv.UnreadCount != 1 {
			t.Fatalf("conversation status=%q unread_count=%d, want open/1", conv.Status, conv.UnreadCount)
		}
		dispatched.AssertDispatchedTimes[conversation.MessageReceived](1)
		broadcasts.AssertBroadcastedTimes[ws.MessageReceived](1)
		queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)
		queued.AssertPushed(func(job queuetest.Job[jobs.ProcessAITurnJob]) bool {
			return job.Delay == 4100*time.Millisecond &&
				job.Job.TenantID == fix.tenant.ID &&
				job.Job.TenantUUID == fix.tenant.UUID &&
				job.Job.ConversationID == fix.conv.ID &&
				job.Job.ConversationUUID == fix.conv.UUID &&
				job.Job.TriggerMessageID == msg.ID &&
				job.Job.EnqueuedAt.Equal(frozenNow)
		})
	})

	t.Run("propagates ProcessAITurnJob queue failure as HTTP 500 without rolling back committed message", func(t *testing.T) {
		sentinelErr := errors.New("feature queue unavailable")
		driver := &simulateInboundFailingDriver{
			match: "ProcessAITurnJob",
			err:   sentinelErr,
		}

		client := tests.New(t,
			laraveltest.OptionFunc(func(_ testing.TB, opts *laravel.Options) {
				opts.QueueConnections = map[string]queue.Connection{
					"feature-sim-fail": {Driver: driver, Queue: "default"},
				}
			}),
			laraveltest.Queue("feature-sim-fail"),
		)
		ctx := client.Context()

		fix := seedConversationMessageFixture(t, client, "act-ai-002", "sim-ai-fail-feature@example.test", true, true)
		seedFeatureSimulateInboundAIRuntime(t, ctx, fix, 2000)
		grantMessageWritePrivileges(t, ctx)
		if _, err := db.Exec(ctx, "GRANT SELECT ON agent_ai_configs, ai_profiles, ai_models, ai_providers TO krm_app"); err != nil {
			t.Fatalf("grant AI select privileges to krm_app: %v", err)
		}

		res := client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
			PostJSON("/conversations/"+fix.conv.UUID+"/simulate-inbound", map[string]any{
				"body": "Queue failure should surface 500",
			})
		res.AssertStatus(http.StatusInternalServerError)

		if driver.count != 1 {
			t.Fatalf("failing driver count = %d, want 1", driver.count)
		}

		var msgCount int
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			var qErr error
			msgCount, qErr = model.Query[models.Message]().
				WhereEq("tenant_id", fix.tenant.ID).
				WhereEq("conversation_id", fix.conv.ID).
				Count(txCtx)
			return qErr
		}); err != nil {
			t.Fatalf("count committed messages: %v", err)
		}
		if msgCount != 1 {
			t.Fatalf("committed messages = %d, want 1", msgCount)
		}
	})
}
