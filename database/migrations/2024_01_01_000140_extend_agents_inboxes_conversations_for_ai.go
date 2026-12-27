package migrations

import (
	"context"
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func extendAgentsInboxesConversationsForAI(ctx context.Context) error {
	if err := schema.Alter(ctx, "agents", func(table *schema.Blueprint) {
		table.Unique("tenant_id", "id")
	}); err != nil {
		return err
	}

	if err := schema.Alter(ctx, "inboxes", func(table *schema.Blueprint) {
		table.Text("media_ingestion").Default("store")
		table.ForeignID("default_ai_agent_id").Nullable().References("agents").NullOnDelete()

		table.Check("inboxes_media_ingestion_check", "media_ingestion IN ('store', 'ignore', 'reject')")
	}); err != nil {
		return err
	}

	if _, err := db.Exec(ctx, "CREATE INDEX inboxes_tenant_id_default_ai_agent_id_index ON inboxes (tenant_id, default_ai_agent_id) WHERE default_ai_agent_id IS NOT NULL;"); err != nil {
		return fmt.Errorf("extend inboxes default_ai_agent_id index: %w", err)
	}

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		// Suspend FORCE RLS inside a single transaction so the table owner can backfill across all tenants.
		statements := []string{
			"ALTER TABLE inboxes NO FORCE ROW LEVEL SECURITY;",
			`UPDATE inboxes
			 SET media_ingestion = CASE channel
			     WHEN 'meta' THEN 'ignore'
			     WHEN 'livechat' THEN 'reject'
			     ELSE 'store'
			 END;`,
			"ALTER TABLE inboxes FORCE ROW LEVEL SECURITY;",
		}

		for _, stmt := range statements {
			if _, err := db.Exec(txCtx, stmt); err != nil {
				return fmt.Errorf("extend inboxes media_ingestion backfill (%s): %w", stmt, err)
			}
		}

		return nil
	}); err != nil {
		return err
	}

	if err := schema.Alter(ctx, "conversations", func(table *schema.Blueprint) {
		table.Boolean("ai_paused").Default(false)
		table.TimestampTZ("ai_paused_at").Nullable()
		table.Text("ai_pause_reason").Nullable()
	}); err != nil {
		return err
	}

	return nil
}
