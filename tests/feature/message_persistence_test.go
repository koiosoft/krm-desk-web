package feature_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
	"app/services"
	"app/tests"
)

func insertMessageTestTenant(t *testing.T, ctx context.Context, slug string) int64 {
	t.Helper()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	tenantID, err := db.SelectOne[int64](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id
	`, "Tenant "+slug, slug)
	if err != nil {
		t.Fatalf("insert tenant %s: %v", slug, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	return tenantID
}

func TestMessagesSchemaConstraintsAndModelPersistence(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	rlsFlags, err := db.SelectOne[struct {
		RelRowSecurity      bool `db:"relrowsecurity"`
		RelForceRowSecurity bool `db:"relforcerowsecurity"`
	}](ctx, `
		SELECT relrowsecurity, relforcerowsecurity
		FROM pg_class
		WHERE oid = 'public.messages'::regclass
	`)
	if err != nil {
		t.Fatalf("query pg_class for messages: %v", err)
	}
	if !rlsFlags.RelRowSecurity || !rlsFlags.RelForceRowSecurity {
		t.Fatalf("expected RLS enabled and forced on messages, got %+v", rlsFlags)
	}

	policies, err := db.Select[struct {
		PolicyName string `db:"policyname"`
		Cmd        string `db:"cmd"`
	}](ctx, `
		SELECT policyname, cmd
		FROM pg_policies
		WHERE schemaname = 'public' AND tablename = 'messages'
	`)
	if err != nil {
		t.Fatalf("query pg_policies for messages: %v", err)
	}
	seenCmds := map[string]bool{}
	for _, p := range policies {
		seenCmds[p.Cmd] = true
	}
	for _, cmd := range []string{"SELECT", "INSERT", "UPDATE", "DELETE"} {
		if !seenCmds[cmd] {
			t.Fatalf("expected explicit %s RLS policy on messages, got %+v", cmd, policies)
		}
	}

	timelineIdx, err := db.SelectOne[string](ctx, `
		SELECT indexdef
		FROM pg_indexes
		WHERE schemaname = 'public' AND tablename = 'messages' AND indexname = 'messages_tenant_id_conversation_id_created_at_index'
	`)
	if err != nil {
		t.Fatalf("query timeline index: %v", err)
	}
	if !strings.Contains(timelineIdx, "(tenant_id, conversation_id, created_at)") {
		t.Fatalf("unexpected timeline index definition: %s", timelineIdx)
	}

	extIdx, err := db.SelectOne[string](ctx, `
		SELECT indexdef
		FROM pg_indexes
		WHERE schemaname = 'public' AND tablename = 'messages' AND indexname = 'messages_tenant_id_conversation_id_external_message_id_unique'
	`)
	if err != nil {
		t.Fatalf("query external_message_id partial unique index: %v", err)
	}
	if !strings.Contains(extIdx, "CREATE UNIQUE INDEX") ||
		!strings.Contains(extIdx, "(tenant_id, conversation_id, external_message_id)") ||
		!strings.Contains(extIdx, "WHERE (external_message_id IS NOT NULL)") {
		t.Fatalf("unexpected external_message_id index definition: %s", extIdx)
	}

	fks, err := db.Select[struct {
		ConName     string `db:"conname"`
		RefTable    string `db:"ref_table"`
		ConfDelType string `db:"confdeltype"`
	}](ctx, `
		SELECT conname, confrelid::regclass::text AS ref_table, confdeltype::text AS confdeltype
		FROM pg_constraint
		WHERE conrelid = 'public.messages'::regclass AND contype = 'f'
	`)
	if err != nil {
		t.Fatalf("query foreign keys on messages: %v", err)
	}
	wantFKDel := map[string]string{
		"tenants":       "c", // CASCADE
		"conversations": "c", // CASCADE
		"agents":        "a", // NO ACTION (never RESTRICT 'r')
	}
	gotFKDel := map[string]string{}
	for _, fk := range fks {
		gotFKDel[fk.RefTable] = fk.ConfDelType
	}
	for table, wantType := range wantFKDel {
		if gotFKDel[table] != wantType {
			t.Fatalf("foreign key to %s has confdeltype=%q, want %q (all=%+v)", table, gotFKDel[table], wantType, fks)
		}
	}

	tenantID := insertMessageTestTenant(t, ctx, "msg-schema")

	var agentID, conv1ID, conv2ID, agentMsgID int64
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenantID)); err != nil {
			return err
		}

		inbox := models.Inbox{
			TenantID:        tenantID,
			UUID:            "00000000-0000-4000-8000-000000001101",
			Name:            "Support Inbox",
			Channel:         models.InboxChannelWhatsApp,
			EncryptedConfig: "enc",
			WebhookSecret:   "sec",
		}
		if err := model.Create(txCtx, &inbox); err != nil {
			return err
		}

		contact := models.Contact{
			TenantID: tenantID,
			UUID:     "00000000-0000-4000-8000-000000001201",
			Name:     "Jane Doe",
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return err
		}

		agent := models.Agent{
			TenantID:    tenantID,
			UUID:        "00000000-0000-4000-8000-000000001301",
			Kind:        models.AgentKindAI,
			DisplayName: "JEV",
		}
		if err := model.Create(txCtx, &agent); err != nil {
			return err
		}
		agentID = agent.ID

		conv1 := models.Conversation{
			TenantID:  tenantID,
			UUID:      "00000000-0000-4000-8000-000000001401",
			InboxID:   inbox.ID,
			ContactID: contact.ID,
		}
		if err := model.Create(txCtx, &conv1); err != nil {
			return err
		}
		conv1ID = conv1.ID

		conv2 := models.Conversation{
			TenantID:  tenantID,
			UUID:      "00000000-0000-4000-8000-000000001402",
			InboxID:   inbox.ID,
			ContactID: contact.ID,
		}
		if err := model.Create(txCtx, &conv2); err != nil {
			return err
		}
		conv2ID = conv2.ID

		// Contact inbound message with default channel_metadata ({}) and attempts (0).
		contactMsg := models.Message{
			TenantID:       tenantID,
			UUID:           "00000000-0000-4000-8000-000000001501",
			ConversationID: conv1ID,
			Direction:      models.MessageDirectionInbound,
			SenderType:     models.MessageSenderTypeContact,
			Body:           "Hello there",
			DeliveryStatus: models.MessageDeliveryStatusSent,
		}
		if err := model.Create(txCtx, &contactMsg); err != nil {
			return fmt.Errorf("create contact message: %w", err)
		}
		if contactMsg.Attempts != 0 {
			return fmt.Errorf("expected default attempts 0, got %d", contactMsg.Attempts)
		}
		if contactMsg.ChannelMetadata.V == nil || len(contactMsg.ChannelMetadata.V) != 0 {
			return fmt.Errorf("expected default channel_metadata {}, got %#v", contactMsg.ChannelMetadata.V)
		}
		if contactMsg.SenderAgentID != nil || contactMsg.ExternalMessageID != nil || contactMsg.LastError != nil {
			return fmt.Errorf("expected nullable fields nil, got %+v", contactMsg)
		}

		// Second NULL external_message_id in same conversation is allowed by partial unique index.
		systemMsg := models.Message{
			TenantID:       tenantID,
			UUID:           "00000000-0000-4000-8000-000000001502",
			ConversationID: conv1ID,
			Direction:      models.MessageDirectionInternalNote,
			SenderType:     models.MessageSenderTypeSystem,
			Body:           "Conversation assigned",
			DeliveryStatus: models.MessageDeliveryStatusSent,
		}
		if err := model.Create(txCtx, &systemMsg); err != nil {
			return fmt.Errorf("create system message with NULL external_message_id: %w", err)
		}

		// Agent outbound message with metadata and external_message_id.
		extID := "wamid.abc123"
		lastErr := "temporary timeout"
		agentMsg := models.Message{
			TenantID:          tenantID,
			UUID:              "00000000-0000-4000-8000-000000001503",
			ConversationID:    conv1ID,
			Direction:         models.MessageDirectionOutbound,
			SenderType:        models.MessageSenderTypeAgent,
			SenderAgentID:     &agentID,
			Body:              "We are on it",
			DeliveryStatus:    models.MessageDeliveryStatusPending,
			ExternalMessageID: &extID,
			ChannelMetadata:   db.NewJSON(map[string]any{"provider": "whatsapp"}),
			Attempts:          1,
			LastError:         &lastErr,
		}
		if err := model.Create(txCtx, &agentMsg); err != nil {
			return fmt.Errorf("create agent message: %w", err)
		}
		agentMsgID = agentMsg.ID

		// Same external_message_id in a different conversation is allowed.
		otherConvMsg := models.Message{
			TenantID:          tenantID,
			UUID:              "00000000-0000-4000-8000-000000001504",
			ConversationID:    conv2ID,
			Direction:         models.MessageDirectionInbound,
			SenderType:        models.MessageSenderTypeContact,
			Body:              "Same ext id in conv2",
			DeliveryStatus:    models.MessageDeliveryStatusProcessing,
			ExternalMessageID: &extID,
		}
		if err := model.Create(txCtx, &otherConvMsg); err != nil {
			return fmt.Errorf("create message in conv2 with same external_message_id: %w", err)
		}

		// Duplicate non-NULL (tenant_id, conversation_id, external_message_id) must fail unique index.
		if err := db.Transaction(txCtx, func(subCtx context.Context) error {
			dup := models.Message{
				TenantID:          tenantID,
				UUID:              "00000000-0000-4000-8000-000000001505",
				ConversationID:    conv1ID,
				Direction:         models.MessageDirectionOutbound,
				SenderType:        models.MessageSenderTypeAgent,
				SenderAgentID:     &agentID,
				Body:              "Duplicate external id",
				DeliveryStatus:    models.MessageDeliveryStatusFailed,
				ExternalMessageID: &extID,
			}
			return model.Create(subCtx, &dup)
		}); err == nil {
			return fmt.Errorf("expected duplicate external_message_id in same conversation to fail unique index")
		}

		loaded, err := model.Query[models.Message]().
			With("conversation", "sender_agent").
			WhereEq("id", agentMsgID).
			First(txCtx)
		if err != nil {
			return fmt.Errorf("eager load message: %w", err)
		}
		if loaded.Conversation == nil || loaded.Conversation.ID != conv1ID {
			return fmt.Errorf("expected eager-loaded conversation %d, got %+v", conv1ID, loaded.Conversation)
		}
		if loaded.SenderAgent == nil || loaded.SenderAgent.ID != agentID {
			return fmt.Errorf("expected eager-loaded sender_agent %d, got %+v", agentID, loaded.SenderAgent)
		}

		raw, err := json.Marshal(contactMsg)
		if err != nil {
			return err
		}
		if !strings.Contains(string(raw), `"channel_metadata":{}`) {
			return fmt.Errorf("expected channel_metadata {} in JSON, got %s", raw)
		}

		// Reject invalid direction, sender_type ('ai'), delivery_status, and sender_agent invariant mismatches.
		invalidCases := []struct {
			name string
			msg  models.Message
		}{
			{
				name: "invalid direction",
				msg: models.Message{
					TenantID:       tenantID,
					UUID:           "00000000-0000-4000-8000-000000001901",
					ConversationID: conv1ID,
					Direction:      "draft",
					SenderType:     models.MessageSenderTypeContact,
					Body:           "x",
					DeliveryStatus: models.MessageDeliveryStatusSent,
				},
			},
			{
				name: "ai sender_type rejected",
				msg: models.Message{
					TenantID:       tenantID,
					UUID:           "00000000-0000-4000-8000-000000001902",
					ConversationID: conv1ID,
					Direction:      models.MessageDirectionOutbound,
					SenderType:     "ai",
					SenderAgentID:  &agentID,
					Body:           "x",
					DeliveryStatus: models.MessageDeliveryStatusSent,
				},
			},
			{
				name: "invalid delivery_status",
				msg: models.Message{
					TenantID:       tenantID,
					UUID:           "00000000-0000-4000-8000-000000001903",
					ConversationID: conv1ID,
					Direction:      models.MessageDirectionOutbound,
					SenderType:     models.MessageSenderTypeSystem,
					Body:           "x",
					DeliveryStatus: "queued",
				},
			},
			{
				name: "agent without sender_agent_id",
				msg: models.Message{
					TenantID:       tenantID,
					UUID:           "00000000-0000-4000-8000-000000001904",
					ConversationID: conv1ID,
					Direction:      models.MessageDirectionOutbound,
					SenderType:     models.MessageSenderTypeAgent,
					SenderAgentID:  nil,
					Body:           "x",
					DeliveryStatus: models.MessageDeliveryStatusPending,
				},
			},
			{
				name: "contact with sender_agent_id",
				msg: models.Message{
					TenantID:       tenantID,
					UUID:           "00000000-0000-4000-8000-000000001905",
					ConversationID: conv1ID,
					Direction:      models.MessageDirectionInbound,
					SenderType:     models.MessageSenderTypeContact,
					SenderAgentID:  &agentID,
					Body:           "x",
					DeliveryStatus: models.MessageDeliveryStatusSent,
				},
			},
			{
				name: "system with sender_agent_id",
				msg: models.Message{
					TenantID:       tenantID,
					UUID:           "00000000-0000-4000-8000-000000001906",
					ConversationID: conv1ID,
					Direction:      models.MessageDirectionInternalNote,
					SenderType:     models.MessageSenderTypeSystem,
					SenderAgentID:  &agentID,
					Body:           "x",
					DeliveryStatus: models.MessageDeliveryStatusSent,
				},
			},
		}
		for _, tc := range invalidCases {
			if err := db.Transaction(txCtx, func(subCtx context.Context) error {
				m := tc.msg
				return model.Create(subCtx, &m)
			}); err == nil {
				return fmt.Errorf("expected check constraint failure for %s", tc.name)
			}
		}

		// Deleting referenced sender_agent is blocked by NO ACTION FK.
		if err := db.Transaction(txCtx, func(subCtx context.Context) error {
			_, err := db.Exec(subCtx, "DELETE FROM agents WHERE id = ?", agentID)
			return err
		}); err == nil {
			return fmt.Errorf("expected agent deletion with messages to fail NO ACTION FK")
		}

		// Deleting conversation cascades to its messages.
		if _, err := db.Exec(txCtx, "DELETE FROM conversations WHERE id = ?", conv2ID); err != nil {
			return fmt.Errorf("delete conv2: %w", err)
		}
		conv2Msgs, err := model.Query[models.Message]().WhereEq("conversation_id", conv2ID).Get(txCtx)
		if err != nil {
			return err
		}
		if len(conv2Msgs) != 0 {
			return fmt.Errorf("expected 0 messages in conv2 after conversation cascade delete, got %d", len(conv2Msgs))
		}

		return nil
	}); err != nil {
		t.Fatalf("messages persistence check failed: %v", err)
	}

	// Deleting the tenant cascades across tenants -> conversations -> messages.
	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	if _, err := db.Exec(ctx, "DELETE FROM tenants WHERE id = ?", tenantID); err != nil {
		t.Fatalf("delete tenant: %v", err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	if _, err := db.Exec(ctx, "ALTER TABLE messages NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax messages force rls: %v", err)
	}
	remaining, err := db.SelectOne[int64](ctx, "SELECT COUNT(*) FROM messages WHERE tenant_id = ?", tenantID)
	if err != nil {
		t.Fatalf("count remaining messages: %v", err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE messages FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore messages force rls: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("expected 0 messages after tenant cascade delete, got %d", remaining)
	}
}

func TestMessagesRLSIsolation(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	tenant1ID := insertMessageTestTenant(t, ctx, "msg-rls-1")
	tenant2ID := insertMessageTestTenant(t, ctx, "msg-rls-2")

	user1ID, err := db.SelectOne[int64](ctx, `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES ('Msg RLS User 1', 'msg-rls-1@example.test', 'hash', NOW(), NOW())
		RETURNING id
	`)
	if err != nil {
		t.Fatalf("insert user 1: %v", err)
	}
	user2ID, err := db.SelectOne[int64](ctx, `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES ('Msg RLS User 2', 'msg-rls-2@example.test', 'hash', NOW(), NOW())
		RETURNING id
	`)
	if err != nil {
		t.Fatalf("insert user 2: %v", err)
	}

	var conv2ID, msg1ID, msg2ID int64
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenant1ID)); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
			VALUES (?, ?, 'admin', 'online', NOW(), NOW())
		`, tenant1ID, user1ID); err != nil {
			return err
		}
		inbox1ID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'T1 Inbox', 'email', 'enc1', 'sec1', NOW(), NOW())
			RETURNING id
		`, tenant1ID)
		if err != nil {
			return err
		}
		contact1ID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'T1 Contact', NOW(), NOW())
			RETURNING id
		`, tenant1ID)
		if err != nil {
			return err
		}
		conv1ID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO conversations (tenant_id, uuid, inbox_id, contact_id, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, ?, NOW(), NOW())
			RETURNING id
		`, tenant1ID, inbox1ID, contact1ID)
		if err != nil {
			return err
		}
		msg1ID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO messages (tenant_id, uuid, conversation_id, direction, sender_type, body, delivery_status, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, 'inbound', 'contact', 'T1 body', 'sent', NOW(), NOW())
			RETURNING id
		`, tenant1ID, conv1ID)
		if err != nil {
			return err
		}

		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenant2ID)); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
			VALUES (?, ?, 'admin', 'online', NOW(), NOW())
		`, tenant2ID, user2ID); err != nil {
			return err
		}
		inbox2ID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'T2 Inbox', 'whatsapp', 'enc2', 'sec2', NOW(), NOW())
			RETURNING id
		`, tenant2ID)
		if err != nil {
			return err
		}
		contact2ID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'T2 Contact', NOW(), NOW())
			RETURNING id
		`, tenant2ID)
		if err != nil {
			return err
		}
		conv2ID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO conversations (tenant_id, uuid, inbox_id, contact_id, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, ?, NOW(), NOW())
			RETURNING id
		`, tenant2ID, inbox2ID, contact2ID)
		if err != nil {
			return err
		}
		msg2ID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO messages (tenant_id, uuid, conversation_id, direction, sender_type, body, delivery_status, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, 'inbound', 'contact', 'T2 body', 'sent', NOW(), NOW())
			RETURNING id
		`, tenant2ID, conv2ID)
		return err
	}); err != nil {
		t.Fatalf("seed message RLS fixtures: %v", err)
	}

	for _, stmt := range []string{
		"GRANT USAGE ON SCHEMA public TO krm_app",
		"GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO krm_app",
		"GRANT SELECT, INSERT, UPDATE, DELETE ON tenants, tenant_users, inboxes, contacts, conversations, messages TO krm_app",
		"SELECT set_config('app.current_tenant_id', '', true)",
		"SELECT set_config('app.current_user_id', '', true)",
		"SET LOCAL ROLE krm_app",
	} {
		if _, err := db.Exec(ctx, stmt); err != nil {
			t.Fatalf("execute (%s): %v", stmt, err)
		}
	}

	unscoped, err := model.Query[models.Message]().Get(ctx)
	if err != nil {
		t.Fatalf("unscoped select: %v", err)
	}
	if len(unscoped) != 0 {
		t.Fatalf("expected 0 messages without tenant setting, got %+v", unscoped)
	}

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		_, err := db.Exec(txCtx, `
			INSERT INTO messages (tenant_id, uuid, conversation_id, direction, sender_type, body, delivery_status, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, 'inbound', 'contact', 'Unscoped', 'sent', NOW(), NOW())
		`, tenant2ID, conv2ID)
		return err
	}); err == nil {
		t.Fatalf("expected unscoped insert into messages to fail RLS")
	}

	var tc services.TenantContext
	if err := tc.WithTenantTx(ctx, tenant1ID, user1ID, func(txCtx context.Context) error {
		msgs, err := model.Query[models.Message]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(msgs) != 1 || msgs[0].ID != msg1ID {
			return fmt.Errorf("tenant 1 expected only message %d, got %+v", msg1ID, msgs)
		}

		// Cross-tenant INSERT must fail RLS WITH CHECK.
		if err := db.Transaction(txCtx, func(subCtx context.Context) error {
			_, err := db.Exec(subCtx, `
				INSERT INTO messages (tenant_id, uuid, conversation_id, direction, sender_type, body, delivery_status, created_at, updated_at)
				VALUES (?, gen_random_uuid(), ?, 'inbound', 'contact', 'Cross-tenant', 'sent', NOW(), NOW())
			`, tenant2ID, conv2ID)
			return err
		}); err == nil {
			return fmt.Errorf("expected cross-tenant insert to fail RLS")
		}

		// Cross-tenant UPDATE and DELETE affect 0 rows under RLS USING.
		updated, err := db.Exec(txCtx, "UPDATE messages SET body = 'Tampered' WHERE id = ?", msg2ID)
		if err != nil {
			return err
		}
		if rows, _ := updated.RowsAffected(); rows != 0 {
			return fmt.Errorf("expected 0 rows updated for cross-tenant message, got %d", rows)
		}

		deleted, err := db.Exec(txCtx, "DELETE FROM messages WHERE id = ?", msg2ID)
		if err != nil {
			return err
		}
		if rows, _ := deleted.RowsAffected(); rows != 0 {
			return fmt.Errorf("expected 0 rows deleted for cross-tenant message, got %d", rows)
		}

		return nil
	}); err != nil {
		t.Fatalf("tenant 1 RLS check failed: %v", err)
	}

	if err := tc.WithTenantTx(ctx, tenant2ID, user2ID, func(txCtx context.Context) error {
		msgs, err := model.Query[models.Message]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(msgs) != 1 || msgs[0].ID != msg2ID || msgs[0].Body != "T2 body" {
			return fmt.Errorf("tenant 2 expected unmodified message %d, got %+v", msg2ID, msgs)
		}
		return nil
	}); err != nil {
		t.Fatalf("tenant 2 RLS check failed: %v", err)
	}
}
