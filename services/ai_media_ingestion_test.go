package services_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/inbox"
	"app/models"
	"app/services"
	"app/tests"
)

type mediaIngestionFixture struct {
	tenantID     int64
	otherTenant  int64
	contact      models.Contact
	aiAgent      models.Agent
	primaryModel models.AIModel
	aiProfile    models.AIProfile
	inbox        models.Inbox
	conversation models.Conversation
}

func seedMediaIngestionFixture(t *testing.T, ctx context.Context, slug, channel, mediaIngestion, aiMediaPolicy string) mediaIngestionFixture {
	t.Helper()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	tenantA, err := db.SelectOne[int64](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id
	`, "Ingestion Tenant "+slug, slug+"-a")
	if err != nil {
		t.Fatalf("insert tenant A: %v", err)
	}
	tenantB, err := db.SelectOne[int64](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id
	`, "Other Tenant "+slug, slug+"-b")
	if err != nil {
		t.Fatalf("insert tenant B: %v", err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	fix := mediaIngestionFixture{
		tenantID:    tenantA,
		otherTenant: tenantB,
	}

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantA, func(txCtx context.Context) error {
		provider := models.AIProvider{
			TenantID: tenantA,
			Name:     "Provider " + slug,
			BaseURL:  "https://api.example.com/v1",
			IsActive: true,
		}
		if err := model.Create(txCtx, &provider); err != nil {
			return fmt.Errorf("create provider: %w", err)
		}

		primaryModel := models.AIModel{
			TenantID:       tenantA,
			AIProviderID:   provider.ID,
			Name:           "Vision Model",
			ModelSlug:      "openai/gpt-4o-mini",
			SupportsVision: true,
			IsActive:       true,
		}
		if err := model.Create(txCtx, &primaryModel); err != nil {
			return fmt.Errorf("create model: %w", err)
		}
		fix.primaryModel = primaryModel

		profile := models.AIProfile{
			TenantID:       tenantA,
			Name:           "Layer2 Profile " + slug,
			MediaPolicy:    aiMediaPolicy,
			PrimaryModelID: primaryModel.ID,
			IsActive:       true,
		}
		if err := model.Create(txCtx, &profile); err != nil {
			return fmt.Errorf("create profile: %w", err)
		}
		fix.aiProfile = profile

		aiAgent := models.Agent{
			TenantID:    tenantA,
			UUID:        str.UUID7(),
			Kind:        models.AgentKindAI,
			DisplayName: "AI Agent " + slug,
			IsActive:    true,
		}
		if err := model.Create(txCtx, &aiAgent); err != nil {
			return fmt.Errorf("create ai agent: %w", err)
		}
		fix.aiAgent = aiAgent

		agentCfg := models.AgentAIConfig{
			TenantID:    tenantA,
			AgentID:     aiAgent.ID,
			AIProfileID: profile.ID,
			Overrides:   db.NewJSON(map[string]any{"media_policy": aiMediaPolicy}),
		}
		if err := model.Create(txCtx, &agentCfg); err != nil {
			return fmt.Errorf("create agent ai config: %w", err)
		}

		inb := models.Inbox{
			TenantID:         tenantA,
			UUID:             str.UUID7(),
			Name:             "Inbox " + slug,
			Channel:          channel,
			MediaIngestion:   mediaIngestion,
			DefaultAIAgentID: &aiAgent.ID,
			IsActive:         true,
		}
		if channel == models.InboxChannelWhatsApp {
			if _, err := inbox.Create(txCtx, &inb, inbox.Config{
				"phone_number_id": "100200300",
				"access_token":    "EAA-super-secret-ingestion-token",
				"verify_token":    "verify-secret-ingestion",
				"app_secret":      "app-secret-ingestion",
			}); err != nil {
				return fmt.Errorf("create whatsapp inbox: %w", err)
			}
		} else {
			inb.EncryptedConfig = "enc-non-wa"
			inb.WebhookSecret = "sec-non-wa"
			if err := model.Create(txCtx, &inb); err != nil {
				return fmt.Errorf("create non-wa inbox: %w", err)
			}
		}
		fix.inbox = inb

		contact := models.Contact{
			TenantID: tenantA,
			UUID:     str.UUID7(),
			Name:     "Contact " + slug,
			Phone:    new("15550001111"),
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return fmt.Errorf("create contact: %w", err)
		}
		fix.contact = contact

		conv := models.Conversation{
			TenantID:        tenantA,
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
		t.Fatalf("seed media ingestion fixture: %v", err)
	}

	return fix
}

func TestWhatsAppMediaIngestionGuardsAndIsolation(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := tests.New(t, laraveltest.Env(map[string]string{"APP_KEY": appKey}))
	ctx := client.Context()

	fix := seedMediaIngestionFixture(t, ctx, "guards", models.InboxChannelWhatsApp, models.InboxMediaIngestionReject, models.AIProfileMediaPolicyAnalyzeWithAI)

	if _, err := services.ResolveWhatsAppMediaIngestion(nil, fix.tenantID, fix.inbox.ID, true); err == nil {
		t.Fatal("expected error for nil context")
	}
	if _, err := services.ResolveWhatsAppMediaIngestion(ctx, 0, fix.inbox.ID, true); err == nil {
		t.Fatal("expected error for zero tenantID")
	}
	if _, err := services.ResolveWhatsAppMediaIngestion(ctx, fix.tenantID, 0, true); err == nil {
		t.Fatal("expected error for zero inboxID")
	}
	if _, err := services.ResolveWhatsAppMediaIngestion(ctx, fix.tenantID, fix.inbox.ID, true); err == nil {
		t.Fatal("expected error outside transaction")
	}

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', '', true)"); err != nil {
			return err
		}
		_, err := services.ApplyWhatsAppMediaIngestion(txCtx, services.WhatsAppMediaIngestionInput{
			TenantID:       fix.tenantID,
			InboxID:        fix.inbox.ID,
			ConversationID: fix.conversation.ID,
			HasAttachment:  true,
		})
		if err == nil || !strings.Contains(err.Error(), "app.current_tenant_id") {
			return fmt.Errorf("expected unset app.current_tenant_id error, got %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.otherTenant, func(txCtx context.Context) error {
		_, err := services.ResolveWhatsAppMediaIngestion(txCtx, fix.tenantID, fix.inbox.ID, true)
		if err == nil || !strings.Contains(err.Error(), "does not match") {
			return fmt.Errorf("expected mismatched tenant error, got %v", err)
		}

		_, err = services.ResolveWhatsAppMediaIngestion(txCtx, fix.otherTenant, fix.inbox.ID, true)
		if err == nil {
			return fmt.Errorf("expected cross-tenant inbox lookup to fail")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Missing conversation ID on reject fails cleanly without leaking secrets.
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		_, err := services.ApplyWhatsAppMediaIngestion(txCtx, services.WhatsAppMediaIngestionInput{
			TenantID:       fix.tenantID,
			InboxID:        fix.inbox.ID,
			ConversationID: 0,
			HasAttachment:  true,
		})
		if err == nil {
			return fmt.Errorf("expected error when conversationID=0 on reject")
		}
		for _, secret := range []string{"EAA-super-secret-ingestion-token", "verify-secret-ingestion", "app-secret-ingestion", fix.inbox.EncryptedConfig, fix.inbox.WebhookSecret} {
			if strings.Contains(err.Error(), secret) {
				return fmt.Errorf("error leaked secret %q: %v", secret, err)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestWhatsAppMediaIngestionAppliesLayer1ModesIndependentOfAIProfile(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := tests.New(t, laraveltest.Env(map[string]string{"APP_KEY": appKey}))
	ctx := client.Context()

	t.Run("store mode allows attachment regardless of ai_profiles.media_policy", func(t *testing.T) {
		fix := seedMediaIngestionFixture(t, ctx, "mode-store", models.InboxChannelWhatsApp, models.InboxMediaIngestionStore, models.AIProfileMediaPolicyHandoffHuman)

		var result services.WhatsAppMediaIngestionResult
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			var err error
			result, err = services.ApplyWhatsAppMediaIngestion(txCtx, services.WhatsAppMediaIngestionInput{
				TenantID:       fix.tenantID,
				InboxID:        fix.inbox.ID,
				ConversationID: fix.conversation.ID,
				HasAttachment:  true,
			})
			return err
		}); err != nil {
			t.Fatalf("ApplyWhatsAppMediaIngestion: %v", err)
		}

		if !result.Applied || result.Mode != models.InboxMediaIngestionStore || !result.ShouldStoreAttachment || result.ShouldRejectWithReply || result.RejectionMessage != nil {
			t.Fatalf("unexpected store result: %+v", result)
		}
	})

	t.Run("ignore mode skips attachment and reply even when ai_profile analyzes media", func(t *testing.T) {
		fix := seedMediaIngestionFixture(t, ctx, "mode-ignore", models.InboxChannelWhatsApp, models.InboxMediaIngestionIgnore, models.AIProfileMediaPolicyAnalyzeWithAI)

		var (
			result   services.WhatsAppMediaIngestionResult
			msgCount int
		)
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			var err error
			result, err = services.ApplyWhatsAppMediaIngestion(txCtx, services.WhatsAppMediaIngestionInput{
				TenantID:       fix.tenantID,
				InboxID:        fix.inbox.ID,
				ConversationID: fix.conversation.ID,
				HasAttachment:  true,
			})
			if err != nil {
				return err
			}
			msgCount, err = model.Query[models.Message]().WhereEq("conversation_id", fix.conversation.ID).Count(txCtx)
			return err
		}); err != nil {
			t.Fatalf("ApplyWhatsAppMediaIngestion: %v", err)
		}

		if !result.Applied || result.Mode != models.InboxMediaIngestionIgnore || result.ShouldStoreAttachment || result.ShouldRejectWithReply || result.RejectionMessage != nil {
			t.Fatalf("unexpected ignore result: %+v", result)
		}
		if msgCount != 0 {
			t.Fatalf("message count = %d, want 0 (ignore must not create reply)", msgCount)
		}
	})

	t.Run("reject mode skips attachment and creates pending outbound system rejection message via date.Now", func(t *testing.T) {
		fix := seedMediaIngestionFixture(t, ctx, "mode-reject", models.InboxChannelWhatsApp, models.InboxMediaIngestionReject, models.AIProfileMediaPolicyAnalyzeWithAI)

		frozen := time.Date(2026, 12, 26, 20, 15, 0, 0, time.UTC)
		client.TravelTo(frozen)

		var (
			result services.WhatsAppMediaIngestionResult
			conv   models.Conversation
			msgs   []models.Message
		)
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			var err error
			result, err = services.ApplyWhatsAppMediaIngestion(txCtx, services.WhatsAppMediaIngestionInput{
				TenantID:       fix.tenantID,
				InboxID:        fix.inbox.ID,
				ConversationID: fix.conversation.ID,
				HasAttachment:  true,
			})
			if err != nil {
				return err
			}
			conv, err = model.Query[models.Conversation]().WhereEq("id", fix.conversation.ID).First(txCtx)
			if err != nil {
				return err
			}
			msgs, err = model.Query[models.Message]().WhereEq("conversation_id", fix.conversation.ID).OrderBy("id").Get(txCtx)
			return err
		}); err != nil {
			t.Fatalf("ApplyWhatsAppMediaIngestion: %v", err)
		}

		if !result.Applied || result.Mode != models.InboxMediaIngestionReject || result.ShouldStoreAttachment || !result.ShouldRejectWithReply || result.RejectionMessage == nil {
			t.Fatalf("unexpected reject result: %+v", result)
		}
		if len(msgs) != 1 {
			t.Fatalf("message count = %d, want 1", len(msgs))
		}
		msg := msgs[0]
		if msg.ID != result.RejectionMessage.ID || msg.UUID != result.RejectionMessage.UUID {
			t.Fatalf("persisted message mismatch: got %+v vs result %+v", msg, result.RejectionMessage)
		}
		if msg.Direction != models.MessageDirectionOutbound || msg.SenderType != models.MessageSenderTypeSystem || msg.SenderAgentID != nil {
			t.Fatalf("unexpected direction/sender fields: %+v", msg)
		}
		if msg.DeliveryStatus != models.MessageDeliveryStatusPending {
			t.Fatalf("delivery_status = %q, want pending", msg.DeliveryStatus)
		}
		if msg.Body != services.DefaultWhatsAppMediaRejectionMessage {
			t.Fatalf("body = %q, want %q", msg.Body, services.DefaultWhatsAppMediaRejectionMessage)
		}
		if !msg.CreatedAt.Equal(frozen) || !msg.UpdatedAt.Equal(frozen) {
			t.Fatalf("timestamps = %v/%v, want frozen %v", msg.CreatedAt, msg.UpdatedAt, frozen)
		}
		if conv.LastMessageAt == nil || !conv.LastMessageAt.Equal(frozen) {
			t.Fatalf("conversation.last_message_at = %v, want %v", conv.LastMessageAt, frozen)
		}
		if msg.ChannelMetadata.V["reason"] != "media_ingestion_rejected" || msg.ChannelMetadata.V["provider"] != models.InboxChannelWhatsApp {
			t.Fatalf("unexpected channel_metadata: %#v", msg.ChannelMetadata.V)
		}
		for _, secret := range []string{"EAA-super-secret-ingestion-token", "verify-secret-ingestion", "app-secret-ingestion", fix.inbox.EncryptedConfig, fix.inbox.WebhookSecret} {
			if strings.Contains(msg.Body, secret) || strings.Contains(fmt.Sprint(msg.ChannelMetadata.V), secret) {
				t.Fatalf("rejection message leaked secret %q", secret)
			}
		}
	})

	t.Run("non-whatsapp channel and non-attachment whatsapp messages do not trigger layer 1", func(t *testing.T) {
		nonWA := seedMediaIngestionFixture(t, ctx, "non-wa", models.InboxChannelLivechat, models.InboxMediaIngestionReject, models.AIProfileMediaPolicyHandoffHuman)
		waTextOnly := seedMediaIngestionFixture(t, ctx, "wa-text-only", models.InboxChannelWhatsApp, models.InboxMediaIngestionReject, models.AIProfileMediaPolicyHandoffHuman)

		for _, tc := range []struct {
			name string
			fix  mediaIngestionFixture
			att  bool
		}{
			{"livechat with attachment", nonWA, true},
			{"whatsapp without attachment", waTextOnly, false},
		} {
			var result services.WhatsAppMediaIngestionResult
			var msgCount int
			if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tc.fix.tenantID, func(txCtx context.Context) error {
				var err error
				result, err = services.ApplyWhatsAppMediaIngestion(txCtx, services.WhatsAppMediaIngestionInput{
					TenantID:       tc.fix.tenantID,
					InboxID:        tc.fix.inbox.ID,
					ConversationID: tc.fix.conversation.ID,
					HasAttachment:  tc.att,
				})
				if err != nil {
					return err
				}
				msgCount, err = model.Query[models.Message]().WhereEq("conversation_id", tc.fix.conversation.ID).Count(txCtx)
				return err
			}); err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			if result.Applied || result.ShouldStoreAttachment || result.ShouldRejectWithReply || result.RejectionMessage != nil {
				t.Fatalf("%s: expected non-applied result, got %+v", tc.name, result)
			}
			if msgCount != 0 {
				t.Fatalf("%s: message count = %d, want 0", tc.name, msgCount)
			}
		}
	})
}
