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

func TestExtendAgentsInboxesConversationsForAIMigration(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	type columnInfo struct {
		ColumnName    string  `db:"column_name"`
		DataType      string  `db:"data_type"`
		IsNullable    string  `db:"is_nullable"`
		ColumnDefault *string `db:"column_default"`
	}

	// Verify agents UNIQUE (tenant_id, id) and unchanged agents_tenant_user_foreign.
	agentsUniqueDef, err := db.SelectOne[string](ctx, `
		SELECT pg_get_constraintdef(oid)
		FROM pg_constraint
		WHERE conrelid = 'public.agents'::regclass
		  AND contype = 'u'
		  AND pg_get_constraintdef(oid) = 'UNIQUE (tenant_id, id)'
	`)
	if err != nil {
		t.Fatalf("query agents UNIQUE (tenant_id, id) constraint: %v", err)
	}
	if agentsUniqueDef != "UNIQUE (tenant_id, id)" {
		t.Fatalf("unexpected agents unique constraint: %s", agentsUniqueDef)
	}

	agentsTenantUserFK, err := db.SelectOne[string](ctx, `
		SELECT pg_get_constraintdef(oid)
		FROM pg_constraint
		WHERE conrelid = 'public.agents'::regclass
		  AND conname = 'agents_tenant_user_foreign'
	`)
	if err != nil {
		t.Fatalf("query agents_tenant_user_foreign constraint: %v", err)
	}
	if !strings.Contains(agentsTenantUserFK, "FOREIGN KEY (tenant_id, user_id) REFERENCES tenant_users(tenant_id, user_id) ON DELETE CASCADE") {
		t.Fatalf("unexpected agents_tenant_user_foreign definition: %s", agentsTenantUserFK)
	}

	// Verify inboxes new columns, check constraint, foreign key, and partial index.
	inboxCols, err := db.Select[columnInfo](ctx, `
		SELECT column_name, data_type, is_nullable, column_default
		FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'inboxes'
		  AND column_name IN ('media_ingestion', 'default_ai_agent_id')
		ORDER BY column_name
	`)
	if err != nil {
		t.Fatalf("query inboxes columns: %v", err)
	}
	if len(inboxCols) != 2 {
		t.Fatalf("expected 2 new inboxes columns, got %+v", inboxCols)
	}

	defaultAgentCol := inboxCols[0]
	if defaultAgentCol.ColumnName != "default_ai_agent_id" ||
		defaultAgentCol.DataType != "bigint" ||
		defaultAgentCol.IsNullable != "YES" ||
		defaultAgentCol.ColumnDefault != nil {
		t.Fatalf("unexpected default_ai_agent_id column definition: %+v", defaultAgentCol)
	}

	mediaCol := inboxCols[1]
	if mediaCol.ColumnName != "media_ingestion" ||
		mediaCol.DataType != "text" ||
		mediaCol.IsNullable != "NO" ||
		mediaCol.ColumnDefault == nil ||
		!strings.Contains(*mediaCol.ColumnDefault, "store") {
		t.Fatalf("unexpected media_ingestion column definition: %+v", mediaCol)
	}

	mediaCheck, err := db.SelectOne[string](ctx, `
		SELECT pg_get_constraintdef(oid)
		FROM pg_constraint
		WHERE conrelid = 'public.inboxes'::regclass AND conname = 'inboxes_media_ingestion_check'
	`)
	if err != nil {
		t.Fatalf("query inboxes_media_ingestion_check: %v", err)
	}
	for _, val := range []string{"store", "ignore", "reject"} {
		if !strings.Contains(mediaCheck, val) {
			t.Fatalf("inboxes_media_ingestion_check missing %q: %s", val, mediaCheck)
		}
	}

	inboxAgentFK, err := db.SelectOne[string](ctx, `
		SELECT pg_get_constraintdef(oid)
		FROM pg_constraint
		WHERE conrelid = 'public.inboxes'::regclass
		  AND contype = 'f'
		  AND conname = 'inboxes_tenant_default_ai_agent_foreign'
	`)
	if err != nil {
		t.Fatalf("query inboxes default_ai_agent_id foreign key: %v", err)
	}
	if !strings.Contains(inboxAgentFK, "FOREIGN KEY (tenant_id, default_ai_agent_id) REFERENCES agents(tenant_id, id)") ||
		!strings.Contains(inboxAgentFK, "ON DELETE SET NULL") {
		t.Fatalf("expected composite ON DELETE SET NULL on inboxes_tenant_default_ai_agent_foreign, got: %s", inboxAgentFK)
	}

	inboxIdx, err := db.SelectOne[string](ctx, `
		SELECT indexdef
		FROM pg_indexes
		WHERE schemaname = 'public'
		  AND tablename = 'inboxes'
		  AND indexname = 'inboxes_tenant_id_default_ai_agent_id_index'
	`)
	if err != nil {
		t.Fatalf("query inboxes partial index: %v", err)
	}
	if strings.Contains(inboxIdx, "UNIQUE") ||
		!strings.Contains(inboxIdx, "(tenant_id, default_ai_agent_id)") ||
		!strings.Contains(inboxIdx, "WHERE (default_ai_agent_id IS NOT NULL)") {
		t.Fatalf("unexpected inboxes partial index definition: %s", inboxIdx)
	}

	// Verify conversations new AI pause columns.
	convCols, err := db.Select[columnInfo](ctx, `
		SELECT column_name, data_type, is_nullable, column_default
		FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'conversations'
		  AND column_name IN ('ai_paused', 'ai_paused_at', 'ai_pause_reason')
		ORDER BY column_name
	`)
	if err != nil {
		t.Fatalf("query conversations AI columns: %v", err)
	}
	if len(convCols) != 3 {
		t.Fatalf("expected 3 new conversations columns, got %+v", convCols)
	}

	pauseReasonCol := convCols[0]
	if pauseReasonCol.ColumnName != "ai_pause_reason" ||
		pauseReasonCol.DataType != "text" ||
		pauseReasonCol.IsNullable != "YES" ||
		pauseReasonCol.ColumnDefault != nil {
		t.Fatalf("unexpected ai_pause_reason column definition: %+v", pauseReasonCol)
	}

	pausedCol := convCols[1]
	if pausedCol.ColumnName != "ai_paused" ||
		pausedCol.DataType != "boolean" ||
		pausedCol.IsNullable != "NO" ||
		pausedCol.ColumnDefault == nil ||
		*pausedCol.ColumnDefault != "false" {
		t.Fatalf("unexpected ai_paused column definition: %+v", pausedCol)
	}

	pausedAtCol := convCols[2]
	if pausedAtCol.ColumnName != "ai_paused_at" ||
		pausedAtCol.DataType != "timestamp with time zone" ||
		pausedAtCol.IsNullable != "YES" ||
		pausedAtCol.ColumnDefault != nil {
		t.Fatalf("unexpected ai_paused_at column definition: %+v", pausedAtCol)
	}

	tenant1ID, err := db.SelectOne[int64](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, created_at, updated_at)
		VALUES (gen_random_uuid(), 'AI Anchor Tenant 1', 'ai-anchor-1', '#000000', '#ffffff', NOW(), NOW())
		RETURNING id
	`)
	if err != nil {
		t.Fatalf("insert tenant 1: %v", err)
	}
	tenant2ID, err := db.SelectOne[int64](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, created_at, updated_at)
		VALUES (gen_random_uuid(), 'AI Anchor Tenant 2', 'ai-anchor-2', '#000000', '#ffffff', NOW(), NOW())
		RETURNING id
	`)
	if err != nil {
		t.Fatalf("insert tenant 2: %v", err)
	}

	// Verify check constraint, ON DELETE SET NULL for default_ai_agent_id, and conversations AI pause columns under tenant RLS.
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenant1ID)); err != nil {
			return err
		}

		agentID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO agents (tenant_id, uuid, kind, display_name, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'ai', 'Support AI', NOW(), NOW())
			RETURNING id
		`, tenant1ID)
		if err != nil {
			return fmt.Errorf("insert AI agent: %w", err)
		}

		var lastInboxID int64
		for _, mode := range []string{"store", "ignore", "reject"} {
			lastInboxID, err = db.SelectOne[int64](txCtx, `
				INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, media_ingestion, default_ai_agent_id, created_at, updated_at)
				VALUES (?, gen_random_uuid(), ?, 'email', 'enc', 'sec', ?, ?, NOW(), NOW())
				RETURNING id
			`, tenant1ID, "Inbox "+mode, mode, agentID)
			if err != nil {
				return fmt.Errorf("insert inbox with media_ingestion %q: %w", mode, err)
			}
		}

		if err := db.Transaction(txCtx, func(subCtx context.Context) error {
			_, err := db.Exec(subCtx, `
				INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, media_ingestion, created_at, updated_at)
				VALUES (?, gen_random_uuid(), 'Invalid Media Inbox', 'email', 'enc', 'sec', 'archive', NOW(), NOW())
			`, tenant1ID)
			return err
		}); err == nil {
			return fmt.Errorf("expected invalid media_ingestion 'archive' to fail check constraint")
		}

		if _, err := db.Exec(txCtx, "DELETE FROM agents WHERE id = ?", agentID); err != nil {
			return fmt.Errorf("delete AI agent: %w", err)
		}
		gotAgentID, err := db.SelectOne[*int64](txCtx, "SELECT default_ai_agent_id FROM inboxes WHERE id = ?", lastInboxID)
		if err != nil {
			return fmt.Errorf("query default_ai_agent_id after agent delete: %w", err)
		}
		if gotAgentID != nil {
			return fmt.Errorf("expected default_ai_agent_id to be NULL after agent deletion, got %d", *gotAgentID)
		}

		contactID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'AI Pause Contact', NOW(), NOW())
			RETURNING id
		`, tenant1ID)
		if err != nil {
			return err
		}

		pausedAt := time.Now().UTC().Truncate(time.Microsecond)
		conv, err := db.SelectOne[struct {
			AIPaused      bool       `db:"ai_paused"`
			AIPausedAt    *time.Time `db:"ai_paused_at"`
			AIPauseReason *string    `db:"ai_pause_reason"`
		}](txCtx, `
			INSERT INTO conversations (tenant_id, uuid, inbox_id, contact_id, ai_paused, ai_paused_at, ai_pause_reason, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, ?, TRUE, ?, 'human_handoff', NOW(), NOW())
			RETURNING ai_paused, ai_paused_at, ai_pause_reason
		`, tenant1ID, lastInboxID, contactID, pausedAt)
		if err != nil {
			return fmt.Errorf("insert conversation with AI pause columns: %w", err)
		}
		if !conv.AIPaused || conv.AIPausedAt == nil || !conv.AIPausedAt.Equal(pausedAt) || conv.AIPauseReason == nil || *conv.AIPauseReason != "human_handoff" {
			return fmt.Errorf("unexpected conversation AI pause values: %+v", conv)
		}

		return nil
	}); err != nil {
		t.Fatalf("AI anchor constraint/column round-trip failed: %v", err)
	}

	var targetMigration func(context.Context) error
	for _, m := range migrations.All {
		if m.Name == "2024_01_01_000140_extend_agents_inboxes_conversations_for_ai" {
			targetMigration = m.Run
			break
		}
	}
	if targetMigration == nil {
		t.Fatalf("migration 2024_01_01_000140_extend_agents_inboxes_conversations_for_ai not registered in migrations.All")
	}

	resetSchema := func(txCtx context.Context) error {
		for _, stmt := range []string{
			"ALTER TABLE conversations DROP COLUMN ai_paused;",
			"ALTER TABLE conversations DROP COLUMN ai_paused_at;",
			"ALTER TABLE conversations DROP COLUMN ai_pause_reason;",
			"DROP INDEX inboxes_tenant_id_default_ai_agent_id_index;",
			"ALTER TABLE inboxes DROP CONSTRAINT inboxes_media_ingestion_check;",
			"ALTER TABLE inboxes DROP CONSTRAINT IF EXISTS inboxes_default_ai_agent_id_foreign;",
			"ALTER TABLE inboxes DROP CONSTRAINT IF EXISTS inboxes_tenant_default_ai_agent_foreign;",
			"ALTER TABLE inboxes DROP COLUMN default_ai_agent_id;",
			"ALTER TABLE inboxes DROP COLUMN media_ingestion;",
			"ALTER TABLE agents DROP CONSTRAINT agents_tenant_id_id_unique CASCADE;",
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

		type seededInbox struct {
			tenantID      int64
			channel       string
			wantIngestion string
			inboxID       int64
		}
		cases := []seededInbox{
			{tenantID: tenant1ID, channel: models.InboxChannelMeta, wantIngestion: "ignore"},
			{tenantID: tenant1ID, channel: models.InboxChannelLivechat, wantIngestion: "reject"},
			{tenantID: tenant1ID, channel: models.InboxChannelEmail, wantIngestion: "store"},
			{tenantID: tenant2ID, channel: models.InboxChannelWhatsApp, wantIngestion: "store"},
			{tenantID: tenant2ID, channel: models.InboxChannelMercadoLibre, wantIngestion: "store"},
		}

		for i := range cases {
			c := &cases[i]
			if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", c.tenantID)); err != nil {
				return err
			}
			c.inboxID, err = db.SelectOne[int64](txCtx, `
				INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, created_at, updated_at)
				VALUES (?, gen_random_uuid(), ?, ?, 'enc', 'sec', NOW(), NOW())
				RETURNING id
			`, c.tenantID, "Replay Inbox "+c.channel, c.channel)
			if err != nil {
				return err
			}
		}

		// Clear tenant setting before running migration to verify NO FORCE RLS backfill works across tenants.
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', '', true)"); err != nil {
			return err
		}

		if err := targetMigration(txCtx); err != nil {
			return fmt.Errorf("run migration: %w", err)
		}

		if err := assertRLSForced(txCtx, "agents", "inboxes", "conversations"); err != nil {
			return err
		}

		for _, c := range cases {
			if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", c.tenantID)); err != nil {
				return err
			}
			gotIngestion, err := db.SelectOne[string](txCtx, "SELECT media_ingestion FROM inboxes WHERE id = ?", c.inboxID)
			if err != nil {
				return fmt.Errorf("select backfilled media_ingestion for %s: %w", c.channel, err)
			}
			if gotIngestion != c.wantIngestion {
				return fmt.Errorf("channel %s backfilled media_ingestion=%q, want %q", c.channel, gotIngestion, c.wantIngestion)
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
			if _, err := db.Exec(txCtx, `
				INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, created_at, updated_at)
				VALUES (?, gen_random_uuid(), 'Fail Backfill Inbox', 'meta', 'enc', 'sec', NOW(), NOW())
			`, tenant1ID); err != nil {
				return err
			}

			if _, err := db.Exec(txCtx, `
				CREATE FUNCTION fail_inboxes_media_backfill() RETURNS trigger AS $$
				BEGIN
					IF EXISTS (
						SELECT 1 FROM pg_class
						WHERE oid = 'public.inboxes'::regclass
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
				CREATE TRIGGER inboxes_fail_media_backfill
				BEFORE UPDATE ON inboxes
				FOR EACH ROW
				EXECUTE FUNCTION fail_inboxes_media_backfill();
			`); err != nil {
				return fmt.Errorf("create trigger: %w", err)
			}

			if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', '', true)"); err != nil {
				return err
			}

			migErr = db.Transaction(txCtx, func(subCtx context.Context) error {
				return targetMigration(subCtx)
			})
			if migErr == nil {
				return fmt.Errorf("expected targetMigration to fail and roll back during backfill")
			}

			if err := assertRLSForced(txCtx, "inboxes"); err != nil {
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
		if err := assertRLSForced(ctx, "inboxes"); err != nil {
			t.Fatalf("after outer transaction rollback: %v", err)
		}
	})
}
