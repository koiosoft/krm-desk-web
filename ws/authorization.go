package ws

import (
	"context"
	"errors"

	"go.laravel.com/db"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/models"
	"app/services"
)

// AuthorizeTenantInboxes authorizes a private subscription to
// private-tenant.{tenant_uuid}.inboxes when the signed-in user holds an active
// tenant_users membership in an active tenant.
func AuthorizeTenantInboxes(r *web.Request, user *models.User) (bool, error) {
	if r == nil || user == nil || user.ID <= 0 {
		return false, nil
	}

	return CanSubscribeTenantInboxes(r, user.ID, r.PathValue("tenant_uuid"))
}

// AuthorizeConversation authorizes a private subscription to
// private-tenant.{tenant_uuid}.conversation.{conversation_uuid} when the
// signed-in user holds an active tenant_users membership in an active tenant
// and the conversation exists inside that tenant.
func AuthorizeConversation(r *web.Request, user *models.User) (bool, error) {
	if r == nil || user == nil || user.ID <= 0 {
		return false, nil
	}

	return CanSubscribeConversation(
		r,
		user.ID,
		r.PathValue("tenant_uuid"),
		r.PathValue("conversation_uuid"),
	)
}

// CanSubscribeTenantInboxes reports whether userID holds an active tenant_users
// membership for the active tenant identified by tenantUUID. Non-agent tenant
// members are permitted to subscribe for read access.
func CanSubscribeTenantInboxes(ctx context.Context, userID int64, tenantUUID string) (bool, error) {
	if ctx == nil {
		return false, errors.New("ws: context is required")
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if userID <= 0 || !routing.UUID(tenantUUID) {
		return false, nil
	}

	_, allowed, err := resolveActiveMemberTenantID(ctx, userID, tenantUUID)
	return allowed, err
}

// CanSubscribeConversation reports whether userID holds an active tenant_users
// membership for the active tenant identified by tenantUUID and whether
// conversationUUID exists inside that tenant.
func CanSubscribeConversation(ctx context.Context, userID int64, tenantUUID, conversationUUID string) (bool, error) {
	if ctx == nil {
		return false, errors.New("ws: context is required")
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if userID <= 0 || !routing.UUID(tenantUUID) || !routing.UUID(conversationUUID) {
		return false, nil
	}

	tenantID, allowed, err := resolveActiveMemberTenantID(ctx, userID, tenantUUID)
	if err != nil || !allowed {
		return false, err
	}

	var exists bool
	err = (services.TenantContext{}).WithTenantTx(ctx, tenantID, userID, func(txCtx context.Context) error {
		_, queryErr := db.SelectOne[int64](txCtx, `
			SELECT id
			FROM conversations
			WHERE tenant_id = ?
			  AND uuid = ?
			LIMIT 1
		`, tenantID, conversationUUID)
		if queryErr != nil {
			if db.IsNotFound(queryErr) {
				return nil
			}
			return queryErr
		}
		exists = true

		return nil
	})
	if err != nil {
		return false, err
	}

	return exists, nil
}

func resolveActiveMemberTenantID(ctx context.Context, userID int64, tenantUUID string) (int64, bool, error) {
	var tenantID int64
	err := (services.TenantContext{}).WithUserTx(ctx, userID, func(txCtx context.Context) error {
		id, queryErr := db.SelectOne[int64](txCtx, `
			SELECT tu.tenant_id
			FROM tenant_users tu
			INNER JOIN tenants t ON t.id = tu.tenant_id
			WHERE tu.user_id = ?
			  AND t.uuid = ?
			  AND t.is_active = TRUE
			LIMIT 1
		`, userID, tenantUUID)
		if queryErr != nil {
			if db.IsNotFound(queryErr) {
				return nil
			}
			return queryErr
		}
		tenantID = id

		return nil
	})
	if err != nil {
		return 0, false, err
	}
	if tenantID <= 0 {
		return 0, false, nil
	}

	return tenantID, true, nil
}
