package migrations

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createContactsTable(ctx context.Context) error {
	if err := schema.Create(ctx, "contacts", func(table *schema.Blueprint) {
		table.ID()
		table.ForeignID("tenant_id").Constrained().CascadeOnDelete()
		table.UUID("uuid").Unique()
		table.Text("name")
		table.Text("email").Nullable()
		table.Text("phone").Nullable()
		table.Text("external_id").Nullable()
		table.TimestampsTZ()
	}); err != nil {
		return err
	}

	if _, err := db.Exec(ctx, "CREATE UNIQUE INDEX contacts_tenant_id_email_unique ON contacts (tenant_id, email) WHERE email IS NOT NULL"); err != nil {
		return err
	}

	_, err := db.Exec(ctx, "CREATE UNIQUE INDEX contacts_tenant_id_phone_unique ON contacts (tenant_id, phone) WHERE phone IS NOT NULL")

	return err
}
