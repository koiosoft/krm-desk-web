package feature_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"

	"app/database/migrations"
	"app/models"
	"app/tests"
)

func TestExtendConversationsForExternalMessagingMigration(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	type columnInfo struct {
		ColumnName    string  `db:"column_name"`
		DataType      string  `db:"data_type"`
		IsNullable    string  `db:"is_nullable"`
		ColumnDefault *string `db:"column_default"`
	}

	cols, err := db.Select[columnInfo](ctx, `
		SELECT column_name, data_type, is_nullable, column_default
		FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'conversations'
		  AND column_name IN ('interaction_type', 'messaging_window_expires_at')
		ORDER BY column_name
	`)
	if err != nil {
		t.Fatalf("query conversations columns: %v", err)
	}
	if len(cols) != 2 {
		t.Fatalf("expected 2 new conversations columns, got %+v", cols)
	}

	interactionCol := cols[0]
	if interactionCol.ColumnName != "interaction_type" ||
		interactionCol.DataType != "text" ||
		interactionCol.IsNullable != "NO" ||
		interactionCol.ColumnDefault == nil ||
		!strings.Contains(*interactionCol.ColumnDefault, "direct_message") {
		t.Fatalf("unexpected interaction_type column definition: %+v", interactionCol)
	}

	windowCol := cols[1]
	if windowCol.ColumnName != "messaging_window_expires_at" ||
		windowCol.DataType != "timestamp with time zone" ||
		windowCol.IsNullable != "YES" ||
		windowCol.ColumnDefault != nil {
		t.Fatalf("unexpected messaging_window_expires_at column definition: %+v", windowCol)
	}

	msgIdx, err := db.SelectOne[string](ctx, `
		SELECT indexdef
		FROM pg_indexes
		WHERE schemaname = 'public' AND tablename = 'messages' AND indexname = 'messages_tenant_id_external_message_id_index'
	`)
	if err != nil {
		t.Fatalf("query messages partial index: %v", err)
	}
	if strings.Contains(msgIdx, "UNIQUE") ||
		!strings.Contains(msgIdx, "(tenant_id, external_message_id)") ||
		!strings.Contains(msgIdx, "WHERE (external_message_id IS NOT NULL)") {
		t.Fatalf("unexpected messages external_message_id index definition: %s", msgIdx)
	}

	msgColumns, err := db.Select[string](ctx, `
		SELECT column_name
		FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'messages'
		ORDER BY ordinal_position
	`)
	if err != nil {
		t.Fatalf("query messages columns: %v", err)
	}
	wantMsgColumns := []string{
		"id",
		"tenant_id",
		"uuid",
		"conversation_id",
		"direction",
		"sender_type",
		"sender_agent_id",
		"body",
		"delivery_status",
		"external_message_id",
		"channel_metadata",
		"attempts",
		"last_error",
		"created_at",
		"updated_at",
	}
	if strings.Join(msgColumns, ",") != strings.Join(wantMsgColumns, ",") {
		t.Fatalf("expected messages columns %v, got %v", wantMsgColumns, msgColumns)
	}

	deliveryCheck, err := db.SelectOne[string](ctx, `
		SELECT pg_get_constraintdef(oid)
		FROM pg_constraint
		WHERE conrelid = 'public.messages'::regclass AND conname = 'messages_delivery_status_check'
	`)
	if err != nil {
		t.Fatalf("query messages_delivery_status_check: %v", err)
	}
	for _, status := range []string{"pending", "processing", "sent", "failed"} {
		if !strings.Contains(deliveryCheck, status) {
			t.Fatalf("messages_delivery_status_check missing %q: %s", status, deliveryCheck)
		}
	}

	tenant1ID := insertConversationTestTenant(t, ctx, "ext-conv-1")
	tenant2ID := insertConversationTestTenant(t, ctx, "ext-conv-2")

	// Verify check constraint and nullable timestamp round-trip under tenant RLS.
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenant1ID)); err != nil {
			return err
		}
		inboxID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'Check Inbox', 'meta', 'enc', 'sec', NOW(), NOW())
			RETURNING id
		`, tenant1ID)
		if err != nil {
			return err
		}
		contactID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'Check Contact', NOW(), NOW())
			RETURNING id
		`, tenant1ID)
		if err != nil {
			return err
		}

		for _, it := range []string{"direct_message", "post_comment", "public_question", "email", "livechat"} {
			if _, err := db.Exec(txCtx, `
				INSERT INTO conversations (tenant_id, uuid, inbox_id, contact_id, interaction_type, messaging_window_expires_at, created_at, updated_at)
				VALUES (?, gen_random_uuid(), ?, ?, ?, ?, NOW(), NOW())
			`, tenant1ID, inboxID, contactID, it, time.Now().UTC().Add(24*time.Hour)); err != nil {
				return fmt.Errorf("insert conversation with interaction_type %q: %w", it, err)
			}
		}

		if err := db.Transaction(txCtx, func(subCtx context.Context) error {
			_, err := db.Exec(subCtx, `
				INSERT INTO conversations (tenant_id, uuid, inbox_id, contact_id, interaction_type, created_at, updated_at)
				VALUES (?, gen_random_uuid(), ?, ?, 'whatsapp', NOW(), NOW())
			`, tenant1ID, inboxID, contactID)
			return err
		}); err == nil {
			return fmt.Errorf("expected invalid interaction_type 'whatsapp' to fail check constraint")
		}

		return nil
	}); err != nil {
		t.Fatalf("interaction_type check constraint test failed: %v", err)
	}

	// Replay the migration against pre-existing multi-tenant conversations to verify cross-tenant backfill and FORCE RLS restoration.
	var extendMigration func(context.Context) error
	for _, m := range migrations.All {
		if m.Name == "2024_01_01_000110_extend_conversations_for_external_messaging" {
			extendMigration = m.Run
			break
		}
	}
	if extendMigration == nil {
		t.Fatalf("migration 2024_01_01_000110_extend_conversations_for_external_messaging not registered in migrations.All")
	}

	resetSchema := func(txCtx context.Context) error {
		for _, stmt := range []string{
			"ALTER TABLE conversations DROP CONSTRAINT conversations_interaction_type_check;",
			"ALTER TABLE conversations DROP COLUMN interaction_type;",
			"ALTER TABLE conversations DROP COLUMN messaging_window_expires_at;",
			"DROP INDEX messages_tenant_id_external_message_id_index;",
		} {
			if _, err := db.Exec(txCtx, stmt); err != nil {
				return fmt.Errorf("reset schema (%s): %w", stmt, err)
			}
		}
		return nil
	}

	assertRLSForced := func(queryCtx context.Context, tables ...string) error {
		for _, table := range tables {
			rls, err := db.SelectOne[struct {
				RelRowSecurity      bool `db:"relrowsecurity"`
				RelForceRowSecurity bool `db:"relforcerowsecurity"`
			}](queryCtx, `
				SELECT relrowsecurity, relforcerowsecurity
				FROM pg_class
				WHERE oid = ('public.' || ?)::regclass
			`, table)
			if err != nil {
				return fmt.Errorf("query pg_class for %s: %w", table, err)
			}
			if !rls.RelRowSecurity || !rls.RelForceRowSecurity {
				return fmt.Errorf("expected RLS enabled and forced on %s, got %+v", table, rls)
			}
		}
		return nil
	}

	errSentinel := errors.New("rollback replay")
	replayErr := db.Transaction(ctx, func(txCtx context.Context) error {
		if err := resetSchema(txCtx); err != nil {
			return err
		}

		type seededConv struct {
			tenantID int64
			channel  string
			wantType string
			convID   int64
		}
		cases := []seededConv{
			{tenantID: tenant1ID, channel: models.InboxChannelEmail, wantType: "email"},
			{tenantID: tenant1ID, channel: models.InboxChannelLivechat, wantType: "livechat"},
			{tenantID: tenant1ID, channel: models.InboxChannelWhatsApp, wantType: "direct_message"},
			{tenantID: tenant2ID, channel: models.InboxChannelMeta, wantType: "direct_message"},
			{tenantID: tenant2ID, channel: models.InboxChannelMercadoLibre, wantType: "direct_message"},
		}

		for i := range cases {
			c := &cases[i]
			if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", c.tenantID)); err != nil {
				return err
			}
			inboxID, err := db.SelectOne[int64](txCtx, `
				INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, created_at, updated_at)
				VALUES (?, gen_random_uuid(), ?, ?, 'enc', 'sec', NOW(), NOW())
				RETURNING id
			`, c.tenantID, "Inbox "+c.channel, c.channel)
			if err != nil {
				return err
			}
			contactID, err := db.SelectOne[int64](txCtx, `
				INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at)
				VALUES (?, gen_random_uuid(), ?, NOW(), NOW())
				RETURNING id
			`, c.tenantID, "Contact "+c.channel)
			if err != nil {
				return err
			}
			c.convID, err = db.SelectOne[int64](txCtx, `
				INSERT INTO conversations (tenant_id, uuid, inbox_id, contact_id, created_at, updated_at)
				VALUES (?, gen_random_uuid(), ?, ?, NOW(), NOW())
				RETURNING id
			`, c.tenantID, inboxID, contactID)
			if err != nil {
				return err
			}
		}

		// Clear tenant setting before running migration to verify NO FORCE RLS backfill works across tenants.
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', '', true)"); err != nil {
			return err
		}

		if err := extendMigration(txCtx); err != nil {
			return fmt.Errorf("run extend migration: %w", err)
		}

		// Verify FORCE ROW LEVEL SECURITY is restored on both conversations and inboxes.
		if err := assertRLSForced(txCtx, "conversations", "inboxes"); err != nil {
			return err
		}

		for _, c := range cases {
			if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", c.tenantID)); err != nil {
				return err
			}
			gotType, err := db.SelectOne[string](txCtx, "SELECT interaction_type FROM conversations WHERE id = ?", c.convID)
			if err != nil {
				return fmt.Errorf("select backfilled interaction_type for %s: %w", c.channel, err)
			}
			if gotType != c.wantType {
				return fmt.Errorf("channel %s backfilled interaction_type=%q, want %q", c.channel, gotType, c.wantType)
			}
		}

		return errSentinel
	})
	if !errors.Is(replayErr, errSentinel) {
		t.Fatalf("migration replay failed: %v", replayErr)
	}

	t.Run("rolls back NO FORCE ROW LEVEL SECURITY on backfill failure", func(t *testing.T) {
		var migErr error
		rollbackErr := db.Transaction(ctx, func(txCtx context.Context) error {
			if err := resetSchema(txCtx); err != nil {
				return err
			}

			if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenant1ID)); err != nil {
				return err
			}
			inboxID, err := db.SelectOne[int64](txCtx, `
				INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, created_at, updated_at)
				VALUES (?, gen_random_uuid(), 'Fail Backfill Inbox', 'email', 'enc', 'sec', NOW(), NOW())
				RETURNING id
			`, tenant1ID)
			if err != nil {
				return err
			}
			contactID, err := db.SelectOne[int64](txCtx, `
				INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at)
				VALUES (?, gen_random_uuid(), 'Fail Backfill Contact', NOW(), NOW())
				RETURNING id
			`, tenant1ID)
			if err != nil {
				return err
			}
			if _, err := db.Exec(txCtx, `
				INSERT INTO conversations (tenant_id, uuid, inbox_id, contact_id, created_at, updated_at)
				VALUES (?, gen_random_uuid(), ?, ?, NOW(), NOW())
			`, tenant1ID, inboxID, contactID); err != nil {
				return err
			}

			// Trigger a failure during the backfill UPDATE while FORCE RLS is suspended.
			if _, err := db.Exec(txCtx, `
				CREATE FUNCTION fail_conversations_backfill() RETURNS trigger AS $$
				BEGIN
					IF EXISTS (
						SELECT 1 FROM pg_class
						WHERE oid IN ('public.conversations'::regclass, 'public.inboxes'::regclass)
						  AND relforcerowsecurity
					) THEN
						RAISE EXCEPTION 'expected FORCE RLS to be suspended during backfill';
					END IF;
					RAISE EXCEPTION 'simulated backfill failure';
				END;
				$$ LANGUAGE plpgsql;
			`); err != nil {
				return fmt.Errorf("create trigger function: %w", err)
			}
			if _, err := db.Exec(txCtx, `
				CREATE TRIGGER conversations_fail_backfill
				BEFORE UPDATE ON conversations
				FOR EACH ROW
				EXECUTE FUNCTION fail_conversations_backfill();
			`); err != nil {
				return fmt.Errorf("create trigger: %w", err)
			}

			if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', '', true)"); err != nil {
				return err
			}

			migErr = db.Transaction(txCtx, func(subCtx context.Context) error {
				return extendMigration(subCtx)
			})
			if migErr == nil {
				return fmt.Errorf("expected extendMigration to fail and roll back during backfill")
			}

			if err := assertRLSForced(txCtx, "conversations", "inboxes"); err != nil {
				return fmt.Errorf("after migration savepoint rollback: %w", err)
			}

			return errSentinel
		})
		if !errors.Is(rollbackErr, errSentinel) {
			t.Fatalf("backfill failure test transaction failed: %v", rollbackErr)
		}
		if migErr == nil || !strings.Contains(migErr.Error(), "simulated backfill failure") {
			t.Fatalf("expected migration rollback error containing %q, got %v", "simulated backfill failure", migErr)
		}
		if err := assertRLSForced(ctx, "conversations", "inboxes"); err != nil {
			t.Fatalf("after outer transaction rollback: %v", err)
		}
	})
}
