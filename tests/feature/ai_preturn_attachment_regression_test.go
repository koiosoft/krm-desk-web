package feature_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"
	"go.laravel.com/str"

	"app/bootstrap"
	"app/jobs"
	"app/llm"
	"app/models"
	"app/services"
)

type countingLLMDriver struct {
	calls atomic.Int32
}

func (d *countingLLMDriver) Driver() string {
	return models.AIProviderDriverOpenAICompatible
}

func (d *countingLLMDriver) ChatCompletion(context.Context, llm.ChatRequest) (llm.ChatResponse, error) {
	d.calls.Add(1)
	return llm.ChatResponse{}, fmt.Errorf("unexpected LLM driver call during media-policy short circuit")
}

func (d *countingLLMDriver) Embed(context.Context, llm.EmbedRequest) (llm.EmbedResponse, error) {
	d.calls.Add(1)
	return llm.EmbedResponse{}, fmt.Errorf("unexpected LLM driver embed call during media-policy short circuit")
}

func resolvePreTurnRegressionAdminURL(t *testing.T) string {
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

	t.Fatal("AI preturn attachment regression test requires DATABASE_URL or DB_TEST_URL")
	return ""
}

func newPreTurnRegressionClient(t *testing.T) *laraveltest.Client {
	t.Helper()

	adminURL := resolvePreTurnRegressionAdminURL(t)
	u, err := url.Parse(adminURL)
	if err != nil {
		t.Fatalf("parse admin database URL: %v", err)
	}
	baseName := strings.TrimPrefix(u.Path, "/")
	if baseName == "" {
		baseName = "krm_desk"
	}
	dbName := fmt.Sprintf("%s_preturn_att_%d", baseName, time.Now().UnixNano())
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

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"APP_KEY":              crypt.GenerateKey(crypt.AES256CBC),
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
	}))

	ctx := client.Context()
	allMigrations, err := laravel.Migrations(bootstrap.Options())
	if err != nil {
		t.Fatalf("collect migrations: %v", err)
	}
	if _, err := (db.Migrator{DB: db.From(ctx), Migrations: allMigrations}).Migrate(ctx); err != nil {
		t.Fatalf("migrate disposable database: %v", err)
	}

	return client
}

type preTurnRegressionTenant struct {
	tenantID   int64
	tenantUUID string
	aiAgentID  int64
	inboxID    int64
	contactID  int64
	convID     int64
	convUUID   string
}

func seedPreTurnRegressionTenant(
	t *testing.T,
	ctx context.Context,
	slug string,
	mediaPolicy string,
	historyLimit int,
	now time.Time,
) preTurnRegressionTenant {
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
	`, "PreTurn Reg Tenant "+slug, "preturn-reg-"+slug)
	if err != nil {
		t.Fatalf("insert tenant %s: %v", slug, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	encKey, err := crypt.EncryptString(ctx, "sk-preturn-reg-secret")
	if err != nil {
		t.Fatalf("encrypt key: %v", err)
	}

	res := preTurnRegressionTenant{
		tenantID:   tenantRow.ID,
		tenantUUID: tenantRow.UUID,
	}

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantRow.ID, func(txCtx context.Context) error {
		aiAgent := models.Agent{
			TenantID:    tenantRow.ID,
			UUID:        str.UUID7(),
			Kind:        models.AgentKindAI,
			DisplayName: "AI " + slug,
			IsActive:    true,
		}
		if err := model.Create(txCtx, &aiAgent); err != nil {
			return err
		}
		res.aiAgentID = aiAgent.ID

		prov := models.AIProvider{
			TenantID:        tenantRow.ID,
			UUID:            str.UUID7(),
			Name:            "Provider " + slug,
			Driver:          models.AIProviderDriverOpenAICompatible,
			BaseURL:         "https://ai.example.test/v1",
			EncryptedAPIKey: &encKey,
			IsActive:        true,
		}
		if err := model.Create(txCtx, &prov); err != nil {
			return err
		}

		primaryModel := models.AIModel{
			TenantID:       tenantRow.ID,
			UUID:           str.UUID7(),
			AIProviderID:   prov.ID,
			Name:           "Primary " + slug,
			ModelSlug:      "vendor/primary",
			SupportsVision: true,
			CreditTier:     models.AIModelCreditTier1x,
			IsActive:       true,
		}
		if err := model.Create(txCtx, &primaryModel); err != nil {
			return err
		}

		mediaHandoffMsg := "Handing off your media to a human specialist."
		mediaAskTextMsg := "Please describe the image in text."
		profile := models.AIProfile{
			TenantID:            tenantRow.ID,
			UUID:                str.UUID7(),
			Name:                "Profile " + slug,
			SystemPrompt:        "You are a helpful assistant.",
			MediaPolicy:         mediaPolicy,
			MediaHandoffMessage: &mediaHandoffMsg,
			MediaAskTextMessage: &mediaAskTextMsg,
			CoalesceWindowMS:    0,
			HistoryLimit:        historyLimit,
			PrimaryModelID:      primaryModel.ID,
			IsActive:            true,
		}
		if err := model.Create(txCtx, &profile); err != nil {
			return err
		}

		cfg := models.AgentAIConfig{
			TenantID:    tenantRow.ID,
			UUID:        str.UUID7(),
			AgentID:     aiAgent.ID,
			AIProfileID: profile.ID,
		}
		if err := model.Create(txCtx, &cfg); err != nil {
			return err
		}

		inb := models.Inbox{
			TenantID:         tenantRow.ID,
			UUID:             str.UUID7(),
			Name:             "WA " + slug,
			Channel:          models.InboxChannelWhatsApp,
			EncryptedConfig:  "enc",
			WebhookSecret:    "sec",
			MediaIngestion:   models.InboxMediaIngestionStore,
			DefaultAIAgentID: &aiAgent.ID,
			IsActive:         true,
		}
		if err := model.Create(txCtx, &inb); err != nil {
			return err
		}
		res.inboxID = inb.ID

		contact := models.Contact{
			TenantID: tenantRow.ID,
			UUID:     str.UUID7(),
			Name:     "Contact " + slug,
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return err
		}
		res.contactID = contact.ID

		windowExp := now.Add(24 * time.Hour)
		conv := models.Conversation{
			TenantID:                 tenantRow.ID,
			UUID:                     str.UUID7(),
			InboxID:                  inb.ID,
			ContactID:                contact.ID,
			AssignedAgentID:          &aiAgent.ID,
			Status:                   models.ConversationStatusOpen,
			InteractionType:          models.ConversationInteractionTypeDirectMessage,
			MessagingWindowExpiresAt: &windowExp,
		}
		if err := model.Create(txCtx, &conv); err != nil {
			return err
		}
		res.convID = conv.ID
		res.convUUID = conv.UUID
		return nil
	}); err != nil {
		t.Fatalf("seed preturn regression tenant %s: %v", slug, err)
	}

	return res
}

func insertPreTurnMsg(
	t *testing.T,
	ctx context.Context,
	tenantID int64,
	convID int64,
	direction string,
	senderType string,
	senderAgentID *int64,
	body string,
	createdAt time.Time,
) int64 {
	t.Helper()

	var msgID int64
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		var err error
		msgID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO messages (
				tenant_id, uuid, conversation_id, direction, sender_type, sender_agent_id,
				body, delivery_status, created_at, updated_at
			)
			VALUES (?, gen_random_uuid(), ?, ?, ?, ?, ?, 'sent', ?, ?)
			RETURNING id
		`, tenantID, convID, direction, senderType, senderAgentID, body, createdAt, createdAt)
		return err
	}); err != nil {
		t.Fatalf("insert message (%s): %v", body, err)
	}
	return msgID
}

func insertPreTurnAttachment(
	t *testing.T,
	ctx context.Context,
	tenantID int64,
	convID int64,
	msgID int64,
	filename string,
	status string,
) int64 {
	t.Helper()

	var attID int64
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		var err error
		attID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO attachments (
				tenant_id, uuid, conversation_id, message_id, storage_disk, storage_path,
				original_filename, mime_type, size_bytes, status, created_at, updated_at
			)
			VALUES (?, gen_random_uuid(), ?, ?, 'local', ?, ?, 'image/png', 128, ?, NOW(), NOW())
			RETURNING id
		`, tenantID, convID, msgID, fmt.Sprintf("tenants/%d/conversations/%d/%s", tenantID, convID, filename), filename, status)
		return err
	}); err != nil {
		t.Fatalf("insert attachment (%s): %v", filename, err)
	}
	return attID
}

// INT010: Three-message inbound burst with media first, text last, and history_limit = 1.
// Verifies handoff_human and ask_text short-circuit with zero token usage, zero driver calls,
// and media-policy inputs unaffected by prompt history_limit truncation.
func TestAIPreTurnThreeMessageBurstHistoryLimitAndZeroTokenMediaPolicy(t *testing.T) {
	client := newPreTurnRegressionClient(t)
	ctx := client.Context()

	now := time.Date(2026, time.December, 27, 12, 0, 0, 0, time.UTC)
	client.TravelTo(now)
	queued := queuetest.New(client)

	var httpCalls atomic.Int32
	httpSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		httpCalls.Add(1)
		http.Error(w, "unexpected LLM HTTP call", http.StatusInternalServerError)
	}))
	t.Cleanup(httpSrv.Close)

	driverSpy := &countingLLMDriver{}
	reg := llm.NewRegistry()
	if err := reg.RegisterFactory(models.AIProviderDriverOpenAICompatible, func(*http.Client) llm.LLMDriver {
		return driverSpy
	}); err != nil {
		t.Fatalf("register counting LLM driver factory: %v", err)
	}
	prevReg := int005OverrideLLMRegistry
	prevClient := int006OverrideLLMClient
	int005OverrideLLMRegistry = reg
	int006OverrideLLMClient = httpSrv.Client()
	t.Cleanup(func() {
		int005OverrideLLMRegistry = prevReg
		int006OverrideLLMClient = prevClient
	})

	for _, tc := range []struct {
		name              string
		mediaPolicy       string
		wantDecision      services.AIPreTurnDecision
		wantOutcome       string
		wantReason        string
		wantPaused        bool
		wantOutboundBody  string
		wantSystemNoteSub string
	}{
		{
			name:              "handoff_human",
			mediaPolicy:       models.AIProfileMediaPolicyHandoffHuman,
			wantDecision:      services.AIPreTurnDecisionHandoffHuman,
			wantOutcome:       models.AITurnLogOutcomeHandoffHuman,
			wantReason:        services.PreTurnReasonMediaHandoffHuman,
			wantPaused:        true,
			wantOutboundBody:  "Handing off your media to a human specialist.",
			wantSystemNoteSub: "human review",
		},
		{
			name:             "ask_text",
			mediaPolicy:      models.AIProfileMediaPolicyAskText,
			wantDecision:     services.AIPreTurnDecisionAskText,
			wantOutcome:      models.AITurnLogOutcomeAskText,
			wantReason:       services.PreTurnReasonMediaAskText,
			wantPaused:       false,
			wantOutboundBody: "Please describe the image in text.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fix := seedPreTurnRegressionTenant(t, ctx, tc.name, tc.mediaPolicy, 1, now)

			// 3-message inbound burst: media first, two text messages after.
			msg1ID := insertPreTurnMsg(t, ctx, fix.tenantID, fix.convID, models.MessageDirectionInbound, models.MessageSenderTypeContact, nil, "[photo]", now.Add(-3*time.Second))
			attID := insertPreTurnAttachment(t, ctx, fix.tenantID, fix.convID, msg1ID, "burst-first.png", models.AttachmentStatusReady)
			_ = insertPreTurnMsg(t, ctx, fix.tenantID, fix.convID, models.MessageDirectionInbound, models.MessageSenderTypeContact, nil, "following up", now.Add(-2*time.Second))
			msg3ID := insertPreTurnMsg(t, ctx, fix.tenantID, fix.convID, models.MessageDirectionInbound, models.MessageSenderTypeContact, nil, "did you see it?", now.Add(-1*time.Second))

			// Verify EvaluateAIPreTurn snapshot directly: history_limit = 1 truncates prompt Messages
			// to only msg3, yet CurrentTurnAttachments still includes attID from msg1.
			preTurn, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
				TenantID:         fix.tenantID,
				TenantUUID:       fix.tenantUUID,
				ConversationID:   fix.convID,
				ConversationUUID: fix.convUUID,
				TriggerMessageID: msg3ID,
				EnqueuedAt:       now.Add(-1 * time.Second),
				RetryCount:       models.AITurnLogRetryNone,
			})
			if err != nil {
				t.Fatalf("EvaluateAIPreTurn: %v", err)
			}
			if preTurn.Decision != tc.wantDecision || preTurn.Reason != tc.wantReason || preTurn.TokensUsed != 0 || preTurn.ShouldCallLLM {
				t.Fatalf("unexpected preTurn result: %+v", preTurn)
			}
			if preTurn.Snapshot == nil {
				t.Fatalf("expected non-nil preTurn.Snapshot")
			}
			if len(preTurn.Snapshot.Messages) != 1 || preTurn.Snapshot.Messages[0].ID != msg3ID || len(preTurn.Snapshot.Messages[0].Attachments) != 0 {
				t.Fatalf("expected prompt history limited to 1 text message (%d), got %+v", msg3ID, preTurn.Snapshot.Messages)
			}
			if len(preTurn.Snapshot.CurrentTurnAttachments) != 1 || preTurn.Snapshot.CurrentTurnAttachments[0].ID != attID {
				t.Fatalf("expected CurrentTurnAttachments=[%d], got %+v", attID, preTurn.Snapshot.CurrentTurnAttachments)
			}

			// Execute the full ProcessAITurnJob end-to-end with the counting driver/server.
			callsBefore := driverSpy.calls.Load()
			httpBefore := httpCalls.Load()
			job := jobs.ProcessAITurnJob{
				TenantID:         fix.tenantID,
				TenantUUID:       fix.tenantUUID,
				ConversationID:   fix.convID,
				ConversationUUID: fix.convUUID,
				TriggerMessageID: msg3ID,
				EnqueuedAt:       now.Add(-1 * time.Second),
			}
			if err := job.Handle(ctx); err != nil {
				t.Fatalf("ProcessAITurnJob.Handle: %v", err)
			}

			if driverSpy.calls.Load() != callsBefore || httpCalls.Load() != httpBefore {
				t.Fatalf("expected 0 LLM driver/HTTP calls, got driver=%d http=%d",
					driverSpy.calls.Load()-callsBefore, httpCalls.Load()-httpBefore)
			}
			queued.AssertPushed(func(j queuetest.Job[jobs.SendOutgoingMessageJob]) bool {
				return j.Job.TenantID == fix.tenantID
			})

			if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
				logRow, err := model.Query[models.AITurnLog]().
					WhereEq("tenant_id", fix.tenantID).
					WhereEq("conversation_id", fix.convID).
					First(txCtx)
				if err != nil {
					return fmt.Errorf("load ai_turn_log: %w", err)
				}
				if logRow.Outcome != tc.wantOutcome {
					return fmt.Errorf("turn log outcome = %q, want %q", logRow.Outcome, tc.wantOutcome)
				}
				if logRow.Reason == nil || *logRow.Reason != tc.wantReason {
					return fmt.Errorf("turn log reason = %v, want %q", logRow.Reason, tc.wantReason)
				}
				if logRow.TotalTokens == nil || *logRow.TotalTokens != 0 {
					return fmt.Errorf("expected 0 total_tokens, got %v", logRow.TotalTokens)
				}
				if logRow.PrimaryPromptTokens == nil || *logRow.PrimaryPromptTokens != 0 ||
					logRow.PrimaryCompletionTokens == nil || *logRow.PrimaryCompletionTokens != 0 {
					return fmt.Errorf("expected 0 primary tokens, got prompt=%v completion=%v",
						logRow.PrimaryPromptTokens, logRow.PrimaryCompletionTokens)
				}

				conv, err := model.Query[models.Conversation]().WhereEq("id", fix.convID).First(txCtx)
				if err != nil {
					return err
				}
				if conv.AIPaused != tc.wantPaused {
					return fmt.Errorf("conversation ai_paused = %v, want %v", conv.AIPaused, tc.wantPaused)
				}

				msgs, err := model.Query[models.Message]().WhereEq("conversation_id", fix.convID).OrderBy("id").Get(txCtx)
				if err != nil {
					return err
				}
				var sawOutbound, sawSystemNote bool
				for _, m := range msgs {
					if m.Direction == models.MessageDirectionOutbound && m.Body == tc.wantOutboundBody {
						sawOutbound = true
					}
					if m.Direction == models.MessageDirectionInternalNote && m.SenderType == models.MessageSenderTypeSystem &&
						tc.wantSystemNoteSub != "" && strings.Contains(m.Body, tc.wantSystemNoteSub) {
						sawSystemNote = true
					}
				}
				if !sawOutbound {
					return fmt.Errorf("expected outbound message %q", tc.wantOutboundBody)
				}
				if tc.wantSystemNoteSub != "" && !sawSystemNote {
					return fmt.Errorf("expected system note containing %q", tc.wantSystemNoteSub)
				}
				return nil
			}); err != nil {
				t.Fatalf("verify persisted results for %s: %v", tc.name, err)
			}
		})
	}
}

// INT011: Boundary tests for CurrentTurnAttachments selection:
// no preceding outbound, preceding outbound boundary, timestamp ties resolved by ID,
// messages after the trigger, and another tenant's messages.
func TestAIPreTurnAttachmentTurnBoundaryIsolation(t *testing.T) {
	client := newPreTurnRegressionClient(t)
	ctx := client.Context()

	now := time.Date(2026, time.December, 27, 13, 0, 0, 0, time.UTC)
	client.TravelTo(now)

	attachmentIDs := func(atts []services.AISnapshotAttachment) []int64 {
		ids := make([]int64, len(atts))
		for i, a := range atts {
			ids[i] = a.ID
		}
		return ids
	}

	t.Run("no_preceding_outbound_selects_all_inbound_up_to_trigger", func(t *testing.T) {
		fix := seedPreTurnRegressionTenant(t, ctx, "no-out", models.AIProfileMediaPolicyAnalyzeWithAI, 1, now)
		m1 := insertPreTurnMsg(t, ctx, fix.tenantID, fix.convID, models.MessageDirectionInbound, models.MessageSenderTypeContact, nil, "first", now.Add(-3*time.Second))
		att1 := insertPreTurnAttachment(t, ctx, fix.tenantID, fix.convID, m1, "a1.png", models.AttachmentStatusReady)
		m2 := insertPreTurnMsg(t, ctx, fix.tenantID, fix.convID, models.MessageDirectionInbound, models.MessageSenderTypeContact, nil, "second", now.Add(-2*time.Second))
		att2 := insertPreTurnAttachment(t, ctx, fix.tenantID, fix.convID, m2, "a2.png", models.AttachmentStatusReady)
		m3 := insertPreTurnMsg(t, ctx, fix.tenantID, fix.convID, models.MessageDirectionInbound, models.MessageSenderTypeContact, nil, "trigger", now.Add(-1*time.Second))

		res, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.convID,
			ConversationUUID: fix.convUUID,
			TriggerMessageID: m3,
			EnqueuedAt:       now.Add(-1 * time.Second),
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}
		if res.Decision != services.AIPreTurnDecisionProceed || res.Snapshot == nil {
			t.Fatalf("expected proceed decision, got %+v", res)
		}
		got := attachmentIDs(res.Snapshot.CurrentTurnAttachments)
		if len(got) != 2 || got[0] != att1 || got[1] != att2 {
			t.Fatalf("CurrentTurnAttachments = %v, want [%d %d]", got, att1, att2)
		}
	})

	t.Run("preceding_outbound_boundary_excludes_prior_turn_media", func(t *testing.T) {
		fix := seedPreTurnRegressionTenant(t, ctx, "out-bound", models.AIProfileMediaPolicyAnalyzeWithAI, 1, now)
		mOld := insertPreTurnMsg(t, ctx, fix.tenantID, fix.convID, models.MessageDirectionInbound, models.MessageSenderTypeContact, nil, "old", now.Add(-5*time.Second))
		_ = insertPreTurnAttachment(t, ctx, fix.tenantID, fix.convID, mOld, "old.png", models.AttachmentStatusReady)

		_ = insertPreTurnMsg(t, ctx, fix.tenantID, fix.convID, models.MessageDirectionOutbound, models.MessageSenderTypeAgent, &fix.aiAgentID, "previous reply", now.Add(-4*time.Second))

		mCurr := insertPreTurnMsg(t, ctx, fix.tenantID, fix.convID, models.MessageDirectionInbound, models.MessageSenderTypeContact, nil, "curr media", now.Add(-3*time.Second))
		attCurr := insertPreTurnAttachment(t, ctx, fix.tenantID, fix.convID, mCurr, "curr.png", models.AttachmentStatusReady)
		mTrigger := insertPreTurnMsg(t, ctx, fix.tenantID, fix.convID, models.MessageDirectionInbound, models.MessageSenderTypeContact, nil, "curr text", now.Add(-2*time.Second))

		res, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.convID,
			ConversationUUID: fix.convUUID,
			TriggerMessageID: mTrigger,
			EnqueuedAt:       now.Add(-2 * time.Second),
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}
		if res.Snapshot == nil {
			t.Fatalf("expected non-nil snapshot")
		}
		got := attachmentIDs(res.Snapshot.CurrentTurnAttachments)
		if len(got) != 1 || got[0] != attCurr {
			t.Fatalf("CurrentTurnAttachments = %v, want [%d]", got, attCurr)
		}
	})

	t.Run("timestamp_ties_resolved_by_message_id", func(t *testing.T) {
		fix := seedPreTurnRegressionTenant(t, ctx, "ts-tie", models.AIProfileMediaPolicyAnalyzeWithAI, 1, now)
		tieTime := now.Add(-2 * time.Second)

		// All four messages share exact timestamp tieTime; IDs establish order:
		// mPrior (inbound, old turn) < mOut (outbound boundary) < mSameTurn (inbound) < mTrigger (inbound)
		mPrior := insertPreTurnMsg(t, ctx, fix.tenantID, fix.convID, models.MessageDirectionInbound, models.MessageSenderTypeContact, nil, "tie prior", tieTime)
		_ = insertPreTurnAttachment(t, ctx, fix.tenantID, fix.convID, mPrior, "tie-prior.png", models.AttachmentStatusReady)

		_ = insertPreTurnMsg(t, ctx, fix.tenantID, fix.convID, models.MessageDirectionOutbound, models.MessageSenderTypeAgent, &fix.aiAgentID, "tie outbound", tieTime)

		mSameTurn := insertPreTurnMsg(t, ctx, fix.tenantID, fix.convID, models.MessageDirectionInbound, models.MessageSenderTypeContact, nil, "tie same turn", tieTime)
		attSameTurn := insertPreTurnAttachment(t, ctx, fix.tenantID, fix.convID, mSameTurn, "tie-curr.png", models.AttachmentStatusReady)

		mTrigger := insertPreTurnMsg(t, ctx, fix.tenantID, fix.convID, models.MessageDirectionInbound, models.MessageSenderTypeContact, nil, "tie trigger", tieTime)
		attTrigger := insertPreTurnAttachment(t, ctx, fix.tenantID, fix.convID, mTrigger, "tie-trigger.png", models.AttachmentStatusReady)

		res, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.convID,
			ConversationUUID: fix.convUUID,
			TriggerMessageID: mTrigger,
			EnqueuedAt:       tieTime,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}
		if res.Decision != services.AIPreTurnDecisionProceed || res.Snapshot == nil {
			t.Fatalf("expected proceed decision, got %+v", res)
		}
		got := attachmentIDs(res.Snapshot.CurrentTurnAttachments)
		if len(got) != 2 || got[0] != attSameTurn || got[1] != attTrigger {
			t.Fatalf("CurrentTurnAttachments = %v, want [%d %d]", got, attSameTurn, attTrigger)
		}
	})

	t.Run("messages_after_trigger_and_other_tenant_messages_excluded", func(t *testing.T) {
		fix1 := seedPreTurnRegressionTenant(t, ctx, "after-t1", models.AIProfileMediaPolicyAnalyzeWithAI, 1, now)
		fix2 := seedPreTurnRegressionTenant(t, ctx, "after-t2", models.AIProfileMediaPolicyAnalyzeWithAI, 1, now)

		// Another tenant's inbound messages + attachments at identical timestamps.
		otherMsg := insertPreTurnMsg(t, ctx, fix2.tenantID, fix2.convID, models.MessageDirectionInbound, models.MessageSenderTypeContact, nil, "other tenant", now.Add(-3*time.Second))
		_ = insertPreTurnAttachment(t, ctx, fix2.tenantID, fix2.convID, otherMsg, "other.png", models.AttachmentStatusReady)

		// Tenant 1 current turn: media -> trigger -> later outbound with attachment.
		mCurr := insertPreTurnMsg(t, ctx, fix1.tenantID, fix1.convID, models.MessageDirectionInbound, models.MessageSenderTypeContact, nil, "t1 media", now.Add(-3*time.Second))
		attCurr := insertPreTurnAttachment(t, ctx, fix1.tenantID, fix1.convID, mCurr, "t1-curr.png", models.AttachmentStatusReady)
		mTrigger := insertPreTurnMsg(t, ctx, fix1.tenantID, fix1.convID, models.MessageDirectionInbound, models.MessageSenderTypeContact, nil, "t1 trigger", now.Add(-2*time.Second))
		mOutAfter := insertPreTurnMsg(t, ctx, fix1.tenantID, fix1.convID, models.MessageDirectionOutbound, models.MessageSenderTypeAgent, &fix1.aiAgentID, "after trigger outbound", now.Add(-1*time.Second))
		_ = insertPreTurnAttachment(t, ctx, fix1.tenantID, fix1.convID, mOutAfter, "after-out.png", models.AttachmentStatusReady)

		res, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix1.tenantID,
			TenantUUID:       fix1.tenantUUID,
			ConversationID:   fix1.convID,
			ConversationUUID: fix1.convUUID,
			TriggerMessageID: mTrigger,
			EnqueuedAt:       now.Add(-2 * time.Second),
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn (before newer inbound): %v", err)
		}
		if res.Decision != services.AIPreTurnDecisionProceed || res.Snapshot == nil {
			t.Fatalf("expected proceed decision, got %+v", res)
		}
		got := attachmentIDs(res.Snapshot.CurrentTurnAttachments)
		if len(got) != 1 || got[0] != attCurr {
			t.Fatalf("CurrentTurnAttachments = %v, want [%d]", got, attCurr)
		}

		// Adding an inbound message after the trigger absorbs the older trigger as stale (noop)
		// without picking up the future attachment for the older trigger.
		mFutureIn := insertPreTurnMsg(t, ctx, fix1.tenantID, fix1.convID, models.MessageDirectionInbound, models.MessageSenderTypeContact, nil, "future inbound", now)
		attFuture := insertPreTurnAttachment(t, ctx, fix1.tenantID, fix1.convID, mFutureIn, "future-in.png", models.AttachmentStatusReady)

		staleRes, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix1.tenantID,
			TenantUUID:       fix1.tenantUUID,
			ConversationID:   fix1.convID,
			ConversationUUID: fix1.convUUID,
			TriggerMessageID: mTrigger,
			EnqueuedAt:       now.Add(-2 * time.Second),
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn (with future inbound): %v", err)
		}
		if staleRes.Decision != services.AIPreTurnDecisionNoop || !staleRes.AbsorbedStale {
			t.Fatalf("expected stale_trigger_absorbed noop for older trigger, got %+v", staleRes)
		}

		// Evaluating the future inbound message itself sees only attFuture (due to mOutAfter boundary).
		futureRes, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix1.tenantID,
			TenantUUID:       fix1.tenantUUID,
			ConversationID:   fix1.convID,
			ConversationUUID: fix1.convUUID,
			TriggerMessageID: mFutureIn,
			EnqueuedAt:       now,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn (future trigger): %v", err)
		}
		if futureRes.Snapshot == nil {
			t.Fatalf("expected non-nil snapshot for future trigger")
		}
		gotFuture := attachmentIDs(futureRes.Snapshot.CurrentTurnAttachments)
		if len(gotFuture) != 1 || gotFuture[0] != attFuture {
			t.Fatalf("future CurrentTurnAttachments = %v, want [%d]", gotFuture, attFuture)
		}
	})
}
