package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createTenantUsersTable(ctx context.Context) error {
	return schema.Create(ctx, "tenant_users", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("tenant_id").Constrained().CascadeOnDelete()
		table.ForeignID("user_id").Constrained().CascadeOnDelete()
		table.Text("role").Default("agent")
		table.Text("availability").Default("offline")
		table.TimestampTZ("last_active_at").Nullable()
		table.TimestampsTZ()

		table.Check("tenant_users_role_check", "role IN ('admin', 'agent')")
		table.Check("tenant_users_availability_check", "availability IN ('online', 'away', 'offline')")
		table.Unique("tenant_id", "user_id")
	})
}
