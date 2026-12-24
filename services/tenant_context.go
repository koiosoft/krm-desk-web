package services

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"go.laravel.com/db"
)

const (
	tenantSettingKey = "app.current_tenant_id"
	userSettingKey   = "app.current_user_id"
)

// TenantContext scopes database transactions with PostgreSQL transaction-local
// settings consumed by row-level security policies.
type TenantContext struct{}

// WithUserTx runs fn inside a transaction with only app.current_user_id set
// locally, enabling membership lookups before a tenant is selected.
func (TenantContext) WithUserTx(ctx context.Context, userID int64, fn func(txCtx context.Context) error) error {
	if fn == nil {
		return errors.New("tenant context: fn is required")
	}

	return db.Transaction(ctx, func(txCtx context.Context) error {
		if err := setLocalSetting(txCtx, userSettingKey, userID); err != nil {
			return err
		}

		return fn(txCtx)
	})
}

// WithTenantTx runs fn inside a transaction with app.current_tenant_id and
// app.current_user_id set locally for tenant-scoped RLS enforcement.
func (TenantContext) WithTenantTx(ctx context.Context, tenantID, userID int64, fn func(txCtx context.Context) error) error {
	if fn == nil {
		return errors.New("tenant context: fn is required")
	}

	return db.Transaction(ctx, func(txCtx context.Context) error {
		if err := setLocalSetting(txCtx, tenantSettingKey, tenantID); err != nil {
			return err
		}
		if err := setLocalSetting(txCtx, userSettingKey, userID); err != nil {
			return err
		}

		return fn(txCtx)
	})
}

// WithTenantOnlyTx runs fn inside a transaction with only app.current_tenant_id
// set locally, supporting background jobs that operate without a user_id.
func (TenantContext) WithTenantOnlyTx(ctx context.Context, tenantID int64, fn func(txCtx context.Context) error) error {
	if fn == nil {
		return errors.New("tenant context: fn is required")
	}

	return db.Transaction(ctx, func(txCtx context.Context) error {
		if err := setLocalSetting(txCtx, tenantSettingKey, tenantID); err != nil {
			return err
		}

		return fn(txCtx)
	})
}

// AfterCommit registers fn to run after ctx's enclosing transaction commits,
// or runs fn immediately when ctx is not inside a transaction.
func AfterCommit(ctx context.Context, fn func(ctx context.Context) error) error {
	if fn == nil {
		return errors.New("tenant context: fn is required")
	}

	return db.AfterCommit(ctx, fn)
}

func setLocalSetting(ctx context.Context, key string, value int64) error {
	if _, err := db.Exec(ctx, "SELECT set_config(?, ?, true)", key, strconv.FormatInt(value, 10)); err != nil {
		return fmt.Errorf("tenant context: set %s: %w", key, err)
	}

	return nil
}
