package migrations

import (
	"context"
	"fmt"

	"go.laravel.com/db"
)

type tableConstraint struct {
	table string
	name  string
}

type compositeForeignKey struct {
	table      string
	name       string
	definition string
}

func enforceCompositeTenantForeignKeys(ctx context.Context) error {
	var statements []string

	statements = append(statements, `DO $$
		BEGIN
			IF NOT EXISTS (
				SELECT 1
				FROM pg_constraint
				WHERE conname = 'agents_tenant_id_id_unique'
				  AND conrelid = 'agents'::regclass
				  AND contype = 'u'
			) THEN
				RAISE EXCEPTION 'expected unique constraint agents_tenant_id_id_unique on agents';
			END IF;
		END
		$$;`)

	parentUniques := []tableConstraint{
		{table: "inboxes", name: "inboxes_tenant_id_id_unique"},
		{table: "contacts", name: "contacts_tenant_id_id_unique"},
		{table: "conversations", name: "conversations_tenant_id_id_unique"},
		{table: "messages", name: "messages_tenant_id_id_unique"},
	}

	for _, uc := range parentUniques {
		statements = append(statements, fmt.Sprintf(`DO $$
		BEGIN
			IF NOT EXISTS (
				SELECT 1
				FROM pg_constraint
				WHERE conname = '%s'
				  AND conrelid = '%s'::regclass
				  AND contype = 'u'
			) THEN
				ALTER TABLE %s ADD CONSTRAINT %s UNIQUE (tenant_id, id);
			END IF;
		END
		$$;`, uc.name, uc.table, uc.table, uc.name))
	}

	legacyForeignKeys := []tableConstraint{
		{table: "ai_turn_logs", name: "ai_turn_logs_conversation_id_foreign"},
		{table: "ai_turn_logs", name: "ai_turn_logs_trigger_message_id_foreign"},
		{table: "ai_turn_logs", name: "ai_turn_logs_response_message_id_foreign"},
		{table: "inboxes", name: "inboxes_default_ai_agent_id_foreign"},
		{table: "attachments", name: "attachments_conversation_id_foreign"},
		{table: "attachments", name: "attachments_message_id_foreign"},
		{table: "conversations", name: "conversations_assigned_agent_id_foreign"},
		{table: "conversations", name: "conversations_contact_id_foreign"},
		{table: "conversations", name: "conversations_inbox_id_foreign"},
		{table: "messages", name: "messages_conversation_id_foreign"},
		{table: "messages", name: "messages_sender_agent_id_foreign"},
		{table: "contact_notes", name: "contact_notes_contact_id_foreign"},
		{table: "visitors", name: "visitors_contact_id_foreign"},
	}

	for _, fk := range legacyForeignKeys {
		statements = append(statements, fmt.Sprintf(`DO $$
		BEGIN
			IF EXISTS (
				SELECT 1
				FROM pg_constraint
				WHERE conname = '%s'
				  AND conrelid = '%s'::regclass
				  AND contype = 'f'
			) THEN
				ALTER TABLE %s DROP CONSTRAINT %s;
			END IF;
		END
		$$;`, fk.name, fk.table, fk.table, fk.name))
	}

	compositeForeignKeys := []compositeForeignKey{
		{
			table:      "ai_turn_logs",
			name:       "ai_turn_logs_tenant_conversation_foreign",
			definition: "FOREIGN KEY (tenant_id, conversation_id) REFERENCES conversations (tenant_id, id) MATCH SIMPLE ON DELETE CASCADE",
		},
		{
			table:      "ai_turn_logs",
			name:       "ai_turn_logs_tenant_trigger_message_foreign",
			definition: "FOREIGN KEY (tenant_id, trigger_message_id) REFERENCES messages (tenant_id, id) MATCH SIMPLE ON DELETE SET NULL (trigger_message_id)",
		},
		{
			table:      "ai_turn_logs",
			name:       "ai_turn_logs_tenant_response_message_foreign",
			definition: "FOREIGN KEY (tenant_id, response_message_id) REFERENCES messages (tenant_id, id) MATCH SIMPLE ON DELETE SET NULL (response_message_id)",
		},
		{
			table:      "inboxes",
			name:       "inboxes_tenant_default_ai_agent_foreign",
			definition: "FOREIGN KEY (tenant_id, default_ai_agent_id) REFERENCES agents (tenant_id, id) MATCH SIMPLE ON DELETE SET NULL (default_ai_agent_id)",
		},
		{
			table:      "attachments",
			name:       "attachments_tenant_conversation_foreign",
			definition: "FOREIGN KEY (tenant_id, conversation_id) REFERENCES conversations (tenant_id, id) MATCH SIMPLE ON DELETE CASCADE",
		},
		{
			table:      "attachments",
			name:       "attachments_tenant_message_foreign",
			definition: "FOREIGN KEY (tenant_id, message_id) REFERENCES messages (tenant_id, id) MATCH SIMPLE ON DELETE CASCADE",
		},
		{
			table:      "conversations",
			name:       "conversations_tenant_assigned_agent_foreign",
			definition: "FOREIGN KEY (tenant_id, assigned_agent_id) REFERENCES agents (tenant_id, id) MATCH SIMPLE ON DELETE SET NULL (assigned_agent_id)",
		},
		{
			table:      "conversations",
			name:       "conversations_tenant_contact_foreign",
			definition: "FOREIGN KEY (tenant_id, contact_id) REFERENCES contacts (tenant_id, id) MATCH SIMPLE ON DELETE NO ACTION",
		},
		{
			table:      "conversations",
			name:       "conversations_tenant_inbox_foreign",
			definition: "FOREIGN KEY (tenant_id, inbox_id) REFERENCES inboxes (tenant_id, id) MATCH SIMPLE ON DELETE NO ACTION",
		},
		{
			table:      "messages",
			name:       "messages_tenant_conversation_foreign",
			definition: "FOREIGN KEY (tenant_id, conversation_id) REFERENCES conversations (tenant_id, id) MATCH SIMPLE ON DELETE CASCADE",
		},
		{
			table:      "messages",
			name:       "messages_tenant_sender_agent_foreign",
			definition: "FOREIGN KEY (tenant_id, sender_agent_id) REFERENCES agents (tenant_id, id) MATCH SIMPLE ON DELETE NO ACTION",
		},
		{
			table:      "contact_notes",
			name:       "contact_notes_tenant_contact_foreign",
			definition: "FOREIGN KEY (tenant_id, contact_id) REFERENCES contacts (tenant_id, id) MATCH SIMPLE ON DELETE CASCADE",
		},
		{
			table:      "visitors",
			name:       "visitors_tenant_contact_foreign",
			definition: "FOREIGN KEY (tenant_id, contact_id) REFERENCES contacts (tenant_id, id) MATCH SIMPLE ON DELETE SET NULL (contact_id)",
		},
	}

	for _, fk := range compositeForeignKeys {
		statements = append(statements, fmt.Sprintf(`DO $$
		BEGIN
			IF NOT EXISTS (
				SELECT 1
				FROM pg_constraint
				WHERE conname = '%s'
				  AND conrelid = '%s'::regclass
				  AND contype = 'f'
			) THEN
				ALTER TABLE %s ADD CONSTRAINT %s %s;
			END IF;
		END
		$$;`, fk.name, fk.table, fk.table, fk.name, fk.definition))
	}

	statements = append(statements,
		"CREATE INDEX IF NOT EXISTS messages_tenant_id_conversation_id_created_at_id_index ON messages (tenant_id, conversation_id, created_at DESC, id DESC);",
	)

	for _, stmt := range statements {
		if _, err := db.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("enforce composite tenant foreign keys (%s): %w", stmt, err)
		}
	}

	return nil
}
