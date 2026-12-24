package feature_test

import (
	"context"
	"os"
	"strconv"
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
			client.AssertDatabaseCount("agents", 0)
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
	client.AssertDatabaseCount("agents", 1)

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

	agent, err := db.SelectOne[models.Agent](ctx, "SELECT * FROM agents WHERE tenant_id = ? AND user_id = ?", tenant.ID, user.ID)
	if err != nil {
		t.Fatalf("query seeded agent: %v", err)
	}
	if agent.Kind != models.AgentKindHuman || agent.UserID == nil || *agent.UserID != user.ID || agent.DisplayName != "KOIOSOFT Admin" || !agent.IsActive || agent.UUID == "" {
		t.Fatalf("unexpected seeded agent: %+v", agent)
	}
	assertAgentsForceRLS(t, ctx)

	t.Setenv("KRM_ADMIN_PASSWORD", updatedPassword)
	t.Setenv("KRM_ADMIN_NAME", "KOIOSOFT Root Admin")

	if err := seeders.SeedKoiosoft(ctx); err != nil {
		t.Fatalf("second seed failed: %v", err)
	}

	client.AssertDatabaseCount("tenants", 1)
	client.AssertDatabaseCount("users", 1)
	client.AssertDatabaseCount("tenant_users", 1)
	client.AssertDatabaseCount("agents", 1)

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

	agentAfter, err := db.SelectOne[models.Agent](ctx, "SELECT * FROM agents WHERE tenant_id = ? AND user_id = ?", tenant.ID, user.ID)
	if err != nil {
		t.Fatalf("re-query seeded agent: %v", err)
	}
	if agentAfter.UUID != agent.UUID {
		t.Fatalf("expected agent uuid to remain %q, got %q", agent.UUID, agentAfter.UUID)
	}
	if agentAfter.DisplayName != "KOIOSOFT Root Admin" || agentAfter.Kind != models.AgentKindHuman || !agentAfter.IsActive {
		t.Fatalf("unexpected agent after re-seed: %+v", agentAfter)
	}
	assertAgentsForceRLS(t, ctx)
}

func TestSeedKoiosoftOnlySeedsAdminAgent(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	t.Setenv("KRM_ADMIN_EMAIL", "admin@koiosoft.test")
	t.Setenv("KRM_ADMIN_PASSWORD", "valid-password-123")
	t.Setenv("KRM_ADMIN_NAME", "KOIOSOFT Admin")

	if err := seeders.SeedKoiosoft(ctx); err != nil {
		t.Fatalf("initial seed failed: %v", err)
	}

	tenant, err := db.SelectOne[models.Tenant](ctx, "SELECT * FROM tenants WHERE slug = ?", "koiosoft")
	if err != nil {
		t.Fatalf("query koiosoft tenant: %v", err)
	}

	otherUserID, err := db.SelectOne[int64](ctx, `
		INSERT INTO users (name, email, email_verified_at, password, created_at, updated_at)
		VALUES ('Member Without Agent', 'member@koiosoft.test', NOW(), 'unused-hash', NOW(), NOW())
		RETURNING id
	`)
	if err != nil {
		t.Fatalf("insert extra user: %v", err)
	}

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(tenant.ID, 10)); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
			VALUES (?, ?, 'agent', 'offline', NOW(), NOW())
		`, tenant.ID, otherUserID); err != nil {
			return err
		}
		return nil
	}); err != nil {
		t.Fatalf("insert extra tenant_user: %v", err)
	}

	if err := seeders.SeedKoiosoft(ctx); err != nil {
		t.Fatalf("re-seed failed: %v", err)
	}

	client.AssertDatabaseCount("tenant_users", 2)
	client.AssertDatabaseCount("agents", 1)
}

func TestSeedDemoIsIdempotentAndSeedsAdminAgent(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	const adminEmail = "admin@koiosoft.test"
	t.Setenv("KRM_ADMIN_EMAIL", adminEmail)
	t.Setenv("KRM_ADMIN_PASSWORD", "valid-password-123")
	t.Setenv("KRM_ADMIN_NAME", "KOIOSOFT Admin")

	if err := seeders.SeedKoiosoft(ctx); err != nil {
		t.Fatalf("koiosoft seed failed: %v", err)
	}

	if err := seeders.SeedDemo(ctx); err != nil {
		t.Fatalf("first demo seed failed: %v", err)
	}

	client.AssertDatabaseCount("tenants", 2)
	client.AssertDatabaseCount("tenant_users", 2)
	client.AssertDatabaseCount("agents", 2)

	demoTenant, err := db.SelectOne[models.Tenant](ctx, "SELECT * FROM tenants WHERE slug = ?", "demo")
	if err != nil {
		t.Fatalf("query demo tenant: %v", err)
	}
	adminUser, err := db.SelectOne[models.User](ctx, "SELECT * FROM users WHERE email = ?", adminEmail)
	if err != nil {
		t.Fatalf("query admin user: %v", err)
	}

	demoAgent, err := db.SelectOne[models.Agent](ctx, "SELECT * FROM agents WHERE tenant_id = ? AND user_id = ?", demoTenant.ID, adminUser.ID)
	if err != nil {
		t.Fatalf("query demo agent: %v", err)
	}
	if demoAgent.Kind != models.AgentKindHuman || demoAgent.UserID == nil || *demoAgent.UserID != adminUser.ID || demoAgent.DisplayName != "KOIOSOFT Admin" || !demoAgent.IsActive || demoAgent.UUID == "" {
		t.Fatalf("unexpected demo agent: %+v", demoAgent)
	}
	assertAgentsForceRLS(t, ctx)

	if err := seeders.SeedDemo(ctx); err != nil {
		t.Fatalf("second demo seed failed: %v", err)
	}

	client.AssertDatabaseCount("tenants", 2)
	client.AssertDatabaseCount("tenant_users", 2)
	client.AssertDatabaseCount("agents", 2)

	demoAgentAfter, err := db.SelectOne[models.Agent](ctx, "SELECT * FROM agents WHERE tenant_id = ? AND user_id = ?", demoTenant.ID, adminUser.ID)
	if err != nil {
		t.Fatalf("re-query demo agent: %v", err)
	}
	if demoAgentAfter.UUID != demoAgent.UUID {
		t.Fatalf("expected demo agent uuid to remain %q, got %q", demoAgent.UUID, demoAgentAfter.UUID)
	}
	assertAgentsForceRLS(t, ctx)
}

func assertAgentsForceRLS(t *testing.T, ctx context.Context) {
	t.Helper()

	rlsFlags, err := db.SelectOne[struct {
		RelRowSecurity      bool `db:"relrowsecurity"`
		RelForceRowSecurity bool `db:"relforcerowsecurity"`
	}](ctx, `
		SELECT relrowsecurity, relforcerowsecurity
		FROM pg_class
		WHERE oid = 'public.agents'::regclass
	`)
	if err != nil {
		t.Fatalf("query pg_class for agents: %v", err)
	}
	if !rlsFlags.RelRowSecurity || !rlsFlags.RelForceRowSecurity {
		t.Fatalf("expected RLS enabled and forced on agents, got %+v", rlsFlags)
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
