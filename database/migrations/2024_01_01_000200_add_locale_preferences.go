package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func addLocalePreferences(ctx context.Context) error {
	if err := schema.Alter(ctx, "tenants", func(table *schema.Blueprint) {
		table.Text("default_locale").Default("es")
		table.Check("tenants_default_locale_check", "default_locale IN ('es','en')")
	}); err != nil {
		return err
	}

	return schema.Alter(ctx, "users", func(table *schema.Blueprint) {
		table.Text("locale").Nullable()
		table.Check("users_locale_check", "locale IS NULL OR locale IN ('es','en')")
	})
}
