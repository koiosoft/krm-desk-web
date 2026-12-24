package seeders

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/hash"
)

const (
	defaultKoiosoftAdminName    = "KOIOSOFT Admin"
	defaultKoiosoftBrandPrimary = "#0f172a"
	defaultKoiosoftBrandAccent  = "#2563eb"
	minAdminPasswordBytes       = 12
	maxAdminPasswordBytes       = 72
)

// SeedKoiosoft idempotently seeds KOIOSOFT (Tenant #1), its initial admin user,
// the admin tenant_users membership, and the admin's human agent using migration privileges.
func SeedKoiosoft(ctx context.Context) error {
	email := strings.TrimSpace(os.Getenv("KRM_ADMIN_EMAIL"))
	if email == "" {
		return errors.New("koiosoft seeder: KRM_ADMIN_EMAIL is required")
	}

	password, ok := os.LookupEnv("KRM_ADMIN_PASSWORD")
	if !ok || len(password) < minAdminPasswordBytes || len(password) > maxAdminPasswordBytes {
		return fmt.Errorf("koiosoft seeder: KRM_ADMIN_PASSWORD must be between %d and %d bytes", minAdminPasswordBytes, maxAdminPasswordBytes)
	}

	name := strings.TrimSpace(os.Getenv("KRM_ADMIN_NAME"))
	if name == "" {
		name = defaultKoiosoftAdminName
	}

	passwordHash, err := hash.Make(ctx, password)
	if err != nil {
		return fmt.Errorf("koiosoft seeder: hash password: %w", err)
	}

	return db.Transaction(ctx, func(txCtx context.Context) error {
		// tenants enforces FORCE ROW LEVEL SECURITY with only a SELECT policy, so the
		// table owner (krm_migrator) temporarily suspends FORCE RLS inside this transaction.
		if _, err := db.Exec(txCtx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
			return fmt.Errorf("koiosoft seeder: relax tenants force rls: %w", err)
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
		`, "KOIOSOFT", "koiosoft", defaultKoiosoftBrandPrimary, defaultKoiosoftBrandAccent)
		if err != nil {
			return fmt.Errorf("koiosoft seeder: upsert tenant: %w", err)
		}

		if _, err := db.Exec(txCtx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
			return fmt.Errorf("koiosoft seeder: restore tenants force rls: %w", err)
		}

		userID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO users (name, email, email_verified_at, password, created_at, updated_at)
			VALUES (?, ?, NOW(), ?, NOW(), NOW())
			ON CONFLICT (email) DO UPDATE
			SET name = EXCLUDED.name,
				password = EXCLUDED.password,
				email_verified_at = COALESCE(users.email_verified_at, EXCLUDED.email_verified_at),
				updated_at = NOW()
			RETURNING id
		`, name, email, passwordHash)
		if err != nil {
			return fmt.Errorf("koiosoft seeder: upsert user: %w", err)
		}

		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(tenantID, 10)); err != nil {
			return fmt.Errorf("koiosoft seeder: set tenant context: %w", err)
		}

		if _, err := db.Exec(txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
			VALUES (?, ?, 'admin', 'online', NOW(), NOW())
			ON CONFLICT (tenant_id, user_id) DO UPDATE
			SET role = EXCLUDED.role,
				availability = EXCLUDED.availability,
				updated_at = NOW()
		`, tenantID, userID); err != nil {
			return fmt.Errorf("koiosoft seeder: upsert tenant_user: %w", err)
		}

		return upsertTenantAdminAgent(txCtx, "koiosoft seeder", tenantID, userID, name)
	})
}
