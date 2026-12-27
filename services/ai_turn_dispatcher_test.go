package services_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/queuetest"
	"go.laravel.com/str"

	"app/models"
	"app/services"
	"app/tests"
)

type stubAITurnJob struct {
	TenantID         int64     `json:"tenant_id"`
	TenantUUID       string    `json:"tenant_uuid"`
	ConversationID   int64     `json:"conversation_id"`
	ConversationUUID string    `json:"conversation_uuid"`
	TriggerMessageID int64     `json:"trigger_message_id"`
	EnqueuedAt       time.Time `json:"enqueued_at"`
}

func (stubAITurnJob) Handle(context.Context) error {
	return nil
}

type unregisteredAITurnJob struct{}

func (unregisteredAITurnJob) Handle(context.Context) error {
	return nil
}

type failingQueueDriver struct {
	err error
}

func (d failingQueueDriver) Push(context.Context, string, []byte, time.Duration) error {
	return d.err
}

func (failingQueueDriver) Reserve(context.Context, []string) (queue.Reserved, error) {
	return nil, nil
}

func (failingQueueDriver) Clear(context.Context, string) (int64, error) {
	return 0, nil
}

func newStubAITurnJobBuilder() services.AITurnJobBuilder {
	return func(p services.AITurnJobPayload) any {
		return stubAITurnJob{
			TenantID:         p.TenantID,
			TenantUUID:       p.TenantUUID,
			ConversationID:   p.ConversationID,
			ConversationUUID: p.ConversationUUID,
			TriggerMessageID: p.TriggerMessageID,
			EnqueuedAt:       p.EnqueuedAt,
		}
	}
}

type aiTurnTestFixture struct {
	tenantID         int64
	tenantUUID       string
	contactID        int64
	defaultAgent     models.Agent
	assignedAIAgent  models.Agent
	humanAgent       models.Agent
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

func seedAITurnFixture(t *testing.T, ctx context.Context, slug string) aiTurnTestFixture {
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
	`, "AI Turn Tenant "+slug, slug)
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
	`, "Human Agent "+slug, fmt.Sprintf("ai-turn-%s@example.test", slug))
	if err != nil {
		t.Fatalf("insert user %s: %v", slug, err)
	}

	var fix aiTurnTestFixture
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
		fix.contactID = contact.ID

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

		humanAgent := models.Agent{
			TenantID:    tenantRow.ID,
			UUID:        str.UUID7(),
			Kind:        models.AgentKindHuman,
			UserID:      &userID,
			DisplayName: "Human Agent " + slug,
			IsActive:    true,
		}
		if err := model.Create(txCtx, &humanAgent); err != nil {
			return fmt.Errorf("create human agent: %w", err)
		}
		fix.humanAgent = humanAgent

		primaryProvider := models.AIProvider{
			TenantID: tenantRow.ID,
			Name:     "Primary Provider " + slug,
			BaseURL:  "https://api.example.com/v1",
			IsActive: true,
		}
		if err := model.Create(txCtx, &primaryProvider); err != nil {
			return fmt.Errorf("create primary provider: %w", err)
		}
		fix.primaryProvider = primaryProvider

		decisionProvider := models.AIProvider{
			TenantID: tenantRow.ID,
			Name:     "Decision Provider " + slug,
			BaseURL:  "https://decision.example.com/v1",
			IsActive: true,
		}
		if err := model.Create(txCtx, &decisionProvider); err != nil {
			return fmt.Errorf("create decision provider: %w", err)
		}
		fix.decisionProvider = decisionProvider

		primaryModel := models.AIModel{
			TenantID:     tenantRow.ID,
			AIProviderID: primaryProvider.ID,
			Name:         "Primary Model",
			ModelSlug:    "openai/gpt-4o-mini",
			IsActive:     true,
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

		defaultProfile := models.AIProfile{
			TenantID:         tenantRow.ID,
			Name:             "Default Profile " + slug,
			PrimaryModelID:   primaryModel.ID,
			CoalesceWindowMS: models.AIProfileDefaultCoalesceWindowMS,
			MediaPolicy:      models.AIProfileMediaPolicyHandoffHuman,
			IsActive:         true,
		}
		if err := model.Create(txCtx, &defaultProfile); err != nil {
			return fmt.Errorf("create default profile: %w", err)
		}
		fix.defaultProfile = defaultProfile

		jevRules := "Verify refund eligibility."
		jevProfile := models.AIProfile{
			TenantID:          tenantRow.ID,
			Name:              "JEV Profile " + slug,
			JEVEnabled:        true,
			JEVRules:          &jevRules,
			JEVFallbackAction: models.AIProfileJEVFallbackActionHandoffHuman,
			MediaPolicy:       models.AIProfileMediaPolicyAskText,
			CoalesceWindowMS:  6000,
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
			Overrides: db.NewJSON(map[string]any{
				"coalesce_window_ms": 2500,
				"media_policy":       models.AIProfileMediaPolicyAnalyzeWithAI,
				"unknown_setting":    "ignored",
			}),
		}
		if err := model.Create(txCtx, &assignedConfig); err != nil {
			return fmt.Errorf("create assigned agent ai config: %w", err)
		}
		fix.assignedConfig = assignedConfig

		inbox := models.Inbox{
			TenantID:         tenantRow.ID,
			UUID:             str.UUID7(),
			Name:             "Inbox " + slug,
			Channel:          models.InboxChannelWhatsApp,
			EncryptedConfig:  "enc",
			WebhookSecret:    "sec",
			DefaultAIAgentID: &defaultAgent.ID,
			IsActive:         true,
		}
		if err := model.Create(txCtx, &inbox); err != nil {
			return fmt.Errorf("create inbox: %w", err)
		}
		fix.inbox = inbox

		conv := models.Conversation{
			TenantID:        tenantRow.ID,
			UUID:            str.UUID7(),
			InboxID:         inbox.ID,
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
		t.Fatalf("seed ai turn fixture %s: %v", slug, err)
	}

	return fix
}

func TestResolveEligibleAITurnConfigGuards(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedAITurnFixture(t, ctx, "guards")

	if _, _, err := services.ResolveEligibleAITurnConfig(nil, fix.tenantID, fix.conversation.ID); err == nil {
		t.Fatal("expected error for nil context")
	}
	if _, _, err := services.ResolveEligibleAITurnConfig(ctx, 0, fix.conversation.ID); err == nil {
		t.Fatal("expected error for non-positive tenantID")
	}
	if _, _, err := services.ResolveEligibleAITurnConfig(ctx, fix.tenantID, 0); err == nil {
		t.Fatal("expected error for non-positive conversationID")
	}
	if _, _, err := services.ResolveEligibleAITurnConfig(ctx, fix.tenantID, fix.conversation.ID); err == nil {
		t.Fatal("expected error when called outside an active transaction")
	}

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', '', true)"); err != nil {
			return err
		}
		_, _, err := services.ResolveEligibleAITurnConfig(txCtx, fix.tenantID, fix.conversation.ID)
		if err == nil || !strings.Contains(err.Error(), "app.current_tenant_id") {
			return fmt.Errorf("expected unset app.current_tenant_id error, got %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID+1, func(txCtx context.Context) error {
		_, _, err := services.ResolveEligibleAITurnConfig(txCtx, fix.tenantID, fix.conversation.ID)
		if err == nil || !strings.Contains(err.Error(), "does not match") {
			return fmt.Errorf("expected mismatched app.current_tenant_id error, got %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestResolveEligibleAITurnConfigPrecedenceOverridesAndNoMutation(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedAITurnFixture(t, ctx, "precedence")

	// 1. Unassigned conversation falls back to inbox.default_ai_agent_id without mutating assigned_agent_id.
	var resolved services.EligibleAITurnConfig
	var eligible bool
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		resolved, eligible, err = services.ResolveEligibleAITurnConfig(txCtx, fix.tenantID, fix.conversation.ID)
		return err
	}); err != nil {
		t.Fatalf("resolve default agent config: %v", err)
	}
	if !eligible {
		t.Fatal("expected unassigned conversation with active default AI agent to be eligible")
	}
	if resolved.Agent.ID != fix.defaultAgent.ID ||
		resolved.AgentAIConfig.ID != fix.defaultConfig.ID ||
		resolved.Profile.ID != fix.defaultProfile.ID ||
		resolved.PrimaryModel.ID != fix.primaryModel.ID ||
		resolved.PrimaryProvider.ID != fix.primaryProvider.ID {
		t.Fatalf("unexpected resolved default config: %+v", resolved)
	}
	if resolved.DecisionModel != nil || resolved.DecisionProvider != nil {
		t.Fatalf("expected nil decision model/provider when jev_enabled=false, got %+v / %+v", resolved.DecisionModel, resolved.DecisionProvider)
	}
	if resolved.EffectiveCoalesceWindowMS != models.AIProfileDefaultCoalesceWindowMS {
		t.Fatalf("EffectiveCoalesceWindowMS = %d, want %d", resolved.EffectiveCoalesceWindowMS, models.AIProfileDefaultCoalesceWindowMS)
	}
	if resolved.EffectiveMediaPolicy != models.AIProfileMediaPolicyHandoffHuman {
		t.Fatalf("EffectiveMediaPolicy = %q, want %q", resolved.EffectiveMediaPolicy, models.AIProfileMediaPolicyHandoffHuman)
	}

	// Verify assigned_agent_id was NOT mutated by ResolveEligibleAITurnConfig.
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		conv, err := model.Query[models.Conversation]().
			WhereEq("tenant_id", fix.tenantID).
			WhereEq("id", fix.conversation.ID).
			First(txCtx)
		if err != nil {
			return err
		}
		if conv.AssignedAgentID != nil {
			return fmt.Errorf("expected AssignedAgentID to remain nil, got %d", *conv.AssignedAgentID)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// 2. Assigned AI agent takes precedence over inbox.default_ai_agent_id, loads JEV decision model/provider, and merges overrides.
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		if err := model.Update(txCtx, &fix.conversation, db.Values{
			"assigned_agent_id": fix.assignedAIAgent.ID,
		}); err != nil {
			return err
		}

		var err error
		resolved, eligible, err = services.ResolveEligibleAITurnConfig(txCtx, fix.tenantID, fix.conversation.ID)
		return err
	}); err != nil {
		t.Fatalf("resolve assigned agent config: %v", err)
	}
	if !eligible {
		t.Fatal("expected assigned AI agent conversation to be eligible")
	}
	if resolved.Agent.ID != fix.assignedAIAgent.ID || resolved.Profile.ID != fix.jevProfile.ID {
		t.Fatalf("expected assigned AI agent & JEV profile, got agent=%d profile=%d", resolved.Agent.ID, resolved.Profile.ID)
	}
	if resolved.DecisionModel == nil || resolved.DecisionModel.ID != fix.decisionModel.ID {
		t.Fatalf("expected DecisionModel %d, got %+v", fix.decisionModel.ID, resolved.DecisionModel)
	}
	if resolved.DecisionProvider == nil || resolved.DecisionProvider.ID != fix.decisionProvider.ID {
		t.Fatalf("expected DecisionProvider %d, got %+v", fix.decisionProvider.ID, resolved.DecisionProvider)
	}
	if resolved.EffectiveCoalesceWindowMS != 2500 {
		t.Fatalf("EffectiveCoalesceWindowMS = %d, want overridden 2500", resolved.EffectiveCoalesceWindowMS)
	}
	if resolved.EffectiveMediaPolicy != models.AIProfileMediaPolicyAnalyzeWithAI {
		t.Fatalf("EffectiveMediaPolicy = %q, want overridden %q", resolved.EffectiveMediaPolicy, models.AIProfileMediaPolicyAnalyzeWithAI)
	}

	// 3. Overrides of 0ms and invalid JSONB overrides behave properly through real DB JSONB round-trip.
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		if err := model.Update(txCtx, &fix.assignedConfig, db.Values{
			"overrides": db.NewJSON(map[string]any{"coalesce_window_ms": 0}),
		}); err != nil {
			return err
		}
		zeroCfg, ok, err := services.ResolveEligibleAITurnConfig(txCtx, fix.tenantID, fix.conversation.ID)
		if err != nil || !ok {
			return fmt.Errorf("resolve 0ms override = (%v, %v)", ok, err)
		}
		if zeroCfg.EffectiveCoalesceWindowMS != 0 {
			return fmt.Errorf("EffectiveCoalesceWindowMS = %d, want 0", zeroCfg.EffectiveCoalesceWindowMS)
		}

		if err := model.Update(txCtx, &fix.assignedConfig, db.Values{
			"overrides": db.NewJSON(map[string]any{
				"coalesce_window_ms": 1234.5,
				"media_policy":       "invalid_policy",
			}),
		}); err != nil {
			return err
		}
		fallbackCfg, ok, err := services.ResolveEligibleAITurnConfig(txCtx, fix.tenantID, fix.conversation.ID)
		if err != nil || !ok {
			return fmt.Errorf("resolve invalid override = (%v, %v)", ok, err)
		}
		if fallbackCfg.EffectiveCoalesceWindowMS != 6000 {
			return fmt.Errorf("EffectiveCoalesceWindowMS = %d, want profile baseline 6000", fallbackCfg.EffectiveCoalesceWindowMS)
		}
		if fallbackCfg.EffectiveMediaPolicy != models.AIProfileMediaPolicyAskText {
			return fmt.Errorf("EffectiveMediaPolicy = %q, want profile baseline %q", fallbackCfg.EffectiveMediaPolicy, models.AIProfileMediaPolicyAskText)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestResolveEligibleAITurnConfigIneligibilityRules(t *testing.T) {
	assertIneligible := func(t *testing.T, name string, mutate func(ctx context.Context, fix *aiTurnTestFixture) error) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			client := tests.New(t)
			ctx := client.Context()
			fix := seedAITurnFixture(t, ctx, "inelig-"+strings.ReplaceAll(name, " ", "-"))

			if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
				if mutate != nil {
					if err := mutate(txCtx, &fix); err != nil {
						return err
					}
				}
				cfg, ok, err := services.ResolveEligibleAITurnConfig(txCtx, fix.tenantID, fix.conversation.ID)
				if err != nil {
					return fmt.Errorf("unexpected error: %w", err)
				}
				if ok {
					return fmt.Errorf("expected ineligible, got %+v", cfg)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}

	assertIneligible(t, "conversation missing", func(_ context.Context, fix *aiTurnTestFixture) error {
		fix.conversation.ID += 999999
		return nil
	})

	assertIneligible(t, "conversation abandoned", func(ctx context.Context, fix *aiTurnTestFixture) error {
		return model.Update(ctx, &fix.conversation, db.Values{"status": models.ConversationStatusAbandoned})
	})

	assertIneligible(t, "conversation resolved", func(ctx context.Context, fix *aiTurnTestFixture) error {
		return model.Update(ctx, &fix.conversation, db.Values{"status": models.ConversationStatusResolved})
	})

	assertIneligible(t, "conversation ai_paused", func(ctx context.Context, fix *aiTurnTestFixture) error {
		return model.Update(ctx, &fix.conversation, db.Values{"ai_paused": true})
	})

	assertIneligible(t, "inbox inactive", func(ctx context.Context, fix *aiTurnTestFixture) error {
		return model.Update(ctx, &fix.inbox, db.Values{"is_active": false})
	})

	assertIneligible(t, "inbox soft deleted", func(ctx context.Context, fix *aiTurnTestFixture) error {
		now := time.Now().UTC()
		return model.Update(ctx, &fix.inbox, db.Values{"deleted_at": &now})
	})

	assertIneligible(t, "no assigned agent and no default agent", func(ctx context.Context, fix *aiTurnTestFixture) error {
		return model.Update(ctx, &fix.inbox, db.Values{"default_ai_agent_id": nil})
	})

	assertIneligible(t, "assigned human agent does not fall back to default AI agent", func(ctx context.Context, fix *aiTurnTestFixture) error {
		return model.Update(ctx, &fix.conversation, db.Values{"assigned_agent_id": fix.humanAgent.ID})
	})

	assertIneligible(t, "assigned inactive AI agent does not fall back to default AI agent", func(ctx context.Context, fix *aiTurnTestFixture) error {
		if err := model.Update(ctx, &fix.assignedAIAgent, db.Values{"is_active": false}); err != nil {
			return err
		}
		return model.Update(ctx, &fix.conversation, db.Values{"assigned_agent_id": fix.assignedAIAgent.ID})
	})

	assertIneligible(t, "default agent inactive", func(ctx context.Context, fix *aiTurnTestFixture) error {
		return model.Update(ctx, &fix.defaultAgent, db.Values{"is_active": false})
	})

	assertIneligible(t, "default agent is human", func(ctx context.Context, fix *aiTurnTestFixture) error {
		return model.Update(ctx, &fix.inbox, db.Values{"default_ai_agent_id": fix.humanAgent.ID})
	})

	assertIneligible(t, "missing agent_ai_configs row", func(ctx context.Context, fix *aiTurnTestFixture) error {
		return model.Delete(ctx, &fix.defaultConfig)
	})

	assertIneligible(t, "inactive ai_profile", func(ctx context.Context, fix *aiTurnTestFixture) error {
		return model.Update(ctx, &fix.defaultProfile, db.Values{"is_active": false})
	})

	assertIneligible(t, "inactive primary model", func(ctx context.Context, fix *aiTurnTestFixture) error {
		return model.Update(ctx, &fix.primaryModel, db.Values{"is_active": false})
	})

	assertIneligible(t, "inactive primary provider", func(ctx context.Context, fix *aiTurnTestFixture) error {
		return model.Update(ctx, &fix.primaryProvider, db.Values{"is_active": false})
	})

	assertIneligible(t, "jev enabled with inactive decision model", func(ctx context.Context, fix *aiTurnTestFixture) error {
		if err := model.Update(ctx, &fix.decisionModel, db.Values{"is_active": false}); err != nil {
			return err
		}
		return model.Update(ctx, &fix.conversation, db.Values{"assigned_agent_id": fix.assignedAIAgent.ID})
	})

	assertIneligible(t, "jev enabled with inactive decision provider", func(ctx context.Context, fix *aiTurnTestFixture) error {
		if err := model.Update(ctx, &fix.decisionProvider, db.Values{"is_active": false}); err != nil {
			return err
		}
		return model.Update(ctx, &fix.conversation, db.Values{"assigned_agent_id": fix.assignedAIAgent.ID})
	})
}

func TestResolveEligibleAITurnConfigCrossTenantIsolation(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fixOne := seedAITurnFixture(t, ctx, "rls-one")
	fixTwo := seedAITurnFixture(t, ctx, "rls-two")

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		for _, stmt := range []string{
			"GRANT USAGE ON SCHEMA public TO krm_app",
			"GRANT SELECT ON conversations, inboxes, agents, agent_ai_configs, ai_profiles, ai_models, ai_providers TO krm_app",
			"SET LOCAL ROLE krm_app",
		} {
			if _, err := db.Exec(txCtx, stmt); err != nil {
				return err
			}
		}
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", fixTwo.tenantID)); err != nil {
			return err
		}

		cfg, ok, err := services.ResolveEligibleAITurnConfig(txCtx, fixTwo.tenantID, fixOne.conversation.ID)
		if err != nil {
			return fmt.Errorf("unexpected error on cross-tenant resolve: %w", err)
		}
		if ok {
			return fmt.Errorf("expected tenant 2 to receive ineligible for tenant 1 conversation, got %+v", cfg)
		}

		// Tenant 2's own conversation remains eligible under krm_app RLS.
		cfgTwo, okTwo, err := services.ResolveEligibleAITurnConfig(txCtx, fixTwo.tenantID, fixTwo.conversation.ID)
		if err != nil {
			return fmt.Errorf("unexpected error on tenant 2 own resolve: %w", err)
		}
		if !okTwo || cfgTwo.Agent.ID != fixTwo.defaultAgent.ID {
			return fmt.Errorf("expected tenant 2 conversation eligible, got (%v, %+v)", okTwo, cfgTwo)
		}

		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDispatchAITurnValidationDelayPayloadAndErrors(t *testing.T) {
	registerStubOpt := laraveltest.OptionFunc(func(_ testing.TB, opts *laravel.Options) {
		opts.Jobs = append(opts.Jobs, stubAITurnJob{})
	})

	t.Run("resolves in tx then dispatches post-commit with effective delay, trimmed UUIDs, and clock-stamped EnqueuedAt", func(t *testing.T) {
		client := tests.New(t, registerStubOpt)
		ctx := client.Context()
		queued := queuetest.New(client)

		now := time.Date(2026, 12, 26, 18, 30, 0, 0, time.UTC)
		client.TravelTo(now)

		fix := seedAITurnFixture(t, ctx, "dispatch-ok")

		// Use assigned AI agent (coalesce_window_ms override = 2500).
		var cfg services.EligibleAITurnConfig
		var eligible bool
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			if err := model.Update(txCtx, &fix.conversation, db.Values{
				"assigned_agent_id": fix.assignedAIAgent.ID,
			}); err != nil {
				return err
			}
			var err error
			cfg, eligible, err = services.ResolveEligibleAITurnConfig(txCtx, fix.tenantID, fix.conversation.ID)
			return err
		}); err != nil {
			t.Fatalf("resolve inside tx: %v", err)
		}
		if !eligible {
			t.Fatal("expected eligible config")
		}

		jobID, err := services.DispatchAITurn(ctx, services.AITurnDispatchInput{
			TenantID:         fix.tenantID,
			TenantUUID:       "  " + fix.tenantUUID + " \n",
			ConversationID:   fix.conversation.ID,
			ConversationUUID: "\t " + fix.conversation.UUID + "  ",
			TriggerMessageID: fix.triggerMessageID,
		}, cfg, newStubAITurnJobBuilder())
		if err != nil {
			t.Fatalf("DispatchAITurn error = %v", err)
		}
		if jobID == "" {
			t.Fatal("expected non-empty queue.JobID")
		}

		queued.AssertPushedTimes[stubAITurnJob](1)
		queued.AssertPushed(func(pushed queuetest.Job[stubAITurnJob]) bool {
			return pushed.ID == jobID &&
				pushed.Delay == 2500*time.Millisecond &&
				pushed.Job.TenantID == fix.tenantID &&
				pushed.Job.TenantUUID == fix.tenantUUID &&
				pushed.Job.ConversationID == fix.conversation.ID &&
				pushed.Job.ConversationUUID == fix.conversation.UUID &&
				pushed.Job.TriggerMessageID == fix.triggerMessageID &&
				pushed.Job.EnqueuedAt.Equal(now)
		})
	})

	t.Run("handles 0ms immediate delay and normalizes out-of-range coalesce values to 4000ms", func(t *testing.T) {
		client := tests.New(t, registerStubOpt)
		ctx := client.Context()
		queued := queuetest.New(client)

		now := time.Date(2026, 12, 26, 19, 0, 0, 0, time.UTC)
		client.TravelTo(now)

		input := services.AITurnDispatchInput{
			TenantID:         11,
			TenantUUID:       "11111111-1111-4111-8111-111111111111",
			ConversationID:   22,
			ConversationUUID: "22222222-2222-4222-8222-222222222222",
			TriggerMessageID: 33,
		}

		if _, err := services.DispatchAITurn(ctx, input, services.EligibleAITurnConfig{EffectiveCoalesceWindowMS: 0}, newStubAITurnJobBuilder()); err != nil {
			t.Fatalf("dispatch 0ms: %v", err)
		}
		if _, err := services.DispatchAITurn(ctx, input, services.EligibleAITurnConfig{EffectiveCoalesceWindowMS: -5}, newStubAITurnJobBuilder()); err != nil {
			t.Fatalf("dispatch negative: %v", err)
		}
		if _, err := services.DispatchAITurn(ctx, input, services.EligibleAITurnConfig{EffectiveCoalesceWindowMS: 45000}, newStubAITurnJobBuilder()); err != nil {
			t.Fatalf("dispatch >30000: %v", err)
		}

		pushed := queued.Pushed[stubAITurnJob]()
		if len(pushed) != 3 {
			t.Fatalf("pushed count = %d, want 3", len(pushed))
		}
		if pushed[0].Delay != 0 {
			t.Fatalf("pushed[0].Delay = %v, want 0", pushed[0].Delay)
		}
		if pushed[1].Delay != 4000*time.Millisecond {
			t.Fatalf("pushed[1].Delay = %v, want 4s", pushed[1].Delay)
		}
		if pushed[2].Delay != 4000*time.Millisecond {
			t.Fatalf("pushed[2].Delay = %v, want 4s", pushed[2].Delay)
		}
	})

	t.Run("validates required inputs and builder", func(t *testing.T) {
		client := tests.New(t, registerStubOpt)
		ctx := client.Context()
		queued := queuetest.New(client)

		validInput := services.AITurnDispatchInput{
			TenantID:         1,
			TenantUUID:       "11111111-1111-4111-8111-111111111111",
			ConversationID:   2,
			ConversationUUID: "22222222-2222-4222-8222-222222222222",
			TriggerMessageID: 3,
		}
		validCfg := services.EligibleAITurnConfig{EffectiveCoalesceWindowMS: 4000}

		invalidCases := []struct {
			name    string
			ctx     context.Context
			input   services.AITurnDispatchInput
			builder services.AITurnJobBuilder
		}{
			{"nil context", nil, validInput, newStubAITurnJobBuilder()},
			{"zero tenant id", ctx, func() services.AITurnDispatchInput { i := validInput; i.TenantID = 0; return i }(), newStubAITurnJobBuilder()},
			{"blank tenant uuid", ctx, func() services.AITurnDispatchInput { i := validInput; i.TenantUUID = " \t "; return i }(), newStubAITurnJobBuilder()},
			{"zero conversation id", ctx, func() services.AITurnDispatchInput { i := validInput; i.ConversationID = 0; return i }(), newStubAITurnJobBuilder()},
			{"blank conversation uuid", ctx, func() services.AITurnDispatchInput { i := validInput; i.ConversationUUID = "  "; return i }(), newStubAITurnJobBuilder()},
			{"zero trigger message id", ctx, func() services.AITurnDispatchInput { i := validInput; i.TriggerMessageID = 0; return i }(), newStubAITurnJobBuilder()},
			{"nil builder", ctx, validInput, nil},
			{"builder returns nil", ctx, validInput, func(services.AITurnJobPayload) any { return nil }},
			{"builder returns typed nil pointer", ctx, validInput, func(services.AITurnJobPayload) any { var j *stubAITurnJob; return j }},
			{"builder returns unregistered job", ctx, validInput, func(services.AITurnJobPayload) any { return unregisteredAITurnJob{} }},
		}

		for _, tc := range invalidCases {
			if _, err := services.DispatchAITurn(tc.ctx, tc.input, validCfg, tc.builder); err == nil {
				t.Fatalf("%s: expected error, got nil", tc.name)
			}
		}

		queued.AssertNothingPushed()
	})

	t.Run("propagates queue driver dispatch error directly", func(t *testing.T) {
		sentinel := errors.New("queue push failed")
		failingQueueOpt := laraveltest.OptionFunc(func(_ testing.TB, opts *laravel.Options) {
			opts.Jobs = append(opts.Jobs, stubAITurnJob{})
			opts.QueueConnections = map[string]queue.Connection{
				"failing": {
					Driver: failingQueueDriver{err: sentinel},
					Queue:  "default",
				},
			}
		})
		client := tests.New(t, failingQueueOpt, laraveltest.Queue("failing"))
		ctx := client.Context()

		_, err := services.DispatchAITurn(ctx, services.AITurnDispatchInput{
			TenantID:         1,
			TenantUUID:       "11111111-1111-4111-8111-111111111111",
			ConversationID:   2,
			ConversationUUID: "22222222-2222-4222-8222-222222222222",
			TriggerMessageID: 3,
		}, services.EligibleAITurnConfig{EffectiveCoalesceWindowMS: 4000}, newStubAITurnJobBuilder())
		if !errors.Is(err, sentinel) {
			t.Fatalf("DispatchAITurn error = %v, want %v", err, sentinel)
		}
	})
}
