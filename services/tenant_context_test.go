package services_test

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

type tenantOnlyFixture struct {
	tenantAID int64
	tenantBID int64
}

func seedTenantOnlyFixture(t *testing.T, ctx context.Context) tenantOnlyFixture {
	t.Helper()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}

	tenantAID, err := db.SelectOne[int64](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), 'Unit Tenant A', 'unit-tenant-a', '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id
	`)
	if err != nil {
		t.Fatalf("insert tenant A: %v", err)
	}

	tenantBID, err := db.SelectOne[int64](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), 'Unit Tenant B', 'unit-tenant-b', '#333333', '#444444', TRUE, NOW(), NOW())
		RETURNING id
	`)
	if err != nil {
		t.Fatalf("insert tenant B: %v", err)
	}

	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(tenantAID, 10)); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, `
			INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'Unit Contact A', NOW(), NOW())
		`, tenantAID); err != nil {
			return err
		}

		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(tenantBID, 10)); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, `
			INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'Unit Contact B', NOW(), NOW())
		`, tenantBID); err != nil {
			return err
		}

		return nil
	}); err != nil {
		t.Fatalf("seed contacts: %v", err)
	}

	for _, stmt := range []string{
		"GRANT USAGE ON SCHEMA public TO krm_app",
		"GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO krm_app",
		"GRANT SELECT, INSERT, UPDATE, DELETE ON contacts TO krm_app",
		"SELECT set_config('app.current_tenant_id', '', true)",
		"SELECT set_config('app.current_user_id', '', true)",
		"SET LOCAL ROLE krm_app",
	} {
		if _, err := db.Exec(ctx, stmt); err != nil {
			t.Fatalf("execute (%s): %v", stmt, err)
		}
	}

	return tenantOnlyFixture{
		tenantAID: tenantAID,
		tenantBID: tenantBID,
	}
}

func TestWithTenantOnlyTxRejectsNilCallbackAndPropagatesErrors(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedTenantOnlyFixture(t, ctx)

	var tc services.TenantContext

	if err := tc.WithTenantOnlyTx(ctx, fix.tenantAID, nil); err == nil {
		t.Fatal("expected WithTenantOnlyTx to reject nil callback")
	}
	if err := services.AfterCommit(ctx, nil); err == nil {
		t.Fatal("expected AfterCommit to reject nil callback")
	}

	sentinel := errors.New("callback failed")
	err := tc.WithTenantOnlyTx(ctx, fix.tenantAID, func(txCtx context.Context) error {
		if _, execErr := db.Exec(txCtx, `
			INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'Rolled Back Contact', NOW(), NOW())
		`, fix.tenantAID); execErr != nil {
			return execErr
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected sentinel error %v, got %v", sentinel, err)
	}

	tenantSetting, err := db.SelectOne[string](ctx, "SELECT COALESCE(current_setting('app.current_tenant_id', true), '')")
	if err != nil {
		t.Fatalf("read app.current_tenant_id after rollback: %v", err)
	}
	userSetting, err := db.SelectOne[string](ctx, "SELECT COALESCE(current_setting('app.current_user_id', true), '')")
	if err != nil {
		t.Fatalf("read app.current_user_id after rollback: %v", err)
	}
	if tenantSetting != "" || userSetting != "" {
		t.Fatalf("expected empty local settings after rollback, got tenant=%q user=%q", tenantSetting, userSetting)
	}

	if err := tc.WithTenantOnlyTx(ctx, fix.tenantAID, func(txCtx context.Context) error {
		contacts, queryErr := model.Query[models.Contact]().Get(txCtx)
		if queryErr != nil {
			return queryErr
		}
		if len(contacts) != 1 || contacts[0].Name != "Unit Contact A" {
			t.Fatalf("expected rolled-back insert to be absent, got %+v", contacts)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify contacts after rollback: %v", err)
	}
}

func TestWithTenantOnlyTxSetsOnlyTenantLocalSettingAndIsolatesRows(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedTenantOnlyFixture(t, ctx)

	var tc services.TenantContext

	err := tc.WithTenantOnlyTx(ctx, fix.tenantBID, func(txCtx context.Context) error {
		tenantSetting, err := db.SelectOne[string](txCtx, "SELECT COALESCE(current_setting('app.current_tenant_id', true), '')")
		if err != nil {
			return err
		}
		userSetting, err := db.SelectOne[string](txCtx, "SELECT COALESCE(current_setting('app.current_user_id', true), '')")
		if err != nil {
			return err
		}

		if tenantSetting != strconv.FormatInt(fix.tenantBID, 10) {
			t.Fatalf("app.current_tenant_id = %q, want %d", tenantSetting, fix.tenantBID)
		}
		if userSetting != "" {
			t.Fatalf("expected app.current_user_id to remain unset, got %q", userSetting)
		}

		contacts, err := model.Query[models.Contact]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(contacts) != 1 || contacts[0].TenantID != fix.tenantBID || contacts[0].Name != "Unit Contact B" {
			t.Fatalf("expected only Unit Contact B for tenant %d, got %+v", fix.tenantBID, contacts)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("WithTenantOnlyTx failed: %v", err)
	}

	// Switching to another tenant via WithTenantOnlyTx scopes to that tenant cleanly
	// while keeping app.current_user_id unset.
	err = tc.WithTenantOnlyTx(ctx, fix.tenantAID, func(txCtx context.Context) error {
		tenantSetting, queryErr := db.SelectOne[string](txCtx, "SELECT COALESCE(current_setting('app.current_tenant_id', true), '')")
		if queryErr != nil {
			return queryErr
		}
		userSetting, queryErr := db.SelectOne[string](txCtx, "SELECT COALESCE(current_setting('app.current_user_id', true), '')")
		if queryErr != nil {
			return queryErr
		}
		if tenantSetting != strconv.FormatInt(fix.tenantAID, 10) {
			t.Fatalf("app.current_tenant_id = %q, want %d", tenantSetting, fix.tenantAID)
		}
		if userSetting != "" {
			t.Fatalf("expected app.current_user_id to remain unset, got %q", userSetting)
		}

		contacts, queryErr := model.Query[models.Contact]().Get(txCtx)
		if queryErr != nil {
			return queryErr
		}
		if len(contacts) != 1 || contacts[0].TenantID != fix.tenantAID || contacts[0].Name != "Unit Contact A" {
			t.Fatalf("expected only Unit Contact A for tenant %d, got %+v", fix.tenantAID, contacts)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("second WithTenantOnlyTx failed: %v", err)
	}
}

func TestWithTenantOnlyTxExecutesAfterCommitOnceAtOutermostCommitAndSuppressesOnRollback(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedTenantOnlyFixture(t, ctx)

	var tc services.TenantContext

	// Outside a transaction, AfterCommit executes immediately.
	immediateCount := 0
	if err := services.AfterCommit(ctx, func(context.Context) error {
		immediateCount++
		return nil
	}); err != nil {
		t.Fatalf("AfterCommit outside tx failed: %v", err)
	}
	if immediateCount != 1 {
		t.Fatalf("immediate AfterCommit count = %d, want 1", immediateCount)
	}

	// Nested transactions defer all AfterCommit callbacks until the outermost commit,
	// and execute each callback exactly once.
	var timeline []string
	innerCalls := 0
	outerCalls := 0
	var innerCallbackInTx bool
	var outerCallbackInTx bool

	err := tc.WithTenantOnlyTx(ctx, fix.tenantAID, func(outerTx context.Context) error {
		if err := services.AfterCommit(outerTx, func(afterCtx context.Context) error {
			outerCalls++
			outerCallbackInTx = db.InTransaction(afterCtx)
			timeline = append(timeline, "outer-after-commit")
			return nil
		}); err != nil {
			return err
		}

		if err := tc.WithTenantOnlyTx(outerTx, fix.tenantAID, func(innerTx context.Context) error {
			if err := services.AfterCommit(innerTx, func(afterCtx context.Context) error {
				innerCalls++
				innerCallbackInTx = db.InTransaction(afterCtx)
				timeline = append(timeline, "inner-after-commit")
				return nil
			}); err != nil {
				return err
			}

			timeline = append(timeline, "inner-body")
			return nil
		}); err != nil {
			return err
		}

		// Inner savepoint released, but outermost transaction has not committed yet.
		if innerCalls != 0 || outerCalls != 0 {
			t.Fatalf("expected no AfterCommit callbacks before outermost commit, got inner=%d outer=%d", innerCalls, outerCalls)
		}

		timeline = append(timeline, "outer-body-after-inner")
		return nil
	})
	if err != nil {
		t.Fatalf("nested WithTenantOnlyTx failed: %v", err)
	}
	if innerCalls != 1 || outerCalls != 1 {
		t.Fatalf("expected inner=1 outer=1 AfterCommit calls, got inner=%d outer=%d", innerCalls, outerCalls)
	}
	if innerCallbackInTx || outerCallbackInTx {
		t.Fatalf("expected AfterCommit callbacks to run outside transaction, got innerInTx=%v outerInTx=%v", innerCallbackInTx, outerCallbackInTx)
	}
	wantTimeline := []string{"inner-body", "outer-body-after-inner", "outer-after-commit", "inner-after-commit"}
	if len(timeline) != len(wantTimeline) {
		t.Fatalf("timeline = %v, want %v", timeline, wantTimeline)
	}
	for i := range wantTimeline {
		if timeline[i] != wantTimeline[i] {
			t.Fatalf("timeline[%d] = %q, want %q (full=%v)", i, timeline[i], wantTimeline[i], timeline)
		}
	}

	// Inner savepoint rollback suppresses only the rolled-back inner AfterCommit callback
	// when the outer transaction catches the error and commits.
	rolledInnerCalls := 0
	committedOuterCalls := 0
	innerErr := errors.New("inner savepoint failure")
	err = tc.WithTenantOnlyTx(ctx, fix.tenantAID, func(outerTx context.Context) error {
		if err := services.AfterCommit(outerTx, func(context.Context) error {
			committedOuterCalls++
			return nil
		}); err != nil {
			return err
		}

		_ = tc.WithTenantOnlyTx(outerTx, fix.tenantAID, func(innerTx context.Context) error {
			if err := services.AfterCommit(innerTx, func(context.Context) error {
				rolledInnerCalls++
				return nil
			}); err != nil {
				return err
			}
			return innerErr
		})

		return nil
	})
	if err != nil {
		t.Fatalf("outer commit after inner rollback failed: %v", err)
	}
	if rolledInnerCalls != 0 {
		t.Fatalf("expected rolled-back inner AfterCommit to be suppressed, got %d", rolledInnerCalls)
	}
	if committedOuterCalls != 1 {
		t.Fatalf("expected committed outer AfterCommit to run once, got %d", committedOuterCalls)
	}

	// Outer rollback suppresses all AfterCommit callbacks, including those registered
	// inside a succeeded inner savepoint.
	suppressedInner := 0
	suppressedOuter := 0
	outerErr := errors.New("outer rollback")
	err = tc.WithTenantOnlyTx(ctx, fix.tenantAID, func(outerTx context.Context) error {
		if err := services.AfterCommit(outerTx, func(context.Context) error {
			suppressedOuter++
			return nil
		}); err != nil {
			return err
		}

		if err := tc.WithTenantOnlyTx(outerTx, fix.tenantAID, func(innerTx context.Context) error {
			return services.AfterCommit(innerTx, func(context.Context) error {
				suppressedInner++
				return nil
			})
		}); err != nil {
			return err
		}

		return outerErr
	})
	if !errors.Is(err, outerErr) {
		t.Fatalf("expected outer error %v, got %v", outerErr, err)
	}
	if suppressedInner != 0 || suppressedOuter != 0 {
		t.Fatalf("expected all AfterCommit callbacks suppressed on outer rollback, got inner=%d outer=%d", suppressedInner, suppressedOuter)
	}
}
