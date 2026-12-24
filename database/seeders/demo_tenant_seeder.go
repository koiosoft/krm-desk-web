package seeders

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/db"

	"app/models"
)

const (
	defaultDemoTenantName   = "DEMO Tenant"
	defaultDemoBrandPrimary = "#dc2626"
	defaultDemoBrandAccent  = "#f59e0b"
)

// SeedDemo idempotently seeds a second, DEV-ONLY tenant so the TenantSwitcher
// (which lists only tenants the current user belongs to) can be exercised and
// brand-token swaps visually validated. It refuses to run outside development.
//
// Unlike SeedKoiosoft it does not create or update the admin user: the
// membership and human agent attach to the existing user identified by
// KRM_ADMIN_EMAIL, so the switcher sees the demo tenant for whoever the
// developer logs in as.
func SeedDemo(ctx context.Context) error {
	if err := assertDevEnvironment(ctx); err != nil {
		return err
	}

	email := strings.TrimSpace(os.Getenv("KRM_ADMIN_EMAIL"))
	if email == "" {
		return errors.New("demo seeder: KRM_ADMIN_EMAIL is required")
	}

	return db.Transaction(ctx, func(txCtx context.Context) error {
		// tenants enforces FORCE ROW LEVEL SECURITY with only a SELECT policy, so the
		// table owner (krm_migrator) temporarily suspends FORCE RLS inside this transaction.
		if _, err := db.Exec(txCtx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
			return fmt.Errorf("demo seeder: relax tenants force rls: %w", err)
		}

		tenantID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, logo_url, is_active, created_at, updated_at)
			VALUES (gen_random_uuid(), ?, ?, ?, ?, NULL, TRUE, NOW(), NOW())
			ON CONFLICT (slug) DO UPDATE
			SET name = EXCLUDED.name,
				is_active = EXCLUDED.is_active,
				brand_primary = COALESCE(NULLIF(tenants.brand_primary, ''), EXCLUDED.brand_primary),
				brand_accent = COALESCE(NULLIF(tenants.brand_accent, ''), EXCLUDED.brand_accent),
				updated_at = NOW()
			RETURNING id
		`, defaultDemoTenantName, "demo", defaultDemoBrandPrimary, defaultDemoBrandAccent)
		if err != nil {
			return fmt.Errorf("demo seeder: upsert tenant: %w", err)
		}

		if _, err := db.Exec(txCtx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
			return fmt.Errorf("demo seeder: restore tenants force rls: %w", err)
		}

		user, err := db.SelectOne[models.User](txCtx, `
			SELECT * FROM users WHERE email = ?
		`, email)
		if err != nil {
			if db.IsNotFound(err) {
				return fmt.Errorf("demo seeder: no user with email %q; run `make seed` (koiosoft) first so the admin user exists", email)
			}

			return fmt.Errorf("demo seeder: look up user: %w", err)
		}

		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprint(tenantID)); err != nil {
			return fmt.Errorf("demo seeder: set tenant context: %w", err)
		}

		if _, err := db.Exec(txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
			VALUES (?, ?, 'admin', 'online', NOW(), NOW())
			ON CONFLICT (tenant_id, user_id) DO UPDATE
			SET role = EXCLUDED.role,
				availability = EXCLUDED.availability,
				updated_at = NOW()
		`, tenantID, user.ID); err != nil {
			return fmt.Errorf("demo seeder: upsert tenant_user: %w", err)
		}

		return upsertTenantAdminAgent(txCtx, "demo seeder", tenantID, user.ID, user.Name)
	})
}

// assertDevEnvironment fails loudly unless APP_ENV marks a non-production
// environment. The framework defaults APP_ENV to production when unset, so an
// unset or unknown value refuses to seed rather than silently doing nothing.
func assertDevEnvironment(ctx context.Context) error {
	env := config.From(ctx).App.Env
	switch env {
	case config.Local, config.Testing, config.Staging:
		return nil
	default:
		return fmt.Errorf("demo seeder: refusing to run outside development (APP_ENV=%q); set APP_ENV=local in .env", env)
	}
}
