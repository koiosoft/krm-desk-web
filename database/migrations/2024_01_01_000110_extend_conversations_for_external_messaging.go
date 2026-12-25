package migrations

import (
	"context"
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func extendConversationsForExternalMessaging(ctx context.Context) error {
	if err := schema.Alter(ctx, "conversations", func(table *schema.Blueprint) {
		table.Text("interaction_type").Default("direct_message")
		table.TimestampTZ("messaging_window_expires_at").Nullable()
		table.Check("conversations_interaction_type_check", "interaction_type IN ('direct_message', 'post_comment', 'public_question', 'email', 'livechat')")
	}); err != nil {
		return err
	}

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		// Suspend FORCE RLS inside a single transaction so the table owner can backfill across all tenants.
		statements := []string{
			"ALTER TABLE conversations NO FORCE ROW LEVEL SECURITY;",
			"ALTER TABLE inboxes NO FORCE ROW LEVEL SECURITY;",
			`UPDATE conversations c
			 SET interaction_type = CASE i.channel
			     WHEN 'email' THEN 'email'
			     WHEN 'livechat' THEN 'livechat'
			     ELSE 'direct_message'
			 END
			 FROM inboxes i
			 WHERE i.id = c.inbox_id;`,
			"ALTER TABLE inboxes FORCE ROW LEVEL SECURITY;",
			"ALTER TABLE conversations FORCE ROW LEVEL SECURITY;",
		}

		for _, stmt := range statements {
			if _, err := db.Exec(txCtx, stmt); err != nil {
				return fmt.Errorf("extend conversations backfill (%s): %w", stmt, err)
			}
		}

		return nil
	}); err != nil {
		return err
	}

	if _, err := db.Exec(ctx, "CREATE INDEX messages_tenant_id_external_message_id_index ON messages (tenant_id, external_message_id) WHERE external_message_id IS NOT NULL;"); err != nil {
		return fmt.Errorf("extend conversations messages index: %w", err)
	}

	return nil
}
