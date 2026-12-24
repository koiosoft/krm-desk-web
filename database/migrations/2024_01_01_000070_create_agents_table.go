package migrations

import (
	"context"
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createAgentsTable(ctx context.Context) error {
	if err := schema.Create(ctx, "agents", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("tenant_id").Constrained().CascadeOnDelete()
		table.UUID("uuid").Unique()
		table.Text("kind")
		table.ForeignID("user_id").Nullable()
		table.Text("display_name")
		table.Boolean("is_active").Default(true)
		table.TimestampsTZ()

		table.Check("agents_kind_user_check", "(kind = 'human' AND user_id IS NOT NULL) OR (kind = 'ai' AND user_id IS NULL)")
	}); err != nil {
		return err
	}

	const tenantExpr = "tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::bigint"

	statements := []string{
		"ALTER TABLE agents ADD CONSTRAINT agents_tenant_user_foreign FOREIGN KEY (tenant_id, user_id) REFERENCES tenant_users (tenant_id, user_id) MATCH SIMPLE ON DELETE CASCADE;",
		"CREATE UNIQUE INDEX agents_tenant_id_user_id_unique ON agents (tenant_id, user_id) WHERE user_id IS NOT NULL;",
		"ALTER TABLE agents ENABLE ROW LEVEL SECURITY;",
		"ALTER TABLE agents FORCE ROW LEVEL SECURITY;",
		fmt.Sprintf("CREATE POLICY agents_select_tenant ON agents FOR SELECT USING (%s);", tenantExpr),
		fmt.Sprintf("CREATE POLICY agents_insert_tenant ON agents FOR INSERT WITH CHECK (%s);", tenantExpr),
		fmt.Sprintf("CREATE POLICY agents_update_tenant ON agents FOR UPDATE USING (%s) WITH CHECK (%s);", tenantExpr, tenantExpr),
		fmt.Sprintf("CREATE POLICY agents_delete_tenant ON agents FOR DELETE USING (%s);", tenantExpr),
		// Suspend FORCE RLS inside the migration transaction so the table owner can backfill across all tenants.
		"ALTER TABLE tenant_users NO FORCE ROW LEVEL SECURITY;",
		"ALTER TABLE agents NO FORCE ROW LEVEL SECURITY;",
		`INSERT INTO agents (tenant_id, uuid, kind, user_id, display_name, is_active, created_at, updated_at)
		 SELECT tu.tenant_id, gen_random_uuid(), 'human', tu.user_id, u.name, TRUE, COALESCE(tu.created_at, NOW()), COALESCE(tu.updated_at, NOW())
		 FROM tenant_users tu
		 INNER JOIN users u ON u.id = tu.user_id
		 ON CONFLICT (tenant_id, user_id) WHERE user_id IS NOT NULL DO NOTHING;`,
		"ALTER TABLE agents FORCE ROW LEVEL SECURITY;",
		"ALTER TABLE tenant_users FORCE ROW LEVEL SECURITY;",
	}

	for _, stmt := range statements {
		if _, err := db.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("create agents table (%s): %w", stmt, err)
		}
	}

	return nil
}
