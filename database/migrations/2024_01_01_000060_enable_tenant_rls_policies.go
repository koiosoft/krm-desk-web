package migrations

import (
	"context"
	"fmt"

	"go.laravel.com/db"
)

func enableTenantRLSPolicies(ctx context.Context) error {
	const (
		tenantExpr = "tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::bigint"
		userExpr   = "user_id = NULLIF(current_setting('app.current_user_id', true), '')::bigint"
	)

	rlsTables := []string{
		"tenants",
		"tenant_users",
		"contacts",
		"visitors",
		"contact_notes",
	}

	var statements []string
	for _, table := range rlsTables {
		statements = append(statements,
			fmt.Sprintf("ALTER TABLE %s ENABLE ROW LEVEL SECURITY;", table),
			fmt.Sprintf("ALTER TABLE %s FORCE ROW LEVEL SECURITY;", table),
		)
	}

	statements = append(statements,
		"CREATE POLICY tenants_select_membership ON tenants FOR SELECT USING (EXISTS (SELECT 1 FROM tenant_users tu WHERE tu.tenant_id = tenants.id AND tu.user_id = NULLIF(current_setting('app.current_user_id', true), '')::bigint));",
		fmt.Sprintf("CREATE POLICY tenant_users_select_dual ON tenant_users FOR SELECT USING (%s OR %s);", tenantExpr, userExpr),
	)

	for _, table := range []string{"contacts", "visitors", "contact_notes"} {
		statements = append(statements,
			fmt.Sprintf("CREATE POLICY %s_select_tenant ON %s FOR SELECT USING (%s);", table, table, tenantExpr),
		)
	}

	tenantScopedTables := []string{"tenant_users", "contacts", "visitors", "contact_notes"}
	for _, table := range tenantScopedTables {
		statements = append(statements,
			fmt.Sprintf("CREATE POLICY %s_insert_tenant ON %s FOR INSERT WITH CHECK (%s);", table, table, tenantExpr),
		)
	}
	for _, table := range tenantScopedTables {
		statements = append(statements,
			fmt.Sprintf("CREATE POLICY %s_update_tenant ON %s FOR UPDATE USING (%s) WITH CHECK (%s);", table, table, tenantExpr, tenantExpr),
		)
	}
	for _, table := range tenantScopedTables {
		statements = append(statements,
			fmt.Sprintf("CREATE POLICY %s_delete_tenant ON %s FOR DELETE USING (%s);", table, table, tenantExpr),
		)
	}

	for _, stmt := range statements {
		if _, err := db.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("enable tenant RLS (%s): %w", stmt, err)
		}
	}

	return nil
}
