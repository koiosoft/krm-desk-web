package feature_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/broadcasttest"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/queuetest"
	"go.laravel.com/str"
	"go.laravel.com/webtest"

	appconfig "app/config"
	"app/conversation"
	"app/inbox"
	"app/jobs"
	"app/middleware"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

type aiIngestionCapturedPush struct {
	queueName   string
	payload     string
	delay       time.Duration
	inTx        bool
	committedOK bool
}

type aiIngestionSpyQueueDriver struct {
	mu          sync.Mutex
	pushes      []aiIngestionCapturedPush
	onPush      func(ctx context.Context, queueName string, payload []byte, delay time.Duration) (bool, error)
	failOnMatch string
	failErr     error
}

func (d *aiIngestionSpyQueueDriver) Push(ctx context.Context, queueName string, payload []byte, delay time.Duration) error {
	payloadStr := string(payload)
	inTx := db.InTransaction(ctx)

	var (
		committedOK = true
		hookErr     error
	)
	if d.onPush != nil {
		committedOK, hookErr = d.onPush(ctx, queueName, payload, delay)
	}

	d.mu.Lock()
	d.pushes = append(d.pushes, aiIngestionCapturedPush{
		queueName:   queueName,
		payload:     payloadStr,
		delay:       delay,
		inTx:        inTx,
		committedOK: committedOK,
	})
	d.mu.Unlock()

	if hookErr != nil {
		return hookErr
	}
	if d.failErr != nil && (d.failOnMatch == "" || strings.Contains(payloadStr, d.failOnMatch)) {
		return d.failErr
	}
	return nil
}

func (d *aiIngestionSpyQueueDriver) Reserve(context.Context, []string) (queue.Reserved, error) {
	return nil, nil
}

func (d *aiIngestionSpyQueueDriver) Clear(context.Context, string) (int64, error) {
	return 0, nil
}

func (d *aiIngestionSpyQueueDriver) snapshot() []aiIngestionCapturedPush {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]aiIngestionCapturedPush, len(d.pushes))
	copy(out, d.pushes)
	return out
}

type aiIngestionFixture struct {
	tenantID      int64
	tenantUUID    string
	user          models.User
	aiAgent       models.Agent
	humanAgent    models.Agent
	provider      models.AIProvider
	primaryModel  models.AIModel
	profile       models.AIProfile
	agentAIConfig models.AgentAIConfig
	inbox         models.Inbox
	contact       models.Contact
	conversation  models.Conversation
}

type aiIngestionFixtureOpts struct {
	slug                string
	mediaIngestion      string
	mediaPolicy         string
	supportsVision      bool
	coalesceWindowMS    int
	coalesceOverrideMS  *int
	handoffMessage      *string
	mediaHandoffMessage *string
	providerBaseURL     string
	accessToken         string
	appSecret           string
	apiKey              string
	assignDefaultAgent  bool
	assignConvAgent     bool
}

func newAIIngestionTestClient(t *testing.T, extra ...laraveltest.Option) *laraveltest.Client {
	t.Helper()

	appKey := crypt.GenerateKey(crypt.AES256CBC)
	opts := append([]laraveltest.Option{
		laraveltest.Env(map[string]string{
			"APP_KEY":    appKey,
			"APP_CIPHER": "AES-256-CBC",
		}),
	}, extra...)

	return tests.New(t, opts...)
}

func seedAIIngestionFixture(t *testing.T, ctx context.Context, opts aiIngestionFixtureOpts) aiIngestionFixture {
	t.Helper()

	if opts.mediaIngestion == "" {
		opts.mediaIngestion = models.InboxMediaIngestionStore
	}
	if opts.mediaPolicy == "" {
		opts.mediaPolicy = models.AIProfileMediaPolicyHandoffHuman
	}
	if opts.coalesceWindowMS <= 0 {
		opts.coalesceWindowMS = models.AIProfileDefaultCoalesceWindowMS
	}
	if opts.providerBaseURL == "" {
		opts.providerBaseURL = "https://openrouter.example.test/api/v1"
	}
	if opts.accessToken == "" {
		opts.accessToken = "wa-secret-access-token-" + opts.slug
	}
	if opts.appSecret == "" {
		opts.appSecret = "wa-app-secret-" + opts.slug
	}
	if opts.apiKey == "" {
		opts.apiKey = "sk-or-secret-key-" + opts.slug
	}

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	tenantRow, err := db.SelectOne[struct {
		ID   int64  `db:"id"`
		UUID string `db:"uuid"`
	}](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id, uuid
	`, "AI Ingestion Tenant "+opts.slug, "ai-ing-"+opts.slug)
	if err != nil {
		t.Fatalf("insert tenant %s: %v", opts.slug, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	userID, err := db.SelectOne[int64](ctx, `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES (?, ?, 'hash', NOW(), NOW())
		RETURNING id
	`, "Operator "+opts.slug, fmt.Sprintf("ai-ing-%s@example.test", opts.slug))
	if err != nil {
		t.Fatalf("insert user %s: %v", opts.slug, err)
	}

	user, err := model.Query[models.User]().WhereEq("id", userID).First(ctx)
	if err != nil {
		t.Fatalf("load user %s: %v", opts.slug, err)
	}

	encAPIKey, err := crypt.EncryptString(ctx, opts.apiKey)
	if err != nil {
		t.Fatalf("encrypt api key: %v", err)
	}

	fix := aiIngestionFixture{
		tenantID:   tenantRow.ID,
		tenantUUID: tenantRow.UUID,
		user:       user,
	}

	if err := (services.TenantContext{}).WithTenantTx(ctx, tenantRow.ID, userID, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
			VALUES (?, ?, 'agent', 'online', NOW(), NOW())
		`, tenantRow.ID, userID); err != nil {
			return fmt.Errorf("create tenant_user: %w", err)
		}

		humanAgent := models.Agent{
			TenantID:    tenantRow.ID,
			UUID:        str.UUID7(),
			Kind:        models.AgentKindHuman,
			UserID:      &userID,
			DisplayName: "Human " + opts.slug,
			IsActive:    true,
		}
		if err := model.Create(txCtx, &humanAgent); err != nil {
			return fmt.Errorf("create human agent: %w", err)
		}
		fix.humanAgent = humanAgent

		aiAgent := models.Agent{
			TenantID:    tenantRow.ID,
			UUID:        str.UUID7(),
			Kind:        models.AgentKindAI,
			DisplayName: "Sofia " + opts.slug,
			IsActive:    true,
		}
		if err := model.Create(txCtx, &aiAgent); err != nil {
			return fmt.Errorf("create ai agent: %w", err)
		}
		fix.aiAgent = aiAgent

		provider := models.AIProvider{
			TenantID:        tenantRow.ID,
			Name:            "Provider " + opts.slug,
			Driver:          models.AIProviderDriverOpenAICompatible,
			BaseURL:         opts.providerBaseURL,
			EncryptedAPIKey: &encAPIKey,
			IsActive:        true,
		}
		if err := model.Create(txCtx, &provider); err != nil {
			return fmt.Errorf("create ai provider: %w", err)
		}
		fix.provider = provider

		aiModel := models.AIModel{
			TenantID:       tenantRow.ID,
			AIProviderID:   provider.ID,
			Name:           "Primary Model " + opts.slug,
			ModelSlug:      "openai/gpt-4o-mini",
			SupportsVision: opts.supportsVision,
			CreditTier:     models.AIModelCreditTier1x,
			IsActive:       true,
		}
		if err := model.Create(txCtx, &aiModel); err != nil {
			return fmt.Errorf("create ai model: %w", err)
		}
		fix.primaryModel = aiModel

		profile := models.AIProfile{
			TenantID:            tenantRow.ID,
			Name:                "Profile " + opts.slug,
			SystemPrompt:        "You are a helpful support agent.",
			PrimaryModelID:      aiModel.ID,
			CoalesceWindowMS:    opts.coalesceWindowMS,
			MediaPolicy:         opts.mediaPolicy,
			HandoffMessage:      opts.handoffMessage,
			MediaHandoffMessage: opts.mediaHandoffMessage,
			IsActive:            true,
		}
		if err := model.Create(txCtx, &profile); err != nil {
			return fmt.Errorf("create ai profile: %w", err)
		}
		fix.profile = profile

		overrides := map[string]any{}
		if opts.coalesceOverrideMS != nil {
			overrides["coalesce_window_ms"] = *opts.coalesceOverrideMS
		}
		cfg := models.AgentAIConfig{
			TenantID:    tenantRow.ID,
			AgentID:     aiAgent.ID,
			AIProfileID: profile.ID,
			Overrides:   db.NewJSON(overrides),
		}
		if err := model.Create(txCtx, &cfg); err != nil {
			return fmt.Errorf("create agent ai config: %w", err)
		}
		fix.agentAIConfig = cfg

		inb := models.Inbox{
			TenantID:       tenantRow.ID,
			UUID:           str.UUID7(),
			Name:           "WhatsApp " + opts.slug,
			Channel:        models.InboxChannelWhatsApp,
			MediaIngestion: opts.mediaIngestion,
			IsActive:       true,
		}
		if opts.assignDefaultAgent {
			inb.DefaultAIAgentID = &aiAgent.ID
		}
		if _, err := inbox.PrepareCreateWhatsApp(txCtx, &inb, inbox.WhatsAppConfig{
			PhoneNumberID: "100200300400",
			AccessToken:   opts.accessToken,
			VerifyToken:   "verify-" + opts.slug,
			WABAID:        "900800700600",
			APIVersion:    "v21.0",
			AppSecret:     opts.appSecret,
		}); err != nil {
			return fmt.Errorf("prepare whatsapp inbox: %w", err)
		}
		if err := model.Create(txCtx, &inb); err != nil {
			return fmt.Errorf("create inbox: %w", err)
		}
		fix.inbox = inb

		contactPhone := "+15551234567"
		contact := models.Contact{
			TenantID: tenantRow.ID,
			UUID:     str.UUID7(),
			Name:     "Contact " + opts.slug,
			Phone:    &contactPhone,
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return fmt.Errorf("create contact: %w", err)
		}
		fix.contact = contact

		conv := models.Conversation{
			TenantID:        tenantRow.ID,
			UUID:            str.UUID7(),
			InboxID:         inb.ID,
			ContactID:       contact.ID,
			Status:          models.ConversationStatusOpen,
			InteractionType: models.ConversationInteractionTypeDirectMessage,
			ChannelMetadata: db.NewJSON(map[string]any{}),
		}
		if opts.assignConvAgent {
			conv.AssignedAgentID = &aiAgent.ID
		}
		if err := model.Create(txCtx, &conv); err != nil {
			return fmt.Errorf("create conversation: %w", err)
		}
		fix.conversation = conv

		return nil
	}); err != nil {
		t.Fatalf("seed ai ingestion fixture %s: %v", opts.slug, err)
	}

	return fix
}

func grantAIIngestionSimulateInboundPrivileges(t *testing.T, ctx context.Context) {
	t.Helper()

	for _, stmt := range []string{
		"GRANT USAGE ON SCHEMA public TO krm_app",
		"GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO krm_app",
		"GRANT SELECT ON users, tenants, tenant_users, inboxes, contacts, agents, agent_ai_configs, ai_profiles, ai_models, ai_providers TO krm_app",
		"GRANT SELECT, UPDATE ON conversations TO krm_app",
		"GRANT SELECT, INSERT ON messages, attachments TO krm_app",
		"SET LOCAL ROLE krm_app",
	} {
		if _, err := db.Exec(ctx, stmt); err != nil {
			t.Fatalf("grant privilege (%s): %v", stmt, err)
		}
	}
}

func TestAIIngestionWhatsAppAndSimulateInboundPostCommitDispatchAndRollback(t *testing.T) {
	t.Run("ProcessIncomingMessageJob dispatches only after commit with visible message", func(t *testing.T) {
		overrideMS := 2750
		var spy *aiIngestionSpyQueueDriver
		var fix aiIngestionFixture

		const targetWAMID = "wamid.int003-post-commit-1"
		spy = &aiIngestionSpyQueueDriver{
			onPush: func(pushCtx context.Context, _ string, payload []byte, _ time.Duration) (bool, error) {
				if !strings.Contains(string(payload), "ProcessAITurnJob") {
					return true, nil
				}
				var msgCount int
				err := (services.TenantContext{}).WithTenantOnlyTx(pushCtx, fix.tenantID, func(txCtx context.Context) error {
					var qErr error
					msgCount, qErr = model.Query[models.Message]().
						WhereEq("tenant_id", fix.tenantID).
						WhereEq("external_message_id", targetWAMID).
						Count(txCtx)
					return qErr
				})
				if err != nil {
					return false, err
				}
				return msgCount == 1, nil
			},
		}

		client := newAIIngestionTestClient(t,
			laraveltest.OptionFunc(func(_ testing.TB, opts *laravel.Options) {
				opts.QueueConnections = map[string]queue.Connection{
					"spy-ai-ing": {Driver: spy, Queue: "default"},
				}
			}),
			laraveltest.Queue("spy-ai-ing"),
		)
		ctx := client.Context()
		fix = seedAIIngestionFixture(t, ctx, aiIngestionFixtureOpts{
			slug:               "int003-wa-commit",
			coalesceWindowMS:   4000,
			coalesceOverrideMS: &overrideMS,
			assignDefaultAgent: true,
		})

		frozenNow := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
		client.TravelTo(frozenNow)
		_ = broadcasttest.New(client)
		_ = eventtest.New(client)

		wamid := targetWAMID
		err := (jobs.ProcessIncomingMessageJob{
			TenantID:          fix.tenantID,
			TenantUUID:        fix.tenantUUID,
			InboxID:           fix.inbox.ID,
			ConversationID:    fix.conversation.ID,
			ExternalMessageID: &wamid,
			Body:              "Order status please",
		}).Handle(ctx)
		if err != nil {
			t.Fatalf("ProcessIncomingMessageJob.Handle: %v", err)
		}

		pushes := spy.snapshot()
		if len(pushes) != 1 {
			t.Fatalf("captured pushes = %d, want 1", len(pushes))
		}
		if pushes[0].inTx {
			t.Fatal("expected ProcessAITurnJob Push to occur outside any active transaction")
		}
		if !pushes[0].committedOK {
			t.Fatal("expected inbound message to be committed and visible before ProcessAITurnJob Push")
		}
		if pushes[0].delay != 2750*time.Millisecond {
			t.Fatalf("push delay = %v, want %v", pushes[0].delay, 2750*time.Millisecond)
		}
		if !strings.Contains(pushes[0].payload, fix.tenantUUID) || !strings.Contains(pushes[0].payload, fix.conversation.UUID) {
			t.Fatalf("expected payload to contain tenant_uuid %q and conversation_uuid %q: %s", fix.tenantUUID, fix.conversation.UUID, pushes[0].payload)
		}
	})

	t.Run("ProcessIncomingMessageJob fake queue verifies coalescing delay, tenant fields, and deduplication", func(t *testing.T) {
		overrideMS := 2750
		client := newAIIngestionTestClient(t)
		ctx := client.Context()
		fix := seedAIIngestionFixture(t, ctx, aiIngestionFixtureOpts{
			slug:               "int003-wa-qt",
			coalesceWindowMS:   4000,
			coalesceOverrideMS: &overrideMS,
			assignDefaultAgent: true,
		})

		frozenNow := time.Date(2026, 12, 27, 10, 5, 0, 0, time.UTC)
		client.TravelTo(frozenNow)
		queued := queuetest.New(client)
		dispatched := eventtest.New(client)
		broadcasts := broadcasttest.New(client)

		wamid := "wamid.int003-qt-1"
		job := jobs.ProcessIncomingMessageJob{
			TenantID:          fix.tenantID,
			TenantUUID:        fix.tenantUUID,
			InboxID:           fix.inbox.ID,
			ConversationID:    fix.conversation.ID,
			ExternalMessageID: &wamid,
			Body:              "Typed check",
		}
		client.Attempt(job).AssertSucceeded()

		var createdMsg models.Message
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			var qErr error
			createdMsg, qErr = model.Query[models.Message]().
				WhereEq("tenant_id", fix.tenantID).
				WhereEq("external_message_id", wamid).
				First(txCtx)
			return qErr
		}); err != nil {
			t.Fatalf("load inbound message: %v", err)
		}

		queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)
		queued.AssertPushed(func(pushed queuetest.Job[jobs.ProcessAITurnJob]) bool {
			return pushed.Delay == 2750*time.Millisecond &&
				pushed.Job.TenantID == fix.tenantID &&
				pushed.Job.TenantUUID == fix.tenantUUID &&
				pushed.Job.ConversationID == fix.conversation.ID &&
				pushed.Job.ConversationUUID == fix.conversation.UUID &&
				pushed.Job.TriggerMessageID == createdMsg.ID &&
				pushed.Job.EnqueuedAt.Equal(frozenNow)
		})
		dispatched.AssertDispatchedTimes[conversation.MessageReceived](1)
		broadcasts.AssertBroadcastedTimes[ws.MessageReceived](1)

		// Duplicate wamid must not enqueue a second turn.
		client.Attempt(job).AssertSucceeded()
		queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)
	})

	t.Run("ProcessIncomingMessageJob rollback dispatches nothing", func(t *testing.T) {
		spy := &aiIngestionSpyQueueDriver{}
		client := newAIIngestionTestClient(t,
			laraveltest.OptionFunc(func(_ testing.TB, opts *laravel.Options) {
				opts.QueueConnections = map[string]queue.Connection{
					"spy-ai-rb": {Driver: spy, Queue: "default"},
				}
			}),
			laraveltest.Queue("spy-ai-rb"),
		)
		ctx := client.Context()
		fix := seedAIIngestionFixture(t, ctx, aiIngestionFixtureOpts{
			slug:               "int003-wa-rb",
			assignDefaultAgent: true,
		})
		dispatched := eventtest.New(client)
		broadcasts := broadcasttest.New(client)

		rbErr := db.Transaction(ctx, func(txCtx context.Context) error {
			wamid := "wamid.int003-rb-1"
			if err := (jobs.ProcessIncomingMessageJob{
				TenantID:          fix.tenantID,
				TenantUUID:        fix.tenantUUID,
				InboxID:           fix.inbox.ID,
				ConversationID:    fix.conversation.ID,
				ExternalMessageID: &wamid,
				Body:              "Should roll back",
			}).Handle(txCtx); err != nil {
				return err
			}
			return errors.New("abort outer transaction")
		})
		if rbErr == nil {
			t.Fatal("expected rollback error")
		}

		if pushes := spy.snapshot(); len(pushes) != 0 {
			t.Fatalf("expected 0 queue pushes on rollback, got %d (%+v)", len(pushes), pushes)
		}
		dispatched.AssertNotDispatched[conversation.MessageReceived]()
		broadcasts.AssertNothingBroadcasted()

		var msgCount int
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			var qErr error
			msgCount, qErr = model.Query[models.Message]().
				WhereEq("tenant_id", fix.tenantID).
				WhereEq("conversation_id", fix.conversation.ID).
				Count(txCtx)
			return qErr
		}); err != nil {
			t.Fatalf("count messages: %v", err)
		}
		if msgCount != 0 {
			t.Fatalf("persisted messages = %d, want 0 after rollback", msgCount)
		}
	})

	t.Run("POST /conversations/{uuid}/simulate-inbound dispatches only after commit", func(t *testing.T) {
		overrideMS := 3300
		var spy *aiIngestionSpyQueueDriver
		var fix aiIngestionFixture

		const extID = "sim-int003-commit-1"
		spy = &aiIngestionSpyQueueDriver{
			onPush: func(pushCtx context.Context, _ string, payload []byte, _ time.Duration) (bool, error) {
				if !strings.Contains(string(payload), "ProcessAITurnJob") {
					return true, nil
				}
				var msgCount int
				err := (services.TenantContext{}).WithTenantOnlyTx(pushCtx, fix.tenantID, func(txCtx context.Context) error {
					var qErr error
					msgCount, qErr = model.Query[models.Message]().
						WhereEq("tenant_id", fix.tenantID).
						WhereEq("external_message_id", extID).
						Count(txCtx)
					return qErr
				})
				if err != nil {
					return false, err
				}
				return msgCount == 1, nil
			},
		}

		client := newAIIngestionTestClient(t,
			laraveltest.OptionFunc(func(_ testing.TB, opts *laravel.Options) {
				opts.QueueConnections = map[string]queue.Connection{
					"spy-sim": {Driver: spy, Queue: "default"},
				}
			}),
			laraveltest.Queue("spy-sim"),
		)
		ctx := client.Context()
		fix = seedAIIngestionFixture(t, ctx, aiIngestionFixtureOpts{
			slug:               "int003-sim-ok",
			coalesceWindowMS:   4000,
			coalesceOverrideMS: &overrideMS,
			assignDefaultAgent: true,
		})
		grantAIIngestionSimulateInboundPrivileges(t, ctx)

		frozenNow := time.Date(2026, 12, 27, 11, 0, 0, 0, time.UTC)
		client.TravelTo(frozenNow)
		dispatched := eventtest.New(client)
		broadcasts := broadcasttest.New(client)

		res := client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenantID}).
			PostJSON("/conversations/"+fix.conversation.UUID+"/simulate-inbound", map[string]any{
				"body":                "Simulated inbound hello",
				"external_message_id": extID,
			})
		res.AssertStatus(http.StatusAccepted)

		pushes := spy.snapshot()
		if len(pushes) != 1 {
			t.Fatalf("simulate-inbound spy pushes = %d, want 1", len(pushes))
		}
		if pushes[0].inTx {
			t.Fatal("expected simulate-inbound ProcessAITurnJob dispatch outside active transaction")
		}
		if !pushes[0].committedOK {
			t.Fatal("expected simulated message to be committed before ProcessAITurnJob Push")
		}
		if pushes[0].delay != 3300*time.Millisecond {
			t.Fatalf("simulate-inbound delay = %v, want %v", pushes[0].delay, 3300*time.Millisecond)
		}
		dispatched.AssertDispatchedTimes[conversation.MessageReceived](1)
		broadcasts.AssertBroadcastedTimes[ws.MessageReceived](1)
	})

	t.Run("POST /conversations/{uuid}/simulate-inbound fake queue verifies coalescing delay and tenant fields", func(t *testing.T) {
		overrideMS := 3300
		client := newAIIngestionTestClient(t)
		ctx := client.Context()
		fix := seedAIIngestionFixture(t, ctx, aiIngestionFixtureOpts{
			slug:               "int003-sim-qt",
			coalesceWindowMS:   4000,
			coalesceOverrideMS: &overrideMS,
			assignConvAgent:    true,
		})
		grantAIIngestionSimulateInboundPrivileges(t, ctx)

		frozenNow := time.Date(2026, 12, 27, 11, 5, 0, 0, time.UTC)
		client.TravelTo(frozenNow)
		queued := queuetest.New(client)
		extID := "sim-int003-qt-1"

		client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenantID}).
			PostJSON("/conversations/"+fix.conversation.UUID+"/simulate-inbound", map[string]any{
				"body":                "Typed simulate check",
				"external_message_id": extID,
			}).
			AssertStatus(http.StatusAccepted)

		var simMsg models.Message
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenantID, fix.user.ID, func(txCtx context.Context) error {
			var qErr error
			simMsg, qErr = model.Query[models.Message]().
				WhereEq("tenant_id", fix.tenantID).
				WhereEq("external_message_id", extID).
				First(txCtx)
			return qErr
		}); err != nil {
			t.Fatalf("load simulated message: %v", err)
		}

		queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)
		queued.AssertPushed(func(pushed queuetest.Job[jobs.ProcessAITurnJob]) bool {
			return pushed.Delay == 3300*time.Millisecond &&
				pushed.Job.TenantID == fix.tenantID &&
				pushed.Job.TenantUUID == fix.tenantUUID &&
				pushed.Job.ConversationID == fix.conversation.ID &&
				pushed.Job.ConversationUUID == fix.conversation.UUID &&
				pushed.Job.TriggerMessageID == simMsg.ID &&
				pushed.Job.EnqueuedAt.Equal(frozenNow)
		})
	})

	t.Run("POST /conversations/{uuid}/simulate-inbound rollback dispatches nothing", func(t *testing.T) {
		client := newAIIngestionTestClient(t)
		ctx := client.Context()
		fix := seedAIIngestionFixture(t, ctx, aiIngestionFixtureOpts{
			slug:               "int003-sim-rb",
			assignDefaultAgent: true,
		})
		grantAIIngestionSimulateInboundPrivileges(t, ctx)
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
		broadcasts := broadcasttest.New(client)

		client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenantID}).
			PostJSON("/conversations/"+fix.conversation.UUID+"/simulate-inbound", map[string]any{
				"body": "Rollback simulated message",
			}).
			AssertStatus(http.StatusInternalServerError)

		queued.AssertNothingPushed()
		dispatched.AssertNotDispatched[conversation.MessageReceived]()
		broadcasts.AssertNothingBroadcasted()

		var msgCount int
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenantID, fix.user.ID, func(txCtx context.Context) error {
			var qErr error
			msgCount, qErr = model.Query[models.Message]().
				WhereEq("tenant_id", fix.tenantID).
				WhereEq("conversation_id", fix.conversation.ID).
				Count(txCtx)
			return qErr
		}); err != nil {
			t.Fatalf("count rolled-back simulated messages: %v", err)
		}
		if msgCount != 0 {
			t.Fatalf("committed simulated messages = %d, want 0 after rollback", msgCount)
		}
	})

	t.Run("ProcessIncomingMessageJob propagates queue errors directly after commit", func(t *testing.T) {
		injectedQueueErr := errors.New("queue dial failed")
		spy := &aiIngestionSpyQueueDriver{
			failOnMatch: "ProcessAITurnJob",
			failErr:     injectedQueueErr,
		}
		client := newAIIngestionTestClient(t,
			laraveltest.OptionFunc(func(_ testing.TB, opts *laravel.Options) {
				opts.QueueConnections = map[string]queue.Connection{
					"fail-wa": {Driver: spy, Queue: "default"},
				}
			}),
			laraveltest.Queue("fail-wa"),
		)
		ctx := client.Context()
		fix := seedAIIngestionFixture(t, ctx, aiIngestionFixtureOpts{
			slug:               "int003-err-wa",
			assignDefaultAgent: true,
		})

		wamid := "wamid.int003-qerr-1"
		err := (jobs.ProcessIncomingMessageJob{
			TenantID:          fix.tenantID,
			TenantUUID:        fix.tenantUUID,
			InboxID:           fix.inbox.ID,
			ConversationID:    fix.conversation.ID,
			ExternalMessageID: &wamid,
			Body:              "Trigger queue error",
		}).Handle(ctx)
		if !errors.Is(err, injectedQueueErr) {
			t.Fatalf("ProcessIncomingMessageJob error = %v, want %v", err, injectedQueueErr)
		}

		var msgCount int
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			var qErr error
			msgCount, qErr = model.Query[models.Message]().
				WhereEq("tenant_id", fix.tenantID).
				WhereEq("external_message_id", wamid).
				Count(txCtx)
			return qErr
		}); err != nil {
			t.Fatalf("count committed messages: %v", err)
		}
		if msgCount != 1 {
			t.Fatalf("committed messages = %d, want 1 before post-commit queue error", msgCount)
		}
	})

	t.Run("POST /conversations/{uuid}/simulate-inbound propagates queue errors without leaking sensitive data", func(t *testing.T) {
		const (
			secretRedisDSN   = "redis://:super-secret-redis-pass@10.9.8.7:6379/0"
			secretAPIKey     = "sk-or-secret-provider-leak-check"
			secretAccessTok  = "wa-access-secret-leak-check"
			secretAppSecret  = "wa-app-secret-leak-check"
			internalTenantKV = "tenant_id=987654"
		)
		injectedQueueErr := fmt.Errorf("queue dial failed %s auth=%s %s", secretRedisDSN, secretAPIKey, internalTenantKV)

		spy := &aiIngestionSpyQueueDriver{
			failOnMatch: "ProcessAITurnJob",
			failErr:     injectedQueueErr,
		}
		client := newAIIngestionTestClient(t,
			laraveltest.Env(map[string]string{
				"APP_ENV":   "testing",
				"APP_DEBUG": "false",
			}),
			laraveltest.OptionFunc(func(_ testing.TB, opts *laravel.Options) {
				opts.QueueConnections = map[string]queue.Connection{
					"fail-sim": {Driver: spy, Queue: "default"},
				}
			}),
			laraveltest.Queue("fail-sim"),
		)
		ctx := client.Context()
		fix := seedAIIngestionFixture(t, ctx, aiIngestionFixtureOpts{
			slug:               "int003-err-sim",
			assignDefaultAgent: true,
			accessToken:        secretAccessTok,
			appSecret:          secretAppSecret,
			apiKey:             secretAPIKey,
		})
		grantAIIngestionSimulateInboundPrivileges(t, ctx)

		res := client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenantID}).
			PostJSON("/conversations/"+fix.conversation.UUID+"/simulate-inbound", map[string]any{
				"body": "Queue failure response leak check",
			})
		res.AssertStatus(http.StatusInternalServerError)

		for _, forbidden := range []string{
			secretRedisDSN,
			"super-secret-redis-pass",
			"10.9.8.7",
			secretAPIKey,
			secretAccessTok,
			secretAppSecret,
			internalTenantKV,
			strconv.FormatInt(fix.tenantID, 10),
		} {
			if strings.Contains(res.Body, forbidden) {
				t.Fatalf("500 response body leaked sensitive string %q: %s", forbidden, res.Body)
			}
		}

		var aiTurnAttempts int
		for _, p := range spy.snapshot() {
			if strings.Contains(p.payload, "ProcessAITurnJob") {
				aiTurnAttempts++
			}
		}
		if aiTurnAttempts != 1 {
			t.Fatalf("expected 1 failing ProcessAITurnJob push attempt, got %d (all pushes=%+v)", aiTurnAttempts, spy.snapshot())
		}

		var committedMsgs int
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenantID, fix.user.ID, func(txCtx context.Context) error {
			var qErr error
			committedMsgs, qErr = model.Query[models.Message]().
				WhereEq("tenant_id", fix.tenantID).
				WhereEq("conversation_id", fix.conversation.ID).
				Count(txCtx)
			return qErr
		}); err != nil {
			t.Fatalf("count committed messages: %v", err)
		}
		if committedMsgs != 1 {
			t.Fatalf("committed messages = %d, want 1 before post-commit dispatch error", committedMsgs)
		}
	})
}

func TestAIIngestionMediaPoliciesAndDownloadWhatsAppMediaReenqueue(t *testing.T) {
	t.Run("Layer 1 store ignore reject ingestion behaviors", func(t *testing.T) {
		for _, mode := range []string{
			models.InboxMediaIngestionStore,
			models.InboxMediaIngestionIgnore,
			models.InboxMediaIngestionReject,
		} {
			t.Run(mode, func(t *testing.T) {
				client := newAIIngestionTestClient(t)
				ctx := client.Context()
				fix := seedAIIngestionFixture(t, ctx, aiIngestionFixtureOpts{
					slug:               "int004-l1-" + mode,
					mediaIngestion:     mode,
					mediaPolicy:        models.AIProfileMediaPolicyAnalyzeWithAI,
					supportsVision:     true,
					assignDefaultAgent: true,
				})

				queued := queuetest.New(client)
				frozenNow := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
				client.TravelTo(frozenNow)

				mediaWamid := "wamid.int004-l1-" + mode
				client.Attempt(jobs.ProcessIncomingMessageJob{
					TenantID:          fix.tenantID,
					TenantUUID:        fix.tenantUUID,
					InboxID:           fix.inbox.ID,
					ConversationID:    fix.conversation.ID,
					ExternalMessageID: &mediaWamid,
					Body:              "[image]",
					ChannelMetadata: map[string]any{
						"provider":                 "whatsapp",
						"message_type":             "image",
						"whatsapp_media_id":        "wa-media-l1-" + mode,
						"whatsapp_media_mime_type": "image/png",
						"whatsapp_media_filename":  "receipt.png",
					},
				}).AssertSucceeded()

				var (
					msgs []models.Message
					atts []models.Attachment
				)
				if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
					var qErr error
					msgs, qErr = model.Query[models.Message]().
						WhereEq("tenant_id", fix.tenantID).
						WhereEq("conversation_id", fix.conversation.ID).
						OrderBy("id").
						Get(txCtx)
					if qErr != nil {
						return qErr
					}
					atts, qErr = model.Query[models.Attachment]().
						WhereEq("tenant_id", fix.tenantID).
						WhereEq("conversation_id", fix.conversation.ID).
						OrderBy("id").
						Get(txCtx)
					return qErr
				}); err != nil {
					t.Fatalf("load messages/attachments: %v", err)
				}

				switch mode {
				case models.InboxMediaIngestionStore:
					if len(msgs) != 1 || len(atts) != 1 || atts[0].Status != models.AttachmentStatusPending {
						t.Fatalf("store mode: msgs=%d atts=%+v, want 1 msg and 1 pending attachment", len(msgs), atts)
					}
					queued.AssertPushedTimes[jobs.DownloadWhatsAppMediaJob](1)
					queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](0)
					queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)

					// Attempting ProcessAITurnJob while attachment is still pending releases for 2s without calling LLM.
					aiJobs := queued.Pushed[jobs.ProcessAITurnJob]()
					client.Attempt(aiJobs[0].Job).AssertReleasedAfter(2 * time.Second)

				case models.InboxMediaIngestionIgnore:
					if len(msgs) != 1 || len(atts) != 0 {
						t.Fatalf("ignore mode: msgs=%d atts=%d, want 1 msg and 0 attachments", len(msgs), len(atts))
					}
					queued.AssertPushedTimes[jobs.DownloadWhatsAppMediaJob](0)
					queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](0)
					queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)

				case models.InboxMediaIngestionReject:
					if len(msgs) != 2 || len(atts) != 0 {
						t.Fatalf("reject mode: msgs=%d atts=%d, want 2 msgs (inbound + system rejection) and 0 attachments", len(msgs), len(atts))
					}
					rej := msgs[1]
					if rej.Direction != models.MessageDirectionOutbound ||
						rej.SenderType != models.MessageSenderTypeSystem ||
						rej.DeliveryStatus != models.MessageDeliveryStatusPending ||
						rej.Body != services.DefaultWhatsAppMediaRejectionMessage {
						t.Fatalf("unexpected rejection message: %+v", rej)
					}
					queued.AssertPushedTimes[jobs.DownloadWhatsAppMediaJob](0)
					queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
					queued.AssertPushed(func(pushed queuetest.Job[jobs.SendOutgoingMessageJob]) bool {
						return pushed.Job.TenantID == fix.tenantID &&
							pushed.Job.TenantUUID == fix.tenantUUID &&
							pushed.Job.MessageID == rej.ID
					})
					queued.AssertPushedTimes[jobs.ProcessAITurnJob](0)

					// Text-only inbound on a reject inbox still dispatches ProcessAITurnJob.
					textWamid := "wamid.int004-l1-reject-text"
					client.Attempt(jobs.ProcessIncomingMessageJob{
						TenantID:          fix.tenantID,
						TenantUUID:        fix.tenantUUID,
						InboxID:           fix.inbox.ID,
						ConversationID:    fix.conversation.ID,
						ExternalMessageID: &textWamid,
						Body:              "Here is my text question",
					}).AssertSucceeded()
					queued.AssertPushedTimes[jobs.ProcessAITurnJob](1)
				}
			})
		}
	})

	t.Run("DownloadWhatsAppMediaJob re-enqueues ProcessAITurnJob only after commit on ready", func(t *testing.T) {
		t.Setenv("APP_ENV", "testing")

		pngBytes := webtest.FakeImage("attachment", "ready.png", 4, 4).Content
		const (
			mediaID     = "wa-media-int004-ready"
			accessToken = "wa-token-int004-ready"
		)

		var mediaSrv *httptest.Server
		mediaSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v21.0/" + mediaID:
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"messaging_product": "whatsapp",
					"id":                mediaID,
					"url":               mediaSrv.URL + "/cdn/" + mediaID,
					"mime_type":         "image/png",
					"file_size":         len(pngBytes),
				})
			case "/cdn/" + mediaID:
				w.Header().Set("Content-Type", "image/png")
				_, _ = w.Write(pngBytes)
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(mediaSrv.Close)

		reg := inbox.NewRegistry()
		if err := reg.Register(inbox.NewWhatsAppDriver(inbox.WithWhatsAppBaseURL(mediaSrv.URL))); err != nil {
			t.Fatalf("register whatsapp driver: %v", err)
		}
		prevResolver := int003ResolveChannelDriver
		int003ResolveChannelDriver = reg.Driver
		t.Cleanup(func() { int003ResolveChannelDriver = prevResolver })

		var spy *aiIngestionSpyQueueDriver
		var fix aiIngestionFixture
		var attID int64

		spy = &aiIngestionSpyQueueDriver{
			onPush: func(pushCtx context.Context, _ string, payload []byte, _ time.Duration) (bool, error) {
				if !strings.Contains(string(payload), "ProcessAITurnJob") || attID == 0 {
					return true, nil
				}
				var status string
				err := (services.TenantContext{}).WithTenantOnlyTx(pushCtx, fix.tenantID, func(txCtx context.Context) error {
					att, qErr := model.Query[models.Attachment]().
						WhereEq("tenant_id", fix.tenantID).
						WhereEq("id", attID).
						First(txCtx)
					if qErr != nil {
						return qErr
					}
					status = att.Status
					return nil
				})
				if err != nil {
					return false, err
				}
				return status == models.AttachmentStatusReady, nil
			},
		}

		client := newAIIngestionTestClient(t,
			laraveltest.Env(map[string]string{
				"WHATSAPP_MEDIA_ALLOWED_HOSTS": "127.0.0.1",
				"MAX_ATTACHMENT_BYTES":         "1048576",
			}),
			laraveltest.OptionFunc(func(_ testing.TB, opts *laravel.Options) {
				opts.QueueConnections = map[string]queue.Connection{
					"spy-dl-ready": {Driver: spy, Queue: "default"},
				}
			}),
			laraveltest.Queue("spy-dl-ready"),
		)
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

		fix = seedAIIngestionFixture(t, ctx, aiIngestionFixtureOpts{
			slug:               "int004-ready",
			mediaIngestion:     models.InboxMediaIngestionStore,
			mediaPolicy:        models.AIProfileMediaPolicyAnalyzeWithAI,
			supportsVision:     true,
			coalesceWindowMS:   2200,
			assignDefaultAgent: true,
			accessToken:        accessToken,
		})

		frozenNow := time.Date(2026, 12, 27, 13, 0, 0, 0, time.UTC)
		client.TravelTo(frozenNow)
		_ = broadcasttest.New(client)
		_ = eventtest.New(client)

		wamid := "wamid.int004-ready-1"
		if err := (jobs.ProcessIncomingMessageJob{
			TenantID:          fix.tenantID,
			TenantUUID:        fix.tenantUUID,
			InboxID:           fix.inbox.ID,
			ConversationID:    fix.conversation.ID,
			ExternalMessageID: &wamid,
			Body:              "See attached screenshot",
			ChannelMetadata: map[string]any{
				"provider":                 "whatsapp",
				"message_type":             "image",
				"whatsapp_media_id":        mediaID,
				"whatsapp_media_mime_type": "image/png",
				"whatsapp_media_filename":  "ready.png",
			},
		}).Handle(ctx); err != nil {
			t.Fatalf("ProcessIncomingMessageJob.Handle: %v", err)
		}

		var (
			inboundMsg models.Message
			att        models.Attachment
		)
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			var qErr error
			inboundMsg, qErr = model.Query[models.Message]().
				WhereEq("tenant_id", fix.tenantID).
				WhereEq("external_message_id", wamid).
				First(txCtx)
			if qErr != nil {
				return qErr
			}
			att, qErr = model.Query[models.Attachment]().
				WhereEq("tenant_id", fix.tenantID).
				WhereEq("message_id", inboundMsg.ID).
				First(txCtx)
			return qErr
		}); err != nil {
			t.Fatalf("load inbound message & attachment: %v", err)
		}
		attID = att.ID

		beforeLen := len(spy.snapshot())
		if err := (jobs.DownloadWhatsAppMediaJob{
			TenantID:        fix.tenantID,
			TenantUUID:      fix.tenantUUID,
			AttachmentID:    att.ID,
			AttachmentUUID:  att.UUID,
			InboxID:         fix.inbox.ID,
			InboxUUID:       fix.inbox.UUID,
			ConversationID:  fix.conversation.ID,
			MessageID:       inboundMsg.ID,
			ExternalMediaID: mediaID,
		}).Handle(ctx); err != nil {
			t.Fatalf("DownloadWhatsAppMediaJob.Handle: %v", err)
		}

		dlPushes := spy.snapshot()[beforeLen:]
		if len(dlPushes) != 1 {
			t.Fatalf("DownloadWhatsAppMediaJob pushes = %d, want 1", len(dlPushes))
		}
		if dlPushes[0].inTx {
			t.Fatal("expected DownloadWhatsAppMediaJob re-enqueue to occur outside any active transaction")
		}
		if !dlPushes[0].committedOK {
			t.Fatal("expected attachment status='ready' to be committed before ProcessAITurnJob Push")
		}
		if dlPushes[0].delay != 2200*time.Millisecond {
			t.Fatalf("re-enqueue delay = %v, want %v", dlPushes[0].delay, 2200*time.Millisecond)
		}

		var reloadedAtt models.Attachment
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			var qErr error
			reloadedAtt, qErr = model.Query[models.Attachment]().
				WhereEq("tenant_id", fix.tenantID).
				WhereEq("id", att.ID).
				First(txCtx)
			return qErr
		}); err != nil {
			t.Fatalf("reload attachment: %v", err)
		}
		if reloadedAtt.Status != models.AttachmentStatusReady ||
			reloadedAtt.MimeType != "image/png" ||
			reloadedAtt.SizeBytes != int64(len(pngBytes)) ||
			reloadedAtt.LastError != nil {
			t.Fatalf("unexpected ready attachment: %+v", reloadedAtt)
		}
		rc, openErr := localStore.Open(ctx, reloadedAtt.StoragePath)
		if openErr != nil {
			t.Fatalf("open stored attachment %q: %v", reloadedAtt.StoragePath, openErr)
		}
		_ = rc.Close()
	})

	t.Run("DownloadWhatsAppMediaJob fake queue verifies re-enqueued ProcessAITurnJob payload on ready", func(t *testing.T) {
		t.Setenv("APP_ENV", "testing")

		pngBytes := webtest.FakeImage("attachment", "ready-qt.png", 4, 4).Content
		const (
			mediaID     = "wa-media-int004-ready-qt"
			accessToken = "wa-token-int004-ready-qt"
		)

		var mediaSrv *httptest.Server
		mediaSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v21.0/" + mediaID:
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"messaging_product": "whatsapp",
					"id":                mediaID,
					"url":               mediaSrv.URL + "/cdn/" + mediaID,
					"mime_type":         "image/png",
					"file_size":         len(pngBytes),
				})
			case "/cdn/" + mediaID:
				w.Header().Set("Content-Type", "image/png")
				_, _ = w.Write(pngBytes)
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(mediaSrv.Close)

		reg := inbox.NewRegistry()
		if err := reg.Register(inbox.NewWhatsAppDriver(inbox.WithWhatsAppBaseURL(mediaSrv.URL))); err != nil {
			t.Fatalf("register whatsapp driver: %v", err)
		}
		prevResolver := int003ResolveChannelDriver
		int003ResolveChannelDriver = reg.Driver
		t.Cleanup(func() { int003ResolveChannelDriver = prevResolver })

		client := newAIIngestionTestClient(t,
			laraveltest.Env(map[string]string{
				"WHATSAPP_MEDIA_ALLOWED_HOSTS": "127.0.0.1",
				"MAX_ATTACHMENT_BYTES":         "1048576",
			}),
		)
		ctx := client.Context()
		store, err := services.NewLocalMediaStorage(t.TempDir())
		if err != nil {
			t.Fatalf("NewLocalMediaStorage: %v", err)
		}
		mediaCfg := appconfig.MediaFrom(ctx)
		mediaCfg.Disk = models.AttachmentStorageDiskLocal
		mediaCfg.Storage = store

		fix := seedAIIngestionFixture(t, ctx, aiIngestionFixtureOpts{
			slug:               "int004-ready-qt",
			mediaIngestion:     models.InboxMediaIngestionStore,
			mediaPolicy:        models.AIProfileMediaPolicyAnalyzeWithAI,
			supportsVision:     true,
			coalesceWindowMS:   2200,
			assignDefaultAgent: true,
			accessToken:        accessToken,
		})

		frozenNow := time.Date(2026, 12, 27, 13, 15, 0, 0, time.UTC)
		client.TravelTo(frozenNow)
		_ = broadcasttest.New(client)
		events := eventtest.New(client)
		queued := queuetest.New(client)

		wamid := "wamid.int004-ready-qt-1"
		client.Attempt(jobs.ProcessIncomingMessageJob{
			TenantID:          fix.tenantID,
			TenantUUID:        fix.tenantUUID,
			InboxID:           fix.inbox.ID,
			ConversationID:    fix.conversation.ID,
			ExternalMessageID: &wamid,
			Body:              "Screenshot",
			ChannelMetadata: map[string]any{
				"provider":                 "whatsapp",
				"message_type":             "image",
				"whatsapp_media_id":        mediaID,
				"whatsapp_media_mime_type": "image/png",
				"whatsapp_media_filename":  "ready-qt.png",
			},
		}).AssertSucceeded()

		dlQueued := queued.Pushed[jobs.DownloadWhatsAppMediaJob]()
		if len(dlQueued) != 1 {
			t.Fatalf("expected 1 DownloadWhatsAppMediaJob, got %d", len(dlQueued))
		}
		client.Attempt(dlQueued[0].Job).AssertSucceeded()

		aiQueued := queued.Pushed[jobs.ProcessAITurnJob]()
		if len(aiQueued) != 2 {
			t.Fatalf("expected 2 ProcessAITurnJob pushes (initial + post-download re-enqueue), got %d", len(aiQueued))
		}
		reEnqueued := aiQueued[1]
		if reEnqueued.Delay != 2200*time.Millisecond ||
			reEnqueued.Job.TenantID != fix.tenantID ||
			reEnqueued.Job.TenantUUID != fix.tenantUUID ||
			reEnqueued.Job.ConversationID != fix.conversation.ID ||
			reEnqueued.Job.ConversationUUID != fix.conversation.UUID ||
			reEnqueued.Job.TriggerMessageID != dlQueued[0].Job.MessageID ||
			!reEnqueued.Job.EnqueuedAt.Equal(frozenNow) {
			t.Fatalf("unexpected re-enqueued ProcessAITurnJob: %+v", reEnqueued)
		}
		events.AssertDispatched(func(ev conversation.AttachmentUpdated) bool {
			return ev.Status == models.AttachmentStatusReady && ev.AttachmentUUID == dlQueued[0].Job.AttachmentUUID
		})
	})

	t.Run("DownloadWhatsAppMediaJob re-enqueues ProcessAITurnJob only after commit on failed", func(t *testing.T) {
		t.Setenv("APP_ENV", "testing")

		const (
			mediaID     = "wa-media-int004-fail-spy"
			accessToken = "wa-token-int004-fail-spy-secret"
			appSecret   = "wa-app-secret-int004-fail-spy"
		)

		var mediaSrv *httptest.Server
		mediaSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v21.0/" + mediaID:
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"messaging_product": "whatsapp",
					"id":                mediaID,
					"url":               mediaSrv.URL + "/cdn/" + mediaID,
					"mime_type":         "image/png",
					"file_size":         256,
				})
			case "/cdn/" + mediaID:
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte("cdn error authorization: Bearer " + accessToken))
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(mediaSrv.Close)

		reg := inbox.NewRegistry()
		if err := reg.Register(inbox.NewWhatsAppDriver(inbox.WithWhatsAppBaseURL(mediaSrv.URL))); err != nil {
			t.Fatalf("register whatsapp driver: %v", err)
		}
		prevResolver := int003ResolveChannelDriver
		int003ResolveChannelDriver = reg.Driver
		t.Cleanup(func() { int003ResolveChannelDriver = prevResolver })

		var spy *aiIngestionSpyQueueDriver
		var fix aiIngestionFixture
		var attID int64

		spy = &aiIngestionSpyQueueDriver{
			onPush: func(pushCtx context.Context, _ string, payload []byte, _ time.Duration) (bool, error) {
				if !strings.Contains(string(payload), "ProcessAITurnJob") || attID == 0 {
					return true, nil
				}
				var status string
				err := (services.TenantContext{}).WithTenantOnlyTx(pushCtx, fix.tenantID, func(txCtx context.Context) error {
					att, qErr := model.Query[models.Attachment]().
						WhereEq("tenant_id", fix.tenantID).
						WhereEq("id", attID).
						First(txCtx)
					if qErr != nil {
						return qErr
					}
					status = att.Status
					return nil
				})
				if err != nil {
					return false, err
				}
				return status == models.AttachmentStatusFailed, nil
			},
		}

		client := newAIIngestionTestClient(t,
			laraveltest.Env(map[string]string{
				"WHATSAPP_MEDIA_ALLOWED_HOSTS": "127.0.0.1",
				"MAX_ATTACHMENT_BYTES":         "1048576",
			}),
			laraveltest.OptionFunc(func(_ testing.TB, opts *laravel.Options) {
				opts.QueueConnections = map[string]queue.Connection{
					"spy-dl-fail": {Driver: spy, Queue: "default"},
				}
			}),
			laraveltest.Queue("spy-dl-fail"),
		)
		ctx := client.Context()

		localStore, err := services.NewLocalMediaStorage(t.TempDir())
		if err != nil {
			t.Fatalf("NewLocalMediaStorage: %v", err)
		}
		mediaCfg := appconfig.MediaFrom(ctx)
		mediaCfg.Disk = models.AttachmentStorageDiskLocal
		mediaCfg.Storage = localStore

		fix = seedAIIngestionFixture(t, ctx, aiIngestionFixtureOpts{
			slug:               "int004-fail-spy",
			mediaIngestion:     models.InboxMediaIngestionStore,
			mediaPolicy:        models.AIProfileMediaPolicyAnalyzeWithAI,
			supportsVision:     true,
			coalesceWindowMS:   1800,
			accessToken:        accessToken,
			appSecret:          appSecret,
			assignDefaultAgent: true,
		})

		frozenNow := time.Date(2026, 12, 27, 14, 0, 0, 0, time.UTC)
		client.TravelTo(frozenNow)
		_ = broadcasttest.New(client)
		_ = eventtest.New(client)

		wamid := "wamid.int004-fail-spy-1"
		if err := (jobs.ProcessIncomingMessageJob{
			TenantID:          fix.tenantID,
			TenantUUID:        fix.tenantUUID,
			InboxID:           fix.inbox.ID,
			ConversationID:    fix.conversation.ID,
			ExternalMessageID: &wamid,
			Body:              "Please inspect this photo",
			ChannelMetadata: map[string]any{
				"provider":                 "whatsapp",
				"message_type":             "image",
				"whatsapp_media_id":        mediaID,
				"whatsapp_media_mime_type": "image/png",
				"whatsapp_media_filename":  "broken.png",
			},
		}).Handle(ctx); err != nil {
			t.Fatalf("ProcessIncomingMessageJob.Handle: %v", err)
		}

		var (
			inboundMsg models.Message
			att        models.Attachment
		)
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			var qErr error
			inboundMsg, qErr = model.Query[models.Message]().
				WhereEq("tenant_id", fix.tenantID).
				WhereEq("external_message_id", wamid).
				First(txCtx)
			if qErr != nil {
				return qErr
			}
			att, qErr = model.Query[models.Attachment]().
				WhereEq("tenant_id", fix.tenantID).
				WhereEq("message_id", inboundMsg.ID).
				First(txCtx)
			return qErr
		}); err != nil {
			t.Fatalf("load inbound message & attachment: %v", err)
		}
		attID = att.ID

		beforeLen := len(spy.snapshot())
		dlErr := (jobs.DownloadWhatsAppMediaJob{
			TenantID:        fix.tenantID,
			TenantUUID:      fix.tenantUUID,
			AttachmentID:    att.ID,
			AttachmentUUID:  att.UUID,
			InboxID:         fix.inbox.ID,
			InboxUUID:       fix.inbox.UUID,
			ConversationID:  fix.conversation.ID,
			MessageID:       inboundMsg.ID,
			ExternalMediaID: mediaID,
		}).Handle(ctx)
		if dlErr == nil {
			t.Fatal("expected DownloadWhatsAppMediaJob to return error on CDN 502")
		}
		if strings.Contains(dlErr.Error(), accessToken) || strings.Contains(dlErr.Error(), appSecret) {
			t.Fatalf("DownloadWhatsAppMediaJob error leaked secret: %v", dlErr)
		}

		dlPushes := spy.snapshot()[beforeLen:]
		if len(dlPushes) != 1 {
			t.Fatalf("failed DownloadWhatsAppMediaJob pushes = %d, want 1", len(dlPushes))
		}
		if dlPushes[0].inTx {
			t.Fatal("expected re-enqueue on failed download to run outside transaction")
		}
		if !dlPushes[0].committedOK {
			t.Fatal("expected attachment status='failed' to be committed before ProcessAITurnJob Push")
		}
		if dlPushes[0].delay != 1800*time.Millisecond {
			t.Fatalf("failed re-enqueue delay = %v, want %v", dlPushes[0].delay, 1800*time.Millisecond)
		}
	})

	t.Run("failed DownloadWhatsAppMediaJob re-enqueues ProcessAITurnJob and executes 0-token attachment_failed_fallback", func(t *testing.T) {
		t.Setenv("APP_ENV", "testing")

		const (
			mediaID     = "wa-media-int004-fail-e2e"
			accessToken = "wa-token-int004-fail-e2e-secret"
			appSecret   = "wa-app-secret-int004-fail-e2e"
		)

		var mediaSrv *httptest.Server
		mediaSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v21.0/" + mediaID:
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"messaging_product": "whatsapp",
					"id":                mediaID,
					"url":               mediaSrv.URL + "/cdn/" + mediaID,
					"mime_type":         "image/png",
					"file_size":         256,
				})
			case "/cdn/" + mediaID:
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte("cdn error authorization: Bearer " + accessToken))
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(mediaSrv.Close)

		var llmHits atomic.Int32
		llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			llmHits.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(llmSrv.Close)

		reg := inbox.NewRegistry()
		if err := reg.Register(inbox.NewWhatsAppDriver(inbox.WithWhatsAppBaseURL(mediaSrv.URL))); err != nil {
			t.Fatalf("register whatsapp driver: %v", err)
		}
		prevResolver := int003ResolveChannelDriver
		int003ResolveChannelDriver = reg.Driver
		t.Cleanup(func() { int003ResolveChannelDriver = prevResolver })

		client := newAIIngestionTestClient(t,
			laraveltest.Env(map[string]string{
				"WHATSAPP_MEDIA_ALLOWED_HOSTS": "127.0.0.1",
				"MAX_ATTACHMENT_BYTES":         "1048576",
			}),
		)
		ctx := client.Context()
		store, err := services.NewLocalMediaStorage(t.TempDir())
		if err != nil {
			t.Fatalf("NewLocalMediaStorage: %v", err)
		}
		mediaCfg := appconfig.MediaFrom(ctx)
		mediaCfg.Disk = models.AttachmentStorageDiskLocal
		mediaCfg.Storage = store

		handoffMsg := "We could not load your attachment; a human specialist will assist you shortly."
		fix := seedAIIngestionFixture(t, ctx, aiIngestionFixtureOpts{
			slug:                "int004-fail-e2e",
			mediaIngestion:      models.InboxMediaIngestionStore,
			mediaPolicy:         models.AIProfileMediaPolicyAnalyzeWithAI,
			supportsVision:      true,
			coalesceWindowMS:    1800,
			mediaHandoffMessage: &handoffMsg,
			providerBaseURL:     llmSrv.URL + "/v1",
			accessToken:         accessToken,
			appSecret:           appSecret,
			assignDefaultAgent:  true,
		})

		frozenNow := time.Date(2026, 12, 27, 14, 15, 0, 0, time.UTC)
		client.TravelTo(frozenNow)
		queued := queuetest.New(client)
		events := eventtest.New(client)
		broadcasts := broadcasttest.New(client)

		wamid := "wamid.int004-fail-e2e-1"
		client.Attempt(jobs.ProcessIncomingMessageJob{
			TenantID:          fix.tenantID,
			TenantUUID:        fix.tenantUUID,
			InboxID:           fix.inbox.ID,
			ConversationID:    fix.conversation.ID,
			ExternalMessageID: &wamid,
			Body:              "Broken image",
			ChannelMetadata: map[string]any{
				"provider":                 "whatsapp",
				"message_type":             "image",
				"whatsapp_media_id":        mediaID,
				"whatsapp_media_mime_type": "image/png",
				"whatsapp_media_filename":  "broken.png",
			},
		}).AssertSucceeded()

		dlJobs := queued.Pushed[jobs.DownloadWhatsAppMediaJob]()
		if len(dlJobs) != 1 {
			t.Fatalf("expected 1 DownloadWhatsAppMediaJob, got %d", len(dlJobs))
		}
		client.Attempt(dlJobs[0].Job).AssertFailed()

		events.AssertDispatched(func(ev conversation.AttachmentUpdated) bool {
			return ev.Status == models.AttachmentStatusFailed && ev.AttachmentUUID == dlJobs[0].Job.AttachmentUUID
		})

		aiJobs := queued.Pushed[jobs.ProcessAITurnJob]()
		if len(aiJobs) != 2 {
			t.Fatalf("expected 2 ProcessAITurnJob pushes (initial + failed download re-enqueue), got %d", len(aiJobs))
		}
		reEnqueuedAI := aiJobs[1]
		if reEnqueuedAI.Delay != 1800*time.Millisecond ||
			reEnqueuedAI.Job.TenantID != fix.tenantID ||
			reEnqueuedAI.Job.TenantUUID != fix.tenantUUID ||
			reEnqueuedAI.Job.ConversationID != fix.conversation.ID ||
			reEnqueuedAI.Job.ConversationUUID != fix.conversation.UUID ||
			reEnqueuedAI.Job.TriggerMessageID != dlJobs[0].Job.MessageID {
			t.Fatalf("unexpected re-enqueued ProcessAITurnJob on failure: %+v", reEnqueuedAI)
		}

		// Execute the re-enqueued ProcessAITurnJob and verify 0-token attachment_failed_fallback.
		client.Attempt(reEnqueuedAI.Job).AssertSucceeded()

		if llmHits.Load() != 0 {
			t.Fatalf("expected 0 LLM HTTP requests for attachment_failed_fallback, got %d", llmHits.Load())
		}

		var (
			reloadedConv models.Conversation
			turnLogs     []models.AITurnLog
			convMsgs     []models.Message
			reloadedAtt  models.Attachment
		)
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			var qErr error
			reloadedConv, qErr = model.Query[models.Conversation]().
				WhereEq("tenant_id", fix.tenantID).
				WhereEq("id", fix.conversation.ID).
				First(txCtx)
			if qErr != nil {
				return qErr
			}
			turnLogs, qErr = model.Query[models.AITurnLog]().
				WhereEq("tenant_id", fix.tenantID).
				WhereEq("conversation_id", fix.conversation.ID).
				OrderBy("id").
				Get(txCtx)
			if qErr != nil {
				return qErr
			}
			convMsgs, qErr = model.Query[models.Message]().
				WhereEq("tenant_id", fix.tenantID).
				WhereEq("conversation_id", fix.conversation.ID).
				OrderBy("id").
				Get(txCtx)
			if qErr != nil {
				return qErr
			}
			reloadedAtt, qErr = model.Query[models.Attachment]().
				WhereEq("tenant_id", fix.tenantID).
				WhereEq("id", dlJobs[0].Job.AttachmentID).
				First(txCtx)
			return qErr
		}); err != nil {
			t.Fatalf("inspect fallback state: %v", err)
		}

		if reloadedAtt.Status != models.AttachmentStatusFailed || reloadedAtt.LastError == nil {
			t.Fatalf("expected failed attachment with sanitized last_error, got %+v", reloadedAtt)
		}
		if strings.Contains(*reloadedAtt.LastError, accessToken) || strings.Contains(*reloadedAtt.LastError, appSecret) {
			t.Fatalf("attachment last_error leaked secret: %q", *reloadedAtt.LastError)
		}

		if !reloadedConv.AIPaused ||
			reloadedConv.AIPauseReason == nil ||
			*reloadedConv.AIPauseReason != services.PreTurnReasonMediaAttachmentFailed ||
			reloadedConv.AIPausedAt == nil {
			t.Fatalf("expected conversation ai_paused=true reason=%q, got paused=%t reason=%v paused_at=%v",
				services.PreTurnReasonMediaAttachmentFailed, reloadedConv.AIPaused, reloadedConv.AIPauseReason, reloadedConv.AIPausedAt)
		}

		if len(turnLogs) != 1 {
			t.Fatalf("expected 1 ai_turn_logs entry, got %d (%+v)", len(turnLogs), turnLogs)
		}
		logEntry := turnLogs[0]
		if logEntry.Outcome != models.AITurnLogOutcomeHandoffHuman ||
			logEntry.Reason == nil || *logEntry.Reason != services.PreTurnReasonMediaAttachmentFailed ||
			logEntry.TotalTokens == nil || *logEntry.TotalTokens != 0 ||
			logEntry.PrimaryPromptTokens == nil || *logEntry.PrimaryPromptTokens != 0 ||
			logEntry.PrimaryCompletionTokens == nil || *logEntry.PrimaryCompletionTokens != 0 ||
			logEntry.TriggerMessageID == nil || *logEntry.TriggerMessageID != dlJobs[0].Job.MessageID ||
			logEntry.ResponseMessageID == nil {
			t.Fatalf("unexpected attachment_failed_fallback turn log: %+v", logEntry)
		}

		var foundNote, foundHandoffOut bool
		for _, m := range convMsgs {
			if m.Direction == models.MessageDirectionInternalNote &&
				m.SenderType == models.MessageSenderTypeSystem &&
				m.ChannelMetadata.V["ai_handoff"] == true &&
				m.ChannelMetadata.V["reason"] == services.PreTurnReasonMediaAttachmentFailed {
				foundNote = true
			}
			if m.ID == *logEntry.ResponseMessageID &&
				m.Direction == models.MessageDirectionOutbound &&
				m.SenderType == models.MessageSenderTypeAgent &&
				m.Body == handoffMsg &&
				m.DeliveryStatus == models.MessageDeliveryStatusPending {
				foundHandoffOut = true
			}
		}
		if !foundNote || !foundHandoffOut {
			t.Fatalf("expected system internal note and outbound handoff message, got msgs=%+v", convMsgs)
		}

		queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
		queued.AssertPushed(func(pushed queuetest.Job[jobs.SendOutgoingMessageJob]) bool {
			return pushed.Job.TenantID == fix.tenantID &&
				pushed.Job.TenantUUID == fix.tenantUUID &&
				pushed.Job.MessageID == *logEntry.ResponseMessageID
		})
		broadcasts.AssertBroadcastedTimes[ws.InternalNote](1)
		broadcasts.AssertBroadcasted(func(ev ws.ConversationUpdated, _ broadcasttest.Broadcast) bool {
			return ev.ConversationUUID == fix.conversation.UUID
		})
	})

	t.Run("DownloadWhatsAppMediaJob does not re-enqueue when media_policy is not analyze_with_ai or supports_vision is false", func(t *testing.T) {
		t.Setenv("APP_ENV", "testing")

		pngBytes := webtest.FakeImage("attachment", "skip.png", 4, 4).Content
		const mediaID = "wa-media-int004-noreenqueue"

		var mediaSrv *httptest.Server
		mediaSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v21.0/" + mediaID:
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"messaging_product": "whatsapp",
					"id":                mediaID,
					"url":               mediaSrv.URL + "/cdn/" + mediaID,
					"mime_type":         "image/png",
					"file_size":         len(pngBytes),
				})
			case "/cdn/" + mediaID:
				w.Header().Set("Content-Type", "image/png")
				_, _ = w.Write(pngBytes)
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(mediaSrv.Close)

		reg := inbox.NewRegistry()
		if err := reg.Register(inbox.NewWhatsAppDriver(inbox.WithWhatsAppBaseURL(mediaSrv.URL))); err != nil {
			t.Fatalf("register whatsapp driver: %v", err)
		}
		prevResolver := int003ResolveChannelDriver
		int003ResolveChannelDriver = reg.Driver
		t.Cleanup(func() { int003ResolveChannelDriver = prevResolver })

		cases := []struct {
			name           string
			mediaPolicy    string
			supportsVision bool
		}{
			{name: "handoff_human_vision_true", mediaPolicy: models.AIProfileMediaPolicyHandoffHuman, supportsVision: true},
			{name: "ask_text_vision_true", mediaPolicy: models.AIProfileMediaPolicyAskText, supportsVision: true},
			{name: "analyze_with_ai_vision_false", mediaPolicy: models.AIProfileMediaPolicyAnalyzeWithAI, supportsVision: false},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				client := newAIIngestionTestClient(t,
					laraveltest.Env(map[string]string{
						"WHATSAPP_MEDIA_ALLOWED_HOSTS": "127.0.0.1",
						"MAX_ATTACHMENT_BYTES":         "1048576",
					}),
				)
				ctx := client.Context()
				store, err := services.NewLocalMediaStorage(t.TempDir())
				if err != nil {
					t.Fatalf("NewLocalMediaStorage: %v", err)
				}
				mediaCfg := appconfig.MediaFrom(ctx)
				mediaCfg.Disk = models.AttachmentStorageDiskLocal
				mediaCfg.Storage = store

				fix := seedAIIngestionFixture(t, ctx, aiIngestionFixtureOpts{
					slug:               "int004-nore-" + tc.name,
					mediaIngestion:     models.InboxMediaIngestionStore,
					mediaPolicy:        tc.mediaPolicy,
					supportsVision:     tc.supportsVision,
					assignDefaultAgent: true,
				})

				var (
					msg models.Message
					att models.Attachment
				)
				if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
					msg = models.Message{
						TenantID:       fix.tenantID,
						UUID:           str.UUID7(),
						ConversationID: fix.conversation.ID,
						Direction:      models.MessageDirectionInbound,
						SenderType:     models.MessageSenderTypeContact,
						Body:           "[image]",
						DeliveryStatus: models.MessageDeliveryStatusSent,
					}
					if err := model.Create(txCtx, &msg); err != nil {
						return err
					}
					extID := mediaID
					att = models.Attachment{
						TenantID:         fix.tenantID,
						UUID:             str.UUID7(),
						ConversationID:   fix.conversation.ID,
						MessageID:        msg.ID,
						StorageDisk:      models.AttachmentStorageDiskLocal,
						StoragePath:      "",
						OriginalFilename: "skip.png",
						MimeType:         "image/png",
						SizeBytes:        0,
						ExternalMediaID:  &extID,
						Status:           models.AttachmentStatusPending,
					}
					return model.Create(txCtx, &att)
				}); err != nil {
					t.Fatalf("seed pending attachment: %v", err)
				}

				queued := queuetest.New(client)
				_ = broadcasttest.New(client)
				client.Attempt(jobs.DownloadWhatsAppMediaJob{
					TenantID:        fix.tenantID,
					TenantUUID:      fix.tenantUUID,
					AttachmentID:    att.ID,
					AttachmentUUID:  att.UUID,
					InboxID:         fix.inbox.ID,
					InboxUUID:       fix.inbox.UUID,
					ConversationID:  fix.conversation.ID,
					MessageID:       msg.ID,
					ExternalMediaID: mediaID,
				}).AssertSucceeded()

				queued.AssertPushedTimes[jobs.ProcessAITurnJob](0)
			})
		}
	})
}
