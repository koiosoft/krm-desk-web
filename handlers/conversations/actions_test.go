package conversations_test

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"strconv"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/broadcasttest"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/hash"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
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
	broadcasts := broadcasttest.New(client)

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
	broadcasts.AssertNothingBroadcasted()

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
	broadcasts.AssertBroadcastedTimes[ws.ConversationUpdated](3)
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

			res := client.WithoutRedirects().
				ActingAs(&fix.user).
				WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
				PostJSON("/conversations/"+fix.conv.UUID+"/simulate-inbound", map[string]any{
					"body": "Allowed in " + envName,
				})
			res.AssertStatus(http.StatusAccepted)

			queued.AssertPushedTimes[jobs.ProcessIncomingMessageJob](1)
			queued.AssertPushed(func(job queuetest.Job[jobs.ProcessIncomingMessageJob]) bool {
				return job.Job.TenantID == fix.tenant.ID &&
					job.Job.ConversationID == fix.conv.ID &&
					job.Job.Body == "Allowed in "+envName
			})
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

	broadcasts := broadcasttest.New(client)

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
	broadcasts.AssertNothingBroadcasted()

	// Active human agent broadcasts ephemeral ws.Typing event.
	now := time.Date(2026, 12, 24, 2, 0, 0, 0, time.UTC)
	client.TravelTo(now)

	client.WithoutRedirects().
		ActingAs(&fixActive.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fixActive.tenant.ID}).
		WithHeader("X-Socket-ID", "123.456").
		PostJSON("/conversations/"+fixActive.conv.UUID+"/typing", map[string]any{"is_typing": true}).
		AssertStatus(http.StatusNoContent)

	broadcasts.AssertBroadcastedTimes[ws.Typing](1)
	broadcasts.AssertBroadcasted(func(ev ws.Typing, b broadcasttest.Broadcast) bool {
		return !b.Queued &&
			b.Socket == "123.456" &&
			b.Name == ws.EventTyping &&
			ev.TenantUUID == fixActive.tenant.UUID &&
			ev.ConversationUUID == fixActive.conv.UUID &&
			ev.AgentUUID == fixActive.humanAgent.UUID &&
			ev.AgentKind == models.AgentKindHuman &&
			ev.IsTyping &&
			ev.SentAt.Equal(now)
	})
}
