package inboxes

import (
	"context"
	"net/http"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/inbox"
	"app/middleware"
	"app/models"
	"app/services"
)

// Toggle handles POST /inboxes/{uuid}/toggle by inverting is_active for the
// current tenant's non-deleted inbox and returning a 303 redirect.
func Toggle(r *web.Request) *web.Response {
	if r.Method != http.MethodPost {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	if resp := withTenantInbox(r, func(txCtx context.Context, target models.Inbox) error {
		return model.Update(txCtx, &target, db.Values{
			"is_active": !target.IsActive,
		})
	}); resp != nil {
		return resp
	}

	return redirectInboxesIndex(r)
}

// Destroy handles DELETE /inboxes/{uuid} by soft-deleting the inbox via
// deleted_at without physically removing inbox history.
func Destroy(r *web.Request) *web.Response {
	if r.Method != http.MethodDelete {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	if resp := withTenantInbox(r, func(txCtx context.Context, target models.Inbox) error {
		return model.Update(txCtx, &target, db.Values{
			"deleted_at": date.Now(txCtx).UTC(),
		})
	}); resp != nil {
		return resp
	}

	return redirectInboxesIndex(r)
}

// RotateSecret handles POST /inboxes/{uuid}/rotate-secret by replacing the
// encrypted webhook_secret, flashing revealed_webhook_secret once, and
// returning a 303 redirect.
func RotateSecret(r *web.Request) *web.Response {
	if r.Method != http.MethodPost {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	var plaintext string
	if resp := withTenantInbox(r, func(txCtx context.Context, target models.Inbox) error {
		secret, err := inbox.RotateWebhookSecret(txCtx, &target)
		if err != nil {
			return err
		}
		plaintext = secret

		return nil
	}); resp != nil {
		return resp
	}

	if err := inbox.FlashRevealedWebhookSecret(r, plaintext); err != nil {
		return web.Fail(err)
	}

	return redirectInboxesIndex(r)
}

func withTenantInbox(
	r *web.Request,
	fn func(txCtx context.Context, target models.Inbox) error,
) *web.Response {
	user := models.CurrentUser(r)
	if user == nil || user.ID <= 0 || !r.HasSession() {
		return web.Redirect("/login")
	}

	activeTenantID, ok := r.Session().Value[int64](middleware.ActiveTenantSessionKey)
	if !ok || activeTenantID <= 0 {
		return web.Redirect("/login")
	}

	inboxUUID := r.PathValue("uuid")
	if !routing.UUID(inboxUUID) {
		return web.Abort(http.StatusNotFound)
	}

	var (
		unauthorized bool
		notFound     bool
	)

	err := (services.TenantContext{}).WithTenantTx(r, activeTenantID, user.ID, func(txCtx context.Context) error {
		if _, membershipErr := loadMembership(txCtx, activeTenantID, user.ID); membershipErr != nil {
			if db.IsNotFound(membershipErr) {
				unauthorized = true
				return nil
			}
			return membershipErr
		}

		target, findErr := findTenantInbox(txCtx, activeTenantID, inboxUUID)
		if findErr != nil {
			if db.IsNotFound(findErr) {
				notFound = true
				return nil
			}
			return findErr
		}

		return fn(txCtx, target)
	})
	if err != nil {
		return web.Fail(err)
	}
	if unauthorized {
		return invalidateAndRedirect(r, user.ID)
	}
	if notFound {
		return web.Abort(http.StatusNotFound)
	}

	return nil
}

func findTenantInbox(ctx context.Context, tenantID int64, inboxUUID string) (models.Inbox, error) {
	return model.Query[models.Inbox]().
		WhereEq("tenant_id", tenantID).
		WhereEq("uuid", inboxUUID).
		WhereNull("deleted_at").
		First(ctx)
}
