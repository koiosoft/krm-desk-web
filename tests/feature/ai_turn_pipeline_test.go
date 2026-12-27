package feature_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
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
	"go.laravel.com/queue"
	"go.laravel.com/queuetest"
	"go.laravel.com/str"

	"app/bootstrap"
	"app/inbox"
	"app/jobs"
	"app/llm"
	"app/models"
	"app/services"
	"app/ws"
)

//go:linkname int006OverrideLLMClient app/jobs.overrideLLMClient
var int006OverrideLLMClient *http.Client

type aiPipelineFixtureOpts struct {
	slug                string
	mediaPolicy         string
	supportsVision      bool
	jevEnabled          bool
	jevFallbackAction   string
	handoffMessage      *string
	mediaHandoffMessage *string
	mediaAskTextMessage *string
	primaryBaseURL      string
	decisionBaseURL     string
	withAttachment      bool
}

type aiPipelineFixture struct {
	tenantID         int64
	tenantUUID       string
	userID           int64
	aiAgent          models.Agent
	primaryProvider  models.AIProvider
	decisionProvider *models.AIProvider
	primaryModel     models.AIModel
	decisionModel    *models.AIModel
	profile          models.AIProfile
	inbox            models.Inbox
	contact          models.Contact
	conversation     models.Conversation
	triggerMessage   models.Message
	attachment       *models.Attachment
}

type aiPipelineSpyPush struct {
	queueName  string
	payload    string
	inTx       bool
	verifiedOK bool
}

type aiPipelineSpyQueueDriver struct {
	mu      sync.Mutex
	pushes  []aiPipelineSpyPush
	onPush  func(ctx context.Context, payload string) (bool, error)
	failErr error
}

func (d *aiPipelineSpyQueueDriver) Push(ctx context.Context, queueName string, payload []byte, _ time.Duration) error {
	payloadStr := string(payload)
	inTx := db.InTransaction(ctx)

	verifiedOK := true
	var hookErr error
	if d.onPush != nil {
		verifiedOK, hookErr = d.onPush(ctx, payloadStr)
	}

	d.mu.Lock()
	d.pushes = append(d.pushes, aiPipelineSpyPush{
		queueName:  queueName,
		payload:    payloadStr,
		inTx:       inTx,
		verifiedOK: verifiedOK,
	})
	d.mu.Unlock()

	if hookErr != nil {
		return hookErr
	}
	if d.failErr != nil {
		return d.failErr
	}

	return nil
}

func (d *aiPipelineSpyQueueDriver) Reserve(context.Context, []string) (queue.Reserved, error) {
	return nil, nil
}

func (d *aiPipelineSpyQueueDriver) Clear(context.Context, string) (int64, error) {
	return 0, nil
}

func (d *aiPipelineSpyQueueDriver) snapshot() []aiPipelineSpyPush {
	d.mu.Lock()
	defer d.mu.Unlock()

	out := make([]aiPipelineSpyPush, len(d.pushes))
	copy(out, d.pushes)
	return out
}

func resolveAIPipelineTestAdminURL(t *testing.T) string {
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

	t.Fatal("AI turn pipeline test requires DATABASE_URL or DB_TEST_URL")
	return ""
}

func createDisposableAIPipelineDB(t *testing.T, adminURL string) string {
	t.Helper()

	u, err := url.Parse(adminURL)
	if err != nil {
		t.Fatalf("parse admin database URL: %v", err)
	}

	baseName := strings.TrimPrefix(u.Path, "/")
	if baseName == "" {
		baseName = "krm_desk"
	}
	dbName := fmt.Sprintf("%s_ai_pipeline_%d", baseName, time.Now().UnixNano())
	u.Path = "/" + dbName
	disposableURL := u.String()

	if err := db.CreateDatabase(t.Context(), db.Config{URL: disposableURL}, postgres.Driver); err != nil {
		t.Fatalf("create disposable database %q: %v", dbName, err)
	}

	serverURL := *u
	serverURL.Path = "/postgres"

	// Register DROP DATABASE cleanup before booting laraveltest.New so LIFO cleanup
	// closes the application's DB pool first.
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

func newAIPipelineTestClient(t *testing.T, extraEnv map[string]string, extraOpts ...laraveltest.Option) (*laraveltest.Client, string) {
	t.Helper()

	adminURL := resolveAIPipelineTestAdminURL(t)
	disposableURL := createDisposableAIPipelineDB(t, adminURL)
	appKey := crypt.GenerateKey(crypt.AES256CBC)

	envMap := map[string]string{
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
		"QUEUE_CONNECTION":     "sync",
		"SEARCH_ENGINE":        "database",
		"SESSION_DRIVER":       "memory",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	}
	for k, v := range extraEnv {
		envMap[k] = v
	}

	opts := append([]laraveltest.Option{laraveltest.Env(envMap)}, extraOpts...)
	client := laraveltest.New(t, bootstrap.Options(), opts...)

	ctx := client.Context()
	allMigrations, err := laravel.Migrations(bootstrap.Options())
	if err != nil {
		t.Fatalf("collect migrations: %v", err)
	}
	if _, err := (db.Migrator{DB: db.From(ctx), Migrations: allMigrations}).Migrate(ctx); err != nil {
		t.Fatalf("migrate disposable ai pipeline database: %v", err)
	}

	return client, disposableURL
}

func openAIPipelineObserverDB(t *testing.T, dbURL string) *db.DB {
	t.Helper()

	conn, err := db.Open(db.Config{URL: dbURL, MaxConnections: 2}, postgres.Driver)
	if err != nil {
		t.Fatalf("open observer db: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	return conn
}

func installOfflineLLMHTTPFixtures(
	t *testing.T,
	primaryHandler http.HandlerFunc,
	decisionHandler http.HandlerFunc,
) (*httptest.Server, *httptest.Server) {
	t.Helper()

	primarySrv := httptest.NewTLSServer(primaryHandler)
	t.Cleanup(primarySrv.Close)

	if decisionHandler == nil {
		decisionHandler = func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "unexpected decision call", http.StatusInternalServerError)
		}
	}
	decisionSrv := httptest.NewServer(decisionHandler)
	t.Cleanup(decisionSrv.Close)

	reg := llm.NewRegistry()
	if err := reg.RegisterFactory(models.AIProviderDriverOpenAICompatible, func(c *http.Client) llm.LLMDriver {
		return llm.NewOpenAICompatibleDriver(c, llm.WithDestinationOptions(
			llm.WithTestServerURL(primarySrv.URL),
			llm.WithTestServerURL(decisionSrv.URL),
		))
	}); err != nil {
		t.Fatalf("reg.RegisterFactory: %v", err)
	}

	prevReg := int005OverrideLLMRegistry
	prevClient := int006OverrideLLMClient
	int005OverrideLLMRegistry = reg
	int006OverrideLLMClient = primarySrv.Client()
	t.Cleanup(func() {
		int005OverrideLLMRegistry = prevReg
		int006OverrideLLMClient = prevClient
	})

	return primarySrv, decisionSrv
}

func writeOpenAIChatSuccess(w http.ResponseWriter, modelSlug, content string, promptTok, compTok int) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{
		"id": "chatcmpl-test",
		"model": %q,
		"choices": [{
			"index": 0,
			"finish_reason": "stop",
			"message": {"role": "assistant", "content": %q}
		}],
		"usage": {
			"prompt_tokens": %d,
			"completion_tokens": %d,
			"total_tokens": %d
		}
	}`, modelSlug, content, promptTok, compTok, promptTok+compTok)
}

func seedAIPipelineFixture(t *testing.T, ctx context.Context, now time.Time, opts aiPipelineFixtureOpts) aiPipelineFixture {
	t.Helper()

	if opts.mediaPolicy == "" {
		opts.mediaPolicy = models.AIProfileMediaPolicyHandoffHuman
	}
	if opts.jevFallbackAction == "" {
		opts.jevFallbackAction = models.AIProfileJEVFallbackActionHandoffHuman
	}
	if opts.primaryBaseURL == "" {
		opts.primaryBaseURL = "https://primary.example.test/v1"
	}
	if opts.decisionBaseURL == "" {
		opts.decisionBaseURL = "https://decision.example.test/v1"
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
	`, "AI Pipeline Tenant "+opts.slug, "ai-pipe-"+opts.slug)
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
	`, "Operator "+opts.slug, fmt.Sprintf("ai-pipe-%s@example.test", opts.slug))
	if err != nil {
		t.Fatalf("insert user %s: %v", opts.slug, err)
	}

	encPrimaryKey, err := crypt.EncryptString(ctx, "sk-primary-secret-token")
	if err != nil {
		t.Fatalf("encrypt primary key: %v", err)
	}
	encDecisionKey, err := crypt.EncryptString(ctx, "sk-decision-secret-token")
	if err != nil {
		t.Fatalf("encrypt decision key: %v", err)
	}

	fix := aiPipelineFixture{
		tenantID:   tenantRow.ID,
		tenantUUID: tenantRow.UUID,
		userID:     userID,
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
			DisplayName: "Sofia Pipeline " + opts.slug,
			IsActive:    true,
		}
		if err := model.Create(txCtx, &aiAgent); err != nil {
			return fmt.Errorf("create ai agent: %w", err)
		}
		fix.aiAgent = aiAgent

		primaryProvider := models.AIProvider{
			TenantID:        tenantRow.ID,
			Name:            "Primary Provider " + opts.slug,
			Driver:          models.AIProviderDriverOpenAICompatible,
			BaseURL:         opts.primaryBaseURL,
			EncryptedAPIKey: &encPrimaryKey,
			IsActive:        true,
		}
		if err := model.Create(txCtx, &primaryProvider); err != nil {
			return fmt.Errorf("create primary provider: %w", err)
		}
		fix.primaryProvider = primaryProvider

		primaryModel := models.AIModel{
			TenantID:       tenantRow.ID,
			AIProviderID:   primaryProvider.ID,
			Name:           "Primary 5x " + opts.slug,
			ModelSlug:      "openai/gpt-4o",
			SupportsVision: opts.supportsVision,
			CreditTier:     models.AIModelCreditTier5x,
			IsActive:       true,
		}
		if err := model.Create(txCtx, &primaryModel); err != nil {
			return fmt.Errorf("create primary model: %w", err)
		}
		fix.primaryModel = primaryModel

		var decisionModelID *int64
		if opts.jevEnabled {
			decisionProvider := models.AIProvider{
				TenantID:        tenantRow.ID,
				Name:            "Decision Provider " + opts.slug,
				Driver:          models.AIProviderDriverOpenAICompatible,
				BaseURL:         opts.decisionBaseURL,
				EncryptedAPIKey: &encDecisionKey,
				IsActive:        true,
			}
			if err := model.Create(txCtx, &decisionProvider); err != nil {
				return fmt.Errorf("create decision provider: %w", err)
			}
			fix.decisionProvider = &decisionProvider

			decisionModel := models.AIModel{
				TenantID:     tenantRow.ID,
				AIProviderID: decisionProvider.ID,
				Name:         "Decision 1x " + opts.slug,
				ModelSlug:    "openai/gpt-4o-mini",
				CreditTier:   models.AIModelCreditTier1x,
				IsActive:     true,
			}
			if err := model.Create(txCtx, &decisionModel); err != nil {
				return fmt.Errorf("create decision model: %w", err)
			}
			fix.decisionModel = &decisionModel
			decisionModelID = &decisionModel.ID
		}

		jevRules := "Never promise unapproved refunds."
		profile := models.AIProfile{
			TenantID:            tenantRow.ID,
			Name:                "Profile " + opts.slug,
			SystemPrompt:        "You are a concise customer support AI.",
			Guardrails:          db.NewJSON(map[string]any{"require_order_id": true}),
			JEVEnabled:          opts.jevEnabled,
			JEVRules:            &jevRules,
			JEVFallbackAction:   opts.jevFallbackAction,
			MediaPolicy:         opts.mediaPolicy,
			HandoffMessage:      opts.handoffMessage,
			MediaHandoffMessage: opts.mediaHandoffMessage,
			MediaAskTextMessage: opts.mediaAskTextMessage,
			CoalesceWindowMS:    models.AIProfileDefaultCoalesceWindowMS,
			HistoryLimit:        20,
			PrimaryModelID:      primaryModel.ID,
			DecisionModelID:     decisionModelID,
			IsActive:            true,
		}
		if err := model.Create(txCtx, &profile); err != nil {
			return fmt.Errorf("create ai profile: %w", err)
		}
		fix.profile = profile

		agentCfg := models.AgentAIConfig{
			TenantID:    tenantRow.ID,
			AgentID:     aiAgent.ID,
			AIProfileID: profile.ID,
			Overrides:   db.NewJSON(map[string]any{}),
		}
		if err := model.Create(txCtx, &agentCfg); err != nil {
			return fmt.Errorf("create agent ai config: %w", err)
		}

		inb := models.Inbox{
			TenantID:         tenantRow.ID,
			UUID:             str.UUID7(),
			Name:             "WhatsApp " + opts.slug,
			Channel:          models.InboxChannelWhatsApp,
			MediaIngestion:   models.InboxMediaIngestionStore,
			DefaultAIAgentID: &aiAgent.ID,
			IsActive:         true,
		}
		if _, err := inbox.PrepareCreateWhatsApp(txCtx, &inb, inbox.WhatsAppConfig{
			PhoneNumberID: "100200300400",
			AccessToken:   "wa-access-token-" + opts.slug,
			VerifyToken:   "verify-" + opts.slug,
			WABAID:        "900800700600",
			APIVersion:    "v21.0",
			AppSecret:     "wa-app-secret-" + opts.slug,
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
			Name:     "Contact " + opts.slug,
			Phone:    &phone,
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return fmt.Errorf("create contact: %w", err)
		}
		fix.contact = contact

		windowExpires := now.Add(24 * time.Hour)
		conv := models.Conversation{
			TenantID:                 tenantRow.ID,
			UUID:                     str.UUID7(),
			InboxID:                  inb.ID,
			ContactID:                contact.ID,
			Status:                   models.ConversationStatusOpen,
			InteractionType:          models.ConversationInteractionTypeDirectMessage,
			MessagingWindowExpiresAt: &windowExpires,
			ChannelMetadata:          db.NewJSON(map[string]any{}),
		}
		if err := model.Create(txCtx, &conv); err != nil {
			return fmt.Errorf("create conversation: %w", err)
		}
		fix.conversation = conv

		triggerMsg := models.Message{
			TenantID:       tenantRow.ID,
			UUID:           str.UUID7(),
			ConversationID: conv.ID,
			Direction:      models.MessageDirectionInbound,
			SenderType:     models.MessageSenderTypeContact,
			Body:           "Can you check my order?",
			DeliveryStatus: models.MessageDeliveryStatusSent,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		if opts.withAttachment {
			triggerMsg.Body = "[image]"
		}
		if err := model.Create(txCtx, &triggerMsg); err != nil {
			return fmt.Errorf("create trigger message: %w", err)
		}
		fix.triggerMessage = triggerMsg

		if opts.withAttachment {
			att := models.Attachment{
				TenantID:         tenantRow.ID,
				UUID:             str.UUID7(),
				ConversationID:   conv.ID,
				MessageID:        triggerMsg.ID,
				StorageDisk:      models.AttachmentStorageDiskLocal,
				StoragePath:      fmt.Sprintf("tenants/%d/conversations/%d/photo.png", tenantRow.ID, conv.ID),
				OriginalFilename: "photo.png",
				MimeType:         "image/png",
				SizeBytes:        256,
				Status:           models.AttachmentStatusReady,
			}
			if err := model.Create(txCtx, &att); err != nil {
				return fmt.Errorf("create attachment: %w", err)
			}
			fix.attachment = &att
		}

		return nil
	}); err != nil {
		t.Fatalf("seed ai pipeline fixture %s: %v", opts.slug, err)
	}

	return fix
}

func loadPipelineState(t *testing.T, ctx context.Context, tenantID, conversationID int64) (models.Conversation, []models.Message, []models.AITurnLog) {
	t.Helper()

	var (
		conv models.Conversation
		msgs []models.Message
		logs []models.AITurnLog
	)
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		var err error
		conv, err = model.Query[models.Conversation]().
			WhereEq("tenant_id", tenantID).
			WhereEq("id", conversationID).
			First(txCtx)
		if err != nil {
			return err
		}
		msgs, err = model.Query[models.Message]().
			WhereEq("tenant_id", tenantID).
			WhereEq("conversation_id", conversationID).
			OrderBy("id").
			Get(txCtx)
		if err != nil {
			return err
		}
		logs, err = model.Query[models.AITurnLog]().
			WhereEq("tenant_id", tenantID).
			WhereEq("conversation_id", conversationID).
			OrderBy("id").
			Get(txCtx)
		return err
	}); err != nil {
		t.Fatalf("load pipeline state: %v", err)
	}

	return conv, msgs, logs
}

func assertTurnLogAppendOnly(t *testing.T, ctx context.Context, tenantID int64, entry models.AITurnLog) {
	t.Helper()

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		mutated := entry
		mutated.Outcome = models.AITurnLogOutcomeError
		if err := model.Save(txCtx, &mutated); !errors.Is(err, models.ErrAITurnLogImmutable) {
			return fmt.Errorf("model.Save = %v, want ErrAITurnLogImmutable", err)
		}
		if err := model.Update(txCtx, &entry, db.Values{"outcome": models.AITurnLogOutcomeError}); !errors.Is(err, models.ErrAITurnLogImmutable) {
			return fmt.Errorf("model.Update = %v, want ErrAITurnLogImmutable", err)
		}
		if err := model.Delete(txCtx, &entry); !errors.Is(err, models.ErrAITurnLogImmutable) {
			return fmt.Errorf("model.Delete = %v, want ErrAITurnLogImmutable", err)
		}
		return nil
	}); err != nil {
		t.Fatalf("assertTurnLogAppendOnly: %v", err)
	}
}

func assertZeroTokenAndLatencyMetrics(t *testing.T, logEntry models.AITurnLog) {
	t.Helper()

	if logEntry.PrimaryPromptTokens == nil || *logEntry.PrimaryPromptTokens != 0 ||
		logEntry.PrimaryCompletionTokens == nil || *logEntry.PrimaryCompletionTokens != 0 ||
		logEntry.TotalTokens == nil || *logEntry.TotalTokens != 0 ||
		logEntry.PrimaryLatencyMS == nil || *logEntry.PrimaryLatencyMS != 0 ||
		logEntry.TotalLatencyMS == nil || *logEntry.TotalLatencyMS != 0 {
		t.Fatalf("expected zero token/latency metrics, got %+v", logEntry)
	}
}

func queryObserverOpenTxAndLocks(ctx context.Context, observerDB *db.DB) (int, int, error) {
	var openTxCount int
	if err := observerDB.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM pg_stat_activity
		WHERE datname = current_database()
		  AND pid <> pg_backend_pid()
		  AND state LIKE 'idle in transaction%'
	`).Scan(&openTxCount); err != nil {
		return 0, 0, fmt.Errorf("query pg_stat_activity: %w", err)
	}

	var lockCount int
	if err := observerDB.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM pg_locks l
		JOIN pg_class c ON c.oid = l.relation
		WHERE c.relname IN ('conversations', 'messages', 'ai_turn_logs')
		  AND l.pid <> pg_backend_pid()
	`).Scan(&lockCount); err != nil {
		return 0, 0, fmt.Errorf("query pg_locks: %w", err)
	}

	return openTxCount, lockCount, nil
}

func TestAITurnPipeline(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 15, 30, 0, 0, time.UTC)

	t.Run("INT006 zero-token pre-turn decisions (handoff_human, ask_text, vision-disabled fallback)", func(t *testing.T) {
		t.Run("handoff_human with optional media_handoff_message", func(t *testing.T) {
			client, _ := newAIPipelineTestClient(t, nil)
			client.TravelTo(t0)
			ctx := client.Context()

			var driverCalls atomic.Int32
			primarySrv, decisionSrv := installOfflineLLMHTTPFixtures(t,
				func(w http.ResponseWriter, _ *http.Request) {
					driverCalls.Add(1)
					writeOpenAIChatSuccess(w, "openai/gpt-4o", "unexpected", 1, 1)
				},
				func(w http.ResponseWriter, _ *http.Request) {
					driverCalls.Add(1)
					writeOpenAIChatSuccess(w, "openai/gpt-4o-mini", `{"verdict":"APPROVE","reason":"ok"}`, 1, 1)
				},
			)

			handoffMsg := "A human agent is reviewing your attachment now."
			fix := seedAIPipelineFixture(t, ctx, t0, aiPipelineFixtureOpts{
				slug:                "int006-handoff-opt",
				mediaPolicy:         models.AIProfileMediaPolicyHandoffHuman,
				mediaHandoffMessage: &handoffMsg,
				primaryBaseURL:      primarySrv.URL + "/v1",
				decisionBaseURL:     decisionSrv.URL + "/v1",
				withAttachment:      true,
			})

			queued := queuetest.New(client)
			broadcasts := broadcasttest.New(client)

			err := (jobs.ProcessAITurnJob{
				TenantID:         fix.tenantID,
				TenantUUID:       fix.tenantUUID,
				ConversationID:   fix.conversation.ID,
				ConversationUUID: fix.conversation.UUID,
				TriggerMessageID: fix.triggerMessage.ID,
				EnqueuedAt:       t0,
			}).Handle(ctx)
			if err != nil {
				t.Fatalf("Handle handoff_human: %v", err)
			}

			if driverCalls.Load() != 0 {
				t.Fatalf("expected 0 driver HTTP calls, got %d", driverCalls.Load())
			}

			conv, msgs, logs := loadPipelineState(t, ctx, fix.tenantID, fix.conversation.ID)
			if !conv.AIPaused || conv.AIPausedAt == nil || conv.AIPauseReason == nil || *conv.AIPauseReason != services.PreTurnReasonMediaHandoffHuman {
				t.Fatalf("expected ai_paused=true reason=%q, got %+v", services.PreTurnReasonMediaHandoffHuman, conv)
			}
			if len(msgs) != 3 {
				t.Fatalf("expected 3 messages (inbound + system note + optional handoff outbound), got %d (%+v)", len(msgs), msgs)
			}

			note := msgs[1]
			outMsg := msgs[2]
			if note.Direction != models.MessageDirectionInternalNote ||
				note.SenderType != models.MessageSenderTypeSystem ||
				note.SenderAgentID != nil ||
				note.ChannelMetadata.V["ai_handoff"] != true ||
				note.ChannelMetadata.V["reason"] != services.PreTurnReasonMediaHandoffHuman {
				t.Fatalf("unexpected handoff system note: %+v", note)
			}
			if outMsg.Direction != models.MessageDirectionOutbound ||
				outMsg.SenderType != models.MessageSenderTypeAgent ||
				outMsg.SenderAgentID == nil || *outMsg.SenderAgentID != fix.aiAgent.ID ||
				outMsg.Body != handoffMsg ||
				outMsg.DeliveryStatus != models.MessageDeliveryStatusPending {
				t.Fatalf("unexpected optional outgoing handoff message: %+v", outMsg)
			}

			if len(logs) != 1 {
				t.Fatalf("expected 1 ai_turn_logs row, got %d", len(logs))
			}
			logEntry := logs[0]
			if logEntry.Outcome != models.AITurnLogOutcomeHandoffHuman ||
				logEntry.TriggerMessageID == nil || *logEntry.TriggerMessageID != fix.triggerMessage.ID ||
				logEntry.ResponseMessageID == nil || *logEntry.ResponseMessageID != outMsg.ID ||
				logEntry.RetryCount != 0 ||
				logEntry.Reason == nil || *logEntry.Reason != services.PreTurnReasonMediaHandoffHuman {
				t.Fatalf("unexpected handoff_human turn log: %+v", logEntry)
			}
			assertZeroTokenAndLatencyMetrics(t, logEntry)
			assertTurnLogAppendOnly(t, ctx, fix.tenantID, logEntry)

			queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
			broadcasts.AssertBroadcastedTimes[ws.InternalNote](1)
			broadcasts.AssertBroadcastedTimes[ws.ConversationUpdated](1)
		})

		t.Run("handoff_human without optional outgoing message", func(t *testing.T) {
			client, _ := newAIPipelineTestClient(t, nil)
			client.TravelTo(t0)
			ctx := client.Context()

			var driverCalls atomic.Int32
			primarySrv, decisionSrv := installOfflineLLMHTTPFixtures(t,
				func(w http.ResponseWriter, _ *http.Request) { driverCalls.Add(1); http.Error(w, "unexpected", 500) },
				nil,
			)

			fix := seedAIPipelineFixture(t, ctx, t0, aiPipelineFixtureOpts{
				slug:            "int006-handoff-no-opt",
				mediaPolicy:     models.AIProfileMediaPolicyHandoffHuman,
				primaryBaseURL:  primarySrv.URL + "/v1",
				decisionBaseURL: decisionSrv.URL + "/v1",
				withAttachment:  true,
			})

			queued := queuetest.New(client)
			broadcasts := broadcasttest.New(client)

			err := (jobs.ProcessAITurnJob{
				TenantID:         fix.tenantID,
				TenantUUID:       fix.tenantUUID,
				ConversationID:   fix.conversation.ID,
				ConversationUUID: fix.conversation.UUID,
				TriggerMessageID: fix.triggerMessage.ID,
				EnqueuedAt:       t0,
			}).Handle(ctx)
			if err != nil {
				t.Fatalf("Handle handoff_human without optional msg: %v", err)
			}

			if driverCalls.Load() != 0 {
				t.Fatalf("expected 0 driver calls, got %d", driverCalls.Load())
			}

			conv, msgs, logs := loadPipelineState(t, ctx, fix.tenantID, fix.conversation.ID)
			if !conv.AIPaused {
				t.Fatal("expected ai_paused=true")
			}
			if len(msgs) != 2 || msgs[1].Direction != models.MessageDirectionInternalNote {
				t.Fatalf("expected inbound + system note only (no outbound msg), got %+v", msgs)
			}
			if len(logs) != 1 || logs[0].Outcome != models.AITurnLogOutcomeHandoffHuman || logs[0].ResponseMessageID != nil {
				t.Fatalf("unexpected turn log: %+v", logs)
			}
			assertZeroTokenAndLatencyMetrics(t, logs[0])
			assertTurnLogAppendOnly(t, ctx, fix.tenantID, logs[0])

			queued.AssertNothingPushed()
			broadcasts.AssertBroadcastedTimes[ws.InternalNote](1)
			broadcasts.AssertBroadcastedTimes[ws.ConversationUpdated](1)
		})

		t.Run("ask_text with optional message and without optional message", func(t *testing.T) {
			cases := []struct {
				name       string
				askTextMsg *string
			}{
				{
					name:       "with_optional_message",
					askTextMsg: new("Please describe what is in the image using text."),
				},
				{
					name:       "without_optional_message",
					askTextMsg: nil,
				},
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					client, _ := newAIPipelineTestClient(t, nil)
					client.TravelTo(t0)
					ctx := client.Context()

					var driverCalls atomic.Int32
					primarySrv, decisionSrv := installOfflineLLMHTTPFixtures(t,
						func(w http.ResponseWriter, _ *http.Request) { driverCalls.Add(1); http.Error(w, "unexpected", 500) },
						nil,
					)

					fix := seedAIPipelineFixture(t, ctx, t0, aiPipelineFixtureOpts{
						slug:                "int006-ask-" + tc.name,
						mediaPolicy:         models.AIProfileMediaPolicyAskText,
						mediaAskTextMessage: tc.askTextMsg,
						primaryBaseURL:      primarySrv.URL + "/v1",
						decisionBaseURL:     decisionSrv.URL + "/v1",
						withAttachment:      true,
					})

					queued := queuetest.New(client)
					broadcasts := broadcasttest.New(client)

					err := (jobs.ProcessAITurnJob{
						TenantID:         fix.tenantID,
						TenantUUID:       fix.tenantUUID,
						ConversationID:   fix.conversation.ID,
						ConversationUUID: fix.conversation.UUID,
						TriggerMessageID: fix.triggerMessage.ID,
						EnqueuedAt:       t0,
					}).Handle(ctx)
					if err != nil {
						t.Fatalf("Handle ask_text: %v", err)
					}

					if driverCalls.Load() != 0 {
						t.Fatalf("expected 0 driver calls, got %d", driverCalls.Load())
					}

					conv, msgs, logs := loadPipelineState(t, ctx, fix.tenantID, fix.conversation.ID)
					if conv.AIPaused || conv.AIPausedAt != nil || conv.AIPauseReason != nil {
						t.Fatalf("ask_text must not pause AI: %+v", conv)
					}
					if len(logs) != 1 || logs[0].Outcome != models.AITurnLogOutcomeAskText ||
						logs[0].Reason == nil || *logs[0].Reason != services.PreTurnReasonMediaAskText {
						t.Fatalf("unexpected ask_text turn log: %+v", logs)
					}
					assertZeroTokenAndLatencyMetrics(t, logs[0])
					assertTurnLogAppendOnly(t, ctx, fix.tenantID, logs[0])

					if tc.askTextMsg != nil {
						if len(msgs) != 2 || msgs[1].Direction != models.MessageDirectionOutbound ||
							msgs[1].Body != *tc.askTextMsg || logs[0].ResponseMessageID == nil || *logs[0].ResponseMessageID != msgs[1].ID {
							t.Fatalf("expected optional ask_text outbound message, got msgs=%+v log=%+v", msgs, logs[0])
						}
						queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
					} else {
						if len(msgs) != 1 || logs[0].ResponseMessageID != nil {
							t.Fatalf("expected no outbound message or system note, got msgs=%+v log=%+v", msgs, logs[0])
						}
						queued.AssertNothingPushed()
					}
					broadcasts.AssertNothingBroadcasted()
				})
			}
		})

		t.Run("vision-disabled fallback under analyze_with_ai", func(t *testing.T) {
			client, _ := newAIPipelineTestClient(t, nil)
			client.TravelTo(t0)
			ctx := client.Context()

			var driverCalls atomic.Int32
			primarySrv, decisionSrv := installOfflineLLMHTTPFixtures(t,
				func(w http.ResponseWriter, _ *http.Request) { driverCalls.Add(1); http.Error(w, "unexpected", 500) },
				nil,
			)

			handoffMsg := "Passing this image to a human specialist."
			fix := seedAIPipelineFixture(t, ctx, t0, aiPipelineFixtureOpts{
				slug:                "int006-vision-disabled",
				mediaPolicy:         models.AIProfileMediaPolicyAnalyzeWithAI,
				supportsVision:      false,
				mediaHandoffMessage: &handoffMsg,
				primaryBaseURL:      primarySrv.URL + "/v1",
				decisionBaseURL:     decisionSrv.URL + "/v1",
				withAttachment:      true,
			})

			queued := queuetest.New(client)
			broadcasts := broadcasttest.New(client)

			err := (jobs.ProcessAITurnJob{
				TenantID:         fix.tenantID,
				TenantUUID:       fix.tenantUUID,
				ConversationID:   fix.conversation.ID,
				ConversationUUID: fix.conversation.UUID,
				TriggerMessageID: fix.triggerMessage.ID,
				EnqueuedAt:       t0,
			}).Handle(ctx)
			if err != nil {
				t.Fatalf("Handle vision-disabled fallback: %v", err)
			}

			if driverCalls.Load() != 0 {
				t.Fatalf("expected 0 driver calls, got %d", driverCalls.Load())
			}

			conv, msgs, logs := loadPipelineState(t, ctx, fix.tenantID, fix.conversation.ID)
			if !conv.AIPaused || conv.AIPauseReason == nil || *conv.AIPauseReason != services.PreTurnReasonMediaVisionUnsupported {
				t.Fatalf("expected ai_paused=true reason=%q, got %+v", services.PreTurnReasonMediaVisionUnsupported, conv)
			}
			if len(msgs) != 3 ||
				msgs[1].Direction != models.MessageDirectionInternalNote ||
				msgs[1].ChannelMetadata.V["reason"] != services.PreTurnReasonMediaVisionUnsupported ||
				msgs[2].Direction != models.MessageDirectionOutbound ||
				msgs[2].Body != handoffMsg {
				t.Fatalf("unexpected vision-disabled messages: %+v", msgs)
			}
			if len(logs) != 1 || logs[0].Outcome != models.AITurnLogOutcomeHandoffHuman ||
				logs[0].ResponseMessageID == nil || *logs[0].ResponseMessageID != msgs[2].ID ||
				logs[0].Reason == nil || *logs[0].Reason != services.PreTurnReasonMediaVisionUnsupported {
				t.Fatalf("unexpected vision-disabled turn log: %+v", logs)
			}
			assertZeroTokenAndLatencyMetrics(t, logs[0])
			assertTurnLogAppendOnly(t, ctx, fix.tenantID, logs[0])

			queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
			broadcasts.AssertBroadcastedTimes[ws.InternalNote](1)
			broadcasts.AssertBroadcastedTimes[ws.ConversationUpdated](1)
		})
	})

	t.Run("INT007 JEV verdicts, retry bounding, credit tiers, telemetry, and sanitized fallback/error handling", func(t *testing.T) {
		t.Run("APPROVE verdict", func(t *testing.T) {
			client, _ := newAIPipelineTestClient(t, nil)
			client.TravelTo(t0)
			ctx := client.Context()

			var primaryCalls, decisionCalls atomic.Int32
			primarySrv, decisionSrv := installOfflineLLMHTTPFixtures(t,
				func(w http.ResponseWriter, r *http.Request) {
					primaryCalls.Add(1)
					if r.Header.Get("Authorization") != "Bearer sk-primary-secret-token" {
						http.Error(w, "missing primary auth", http.StatusUnauthorized)
						return
					}
					client.Travel(120 * time.Millisecond)
					writeOpenAIChatSuccess(w, "openai/gpt-4o", "Approved primary answer for your order.", 40, 10)
				},
				func(w http.ResponseWriter, r *http.Request) {
					decisionCalls.Add(1)
					if r.Header.Get("Authorization") != "Bearer sk-decision-secret-token" {
						http.Error(w, "missing decision auth", http.StatusUnauthorized)
						return
					}
					client.Travel(45 * time.Millisecond)
					writeOpenAIChatSuccess(w, "openai/gpt-4o-mini", `{"verdict":"APPROVE","reason":"Accurate","fused_message":null,"retry_feedback":null}`, 15, 5)
				},
			)

			fix := seedAIPipelineFixture(t, ctx, t0, aiPipelineFixtureOpts{
				slug:            "int007-approve",
				jevEnabled:      true,
				primaryBaseURL:  primarySrv.URL + "/v1",
				decisionBaseURL: decisionSrv.URL + "/v1",
			})

			queued := queuetest.New(client)
			broadcasts := broadcasttest.New(client)

			err := (jobs.ProcessAITurnJob{
				TenantID:         fix.tenantID,
				TenantUUID:       fix.tenantUUID,
				ConversationID:   fix.conversation.ID,
				ConversationUUID: fix.conversation.UUID,
				TriggerMessageID: fix.triggerMessage.ID,
				EnqueuedAt:       t0,
			}).Handle(ctx)
			if err != nil {
				t.Fatalf("Handle APPROVE: %v", err)
			}

			if primaryCalls.Load() != 1 || decisionCalls.Load() != 1 {
				t.Fatalf("calls primary=%d decision=%d, want 1/1", primaryCalls.Load(), decisionCalls.Load())
			}

			conv, msgs, logs := loadPipelineState(t, ctx, fix.tenantID, fix.conversation.ID)
			if conv.AIPaused {
				t.Fatal("APPROVE must not pause AI")
			}
			if len(msgs) != 2 || msgs[1].Body != "Approved primary answer for your order." {
				t.Fatalf("unexpected persisted messages: %+v", msgs)
			}
			if len(logs) != 1 {
				t.Fatalf("expected 1 turn log, got %d", len(logs))
			}
			l := logs[0]
			if l.Outcome != models.AITurnLogOutcomeSent ||
				l.JEVVerdict == nil || *l.JEVVerdict != string(services.JEVVerdictApprove) ||
				l.RetryCount != 0 ||
				l.ResponseMessageID == nil || *l.ResponseMessageID != msgs[1].ID ||
				l.PrimaryCreditTier == nil || *l.PrimaryCreditTier != models.AIModelCreditTier5x ||
				l.DecisionCreditTier == nil || *l.DecisionCreditTier != models.AIModelCreditTier1x ||
				l.PrimaryPromptTokens == nil || *l.PrimaryPromptTokens != 40 ||
				l.PrimaryCompletionTokens == nil || *l.PrimaryCompletionTokens != 10 ||
				l.DecisionPromptTokens == nil || *l.DecisionPromptTokens != 15 ||
				l.DecisionCompletionTokens == nil || *l.DecisionCompletionTokens != 5 ||
				l.TotalTokens == nil || *l.TotalTokens != 70 ||
				l.PrimaryLatencyMS == nil || *l.PrimaryLatencyMS != 120 ||
				l.DecisionLatencyMS == nil || *l.DecisionLatencyMS != 45 ||
				l.TotalLatencyMS == nil || *l.TotalLatencyMS != 165 ||
				l.LastError != nil {
				t.Fatalf("unexpected APPROVE turn log: %+v", l)
			}

			queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
			broadcasts.AssertNothingBroadcasted()
		})

		t.Run("CLARIFY verdict persists fused_message", func(t *testing.T) {
			client, _ := newAIPipelineTestClient(t, nil)
			client.TravelTo(t0)
			ctx := client.Context()

			var primaryCalls, decisionCalls atomic.Int32
			primarySrv, decisionSrv := installOfflineLLMHTTPFixtures(t,
				func(w http.ResponseWriter, _ *http.Request) {
					primaryCalls.Add(1)
					client.Travel(100 * time.Millisecond)
					writeOpenAIChatSuccess(w, "openai/gpt-4o", "Vague initial draft.", 30, 8)
				},
				func(w http.ResponseWriter, _ *http.Request) {
					decisionCalls.Add(1)
					client.Travel(50 * time.Millisecond)
					writeOpenAIChatSuccess(w, "openai/gpt-4o-mini", `{"verdict":"CLARIFY","reason":"Need order ID","fused_message":"Could you share your order ID so I can check?","retry_feedback":null}`, 20, 12)
				},
			)

			fix := seedAIPipelineFixture(t, ctx, t0, aiPipelineFixtureOpts{
				slug:            "int007-clarify",
				jevEnabled:      true,
				primaryBaseURL:  primarySrv.URL + "/v1",
				decisionBaseURL: decisionSrv.URL + "/v1",
			})

			queued := queuetest.New(client)
			err := (jobs.ProcessAITurnJob{
				TenantID:         fix.tenantID,
				TenantUUID:       fix.tenantUUID,
				ConversationID:   fix.conversation.ID,
				ConversationUUID: fix.conversation.UUID,
				TriggerMessageID: fix.triggerMessage.ID,
				EnqueuedAt:       t0,
			}).Handle(ctx)
			if err != nil {
				t.Fatalf("Handle CLARIFY: %v", err)
			}

			if primaryCalls.Load() != 1 || decisionCalls.Load() != 1 {
				t.Fatalf("calls primary=%d decision=%d, want 1/1", primaryCalls.Load(), decisionCalls.Load())
			}

			_, msgs, logs := loadPipelineState(t, ctx, fix.tenantID, fix.conversation.ID)
			if len(msgs) != 2 || msgs[1].Body != "Could you share your order ID so I can check?" {
				t.Fatalf("expected fused_message persisted, got %+v", msgs)
			}
			l := logs[0]
			if l.Outcome != models.AITurnLogOutcomeSent ||
				l.JEVVerdict == nil || *l.JEVVerdict != string(services.JEVVerdictClarify) ||
				l.RetryCount != 0 ||
				l.TotalTokens == nil || *l.TotalTokens != 70 ||
				l.TotalLatencyMS == nil || *l.TotalLatencyMS != 150 ||
				l.LastError != nil {
				t.Fatalf("unexpected CLARIFY turn log: %+v", l)
			}
			queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
		})

		t.Run("RETRY then APPROVE executes single regeneration and sums metrics", func(t *testing.T) {
			client, _ := newAIPipelineTestClient(t, nil)
			client.TravelTo(t0)
			ctx := client.Context()

			var primaryCalls, decisionCalls atomic.Int32
			var secondPrimaryBody string
			var secondDecisionBody string

			primarySrv, decisionSrv := installOfflineLLMHTTPFixtures(t,
				func(w http.ResponseWriter, r *http.Request) {
					n := primaryCalls.Add(1)
					raw, _ := io.ReadAll(r.Body)
					if n == 1 {
						client.Travel(80 * time.Millisecond)
						writeOpenAIChatSuccess(w, "openai/gpt-4o", "Draft 1 missing policy.", 25, 10)
						return
					}
					secondPrimaryBody = string(raw)
					client.Travel(90 * time.Millisecond)
					writeOpenAIChatSuccess(w, "openai/gpt-4o", "Draft 2 includes the 30-day policy.", 35, 15)
				},
				func(w http.ResponseWriter, r *http.Request) {
					n := decisionCalls.Add(1)
					raw, _ := io.ReadAll(r.Body)
					if n == 1 {
						client.Travel(40 * time.Millisecond)
						writeOpenAIChatSuccess(w, "openai/gpt-4o-mini", `{"verdict":"RETRY","reason":"Missing policy","fused_message":null,"retry_feedback":"Include the 30-day refund policy."}`, 18, 7)
						return
					}
					secondDecisionBody = string(raw)
					client.Travel(55 * time.Millisecond)
					writeOpenAIChatSuccess(w, "openai/gpt-4o-mini", `{"verdict":"APPROVE","reason":"Policy included","fused_message":null,"retry_feedback":null}`, 22, 8)
				},
			)

			fix := seedAIPipelineFixture(t, ctx, t0, aiPipelineFixtureOpts{
				slug:            "int007-retry-approve",
				jevEnabled:      true,
				primaryBaseURL:  primarySrv.URL + "/v1",
				decisionBaseURL: decisionSrv.URL + "/v1",
			})

			queued := queuetest.New(client)
			err := (jobs.ProcessAITurnJob{
				TenantID:         fix.tenantID,
				TenantUUID:       fix.tenantUUID,
				ConversationID:   fix.conversation.ID,
				ConversationUUID: fix.conversation.UUID,
				TriggerMessageID: fix.triggerMessage.ID,
				EnqueuedAt:       t0,
			}).Handle(ctx)
			if err != nil {
				t.Fatalf("Handle RETRY->APPROVE: %v", err)
			}

			if primaryCalls.Load() != 2 || decisionCalls.Load() != 2 {
				t.Fatalf("calls primary=%d decision=%d, want 2/2", primaryCalls.Load(), decisionCalls.Load())
			}
			if !strings.Contains(secondPrimaryBody, "Include the 30-day refund policy.") {
				t.Fatalf("expected retry_feedback in regeneration request, got %s", secondPrimaryBody)
			}
			if !strings.Contains(secondDecisionBody, "Draft 2 includes the 30-day policy.") {
				t.Fatalf("expected regenerated draft in 2nd decision request, got %s", secondDecisionBody)
			}

			_, msgs, logs := loadPipelineState(t, ctx, fix.tenantID, fix.conversation.ID)
			if len(msgs) != 2 || msgs[1].Body != "Draft 2 includes the 30-day policy." {
				t.Fatalf("expected regenerated draft persisted, got %+v", msgs)
			}
			l := logs[0]
			if l.Outcome != models.AITurnLogOutcomeSent ||
				l.JEVVerdict == nil || *l.JEVVerdict != string(services.JEVVerdictApprove) ||
				l.RetryCount != 1 ||
				l.PrimaryCreditTier == nil || *l.PrimaryCreditTier != models.AIModelCreditTier5x ||
				l.DecisionCreditTier == nil || *l.DecisionCreditTier != models.AIModelCreditTier1x ||
				l.PrimaryPromptTokens == nil || *l.PrimaryPromptTokens != 60 ||
				l.PrimaryCompletionTokens == nil || *l.PrimaryCompletionTokens != 25 ||
				l.DecisionPromptTokens == nil || *l.DecisionPromptTokens != 40 ||
				l.DecisionCompletionTokens == nil || *l.DecisionCompletionTokens != 15 ||
				l.TotalTokens == nil || *l.TotalTokens != 140 ||
				l.PrimaryLatencyMS == nil || *l.PrimaryLatencyMS != 170 ||
				l.DecisionLatencyMS == nil || *l.DecisionLatencyMS != 95 ||
				l.TotalLatencyMS == nil || *l.TotalLatencyMS != 265 ||
				l.LastError != nil {
				t.Fatalf("unexpected RETRY->APPROVE turn log: %+v", l)
			}
			queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
		})

		t.Run("repeated RETRY bounds regeneration to 1 and falls back to fallback_handoff", func(t *testing.T) {
			client, _ := newAIPipelineTestClient(t, nil)
			client.TravelTo(t0)
			ctx := client.Context()

			var primaryCalls, decisionCalls atomic.Int32
			primarySrv, decisionSrv := installOfflineLLMHTTPFixtures(t,
				func(w http.ResponseWriter, _ *http.Request) {
					primaryCalls.Add(1)
					client.Travel(60 * time.Millisecond)
					writeOpenAIChatSuccess(w, "openai/gpt-4o", "Unsafe draft.", 20, 5)
				},
				func(w http.ResponseWriter, _ *http.Request) {
					decisionCalls.Add(1)
					client.Travel(30 * time.Millisecond)
					writeOpenAIChatSuccess(w, "openai/gpt-4o-mini", `{"verdict":"RETRY","reason":"Still unsafe","fused_message":null,"retry_feedback":"Fix tone."}`, 10, 5)
				},
			)

			handoffMsg := "Handing off to a human specialist."
			fix := seedAIPipelineFixture(t, ctx, t0, aiPipelineFixtureOpts{
				slug:            "int007-repeat-retry",
				jevEnabled:      true,
				handoffMessage:  &handoffMsg,
				primaryBaseURL:  primarySrv.URL + "/v1",
				decisionBaseURL: decisionSrv.URL + "/v1",
			})

			queued := queuetest.New(client)
			broadcasts := broadcasttest.New(client)

			err := (jobs.ProcessAITurnJob{
				TenantID:         fix.tenantID,
				TenantUUID:       fix.tenantUUID,
				ConversationID:   fix.conversation.ID,
				ConversationUUID: fix.conversation.UUID,
				TriggerMessageID: fix.triggerMessage.ID,
				EnqueuedAt:       t0,
			}).Handle(ctx)
			if err != nil {
				t.Fatalf("Handle repeated RETRY: %v", err)
			}

			if primaryCalls.Load() != 2 || decisionCalls.Load() != 2 {
				t.Fatalf("calls primary=%d decision=%d, want 2/2 (at most one regeneration)", primaryCalls.Load(), decisionCalls.Load())
			}

			conv, msgs, logs := loadPipelineState(t, ctx, fix.tenantID, fix.conversation.ID)
			if !conv.AIPaused {
				t.Fatal("expected conversation ai_paused=true on repeated RETRY fallback")
			}
			if len(msgs) != 3 || msgs[1].Direction != models.MessageDirectionInternalNote || msgs[2].Body != handoffMsg {
				t.Fatalf("unexpected messages on repeated RETRY: %+v", msgs)
			}
			l := logs[0]
			if l.Outcome != models.AITurnLogOutcomeFallbackHandoff ||
				l.JEVVerdict == nil || *l.JEVVerdict != string(services.JEVVerdictRetry) ||
				l.RetryCount != 1 ||
				l.ResponseMessageID == nil || *l.ResponseMessageID != msgs[2].ID ||
				l.TotalTokens == nil || *l.TotalTokens != 80 ||
				l.TotalLatencyMS == nil || *l.TotalLatencyMS != 180 {
				t.Fatalf("unexpected repeated RETRY turn log: %+v", l)
			}
			queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
			broadcasts.AssertBroadcastedTimes[ws.InternalNote](1)
			broadcasts.AssertBroadcastedTimes[ws.ConversationUpdated](1)
		})

		t.Run("HANDOFF_HUMAN verdict", func(t *testing.T) {
			client, _ := newAIPipelineTestClient(t, nil)
			client.TravelTo(t0)
			ctx := client.Context()

			var primaryCalls, decisionCalls atomic.Int32
			primarySrv, decisionSrv := installOfflineLLMHTTPFixtures(t,
				func(w http.ResponseWriter, _ *http.Request) {
					primaryCalls.Add(1)
					client.Travel(70 * time.Millisecond)
					writeOpenAIChatSuccess(w, "openai/gpt-4o", "Draft before human handoff.", 20, 5)
				},
				func(w http.ResponseWriter, _ *http.Request) {
					decisionCalls.Add(1)
					client.Travel(35 * time.Millisecond)
					writeOpenAIChatSuccess(w, "openai/gpt-4o-mini", `{"verdict":"HANDOFF_HUMAN","reason":"Escalation requested","fused_message":null,"retry_feedback":null}`, 12, 6)
				},
			)

			handoffMsg := "A human teammate will take over shortly."
			fix := seedAIPipelineFixture(t, ctx, t0, aiPipelineFixtureOpts{
				slug:            "int007-handoff",
				jevEnabled:      true,
				handoffMessage:  &handoffMsg,
				primaryBaseURL:  primarySrv.URL + "/v1",
				decisionBaseURL: decisionSrv.URL + "/v1",
			})

			queued := queuetest.New(client)
			broadcasts := broadcasttest.New(client)

			err := (jobs.ProcessAITurnJob{
				TenantID:         fix.tenantID,
				TenantUUID:       fix.tenantUUID,
				ConversationID:   fix.conversation.ID,
				ConversationUUID: fix.conversation.UUID,
				TriggerMessageID: fix.triggerMessage.ID,
				EnqueuedAt:       t0,
			}).Handle(ctx)
			if err != nil {
				t.Fatalf("Handle HANDOFF_HUMAN: %v", err)
			}

			if primaryCalls.Load() != 1 || decisionCalls.Load() != 1 {
				t.Fatalf("calls primary=%d decision=%d, want 1/1", primaryCalls.Load(), decisionCalls.Load())
			}

			conv, msgs, logs := loadPipelineState(t, ctx, fix.tenantID, fix.conversation.ID)
			if !conv.AIPaused {
				t.Fatal("expected conversation ai_paused=true on HANDOFF_HUMAN")
			}
			if len(msgs) != 3 || msgs[1].Direction != models.MessageDirectionInternalNote || msgs[2].Body != handoffMsg {
				t.Fatalf("unexpected messages on HANDOFF_HUMAN: %+v", msgs)
			}
			l := logs[0]
			if l.Outcome != models.AITurnLogOutcomeHandoffHuman ||
				l.JEVVerdict == nil || *l.JEVVerdict != string(services.JEVVerdictHandoffHuman) ||
				l.RetryCount != 0 ||
				l.TotalTokens == nil || *l.TotalTokens != 43 ||
				l.TotalLatencyMS == nil || *l.TotalLatencyMS != 105 {
				t.Fatalf("unexpected HANDOFF_HUMAN turn log: %+v", l)
			}
			queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
			broadcasts.AssertBroadcastedTimes[ws.InternalNote](1)
			broadcasts.AssertBroadcastedTimes[ws.ConversationUpdated](1)
		})

		t.Run("configured failure fallbacks approve and handoff_human with sanitized last_error", func(t *testing.T) {
			cases := []struct {
				name           string
				fallbackAction string
				statusCode     int
				errorBody      string
				wantOutcome    string
				wantPaused     bool
				wantLastErrSub string
			}{
				{
					name:           "fallback_approve_on_upstream_500",
					fallbackAction: models.AIProfileJEVFallbackActionApprove,
					statusCode:     http.StatusBadGateway,
					errorBody:      `{"error":{"message":"upstream failure Authorization: Bearer sk-decision-secret-token tenant_id=42"}}`,
					wantOutcome:    models.AITurnLogOutcomeSent,
					wantPaused:     false,
					wantLastErrSub: "decision provider upstream error",
				},
				{
					name:           "fallback_handoff_human_on_auth_401",
					fallbackAction: models.AIProfileJEVFallbackActionHandoffHuman,
					statusCode:     http.StatusUnauthorized,
					errorBody:      `{"error":{"message":"invalid key sk-decision-secret-token tenant_id=99"}}`,
					wantOutcome:    models.AITurnLogOutcomeFallbackHandoff,
					wantPaused:     true,
					wantLastErrSub: "decision provider authentication failed",
				},
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					client, _ := newAIPipelineTestClient(t, nil)
					client.TravelTo(t0)
					ctx := client.Context()

					primarySrv, decisionSrv := installOfflineLLMHTTPFixtures(t,
						func(w http.ResponseWriter, _ *http.Request) {
							client.Travel(75 * time.Millisecond)
							writeOpenAIChatSuccess(w, "openai/gpt-4o", "Primary response draft.", 28, 12)
						},
						func(w http.ResponseWriter, _ *http.Request) {
							client.Travel(25 * time.Millisecond)
							w.WriteHeader(tc.statusCode)
							_, _ = w.Write([]byte(tc.errorBody))
						},
					)

					handoffMsg := "Escalating to human due to supervisor fallback."
					fix := seedAIPipelineFixture(t, ctx, t0, aiPipelineFixtureOpts{
						slug:              "int007-" + tc.name,
						jevEnabled:        true,
						jevFallbackAction: tc.fallbackAction,
						handoffMessage:    &handoffMsg,
						primaryBaseURL:    primarySrv.URL + "/v1",
						decisionBaseURL:   decisionSrv.URL + "/v1",
					})

					queued := queuetest.New(client)
					broadcasts := broadcasttest.New(client)

					err := (jobs.ProcessAITurnJob{
						TenantID:         fix.tenantID,
						TenantUUID:       fix.tenantUUID,
						ConversationID:   fix.conversation.ID,
						ConversationUUID: fix.conversation.UUID,
						TriggerMessageID: fix.triggerMessage.ID,
						EnqueuedAt:       t0,
					}).Handle(ctx)
					if err != nil {
						t.Fatalf("Handle %s: %v", tc.name, err)
					}

					conv, msgs, logs := loadPipelineState(t, ctx, fix.tenantID, fix.conversation.ID)
					if conv.AIPaused != tc.wantPaused {
						t.Fatalf("ai_paused = %t, want %t", conv.AIPaused, tc.wantPaused)
					}
					if len(logs) != 1 {
						t.Fatalf("expected 1 turn log, got %d", len(logs))
					}
					l := logs[0]
					if l.Outcome != tc.wantOutcome || l.JEVVerdict != nil || l.RetryCount != 0 {
						t.Fatalf("unexpected fallback turn log: %+v", l)
					}
					if l.LastError == nil || !strings.Contains(*l.LastError, tc.wantLastErrSub) {
						t.Fatalf("expected sanitized last_error containing %q, got %v", tc.wantLastErrSub, l.LastError)
					}
					if strings.Contains(*l.LastError, "sk-decision-secret-token") || strings.Contains(*l.LastError, "tenant_id") {
						t.Fatalf("last_error leaked sensitive details: %q", *l.LastError)
					}

					if tc.fallbackAction == models.AIProfileJEVFallbackActionApprove {
						if len(msgs) != 2 || msgs[1].Body != "Primary response draft." {
							t.Fatalf("expected primary draft persisted on approve fallback, got %+v", msgs)
						}
						broadcasts.AssertNothingBroadcasted()
					} else {
						if len(msgs) != 3 || msgs[1].Direction != models.MessageDirectionInternalNote || msgs[2].Body != handoffMsg {
							t.Fatalf("expected system note + handoff message on handoff fallback, got %+v", msgs)
						}
						broadcasts.AssertBroadcastedTimes[ws.InternalNote](1)
						broadcasts.AssertBroadcastedTimes[ws.ConversationUpdated](1)
					}
					queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
				})
			}
		})

		t.Run("primary provider HTTP failure records sanitized last_error without leaking credentials", func(t *testing.T) {
			client, _ := newAIPipelineTestClient(t, nil)
			client.TravelTo(t0)
			ctx := client.Context()

			primarySrv, decisionSrv := installOfflineLLMHTTPFixtures(t,
				func(w http.ResponseWriter, _ *http.Request) {
					client.Travel(40 * time.Millisecond)
					w.WriteHeader(http.StatusUnauthorized)
					_, _ = w.Write([]byte(`{"error":{"message":"bad key sk-primary-secret-token tenant_id=77"}}`))
				},
				nil,
			)

			fix := seedAIPipelineFixture(t, ctx, t0, aiPipelineFixtureOpts{
				slug:            "int007-primary-401",
				primaryBaseURL:  primarySrv.URL + "/v1",
				decisionBaseURL: decisionSrv.URL + "/v1",
			})

			queued := queuetest.New(client)
			err := (jobs.ProcessAITurnJob{
				TenantID:         fix.tenantID,
				TenantUUID:       fix.tenantUUID,
				ConversationID:   fix.conversation.ID,
				ConversationUUID: fix.conversation.UUID,
				TriggerMessageID: fix.triggerMessage.ID,
				EnqueuedAt:       t0,
			}).Handle(ctx)
			if err == nil {
				t.Fatal("expected error when primary provider returns 401")
			}
			if strings.Contains(err.Error(), "sk-primary-secret-token") {
				t.Fatalf("returned error leaked primary secret: %v", err)
			}

			_, msgs, logs := loadPipelineState(t, ctx, fix.tenantID, fix.conversation.ID)
			if len(msgs) != 1 {
				t.Fatalf("expected only inbound message on error, got %d", len(msgs))
			}
			if len(logs) != 1 || logs[0].Outcome != models.AITurnLogOutcomeError || logs[0].LastError == nil {
				t.Fatalf("unexpected primary error turn log: %+v", logs)
			}
			if !strings.Contains(*logs[0].LastError, "primary provider authentication failed") ||
				strings.Contains(*logs[0].LastError, "sk-primary-secret-token") {
				t.Fatalf("unexpected/leaking primary last_error: %q", *logs[0].LastError)
			}
			queued.AssertNothingPushed()
		})
	})

	t.Run("INT008 concurrent pause or newer inbound message while generation server is blocked yields discarded_race", func(t *testing.T) {
		cases := []struct {
			name           string
			wantRaceReason string
			mutateWhileLLM func(ctx context.Context, fix aiPipelineFixture) error
			wantMsgCount   int
		}{
			{
				name:           "conversation_paused_while_blocked",
				wantRaceReason: services.RaceReasonAIPaused,
				mutateWhileLLM: func(ctx context.Context, fix aiPipelineFixture) error {
					return (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
						now := t0.Add(500 * time.Millisecond)
						return model.Update(txCtx, &fix.conversation, db.Values{
							"ai_paused":       true,
							"ai_paused_at":    &now,
							"ai_pause_reason": "human_intervened",
						})
					})
				},
				wantMsgCount: 1,
			},
			{
				name:           "newer_inbound_message_while_blocked",
				wantRaceReason: services.RaceReasonNewerInboundMessage,
				mutateWhileLLM: func(ctx context.Context, fix aiPipelineFixture) error {
					return (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
						newer := models.Message{
							TenantID:       fix.tenantID,
							UUID:           str.UUID7(),
							ConversationID: fix.conversation.ID,
							Direction:      models.MessageDirectionInbound,
							SenderType:     models.MessageSenderTypeContact,
							Body:           "Wait, ignore my previous message!",
							DeliveryStatus: models.MessageDeliveryStatusSent,
							CreatedAt:      t0.Add(500 * time.Millisecond),
							UpdatedAt:      t0.Add(500 * time.Millisecond),
						}
						return model.Create(txCtx, &newer)
					})
				},
				wantMsgCount: 2,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				client, _ := newAIPipelineTestClient(t, nil)
				client.TravelTo(t0)
				ctx := client.Context()

				enteredPrimary := make(chan struct{})
				releasePrimary := make(chan struct{})

				primarySrv, decisionSrv := installOfflineLLMHTTPFixtures(t,
					func(w http.ResponseWriter, _ *http.Request) {
						close(enteredPrimary)
						<-releasePrimary
						writeOpenAIChatSuccess(w, "openai/gpt-4o", "Stale reply that must be discarded.", 30, 10)
					},
					nil,
				)

				fix := seedAIPipelineFixture(t, ctx, t0, aiPipelineFixtureOpts{
					slug:            "int008-" + tc.name,
					primaryBaseURL:  primarySrv.URL + "/v1",
					decisionBaseURL: decisionSrv.URL + "/v1",
				})

				queued := queuetest.New(client)
				broadcasts := broadcasttest.New(client)

				doneCh := make(chan error, 1)
				go func() {
					doneCh <- (jobs.ProcessAITurnJob{
						TenantID:         fix.tenantID,
						TenantUUID:       fix.tenantUUID,
						ConversationID:   fix.conversation.ID,
						ConversationUUID: fix.conversation.UUID,
						TriggerMessageID: fix.triggerMessage.ID,
						EnqueuedAt:       t0,
					}).Handle(ctx)
				}()

				select {
				case <-enteredPrimary:
				case <-time.After(5 * time.Second):
					t.Fatal("timed out waiting for primary HTTP server call")
				}

				if err := tc.mutateWhileLLM(ctx, fix); err != nil {
					close(releasePrimary)
					t.Fatalf("mutateWhileLLM: %v", err)
				}
				close(releasePrimary)

				if err := <-doneCh; err != nil {
					t.Fatalf("ProcessAITurnJob.Handle returned error: %v", err)
				}

				_, msgs, logs := loadPipelineState(t, ctx, fix.tenantID, fix.conversation.ID)
				if len(msgs) != tc.wantMsgCount {
					t.Fatalf("expected %d messages (no outbound AI reply), got %d (%+v)", tc.wantMsgCount, len(msgs), msgs)
				}
				for _, m := range msgs {
					if m.Direction == models.MessageDirectionOutbound {
						t.Fatalf("unexpected persisted outbound AI reply on discarded_race: %+v", m)
					}
				}

				if len(logs) != 1 {
					t.Fatalf("expected 1 turn log, got %d", len(logs))
				}
				l := logs[0]
				if l.Outcome != models.AITurnLogOutcomeDiscardedRace ||
					l.ResponseMessageID != nil ||
					l.Reason == nil || *l.Reason != tc.wantRaceReason ||
					l.TotalTokens == nil || *l.TotalTokens != 40 {
					t.Fatalf("unexpected discarded_race turn log: %+v", l)
				}

				queued.AssertNothingPushed()
				broadcasts.AssertNothingBroadcasted()
			})
		}
	})

	t.Run("INT009 zero open transactions during HTTP calls, atomic Tx2 commit, and post-commit dispatch/Reverb behavior", func(t *testing.T) {
		t.Run("no open DB tx or row locks during primary/supervisor HTTP calls and post-commit SendOutgoingMessageJob visibility", func(t *testing.T) {
			var spy *aiPipelineSpyQueueDriver
			var observerDB *db.DB
			var fix aiPipelineFixture

			spy = &aiPipelineSpyQueueDriver{
				onPush: func(pushCtx context.Context, payload string) (bool, error) {
					if !strings.Contains(payload, "SendOutgoingMessageJob") {
						return true, nil
					}
					if db.InTransaction(pushCtx) {
						return false, errors.New("SendOutgoingMessageJob dispatched inside open transaction")
					}

					var outCount, logCount int
					if err := observerDB.QueryRowContext(pushCtx, `
						SELECT
							(SELECT COUNT(*) FROM messages WHERE conversation_id = $1 AND direction = 'outbound'),
							(SELECT COUNT(*) FROM ai_turn_logs WHERE conversation_id = $1 AND outcome = 'sent' AND response_message_id IS NOT NULL)
					`, fix.conversation.ID).Scan(&outCount, &logCount); err != nil {
						return false, err
					}
					return outCount == 1 && logCount == 1, nil
				},
			}

			client, dbURL := newAIPipelineTestClient(t, nil,
				laraveltest.OptionFunc(func(_ testing.TB, opts *laravel.Options) {
					opts.QueueConnections = map[string]queue.Connection{
						"spy-ai-pipe": {Driver: spy, Queue: "default"},
					}
				}),
				laraveltest.Queue("spy-ai-pipe"),
			)
			client.TravelTo(t0)
			ctx := client.Context()
			observerDB = openAIPipelineObserverDB(t, dbURL)

			primarySrv, decisionSrv := installOfflineLLMHTTPFixtures(t,
				func(w http.ResponseWriter, _ *http.Request) {
					if db.InTransaction(ctx) {
						http.Error(w, "job ctx in transaction during primary call", http.StatusInternalServerError)
						return
					}
					openTx, locks, err := queryObserverOpenTxAndLocks(context.Background(), observerDB)
					if err != nil || openTx != 0 || locks != 0 {
						http.Error(w, fmt.Sprintf("openTx=%d locks=%d err=%v", openTx, locks, err), http.StatusInternalServerError)
						return
					}
					client.Travel(50 * time.Millisecond)
					writeOpenAIChatSuccess(w, "openai/gpt-4o", "Post-commit verified response.", 20, 10)
				},
				func(w http.ResponseWriter, _ *http.Request) {
					if db.InTransaction(ctx) {
						http.Error(w, "job ctx in transaction during supervisor call", http.StatusInternalServerError)
						return
					}
					openTx, locks, err := queryObserverOpenTxAndLocks(context.Background(), observerDB)
					if err != nil || openTx != 0 || locks != 0 {
						http.Error(w, fmt.Sprintf("openTx=%d locks=%d err=%v", openTx, locks, err), http.StatusInternalServerError)
						return
					}
					client.Travel(30 * time.Millisecond)
					writeOpenAIChatSuccess(w, "openai/gpt-4o-mini", `{"verdict":"APPROVE","reason":"Clean","fused_message":null,"retry_feedback":null}`, 10, 5)
				},
			)

			fix = seedAIPipelineFixture(t, ctx, t0, aiPipelineFixtureOpts{
				slug:            "int009-postcommit",
				jevEnabled:      true,
				primaryBaseURL:  primarySrv.URL + "/v1",
				decisionBaseURL: decisionSrv.URL + "/v1",
			})

			err := (jobs.ProcessAITurnJob{
				TenantID:         fix.tenantID,
				TenantUUID:       fix.tenantUUID,
				ConversationID:   fix.conversation.ID,
				ConversationUUID: fix.conversation.UUID,
				TriggerMessageID: fix.triggerMessage.ID,
				EnqueuedAt:       t0,
			}).Handle(ctx)
			if err != nil {
				t.Fatalf("Handle post-commit check: %v", err)
			}

			pushes := spy.snapshot()
			if len(pushes) != 1 {
				t.Fatalf("expected 1 SendOutgoingMessageJob push, got %d", len(pushes))
			}
			if pushes[0].inTx {
				t.Fatal("SendOutgoingMessageJob was pushed inside an open transaction")
			}
			if !pushes[0].verifiedOK {
				t.Fatal("outgoing message and ai_turn_logs were not both committed when SendOutgoingMessageJob was pushed")
			}
		})

		t.Run("Reverb broadcasts execute only after Tx2 commit", func(t *testing.T) {
			var observerDB *db.DB
			var fix aiPipelineFixture
			var reverbCalls atomic.Int32
			var committedBeforeAllReverbCalls atomic.Bool
			committedBeforeAllReverbCalls.Store(true)

			reverbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				reverbCalls.Add(1)

				var paused bool
				var noteCount, logCount int
				err := observerDB.QueryRowContext(context.Background(), `
					SELECT
						(SELECT ai_paused FROM conversations WHERE id = $1),
						(SELECT COUNT(*) FROM messages WHERE conversation_id = $1 AND direction = 'internal_note'),
						(SELECT COUNT(*) FROM ai_turn_logs WHERE conversation_id = $1 AND outcome = 'handoff_human')
				`, fix.conversation.ID).Scan(&paused, &noteCount, &logCount)
				if err != nil || !paused || noteCount != 1 || logCount != 1 {
					committedBeforeAllReverbCalls.Store(false)
				}

				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{}`))
			}))
			defer reverbSrv.Close()

			u, err := url.Parse(reverbSrv.URL)
			if err != nil {
				t.Fatalf("parse reverb URL: %v", err)
			}

			client, dbURL := newAIPipelineTestClient(t, map[string]string{
				"BROADCAST_CONNECTION": "reverb",
				"REVERB_APP_ID":        "1001",
				"REVERB_APP_KEY":       "test-reverb-key",
				"REVERB_APP_SECRET":    "test-reverb-secret",
				"REVERB_HOST":          u.Hostname(),
				"REVERB_PORT":          u.Port(),
				"REVERB_SCHEME":        "http",
			})
			client.TravelTo(t0)
			ctx := client.Context()
			observerDB = openAIPipelineObserverDB(t, dbURL)

			primarySrv, decisionSrv := installOfflineLLMHTTPFixtures(t,
				func(w http.ResponseWriter, _ *http.Request) {
					writeOpenAIChatSuccess(w, "openai/gpt-4o", "Draft to handoff.", 15, 5)
				},
				func(w http.ResponseWriter, _ *http.Request) {
					writeOpenAIChatSuccess(w, "openai/gpt-4o-mini", `{"verdict":"HANDOFF_HUMAN","reason":"Escalate","fused_message":null,"retry_feedback":null}`, 10, 5)
				},
			)

			fix = seedAIPipelineFixture(t, ctx, t0, aiPipelineFixtureOpts{
				slug:            "int009-reverb-commit",
				jevEnabled:      true,
				primaryBaseURL:  primarySrv.URL + "/v1",
				decisionBaseURL: decisionSrv.URL + "/v1",
			})

			err = (jobs.ProcessAITurnJob{
				TenantID:         fix.tenantID,
				TenantUUID:       fix.tenantUUID,
				ConversationID:   fix.conversation.ID,
				ConversationUUID: fix.conversation.UUID,
				TriggerMessageID: fix.triggerMessage.ID,
				EnqueuedAt:       t0,
			}).Handle(ctx)
			if err != nil {
				t.Fatalf("Handle with Reverb server: %v", err)
			}

			if reverbCalls.Load() < 2 {
				t.Fatalf("expected at least 2 Reverb broadcast HTTP calls (InternalNote + ConversationUpdated), got %d", reverbCalls.Load())
			}
			if !committedBeforeAllReverbCalls.Load() {
				t.Fatal("Tx2 state was not committed before Reverb broadcast HTTP call")
			}
		})

		t.Run("Tx2 rolls back outgoing message and conversation update atomically when ai_turn_logs insert fails", func(t *testing.T) {
			client, dbURL := newAIPipelineTestClient(t, nil)
			client.TravelTo(t0)
			ctx := client.Context()
			observerDB := openAIPipelineObserverDB(t, dbURL)

			primarySrv, decisionSrv := installOfflineLLMHTTPFixtures(t,
				func(w http.ResponseWriter, _ *http.Request) {
					writeOpenAIChatSuccess(w, "openai/gpt-4o", "Reply that must roll back.", 20, 8)
				},
				nil,
			)

			fix := seedAIPipelineFixture(t, ctx, t0, aiPipelineFixtureOpts{
				slug:            "int009-atomic-rollback",
				primaryBaseURL:  primarySrv.URL + "/v1",
				decisionBaseURL: decisionSrv.URL + "/v1",
			})

			if _, err := db.Exec(ctx, `
				CREATE OR REPLACE FUNCTION fail_ai_turn_logs_insert() RETURNS trigger AS $$
				BEGIN
					RAISE EXCEPTION 'simulated ai_turn_logs insert failure';
				END;
				$$ LANGUAGE plpgsql;

				CREATE TRIGGER trg_fail_ai_turn_logs_insert
				BEFORE INSERT ON ai_turn_logs
				FOR EACH ROW EXECUTE FUNCTION fail_ai_turn_logs_insert();
			`); err != nil {
				t.Fatalf("install fail trigger: %v", err)
			}

			queued := queuetest.New(client)
			broadcasts := broadcasttest.New(client)

			err := (jobs.ProcessAITurnJob{
				TenantID:         fix.tenantID,
				TenantUUID:       fix.tenantUUID,
				ConversationID:   fix.conversation.ID,
				ConversationUUID: fix.conversation.UUID,
				TriggerMessageID: fix.triggerMessage.ID,
				EnqueuedAt:       t0,
			}).Handle(ctx)
			if err == nil {
				t.Fatal("expected error when ai_turn_logs insert fails inside Tx2")
			}

			var outCount, logCount int
			if qErr := observerDB.QueryRowContext(context.Background(), `
				SELECT
					(SELECT COUNT(*) FROM messages WHERE conversation_id = $1 AND direction = 'outbound'),
					(SELECT COUNT(*) FROM ai_turn_logs WHERE conversation_id = $1)
			`, fix.conversation.ID).Scan(&outCount, &logCount); qErr != nil {
				t.Fatalf("query observer after rollback: %v", qErr)
			}
			if outCount != 0 || logCount != 0 {
				t.Fatalf("expected atomic rollback (0 outbound msgs, 0 turn logs), got out=%d logs=%d", outCount, logCount)
			}
			queued.AssertNothingPushed()
			broadcasts.AssertNothingBroadcasted()
		})

		t.Run("SendOutgoingMessageJob queue push failure is observable while Tx2 remains committed", func(t *testing.T) {
			dispatchErr := errors.New("redis push connection refused")
			failingSpy := &aiPipelineSpyQueueDriver{failErr: dispatchErr}

			client, dbURL := newAIPipelineTestClient(t, nil,
				laraveltest.OptionFunc(func(_ testing.TB, opts *laravel.Options) {
					opts.QueueConnections = map[string]queue.Connection{
						"failing-ai-pipe": {Driver: failingSpy, Queue: "default"},
					}
				}),
				laraveltest.Queue("failing-ai-pipe"),
			)
			client.TravelTo(t0)
			ctx := client.Context()
			observerDB := openAIPipelineObserverDB(t, dbURL)

			primarySrv, decisionSrv := installOfflineLLMHTTPFixtures(t,
				func(w http.ResponseWriter, _ *http.Request) {
					writeOpenAIChatSuccess(w, "openai/gpt-4o", "Committed message whose dispatch fails.", 18, 7)
				},
				nil,
			)

			fix := seedAIPipelineFixture(t, ctx, t0, aiPipelineFixtureOpts{
				slug:            "int009-queue-fail",
				primaryBaseURL:  primarySrv.URL + "/v1",
				decisionBaseURL: decisionSrv.URL + "/v1",
			})

			err := (jobs.ProcessAITurnJob{
				TenantID:         fix.tenantID,
				TenantUUID:       fix.tenantUUID,
				ConversationID:   fix.conversation.ID,
				ConversationUUID: fix.conversation.UUID,
				TriggerMessageID: fix.triggerMessage.ID,
				EnqueuedAt:       t0,
			}).Handle(ctx)
			if !errors.Is(err, dispatchErr) {
				t.Fatalf("Handle err = %v, want %v", err, dispatchErr)
			}

			var outCount, logCount int
			if qErr := observerDB.QueryRowContext(context.Background(), `
				SELECT
					(SELECT COUNT(*) FROM messages WHERE conversation_id = $1 AND direction = 'outbound'),
					(SELECT COUNT(*) FROM ai_turn_logs WHERE conversation_id = $1 AND outcome = 'sent')
			`, fix.conversation.ID).Scan(&outCount, &logCount); qErr != nil {
				t.Fatalf("query observer after queue failure: %v", qErr)
			}
			if outCount != 1 || logCount != 1 {
				t.Fatalf("expected committed outbound msg and turn log despite dispatch failure, got out=%d logs=%d", outCount, logCount)
			}
		})

		t.Run("Reverb broadcast failure is observable while Tx2 handoff remains committed", func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatalf("listen ephemeral port: %v", err)
			}
			_, closedPort, err := net.SplitHostPort(ln.Addr().String())
			if err != nil {
				_ = ln.Close()
				t.Fatalf("split host port: %v", err)
			}
			_ = ln.Close()

			client, dbURL := newAIPipelineTestClient(t, map[string]string{
				"BROADCAST_CONNECTION": "reverb",
				"REVERB_APP_ID":        "1001",
				"REVERB_APP_KEY":       "test-reverb-key",
				"REVERB_APP_SECRET":    "test-reverb-secret",
				"REVERB_HOST":          "127.0.0.1",
				"REVERB_PORT":          closedPort,
				"REVERB_SCHEME":        "http",
			})
			client.TravelTo(t0)
			ctx := client.Context()
			observerDB := openAIPipelineObserverDB(t, dbURL)

			primarySrv, decisionSrv := installOfflineLLMHTTPFixtures(t,
				func(w http.ResponseWriter, _ *http.Request) {
					http.Error(w, "unexpected primary call", http.StatusInternalServerError)
				},
				nil,
			)

			fix := seedAIPipelineFixture(t, ctx, t0, aiPipelineFixtureOpts{
				slug:            "int009-reverb-fail",
				mediaPolicy:     models.AIProfileMediaPolicyHandoffHuman,
				primaryBaseURL:  primarySrv.URL + "/v1",
				decisionBaseURL: decisionSrv.URL + "/v1",
				withAttachment:  true,
			})

			err = (jobs.ProcessAITurnJob{
				TenantID:         fix.tenantID,
				TenantUUID:       fix.tenantUUID,
				ConversationID:   fix.conversation.ID,
				ConversationUUID: fix.conversation.UUID,
				TriggerMessageID: fix.triggerMessage.ID,
				EnqueuedAt:       t0,
			}).Handle(ctx)
			if err == nil {
				t.Fatal("expected Reverb broadcast error to propagate from Handle")
			}

			var paused bool
			var noteCount, logCount int
			if qErr := observerDB.QueryRowContext(context.Background(), `
				SELECT
					(SELECT ai_paused FROM conversations WHERE id = $1),
					(SELECT COUNT(*) FROM messages WHERE conversation_id = $1 AND direction = 'internal_note'),
					(SELECT COUNT(*) FROM ai_turn_logs WHERE conversation_id = $1 AND outcome = 'handoff_human')
			`, fix.conversation.ID).Scan(&paused, &noteCount, &logCount); qErr != nil {
				t.Fatalf("query observer after reverb failure: %v", qErr)
			}
			if !paused || noteCount != 1 || logCount != 1 {
				t.Fatalf("expected committed handoff state despite reverb error, got paused=%t notes=%d logs=%d", paused, noteCount, logCount)
			}
		})
	})
}
