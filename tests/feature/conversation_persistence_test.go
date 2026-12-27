package feature_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
	"app/services"
	"app/tests"
)

func insertConversationTestTenant(t *testing.T, ctx context.Context, slug string) int64 {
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

func TestConversationsSchemaConstraintsAndModelPersistence(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	rlsFlags, err := db.SelectOne[struct {
		RelRowSecurity      bool `db:"relrowsecurity"`
		RelForceRowSecurity bool `db:"relforcerowsecurity"`
	}](ctx, `
		SELECT relrowsecurity, relforcerowsecurity
		FROM pg_class
		WHERE oid = 'public.conversations'::regclass
	`)
	if err != nil {
		t.Fatalf("query pg_class for conversations: %v", err)
	}
	if !rlsFlags.RelRowSecurity || !rlsFlags.RelForceRowSecurity {
		t.Fatalf("expected RLS enabled and forced on conversations, got %+v", rlsFlags)
	}

	policies, err := db.Select[struct {
		PolicyName string `db:"policyname"`
		Cmd        string `db:"cmd"`
	}](ctx, `
		SELECT policyname, cmd
		FROM pg_policies
		WHERE schemaname = 'public' AND tablename = 'conversations'
	`)
	if err != nil {
		t.Fatalf("query pg_policies for conversations: %v", err)
	}
	seenCmds := map[string]bool{}
	for _, p := range policies {
		seenCmds[p.Cmd] = true
	}
	for _, cmd := range []string{"SELECT", "INSERT", "UPDATE", "DELETE"} {
		if !seenCmds[cmd] {
			t.Fatalf("expected explicit %s RLS policy on conversations, got %+v", cmd, policies)
		}
	}

	statusIdx, err := db.SelectOne[string](ctx, `
		SELECT indexdef
		FROM pg_indexes
		WHERE schemaname = 'public' AND tablename = 'conversations' AND indexname = 'conversations_tenant_id_status_last_message_at_index'
	`)
	if err != nil {
		t.Fatalf("query status/last_message_at index: %v", err)
	}
	if !strings.Contains(statusIdx, "(tenant_id, status, last_message_at DESC)") {
		t.Fatalf("unexpected status index definition: %s", statusIdx)
	}

	agentIdx, err := db.SelectOne[string](ctx, `
		SELECT indexdef
		FROM pg_indexes
		WHERE schemaname = 'public' AND tablename = 'conversations' AND indexname = 'conversations_tenant_id_assigned_agent_id_index'
	`)
	if err != nil {
		t.Fatalf("query assigned_agent partial index: %v", err)
	}
	if !strings.Contains(agentIdx, "(tenant_id, assigned_agent_id)") || !strings.Contains(agentIdx, "WHERE (assigned_agent_id IS NOT NULL)") {
		t.Fatalf("unexpected assigned_agent index definition: %s", agentIdx)
	}

	threadIdx, err := db.SelectOne[string](ctx, `
		SELECT indexdef
		FROM pg_indexes
		WHERE schemaname = 'public' AND tablename = 'conversations' AND indexname = 'conversations_tenant_id_inbox_id_external_thread_id_index'
	`)
	if err != nil {
		t.Fatalf("query external_thread partial index: %v", err)
	}
	if !strings.Contains(threadIdx, "(tenant_id, inbox_id, external_thread_id)") || !strings.Contains(threadIdx, "WHERE (external_thread_id IS NOT NULL)") {
		t.Fatalf("unexpected external_thread index definition: %s", threadIdx)
	}

	fks, err := db.Select[struct {
		ConName     string `db:"conname"`
		RefTable    string `db:"ref_table"`
		ConfDelType string `db:"confdeltype"`
	}](ctx, `
		SELECT conname, confrelid::regclass::text AS ref_table, confdeltype::text AS confdeltype
		FROM pg_constraint
		WHERE conrelid = 'public.conversations'::regclass AND contype = 'f'
	`)
	if err != nil {
		t.Fatalf("query foreign keys on conversations: %v", err)
	}
	wantFKDel := map[string]string{
		"tenants":  "c", // CASCADE
		"inboxes":  "a", // NO ACTION
		"contacts": "a", // NO ACTION
		"agents":   "n", // SET NULL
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

	tenantID := insertConversationTestTenant(t, ctx, "conv-schema")

	var inboxID, contactID, agentID, convID int64
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenantID)); err != nil {
			return err
		}

		inbox := models.Inbox{
			TenantID:        tenantID,
			UUID:            "00000000-0000-4000-8000-000000000101",
			Name:            "Support Inbox",
			Channel:         models.InboxChannelEmail,
			EncryptedConfig: "enc",
			WebhookSecret:   "sec",
		}
		if err := model.Create(txCtx, &inbox); err != nil {
			return err
		}
		inboxID = inbox.ID

		contact := models.Contact{
			TenantID: tenantID,
			UUID:     "00000000-0000-4000-8000-000000000201",
			Name:     "Jane Doe",
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return err
		}
		contactID = contact.ID

		agent := models.Agent{
			TenantID:    tenantID,
			UUID:        "00000000-0000-4000-8000-000000000301",
			Kind:        models.AgentKindAI,
			DisplayName: "JEV",
		}
		if err := model.Create(txCtx, &agent); err != nil {
			return err
		}
		agentID = agent.ID

		conv := models.Conversation{
			TenantID:        tenantID,
			UUID:            "00000000-0000-4000-8000-000000000401",
			InboxID:         inboxID,
			ContactID:       contactID,
			AssignedAgentID: &agentID,
		}
		if err := model.Create(txCtx, &conv); err != nil {
			return fmt.Errorf("create default conversation: %w", err)
		}
		convID = conv.ID

		if conv.Status != models.ConversationStatusOpen {
			return fmt.Errorf("expected default status %q, got %q", models.ConversationStatusOpen, conv.Status)
		}
		if conv.AIPaused {
			return fmt.Errorf("expected default ai_paused false, got true")
		}
		if conv.ChannelMetadata.V == nil || len(conv.ChannelMetadata.V) != 0 {
			return fmt.Errorf("expected default channel_metadata {}, got %#v", conv.ChannelMetadata.V)
		}
		if conv.Subject != nil || conv.ExternalThreadID != nil || conv.LastMessageAt != nil || conv.AIPausedAt != nil || conv.AIPauseReason != nil {
			return fmt.Errorf("expected nullable fields nil, got %+v", conv)
		}

		// Verify ai_paused, ai_paused_at, and ai_pause_reason persist and clear via model.Save.
		pausedAt := time.Date(2026, 12, 26, 19, 0, 0, 0, time.UTC)
		pauseReason := "escalated_to_human"
		conv.AIPaused = true
		conv.AIPausedAt = &pausedAt
		conv.AIPauseReason = &pauseReason
		if err := model.Save(txCtx, &conv); err != nil {
			return fmt.Errorf("save paused conversation: %w", err)
		}
		reloadedPaused, err := model.Query[models.Conversation]().WhereEq("id", convID).First(txCtx)
		if err != nil {
			return fmt.Errorf("reload paused conversation: %w", err)
		}
		if !reloadedPaused.AIPaused || reloadedPaused.AIPausedAt == nil || !reloadedPaused.AIPausedAt.Equal(pausedAt) || reloadedPaused.AIPauseReason == nil || *reloadedPaused.AIPauseReason != pauseReason {
			return fmt.Errorf("unexpected paused conversation state: %+v", reloadedPaused)
		}

		reloadedPaused.AIPaused = false
		reloadedPaused.AIPausedAt = nil
		reloadedPaused.AIPauseReason = nil
		if err := model.Save(txCtx, &reloadedPaused); err != nil {
			return fmt.Errorf("save resumed conversation: %w", err)
		}
		reloadedResumed, err := model.Query[models.Conversation]().WhereEq("id", convID).First(txCtx)
		if err != nil {
			return fmt.Errorf("reload resumed conversation: %w", err)
		}
		if reloadedResumed.AIPaused || reloadedResumed.AIPausedAt != nil || reloadedResumed.AIPauseReason != nil {
			return fmt.Errorf("expected cleared AI pause fields, got %+v", reloadedResumed)
		}

		// Valid statuses and metadata round-trip cleanly.
		for i, status := range []string{models.ConversationStatusAbandoned, models.ConversationStatusResolved} {
			subj := "Order inquiry"
			thread := fmt.Sprintf("ext-%d", i+1)
			c := models.Conversation{
				TenantID:         tenantID,
				UUID:             fmt.Sprintf("00000000-0000-4000-8000-0000000004%02d", i+2),
				InboxID:          inboxID,
				ContactID:        contactID,
				Status:           status,
				Subject:          &subj,
				ExternalThreadID: &thread,
				ChannelMetadata:  db.NewJSON(map[string]any{"channel_ref": thread}),
			}
			if err := model.Create(txCtx, &c); err != nil {
				return fmt.Errorf("create conversation (%s): %w", status, err)
			}
		}

		loaded, err := model.Query[models.Conversation]().
			With("inbox", "contact", "assigned_agent").
			WhereEq("id", convID).
			First(txCtx)
		if err != nil {
			return fmt.Errorf("eager load conversation: %w", err)
		}
		if loaded.Inbox == nil || loaded.Inbox.ID != inboxID {
			return fmt.Errorf("expected eager-loaded inbox %d, got %+v", inboxID, loaded.Inbox)
		}
		if loaded.Contact == nil || loaded.Contact.ID != contactID {
			return fmt.Errorf("expected eager-loaded contact %d, got %+v", contactID, loaded.Contact)
		}
		if loaded.AssignedAgent == nil || loaded.AssignedAgent.ID != agentID {
			return fmt.Errorf("expected eager-loaded agent %d, got %+v", agentID, loaded.AssignedAgent)
		}

		raw, err := json.Marshal(conv)
		if err != nil {
			return err
		}
		if !strings.Contains(string(raw), `"channel_metadata":{}`) {
			return fmt.Errorf("expected channel_metadata {} in JSON, got %s", raw)
		}

		// Invalid status must be rejected by conversations_status_check.
		if err := db.Transaction(txCtx, func(subCtx context.Context) error {
			invalid := models.Conversation{
				TenantID:  tenantID,
				UUID:      "00000000-0000-4000-8000-000000000999",
				InboxID:   inboxID,
				ContactID: contactID,
				Status:    "pending",
			}
			return model.Create(subCtx, &invalid)
		}); err == nil {
			return fmt.Errorf("expected status check constraint failure for 'pending'")
		}

		// Deleting assigned agent sets assigned_agent_id to NULL.
		if _, err := db.Exec(txCtx, "DELETE FROM agents WHERE id = ?", agentID); err != nil {
			return fmt.Errorf("delete assigned agent: %w", err)
		}
		updated, err := model.Query[models.Conversation]().WhereEq("id", convID).First(txCtx)
		if err != nil {
			return err
		}
		if updated.AssignedAgentID != nil {
			return fmt.Errorf("expected assigned_agent_id NULL after agent delete, got %v", *updated.AssignedAgentID)
		}

		// Deleting referenced inbox or contact is blocked by NO ACTION FK.
		if err := db.Transaction(txCtx, func(subCtx context.Context) error {
			_, err := db.Exec(subCtx, "DELETE FROM inboxes WHERE id = ?", inboxID)
			return err
		}); err == nil {
			return fmt.Errorf("expected inbox deletion with conversations to fail FK")
		}
		if err := db.Transaction(txCtx, func(subCtx context.Context) error {
			_, err := db.Exec(subCtx, "DELETE FROM contacts WHERE id = ?", contactID)
			return err
		}); err == nil {
			return fmt.Errorf("expected contact deletion with conversations to fail FK")
		}

		return nil
	}); err != nil {
		t.Fatalf("conversations persistence check failed: %v", err)
	}

	// Deleting the tenant cascades across tenants -> inboxes/contacts/conversations (allowed by NO ACTION).
	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	if _, err := db.Exec(ctx, "DELETE FROM tenants WHERE id = ?", tenantID); err != nil {
		t.Fatalf("delete tenant: %v", err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	if _, err := db.Exec(ctx, "ALTER TABLE conversations NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax conversations force rls: %v", err)
	}
	remaining, err := db.SelectOne[int64](ctx, "SELECT COUNT(*) FROM conversations WHERE tenant_id = ?", tenantID)
	if err != nil {
		t.Fatalf("count remaining conversations: %v", err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE conversations FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore conversations force rls: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("expected 0 conversations after tenant cascade delete, got %d", remaining)
	}
}

func TestConversationsRLSIsolation(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	tenant1ID := insertConversationTestTenant(t, ctx, "conv-rls-1")
	tenant2ID := insertConversationTestTenant(t, ctx, "conv-rls-2")

	user1ID, err := db.SelectOne[int64](ctx, `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES ('Conv RLS User 1', 'conv-rls-1@example.test', 'hash', NOW(), NOW())
		RETURNING id
	`)
	if err != nil {
		t.Fatalf("insert user 1: %v", err)
	}
	user2ID, err := db.SelectOne[int64](ctx, `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES ('Conv RLS User 2', 'conv-rls-2@example.test', 'hash', NOW(), NOW())
		RETURNING id
	`)
	if err != nil {
		t.Fatalf("insert user 2: %v", err)
	}

	var conv1ID, conv2ID, inbox2ID, contact2ID int64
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
		conv1ID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO conversations (tenant_id, uuid, inbox_id, contact_id, subject, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, ?, 'T1 Subject', NOW(), NOW())
			RETURNING id
		`, tenant1ID, inbox1ID, contact1ID)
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
		inbox2ID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'T2 Inbox', 'whatsapp', 'enc2', 'sec2', NOW(), NOW())
			RETURNING id
		`, tenant2ID)
		if err != nil {
			return err
		}
		contact2ID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'T2 Contact', NOW(), NOW())
			RETURNING id
		`, tenant2ID)
		if err != nil {
			return err
		}
		conv2ID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO conversations (tenant_id, uuid, inbox_id, contact_id, subject, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, ?, 'T2 Subject', NOW(), NOW())
			RETURNING id
		`, tenant2ID, inbox2ID, contact2ID)
		return err
	}); err != nil {
		t.Fatalf("seed conversation RLS fixtures: %v", err)
	}

	for _, stmt := range []string{
		"GRANT USAGE ON SCHEMA public TO krm_app",
		"GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO krm_app",
		"GRANT SELECT, INSERT, UPDATE, DELETE ON tenants, tenant_users, inboxes, contacts, conversations TO krm_app",
		"SELECT set_config('app.current_tenant_id', '', true)",
		"SELECT set_config('app.current_user_id', '', true)",
		"SET LOCAL ROLE krm_app",
	} {
		if _, err := db.Exec(ctx, stmt); err != nil {
			t.Fatalf("execute (%s): %v", stmt, err)
		}
	}

	unscoped, err := model.Query[models.Conversation]().Get(ctx)
	if err != nil {
		t.Fatalf("unscoped select: %v", err)
	}
	if len(unscoped) != 0 {
		t.Fatalf("expected 0 conversations without tenant setting, got %+v", unscoped)
	}

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		_, err := db.Exec(txCtx, `
			INSERT INTO conversations (tenant_id, uuid, inbox_id, contact_id, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, ?, NOW(), NOW())
		`, tenant2ID, inbox2ID, contact2ID)
		return err
	}); err == nil {
		t.Fatalf("expected unscoped insert into conversations to fail RLS")
	}

	var tc services.TenantContext
	if err := tc.WithTenantTx(ctx, tenant1ID, user1ID, func(txCtx context.Context) error {
		convs, err := model.Query[models.Conversation]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(convs) != 1 || convs[0].ID != conv1ID {
			return fmt.Errorf("tenant 1 expected only conversation %d, got %+v", conv1ID, convs)
		}

		// Cross-tenant INSERT must fail RLS WITH CHECK.
		if err := db.Transaction(txCtx, func(subCtx context.Context) error {
			_, err := db.Exec(subCtx, `
				INSERT INTO conversations (tenant_id, uuid, inbox_id, contact_id, created_at, updated_at)
				VALUES (?, gen_random_uuid(), ?, ?, NOW(), NOW())
			`, tenant2ID, inbox2ID, contact2ID)
			return err
		}); err == nil {
			return fmt.Errorf("expected cross-tenant insert to fail RLS")
		}

		// Cross-tenant UPDATE and DELETE affect 0 rows under RLS USING.
		updated, err := db.Exec(txCtx, "UPDATE conversations SET subject = 'Tampered' WHERE id = ?", conv2ID)
		if err != nil {
			return err
		}
		if rows, _ := updated.RowsAffected(); rows != 0 {
			return fmt.Errorf("expected 0 rows updated for cross-tenant conversation, got %d", rows)
		}

		deleted, err := db.Exec(txCtx, "DELETE FROM conversations WHERE id = ?", conv2ID)
		if err != nil {
			return err
		}
		if rows, _ := deleted.RowsAffected(); rows != 0 {
			return fmt.Errorf("expected 0 rows deleted for cross-tenant conversation, got %d", rows)
		}

		return nil
	}); err != nil {
		t.Fatalf("tenant 1 RLS check failed: %v", err)
	}

	if err := tc.WithTenantTx(ctx, tenant2ID, user2ID, func(txCtx context.Context) error {
		convs, err := model.Query[models.Conversation]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(convs) != 1 || convs[0].ID != conv2ID || convs[0].Subject == nil || *convs[0].Subject != "T2 Subject" {
			return fmt.Errorf("tenant 2 expected unmodified conversation %d, got %+v", conv2ID, convs)
		}
		return nil
	}); err != nil {
		t.Fatalf("tenant 2 RLS check failed: %v", err)
	}
}
