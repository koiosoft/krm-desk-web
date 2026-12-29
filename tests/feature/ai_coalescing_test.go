package feature_test

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	_ "unsafe" // required for go:linkname hooks into app/jobs test seam variables

	laravel "go.laravel.com"
	"go.laravel.com/broadcasttest"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/bootstrap"
	"app/inbox"
	"app/jobs"
	"app/llm"
	"app/middleware"
	"app/models"
	"app/services"
)

//go:linkname int005OverrideLLMRegistry app/jobs.overrideLLMRegistry
var int005OverrideLLMRegistry *llm.Registry

type stubCoalescingLLMDriver struct {
	mu       sync.Mutex
	requests []llm.ChatRequest
	fn       func(ctx context.Context, req llm.ChatRequest) (llm.ChatResponse, error)
}

func (d *stubCoalescingLLMDriver) Driver() string {
	return models.AIProviderDriverOpenAICompatible
}

func (d *stubCoalescingLLMDriver) ChatCompletion(ctx context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
	d.mu.Lock()
	d.requests = append(d.requests, req)
	d.mu.Unlock()

	return d.fn(ctx, req)
}

func (d *stubCoalescingLLMDriver) Embed(ctx context.Context, req llm.EmbedRequest) (llm.EmbedResponse, error) {
	return llm.EmbedResponse{}, fmt.Errorf("stubCoalescingLLMDriver.Embed not implemented")
}

func (d *stubCoalescingLLMDriver) snapshotRequests() []llm.ChatRequest {
	d.mu.Lock()
	defer d.mu.Unlock()

	out := make([]llm.ChatRequest, len(d.requests))
	copy(out, d.requests)
	return out
}

type stubCoalescingChannelDriver struct {
	mu      sync.Mutex
	channel string
	sent    []inbox.OutboundMessage
}

func (d *stubCoalescingChannelDriver) Channel() string {
	return d.channel
}

func (d *stubCoalescingChannelDriver) Send(_ context.Context, msg inbox.OutboundMessage) (inbox.SendResult, error) {
	d.mu.Lock()
	d.sent = append(d.sent, msg)
	seq := len(d.sent)
	d.mu.Unlock()

	extID := fmt.Sprintf("wamid.out.int005.%d", seq)
	return inbox.SendResult{
		Channel:           d.channel,
		ExternalMessageID: &extID,
		ChannelMetadata: map[string]any{
			"driver": d.channel,
		},
	}, nil
}

func (d *stubCoalescingChannelDriver) snapshotSent() []inbox.OutboundMessage {
	d.mu.Lock()
	defer d.mu.Unlock()

	out := make([]inbox.OutboundMessage, len(d.sent))
	copy(out, d.sent)
	return out
}

type aiCoalescingFixture struct {
	tenantID     int64
	tenantUUID   string
	user         models.User
	aiAgent      models.Agent
	provider     models.AIProvider
	primaryModel models.AIModel
	profile      models.AIProfile
	inbox        models.Inbox
	contact      models.Contact
	conversation models.Conversation
}

func resolveAICoalescingTestAdminURL(t *testing.T) string {
	t.Helper()

	if u := strings.TrimSpace(os.Getenv("DATABASE_URL")); u != "" {
		return u
	}

	env := config.ReadTestingEnv(config.Root())
	if u := strings.TrimSpace(env.String("DB_TEST_URL", "")); u != "" {
		return u
	}
	if u := strings.TrimSpace(env.String("DATABASE_URL", "")); u != "" {
		return u
	}

	t.Fatal("AI coalescing integration test requires DATABASE_URL or DB_TEST_URL")
	return ""
}

func createDisposableAICoalescingDB(t *testing.T, adminURL string) string {
	t.Helper()

	u, err := url.Parse(adminURL)
	if err != nil {
		t.Fatalf("parse admin database URL: %v", err)
	}

	baseName := strings.TrimPrefix(u.Path, "/")
	if baseName == "" {
		baseName = "krm_desk"
	}
	dbName := fmt.Sprintf("%s_ai_coalesce_%d", baseName, time.Now().UnixNano())
	u.Path = "/" + dbName
	disposableURL := u.String()

	if err := db.CreateDatabase(t.Context(), db.Config{URL: disposableURL}, postgres.Driver); err != nil {
		t.Fatalf("create disposable database %q: %v", dbName, err)
	}

	serverURL := *u
	serverURL.Path = "/postgres"

	t.Cleanup(func() {
		adminConn, err := db.Open(db.Config{URL: serverURL.String(), MaxConnections: 1}, postgres.Driver)
		if err != nil {
			t.Errorf("open admin connection for cleanup: %v", err)
			return
		}
		defer func() { _ = adminConn.Close() }()

		dropSQL := "DROP DATABASE IF EXISTS " + adminConn.Dialect().Quote(dbName) + " WITH (FORCE)"
		if _, err := adminConn.Exec(context.Background(), dropSQL); err != nil {
			t.Errorf("drop disposable database %q: %v", dbName, err)
		}
	})

	return disposableURL
}

func newAICoalescingTestClient(t *testing.T) *laraveltest.Client {
	t.Helper()

	adminURL := resolveAICoalescingTestAdminURL(t)
	disposableURL := createDisposableAICoalescingDB(t, adminURL)
	appKey := crypt.GenerateKey(crypt.AES256CBC)

	// Boot without RefreshDatabase against a disposable database and isolated
	// database queue so delayed ProcessAITurnJob scheduling and queue:work
	// honor client.TravelTo / date.Now(ctx) without touching Redis DB 0.
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"APP_KEY":              appKey,
		"APP_CIPHER":           "AES-256-CBC",
		"BCRYPT_ROUNDS":        "4",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"DATABASE_URL":         disposableURL,
		"DB_READ_HOSTS":        "",
		"FEATURE_STORE":        "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "database",
		"SEARCH_ENGINE":        "database",
		"SESSION_DRIVER":       "memory",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	}))

	ctx := client.Context()
	allMigrations, err := laravel.Migrations(bootstrap.Options())
	if err != nil {
		t.Fatalf("collect migrations: %v", err)
	}
	if _, err := (db.Migrator{DB: db.From(ctx), Migrations: allMigrations}).Migrate(ctx); err != nil {
		t.Fatalf("migrate disposable ai coalescing database: %v", err)
	}

	return client
}

func installAICoalescingStubs(
	t *testing.T,
	replyFn func(ctx context.Context, req llm.ChatRequest) (llm.ChatResponse, error),
) (*stubCoalescingLLMDriver, *stubCoalescingChannelDriver) {
	t.Helper()

	llmStub := &stubCoalescingLLMDriver{fn: replyFn}
	llmReg := llm.NewRegistry()
	if err := llmReg.Register(llmStub); err != nil {
		t.Fatalf("register stub llm driver: %v", err)
	}
	prevLLMReg := int005OverrideLLMRegistry
	int005OverrideLLMRegistry = llmReg
	t.Cleanup(func() { int005OverrideLLMRegistry = prevLLMReg })

	channelStub := &stubCoalescingChannelDriver{channel: models.InboxChannelWhatsApp}
	inboxReg := inbox.NewRegistry()
	if err := inboxReg.Register(channelStub); err != nil {
		t.Fatalf("register stub whatsapp driver: %v", err)
	}
	prevChannelResolver := int003ResolveChannelDriver
	int003ResolveChannelDriver = inboxReg.Driver
	t.Cleanup(func() { int003ResolveChannelDriver = prevChannelResolver })

	return llmStub, channelStub
}

func seedAICoalescingFixture(
	t *testing.T,
	ctx context.Context,
	slug string,
	coalesceWindowMS int,
	coalesceOverrideMS *int,
) aiCoalescingFixture {
	t.Helper()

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
	`, "AI Coalescing Tenant "+slug, "ai-coalesce-"+slug)
	if err != nil {
		t.Fatalf("insert tenant %s: %v", slug, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	userID, err := db.SelectOne[int64](ctx, `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES (?, ?, 'hash', NOW(), NOW())
		RETURNING id
	`, "Operator "+slug, fmt.Sprintf("ai-coalesce-%s@example.test", slug))
	if err != nil {
		t.Fatalf("insert user %s: %v", slug, err)
	}

	user, err := model.Query[models.User]().WhereEq("id", userID).First(ctx)
	if err != nil {
		t.Fatalf("load user %s: %v", slug, err)
	}

	encAPIKey, err := crypt.EncryptString(ctx, "sk-coalesce-secret-"+slug)
	if err != nil {
		t.Fatalf("encrypt api key: %v", err)
	}

	fix := aiCoalescingFixture{
		tenantID:   tenantRow.ID,
		tenantUUID: tenantRow.UUID,
		user:       user,
	}

	if err := (services.TenantContext{}).WithTenantTx(ctx, tenantRow.ID, userID, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
			VALUES (?, ?, 'admin', 'online', NOW(), NOW())
		`, tenantRow.ID, userID); err != nil {
			return fmt.Errorf("create tenant_user: %w", err)
		}

		aiAgent := models.Agent{
			TenantID:    tenantRow.ID,
			UUID:        str.UUID7(),
			Kind:        models.AgentKindAI,
			DisplayName: "Sofia Coalesce " + slug,
			IsActive:    true,
		}
		if err := model.Create(txCtx, &aiAgent); err != nil {
			return fmt.Errorf("create ai agent: %w", err)
		}
		fix.aiAgent = aiAgent

		provider := models.AIProvider{
			TenantID:        tenantRow.ID,
			Name:            "OpenRouter " + slug,
			Driver:          models.AIProviderDriverOpenAICompatible,
			BaseURL:         "https://openrouter.example.test/api/v1",
			EncryptedAPIKey: &encAPIKey,
			IsActive:        true,
		}
		if err := model.Create(txCtx, &provider); err != nil {
			return fmt.Errorf("create ai provider: %v", err)
		}
		fix.provider = provider

		aiModel := models.AIModel{
			TenantID:     tenantRow.ID,
			AIProviderID: provider.ID,
			Name:         "Primary Model " + slug,
			ModelSlug:    "openai/gpt-4o-mini",
			CreditTier:   models.AIModelCreditTier1x,
			IsActive:     true,
		}
		if err := model.Create(txCtx, &aiModel); err != nil {
			return fmt.Errorf("create ai model: %w", err)
		}
		fix.primaryModel = aiModel

		profile := models.AIProfile{
			TenantID:         tenantRow.ID,
			Name:             "Profile " + slug,
			SystemPrompt:     "You are a concise support assistant.",
			PrimaryModelID:   aiModel.ID,
			CoalesceWindowMS: coalesceWindowMS,
			HistoryLimit:     20,
			MediaPolicy:      models.AIProfileMediaPolicyHandoffHuman,
			IsActive:         true,
		}
		if err := model.Create(txCtx, &profile); err != nil {
			return fmt.Errorf("create ai profile: %w", err)
		}
		fix.profile = profile

		overrides := map[string]any{}
		if coalesceOverrideMS != nil {
			overrides["coalesce_window_ms"] = *coalesceOverrideMS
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

		inb := models.Inbox{
			TenantID:         tenantRow.ID,
			UUID:             str.UUID7(),
			Name:             "WhatsApp " + slug,
			Channel:          models.InboxChannelWhatsApp,
			MediaIngestion:   models.InboxMediaIngestionStore,
			DefaultAIAgentID: &aiAgent.ID,
			IsActive:         true,
		}
		if _, err := inbox.PrepareCreateWhatsApp(txCtx, &inb, inbox.WhatsAppConfig{
			PhoneNumberID: "100200300400",
			AccessToken:   "wa-access-token-" + slug,
			VerifyToken:   "verify-" + slug,
			WABAID:        "900800700600",
			APIVersion:    "v21.0",
			AppSecret:     "wa-app-secret-" + slug,
		}); err != nil {
			return fmt.Errorf("prepare whatsapp inbox: %w", err)
		}
		if err := model.Create(txCtx, &inb); err != nil {
			return fmt.Errorf("create inbox: %w", err)
		}
		fix.inbox = inb

		phone := "+15550001234"
		contact := models.Contact{
			TenantID: tenantRow.ID,
			UUID:     str.UUID7(),
			Name:     "Contact " + slug,
			Phone:    &phone,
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
		if err := model.Create(txCtx, &conv); err != nil {
			return fmt.Errorf("create conversation: %w", err)
		}
		fix.conversation = conv

		return nil
	}); err != nil {
		t.Fatalf("seed ai coalescing fixture %s: %v", slug, err)
	}

	return fix
}

func loadCoalescingMessages(t *testing.T, ctx context.Context, tenantID, conversationID int64) []models.Message {
	t.Helper()

	var msgs []models.Message
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		var err error
		msgs, err = model.Query[models.Message]().
			WhereEq("tenant_id", tenantID).
			WhereEq("conversation_id", conversationID).
			OrderBy("id").
			Get(txCtx)
		return err
	}); err != nil {
		t.Fatalf("load messages: %v", err)
	}

	return msgs
}

func loadCoalescingTurnLogs(t *testing.T, ctx context.Context, tenantID, conversationID int64) []models.AITurnLog {
	t.Helper()

	var logs []models.AITurnLog
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		var err error
		logs, err = model.Query[models.AITurnLog]().
			WhereEq("tenant_id", tenantID).
			WhereEq("conversation_id", conversationID).
			OrderBy("id").
			Get(txCtx)
		return err
	}); err != nil {
		t.Fatalf("load ai_turn_logs: %v", err)
	}

	return logs
}

func loadQueuedJobAvailability(t *testing.T, ctx context.Context) []time.Time {
	t.Helper()

	rows, err := db.Select[time.Time](ctx, `
		SELECT available_at
		FROM jobs
		WHERE payload LIKE '%ProcessAITurnJob%'
		ORDER BY id
	`)
	if err != nil {
		t.Fatalf("query queued jobs available_at: %v", err)
	}

	return rows
}

func TestAICoalescing(t *testing.T) {
	t.Run("staggered inbound burst absorbs earlier triggers and invokes generation only on latest trigger", func(t *testing.T) {
		client := newAICoalescingTestClient(t)
		ctx := client.Context()

		const generatedReply = "Order #4821 is out for delivery today."
		llmStub, channelStub := installAICoalescingStubs(t, func(_ context.Context, _ llm.ChatRequest) (llm.ChatResponse, error) {
			return llm.ChatResponse{
				Content:      generatedReply,
				Model:        "openai/gpt-4o-mini",
				FinishReason: "stop",
				Usage: llm.TokenUsage{
					PromptTokens:     42,
					CompletionTokens: 11,
					TotalTokens:      53,
				},
			}, nil
		})

		fix := seedAICoalescingFixture(t, ctx, "staggered", 3000, nil)
		_ = broadcasttest.New(client)
		t0 := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)

		burst := []struct {
			offset time.Duration
			wamid  string
			body   string
		}{
			{offset: 0, wamid: "wamid.int005-stagger-1", body: "Hi, I have a question"},
			{offset: 400 * time.Millisecond, wamid: "wamid.int005-stagger-2", body: "My order number is #4821"},
			{offset: 900 * time.Millisecond, wamid: "wamid.int005-stagger-3", body: "Can you check shipping status?"},
		}

		for _, item := range burst {
			at := t0.Add(item.offset)
			client.TravelTo(at)
			wamid := item.wamid
			if err := (jobs.ProcessIncomingMessageJob{
				TenantID:          fix.tenantID,
				TenantUUID:        fix.tenantUUID,
				InboxID:           fix.inbox.ID,
				ConversationID:    fix.conversation.ID,
				ExternalMessageID: &wamid,
				Body:              item.body,
				EventTime:         &at,
			}).Handle(ctx); err != nil {
				t.Fatalf("ProcessIncomingMessageJob(%s): %v", item.wamid, err)
			}
		}

		client.AssertDatabaseCount("jobs", 3)
		client.AssertDatabaseCount("failed_jobs", 0)

		avail := loadQueuedJobAvailability(t, ctx)
		wantAvail := []time.Time{
			t0.Add(3000 * time.Millisecond),
			t0.Add(3400 * time.Millisecond),
			t0.Add(3900 * time.Millisecond),
		}
		for i := range wantAvail {
			if !avail[i].UTC().Equal(wantAvail[i]) {
				t.Fatalf("job[%d] available_at = %v, want %v", i, avail[i].UTC(), wantAvail[i])
			}
		}

		// Before the earliest coalesce window expires, queue:work must not fire any job.
		client.TravelTo(t0.Add(2900 * time.Millisecond))
		client.Command("queue:work --stop-when-empty").AssertSuccessful()
		client.AssertDatabaseCount("jobs", 3)
		if reqs := llmStub.snapshotRequests(); len(reqs) != 0 {
			t.Fatalf("llm calls before window expiry = %d, want 0", len(reqs))
		}
		if logs := loadCoalescingTurnLogs(t, ctx, fix.tenantID, fix.conversation.ID); len(logs) != 0 {
			t.Fatalf("ai_turn_logs before window expiry = %d, want 0", len(logs))
		}

		// Trigger #1 becomes due at t0+3000ms: absorbed stale without invoking LLM or creating logs.
		client.TravelTo(t0.Add(3000 * time.Millisecond))
		client.Command("queue:work --stop-when-empty").AssertSuccessful()
		client.AssertDatabaseCount("jobs", 2)
		client.AssertDatabaseCount("failed_jobs", 0)
		if reqs := llmStub.snapshotRequests(); len(reqs) != 0 {
			t.Fatalf("llm calls after trigger #1 = %d, want 0", len(reqs))
		}
		if logs := loadCoalescingTurnLogs(t, ctx, fix.tenantID, fix.conversation.ID); len(logs) != 0 {
			t.Fatalf("ai_turn_logs after trigger #1 = %d, want 0", len(logs))
		}
		if msgs := loadCoalescingMessages(t, ctx, fix.tenantID, fix.conversation.ID); len(msgs) != 3 {
			t.Fatalf("messages after trigger #1 = %d, want 3 inbound only", len(msgs))
		}

		// Trigger #2 becomes due at t0+3400ms: absorbed stale without invoking LLM or creating logs.
		client.TravelTo(t0.Add(3400 * time.Millisecond))
		client.Command("queue:work --stop-when-empty").AssertSuccessful()
		client.AssertDatabaseCount("jobs", 1)
		client.AssertDatabaseCount("failed_jobs", 0)
		if reqs := llmStub.snapshotRequests(); len(reqs) != 0 {
			t.Fatalf("llm calls after trigger #2 = %d, want 0", len(reqs))
		}
		if logs := loadCoalescingTurnLogs(t, ctx, fix.tenantID, fix.conversation.ID); len(logs) != 0 {
			t.Fatalf("ai_turn_logs after trigger #2 = %d, want 0", len(logs))
		}
		if msgs := loadCoalescingMessages(t, ctx, fix.tenantID, fix.conversation.ID); len(msgs) != 3 {
			t.Fatalf("messages after trigger #2 = %d, want 3 inbound only", len(msgs))
		}

		// Trigger #3 becomes due at t0+3900ms: only latest eligible trigger invokes generation
		// and persists the AI response + ai_turn_logs row.
		turnAt := t0.Add(3900 * time.Millisecond)
		client.TravelTo(turnAt)
		client.Command("queue:work --stop-when-empty").AssertSuccessful()
		client.AssertDatabaseCount("jobs", 0)
		client.AssertDatabaseCount("failed_jobs", 0)

		reqs := llmStub.snapshotRequests()
		if len(reqs) != 1 {
			t.Fatalf("llm calls after trigger #3 = %d, want 1", len(reqs))
		}
		if len(reqs[0].Messages) != 3 {
			t.Fatalf("llm request messages = %d, want 3 burst messages", len(reqs[0].Messages))
		}
		for i, item := range burst {
			if reqs[0].Messages[i].Role != llm.RoleUser || reqs[0].Messages[i].Content != item.body {
				t.Fatalf("llm message[%d] = %+v, want role=%q content=%q", i, reqs[0].Messages[i], llm.RoleUser, item.body)
			}
		}

		msgs := loadCoalescingMessages(t, ctx, fix.tenantID, fix.conversation.ID)
		if len(msgs) != 4 {
			t.Fatalf("total messages = %d, want 4 (3 inbound + 1 AI response)", len(msgs))
		}
		latestInbound := msgs[2]
		aiResponse := msgs[3]
		if aiResponse.Direction != models.MessageDirectionOutbound ||
			aiResponse.SenderType != models.MessageSenderTypeAgent ||
			aiResponse.SenderAgentID == nil || *aiResponse.SenderAgentID != fix.aiAgent.ID ||
			aiResponse.Body != generatedReply ||
			aiResponse.DeliveryStatus != models.MessageDeliveryStatusSent {
			t.Fatalf("unexpected persisted AI response message: %+v", aiResponse)
		}

		sent := channelStub.snapshotSent()
		if len(sent) != 1 || sent[0].Message.ID != aiResponse.ID || sent[0].Message.Body != generatedReply {
			t.Fatalf("unexpected channel driver deliveries: %+v", sent)
		}

		logs := loadCoalescingTurnLogs(t, ctx, fix.tenantID, fix.conversation.ID)
		if len(logs) != 1 {
			t.Fatalf("ai_turn_logs count = %d, want 1", len(logs))
		}
		turnLog := logs[0]
		if turnLog.Outcome != models.AITurnLogOutcomeSent ||
			turnLog.TriggerMessageID == nil || *turnLog.TriggerMessageID != latestInbound.ID ||
			turnLog.ResponseMessageID == nil || *turnLog.ResponseMessageID != aiResponse.ID ||
			turnLog.AgentID == nil || *turnLog.AgentID != fix.aiAgent.ID ||
			turnLog.AIProfileID == nil || *turnLog.AIProfileID != fix.profile.ID ||
			turnLog.PrimaryModelID == nil || *turnLog.PrimaryModelID != fix.primaryModel.ID ||
			turnLog.TotalTokens == nil || *turnLog.TotalTokens != 53 ||
			!turnLog.CreatedAt.UTC().Equal(turnAt) {
			t.Fatalf("unexpected persisted ai_turn_logs row: %+v", turnLog)
		}
	})

	t.Run("simultaneous due burst and direct earlier ProcessAITurnJob triggers absorb stale without generation", func(t *testing.T) {
		client := newAICoalescingTestClient(t)
		ctx := client.Context()

		const generatedReply = "Combined response for the latest message."
		llmStub, channelStub := installAICoalescingStubs(t, func(_ context.Context, _ llm.ChatRequest) (llm.ChatResponse, error) {
			return llm.ChatResponse{
				Content:      generatedReply,
				Model:        "openai/gpt-4o-mini",
				FinishReason: "stop",
				Usage: llm.TokenUsage{
					PromptTokens:     30,
					CompletionTokens: 9,
					TotalTokens:      39,
				},
			}, nil
		})

		overrideMS := 2000
		fix := seedAICoalescingFixture(t, ctx, "simultaneous", 4000, &overrideMS)
		_ = broadcasttest.New(client)
		t1 := time.Date(2026, 12, 27, 15, 10, 0, 0, time.UTC)

		// Include two messages at the exact same frozen timestamp (t1+250ms) to
		// verify deterministic coalescing tie-breaking by id > trigger_message_id.
		burst := []struct {
			at    time.Time
			extID string
			body  string
		}{
			{at: t1, extID: "sim-int005-1", body: "First burst message"},
			{at: t1.Add(250 * time.Millisecond), extID: "sim-int005-2", body: "Second burst message"},
			{at: t1.Add(250 * time.Millisecond), extID: "sim-int005-3", body: "Third burst message"},
		}

		for _, item := range burst {
			client.TravelTo(item.at)
			client.WithoutRedirects().
				ActingAs(&fix.user).
				WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenantID}).
				PostJSON("/conversations/"+fix.conversation.UUID+"/simulate-inbound", map[string]any{
					"body":                item.body,
					"external_message_id": item.extID,
				}).
				AssertStatus(http.StatusAccepted)
		}

		client.AssertDatabaseCount("jobs", 3)
		avail := loadQueuedJobAvailability(t, ctx)
		wantAvail := []time.Time{
			t1.Add(2000 * time.Millisecond),
			t1.Add(2250 * time.Millisecond),
			t1.Add(2250 * time.Millisecond),
		}
		for i := range wantAvail {
			if !avail[i].UTC().Equal(wantAvail[i]) {
				t.Fatalf("job[%d] available_at = %v, want %v", i, avail[i].UTC(), wantAvail[i])
			}
		}

		msgs := loadCoalescingMessages(t, ctx, fix.tenantID, fix.conversation.ID)
		if len(msgs) != 3 {
			t.Fatalf("inbound messages = %d, want 3", len(msgs))
		}

		// Directly executing earlier triggers returns nil (absorbed stale) with 0 LLM calls.
		for i, earlier := range msgs[:2] {
			err := (jobs.ProcessAITurnJob{
				TenantID:         fix.tenantID,
				TenantUUID:       fix.tenantUUID,
				ConversationID:   fix.conversation.ID,
				ConversationUUID: fix.conversation.UUID,
				TriggerMessageID: earlier.ID,
				EnqueuedAt:       burst[i].at,
			}).Handle(ctx)
			if err != nil {
				t.Fatalf("direct Handle for earlier trigger[%d] (id=%d) returned error: %v", i, earlier.ID, err)
			}
		}
		if reqs := llmStub.snapshotRequests(); len(reqs) != 0 {
			t.Fatalf("llm calls after direct stale Handle calls = %d, want 0", len(reqs))
		}
		if logs := loadCoalescingTurnLogs(t, ctx, fix.tenantID, fix.conversation.ID); len(logs) != 0 {
			t.Fatalf("ai_turn_logs after direct stale Handle calls = %d, want 0", len(logs))
		}

		// Advance clock past all queued coalescing delays so all 3 jobs are due at once.
		client.TravelTo(t1.Add(2500 * time.Millisecond))
		client.Command("queue:work --stop-when-empty").AssertSuccessful()
		client.AssertDatabaseCount("jobs", 0)
		client.AssertDatabaseCount("failed_jobs", 0)

		reqs := llmStub.snapshotRequests()
		if len(reqs) != 1 {
			t.Fatalf("llm calls after draining simultaneous due burst = %d, want 1", len(reqs))
		}
		if len(reqs[0].Messages) != 3 {
			t.Fatalf("llm request messages = %d, want 3", len(reqs[0].Messages))
		}
		for i, item := range burst {
			if reqs[0].Messages[i].Content != item.body {
				t.Fatalf("llm message[%d] body = %q, want %q", i, reqs[0].Messages[i].Content, item.body)
			}
		}

		allMsgs := loadCoalescingMessages(t, ctx, fix.tenantID, fix.conversation.ID)
		if len(allMsgs) != 4 {
			t.Fatalf("total messages = %d, want 4", len(allMsgs))
		}
		latestInbound := allMsgs[2]
		aiResponse := allMsgs[3]
		if aiResponse.Direction != models.MessageDirectionOutbound ||
			aiResponse.SenderType != models.MessageSenderTypeAgent ||
			aiResponse.Body != generatedReply ||
			aiResponse.DeliveryStatus != models.MessageDeliveryStatusSent {
			t.Fatalf("unexpected persisted AI response: %+v", aiResponse)
		}

		sent := channelStub.snapshotSent()
		if len(sent) != 1 || sent[0].Message.ID != aiResponse.ID {
			t.Fatalf("unexpected channel driver deliveries: %+v", sent)
		}

		logs := loadCoalescingTurnLogs(t, ctx, fix.tenantID, fix.conversation.ID)
		if len(logs) != 1 {
			t.Fatalf("ai_turn_logs count = %d, want 1", len(logs))
		}
		if logs[0].Outcome != models.AITurnLogOutcomeSent ||
			logs[0].TriggerMessageID == nil || *logs[0].TriggerMessageID != latestInbound.ID ||
			logs[0].ResponseMessageID == nil || *logs[0].ResponseMessageID != aiResponse.ID {
			t.Fatalf("unexpected ai_turn_logs row: %+v", logs[0])
		}
	})
}
