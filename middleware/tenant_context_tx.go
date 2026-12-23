package middleware

import (
	"context"
	"errors"
	"net/http"

	"go.laravel.com/auth"
	"go.laravel.com/web"

	"app/models"
	"app/services"
)

// ActiveTenantSessionKey is the session key holding the authenticated user's
// currently selected tenant ID.
const ActiveTenantSessionKey = "active_tenant_id"

var errResponseFault = errors.New("tenant context tx: downstream server error")

// TenantContextTx opens a per-request PostgreSQL RLS transaction via
// services.TenantContext for authenticated requests with a valid active tenant
// in the session and propagates the transaction context downstream.
type TenantContextTx struct{}

var _ web.Middleware = TenantContextTx{}

// Handle skips unauthenticated requests, redirects authenticated requests with
// a missing or non-positive active_tenant_id to /login without starting a
// transaction, and otherwise wraps downstream execution in WithTenantTx.
func (TenantContextTx) Handle(r *web.Request, next web.Next) *web.Response {
	if auth.ID(r) == "" {
		return next(r)
	}

	user := models.CurrentUser(r)
	if user == nil {
		return next(r)
	}
	if user.ID <= 0 || !r.HasSession() {
		return web.Redirect("/login")
	}

	tenantID, ok := r.Session().Value[int64](ActiveTenantSessionKey)
	if !ok || tenantID <= 0 {
		return web.Redirect("/login")
	}

	var res *web.Response
	err := services.TenantContext{}.WithTenantTx(r.Context(), tenantID, user.ID, func(txCtx context.Context) error {
		res = next(r.WithContext(txCtx))
		if res != nil && res.Status >= http.StatusInternalServerError {
			return errResponseFault
		}

		return nil
	})
	if err != nil {
		if errors.Is(err, errResponseFault) && res != nil {
			return res
		}

		return web.Fail(err)
	}

	return res
}
