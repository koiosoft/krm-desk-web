package tenant_switch

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	laravelauth "go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/urls"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/middleware"
	"app/models"
	"app/services"
)

// SwitchInput carries the target tenant UUID submitted to POST /tenant/switch.
type SwitchInput struct {
	TenantUUID string `json:"tenant_uuid"`
}

// Rules validates that tenant_uuid is present and formatted as a UUID.
func (f *SwitchInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.TenantUUID, rule.Required, rule.UUID),
	)
}

// Switch handles POST /tenant/switch by revalidating active tenant membership
// inside a user-scoped RLS transaction, updating active_tenant_id in the
// session, emitting an audit log entry, and redirecting back or to /dashboard.
func Switch(r *web.Request) *web.Response {
	if r.Method != http.MethodPost {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	user := models.CurrentUser(r)
	if user == nil || user.ID <= 0 {
		return web.Fail(laravelauth.ErrUnauthenticated)
	}
	if !r.HasSession() {
		return web.Redirect("/login")
	}

	form, err := r.Validate[SwitchInput]()
	if err != nil {
		return web.Fail(err)
	}

	var toTenantID int64
	err = (services.TenantContext{}).WithUserTx(r, user.ID, func(txCtx context.Context) error {
		id, queryErr := db.SelectOne[int64](txCtx, `
			SELECT tu.tenant_id
			FROM tenant_users tu
			INNER JOIN tenants t ON t.id = tu.tenant_id
			WHERE tu.user_id = ?
			  AND t.uuid = ?
			  AND t.is_active = TRUE
			LIMIT 1
		`, user.ID, form.TenantUUID)
		if queryErr != nil {
			return queryErr
		}
		toTenantID = id

		return nil
	})
	if err != nil {
		if db.IsNotFound(err) {
			return web.Abort(http.StatusForbidden)
		}

		return web.Fail(err)
	}
	if toTenantID <= 0 {
		return web.Abort(http.StatusForbidden)
	}

	fromTenantID, _ := r.Session().Value[int64](middleware.ActiveTenantSessionKey)
	r.Session().Put(middleware.ActiveTenantSessionKey, toTenantID)

	slog.InfoContext(r, "Tenant switched.",
		"user_id", user.ID,
		"from_tenant_id", fromTenantID,
		"to_tenant_id", toTenantID,
		"ip", r.IP(),
		"timestamp", date.Now(r).UTC(),
	)

	return redirectBackOrDashboard(r)
}

func redirectBackOrDashboard(r *web.Request) *web.Response {
	if hasPreviousLocation(r) {
		return web.Back()
	}
	if urls.Has(r, "dashboard") {
		return web.RedirectRoute("dashboard")
	}

	return web.Redirect("/dashboard")
}

func hasPreviousLocation(r *web.Request) bool {
	root := r.Root() + "/"
	if referer := r.Header.Get("Referer"); strings.HasPrefix(referer, root) || isLocalPath(referer) {
		return true
	}
	if r.HasSession() && r.Session().PreviousURL() != "" {
		return true
	}

	return false
}

func isLocalPath(path string) bool {
	return strings.HasPrefix(path, "/") &&
		!strings.HasPrefix(path, "//") &&
		!strings.HasPrefix(path, `/\`) &&
		!strings.ContainsAny(path, "\t\r\n")
}
