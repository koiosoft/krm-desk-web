package feature_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/hash"

	"app/database/seeders"
	"app/models"
	"app/tests"
)

func TestSeedKoiosoftAbortsOnInvalidEnv(t *testing.T) {
	cases := []struct {
		name     string
		email    string
		password *string
	}{
		{name: "empty email", email: "", password: new("valid-password-123")},
		{name: "whitespace email", email: "   ", password: new("valid-password-123")},
		{name: "missing password", email: "admin@koiosoft.test", password: nil},
		{name: "empty password", email: "admin@koiosoft.test", password: new("")},
		{name: "too short password", email: "admin@koiosoft.test", password: new("short-11-ch")},
		{name: "too long password", email: "admin@koiosoft.test", password: new(strings.Repeat("a", 73))},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := tests.New(t)
			ctx := client.Context()

			t.Setenv("KRM_ADMIN_EMAIL", tc.email)
			if tc.password == nil {
				prev, had := os.LookupEnv("KRM_ADMIN_PASSWORD")
				if err := os.Unsetenv("KRM_ADMIN_PASSWORD"); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if had {
						_ = os.Setenv("KRM_ADMIN_PASSWORD", prev)
					}
				})
			} else {
				t.Setenv("KRM_ADMIN_PASSWORD", *tc.password)
			}

			if err := seeders.SeedKoiosoft(ctx); err == nil {
				t.Fatalf("expected error for case %q, got nil", tc.name)
			}

			client.AssertDatabaseCount("tenants", 0)
			client.AssertDatabaseCount("users", 0)
			client.AssertDatabaseCount("tenant_users", 0)
		})
	}
}

func TestSeedKoiosoftIsIdempotentAndUpdatesPassword(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	const initialPassword = "initial-admin-password-123"
	const updatedPassword = "updated-admin-password-456"
	const adminEmail = "admin@koiosoft.test"

	t.Setenv("KRM_ADMIN_EMAIL", adminEmail)
	t.Setenv("KRM_ADMIN_PASSWORD", initialPassword)
	t.Setenv("KRM_ADMIN_NAME", "")

	if err := seeders.SeedKoiosoft(ctx); err != nil {
		t.Fatalf("first seed failed: %v", err)
	}

	client.AssertDatabaseCount("tenants", 1)
	client.AssertDatabaseCount("users", 1)
	client.AssertDatabaseCount("tenant_users", 1)

	tenant, err := db.SelectOne[models.Tenant](ctx, "SELECT * FROM tenants WHERE slug = ?", "koiosoft")
	if err != nil {
		t.Fatalf("query seeded tenant: %v", err)
	}
	if tenant.Name != "KOIOSOFT" || !tenant.IsActive || tenant.LogoURL != nil {
		t.Fatalf("unexpected seeded tenant: %+v", tenant)
	}

	user, err := db.SelectOne[models.User](ctx, "SELECT * FROM users WHERE email = ?", adminEmail)
	if err != nil {
		t.Fatalf("query seeded user: %v", err)
	}
	if user.Name != "KOIOSOFT Admin" || user.EmailVerifiedAt == nil {
		t.Fatalf("unexpected seeded user: %+v", user)
	}
	if !hash.Check(initialPassword, user.Password) {
		t.Fatalf("expected stored hash to verify initial password")
	}

	membership, err := db.SelectOne[models.TenantUser](ctx, "SELECT * FROM tenant_users WHERE tenant_id = ? AND user_id = ?", tenant.ID, user.ID)
	if err != nil {
		t.Fatalf("query seeded tenant_user: %v", err)
	}
	if membership.Role != "admin" || membership.Availability != "online" {
		t.Fatalf("unexpected seeded membership: %+v", membership)
	}

	t.Setenv("KRM_ADMIN_PASSWORD", updatedPassword)
	t.Setenv("KRM_ADMIN_NAME", "KOIOSOFT Root Admin")

	if err := seeders.SeedKoiosoft(ctx); err != nil {
		t.Fatalf("second seed failed: %v", err)
	}

	client.AssertDatabaseCount("tenants", 1)
	client.AssertDatabaseCount("users", 1)
	client.AssertDatabaseCount("tenant_users", 1)

	tenantAfter, err := db.SelectOne[models.Tenant](ctx, "SELECT * FROM tenants WHERE slug = ?", "koiosoft")
	if err != nil {
		t.Fatalf("re-query seeded tenant: %v", err)
	}
	if tenantAfter.UUID != tenant.UUID {
		t.Fatalf("expected tenant uuid to remain %q, got %q", tenant.UUID, tenantAfter.UUID)
	}

	userAfter, err := db.SelectOne[models.User](ctx, "SELECT * FROM users WHERE email = ?", adminEmail)
	if err != nil {
		t.Fatalf("re-query seeded user: %v", err)
	}
	if userAfter.Name != "KOIOSOFT Root Admin" {
		t.Fatalf("expected updated user name, got %q", userAfter.Name)
	}
	if hash.Check(initialPassword, userAfter.Password) {
		t.Fatalf("expected old password hash to be replaced")
	}
	if !hash.Check(updatedPassword, userAfter.Password) {
		t.Fatalf("expected new password hash to verify updated password")
	}
}

func TestSeedKoiosoftRejectsUnprivilegedRuntimeRole(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	t.Setenv("KRM_ADMIN_EMAIL", "admin@koiosoft.test")
	t.Setenv("KRM_ADMIN_PASSWORD", "valid-password-123")
	t.Setenv("KRM_ADMIN_NAME", "KOIOSOFT Admin")

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SET LOCAL ROLE krm_app"); err != nil {
			t.Fatalf("set local role krm_app: %v", err)
		}

		if err := seeders.SeedKoiosoft(txCtx); err == nil {
			t.Fatalf("expected SeedKoiosoft to fail under unprivileged krm_app role")
		}

		return nil
	}); err != nil {
		t.Fatalf("transaction failed: %v", err)
	}
}
