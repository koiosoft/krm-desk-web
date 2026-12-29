package jobs_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/queuetest"
	"go.laravel.com/str"

	"app/conversation"
	"app/jobs"
	"app/llm"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

type stubAIJobLLMDriver struct {
	driverName string
	fn         func(ctx context.Context, req llm.ChatRequest) (llm.ChatResponse, error)
	embedFn    func(ctx context.Context, req llm.EmbedRequest) (llm.EmbedResponse, error)
}

func (s *stubAIJobLLMDriver) Driver() string {
	return s.driverName
}

func (s *stubAIJobLLMDriver) ChatCompletion(ctx context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
	return s.fn(ctx, req)
}

func (s *stubAIJobLLMDriver) Embed(ctx context.Context, req llm.EmbedRequest) (llm.EmbedResponse, error) {
	if s.embedFn != nil {
		return s.embedFn(ctx, req)
	}
	return llm.EmbedResponse{}, errors.New("stubAIJobLLMDriver.Embed not implemented")
}

type stubAIJobKnowledgeRetriever struct {
	fn func(ctx context.Context, input services.KnowledgeRetrievalInput) (services.KnowledgeRetrievalResult, error)
}

func (s *stubAIJobKnowledgeRetriever) Retrieve(ctx context.Context, input services.KnowledgeRetrievalInput) (services.KnowledgeRetrievalResult, error) {
	return s.fn(ctx, input)
}

type failingAIQueueDriver struct {
	err error
}

func (d failingAIQueueDriver) Push(context.Context, string, []byte, time.Duration) error {
	return d.err
}

func (failingAIQueueDriver) Reserve(context.Context, []string) (queue.Reserved, error) {
	return nil, nil
}

func (failingAIQueueDriver) Clear(context.Context, string) (int64, error) {
	return 0, nil
}

type aiTurnJobFixture struct {
	tenantID         int64
	tenantUUID       string
	contact          models.Contact
	defaultAgent     models.Agent
	assignedAIAgent  models.Agent
	primaryProvider  models.AIProvider
	decisionProvider models.AIProvider
	primaryModel     models.AIModel
	decisionModel    models.AIModel
	defaultProfile   models.AIProfile
	jevProfile       models.AIProfile
	defaultConfig    models.AgentAIConfig
	assignedConfig   models.AgentAIConfig
	inbox            models.Inbox
	conversation     models.Conversation
	triggerMessageID int64
}

func newAIJobTestClient(t *testing.T, extra ...laraveltest.Option) *laraveltest.Client {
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

func seedAIJobFixture(t *testing.T, ctx context.Context, slug string) aiTurnJobFixture {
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
	`, "AI Job Tenant "+slug, slug)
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
	`, "Agent "+slug, fmt.Sprintf("ai-job-%s@example.test", slug))
	if err != nil {
		t.Fatalf("insert user %s: %v", slug, err)
	}

	encPrimaryKey, err := crypt.EncryptString(ctx, "sk-primary-secret-token")
	if err != nil {
		t.Fatalf("encrypt primary key: %v", err)
	}
	encDecisionKey, err := crypt.EncryptString(ctx, "sk-decision-secret-token")
	if err != nil {
		t.Fatalf("encrypt decision key: %v", err)
	}

	var fix aiTurnJobFixture
	fix.tenantID = tenantRow.ID
	fix.tenantUUID = tenantRow.UUID

	if err := (services.TenantContext{}).WithTenantTx(ctx, tenantRow.ID, userID, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
			VALUES (?, ?, 'agent', 'online', NOW(), NOW())
		`, tenantRow.ID, userID); err != nil {
			return fmt.Errorf("create tenant_user: %w", err)
		}

		contact := models.Contact{
			TenantID: tenantRow.ID,
			UUID:     str.UUID7(),
			Name:     "Contact " + slug,
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return fmt.Errorf("create contact: %w", err)
		}
		fix.contact = contact

		defaultAgent := models.Agent{
			TenantID:    tenantRow.ID,
			UUID:        str.UUID7(),
			Kind:        models.AgentKindAI,
			DisplayName: "Default AI " + slug,
			IsActive:    true,
		}
		if err := model.Create(txCtx, &defaultAgent); err != nil {
			return fmt.Errorf("create default agent: %w", err)
		}
		fix.defaultAgent = defaultAgent

		assignedAIAgent := models.Agent{
			TenantID:    tenantRow.ID,
			UUID:        str.UUID7(),
			Kind:        models.AgentKindAI,
			DisplayName: "Assigned AI " + slug,
			IsActive:    true,
		}
		if err := model.Create(txCtx, &assignedAIAgent); err != nil {
			return fmt.Errorf("create assigned AI agent: %w", err)
		}
		fix.assignedAIAgent = assignedAIAgent

		primaryProvider := models.AIProvider{
			TenantID:        tenantRow.ID,
			Name:            "Primary Provider " + slug,
			BaseURL:         "https://api.example.com/v1",
			EncryptedAPIKey: &encPrimaryKey,
			IsActive:        true,
		}
		if err := model.Create(txCtx, &primaryProvider); err != nil {
			return fmt.Errorf("create primary provider: %w", err)
		}
		fix.primaryProvider = primaryProvider

		decisionProvider := models.AIProvider{
			TenantID:        tenantRow.ID,
			Name:            "Decision Provider " + slug,
			BaseURL:         "https://decision.example.com/v1",
			EncryptedAPIKey: &encDecisionKey,
			IsActive:        true,
		}
		if err := model.Create(txCtx, &decisionProvider); err != nil {
			return fmt.Errorf("create decision provider: %w", err)
		}
		fix.decisionProvider = decisionProvider

		primaryModel := models.AIModel{
			TenantID:       tenantRow.ID,
			AIProviderID:   primaryProvider.ID,
			Name:           "Primary Model",
			ModelSlug:      "openai/gpt-4o-mini",
			SupportsVision: true,
			CreditTier:     models.AIModelCreditTier1x,
			IsActive:       true,
		}
		if err := model.Create(txCtx, &primaryModel); err != nil {
			return fmt.Errorf("create primary model: %w", err)
		}
		fix.primaryModel = primaryModel

		decisionModel := models.AIModel{
			TenantID:     tenantRow.ID,
			AIProviderID: decisionProvider.ID,
			Name:         "Decision Model",
			ModelSlug:    "anthropic/claude-sonnet-4",
			CreditTier:   models.AIModelCreditTier5x,
			IsActive:     true,
		}
		if err := model.Create(txCtx, &decisionModel); err != nil {
			return fmt.Errorf("create decision model: %w", err)
		}
		fix.decisionModel = decisionModel

		handoffMsg := "Handing you over to a human specialist."
		defaultProfile := models.AIProfile{
			TenantID:         tenantRow.ID,
			Name:             "Default Profile " + slug,
			SystemPrompt:     "You are a helpful support agent.",
			PrimaryModelID:   primaryModel.ID,
			CoalesceWindowMS: models.AIProfileDefaultCoalesceWindowMS,
			MediaPolicy:      models.AIProfileMediaPolicyHandoffHuman,
			HandoffMessage:   &handoffMsg,
			IsActive:         true,
		}
		if err := model.Create(txCtx, &defaultProfile); err != nil {
			return fmt.Errorf("create default profile: %w", err)
		}
		fix.defaultProfile = defaultProfile

		jevRules := "Never promise unapproved refunds."
		jevProfile := models.AIProfile{
			TenantID:          tenantRow.ID,
			Name:              "JEV Profile " + slug,
			SystemPrompt:      "You are a careful support agent.",
			JEVEnabled:        true,
			JEVRules:          &jevRules,
			JEVFallbackAction: models.AIProfileJEVFallbackActionHandoffHuman,
			MediaPolicy:       models.AIProfileMediaPolicyAnalyzeWithAI,
			HandoffMessage:    &handoffMsg,
			CoalesceWindowMS:  4000,
			PrimaryModelID:    primaryModel.ID,
			DecisionModelID:   &decisionModel.ID,
			IsActive:          true,
		}
		if err := model.Create(txCtx, &jevProfile); err != nil {
			return fmt.Errorf("create jev profile: %w", err)
		}
		fix.jevProfile = jevProfile

		defaultConfig := models.AgentAIConfig{
			TenantID:    tenantRow.ID,
			AgentID:     defaultAgent.ID,
			AIProfileID: defaultProfile.ID,
			Overrides:   db.NewJSON(map[string]any{}),
		}
		if err := model.Create(txCtx, &defaultConfig); err != nil {
			return fmt.Errorf("create default agent ai config: %w", err)
		}
		fix.defaultConfig = defaultConfig

		assignedConfig := models.AgentAIConfig{
			TenantID:    tenantRow.ID,
			AgentID:     assignedAIAgent.ID,
			AIProfileID: jevProfile.ID,
			Overrides:   db.NewJSON(map[string]any{}),
		}
		if err := model.Create(txCtx, &assignedConfig); err != nil {
			return fmt.Errorf("create assigned agent ai config: %w", err)
		}
		fix.assignedConfig = assignedConfig

		inb := models.Inbox{
			TenantID:         tenantRow.ID,
			UUID:             str.UUID7(),
			Name:             "Inbox " + slug,
			Channel:          models.InboxChannelWhatsApp,
			EncryptedConfig:  "enc",
			WebhookSecret:    "sec",
			DefaultAIAgentID: &defaultAgent.ID,
			IsActive:         true,
		}
		if err := model.Create(txCtx, &inb); err != nil {
			return fmt.Errorf("create inbox: %w", err)
		}
		fix.inbox = inb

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

		msg := models.Message{
			TenantID:       tenantRow.ID,
			UUID:           str.UUID7(),
			ConversationID: conv.ID,
			Direction:      models.MessageDirectionInbound,
			SenderType:     models.MessageSenderTypeContact,
			Body:           "Hello AI",
			DeliveryStatus: models.MessageDeliveryStatusSent,
		}
		if err := model.Create(txCtx, &msg); err != nil {
			return fmt.Errorf("create trigger message: %w", err)
		}
		fix.triggerMessageID = msg.ID

		return nil
	}); err != nil {
		t.Fatalf("seed ai job fixture %s: %v", slug, err)
	}

	return fix
}

// recordedAIJobBroadcasts returns recorded events matching eventName.
// Job post-COMMIT publishes go through resolveBroadcaster(), which bypasses
// the Laravel broadcast driver that broadcasttest intercepts, so the
// RecordingBroadcaster (injected via newOfflineJobRecorder) is the observer.
func recordedAIJobBroadcasts(recorder *ws.RecordingBroadcaster, eventName string) []ws.RecordedEvent {
	var out []ws.RecordedEvent
	for _, ev := range recorder.Events() {
		if ev.EventName == eventName {
			out = append(out, ev)
		}
	}
	return out
}

// assertAIJobBroadcastCount asserts that exactly want events named eventName
// were recorded.
func assertAIJobBroadcastCount(t *testing.T, recorder *ws.RecordingBroadcaster, eventName string, want int) {
	t.Helper()

	if got := len(recordedAIJobBroadcasts(recorder, eventName)); got != want {
		t.Fatalf("%s broadcasts = %d, want %d (all recorded: %+v)", eventName, got, want, recorder.Events())
	}
}

// assertNoAIJobBroadcasts asserts nothing was broadcast at all.
func assertNoAIJobBroadcasts(t *testing.T, recorder *ws.RecordingBroadcaster) {
	t.Helper()

	if got := len(recorder.Events()); got != 0 {
		t.Fatalf("expected no broadcasts, got %d: %+v", got, recorder.Events())
	}
}

func setAIJobWindow(t *testing.T, ctx context.Context, tenantID, conversationID int64, expiresAt time.Time) {
	t.Helper()

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		_, err := db.Table("conversations").
			WhereEq("tenant_id", tenantID).
			WhereEq("id", conversationID).
			Update(txCtx, db.Values{"messaging_window_expires_at": expiresAt})
		return err
	}); err != nil {
		t.Fatalf("set messaging_window_expires_at: %v", err)
	}
}

func reloadAIJobConversation(t *testing.T, ctx context.Context, tenantID, conversationID int64) models.Conversation {
	t.Helper()

	var conv models.Conversation
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		var err error
		conv, err = model.Query[models.Conversation]().
			WhereEq("tenant_id", tenantID).
			WhereEq("id", conversationID).
			First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload conversation: %v", err)
	}

	return conv
}

func loadAIJobTurnLogs(t *testing.T, ctx context.Context, tenantID, conversationID int64) []models.AITurnLog {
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

func loadAIJobMessages(t *testing.T, ctx context.Context, tenantID, conversationID int64) []models.Message {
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

func TestProcessAITurnJobValidationAndTxGuard(t *testing.T) {
	client := newAIJobTestClient(t)
	ctx := client.Context()

	invalidJobs := []struct {
		name string
		ctx  context.Context
		job  jobs.ProcessAITurnJob
	}{
		{
			name: "nil context",
			ctx:  nil,
			job: jobs.ProcessAITurnJob{
				TenantID:         1,
				TenantUUID:       str.UUID7(),
				ConversationID:   2,
				ConversationUUID: str.UUID7(),
				TriggerMessageID: 3,
			},
		},
		{
			name: "non-positive tenant_id",
			ctx:  ctx,
			job: jobs.ProcessAITurnJob{
				TenantID:         0,
				TenantUUID:       str.UUID7(),
				ConversationID:   2,
				ConversationUUID: str.UUID7(),
				TriggerMessageID: 3,
			},
		},
		{
			name: "blank tenant_uuid",
			ctx:  ctx,
			job: jobs.ProcessAITurnJob{
				TenantID:         1,
				TenantUUID:       "  ",
				ConversationID:   2,
				ConversationUUID: str.UUID7(),
				TriggerMessageID: 3,
			},
		},
		{
			name: "non-positive conversation_id",
			ctx:  ctx,
			job: jobs.ProcessAITurnJob{
				TenantID:         1,
				TenantUUID:       str.UUID7(),
				ConversationID:   0,
				ConversationUUID: str.UUID7(),
				TriggerMessageID: 3,
			},
		},
		{
			name: "non-positive trigger_message_id",
			ctx:  ctx,
			job: jobs.ProcessAITurnJob{
				TenantID:         1,
				TenantUUID:       str.UUID7(),
				ConversationID:   2,
				ConversationUUID: str.UUID7(),
				TriggerMessageID: 0,
			},
		},
	}

	for _, tc := range invalidJobs {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.job.Handle(tc.ctx); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}

	t.Run("rejects running inside an open database transaction", func(t *testing.T) {
		err := db.Transaction(ctx, func(txCtx context.Context) error {
			return (jobs.ProcessAITurnJob{
				TenantID:         1,
				TenantUUID:       str.UUID7(),
				ConversationID:   2,
				ConversationUUID: str.UUID7(),
				TriggerMessageID: 3,
			}).Handle(txCtx)
		})
		if !errors.Is(err, services.ErrPersistenceInsideTransaction) {
			t.Fatalf("Handle inside tx err = %v, want ErrPersistenceInsideTransaction", err)
		}
	})
}

func TestProcessAITurnJobCoalescingAndPreTurnShortCircuits(t *testing.T) {
	t0 := time.Date(2026, 12, 26, 18, 0, 0, 0, time.UTC)

	var llmCalls atomic.Int32
	reg := llm.NewRegistry()
	if err := reg.Register(&stubAIJobLLMDriver{
		driverName: models.AIProviderDriverOpenAICompatible,
		fn: func(_ context.Context, _ llm.ChatRequest) (llm.ChatResponse, error) {
			llmCalls.Add(1)
			return llm.ChatResponse{Content: "should not be called"}, nil
		},
	}); err != nil {
		t.Fatalf("reg.Register: %v", err)
	}
	defer jobs.WithLLMRegistry(reg)()

	t.Run("absorbed coalescing job returns nil with zero model calls, logs, or dispatches", func(t *testing.T) {
		client := newAIJobTestClient(t)
		client.TravelTo(t0)
		ctx := client.Context()

		fix := seedAIJobFixture(t, ctx, "job-coalesced")
		setAIJobWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		queued := queuetest.New(client)
		recorder := newOfflineJobRecorder(t)

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			msg2 := models.Message{
				TenantID:       fix.tenantID,
				UUID:           str.UUID7(),
				ConversationID: fix.conversation.ID,
				Direction:      models.MessageDirectionInbound,
				SenderType:     models.MessageSenderTypeContact,
				Body:           "Newer burst message",
				DeliveryStatus: models.MessageDeliveryStatusSent,
			}
			return model.Create(txCtx, &msg2)
		}); err != nil {
			t.Fatalf("insert newer inbound message: %v", err)
		}

		err := (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		}).Handle(ctx)
		if err != nil {
			t.Fatalf("Handle absorbed job: %v", err)
		}

		if llmCalls.Load() != 0 {
			t.Fatalf("llmCalls = %d, want 0", llmCalls.Load())
		}
		if logs := loadAIJobTurnLogs(t, ctx, fix.tenantID, fix.conversation.ID); len(logs) != 0 {
			t.Fatalf("expected 0 turn logs for absorbed job, got %d", len(logs))
		}
		queued.AssertNothingPushed()
		assertNoAIJobBroadcasts(t, recorder)
	})

	t.Run("skipped preturn short-circuits without model calls", func(t *testing.T) {
		client := newAIJobTestClient(t)
		client.TravelTo(t0)
		ctx := client.Context()

		fix := seedAIJobFixture(t, ctx, "job-skipped")
		setAIJobWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conversation, db.Values{
				"ai_paused": true,
			})
		}); err != nil {
			t.Fatalf("pause ai: %v", err)
		}

		queued := queuetest.New(client)
		recorder := newOfflineJobRecorder(t)

		err := (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		}).Handle(ctx)
		if err != nil {
			t.Fatalf("Handle skipped job: %v", err)
		}

		if llmCalls.Load() != 0 {
			t.Fatalf("llmCalls = %d, want 0", llmCalls.Load())
		}
		logs := loadAIJobTurnLogs(t, ctx, fix.tenantID, fix.conversation.ID)
		if len(logs) != 1 || logs[0].Outcome != models.AITurnLogOutcomeSkippedPreturn {
			t.Fatalf("expected 1 skipped_preturn log, got %+v", logs)
		}
		queued.AssertNothingPushed()
		assertNoAIJobBroadcasts(t, recorder)
	})

	t.Run("media handoff_human short-circuits at zero tokens and broadcasts note + conversation update", func(t *testing.T) {
		client := newAIJobTestClient(t)
		client.TravelTo(t0)
		ctx := client.Context()

		fix := seedAIJobFixture(t, ctx, "job-media-handoff")
		setAIJobWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			att := models.Attachment{
				TenantID:         fix.tenantID,
				UUID:             str.UUID7(),
				ConversationID:   fix.conversation.ID,
				MessageID:        fix.triggerMessageID,
				StorageDisk:      models.AttachmentStorageDiskLocal,
				StoragePath:      "",
				OriginalFilename: "receipt.png",
				MimeType:         "image/png",
				SizeBytes:        512,
				Status:           models.AttachmentStatusPending,
			}
			return model.Create(txCtx, &att)
		}); err != nil {
			t.Fatalf("create pending attachment: %v", err)
		}

		queued := queuetest.New(client)
		recorder := newOfflineJobRecorder(t)
		events := eventtest.New(client)

		err := (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		}).Handle(ctx)
		if err != nil {
			t.Fatalf("Handle media handoff: %v", err)
		}

		if llmCalls.Load() != 0 {
			t.Fatalf("llmCalls = %d, want 0", llmCalls.Load())
		}

		conv := reloadAIJobConversation(t, ctx, fix.tenantID, fix.conversation.ID)
		if !conv.AIPaused || conv.AIPauseReason == nil || *conv.AIPauseReason != services.PreTurnReasonMediaHandoffHuman {
			t.Fatalf("expected ai_paused=true with reason %q, got paused=%t reason=%v", services.PreTurnReasonMediaHandoffHuman, conv.AIPaused, conv.AIPauseReason)
		}

		logs := loadAIJobTurnLogs(t, ctx, fix.tenantID, fix.conversation.ID)
		if len(logs) != 1 || logs[0].Outcome != models.AITurnLogOutcomeHandoffHuman || logs[0].TotalTokens == nil || *logs[0].TotalTokens != 0 {
			t.Fatalf("unexpected turn logs: %+v", logs)
		}

		msgs := loadAIJobMessages(t, ctx, fix.tenantID, fix.conversation.ID)
		if len(msgs) != 3 {
			t.Fatalf("expected 3 messages (inbound + system note + handoff outbound), got %d", len(msgs))
		}
		if msgs[1].Direction != models.MessageDirectionInternalNote || msgs[1].SenderType != models.MessageSenderTypeSystem {
			t.Fatalf("expected system internal note at index 1, got %+v", msgs[1])
		}
		if msgs[2].Direction != models.MessageDirectionOutbound || msgs[2].Body != *fix.defaultProfile.HandoffMessage {
			t.Fatalf("expected configured handoff outbound at index 2, got %+v", msgs[2])
		}

		queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
		queued.AssertPushed(func(pushed queuetest.Job[jobs.SendOutgoingMessageJob]) bool {
			return pushed.Job.TenantID == fix.tenantID &&
				pushed.Job.TenantUUID == fix.tenantUUID &&
				pushed.Job.MessageID == msgs[2].ID
		})

		events.AssertDispatchedTimes[conversation.MessageSent](1)
		events.AssertDispatchedTimes[conversation.ConversationUpdated](1)

		notes := recordedAIJobBroadcasts(recorder, ws.EventInternalNoteCreated)
		if len(notes) != 1 {
			t.Fatalf("internal_note.created broadcasts = %d, want 1", len(notes))
		}
		note := notes[0]
		if len(note.Channels) != 1 || note.Channels[0] != "private-tenant."+fix.tenantUUID+".conversation."+fix.conversation.UUID {
			t.Fatalf("internal note channels = %v, want private-tenant.%s.conversation.%s", note.Channels, fix.tenantUUID, fix.conversation.UUID)
		}
		if note.Payload["message_uuid"] != msgs[1].UUID ||
			note.Payload["direction"] != models.MessageDirectionInternalNote ||
			note.Payload["sender_type"] != models.MessageSenderTypeSystem {
			t.Fatalf("unexpected internal note payload: %+v", note.Payload)
		}
		assertAIJobBroadcastCount(t, recorder, ws.EventConversationUpdated, 1)
	})

	t.Run("media ask_text short-circuits at zero tokens without pausing AI", func(t *testing.T) {
		client := newAIJobTestClient(t)
		client.TravelTo(t0)
		ctx := client.Context()

		fix := seedAIJobFixture(t, ctx, "job-media-ask-text")
		setAIJobWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		askMsg := "Please describe the photo in text."
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			if err := model.Update(txCtx, &fix.defaultProfile, db.Values{
				"media_policy":           models.AIProfileMediaPolicyAskText,
				"media_ask_text_message": askMsg,
			}); err != nil {
				return err
			}
			att := models.Attachment{
				TenantID:         fix.tenantID,
				UUID:             str.UUID7(),
				ConversationID:   fix.conversation.ID,
				MessageID:        fix.triggerMessageID,
				StorageDisk:      models.AttachmentStorageDiskLocal,
				StoragePath:      "",
				OriginalFilename: "receipt.png",
				MimeType:         "image/png",
				SizeBytes:        512,
				Status:           models.AttachmentStatusPending,
			}
			return model.Create(txCtx, &att)
		}); err != nil {
			t.Fatalf("setup ask_text fixture: %v", err)
		}

		queued := queuetest.New(client)
		recorder := newOfflineJobRecorder(t)

		err := (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		}).Handle(ctx)
		if err != nil {
			t.Fatalf("Handle ask_text: %v", err)
		}

		if llmCalls.Load() != 0 {
			t.Fatalf("llmCalls = %d, want 0", llmCalls.Load())
		}
		conv := reloadAIJobConversation(t, ctx, fix.tenantID, fix.conversation.ID)
		if conv.AIPaused {
			t.Fatal("ask_text must not pause AI")
		}
		logs := loadAIJobTurnLogs(t, ctx, fix.tenantID, fix.conversation.ID)
		if len(logs) != 1 || logs[0].Outcome != models.AITurnLogOutcomeAskText || logs[0].ResponseMessageID == nil {
			t.Fatalf("unexpected ask_text logs: %+v", logs)
		}
		queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
		assertNoAIJobBroadcasts(t, recorder)
	})
}

func TestProcessAITurnJobWaitAttachmentThenVisionProceeds(t *testing.T) {
	client := newAIJobTestClient(t)
	ctx := client.Context()

	t0 := time.Date(2026, 12, 26, 18, 30, 0, 0, time.UTC)
	client.TravelTo(t0)

	fix := seedAIJobFixture(t, ctx, "job-wait-att")
	setAIJobWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

	storage, err := services.NewLocalMediaStorage(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalMediaStorage: %v", err)
	}
	defer jobs.WithMediaStorage(storage)()

	var att models.Attachment
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		if err := model.Update(txCtx, &fix.defaultProfile, db.Values{
			"media_policy": models.AIProfileMediaPolicyAnalyzeWithAI,
		}); err != nil {
			return err
		}
		att = models.Attachment{
			TenantID:         fix.tenantID,
			UUID:             str.UUID7(),
			ConversationID:   fix.conversation.ID,
			MessageID:        fix.triggerMessageID,
			StorageDisk:      models.AttachmentStorageDiskLocal,
			StoragePath:      "",
			OriginalFilename: "photo.png",
			MimeType:         "image/png",
			SizeBytes:        0,
			Status:           models.AttachmentStatusPending,
		}
		return model.Create(txCtx, &att)
	}); err != nil {
		t.Fatalf("seed pending attachment: %v", err)
	}

	var calls atomic.Int32
	var sawMedia atomic.Bool
	reg := llm.NewRegistry()
	if err := reg.Register(&stubAIJobLLMDriver{
		driverName: models.AIProviderDriverOpenAICompatible,
		fn: func(_ context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
			calls.Add(1)
			if len(req.Messages) > 0 && len(req.Messages[0].Media) == 1 {
				sawMedia.Store(true)
			}
			return llm.ChatResponse{
				Content: "I can see the photo clearly.",
				Usage:   llm.TokenUsage{PromptTokens: 20, CompletionTokens: 10, TotalTokens: 30},
			}, nil
		},
	}); err != nil {
		t.Fatalf("reg.Register: %v", err)
	}
	defer jobs.WithLLMRegistry(reg)()

	job := jobs.ProcessAITurnJob{
		TenantID:         fix.tenantID,
		TenantUUID:       fix.tenantUUID,
		ConversationID:   fix.conversation.ID,
		ConversationUUID: fix.conversation.UUID,
		TriggerMessageID: fix.triggerMessageID,
		EnqueuedAt:       t0,
	}

	// Verify JobOptions configures RetryFor for repeated WaitAttachment releases.
	if opts := job.JobOptions(); opts.RetryFor <= 0 || opts.MaxErrors <= 0 {
		t.Fatalf("expected positive RetryFor and MaxErrors on ProcessAITurnJob, got %+v", opts)
	}

	// 1. While pending -> releases back onto queue without calling LLM.
	err = job.Handle(ctx)
	if err == nil || !strings.Contains(err.Error(), "released itself") {
		t.Fatalf("expected queue.Release error while attachment pending, got %v", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("expected 0 LLM calls while attachment pending, got %d", calls.Load())
	}

	// 2. Attachment finishes downloading -> ready -> next attempt proceeds with vision media.
	storagePath := fmt.Sprintf("tenants/%d/conversations/%d/%s.png", fix.tenantID, fix.conversation.ID, att.UUID)
	pngBytes := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR-ready")
	if err := storage.Save(ctx, storagePath, bytes.NewReader(pngBytes)); err != nil {
		t.Fatalf("storage.Save: %v", err)
	}
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		_, updateErr := db.Table("attachments").
			WhereEq("tenant_id", fix.tenantID).
			WhereEq("id", att.ID).
			Update(txCtx, db.Values{
				"storage_path": storagePath,
				"size_bytes":   int64(len(pngBytes)),
				"status":       models.AttachmentStatusReady,
			})
		return updateErr
	}); err != nil {
		t.Fatalf("mark attachment ready: %v", err)
	}

	queued := queuetest.New(client)
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("Handle ready attachment: %v", err)
	}
	if calls.Load() != 1 || !sawMedia.Load() {
		t.Fatalf("expected 1 vision LLM call with media, calls=%d sawMedia=%t", calls.Load(), sawMedia.Load())
	}
	queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
}

func TestProcessAITurnJobDirectGenerationLatencyAndNoOpenTx(t *testing.T) {
	client := newAIJobTestClient(t)
	ctx := client.Context()

	t0 := time.Date(2026, 12, 26, 19, 0, 0, 0, time.UTC)
	client.TravelTo(t0)

	fix := seedAIJobFixture(t, ctx, "job-direct-sent")
	setAIJobWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

	var txOpenDuringLLM atomic.Bool
	reg := llm.NewRegistry()
	if err := reg.Register(&stubAIJobLLMDriver{
		driverName: models.AIProviderDriverOpenAICompatible,
		fn: func(callCtx context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
			if db.InTransaction(callCtx) {
				txOpenDuringLLM.Store(true)
			}
			if req.APIKey != "sk-primary-secret-token" {
				return llm.ChatResponse{}, fmt.Errorf("unexpected api key: %q", req.APIKey)
			}
			client.Travel(275 * time.Millisecond)
			return llm.ChatResponse{
				Content:      "Here is your order update!",
				Model:        req.Model,
				FinishReason: "stop",
				Usage:        llm.TokenUsage{PromptTokens: 45, CompletionTokens: 15, TotalTokens: 60},
			}, nil
		},
	}); err != nil {
		t.Fatalf("reg.Register: %v", err)
	}
	defer jobs.WithLLMRegistry(reg)()

	queued := queuetest.New(client)
	recorder := newOfflineJobRecorder(t)

	err := (jobs.ProcessAITurnJob{
		TenantID:         fix.tenantID,
		TenantUUID:       fix.tenantUUID,
		ConversationID:   fix.conversation.ID,
		ConversationUUID: fix.conversation.UUID,
		TriggerMessageID: fix.triggerMessageID,
		EnqueuedAt:       t0,
	}).Handle(ctx)
	if err != nil {
		t.Fatalf("Handle direct generation: %v", err)
	}

	if txOpenDuringLLM.Load() {
		t.Fatal("database transaction must remain closed during primary LLM HTTP call")
	}

	msgs := loadAIJobMessages(t, ctx, fix.tenantID, fix.conversation.ID)
	if len(msgs) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(msgs))
	}
	outMsg := msgs[1]
	if outMsg.Direction != models.MessageDirectionOutbound ||
		outMsg.SenderType != models.MessageSenderTypeAgent ||
		outMsg.SenderAgentID == nil || *outMsg.SenderAgentID != fix.defaultAgent.ID ||
		outMsg.Body != "Here is your order update!" ||
		outMsg.DeliveryStatus != models.MessageDeliveryStatusPending {
		t.Fatalf("unexpected outbound message: %+v", outMsg)
	}

	logs := loadAIJobTurnLogs(t, ctx, fix.tenantID, fix.conversation.ID)
	if len(logs) != 1 {
		t.Fatalf("expected 1 turn log, got %d", len(logs))
	}
	tl := logs[0]
	if tl.Outcome != models.AITurnLogOutcomeSent ||
		tl.ResponseMessageID == nil || *tl.ResponseMessageID != outMsg.ID ||
		tl.RetryCount != 0 ||
		tl.PrimaryLatencyMS == nil || *tl.PrimaryLatencyMS != 275 ||
		tl.TotalLatencyMS == nil || *tl.TotalLatencyMS != 275 ||
		tl.TotalTokens == nil || *tl.TotalTokens != 60 {
		t.Fatalf("unexpected turn log: %+v", tl)
	}

	queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
	queued.AssertPushed(func(pushed queuetest.Job[jobs.SendOutgoingMessageJob]) bool {
		return pushed.Job.TenantID == fix.tenantID &&
			pushed.Job.TenantUUID == fix.tenantUUID &&
			pushed.Job.MessageID == outMsg.ID
	})
	assertNoAIJobBroadcasts(t, recorder)
}

func TestProcessAITurnJobJEVSupervisionRetryClarifyHandoffAndFallback(t *testing.T) {
	t0 := time.Date(2026, 12, 26, 20, 0, 0, 0, time.UTC)

	t.Run("JEV RETRY once then APPROVE sums telemetry and keeps DB closed during all HTTP calls", func(t *testing.T) {
		client := newAIJobTestClient(t)
		client.TravelTo(t0)
		ctx := client.Context()

		fix := seedAIJobFixture(t, ctx, "job-jev-retry-approve")
		setAIJobWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conversation, db.Values{
				"assigned_agent_id": fix.assignedAIAgent.ID,
			})
		}); err != nil {
			t.Fatalf("assign JEV agent: %v", err)
		}

		var primaryCalls, decisionCalls atomic.Int32
		var txOpenDuringHTTP atomic.Bool
		reg := llm.NewRegistry()
		if err := reg.Register(&stubAIJobLLMDriver{
			driverName: models.AIProviderDriverOpenAICompatible,
			fn: func(callCtx context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
				if db.InTransaction(callCtx) {
					txOpenDuringHTTP.Store(true)
				}
				if strings.Contains(req.BaseURL, "decision.example.com") {
					n := decisionCalls.Add(1)
					client.Travel(120 * time.Millisecond)
					if n == 1 {
						return llm.ChatResponse{
							Content: `{"verdict":"RETRY","reason":"Too vague","retry_feedback":"Include the return window policy."}`,
							Usage:   llm.TokenUsage{PromptTokens: 30, CompletionTokens: 12, TotalTokens: 42},
						}, nil
					}
					return llm.ChatResponse{
						Content: `{"verdict":"APPROVE","reason":"Policy accurate"}`,
						Usage:   llm.TokenUsage{PromptTokens: 35, CompletionTokens: 10, TotalTokens: 45},
					}, nil
				}

				n := primaryCalls.Add(1)
				client.Travel(200 * time.Millisecond)
				if n == 1 {
					return llm.ChatResponse{
						Content: "First vague draft.",
						Usage:   llm.TokenUsage{PromptTokens: 40, CompletionTokens: 10, TotalTokens: 50},
					}, nil
				}
				if !strings.Contains(req.SystemPrompt, "Include the return window policy.") {
					return llm.ChatResponse{}, errors.New("missing retry feedback on regeneration")
				}
				return llm.ChatResponse{
					Content: "Returns are accepted within 30 days.",
					Usage:   llm.TokenUsage{PromptTokens: 50, CompletionTokens: 14, TotalTokens: 64},
				}, nil
			},
		}); err != nil {
			t.Fatalf("reg.Register: %v", err)
		}
		defer jobs.WithLLMRegistry(reg)()

		queued := queuetest.New(client)

		err := (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		}).Handle(ctx)
		if err != nil {
			t.Fatalf("Handle JEV retry->approve: %v", err)
		}

		if txOpenDuringHTTP.Load() {
			t.Fatal("DB transaction must remain closed during all primary and decision HTTP calls")
		}
		if primaryCalls.Load() != 2 || decisionCalls.Load() != 2 {
			t.Fatalf("unexpected call counts: primary=%d decision=%d", primaryCalls.Load(), decisionCalls.Load())
		}

		msgs := loadAIJobMessages(t, ctx, fix.tenantID, fix.conversation.ID)
		if len(msgs) != 2 || msgs[1].Body != "Returns are accepted within 30 days." {
			t.Fatalf("unexpected messages: %+v", msgs)
		}

		logs := loadAIJobTurnLogs(t, ctx, fix.tenantID, fix.conversation.ID)
		if len(logs) != 1 {
			t.Fatalf("expected 1 turn log, got %d", len(logs))
		}
		tl := logs[0]
		if tl.Outcome != models.AITurnLogOutcomeSent ||
			tl.JEVVerdict == nil || *tl.JEVVerdict != string(services.JEVVerdictApprove) ||
			tl.RetryCount != 1 ||
			tl.PrimaryLatencyMS == nil || *tl.PrimaryLatencyMS != 400 ||
			tl.DecisionLatencyMS == nil || *tl.DecisionLatencyMS != 240 ||
			tl.TotalLatencyMS == nil || *tl.TotalLatencyMS != 640 ||
			tl.TotalTokens == nil || *tl.TotalTokens != 201 {
			t.Fatalf("unexpected JEV turn log telemetry: %+v", tl)
		}

		queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
	})

	t.Run("JEV CLARIFY sends fused_message instead of primary draft", func(t *testing.T) {
		client := newAIJobTestClient(t)
		client.TravelTo(t0)
		ctx := client.Context()

		fix := seedAIJobFixture(t, ctx, "job-jev-clarify")
		setAIJobWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conversation, db.Values{
				"assigned_agent_id": fix.assignedAIAgent.ID,
			})
		}); err != nil {
			t.Fatalf("assign JEV agent: %v", err)
		}

		reg := llm.NewRegistry()
		if err := reg.Register(&stubAIJobLLMDriver{
			driverName: models.AIProviderDriverOpenAICompatible,
			fn: func(_ context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
				if strings.Contains(req.BaseURL, "decision.example.com") {
					return llm.ChatResponse{
						Content: `{"verdict":"CLARIFY","reason":"Ask order number","fused_message":"Could you share your order number so I can check?"}`,
						Usage:   llm.TokenUsage{PromptTokens: 18, CompletionTokens: 12, TotalTokens: 30},
					}, nil
				}
				return llm.ChatResponse{
					Content: "I can help with your order.",
					Usage:   llm.TokenUsage{PromptTokens: 20, CompletionTokens: 8, TotalTokens: 28},
				}, nil
			},
		}); err != nil {
			t.Fatalf("reg.Register: %v", err)
		}
		defer jobs.WithLLMRegistry(reg)()

		queued := queuetest.New(client)
		err := (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		}).Handle(ctx)
		if err != nil {
			t.Fatalf("Handle JEV clarify: %v", err)
		}

		msgs := loadAIJobMessages(t, ctx, fix.tenantID, fix.conversation.ID)
		if len(msgs) != 2 || msgs[1].Body != "Could you share your order number so I can check?" {
			t.Fatalf("expected fused_message outbound, got %+v", msgs)
		}
		logs := loadAIJobTurnLogs(t, ctx, fix.tenantID, fix.conversation.ID)
		if len(logs) != 1 || logs[0].JEVVerdict == nil || *logs[0].JEVVerdict != string(services.JEVVerdictClarify) {
			t.Fatalf("unexpected clarify turn log: %+v", logs)
		}
		queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
	})

	t.Run("JEV HANDOFF_HUMAN pauses AI, emits system note and Reverb broadcasts", func(t *testing.T) {
		client := newAIJobTestClient(t)
		client.TravelTo(t0)
		ctx := client.Context()

		fix := seedAIJobFixture(t, ctx, "job-jev-handoff")
		setAIJobWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conversation, db.Values{
				"assigned_agent_id": fix.assignedAIAgent.ID,
			})
		}); err != nil {
			t.Fatalf("assign JEV agent: %v", err)
		}

		reg := llm.NewRegistry()
		if err := reg.Register(&stubAIJobLLMDriver{
			driverName: models.AIProviderDriverOpenAICompatible,
			fn: func(_ context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
				if strings.Contains(req.BaseURL, "decision.example.com") {
					return llm.ChatResponse{
						Content: `{"verdict":"HANDOFF_HUMAN","reason":"Customer requested escalation"}`,
						Usage:   llm.TokenUsage{PromptTokens: 20, CompletionTokens: 8, TotalTokens: 28},
					}, nil
				}
				return llm.ChatResponse{
					Content: "Draft that gets escalated.",
					Usage:   llm.TokenUsage{PromptTokens: 22, CompletionTokens: 6, TotalTokens: 28},
				}, nil
			},
		}); err != nil {
			t.Fatalf("reg.Register: %v", err)
		}
		defer jobs.WithLLMRegistry(reg)()

		queued := queuetest.New(client)
		recorder := newOfflineJobRecorder(t)

		err := (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		}).Handle(ctx)
		if err != nil {
			t.Fatalf("Handle JEV handoff: %v", err)
		}

		conv := reloadAIJobConversation(t, ctx, fix.tenantID, fix.conversation.ID)
		if !conv.AIPaused {
			t.Fatal("expected conversation ai_paused=true")
		}
		logs := loadAIJobTurnLogs(t, ctx, fix.tenantID, fix.conversation.ID)
		if len(logs) != 1 || logs[0].Outcome != models.AITurnLogOutcomeHandoffHuman || logs[0].JEVVerdict == nil || *logs[0].JEVVerdict != string(services.JEVVerdictHandoffHuman) {
			t.Fatalf("unexpected handoff turn log: %+v", logs)
		}
		queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
		assertAIJobBroadcastCount(t, recorder, ws.EventInternalNoteCreated, 1)
		assertAIJobBroadcastCount(t, recorder, ws.EventConversationUpdated, 1)
	})

	t.Run("JEV repeated RETRY stops at max 1 retry and falls back to handoff_human with Reverb broadcasts", func(t *testing.T) {
		client := newAIJobTestClient(t)
		client.TravelTo(t0)
		ctx := client.Context()

		fix := seedAIJobFixture(t, ctx, "job-jev-retry-limit")
		setAIJobWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conversation, db.Values{
				"assigned_agent_id": fix.assignedAIAgent.ID,
			})
		}); err != nil {
			t.Fatalf("assign JEV agent: %v", err)
		}

		var primaryCalls, decisionCalls atomic.Int32
		reg := llm.NewRegistry()
		if err := reg.Register(&stubAIJobLLMDriver{
			driverName: models.AIProviderDriverOpenAICompatible,
			fn: func(_ context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
				if strings.Contains(req.BaseURL, "decision.example.com") {
					decisionCalls.Add(1)
					return llm.ChatResponse{
						Content: `{"verdict":"RETRY","reason":"Still unsafe","retry_feedback":"Try again."}`,
						Usage:   llm.TokenUsage{PromptTokens: 20, CompletionTokens: 10, TotalTokens: 30},
					}, nil
				}
				primaryCalls.Add(1)
				return llm.ChatResponse{
					Content: "Unsafe draft.",
					Usage:   llm.TokenUsage{PromptTokens: 25, CompletionTokens: 10, TotalTokens: 35},
				}, nil
			},
		}); err != nil {
			t.Fatalf("reg.Register: %v", err)
		}
		defer jobs.WithLLMRegistry(reg)()

		queued := queuetest.New(client)
		recorder := newOfflineJobRecorder(t)
		events := eventtest.New(client)

		err := (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		}).Handle(ctx)
		if err != nil {
			t.Fatalf("Handle JEV retry limit: %v", err)
		}

		if primaryCalls.Load() != 2 || decisionCalls.Load() != 2 {
			t.Fatalf("expected 2 primary and 2 decision calls, got %d / %d", primaryCalls.Load(), decisionCalls.Load())
		}

		conv := reloadAIJobConversation(t, ctx, fix.tenantID, fix.conversation.ID)
		if !conv.AIPaused {
			t.Fatal("expected conversation ai_paused=true after retry limit fallback")
		}

		logs := loadAIJobTurnLogs(t, ctx, fix.tenantID, fix.conversation.ID)
		if len(logs) != 1 || logs[0].Outcome != models.AITurnLogOutcomeFallbackHandoff || logs[0].RetryCount != 1 {
			t.Fatalf("unexpected fallback_handoff turn log: %+v", logs)
		}

		queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
		events.AssertDispatchedTimes[conversation.MessageSent](1)
		events.AssertDispatchedTimes[conversation.ConversationUpdated](1)
		assertAIJobBroadcastCount(t, recorder, ws.EventInternalNoteCreated, 1)
		assertAIJobBroadcastCount(t, recorder, ws.EventConversationUpdated, 1)
	})

	t.Run("JEV decision provider error respects jev_fallback_action=approve", func(t *testing.T) {
		client := newAIJobTestClient(t)
		client.TravelTo(t0)
		ctx := client.Context()

		fix := seedAIJobFixture(t, ctx, "job-jev-fallback-approve")
		setAIJobWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			if err := model.Update(txCtx, &fix.jevProfile, db.Values{
				"jev_fallback_action": models.AIProfileJEVFallbackActionApprove,
			}); err != nil {
				return err
			}
			return model.Update(txCtx, &fix.conversation, db.Values{
				"assigned_agent_id": fix.assignedAIAgent.ID,
			})
		}); err != nil {
			t.Fatalf("configure fallback approve: %v", err)
		}

		reg := llm.NewRegistry()
		if err := reg.Register(&stubAIJobLLMDriver{
			driverName: models.AIProviderDriverOpenAICompatible,
			fn: func(_ context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
				if strings.Contains(req.BaseURL, "decision.example.com") {
					return llm.ChatResponse{}, llm.ErrProviderTimeout
				}
				return llm.ChatResponse{
					Content: "Primary answer delivered on fallback.",
					Usage:   llm.TokenUsage{PromptTokens: 20, CompletionTokens: 10, TotalTokens: 30},
				}, nil
			},
		}); err != nil {
			t.Fatalf("reg.Register: %v", err)
		}
		defer jobs.WithLLMRegistry(reg)()

		queued := queuetest.New(client)
		err := (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		}).Handle(ctx)
		if err != nil {
			t.Fatalf("Handle JEV fallback approve: %v", err)
		}

		logs := loadAIJobTurnLogs(t, ctx, fix.tenantID, fix.conversation.ID)
		if len(logs) != 1 || logs[0].Outcome != models.AITurnLogOutcomeSent || logs[0].LastError == nil {
			t.Fatalf("unexpected fallback approve log: %+v", logs)
		}
		queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
	})
}

func TestProcessAITurnJobTx2RaceGuardAndErrorLogging(t *testing.T) {
	t0 := time.Date(2026, 12, 26, 21, 0, 0, 0, time.UTC)

	t.Run("discards reply in Tx2 when newer inbound message arrives during LLM call", func(t *testing.T) {
		client := newAIJobTestClient(t)
		client.TravelTo(t0)
		ctx := client.Context()

		fix := seedAIJobFixture(t, ctx, "job-race-newer-msg")
		setAIJobWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		reg := llm.NewRegistry()
		if err := reg.Register(&stubAIJobLLMDriver{
			driverName: models.AIProviderDriverOpenAICompatible,
			fn: func(callCtx context.Context, _ llm.ChatRequest) (llm.ChatResponse, error) {
				// Simulate a newer inbound customer message committing while LLM HTTP call is in flight.
				if err := (services.TenantContext{}).WithTenantOnlyTx(callCtx, fix.tenantID, func(txCtx context.Context) error {
					msg := models.Message{
						TenantID:       fix.tenantID,
						UUID:           str.UUID7(),
						ConversationID: fix.conversation.ID,
						Direction:      models.MessageDirectionInbound,
						SenderType:     models.MessageSenderTypeContact,
						Body:           "Wait, actually cancel that!",
						DeliveryStatus: models.MessageDeliveryStatusSent,
					}
					return model.Create(txCtx, &msg)
				}); err != nil {
					return llm.ChatResponse{}, err
				}

				return llm.ChatResponse{
					Content: "Stale AI reply that must be discarded.",
					Usage:   llm.TokenUsage{PromptTokens: 15, CompletionTokens: 8, TotalTokens: 23},
				}, nil
			},
		}); err != nil {
			t.Fatalf("reg.Register: %v", err)
		}
		defer jobs.WithLLMRegistry(reg)()

		queued := queuetest.New(client)
		recorder := newOfflineJobRecorder(t)

		err := (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		}).Handle(ctx)
		if err != nil {
			t.Fatalf("Handle race discard: %v", err)
		}

		logs := loadAIJobTurnLogs(t, ctx, fix.tenantID, fix.conversation.ID)
		if len(logs) != 1 || logs[0].Outcome != models.AITurnLogOutcomeDiscardedRace ||
			logs[0].ResponseMessageID != nil ||
			logs[0].Reason == nil || *logs[0].Reason != services.RaceReasonNewerInboundMessage {
			t.Fatalf("unexpected discarded_race turn log: %+v", logs)
		}

		msgs := loadAIJobMessages(t, ctx, fix.tenantID, fix.conversation.ID)
		if len(msgs) != 2 {
			t.Fatalf("expected only 2 inbound messages (no outbound AI reply), got %d", len(msgs))
		}
		queued.AssertNothingPushed()
		assertNoAIJobBroadcasts(t, recorder)
	})

	t.Run("persists error turn log with sanitized error and fails job on primary provider failure", func(t *testing.T) {
		client := newAIJobTestClient(t)
		client.TravelTo(t0)
		ctx := client.Context()

		fix := seedAIJobFixture(t, ctx, "job-primary-error")
		setAIJobWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		reg := llm.NewRegistry()
		if err := reg.Register(&stubAIJobLLMDriver{
			driverName: models.AIProviderDriverOpenAICompatible,
			fn: func(_ context.Context, _ llm.ChatRequest) (llm.ChatResponse, error) {
				return llm.ChatResponse{}, fmt.Errorf("%w: Authorization: Bearer sk-secret-leak-999", llm.ErrProviderUpstream)
			},
		}); err != nil {
			t.Fatalf("reg.Register: %v", err)
		}
		defer jobs.WithLLMRegistry(reg)()

		queued := queuetest.New(client)
		err := (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		}).Handle(ctx)
		if err == nil {
			t.Fatal("expected error from Handle on primary provider failure")
		}
		if strings.Contains(err.Error(), "sk-secret-leak-999") {
			t.Fatalf("returned error leaked raw secret: %v", err)
		}

		logs := loadAIJobTurnLogs(t, ctx, fix.tenantID, fix.conversation.ID)
		if len(logs) != 1 || logs[0].Outcome != models.AITurnLogOutcomeError || logs[0].LastError == nil {
			t.Fatalf("unexpected error turn log: %+v", logs)
		}
		if strings.Contains(*logs[0].LastError, "sk-secret-leak-999") {
			t.Fatalf("persisted last_error leaked raw secret: %v", *logs[0].LastError)
		}
		queued.AssertNothingPushed()
	})

	t.Run("persists error turn log with retry_count=1 when JEV regeneration fails", func(t *testing.T) {
		client := newAIJobTestClient(t)
		client.TravelTo(t0)
		ctx := client.Context()

		fix := seedAIJobFixture(t, ctx, "job-jev-regen-error")
		setAIJobWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conversation, db.Values{
				"assigned_agent_id": fix.assignedAIAgent.ID,
			})
		}); err != nil {
			t.Fatalf("assign JEV agent: %v", err)
		}

		var primaryCalls atomic.Int32
		reg := llm.NewRegistry()
		if err := reg.Register(&stubAIJobLLMDriver{
			driverName: models.AIProviderDriverOpenAICompatible,
			fn: func(_ context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
				if strings.Contains(req.BaseURL, "decision.example.com") {
					client.Travel(90 * time.Millisecond)
					return llm.ChatResponse{
						Content: `{"verdict":"RETRY","reason":"Needs detail","retry_feedback":"Add refund timeline."}`,
						Usage:   llm.TokenUsage{PromptTokens: 20, CompletionTokens: 10, TotalTokens: 30},
					}, nil
				}
				n := primaryCalls.Add(1)
				client.Travel(110 * time.Millisecond)
				if n == 1 {
					return llm.ChatResponse{
						Content: "Draft 1",
						Usage:   llm.TokenUsage{PromptTokens: 30, CompletionTokens: 12, TotalTokens: 42},
					}, nil
				}
				return llm.ChatResponse{}, llm.ErrProviderRateLimited
			},
		}); err != nil {
			t.Fatalf("reg.Register: %v", err)
		}
		defer jobs.WithLLMRegistry(reg)()

		err := (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		}).Handle(ctx)
		if err == nil {
			t.Fatal("expected error when JEV regeneration fails")
		}

		logs := loadAIJobTurnLogs(t, ctx, fix.tenantID, fix.conversation.ID)
		if len(logs) != 1 || logs[0].Outcome != models.AITurnLogOutcomeError || logs[0].RetryCount != 1 {
			t.Fatalf("unexpected regen error turn log: %+v", logs)
		}
		if logs[0].TotalTokens == nil || *logs[0].TotalTokens != 72 || logs[0].TotalLatencyMS == nil || *logs[0].TotalLatencyMS != 310 {
			t.Fatalf("expected accumulated pass1+regen metrics (tokens=72, latency=310), got tokens=%v latency=%v", logs[0].TotalTokens, logs[0].TotalLatencyMS)
		}
	})
}

func TestProcessAITurnJobPropagatesPostCommitDispatchAndBroadcastErrors(t *testing.T) {
	t0 := time.Date(2026, 12, 26, 22, 0, 0, 0, time.UTC)

	t.Run("propagates SendOutgoingMessageJob queue dispatch failure after Tx2 commit", func(t *testing.T) {
		dispatchErr := errors.New("redis queue unavailable")
		failingQueueOpt := laraveltest.OptionFunc(func(_ testing.TB, opts *laravel.Options) {
			opts.QueueConnections = map[string]queue.Connection{
				"failing-ai-queue": {
					Driver: failingAIQueueDriver{err: dispatchErr},
					Queue:  "default",
				},
			}
		})
		client := newAIJobTestClient(t, failingQueueOpt, laraveltest.Queue("failing-ai-queue"))
		client.TravelTo(t0)
		ctx := client.Context()

		fix := seedAIJobFixture(t, ctx, "job-dispatch-err")
		setAIJobWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		reg := llm.NewRegistry()
		if err := reg.Register(&stubAIJobLLMDriver{
			driverName: models.AIProviderDriverOpenAICompatible,
			fn: func(_ context.Context, _ llm.ChatRequest) (llm.ChatResponse, error) {
				return llm.ChatResponse{
					Content: "Committed reply whose queue push fails.",
					Usage:   llm.TokenUsage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15},
				}, nil
			},
		}); err != nil {
			t.Fatalf("reg.Register: %v", err)
		}
		defer jobs.WithLLMRegistry(reg)()

		err := (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		}).Handle(ctx)
		if !errors.Is(err, dispatchErr) {
			t.Fatalf("Handle err = %v, want %v", err, dispatchErr)
		}

		// Tx2 changes remain committed even when post-commit dispatch fails.
		logs := loadAIJobTurnLogs(t, ctx, fix.tenantID, fix.conversation.ID)
		if len(logs) != 1 || logs[0].Outcome != models.AITurnLogOutcomeSent {
			t.Fatalf("expected committed sent turn log despite dispatch error, got %+v", logs)
		}
	})

	t.Run("propagates Reverb broadcast error after handoff Tx2 commit", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen ephemeral port: %v", err)
		}
		_, port, err := net.SplitHostPort(ln.Addr().String())
		if err != nil {
			_ = ln.Close()
			t.Fatalf("split host port: %v", err)
		}
		_ = ln.Close()

		// The reverb broadcaster and its env are bound per test so that neither
		// the sibling subtest above nor any other test in this package can
		// change whether the post-commit broadcast below fails.
		t.Setenv("BROADCAST_CONNECTION", "reverb")
		t.Setenv("REVERB_APP_ID", "1001")
		t.Setenv("REVERB_APP_KEY", "test-reverb-key")
		t.Setenv("REVERB_APP_SECRET", "test-reverb-secret")
		t.Setenv("REVERB_HOST", "127.0.0.1")
		t.Setenv("REVERB_PORT", port)
		t.Setenv("REVERB_SCHEME", "http")

		client := newAIJobTestClient(t, laraveltest.Env(map[string]string{
			"BROADCAST_CONNECTION": "reverb",
			"REVERB_APP_ID":        "1001",
			"REVERB_APP_KEY":       "test-reverb-key",
			"REVERB_APP_SECRET":    "test-reverb-secret",
			"REVERB_HOST":          "127.0.0.1",
			"REVERB_PORT":          port,
			"REVERB_SCHEME":        "http",
		}))
		// Clear any broadcaster another test installed before this one and
		// restore the previous broadcaster when this subtest finishes.
		t.Cleanup(jobs.WithBroadcaster(ws.DefaultBroadcaster()))
		client.TravelTo(t0)
		ctx := client.Context()

		fix := seedAIJobFixture(t, ctx, "job-bcast-err")
		setAIJobWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			// Clear handoff_message so SendOutgoingMessageJob is not queued and
			// the InternalNote broadcast triggers directly; the fake Reverb port
			// below is closed, so that broadcast cannot reach a live server and
			// the resulting transport error must propagate out of Handle.
			//
			// AIProfile has no ai_enabled/ai_paused columns: the only profile
			// flag that can make the turn skip is is_active, so that is
			// re-asserted here. Pause state lives on the conversation, so it is
			// cleared explicitly because the sibling subtest above can leave the
			// conversation paused, which would make the turn skip without any
			// post-commit broadcast to fail.
			if err := model.Update(txCtx, &fix.defaultProfile, db.Values{
				"handoff_message": nil,
				"is_active":       true,
			}); err != nil {
				return err
			}
			if err := model.Update(txCtx, &fix.conversation, db.Values{
				"ai_paused":       false,
				"ai_paused_at":    nil,
				"ai_pause_reason": nil,
			}); err != nil {
				return err
			}
			att := models.Attachment{
				TenantID:         fix.tenantID,
				UUID:             str.UUID7(),
				ConversationID:   fix.conversation.ID,
				MessageID:        fix.triggerMessageID,
				StorageDisk:      models.AttachmentStorageDiskLocal,
				StoragePath:      "",
				OriginalFilename: "doc.pdf",
				MimeType:         "application/pdf",
				SizeBytes:        128,
				Status:           models.AttachmentStatusReady,
			}
			return model.Create(txCtx, &att)
		}); err != nil {
			t.Fatalf("setup handoff broadcast error fixture: %v", err)
		}

		err = (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		}).Handle(ctx)
		if err == nil {
			t.Fatal("expected Reverb broadcast error to propagate from Handle")
		}

		conv := reloadAIJobConversation(t, ctx, fix.tenantID, fix.conversation.ID)
		if !conv.AIPaused {
			t.Fatal("expected conversation ai_paused=true to remain committed on broadcast failure")
		}
	})
}

func TestProcessAITurnJobRegisteredInAllAndRoundTripsThroughDatabaseQueue(t *testing.T) {
	registered := false
	wantType := reflect.TypeOf(jobs.ProcessAITurnJob{})
	for _, entry := range jobs.All {
		if reflect.TypeOf(entry) == wantType {
			registered = true
			break
		}
	}
	if !registered {
		t.Fatal("ProcessAITurnJob is not registered in jobs.All")
	}

	client := newAIJobTestClient(t, laraveltest.Queue("database"))
	t0 := time.Date(2026, 12, 26, 22, 30, 0, 0, time.UTC)
	client.TravelTo(t0)
	ctx := client.Context()

	fix := seedAIJobFixture(t, ctx, "job-queue-roundtrip")
	setAIJobWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		return model.Update(txCtx, &fix.conversation, db.Values{
			"ai_paused": true,
		})
	}); err != nil {
		t.Fatalf("pause ai: %v", err)
	}

	if _, err := queue.Dispatch(ctx, jobs.ProcessAITurnJob{
		TenantID:         fix.tenantID,
		TenantUUID:       fix.tenantUUID,
		ConversationID:   fix.conversation.ID,
		ConversationUUID: fix.conversation.UUID,
		TriggerMessageID: fix.triggerMessageID,
		EnqueuedAt:       t0,
	}); err != nil {
		t.Fatalf("dispatch ProcessAITurnJob: %v", err)
	}

	rawPayload, err := db.SelectOne[string](ctx, `SELECT payload FROM jobs ORDER BY id DESC LIMIT 1`)
	if err != nil {
		t.Fatalf("query raw jobs.payload: %v", err)
	}
	var envelope struct {
		Job  string         `json:"job"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(rawPayload), &envelope); err != nil {
		t.Fatalf("unmarshal raw jobs.payload: %v (raw=%s)", err, rawPayload)
	}
	if !strings.Contains(envelope.Job, "ProcessAITurnJob") {
		t.Fatalf("enqueued payload job = %q, want ProcessAITurnJob", envelope.Job)
	}
	gotKeys := make([]string, 0, len(envelope.Data))
	for k := range envelope.Data {
		gotKeys = append(gotKeys, k)
	}
	slices.Sort(gotKeys)
	wantKeys := []string{
		"conversation_id",
		"conversation_uuid",
		"enqueued_at",
		"tenant_id",
		"tenant_uuid",
		"trigger_message_id",
	}
	if !slices.Equal(gotKeys, wantKeys) {
		t.Fatalf("enqueued jobs.payload data keys = %v, want %v (raw=%s)", gotKeys, wantKeys, rawPayload)
	}
	if envelope.Data["tenant_uuid"] != fix.tenantUUID {
		t.Fatalf("payload.data.tenant_uuid = %v, want %q", envelope.Data["tenant_uuid"], fix.tenantUUID)
	}
	if envelope.Data["conversation_uuid"] != fix.conversation.UUID {
		t.Fatalf("payload.data.conversation_uuid = %v, want %q", envelope.Data["conversation_uuid"], fix.conversation.UUID)
	}
	enqueuedAtStr, ok := envelope.Data["enqueued_at"].(string)
	if !ok {
		t.Fatalf("payload.data.enqueued_at = %T (%v), want RFC3339 string", envelope.Data["enqueued_at"], envelope.Data["enqueued_at"])
	}
	parsedEnqueuedAt, err := time.Parse(time.RFC3339Nano, enqueuedAtStr)
	if err != nil || !parsedEnqueuedAt.Equal(t0) {
		t.Fatalf("payload.data.enqueued_at = %q (err=%v), want %v", enqueuedAtStr, err, t0)
	}
	if envelope.Data["tenant_id"] != float64(fix.tenantID) {
		t.Fatalf("payload.data.tenant_id = %v, want %d", envelope.Data["tenant_id"], fix.tenantID)
	}
	if envelope.Data["conversation_id"] != float64(fix.conversation.ID) {
		t.Fatalf("payload.data.conversation_id = %v, want %d", envelope.Data["conversation_id"], fix.conversation.ID)
	}
	if envelope.Data["trigger_message_id"] != float64(fix.triggerMessageID) {
		t.Fatalf("payload.data.trigger_message_id = %v, want %d", envelope.Data["trigger_message_id"], fix.triggerMessageID)
	}

	client.Command("queue:work --stop-when-empty").AssertSuccessful()
	client.AssertDatabaseCount("jobs", 0)
	client.AssertDatabaseCount("failed_jobs", 0)

	logs := loadAIJobTurnLogs(t, ctx, fix.tenantID, fix.conversation.ID)
	if len(logs) != 1 || logs[0].Outcome != models.AITurnLogOutcomeSkippedPreturn {
		t.Fatalf("expected 1 skipped_preturn log after worker round-trip, got %+v", logs)
	}
}

func TestSanitizedQueueError(t *testing.T) {
	primaryMsg := "ai generation: primary provider timed out"
	blank := "   \n\t  "
	secretErr := errors.New("upstream 401 Authorization: Bearer sk-or-v1-secret12345 tenant_id=42")
	blankErr := errors.New("   \t\n ")

	cases := []struct {
		name string
		in   *string
		want string
	}{
		{
			name: "nil input returns default fallback",
			in:   nil,
			want: "process ai turn: failed",
		},
		{
			name: "blank input returns default fallback",
			in:   &blank,
			want: "process ai turn: failed",
		},
		{
			name: "primary sanitized error preserved",
			in:   &primaryMsg,
			want: primaryMsg,
		},
		{
			name: "sanitizedTurnError from primary error with secret",
			in:   jobs.SanitizedTurnErrorForTest(nil, secretErr),
			want: "upstream 401 Authorization: [REDACTED] tenant_id=[REDACTED]",
		},
		{
			name: "sanitizedTurnError from blank fallback error uses default",
			in:   jobs.SanitizedTurnErrorForTest(nil, blankErr),
			want: "process ai turn: failed",
		},
		{
			name: "sanitizedTurnError with both inputs nil uses default",
			in:   jobs.SanitizedTurnErrorForTest(nil, nil),
			want: "process ai turn: failed",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := jobs.SanitizedQueueErrorForTest(tc.in)
			if got == nil {
				t.Fatal("SanitizedQueueErrorForTest returned nil, want non-nil error")
			}
			if got.Error() != tc.want {
				t.Fatalf("SanitizedQueueErrorForTest = %q, want %q", got.Error(), tc.want)
			}
		})
	}
}

func TestProcessAITurnJobKnowledgeRetrievalOnceWithJEVAndTelemetry(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)

	t.Run("proceeds once outside tx with coalesced query, forwards knowledge to primary/JEV/persistence without second retrieval on retry", func(t *testing.T) {
		client := newAIJobTestClient(t)
		client.TravelTo(t0)
		ctx := client.Context()

		fix := seedAIJobFixture(t, ctx, "job-rag-jev")
		setAIJobWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		var secondTriggerID int64
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			if err := model.Update(txCtx, &fix.conversation, db.Values{
				"assigned_agent_id": fix.assignedAIAgent.ID,
			}); err != nil {
				return err
			}

			// Previous turn boundary (must not be included in current-turn coalesced query).
			oldOutbound := models.Message{
				TenantID:       fix.tenantID,
				UUID:           str.UUID7(),
				ConversationID: fix.conversation.ID,
				Direction:      models.MessageDirectionOutbound,
				SenderType:     models.MessageSenderTypeAgent,
				SenderAgentID:  &fix.assignedAIAgent.ID,
				Body:           "Previous AI reply",
				DeliveryStatus: models.MessageDeliveryStatusSent,
				CreatedAt:      t0.Add(1 * time.Second),
			}
			if err := model.Create(txCtx, &oldOutbound); err != nil {
				return err
			}

			burst1 := models.Message{
				TenantID:       fix.tenantID,
				UUID:           str.UUID7(),
				ConversationID: fix.conversation.ID,
				Direction:      models.MessageDirectionInbound,
				SenderType:     models.MessageSenderTypeContact,
				Body:           "  First   coalesced question  ",
				DeliveryStatus: models.MessageDeliveryStatusSent,
				CreatedAt:      t0.Add(2 * time.Second),
			}
			if err := model.Create(txCtx, &burst1); err != nil {
				return err
			}

			burst2 := models.Message{
				TenantID:       fix.tenantID,
				UUID:           str.UUID7(),
				ConversationID: fix.conversation.ID,
				Direction:      models.MessageDirectionInbound,
				SenderType:     models.MessageSenderTypeContact,
				Body:           strings.Repeat("a", services.DefaultMaxRetrievalQueryRunes+50),
				DeliveryStatus: models.MessageDeliveryStatusSent,
				CreatedAt:      t0.Add(3 * time.Second),
			}
			if err := model.Create(txCtx, &burst2); err != nil {
				return err
			}
			secondTriggerID = burst2.ID
			return nil
		}); err != nil {
			t.Fatalf("seed coalesced burst: %v", err)
		}

		customHTTPClient := &http.Client{Timeout: 7 * time.Second}
		var retrieveCalls atomic.Int32
		var txOpenDuringRetrieve atomic.Bool
		var capturedInput services.KnowledgeRetrievalInput

		var primaryCalls, decisionCalls atomic.Int32
		reg := llm.NewRegistry()
		if err := reg.Register(&stubAIJobLLMDriver{
			driverName: models.AIProviderDriverOpenAICompatible,
			fn: func(callCtx context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
				if strings.Contains(req.BaseURL, "decision.example.com") {
					n := decisionCalls.Add(1)
					client.Travel(40 * time.Millisecond)
					if n == 1 {
						return llm.ChatResponse{
							Content: `{"verdict":"RETRY","reason":"Need return days","retry_feedback":"Cite the 30-day policy."}`,
							Usage:   llm.TokenUsage{PromptTokens: 20, CompletionTokens: 10, TotalTokens: 30},
						}, nil
					}
					return llm.ChatResponse{
						Content: `{"verdict":"APPROVE","reason":"Grounded"}`,
						Usage:   llm.TokenUsage{PromptTokens: 25, CompletionTokens: 10, TotalTokens: 35},
					}, nil
				}

				n := primaryCalls.Add(1)
				if !strings.Contains(req.SystemPrompt, "30-day policy applies to all orders.") {
					return llm.ChatResponse{}, fmt.Errorf("primary attempt %d missing retrieved knowledge in system prompt", n)
				}
				client.Travel(100 * time.Millisecond)
				if n == 1 {
					return llm.ChatResponse{
						Content: "Initial draft.",
						Usage:   llm.TokenUsage{PromptTokens: 30, CompletionTokens: 10, TotalTokens: 40},
					}, nil
				}
				return llm.ChatResponse{
					Content: "A 30-day return policy applies.",
					Usage:   llm.TokenUsage{PromptTokens: 40, CompletionTokens: 12, TotalTokens: 52},
				}, nil
			},
		}); err != nil {
			t.Fatalf("reg.Register: %v", err)
		}
		defer jobs.WithLLMRegistry(reg)()
		defer jobs.WithLLMHTTPClient(customHTTPClient)()

		itemUUID := str.UUID7()
		colUUID := str.UUID7()
		defer jobs.WithKnowledgeRetriever(&stubAIJobKnowledgeRetriever{
			fn: func(retCtx context.Context, input services.KnowledgeRetrievalInput) (services.KnowledgeRetrievalResult, error) {
				retrieveCalls.Add(1)
				if db.InTransaction(retCtx) {
					txOpenDuringRetrieve.Store(true)
				}
				capturedInput = input
				client.Travel(25 * time.Millisecond)
				return services.KnowledgeRetrievalResult{
					RetrievalMode: services.RetrievalModeHybrid,
					AlwaysInclude: []services.RetrievedSnippet{
						{
							ItemUUID:       itemUUID,
							CollectionUUID: colUUID,
							Title:          "Returns",
							Content:        "30-day policy applies to all orders.",
							Priority:       1,
							Source:         services.RetrievalSourceAlwaysInclude,
						},
					},
					OnDemand: []services.RetrievedChunk{
						{
							ChunkUUID:      str.UUID7(),
							ItemUUID:       itemUUID,
							CollectionUUID: colUUID,
							ChunkIndex:     0,
							Title:          "Shipping",
							Content:        "Free shipping over $50.",
							Source:         services.RetrievalSourceHybrid,
							Score:          0.91,
						},
					},
					TurnLogChunks: []services.TurnLogRetrievedChunk{
						{
							ItemUUID:       itemUUID,
							CollectionUUID: colUUID,
							ChunkIndex:     0,
							Source:         services.RetrievalSourceHybrid,
							Score:          0.91,
						},
					},
					EmbeddingPromptTokens: 18,
					EmbeddingLatencyMS:    15,
					RetrievalLatencyMS:    25,
				}, nil
			},
		})()

		queued := queuetest.New(client)
		err := (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: secondTriggerID,
			EnqueuedAt:       t0.Add(3 * time.Second),
		}).Handle(ctx)
		if err != nil {
			t.Fatalf("Handle: %v", err)
		}

		if retrieveCalls.Load() != 1 {
			t.Fatalf("retrieveCalls = %d, want 1 (including across JEV RETRY)", retrieveCalls.Load())
		}
		if txOpenDuringRetrieve.Load() {
			t.Fatal("database transaction must remain closed during Retrieve")
		}
		if capturedInput.TenantID != fix.tenantID {
			t.Fatalf("TenantID = %d, want %d", capturedInput.TenantID, fix.tenantID)
		}
		if capturedInput.AIProfileID != fix.jevProfile.ID {
			t.Fatalf("AIProfileID = %d, want %d", capturedInput.AIProfileID, fix.jevProfile.ID)
		}
		if capturedInput.EmbedRegistry != reg {
			t.Fatal("expected resolved EmbedRegistry to match overrideLLMRegistry")
		}
		if capturedInput.HTTPClient != customHTTPClient {
			t.Fatal("expected resolved HTTPClient to match overrideLLMClient")
		}
		if strings.Contains(capturedInput.Query, "Hello AI") || strings.Contains(capturedInput.Query, "Previous AI reply") {
			t.Fatalf("query unexpectedly included pre-outbound messages: %q", capturedInput.Query)
		}
		if !strings.HasPrefix(capturedInput.Query, "First   coalesced question\na") {
			t.Fatalf("query did not join coalesced inbound burst: %q", capturedInput.Query[:min(60, len(capturedInput.Query))])
		}
		if utf8.RuneCountInString(capturedInput.Query) != services.DefaultMaxRetrievalQueryRunes {
			t.Fatalf("query rune length = %d, want bounded %d", utf8.RuneCountInString(capturedInput.Query), services.DefaultMaxRetrievalQueryRunes)
		}
		if primaryCalls.Load() != 2 || decisionCalls.Load() != 2 {
			t.Fatalf("primaryCalls=%d decisionCalls=%d, want 2/2", primaryCalls.Load(), decisionCalls.Load())
		}

		logs := loadAIJobTurnLogs(t, ctx, fix.tenantID, fix.conversation.ID)
		if len(logs) != 1 {
			t.Fatalf("expected 1 turn log, got %d", len(logs))
		}
		tl := logs[0]
		if tl.RetrievalMode == nil || *tl.RetrievalMode != services.RetrievalModeHybrid {
			t.Fatalf("RetrievalMode = %v, want %q", tl.RetrievalMode, services.RetrievalModeHybrid)
		}
		if tl.EmbeddingPromptTokens != 18 {
			t.Fatalf("EmbeddingPromptTokens = %d, want 18", tl.EmbeddingPromptTokens)
		}
		if tl.EmbeddingLatencyMS != 15 || tl.RetrievalLatencyMS != 25 {
			t.Fatalf("embedding/retrieval latency = %d/%d, want 15/25", tl.EmbeddingLatencyMS, tl.RetrievalLatencyMS)
		}
		// Primary (40+52=92) + Decision (30+35=65) + Embedding (18) = 175
		if tl.TotalTokens == nil || *tl.TotalTokens != 175 {
			t.Fatalf("TotalTokens = %v, want 175", tl.TotalTokens)
		}
		// Primary (200) + Decision (80) + Embedding (15) + Retrieval (25) = 320
		if tl.TotalLatencyMS == nil || *tl.TotalLatencyMS != 320 {
			t.Fatalf("TotalLatencyMS = %v, want 320", tl.TotalLatencyMS)
		}
		if len(tl.RetrievedChunks.V) != 1 {
			t.Fatalf("RetrievedChunks len = %d, want 1", len(tl.RetrievedChunks.V))
		}
		queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
	})

	t.Run("defaults to PostgresHybridKnowledgeRetriever when override is nil", func(t *testing.T) {
		client := newAIJobTestClient(t)
		client.TravelTo(t0)
		ctx := client.Context()

		fix := seedAIJobFixture(t, ctx, "job-rag-default")
		setAIJobWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			col := models.KnowledgeCollection{
				TenantID:   fix.tenantID,
				UUID:       str.UUID7(),
				Name:       "Default Policy",
				Slug:       "default-policy",
				Kind:       models.KnowledgeCollectionKindBusinessSnippets,
				Visibility: models.KnowledgeCollectionVisibilityAIOnly,
				IsActive:   true,
			}
			if err := model.Create(txCtx, &col); err != nil {
				return err
			}
			item := models.KnowledgeItem{
				TenantID:      fix.tenantID,
				UUID:          str.UUID7(),
				CollectionID:  col.ID,
				Slug:          "store-hours",
				Title:         "Store Hours",
				Content:       "Open Monday through Friday 9am to 6pm.",
				InjectionMode: models.KnowledgeItemInjectionModeAlwaysInclude,
				Priority:      1,
				ContentHash:   "hash-store-hours",
				IsActive:      true,
				IndexStatus:   models.KnowledgeItemIndexStatusReady,
			}
			if err := model.Create(txCtx, &item); err != nil {
				return err
			}
			bridge := models.AIProfileKnowledgeCollection{
				TenantID:     fix.tenantID,
				AIProfileID:  fix.defaultProfile.ID,
				CollectionID: col.ID,
				Priority:     1,
				MaxChunks:    3,
			}
			return model.Create(txCtx, &bridge)
		}); err != nil {
			t.Fatalf("seed always_include collection: %v", err)
		}

		var sawHours bool
		reg := llm.NewRegistry()
		if err := reg.Register(&stubAIJobLLMDriver{
			driverName: models.AIProviderDriverOpenAICompatible,
			fn: func(_ context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
				if strings.Contains(req.SystemPrompt, "Open Monday through Friday 9am to 6pm.") {
					sawHours = true
				}
				return llm.ChatResponse{
					Content: "We are open Monday through Friday.",
					Usage:   llm.TokenUsage{PromptTokens: 20, CompletionTokens: 8, TotalTokens: 28},
				}, nil
			},
		}); err != nil {
			t.Fatalf("reg.Register: %v", err)
		}
		defer jobs.WithLLMRegistry(reg)()

		queued := queuetest.New(client)
		err := (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		}).Handle(ctx)
		if err != nil {
			t.Fatalf("Handle default retriever: %v", err)
		}
		if !sawHours {
			t.Fatal("expected default PostgresHybridKnowledgeRetriever to inject always_include knowledge")
		}
		logs := loadAIJobTurnLogs(t, ctx, fix.tenantID, fix.conversation.ID)
		if len(logs) != 1 || logs[0].RetrievalMode == nil || *logs[0].RetrievalMode != services.RetrievalModeAlwaysOnly {
			t.Fatalf("expected retrieval_mode always_only, got %+v", logs)
		}
		queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
	})

	t.Run("persists sanitized error and fails without calling LLM when Retrieve fails", func(t *testing.T) {
		client := newAIJobTestClient(t)
		client.TravelTo(t0)
		ctx := client.Context()

		fix := seedAIJobFixture(t, ctx, "job-rag-error")
		setAIJobWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		var llmCalls atomic.Int32
		reg := llm.NewRegistry()
		if err := reg.Register(&stubAIJobLLMDriver{
			driverName: models.AIProviderDriverOpenAICompatible,
			fn: func(_ context.Context, _ llm.ChatRequest) (llm.ChatResponse, error) {
				llmCalls.Add(1)
				return llm.ChatResponse{Content: "unreachable"}, nil
			},
		}); err != nil {
			t.Fatalf("reg.Register: %v", err)
		}
		defer jobs.WithLLMRegistry(reg)()
		defer jobs.WithKnowledgeRetriever(&stubAIJobKnowledgeRetriever{
			fn: func(context.Context, services.KnowledgeRetrievalInput) (services.KnowledgeRetrievalResult, error) {
				return services.KnowledgeRetrievalResult{}, errors.New("db query failed Authorization: Bearer sk-or-v1-secret999")
			},
		})()

		err := (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		}).Handle(ctx)
		if err == nil {
			t.Fatal("expected error when Retrieve fails")
		}
		if llmCalls.Load() != 0 {
			t.Fatalf("llmCalls = %d, want 0 when Retrieve fails", llmCalls.Load())
		}
		if strings.Contains(err.Error(), "sk-or-v1-secret999") {
			t.Fatalf("returned error leaked secret: %v", err)
		}

		logs := loadAIJobTurnLogs(t, ctx, fix.tenantID, fix.conversation.ID)
		if len(logs) != 1 || logs[0].Outcome != models.AITurnLogOutcomeError || logs[0].LastError == nil {
			t.Fatalf("expected 1 sanitized error turn log, got %+v", logs)
		}
		if strings.Contains(*logs[0].LastError, "sk-or-v1-secret999") {
			t.Fatalf("persisted last_error leaked secret: %q", *logs[0].LastError)
		}
	})
}

func TestProcessAITurnJobZeroRetrievalOnAllNonProceedExits(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 11, 0, 0, 0, time.UTC)

	assertZeroRetrieval := func(t *testing.T, name string, setup func(t *testing.T, client *laraveltest.Client, ctx context.Context, fix *aiTurnJobFixture) error) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			client := newAIJobTestClient(t)
			client.TravelTo(t0)
			ctx := client.Context()

			fix := seedAIJobFixture(t, ctx, "zero-ret-"+name)
			setAIJobWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))
			_ = queuetest.New(client)
			_ = newOfflineJobRecorder(t)

			var retrieveCalls, embedCalls, llmCalls atomic.Int32
			reg := llm.NewRegistry()
			if err := reg.Register(&stubAIJobLLMDriver{
				driverName: models.AIProviderDriverOpenAICompatible,
				fn: func(_ context.Context, _ llm.ChatRequest) (llm.ChatResponse, error) {
					llmCalls.Add(1)
					return llm.ChatResponse{Content: "unreachable"}, nil
				},
				embedFn: func(_ context.Context, _ llm.EmbedRequest) (llm.EmbedResponse, error) {
					embedCalls.Add(1)
					return llm.EmbedResponse{}, errors.New("unreachable embed")
				},
			}); err != nil {
				t.Fatalf("reg.Register: %v", err)
			}
			defer jobs.WithLLMRegistry(reg)()
			defer jobs.WithKnowledgeRetriever(&stubAIJobKnowledgeRetriever{
				fn: func(context.Context, services.KnowledgeRetrievalInput) (services.KnowledgeRetrievalResult, error) {
					retrieveCalls.Add(1)
					return services.KnowledgeRetrievalResult{EmbeddingPromptTokens: 99}, nil
				},
			})()

			if err := setup(t, client, ctx, &fix); err != nil {
				t.Fatalf("setup %s: %v", name, err)
			}

			if retrieveCalls.Load() != 0 {
				t.Fatalf("retrieveCalls = %d, want 0", retrieveCalls.Load())
			}
			if embedCalls.Load() != 0 {
				t.Fatalf("embedCalls = %d, want 0", embedCalls.Load())
			}
			if llmCalls.Load() != 0 {
				t.Fatalf("llmCalls = %d, want 0", llmCalls.Load())
			}

			logs := loadAIJobTurnLogs(t, ctx, fix.tenantID, fix.conversation.ID)
			for _, tl := range logs {
				if tl.EmbeddingPromptTokens != 0 {
					t.Fatalf("EmbeddingPromptTokens = %d, want 0 on %s", tl.EmbeddingPromptTokens, name)
				}
			}
		})
	}

	assertZeroRetrieval(t, "absorbed_burst", func(t *testing.T, _ *laraveltest.Client, ctx context.Context, fix *aiTurnJobFixture) error {
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			msg2 := models.Message{
				TenantID:       fix.tenantID,
				UUID:           str.UUID7(),
				ConversationID: fix.conversation.ID,
				Direction:      models.MessageDirectionInbound,
				SenderType:     models.MessageSenderTypeContact,
				Body:           "Newer burst message",
				DeliveryStatus: models.MessageDeliveryStatusSent,
			}
			return model.Create(txCtx, &msg2)
		}); err != nil {
			return err
		}
		return (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		}).Handle(ctx)
	})

	assertZeroRetrieval(t, "human_agent_handling", func(t *testing.T, _ *laraveltest.Client, ctx context.Context, fix *aiTurnJobFixture) error {
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			userID, err := db.SelectOne[int64](txCtx, `SELECT user_id FROM tenant_users WHERE tenant_id = ? LIMIT 1`, fix.tenantID)
			if err != nil {
				return err
			}
			human := models.Agent{
				TenantID:    fix.tenantID,
				UUID:        str.UUID7(),
				Kind:        models.AgentKindHuman,
				UserID:      &userID,
				DisplayName: "Human Agent",
				IsActive:    true,
			}
			if err := model.Create(txCtx, &human); err != nil {
				return err
			}
			return model.Update(txCtx, &fix.conversation, db.Values{"assigned_agent_id": human.ID})
		}); err != nil {
			return err
		}
		return (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		}).Handle(ctx)
	})

	assertZeroRetrieval(t, "ai_paused", func(t *testing.T, _ *laraveltest.Client, ctx context.Context, fix *aiTurnJobFixture) error {
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conversation, db.Values{"ai_paused": true})
		}); err != nil {
			return err
		}
		return (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		}).Handle(ctx)
	})

	assertZeroRetrieval(t, "expired_24h_window", func(t *testing.T, _ *laraveltest.Client, ctx context.Context, fix *aiTurnJobFixture) error {
		setAIJobWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(-1*time.Minute))
		return (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		}).Handle(ctx)
	})

	assertZeroRetrieval(t, "media_handoff_human", func(t *testing.T, _ *laraveltest.Client, ctx context.Context, fix *aiTurnJobFixture) error {
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			att := models.Attachment{
				TenantID:         fix.tenantID,
				UUID:             str.UUID7(),
				ConversationID:   fix.conversation.ID,
				MessageID:        fix.triggerMessageID,
				StorageDisk:      models.AttachmentStorageDiskLocal,
				StoragePath:      "",
				OriginalFilename: "receipt.png",
				MimeType:         "image/png",
				SizeBytes:        512,
				Status:           models.AttachmentStatusPending,
			}
			return model.Create(txCtx, &att)
		}); err != nil {
			return err
		}
		return (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		}).Handle(ctx)
	})

	assertZeroRetrieval(t, "media_ask_text", func(t *testing.T, _ *laraveltest.Client, ctx context.Context, fix *aiTurnJobFixture) error {
		askMsg := "Describe the image in text."
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			if err := model.Update(txCtx, &fix.defaultProfile, db.Values{
				"media_policy":           models.AIProfileMediaPolicyAskText,
				"media_ask_text_message": askMsg,
			}); err != nil {
				return err
			}
			att := models.Attachment{
				TenantID:         fix.tenantID,
				UUID:             str.UUID7(),
				ConversationID:   fix.conversation.ID,
				MessageID:        fix.triggerMessageID,
				StorageDisk:      models.AttachmentStorageDiskLocal,
				StoragePath:      "",
				OriginalFilename: "receipt.png",
				MimeType:         "image/png",
				SizeBytes:        512,
				Status:           models.AttachmentStatusPending,
			}
			return model.Create(txCtx, &att)
		}); err != nil {
			return err
		}
		return (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		}).Handle(ctx)
	})

	assertZeroRetrieval(t, "conversation_not_open", func(t *testing.T, _ *laraveltest.Client, ctx context.Context, fix *aiTurnJobFixture) error {
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conversation, db.Values{
				"status": models.ConversationStatusResolved,
			})
		}); err != nil {
			return err
		}
		return (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		}).Handle(ctx)
	})

	assertZeroRetrieval(t, "wait_attachment", func(t *testing.T, _ *laraveltest.Client, ctx context.Context, fix *aiTurnJobFixture) error {
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			if err := model.Update(txCtx, &fix.defaultProfile, db.Values{
				"media_policy": models.AIProfileMediaPolicyAnalyzeWithAI,
			}); err != nil {
				return err
			}
			att := models.Attachment{
				TenantID:         fix.tenantID,
				UUID:             str.UUID7(),
				ConversationID:   fix.conversation.ID,
				MessageID:        fix.triggerMessageID,
				StorageDisk:      models.AttachmentStorageDiskLocal,
				StoragePath:      "",
				OriginalFilename: "receipt.png",
				MimeType:         "image/png",
				SizeBytes:        512,
				Status:           models.AttachmentStatusPending,
			}
			return model.Create(txCtx, &att)
		}); err != nil {
			return err
		}
		err := (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		}).Handle(ctx)
		if err == nil || !strings.Contains(err.Error(), "released itself") {
			return fmt.Errorf("expected queue.Release error for wait_attachment, got %v", err)
		}
		return nil
	})

	assertZeroRetrieval(t, "media_vision_unsupported", func(t *testing.T, _ *laraveltest.Client, ctx context.Context, fix *aiTurnJobFixture) error {
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			if err := model.Update(txCtx, &fix.primaryModel, db.Values{
				"supports_vision": false,
			}); err != nil {
				return err
			}
			if err := model.Update(txCtx, &fix.defaultProfile, db.Values{
				"media_policy": models.AIProfileMediaPolicyAnalyzeWithAI,
			}); err != nil {
				return err
			}
			att := models.Attachment{
				TenantID:         fix.tenantID,
				UUID:             str.UUID7(),
				ConversationID:   fix.conversation.ID,
				MessageID:        fix.triggerMessageID,
				StorageDisk:      models.AttachmentStorageDiskLocal,
				StoragePath:      "tenants/1/receipt.png",
				OriginalFilename: "receipt.png",
				MimeType:         "image/png",
				SizeBytes:        512,
				Status:           models.AttachmentStatusReady,
			}
			return model.Create(txCtx, &att)
		}); err != nil {
			return err
		}
		return (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		}).Handle(ctx)
	})

	assertZeroRetrieval(t, "attachment_failed_fallback", func(t *testing.T, _ *laraveltest.Client, ctx context.Context, fix *aiTurnJobFixture) error {
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			if err := model.Update(txCtx, &fix.defaultProfile, db.Values{
				"media_policy": models.AIProfileMediaPolicyAnalyzeWithAI,
			}); err != nil {
				return err
			}
			att := models.Attachment{
				TenantID:         fix.tenantID,
				UUID:             str.UUID7(),
				ConversationID:   fix.conversation.ID,
				MessageID:        fix.triggerMessageID,
				StorageDisk:      models.AttachmentStorageDiskLocal,
				StoragePath:      "",
				OriginalFilename: "receipt.png",
				MimeType:         "image/png",
				SizeBytes:        0,
				Status:           models.AttachmentStatusFailed,
			}
			return model.Create(txCtx, &att)
		}); err != nil {
			return err
		}
		return (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		}).Handle(ctx)
	})
}
