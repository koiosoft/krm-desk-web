package migrations

import (
	"context"
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func addConversationUnreadCountAndAutomationIndexes(ctx context.Context) error {
	if err := schema.Alter(ctx, "conversations", func(table *schema.Blueprint) {
		table.Integer("unread_count").Default(0)
		table.Check("conversations_unread_count_check", "unread_count >= 0")
	}); err != nil {
		return err
	}

	statements := []string{
		"CREATE INDEX IF NOT EXISTS conversations_tenant_id_open_status_last_message_at_index ON conversations (tenant_id, status, last_message_at) WHERE status = 'open';",
		"CREATE INDEX IF NOT EXISTS messages_tenant_id_updated_at_outbound_processing_index ON messages (tenant_id, updated_at) WHERE direction = 'outbound' AND delivery_status = 'processing';",
		"CREATE INDEX IF NOT EXISTS ai_turn_logs_tenant_id_trigger_message_id_index ON ai_turn_logs (tenant_id, trigger_message_id) WHERE trigger_message_id IS NOT NULL;",
	}

	for _, stmt := range statements {
		if _, err := db.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("add conversation unread count and automation indexes (%s): %w", stmt, err)
		}
	}

	return nil
}
