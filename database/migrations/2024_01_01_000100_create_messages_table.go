package migrations

import (
	"context"
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createMessagesTable(ctx context.Context) error {
	if err := schema.Create(ctx, "messages", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("tenant_id").Constrained().CascadeOnDelete()
		table.UUID("uuid").Unique()
		table.ForeignID("conversation_id").Constrained().CascadeOnDelete()
		table.Text("direction")
		table.Text("sender_type")
		table.ForeignID("sender_agent_id").Nullable().References("agents").NoActionOnDelete()
		table.Text("body")
		table.Text("delivery_status")
		table.Text("external_message_id").Nullable()
		table.JSONB("channel_metadata").Default("{}")
		table.Integer("attempts").Default(0)
		table.Text("last_error").Nullable()
		table.TimestampsTZ()

		table.Check("messages_direction_check", "direction IN ('inbound', 'outbound', 'internal_note')")
		table.Check("messages_sender_type_check", "sender_type IN ('contact', 'agent', 'system')")
		table.Check("messages_delivery_status_check", "delivery_status IN ('pending', 'processing', 'sent', 'failed')")
		table.Check("messages_sender_agent_check", "(sender_type = 'agent' AND sender_agent_id IS NOT NULL) OR (sender_type IN ('contact', 'system') AND sender_agent_id IS NULL)")
	}); err != nil {
		return err
	}

	const tenantExpr = "tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::bigint"

	statements := []string{
		"CREATE INDEX messages_tenant_id_conversation_id_created_at_index ON messages (tenant_id, conversation_id, created_at ASC);",
		"CREATE UNIQUE INDEX messages_tenant_id_conversation_id_external_message_id_unique ON messages (tenant_id, conversation_id, external_message_id) WHERE external_message_id IS NOT NULL;",
		"ALTER TABLE messages ENABLE ROW LEVEL SECURITY;",
		"ALTER TABLE messages FORCE ROW LEVEL SECURITY;",
		fmt.Sprintf("CREATE POLICY messages_select_tenant ON messages FOR SELECT USING (%s);", tenantExpr),
		fmt.Sprintf("CREATE POLICY messages_insert_tenant ON messages FOR INSERT WITH CHECK (%s);", tenantExpr),
		fmt.Sprintf("CREATE POLICY messages_update_tenant ON messages FOR UPDATE USING (%s) WITH CHECK (%s);", tenantExpr, tenantExpr),
		fmt.Sprintf("CREATE POLICY messages_delete_tenant ON messages FOR DELETE USING (%s);", tenantExpr),
	}

	for _, stmt := range statements {
		if _, err := db.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("create messages table (%s): %w", stmt, err)
		}
	}

	return nil
}
