package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createVisitorsTable(ctx context.Context) error {
	return schema.Create(ctx, "visitors", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("tenant_id").Constrained().CascadeOnDelete()
		table.UUID("uuid").Unique()
		table.ForeignID("contact_id").Nullable().Constrained().NullOnDelete()
		table.TimestampTZ("last_seen_at").Nullable()
		table.TimestampsTZ()
	})
}
