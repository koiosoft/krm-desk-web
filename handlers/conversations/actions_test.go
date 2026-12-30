package conversations_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/hash"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/queuetest"
	"go.laravel.com/routing"
	"go.laravel.com/str"
	"go.laravel.com/validation"

	"app/conversation"
	"app/handlers/conversations"
	"app/inbox"
	"app/jobs"
	"app/middleware"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

type actionsFixture struct {
	tenant     models.Tenant
	user       models.User
	humanAgent models.Agent
	inbox      models.Inbox
	contact    models.Contact
	conv       models.Conversation
}

func seedActionsFixture(
	t *testing.T,
	client *laraveltest.Client,
	slug string,
	email string,
	withHumanAgent bool,
	agentActive bool,
) actionsFixture {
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
	`, "Agent "+slug, email, hashed)
	if err != nil {
		t.Fatalf("insert user %q: %v", email, err)
	}
	user := models.User{ID: userID, Name: "Agent " + slug, Email: email}

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	var tenant models.Tenant
	err = db.SelectOneInto(ctx, &tenant, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id, uuid, name, slug, brand_primary, brand_accent, is_active
	`, "Tenant "+slug, slug)
	if err != nil {
		t.Fatalf("insert tenant %q: %v", slug, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(tenant.ID, 10)); err != nil {
			return err
		}
		_, err := db.Exec(txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
			VALUES (?, ?, 'agent', 'online', NOW(), NOW())
		`, tenant.ID, user.ID)
		return err
	}); err != nil {
		t.Fatalf("insert tenant membership %s: %v", slug, err)
	}

	fix := actionsFixture{
		tenant: tenant,
		user:   user,
	}
	if err := (services.TenantContext{}).WithTenantTx(ctx, tenant.ID, user.ID, func(txCtx context.Context) error {
		if withHumanAgent {
			fix.humanAgent = models.Agent{
				TenantID:    tenant.ID,
				UUID:        str.UUID7(),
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
			UUID:     str.UUID7(),
			Name:     "Inbox " + slug,
			Channel:  models.InboxChannelWhatsApp,
			Category: "support",
		}
		if _, err := inbox.Create(txCtx, &fix.inbox, inbox.Config{"token": "secret-" + slug}); err != nil {
			return err
		}

		fix.contact = models.Contact{
			TenantID: tenant.ID,
			UUID:     str.UUID7(),
			Name:     "Contact " + slug,
		}
		if err := model.Create(txCtx, &fix.contact); err != nil {
			return err
		}

		fix.conv = models.Conversation{
			TenantID:  tenant.ID,
			UUID:      str.UUID7(),
			InboxID:   fix.inbox.ID,
			ContactID: fix.contact.ID,
			Status:    models.ConversationStatusOpen,
		}
		return model.Create(txCtx, &fix.conv)
	}); err != nil {
		t.Fatalf("seed actions fixture %s: %v", slug, err)
	}

	return fix
}

// recordedEvents returns every recorded event with the given wire name.
func recordedEvents(recorder *ws.RecordingBroadcaster, eventName string) []ws.RecordedEvent {
	var matched []ws.RecordedEvent
	for _, ev := range recorder.Events() {
		if ev.EventName == eventName {
			matched = append(matched, ev)
		}
	}

	return matched
}

// assertRecordedTimes asserts the recorder captured exactly want events with
// the given wire name and returns them.
func assertRecordedTimes(t *testing.T, recorder *ws.RecordingBroadcaster, eventName string, want int) []ws.RecordedEvent {
	t.Helper()

	matched := recordedEvents(recorder, eventName)
	if len(matched) != want {
		t.Fatalf("%s was recorded %d times, not %d; recorded events were: %+v", eventName, len(matched), want, recorder.Events())
	}

	return matched
}

// assertNothingRecorded asserts the broadcaster emitted no events at all.
func assertNothingRecorded(t *testing.T, recorder *ws.RecordingBroadcaster) {
	t.Helper()

	if got := len(recorder.Events()); got != 0 {
		t.Fatalf("broadcaster recorded %d events, want none: %+v", got, recorder.Events())
	}
}

func grantActionPrivileges(t *testing.T, ctx context.Context) {
	t.Helper()

	for _, stmt := range []string{
		"GRANT USAGE ON SCHEMA public TO krm_app",
		"GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO krm_app",
		"GRANT SELECT ON users, tenants, tenant_users, inboxes, contacts, agents TO krm_app",
		"GRANT SELECT, UPDATE ON conversations TO krm_app",
		"GRANT SELECT, INSERT ON messages TO krm_app",
		"SET LOCAL ROLE krm_app",
	} {
		if _, err := db.Exec(ctx, stmt); err != nil {
			t.Fatalf("execute (%s): %v", stmt, err)
		}
	}
}

func TestStatusInputRulesAndUpdateStatusHandlerAcceptValidAndRejectInvalid(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	// Validate StatusInput rules directly for accepted and rejected values.
	for _, accepted := range []string{
		models.ConversationStatusOpen,
		models.ConversationStatusResolved,
		models.ConversationStatusAbandoned,
	} {
		input := conversations.StatusInput{Status: accepted}
		errs, valErr := validation.Validate(ctx, &input)
		if valErr != nil || len(errs) > 0 {
			t.Fatalf("expected status %q to pass validation, got errs=%v err=%v", accepted, errs, valErr)
		}
	}

	for _, rejected := range []string{
		"",
		"   ",
		"closed",
		"pending",
		"OPEN",
		" open ",
	} {
		input := conversations.StatusInput{Status: rejected}
		errs, valErr := validation.Validate(ctx, &input)
		if valErr != nil {
			t.Fatalf("unexpected validation error for %q: %v", rejected, valErr)
		}
		if len(errs) == 0 {
			t.Fatalf("expected status %q to fail validation", rejected)
		}
	}

	fix := seedActionsFixture(t, client, "act-unit-status", "unit-status@example.test", true, true)
	grantActionPrivileges(t, ctx)

	dispatched := eventtest.New(client)
	recorder := useRecordingBroadcaster(t)

	authed := client.WithoutRedirects().
		ActingAs(&fix.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID})

	for _, invalid := range []map[string]any{
		{},
		{"status": ""},
		{"status": "closed"},
		{"status": "RESOLVED"},
	} {
		authed.PostJSON("/conversations/"+fix.conv.UUID+"/status", invalid).
			AssertStatus(http.StatusUnprocessableEntity)
	}
	dispatched.AssertNotDispatched[conversation.ConversationUpdated]()
	assertNothingRecorded(t, recorder)

	// Transition through all accepted statuses: open -> resolved -> abandoned -> open.
	for _, targetStatus := range []string{
		models.ConversationStatusResolved,
		models.ConversationStatusAbandoned,
		models.ConversationStatusOpen,
	} {
		res := authed.PostJSON("/conversations/"+fix.conv.UUID+"/status", map[string]any{
			"status": targetStatus,
		})
		res.AssertOK()

		var body map[string]any
		if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
			t.Fatalf("unmarshal status response: %v", err)
		}
		if body["status"] != targetStatus {
			t.Fatalf("response status = %v, want %q", body["status"], targetStatus)
		}
	}

	dispatched.AssertDispatchedTimes[conversation.ConversationUpdated](3)
	assertRecordedTimes(t, recorder, ws.EventConversationUpdated, 3)
}

func TestSimulateInboundEnvironmentGating(t *testing.T) {
	// Even if a route mounts SimulateInbound directly, non-local/non-testing
	// environments must reject the request with 404 and enqueue nothing.
	for _, envName := range []string{"production", "staging"} {
		t.Run("handler_blocks_"+envName, func(t *testing.T) {
			client := tests.New(t,
				laraveltest.Env(map[string]string{
					"APP_ENV": envName,
					"APP_URL": "http://example.com",
				}),
				laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
					origWeb := options.Routes.Web
					options.Routes.Web = func(route *routing.Router, cfg *config.Config) {
						if origWeb != nil {
							origWeb(route, cfg)
						}
						route.Middleware(middleware.TenantContextTx{}).
							Post("/direct-simulate-inbound/{uuid}", conversations.SimulateInbound)
					}
				}),
			)

			fix := seedActionsFixture(t, client, "act-unit-env-"+envName, "unit-env-"+envName+"@example.test", true, true)
			grantActionPrivileges(t, client.Context())
			queued := queuetest.New(client)

			authed := client.WithoutRedirects().
				ActingAs(&fix.user).
				WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID})

			// Production route table must not register the standard route either.
			authed.PostJSON("/conversations/"+fix.conv.UUID+"/simulate-inbound", map[string]any{
				"body": "Blocked by route table",
			}).AssertStatus(http.StatusNotFound)

			// Direct handler invocation must also abort with 404.
			authed.PostJSON("/direct-simulate-inbound/"+fix.conv.UUID, map[string]any{
				"body": "Blocked by handler guard",
			}).AssertStatus(http.StatusNotFound)

			queued.AssertNothingPushed()
		})
	}

	for _, envName := range []string{"local", "testing"} {
		t.Run("allows_"+envName, func(t *testing.T) {
			client := tests.New(t, laraveltest.Env(map[string]string{
				"APP_ENV": envName,
				"APP_URL": "http://example.com",
			}))

			fix := seedActionsFixture(t, client, "act-unit-allow-"+envName, "unit-allow-"+envName+"@example.test", true, true)
			grantActionPrivileges(t, client.Context())
			queued := queuetest.New(client)
			dispatched := eventtest.New(client)
			recorder := useRecordingBroadcaster(t)

			res := client.WithoutRedirects().
				ActingAs(&fix.user).
				WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
				PostJSON("/conversations/"+fix.conv.UUID+"/simulate-inbound", map[string]any{
					"body": "Allowed in " + envName,
				})
			res.AssertStatus(http.StatusAccepted)

			queued.AssertNothingPushed()
			dispatched.AssertDispatchedTimes[conversation.MessageReceived](1)
			assertRecordedTimes(t, recorder, ws.EventMessageReceived, 1)

			var msgs []models.Message
			if err := (services.TenantContext{}).WithTenantTx(client.Context(), fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
				var qErr error
				msgs, qErr = model.Query[models.Message]().
					WhereEq("tenant_id", fix.tenant.ID).
					WhereEq("conversation_id", fix.conv.ID).
					OrderBy("id").
					Get(txCtx)
				return qErr
			}); err != nil {
				t.Fatalf("load simulated message: %v", err)
			}
			if len(msgs) != 1 || msgs[0].Body != "Allowed in "+envName {
				t.Fatalf("expected 1 persisted message with body %q, got %+v", "Allowed in "+envName, msgs)
			}
		})
	}
}

func TestTypingSuppressesEventsWithoutActiveHumanAgent(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	fixNoAgent := seedActionsFixture(t, client, "act-unit-no-agent", "unit-no-agent@example.test", false, false)
	fixInactive := seedActionsFixture(t, client, "act-unit-inactive", "unit-inactive@example.test", true, false)
	fixActive := seedActionsFixture(t, client, "act-unit-active", "unit-active@example.test", true, true)

	// Give fixNoAgent's user an active human agent in fixActive's tenant only to confirm tenant scoping.
	if err := (services.TenantContext{}).WithTenantTx(ctx, fixActive.tenant.ID, fixNoAgent.user.ID, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
			VALUES (?, ?, 'agent', 'online', NOW(), NOW())
		`, fixActive.tenant.ID, fixNoAgent.user.ID); err != nil {
			return err
		}
		otherTenantAgent := models.Agent{
			TenantID:    fixActive.tenant.ID,
			UUID:        str.UUID7(),
			Kind:        models.AgentKindHuman,
			UserID:      &fixNoAgent.user.ID,
			DisplayName: "Other Tenant Human",
			IsActive:    true,
		}
		return model.Create(txCtx, &otherTenantAgent)
	}); err != nil {
		t.Fatalf("seed cross-tenant agent: %v", err)
	}

	// Seed an AI agent linked to a user inside the rolled-back test transaction to test kind != 'human'.
	aiHashed, err := hash.Make(ctx, "valid-password-123")
	if err != nil {
		t.Fatalf("hash ai user password: %v", err)
	}
	aiUserID, err := db.SelectOne[int64](ctx, `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES ('AI Agent User', 'unit-ai-user@example.test', ?, NOW(), NOW())
		RETURNING id
	`, aiHashed)
	if err != nil {
		t.Fatalf("insert ai user: %v", err)
	}
	aiUser := models.User{ID: aiUserID, Name: "AI Agent User", Email: "unit-ai-user@example.test"}

	if _, err := db.Exec(ctx, "ALTER TABLE agents DROP CONSTRAINT agents_kind_user_check"); err != nil {
		t.Fatalf("drop agents_kind_user_check: %v", err)
	}
	if err := (services.TenantContext{}).WithTenantTx(ctx, fixActive.tenant.ID, aiUser.ID, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
			VALUES (?, ?, 'agent', 'online', NOW(), NOW())
		`, fixActive.tenant.ID, aiUser.ID); err != nil {
			return err
		}
		aiAgent := models.Agent{
			TenantID:    fixActive.tenant.ID,
			UUID:        str.UUID7(),
			Kind:        models.AgentKindAI,
			UserID:      &aiUser.ID,
			DisplayName: "AI Profile",
			IsActive:    true,
		}
		return model.Create(txCtx, &aiAgent)
	}); err != nil {
		t.Fatalf("seed ai agent: %v", err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE agents ADD CONSTRAINT agents_kind_user_check CHECK ((kind = 'human' AND user_id IS NOT NULL) OR (kind = 'ai' AND user_id IS NULL)) NOT VALID"); err != nil {
		t.Fatalf("restore agents_kind_user_check: %v", err)
	}

	grantActionPrivileges(t, ctx)

	recorder := useRecordingBroadcaster(t)

	for _, tc := range []struct {
		name     string
		user     models.User
		tenantID int64
		convUUID string
	}{
		{name: "missing agent in active tenant", user: fixNoAgent.user, tenantID: fixNoAgent.tenant.ID, convUUID: fixNoAgent.conv.UUID},
		{name: "inactive human agent", user: fixInactive.user, tenantID: fixInactive.tenant.ID, convUUID: fixInactive.conv.UUID},
		{name: "ai agent linked to user", user: aiUser, tenantID: fixActive.tenant.ID, convUUID: fixActive.conv.UUID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client.WithoutRedirects().
				ActingAs(&tc.user).
				WithSession(map[string]any{middleware.ActiveTenantSessionKey: tc.tenantID}).
				PostJSON("/conversations/"+tc.convUUID+"/typing", map[string]any{"is_typing": true}).
				AssertStatus(http.StatusForbidden)
		})
	}
	assertNothingRecorded(t, recorder)

	// Active human agent broadcasts ephemeral ws.Typing event.
	now := time.Date(2026, 12, 24, 2, 0, 0, 0, time.UTC)
	client.TravelTo(now)

	client.WithoutRedirects().
		ActingAs(&fixActive.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fixActive.tenant.ID}).
		WithHeader("X-Socket-ID", "123.456").
		PostJSON("/conversations/"+fixActive.conv.UUID+"/typing", map[string]any{"is_typing": true}).
		AssertStatus(http.StatusNoContent)

	typingEvents := assertRecordedTimes(t, recorder, ws.EventTyping, 1)
	typingPayload := typingEvents[0].Payload

	// The typing indicator is an ephemeral, immediately published event on the
	// single private conversation channel.
	wantChannels := []string{"private-tenant." + fixActive.tenant.UUID + ".conversation." + fixActive.conv.UUID}
	if !reflect.DeepEqual(typingEvents[0].Channels, wantChannels) {
		t.Fatalf("typing channels = %v, want %v", typingEvents[0].Channels, wantChannels)
	}
	if typingPayload["tenant_uuid"] != fixActive.tenant.UUID ||
		typingPayload["conversation_uuid"] != fixActive.conv.UUID ||
		typingPayload["agent_uuid"] != fixActive.humanAgent.UUID ||
		typingPayload["agent_kind"] != models.AgentKindHuman ||
		typingPayload["is_typing"] != true {
		t.Fatalf("unexpected typing payload: %v", typingPayload)
	}
	sentAt, sentAtErr := time.Parse(time.RFC3339Nano, typingPayload["sent_at"].(string))
	if sentAtErr != nil || !sentAt.Equal(now) {
		t.Fatalf("typing sent_at = %v, want %s", typingPayload["sent_at"], now.Format(time.RFC3339Nano))
	}
}

type failingAITurnQueueDriver struct {
	match string
	err   error
	count int
}

func (d *failingAITurnQueueDriver) Push(_ context.Context, _ string, payload []byte, _ time.Duration) error {
	if strings.Contains(string(payload), d.match) {
		d.count++
		return d.err
	}
	return nil
}

func (d *failingAITurnQueueDriver) Reserve(context.Context, []string) (queue.Reserved, error) {
	return nil, nil
}

func (d *failingAITurnQueueDriver) Clear(context.Context, string) (int64, error) {
	return 0, nil
}

func seedSimulateInboundAIRuntime(
	t *testing.T,
	ctx context.Context,
	fix actionsFixture,
	coalesceOverrideMS int,
	assignOnInbox bool,
	assignOnConv bool,
) models.Agent {
	t.Helper()

	var aiAgent models.Agent
	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		provider := models.AIProvider{
			TenantID: fix.tenant.ID,
			Name:     "Simulate Provider",
			BaseURL:  "https://api.example.com/v1",
			IsActive: true,
		}
		if err := model.Create(txCtx, &provider); err != nil {
			return err
		}

		aiModel := models.AIModel{
			TenantID:     fix.tenant.ID,
			AIProviderID: provider.ID,
			Name:         "Simulate Model",
			ModelSlug:    "openai/gpt-4o-mini",
			IsActive:     true,
		}
		if err := model.Create(txCtx, &aiModel); err != nil {
			return err
		}

		profile := models.AIProfile{
			TenantID:         fix.tenant.ID,
			Name:             "Simulate Profile",
			PrimaryModelID:   aiModel.ID,
			CoalesceWindowMS: models.AIProfileDefaultCoalesceWindowMS,
			MediaPolicy:      models.AIProfileMediaPolicyHandoffHuman,
			IsActive:         true,
		}
		if err := model.Create(txCtx, &profile); err != nil {
			return err
		}

		aiAgent = models.Agent{
			TenantID:    fix.tenant.ID,
			UUID:        str.UUID7(),
			Kind:        models.AgentKindAI,
			DisplayName: "Simulate AI Agent",
			IsActive:    true,
		}
		if err := model.Create(txCtx, &aiAgent); err != nil {
			return err
		}

		cfg := models.AgentAIConfig{
			TenantID:    fix.tenant.ID,
			AgentID:     aiAgent.ID,
			AIProfileID: profile.ID,
			Overrides:   db.NewJSON(map[string]any{"coalesce_window_ms": coalesceOverrideMS}),
		}
		if err := model.Create(txCtx, &cfg); err != nil {
			return err
		}

		if assignOnInbox {
			if err := model.Update(txCtx, &fix.inbox, db.Values{
				"default_ai_agent_id": aiAgent.ID,
			}); err != nil {
				return err
			}
		}
		if assignOnConv {
			if err := model.Update(txCtx, &fix.conv, db.Values{
				"assigned_agent_id": aiAgent.ID,
			}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seed simulate inbound AI runtime: %v", err)
	}

	return aiAgent
}

func grantActionAIPrivileges(t *testing.T, ctx context.Context) {
	t.Helper()

	grantActionPrivileges(t, ctx)
	if _, err := db.Exec(ctx, "GRANT SELECT ON agent_ai_configs, ai_profiles, ai_models, ai_providers TO krm_app"); err != nil {
		t.Fatalf("grant AI select privileges to krm_app: %v", err)
	}
}

func TestSimulateInboundDispatchesAITurnAfterCommitAndPropagatesQueueErrors(t *testing.T) {
	t.Run("dispatches delayed ProcessAITurnJob after commit deduplicates and skips ineligible conversations", func(t *testing.T) {
		client := tests.New(t)
		ctx := client.Context()

		fix := seedActionsFixture(t, client, "act-sim-ai", "sim-ai@example.test", true, true)
		seedSimulateInboundAIRuntime(t, ctx, fix, 3200, true, false)
		grantActionAIPrivileges(t, ctx)

		queued := queuetest.New(client)
		dispatched := eventtest.New(client)
		recorder := useRecordingBroadcaster(t)

		frozenNow := time.Date(2026, 12, 26, 22, 0, 0, 0, time.UTC)
		client.TravelTo(frozenNow)

		authed := client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID})

		extID := "sim-ext-1"
		res := authed.PostJSON("/conversations/"+fix.conv.UUID+"/simulate-inbound", map[string]any{
			"body":                "Customer asks about order status",
			"external_message_id": extID,
		})
		res.AssertStatus(http.StatusAccepted)

		var payload map[string]any
		if err := json.Unmarshal([]byte(res.Body), &payload); err != nil {
			t.Fatalf("unmarshal simulate-inbound response: %v", err)
		}
		if len(payload) != 2 || payload["queued"] != true || payload["conversation_uuid"] != fix.conv.UUID {
			t.Fatalf("unexpected simulate-inbound response contract: %#v", payload)
		}

		var createdMsg models.Message
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			var qErr error
			createdMsg, qErr = model.Query[models.Message]().
				WhereEq("tenant_id", fix.tenant.ID).
				WhereEq("external_message_id", extID).
				First(txCtx)
			return qErr
		}); err != nil {
			t.Fatalf("load simulated message: %v", err)
		}

		dispatched.AssertDispatchedTimes[conversation.MessageReceived](1)
		assertRecordedTimes(t, recorder, ws.EventMessageReceived, 1)
		queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)
		queued.AssertPushed(func(job queuetest.Job[jobs.ProcessAITurnJob]) bool {
			return job.Delay == 3200*time.Millisecond &&
				job.Job.TenantID == fix.tenant.ID &&
				job.Job.TenantUUID == fix.tenant.UUID &&
				job.Job.ConversationID == fix.conv.ID &&
				job.Job.ConversationUUID == fix.conv.UUID &&
				job.Job.TriggerMessageID == createdMsg.ID &&
				job.Job.EnqueuedAt.Equal(frozenNow)
		})

		// Duplicate external_message_id must not create another message or enqueue another AI turn.
		authed.PostJSON("/conversations/"+fix.conv.UUID+"/simulate-inbound", map[string]any{
			"body":                "Duplicate delivery",
			"external_message_id": extID,
		}).AssertStatus(http.StatusAccepted)
		dispatched.AssertDispatchedTimes[conversation.MessageReceived](1)
		queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)

		// Paused AI conversation persists the simulated message without enqueueing an AI turn.
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conv, db.Values{"ai_paused": true})
		}); err != nil {
			t.Fatalf("pause conversation AI: %v", err)
		}
		authed.PostJSON("/conversations/"+fix.conv.UUID+"/simulate-inbound", map[string]any{
			"body": "Paused message",
		}).AssertStatus(http.StatusAccepted)
		dispatched.AssertDispatchedTimes[conversation.MessageReceived](2)
		queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)

		// Human-assigned conversation persists the simulated message without enqueueing an AI turn.
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conv, db.Values{
				"ai_paused":         false,
				"assigned_agent_id": fix.humanAgent.ID,
			})
		}); err != nil {
			t.Fatalf("assign human agent: %v", err)
		}
		authed.PostJSON("/conversations/"+fix.conv.UUID+"/simulate-inbound", map[string]any{
			"body": "Human handled message",
		}).AssertStatus(http.StatusAccepted)
		dispatched.AssertDispatchedTimes[conversation.MessageReceived](3)
		queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)
	})

	t.Run("propagates ProcessAITurnJob queue dispatch errors after commit", func(t *testing.T) {
		sentinelErr := errors.New("simulated redis unavailable")
		driver := &failingAITurnQueueDriver{
			match: "ProcessAITurnJob",
			err:   sentinelErr,
		}

		client := tests.New(t,
			laraveltest.OptionFunc(func(_ testing.TB, opts *laravel.Options) {
				opts.QueueConnections = map[string]queue.Connection{
					"failing-sim-queue": {Driver: driver, Queue: "default"},
				}
			}),
			laraveltest.Queue("failing-sim-queue"),
		)
		ctx := client.Context()

		fix := seedActionsFixture(t, client, "act-sim-ai-fail", "sim-ai-fail@example.test", true, true)
		seedSimulateInboundAIRuntime(t, ctx, fix, 1500, false, true)
		grantActionAIPrivileges(t, ctx)

		res := client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
			PostJSON("/conversations/"+fix.conv.UUID+"/simulate-inbound", map[string]any{
				"body": "Should commit message then propagate 500",
			})
		res.AssertStatus(http.StatusInternalServerError)

		if driver.count != 1 {
			t.Fatalf("failing queue driver ProcessAITurnJob attempts = %d, want 1", driver.count)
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

func TestSimulateInboundRejectsSoftDeletedInboxAndRollsBackOnDatabaseError(t *testing.T) {
	t.Run("soft-deleted inbox returns 422 and enqueues no ProcessAITurnJob", func(t *testing.T) {
		client := tests.New(t)
		ctx := client.Context()

		fix := seedActionsFixture(t, client, "act-sim-del-inbox", "sim-del-inbox@example.test", true, true)
		seedSimulateInboundAIRuntime(t, ctx, fix, 2000, true, false)
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.inbox, db.Values{"deleted_at": time.Now()})
		}); err != nil {
			t.Fatalf("soft-delete inbox: %v", err)
		}
		grantActionAIPrivileges(t, ctx)

		queued := queuetest.New(client)
		dispatched := eventtest.New(client)
		recorder := useRecordingBroadcaster(t)

		res := client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
			PostJSON("/conversations/"+fix.conv.UUID+"/simulate-inbound", map[string]any{
				"body": "Inbound to deleted inbox",
			})
		res.AssertStatus(http.StatusUnprocessableEntity)

		queued.AssertNothingPushed()
		dispatched.AssertNotDispatched[conversation.MessageReceived]()
		assertNothingRecorded(t, recorder)

		var msgCount int
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			var qErr error
			msgCount, qErr = model.Query[models.Message]().
				WhereEq("tenant_id", fix.tenant.ID).
				WhereEq("conversation_id", fix.conv.ID).
				Count(txCtx)
			return qErr
		}); err != nil {
			t.Fatalf("count messages: %v", err)
		}
		if msgCount != 0 {
			t.Fatalf("persisted messages = %d, want 0", msgCount)
		}
	})

	t.Run("database error inside WithTenantTx rolls back message write and enqueues no ProcessAITurnJob", func(t *testing.T) {
		client := tests.New(t)
		ctx := client.Context()

		fix := seedActionsFixture(t, client, "act-sim-tx-rollback", "sim-tx-rollback@example.test", true, true)
		seedSimulateInboundAIRuntime(t, ctx, fix, 2000, true, false)
		grantActionAIPrivileges(t, ctx)

		// Revoke SELECT on agent_ai_configs so insertSimulatedInboundMessage and
		// updateSimulatedConversationOnInbound succeed, then ResolveEligibleAITurnConfig
		// fails inside WithTenantTx before commit.
		if _, err := db.Exec(ctx, "RESET ROLE"); err != nil {
			t.Fatalf("RESET ROLE: %v", err)
		}
		if _, err := db.Exec(ctx, "REVOKE SELECT ON agent_ai_configs FROM krm_app"); err != nil {
			t.Fatalf("REVOKE SELECT ON agent_ai_configs: %v", err)
		}
		if _, err := db.Exec(ctx, "SET LOCAL ROLE krm_app"); err != nil {
			t.Fatalf("SET LOCAL ROLE krm_app: %v", err)
		}

		queued := queuetest.New(client)
		dispatched := eventtest.New(client)
		recorder := useRecordingBroadcaster(t)

		res := client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
			PostJSON("/conversations/"+fix.conv.UUID+"/simulate-inbound", map[string]any{
				"body": "Should roll back before commit",
			})
		res.AssertStatus(http.StatusInternalServerError)

		queued.AssertNothingPushed()
		dispatched.AssertNotDispatched[conversation.MessageReceived]()
		assertNothingRecorded(t, recorder)

		var (
			msgCount    int
			updatedConv models.Conversation
		)
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			var qErr error
			msgCount, qErr = model.Query[models.Message]().
				WhereEq("tenant_id", fix.tenant.ID).
				WhereEq("conversation_id", fix.conv.ID).
				Count(txCtx)
			if qErr != nil {
				return qErr
			}
			updatedConv, qErr = model.Query[models.Conversation]().
				WhereEq("tenant_id", fix.tenant.ID).
				WhereEq("id", fix.conv.ID).
				First(txCtx)
			return qErr
		}); err != nil {
			t.Fatalf("inspect rolled-back state: %v", err)
		}
		if msgCount != 0 {
			t.Fatalf("committed messages = %d, want 0", msgCount)
		}
		if updatedConv.LastMessageAt != nil {
			t.Fatalf("expected conversation last_message_at to remain nil after rollback, got %v", *updatedConv.LastMessageAt)
		}
		if updatedConv.UnreadCount != 0 {
			t.Fatalf("expected conversation unread_count to remain 0 after rollback, got %d", updatedConv.UnreadCount)
		}
	})
}

func TestSimulateInboundTracksUnreadCountAtomicallyAndDeduplicates(t *testing.T) {
	for _, channel := range []string{models.InboxChannelWhatsApp, models.InboxChannelEmail} {
		t.Run(channel, func(t *testing.T) {
			client := tests.New(t)
			ctx := client.Context()

			fix := seedActionsFixture(t, client, "act-sim-unread-"+channel, "sim-unread-"+channel+"@example.test", true, true)
			if channel != models.InboxChannelWhatsApp {
				if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
					if err := model.Update(txCtx, &fix.inbox, db.Values{
						"channel":          channel,
						"encrypted_config": "",
					}); err != nil {
						return err
					}
					return model.Update(txCtx, &fix.conv, db.Values{
						"interaction_type": models.ConversationInteractionTypeEmail,
					})
				}); err != nil {
					t.Fatalf("switch fixture to %s: %v", channel, err)
				}
			}
			grantActionPrivileges(t, ctx)

			dispatched := eventtest.New(client)
			recorder := useRecordingBroadcaster(t)

			authed := client.WithoutRedirects().
				ActingAs(&fix.user).
				WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID})

			ext1 := "sim-unread-1-" + channel
			authed.PostJSON("/conversations/"+fix.conv.UUID+"/simulate-inbound", map[string]any{
				"body":                "First",
				"external_message_id": ext1,
			}).AssertStatus(http.StatusAccepted)

			if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
				return model.Update(txCtx, &fix.conv, db.Values{"unread_count": 2})
			}); err != nil {
				t.Fatalf("seed unread_count=2: %v", err)
			}

			ext2 := "sim-unread-2-" + channel
			authed.PostJSON("/conversations/"+fix.conv.UUID+"/simulate-inbound", map[string]any{
				"body":                "Second",
				"external_message_id": ext2,
			}).AssertStatus(http.StatusAccepted)

			// Duplicate external_message_id must not increment unread_count again.
			authed.PostJSON("/conversations/"+fix.conv.UUID+"/simulate-inbound", map[string]any{
				"body":                "Second duplicate",
				"external_message_id": ext2,
			}).AssertStatus(http.StatusAccepted)

			var reloaded models.Conversation
			if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
				var err error
				reloaded, err = model.Query[models.Conversation]().WhereEq("id", fix.conv.ID).First(txCtx)
				return err
			}); err != nil {
				t.Fatalf("reload conversation: %v", err)
			}
			if reloaded.UnreadCount != 3 {
				t.Fatalf("unread_count = %d, want 3", reloaded.UnreadCount)
			}

			dispatched.AssertDispatchedTimes[conversation.MessageReceived](2)
			dispatched.AssertDispatched(func(ev conversation.MessageReceived) bool {
				return ev.ExternalMessageID != nil && *ev.ExternalMessageID == ext1 && ev.UnreadCount == 1
			})
			dispatched.AssertDispatched(func(ev conversation.MessageReceived) bool {
				return ev.ExternalMessageID != nil && *ev.ExternalMessageID == ext2 && ev.UnreadCount == 3
			})

			recordedMsgs := assertRecordedTimes(t, recorder, ws.EventMessageReceived, 2)
			if got, ok := recordedMsgs[1].Payload["unread_count"].(float64); !ok || int(got) != 3 {
				t.Fatalf("recorded message.received[1] unread_count = %v, want 3", recordedMsgs[1].Payload["unread_count"])
			}
		})
	}
}

func TestSimulateInboundReopenBounceDecisionMatrix(t *testing.T) {
	wantBounceFields := []string{"status", "ai_paused", "ai_paused_at", "ai_pause_reason", "assigned_agent_id"}

	assertBounceUpdatedFields := func(t *testing.T, got []string) {
		t.Helper()
		if len(got) != len(wantBounceFields) {
			t.Fatalf("updated_fields = %v, want %v", got, wantBounceFields)
		}
		for i := range wantBounceFields {
			if got[i] != wantBounceFields[i] {
				t.Fatalf("updated_fields[%d] = %q, want %q (all=%v)", i, got[i], wantBounceFields[i], got)
			}
		}
	}

	for _, tc := range []struct {
		name            string
		channel         string
		initialStatus   string
		initialPaused   bool
		initialHuman    bool
		defaultAIActive bool
		expectBounce    bool
		expectAITurn    bool
		expectAssigned  bool
	}{
		{
			name:            "abandoned_unpaused_bounces_human_to_bot",
			channel:         models.InboxChannelWhatsApp,
			initialStatus:   models.ConversationStatusAbandoned,
			initialPaused:   false,
			initialHuman:    true,
			defaultAIActive: true,
			expectBounce:    true,
			expectAITurn:    true,
			expectAssigned:  true,
		},
		{
			name:            "abandoned_paused_bounces_and_clears_stale_pause",
			channel:         models.InboxChannelWhatsApp,
			initialStatus:   models.ConversationStatusAbandoned,
			initialPaused:   true,
			initialHuman:    true,
			defaultAIActive: true,
			expectBounce:    true,
			expectAITurn:    true,
			expectAssigned:  true,
		},
		{
			name:            "resolved_paused_bounces_and_clears_stale_pause",
			channel:         models.InboxChannelWhatsApp,
			initialStatus:   models.ConversationStatusResolved,
			initialPaused:   true,
			initialHuman:    true,
			defaultAIActive: true,
			expectBounce:    true,
			expectAITurn:    true,
			expectAssigned:  true,
		},
		{
			name:            "resolved_non_whatsapp_reopens_and_bounces",
			channel:         models.InboxChannelEmail,
			initialStatus:   models.ConversationStatusResolved,
			initialPaused:   true,
			initialHuman:    true,
			defaultAIActive: true,
			expectBounce:    true,
			expectAITurn:    true,
			expectAssigned:  true,
		},
		{
			name:            "abandoned_non_whatsapp_reopens_and_bounces",
			channel:         models.InboxChannelLivechat,
			initialStatus:   models.ConversationStatusAbandoned,
			initialPaused:   false,
			initialHuman:    false,
			defaultAIActive: true,
			expectBounce:    true,
			expectAITurn:    true,
			expectAssigned:  false,
		},
		{
			name:            "open_paused_protected_no_bounce",
			channel:         models.InboxChannelWhatsApp,
			initialStatus:   models.ConversationStatusOpen,
			initialPaused:   true,
			initialHuman:    true,
			defaultAIActive: true,
			expectBounce:    false,
			expectAITurn:    false,
			expectAssigned:  false,
		},
		{
			name:            "open_unpaused_human_protected_no_bounce",
			channel:         models.InboxChannelWhatsApp,
			initialStatus:   models.ConversationStatusOpen,
			initialPaused:   false,
			initialHuman:    true,
			defaultAIActive: true,
			expectBounce:    false,
			expectAITurn:    false,
			expectAssigned:  false,
		},
		{
			name:            "open_unpaused_ai_retains_normal_ai_flow",
			channel:         models.InboxChannelWhatsApp,
			initialStatus:   models.ConversationStatusOpen,
			initialPaused:   false,
			initialHuman:    false,
			defaultAIActive: true,
			expectBounce:    false,
			expectAITurn:    true,
			expectAssigned:  false,
		},
		{
			name:            "resolved_inactive_default_ai_clears_human_without_ai_turn",
			channel:         models.InboxChannelWhatsApp,
			initialStatus:   models.ConversationStatusResolved,
			initialPaused:   true,
			initialHuman:    true,
			defaultAIActive: false,
			expectBounce:    true,
			expectAITurn:    false,
			expectAssigned:  true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := tests.New(t)
			ctx := client.Context()

			fix := seedActionsFixture(t, client, "act-b3-"+tc.name, "b3-"+tc.name+"@example.test", true, true)
			aiAgent := seedSimulateInboundAIRuntime(t, ctx, fix, 2500, true, false)

			now := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)
			pausedAt := now.Add(-1 * time.Hour)
			pauseReason := "human_takeover"
			client.TravelTo(now)

			if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
				if tc.channel != models.InboxChannelWhatsApp {
					if err := model.Update(txCtx, &fix.inbox, db.Values{
						"channel":          tc.channel,
						"encrypted_config": "",
					}); err != nil {
						return err
					}
				}
				if !tc.defaultAIActive {
					if err := model.Update(txCtx, &aiAgent, db.Values{"is_active": false}); err != nil {
						return err
					}
				}
				updates := db.Values{
					"status":       tc.initialStatus,
					"unread_count": 1,
					"ai_paused":    tc.initialPaused,
				}
				if tc.channel == models.InboxChannelEmail {
					updates["interaction_type"] = models.ConversationInteractionTypeEmail
				} else if tc.channel == models.InboxChannelLivechat {
					updates["interaction_type"] = models.ConversationInteractionTypeLivechat
				}
				if tc.initialPaused {
					updates["ai_paused_at"] = &pausedAt
					updates["ai_pause_reason"] = pauseReason
				}
				if tc.initialHuman {
					updates["assigned_agent_id"] = fix.humanAgent.ID
				} else {
					updates["assigned_agent_id"] = aiAgent.ID
				}
				return model.Update(txCtx, &fix.conv, updates)
			}); err != nil {
				t.Fatalf("configure conversation: %v", err)
			}
			grantActionAIPrivileges(t, ctx)

			queued := queuetest.New(client)
			dispatched := eventtest.New(client)
			recorder := useRecordingBroadcaster(t)

			client.WithoutRedirects().
				ActingAs(&fix.user).
				WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
				PostJSON("/conversations/"+fix.conv.UUID+"/simulate-inbound", map[string]any{
					"body": "Customer message",
				}).
				AssertStatus(http.StatusAccepted)

			var (
				reloaded models.Conversation
				notes    []models.Message
			)
			if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
				var err error
				reloaded, err = model.Query[models.Conversation]().WhereEq("id", fix.conv.ID).First(txCtx)
				if err != nil {
					return err
				}
				notes, err = model.Query[models.Message]().
					WhereEq("conversation_id", fix.conv.ID).
					WhereEq("direction", models.MessageDirectionInternalNote).
					Get(txCtx)
				return err
			}); err != nil {
				t.Fatalf("inspect result: %v", err)
			}

			if reloaded.UnreadCount != 2 {
				t.Fatalf("unread_count = %d, want 2", reloaded.UnreadCount)
			}
			dispatched.AssertDispatchedTimes[conversation.MessageReceived](1)
			dispatched.AssertDispatched(func(ev conversation.MessageReceived) bool {
				return ev.UnreadCount == 2
			})
			assertRecordedTimes(t, recorder, ws.EventMessageReceived, 1)

			if tc.expectBounce {
				if reloaded.Status != models.ConversationStatusOpen {
					t.Fatalf("status = %q, want open", reloaded.Status)
				}
				if reloaded.AIPaused || reloaded.AIPausedAt != nil || reloaded.AIPauseReason != nil {
					t.Fatalf("expected ai_paused cleared, got paused=%t at=%v reason=%v", reloaded.AIPaused, reloaded.AIPausedAt, reloaded.AIPauseReason)
				}
				if tc.defaultAIActive {
					if reloaded.AssignedAgentID == nil || *reloaded.AssignedAgentID != aiAgent.ID {
						t.Fatalf("assigned_agent_id = %v, want %d", reloaded.AssignedAgentID, aiAgent.ID)
					}
				} else if reloaded.AssignedAgentID != nil {
					t.Fatalf("assigned_agent_id = %v, want nil", reloaded.AssignedAgentID)
				}
				if len(notes) != 1 || notes[0].SenderType != models.MessageSenderTypeSystem || notes[0].SenderAgentID != nil {
					t.Fatalf("expected 1 system internal_note, got %+v", notes)
				}
				assertSimulatedReopenBounceNoteMetadata(t, notes[0], tc.initialStatus)

				dispatched.AssertDispatchedTimes[conversation.MessageSent](1)
				dispatched.AssertDispatchedTimes[conversation.ConversationUpdated](1)
				dispatched.AssertDispatched(func(ev conversation.ConversationUpdated) bool {
					assertBounceUpdatedFields(t, ev.UpdatedFields)
					wantAgentUUID := ""
					wantAgentKind := ""
					if tc.defaultAIActive {
						wantAgentUUID = aiAgent.UUID
						wantAgentKind = models.AgentKindAI
					}
					return ev.ConversationUUID == fix.conv.UUID &&
						ev.Status == models.ConversationStatusOpen &&
						ev.PreviousStatus == tc.initialStatus &&
						ev.UnreadCount == 2 &&
						ev.AgentUUID == wantAgentUUID &&
						ev.AgentKind == wantAgentKind
				})

				assertRecordedTimes(t, recorder, ws.EventInternalNoteCreated, 1)
				recordedUpdated := assertRecordedTimes(t, recorder, ws.EventConversationUpdated, 1)
				if got, ok := recordedUpdated[0].Payload["unread_count"].(float64); !ok || int(got) != 2 {
					t.Fatalf("recorded conversation.updated unread_count = %v, want 2", recordedUpdated[0].Payload["unread_count"])
				}
				if tc.expectAssigned {
					dispatched.AssertDispatchedTimes[conversation.ConversationAssigned](1)
					assertRecordedTimes(t, recorder, ws.EventConversationAssigned, 1)
				} else {
					dispatched.AssertDispatchedTimes[conversation.ConversationAssigned](0)
					assertRecordedTimes(t, recorder, ws.EventConversationAssigned, 0)
				}
			} else {
				if reloaded.Status != models.ConversationStatusOpen {
					t.Fatalf("status = %q, want open", reloaded.Status)
				}
				if reloaded.AIPaused != tc.initialPaused {
					t.Fatalf("ai_paused = %t, want %t", reloaded.AIPaused, tc.initialPaused)
				}
				if tc.initialHuman && (reloaded.AssignedAgentID == nil || *reloaded.AssignedAgentID != fix.humanAgent.ID) {
					t.Fatalf("human assignment changed unexpectedly: %v", reloaded.AssignedAgentID)
				}
				if len(notes) != 0 {
					t.Fatalf("expected no system internal_note, got %+v", notes)
				}
				dispatched.AssertDispatchedTimes[conversation.ConversationUpdated](0)
				dispatched.AssertDispatchedTimes[conversation.ConversationAssigned](0)
				dispatched.AssertDispatchedTimes[conversation.MessageSent](0)
				assertRecordedTimes(t, recorder, ws.EventConversationUpdated, 0)
				assertRecordedTimes(t, recorder, ws.EventInternalNoteCreated, 0)
				assertRecordedTimes(t, recorder, ws.EventConversationAssigned, 0)
			}

			if tc.expectAITurn {
				queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)
			} else {
				queued.AssertPushedTimes[jobs.ProcessAITurnJob](0)
			}
		})
	}
}

func assertSimulatedReopenBounceNoteMetadata(t *testing.T, note models.Message, wantPreviousStatus string) {
	t.Helper()

	const wantBody = "Conversation reopened by inbound message and returned to AI automation."
	if note.Body != wantBody {
		t.Fatalf("reopen note.Body = %q, want %q", note.Body, wantBody)
	}

	meta := note.ChannelMetadata.V
	if meta["automation_event"] != "reopen_bounce" {
		t.Fatalf("automation_event = %v, want %q", meta["automation_event"], "reopen_bounce")
	}
	if meta["previous_status"] != wantPreviousStatus {
		t.Fatalf("previous_status = %v, want %q", meta["previous_status"], wantPreviousStatus)
	}
	if meta["system_event"] != models.SystemEventReopenHumanToBot {
		t.Fatalf("raw system_event = %v, want %q", meta["system_event"], models.SystemEventReopenHumanToBot)
	}
	if _, exists := meta["system_params"]; exists {
		t.Fatalf("unexpected system_params in reopen bounce note metadata: %v", meta["system_params"])
	}

	gotEvent, gotParams := models.ExtractSystemEvent(meta)
	if gotEvent == nil || *gotEvent != models.SystemEventReopenHumanToBot {
		t.Fatalf("ExtractSystemEvent code = %v, want %q", gotEvent, models.SystemEventReopenHumanToBot)
	}
	if len(gotParams) != 0 {
		t.Fatalf("ExtractSystemEvent params = %v, want empty map", gotParams)
	}
}
