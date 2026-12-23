package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createContactNotesTable(ctx context.Context) error {
	return schema.Create(ctx, "contact_notes", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("tenant_id").Constrained().CascadeOnDelete()
		table.ForeignID("contact_id").Constrained().CascadeOnDelete()
		table.ForeignID("author_user_id").References("users")
		table.Text("body")
		table.TimestampsTZ()
	})
}
