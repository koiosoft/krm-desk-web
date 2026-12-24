package migrations

import (
	"context"
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createConversationsTable(ctx context.Context) error {
	if err := schema.Create(ctx, "conversations", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("tenant_id").Constrained().CascadeOnDelete()
		table.UUID("uuid").Unique()
		table.ForeignID("inbox_id").Constrained().NoActionOnDelete()
		table.ForeignID("contact_id").Constrained().NoActionOnDelete()
		table.ForeignID("assigned_agent_id").Nullable().References("agents").NullOnDelete()
		table.Text("status").Default("open")
		table.Text("subject").Nullable()
		table.Text("external_thread_id").Nullable()
		table.JSONB("channel_metadata").Default("{}")
		table.TimestampTZ("last_message_at").Nullable()
		table.TimestampsTZ()

		table.Check("conversations_status_check", "status IN ('open', 'abandoned', 'resolved')")
	}); err != nil {
		return err
	}

	const tenantExpr = "tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::bigint"

	statements := []string{
		"CREATE INDEX conversations_tenant_id_status_last_message_at_index ON conversations (tenant_id, status, last_message_at DESC);",
		"CREATE INDEX conversations_tenant_id_assigned_agent_id_index ON conversations (tenant_id, assigned_agent_id) WHERE assigned_agent_id IS NOT NULL;",
		"CREATE INDEX conversations_tenant_id_inbox_id_external_thread_id_index ON conversations (tenant_id, inbox_id, external_thread_id) WHERE external_thread_id IS NOT NULL;",
		"ALTER TABLE conversations ENABLE ROW LEVEL SECURITY;",
		"ALTER TABLE conversations FORCE ROW LEVEL SECURITY;",
		fmt.Sprintf("CREATE POLICY conversations_select_tenant ON conversations FOR SELECT USING (%s);", tenantExpr),
		fmt.Sprintf("CREATE POLICY conversations_insert_tenant ON conversations FOR INSERT WITH CHECK (%s);", tenantExpr),
		fmt.Sprintf("CREATE POLICY conversations_update_tenant ON conversations FOR UPDATE USING (%s) WITH CHECK (%s);", tenantExpr, tenantExpr),
		fmt.Sprintf("CREATE POLICY conversations_delete_tenant ON conversations FOR DELETE USING (%s);", tenantExpr),
	}

	for _, stmt := range statements {
		if _, err := db.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("create conversations table (%s): %w", stmt, err)
		}
	}

	return nil
}
