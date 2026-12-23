package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createTenantsTable(ctx context.Context) error {
	return schema.Create(ctx, "tenants", func(table *schema.Blueprint) {
		table.ID()
		table.UUID("uuid").Unique()
		table.Text("name")
		table.Text("slug").Unique()
		table.Text("brand_primary")
		table.Text("brand_accent")
		table.Text("logo_url").Nullable()
		table.Boolean("is_active").Default(true)
		table.TimestampsTZ()
	})
}
