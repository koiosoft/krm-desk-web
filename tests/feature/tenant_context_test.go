package feature_test

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
	"app/services"
	"app/tests"
)

type tenantFixture struct {
	tenantAID int64
	tenantBID int64
	userAID   int64
	userBID   int64
}

func seedTenantContextFixture(t *testing.T, ctx context.Context) tenantFixture {
	t.Helper()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}

	tenantAID, err := db.SelectOne[int64](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), 'Tenant A', 'tenant-a', '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id
	`)
	if err != nil {
		t.Fatalf("insert tenant A: %v", err)
	}

	tenantBID, err := db.SelectOne[int64](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), 'Tenant B', 'tenant-b', '#333333', '#444444', TRUE, NOW(), NOW())
		RETURNING id
	`)
	if err != nil {
		t.Fatalf("insert tenant B: %v", err)
	}

	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	userAID, err := db.SelectOne[int64](ctx, `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES ('User A', 'user-a@example.test', 'hash', NOW(), NOW())
		RETURNING id
	`)
	if err != nil {
		t.Fatalf("insert user A: %v", err)
	}

	userBID, err := db.SelectOne[int64](ctx, `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES ('User B', 'user-b@example.test', 'hash', NOW(), NOW())
		RETURNING id
	`)
	if err != nil {
		t.Fatalf("insert user B: %v", err)
	}

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(tenantAID, 10)); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
			VALUES (?, ?, 'admin', 'online', NOW(), NOW())
		`, tenantAID, userAID); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, `
			INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'Contact A', NOW(), NOW())
		`, tenantAID); err != nil {
			return err
		}

		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(tenantBID, 10)); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
			VALUES (?, ?, 'agent', 'offline', NOW(), NOW())
		`, tenantBID, userBID); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, `
			INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'Contact B', NOW(), NOW())
		`, tenantBID); err != nil {
			return err
		}

		return nil
	}); err != nil {
		t.Fatalf("seed memberships and contacts: %v", err)
	}

	// Grant table DML to krm_app inside the rolled-back test transaction because
	// RefreshDatabase initializes the ephemeral test database without docker/postgres/init.sql.
	if _, err := db.Exec(ctx, "GRANT SELECT, INSERT, UPDATE, DELETE ON tenants, tenant_users, contacts TO krm_app"); err != nil {
		t.Fatalf("grant table privileges to krm_app: %v", err)
	}
	// Reset tenant setting in the outer test transaction before switching to krm_app.
	if _, err := db.Exec(ctx, "SELECT set_config('app.current_tenant_id', '', true)"); err != nil {
		t.Fatalf("reset tenant setting: %v", err)
	}
	if _, err := db.Exec(ctx, "SET LOCAL ROLE krm_app"); err != nil {
		t.Fatalf("set local role krm_app: %v", err)
	}

	return tenantFixture{
		tenantAID: tenantAID,
		tenantBID: tenantBID,
		userAID:   userAID,
		userBID:   userBID,
	}
}

func TestTenantContextWithUserTxScopesMembershipsWithoutTenant(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedTenantContextFixture(t, ctx)

	var tc services.TenantContext
	err := tc.WithUserTx(ctx, fix.userAID, func(txCtx context.Context) error {
		tenants, err := model.Query[models.Tenant]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(tenants) != 1 || tenants[0].ID != fix.tenantAID {
			t.Fatalf("expected only tenant A (%d), got %+v", fix.tenantAID, tenants)
		}

		memberships, err := model.Query[models.TenantUser]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(memberships) != 1 || memberships[0].UserID != fix.userAID {
			t.Fatalf("expected only user A membership, got %+v", memberships)
		}

		contacts, err := model.Query[models.Contact]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(contacts) != 0 {
			t.Fatalf("expected 0 contacts when no tenant is selected, got %+v", contacts)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("WithUserTx failed: %v", err)
	}
}

func TestTenantContextWithTenantTxIsolatesTenantRows(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedTenantContextFixture(t, ctx)

	var tc services.TenantContext
	err := tc.WithTenantTx(ctx, fix.tenantBID, fix.userBID, func(txCtx context.Context) error {
		contacts, err := model.Query[models.Contact]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(contacts) != 1 || contacts[0].TenantID != fix.tenantBID || contacts[0].Name != "Contact B" {
			t.Fatalf("expected only Contact B for tenant %d, got %+v", fix.tenantBID, contacts)
		}

		tenants, err := model.Query[models.Tenant]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(tenants) != 1 || tenants[0].ID != fix.tenantBID {
			t.Fatalf("expected only tenant B (%d), got %+v", fix.tenantBID, tenants)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("WithTenantTx failed: %v", err)
	}
}

func TestTenantContextRollbackClearsLocalSettingsAndGuardsNilCallback(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedTenantContextFixture(t, ctx)

	var tc services.TenantContext
	if err := tc.WithUserTx(ctx, fix.userAID, nil); err == nil {
		t.Fatal("expected error for nil WithUserTx callback")
	}
	if err := tc.WithTenantTx(ctx, fix.tenantAID, fix.userAID, nil); err == nil {
		t.Fatal("expected error for nil WithTenantTx callback")
	}

	sentinel := errors.New("abort tx")
	err := tc.WithTenantTx(ctx, fix.tenantAID, fix.userAID, func(txCtx context.Context) error {
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected sentinel error, got %v", err)
	}

	tenantSetting, err := db.SelectOne[string](ctx, "SELECT COALESCE(current_setting('app.current_tenant_id', true), '')")
	if err != nil {
		t.Fatalf("read app.current_tenant_id: %v", err)
	}
	userSetting, err := db.SelectOne[string](ctx, "SELECT COALESCE(current_setting('app.current_user_id', true), '')")
	if err != nil {
		t.Fatalf("read app.current_user_id: %v", err)
	}
	if tenantSetting != "" || userSetting != "" {
		t.Fatalf("expected local settings to roll back, got tenant=%q user=%q", tenantSetting, userSetting)
	}
}

func TestTenantContextWithTenantOnlyTxIsolatesTenantRowsWithoutUserSetting(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedTenantContextFixture(t, ctx)

	var tc services.TenantContext
	if err := tc.WithTenantOnlyTx(ctx, fix.tenantAID, nil); err == nil {
		t.Fatal("expected error for nil WithTenantOnlyTx callback")
	}

	sentinel := errors.New("abort tenant-only tx")
	err := tc.WithTenantOnlyTx(ctx, fix.tenantBID, func(txCtx context.Context) error {
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected sentinel error, got %v", err)
	}

	tenantSetting, err := db.SelectOne[string](ctx, "SELECT COALESCE(current_setting('app.current_tenant_id', true), '')")
	if err != nil {
		t.Fatalf("read app.current_tenant_id: %v", err)
	}
	if tenantSetting != "" {
		t.Fatalf("expected local tenant setting to roll back, got %q", tenantSetting)
	}

	err = tc.WithTenantOnlyTx(ctx, fix.tenantAID, func(txCtx context.Context) error {
		tenantSetting, err := db.SelectOne[string](txCtx, "SELECT COALESCE(current_setting('app.current_tenant_id', true), '')")
		if err != nil {
			return err
		}
		userSetting, err := db.SelectOne[string](txCtx, "SELECT COALESCE(current_setting('app.current_user_id', true), '')")
		if err != nil {
			return err
		}
		if tenantSetting != strconv.FormatInt(fix.tenantAID, 10) {
			t.Fatalf("expected app.current_tenant_id=%d, got %q", fix.tenantAID, tenantSetting)
		}
		if userSetting != "" {
			t.Fatalf("expected empty app.current_user_id, got %q", userSetting)
		}

		contacts, err := model.Query[models.Contact]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(contacts) != 1 || contacts[0].TenantID != fix.tenantAID || contacts[0].Name != "Contact A" {
			t.Fatalf("expected only Contact A for tenant %d, got %+v", fix.tenantAID, contacts)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("WithTenantOnlyTx failed: %v", err)
	}
}

func TestTenantContextAfterCommitRunsOnlyOnCommit(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedTenantContextFixture(t, ctx)

	if err := services.AfterCommit(ctx, nil); err == nil {
		t.Fatal("expected error for nil AfterCommit callback")
	}

	outsideRan := false
	if err := services.AfterCommit(ctx, func(context.Context) error {
		outsideRan = true
		return nil
	}); err != nil {
		t.Fatalf("AfterCommit outside tx failed: %v", err)
	}
	if !outsideRan {
		t.Fatal("expected AfterCommit outside tx to run immediately")
	}

	var tc services.TenantContext
	var events []string
	var callbackInTx bool
	err := tc.WithTenantOnlyTx(ctx, fix.tenantAID, func(txCtx context.Context) error {
		if err := services.AfterCommit(txCtx, func(commitCtx context.Context) error {
			callbackInTx = db.InTransaction(commitCtx)
			events = append(events, "after-commit")
			return nil
		}); err != nil {
			return err
		}

		events = append(events, "inside-tx")
		return nil
	})
	if err != nil {
		t.Fatalf("WithTenantOnlyTx commit failed: %v", err)
	}
	if callbackInTx {
		t.Fatal("expected AfterCommit callback context to be outside the committed transaction")
	}
	if len(events) != 2 || events[0] != "inside-tx" || events[1] != "after-commit" {
		t.Fatalf("expected [inside-tx after-commit], got %v", events)
	}

	rolledBackRan := false
	sentinel := errors.New("rollback tx")
	err = tc.WithTenantOnlyTx(ctx, fix.tenantAID, func(txCtx context.Context) error {
		if err := services.AfterCommit(txCtx, func(context.Context) error {
			rolledBackRan = true
			return nil
		}); err != nil {
			return err
		}

		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected sentinel error, got %v", err)
	}
	if rolledBackRan {
		t.Fatal("expected AfterCommit callback not to run when transaction rolls back")
	}
}
