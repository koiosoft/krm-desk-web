package migrations

import (
	"context"
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createInboxesTable(ctx context.Context) error {
	if err := schema.Create(ctx, "inboxes", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("tenant_id").Constrained().CascadeOnDelete()
		table.UUID("uuid").Unique()
		table.Text("name")
		table.Text("channel")
		table.Text("category").Default("general")
		table.Text("encrypted_config")
		table.Text("webhook_secret")
		table.Text("from_address").Nullable()
		table.Text("from_name_template").Nullable()
		table.Text("reply_to_address").Nullable()
		table.SoftDeletesTZ()
		table.Boolean("is_active").Default(true)
		table.TimestampsTZ()

		table.Check("inboxes_channel_check", "channel IN ('email', 'livechat', 'whatsapp', 'meta', 'mercadolibre')")
	}); err != nil {
		return err
	}

	const tenantExpr = "tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::bigint"

	statements := []string{
		"CREATE INDEX inboxes_tenant_id_category_index ON inboxes (tenant_id, category) WHERE deleted_at IS NULL;",
		"CREATE INDEX inboxes_tenant_id_channel_index ON inboxes (tenant_id, channel) WHERE deleted_at IS NULL;",
		"ALTER TABLE inboxes ENABLE ROW LEVEL SECURITY;",
		"ALTER TABLE inboxes FORCE ROW LEVEL SECURITY;",
		fmt.Sprintf("CREATE POLICY inboxes_select_tenant ON inboxes FOR SELECT USING (%s);", tenantExpr),
		fmt.Sprintf("CREATE POLICY inboxes_insert_tenant ON inboxes FOR INSERT WITH CHECK (%s);", tenantExpr),
		fmt.Sprintf("CREATE POLICY inboxes_update_tenant ON inboxes FOR UPDATE USING (%s) WITH CHECK (%s);", tenantExpr, tenantExpr),
		fmt.Sprintf("CREATE POLICY inboxes_delete_tenant ON inboxes FOR DELETE USING (%s);", tenantExpr),
	}

	for _, stmt := range statements {
		if _, err := db.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("create inboxes table (%s): %w", stmt, err)
		}
	}

	return nil
}
