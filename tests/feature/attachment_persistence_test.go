package feature_test

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
	"app/tests"
)

func assertNoSensitiveModelKeys(t *testing.T, value any, path string) {
	t.Helper()

	forbidden := map[string]bool{
		"id":                true,
		"tenant_id":         true,
		"inbox_id":          true,
		"contact_id":        true,
		"conversation_id":   true,
		"message_id":        true,
		"assigned_agent_id": true,
		"sender_agent_id":   true,
		"agent_id":          true,
		"user_id":           true,
		"storage_disk":      true,
		"storage_path":      true,
		"last_error":        true,
		"encrypted_config":  true,
		"webhook_secret":    true,
	}

	switch typed := value.(type) {
	case map[string]any:
		for key, nested := range typed {
			if forbidden[key] {
				t.Fatalf("forbidden key %q exposed at %s", key, path)
			}
			assertNoSensitiveModelKeys(t, nested, path+"."+key)
		}
	case []any:
		for idx, item := range typed {
			assertNoSensitiveModelKeys(t, item, fmt.Sprintf("%s[%d]", path, idx))
		}
	}
}

func TestAttachmentModelIndependenceFromHTTPAndInertia(t *testing.T) {
	fset := token.NewFileSet()
	path := filepath.Join("..", "..", "models", "attachment.go")
	file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
	if err != nil {
		t.Fatalf("parse models/attachment.go imports: %v", err)
	}

	for _, imp := range file.Imports {
		importPath := strings.Trim(imp.Path.Value, `"`)
		if importPath == "net/http" ||
			strings.HasPrefix(importPath, "go.laravel.com/web") ||
			strings.HasPrefix(importPath, "go.laravel.com/inertia") {
			t.Fatalf("models/attachment.go must stay independent of HTTP and Inertia, found import %q", importPath)
		}
	}
}

func TestAttachmentAndConversationModelsPersistenceAndSafeJSON(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	if (models.Attachment{}).TableName() != "attachments" {
		t.Fatalf("expected attachments TableName, got %q", (models.Attachment{}).TableName())
	}
	if (models.Attachment{}).RouteKeyName() != "uuid" {
		t.Fatalf("expected attachments RouteKeyName uuid, got %q", (models.Attachment{}).RouteKeyName())
	}

	tenant1ID := insertConversationTestTenant(t, ctx, "att-model-1")
	tenant2ID := insertConversationTestTenant(t, ctx, "att-model-2")

	user1ID, err := db.SelectOne[int64](ctx, `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES ('Attachment Model User', 'att-model-1@example.test', 'hash', NOW(), NOW())
		RETURNING id
	`)
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}

	expiresAt := time.Date(2026, 12, 25, 18, 30, 0, 0, time.UTC)
	extMediaID := "wa-media-987"
	rawStoragePath := "/var/private/tenants/1/secret-folder/invoice.pdf"
	rawLastError := "s3 upload failed: secret-bucket-token-xyz"
	rawMsgError := "provider error: bearer-secret-token"

	var convID, unassignedConvID, attID int64

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenant1ID)); err != nil {
			return err
		}

		inbox := models.Inbox{
			TenantID:        tenant1ID,
			UUID:            "00000000-0000-4000-8000-000000002101",
			Name:            "WhatsApp Support",
			Channel:         models.InboxChannelWhatsApp,
			EncryptedConfig: "super-secret-encrypted-config",
			WebhookSecret:   "super-secret-webhook-key",
		}
		if err := model.Create(txCtx, &inbox); err != nil {
			return err
		}

		contact := models.Contact{
			TenantID: tenant1ID,
			UUID:     "00000000-0000-4000-8000-000000002201",
			Name:     "Alice Buyer",
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return err
		}

		if _, err := db.Exec(txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
			VALUES (?, ?, 'agent', 'online', NOW(), NOW())
		`, tenant1ID, user1ID); err != nil {
			return err
		}

		agent := models.Agent{
			TenantID:    tenant1ID,
			UUID:        "00000000-0000-4000-8000-000000002301",
			Kind:        models.AgentKindHuman,
			UserID:      &user1ID,
			DisplayName: "Agent One",
		}
		if err := model.Create(txCtx, &agent); err != nil {
			return err
		}

		// Default interaction_type and nullable messaging_window_expires_at.
		unassignedConv := models.Conversation{
			TenantID:  tenant1ID,
			UUID:      "00000000-0000-4000-8000-000000002401",
			InboxID:   inbox.ID,
			ContactID: contact.ID,
		}
		if err := model.Create(txCtx, &unassignedConv); err != nil {
			return fmt.Errorf("create default conversation: %w", err)
		}
		unassignedConvID = unassignedConv.ID

		if unassignedConv.InteractionType != models.ConversationInteractionTypeDirectMessage {
			return fmt.Errorf("expected default interaction_type %q, got %q", models.ConversationInteractionTypeDirectMessage, unassignedConv.InteractionType)
		}
		if unassignedConv.MessagingWindowExpiresAt != nil {
			return fmt.Errorf("expected nil messaging_window_expires_at, got %v", *unassignedConv.MessagingWindowExpiresAt)
		}

		// Explicit interaction_type and non-nil messaging_window_expires_at round-trip.
		conv := models.Conversation{
			TenantID:                 tenant1ID,
			UUID:                     "00000000-0000-4000-8000-000000002402",
			InboxID:                  inbox.ID,
			ContactID:                contact.ID,
			AssignedAgentID:          &agent.ID,
			InteractionType:          models.ConversationInteractionTypePostComment,
			MessagingWindowExpiresAt: &expiresAt,
		}
		if err := model.Create(txCtx, &conv); err != nil {
			return fmt.Errorf("create extended conversation: %w", err)
		}
		convID = conv.ID

		msg := models.Message{
			TenantID:       tenant1ID,
			UUID:           "00000000-0000-4000-8000-000000002501",
			ConversationID: conv.ID,
			Direction:      models.MessageDirectionOutbound,
			SenderType:     models.MessageSenderTypeAgent,
			SenderAgentID:  &agent.ID,
			Body:           "Please find the invoice attached.",
			DeliveryStatus: models.MessageDeliveryStatusFailed,
			LastError:      &rawMsgError,
		}
		if err := model.Create(txCtx, &msg); err != nil {
			return fmt.Errorf("create message: %w", err)
		}

		// Default attachment storage_disk and status via model.Create.
		defaultAtt := models.Attachment{
			TenantID:         tenant1ID,
			UUID:             "00000000-0000-4000-8000-000000002601",
			ConversationID:   conv.ID,
			MessageID:        msg.ID,
			StoragePath:      "/var/private/tenants/1/default.txt",
			OriginalFilename: "default.txt",
			MimeType:         "text/plain",
			SizeBytes:        42,
		}
		if err := model.Create(txCtx, &defaultAtt); err != nil {
			return fmt.Errorf("create default attachment: %w", err)
		}
		if defaultAtt.StorageDisk != models.AttachmentStorageDiskLocal {
			return fmt.Errorf("expected default storage_disk %q, got %q", models.AttachmentStorageDiskLocal, defaultAtt.StorageDisk)
		}
		if defaultAtt.Status != models.AttachmentStatusReady {
			return fmt.Errorf("expected default status %q, got %q", models.AttachmentStatusReady, defaultAtt.Status)
		}

		// Explicit fields and nullable external_media_id / last_error round-trip.
		att := models.Attachment{
			TenantID:         tenant1ID,
			UUID:             "00000000-0000-4000-8000-000000002602",
			ConversationID:   conv.ID,
			MessageID:        msg.ID,
			StorageDisk:      models.AttachmentStorageDiskS3,
			StoragePath:      rawStoragePath,
			OriginalFilename: "invoice.pdf",
			MimeType:         "application/pdf",
			SizeBytes:        102400,
			ExternalMediaID:  &extMediaID,
			Status:           models.AttachmentStatusFailed,
			LastError:        &rawLastError,
		}
		if err := model.Create(txCtx, &att); err != nil {
			return fmt.Errorf("create failed attachment: %w", err)
		}
		attID = att.ID

		// Eager load relationships on Attachment.
		loadedAtt, err := model.Query[models.Attachment]().
			With("tenant", "conversation", "message").
			WhereEq("id", attID).
			First(txCtx)
		if err != nil {
			return fmt.Errorf("eager load attachment: %w", err)
		}
		if !loadedAtt.RelationLoaded("tenant") || loadedAtt.Tenant == nil || loadedAtt.Tenant.ID != tenant1ID {
			return fmt.Errorf("expected loaded tenant %d, got %+v", tenant1ID, loadedAtt.Tenant)
		}
		if !loadedAtt.RelationLoaded("conversation") || loadedAtt.Conversation == nil || loadedAtt.Conversation.ID != convID {
			return fmt.Errorf("expected loaded conversation %d, got %+v", convID, loadedAtt.Conversation)
		}
		if !loadedAtt.RelationLoaded("message") || loadedAtt.Message == nil || loadedAtt.Message.ID != msg.ID {
			return fmt.Errorf("expected loaded message %d, got %+v", msg.ID, loadedAtt.Message)
		}

		// Eager load Conversation with assigned_agent (present and nil).
		loadedConv, err := model.Query[models.Conversation]().
			With("inbox", "contact", "assigned_agent").
			WhereEq("id", convID).
			First(txCtx)
		if err != nil {
			return fmt.Errorf("eager load conversation: %w", err)
		}
		if loadedConv.InteractionType != models.ConversationInteractionTypePostComment {
			return fmt.Errorf("loaded interaction_type = %q, want %q", loadedConv.InteractionType, models.ConversationInteractionTypePostComment)
		}
		if loadedConv.MessagingWindowExpiresAt == nil || !loadedConv.MessagingWindowExpiresAt.Equal(expiresAt) {
			return fmt.Errorf("loaded messaging_window_expires_at = %v, want %v", loadedConv.MessagingWindowExpiresAt, expiresAt)
		}

		loadedUnassigned, err := model.Query[models.Conversation]().
			With("inbox", "contact", "assigned_agent").
			WhereEq("id", unassignedConvID).
			First(txCtx)
		if err != nil {
			return fmt.Errorf("eager load unassigned conversation: %w", err)
		}

		// Verify safe JSON serialization via both encoding/json and encoding/json/v2.
		for _, marshalFn := range []func(any) ([]byte, error){
			json.Marshal,
			func(v any) ([]byte, error) { return jsonv2.Marshal(v) },
		} {
			attRaw, err := marshalFn(loadedAtt)
			if err != nil {
				return fmt.Errorf("marshal loaded attachment: %w", err)
			}
			for _, forbiddenValue := range []string{rawStoragePath, rawLastError, rawMsgError, "super-secret-encrypted-config", "super-secret-webhook-key"} {
				if strings.Contains(string(attRaw), forbiddenValue) {
					return fmt.Errorf("attachment JSON leaked sensitive value %q: %s", forbiddenValue, attRaw)
				}
			}

			var attDecoded map[string]any
			if err := json.Unmarshal(attRaw, &attDecoded); err != nil {
				return fmt.Errorf("unmarshal attachment JSON: %w", err)
			}
			assertNoSensitiveModelKeys(t, attDecoded, "attachment")

			if attDecoded["uuid"] != att.UUID ||
				attDecoded["original_filename"] != "invoice.pdf" ||
				attDecoded["mime_type"] != "application/pdf" ||
				attDecoded["external_media_id"] != extMediaID ||
				attDecoded["status"] != models.AttachmentStatusFailed {
				return fmt.Errorf("unexpected attachment JSON payload: %s", attRaw)
			}
			if _, hasTenant := attDecoded["tenant"].(map[string]any); !hasTenant {
				return fmt.Errorf("expected safe tenant object in attachment JSON: %s", attRaw)
			}
			if _, hasConv := attDecoded["conversation"].(map[string]any); !hasConv {
				return fmt.Errorf("expected safe conversation object in attachment JSON: %s", attRaw)
			}
			if _, hasMsg := attDecoded["message"].(map[string]any); !hasMsg {
				return fmt.Errorf("expected safe message object in attachment JSON: %s", attRaw)
			}

			convRaw, err := marshalFn(loadedConv)
			if err != nil {
				return fmt.Errorf("marshal loaded conversation: %w", err)
			}
			var convDecoded map[string]any
			if err := json.Unmarshal(convRaw, &convDecoded); err != nil {
				return fmt.Errorf("unmarshal conversation JSON: %w", err)
			}
			assertNoSensitiveModelKeys(t, convDecoded, "conversation")

			if convDecoded["uuid"] != conv.UUID ||
				convDecoded["interaction_type"] != models.ConversationInteractionTypePostComment ||
				convDecoded["messaging_window_expires_at"] == nil {
				return fmt.Errorf("unexpected conversation JSON payload: %s", convRaw)
			}
			if _, hasInbox := convDecoded["inbox"].(map[string]any); !hasInbox {
				return fmt.Errorf("expected safe inbox in conversation JSON: %s", convRaw)
			}
			if _, hasContact := convDecoded["contact"].(map[string]any); !hasContact {
				return fmt.Errorf("expected safe contact in conversation JSON: %s", convRaw)
			}
			if _, hasAgent := convDecoded["assigned_agent"].(map[string]any); !hasAgent {
				return fmt.Errorf("expected safe assigned_agent in conversation JSON: %s", convRaw)
			}

			unassignedRaw, err := marshalFn(loadedUnassigned)
			if err != nil {
				return fmt.Errorf("marshal unassigned conversation: %w", err)
			}
			var unassignedDecoded map[string]any
			if err := json.Unmarshal(unassignedRaw, &unassignedDecoded); err != nil {
				return fmt.Errorf("unmarshal unassigned conversation JSON: %w", err)
			}
			assertNoSensitiveModelKeys(t, unassignedDecoded, "unassigned_conversation")
			val, hasKey := unassignedDecoded["assigned_agent"]
			if !hasKey || val != nil {
				return fmt.Errorf("expected loaded nil assigned_agent as null, got hasKey=%v val=%v (%s)", hasKey, val, unassignedRaw)
			}
			if unassignedDecoded["messaging_window_expires_at"] != nil {
				return fmt.Errorf("expected nil messaging_window_expires_at as null, got %s", unassignedRaw)
			}
		}

		// Plain unloaded Attachment must omit unloaded relationships and expose only safe fields.
		plainRaw, err := json.Marshal(att)
		if err != nil {
			return fmt.Errorf("marshal plain attachment: %w", err)
		}
		var plainDecoded map[string]any
		if err := json.Unmarshal(plainRaw, &plainDecoded); err != nil {
			return err
		}
		assertNoSensitiveModelKeys(t, plainDecoded, "plain_attachment")
		for _, relKey := range []string{"tenant", "conversation", "message"} {
			if _, present := plainDecoded[relKey]; present {
				return fmt.Errorf("unloaded relationship %q must be omitted from plain attachment JSON: %s", relKey, plainRaw)
			}
		}

		return nil
	}); err != nil {
		t.Fatalf("attachment/conversation model test failed: %v", err)
	}

	// Verify tenant RLS isolation on Attachment model queries under krm_app.
	if _, err := db.Exec(ctx, "GRANT USAGE ON SCHEMA public TO krm_app"); err != nil {
		t.Fatalf("grant schema usage: %v", err)
	}
	if _, err := db.Exec(ctx, "SET LOCAL ROLE krm_app"); err != nil {
		t.Fatalf("set local role krm_app: %v", err)
	}
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenant2ID)); err != nil {
			return err
		}
		count, err := model.Query[models.Attachment]().WhereEq("id", attID).Count(txCtx)
		if err != nil {
			return err
		}
		if count != 0 {
			return fmt.Errorf("expected 0 attachments visible to tenant 2, got %d", count)
		}
		return nil
	}); err != nil {
		t.Fatalf("tenant 2 attachment RLS isolation failed: %v", err)
	}
}
