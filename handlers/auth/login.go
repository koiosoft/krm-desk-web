package auth

import (
	"context"
	"errors"
	"net/http"

	laravelauth "go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/rate"
	"go.laravel.com/urls"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/middleware"
	"app/models"
	"app/services"
)

const maxLoginAttemptsPerMinute = 5

// LoginInput carries credentials submitted to the login form.
type LoginInput struct {
	Email    string `json:"email" transform:"lowercase"`
	Password string `json:"password"`
	Remember bool   `json:"remember"`
}

// Rules validates email and password presence without enforcing password
// creation length bounds on login attempts.
func (f *LoginInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Email, rule.Required, rule.Email),
		rule.Field(&f.Password, rule.Required),
	)
}

// Login handles GET /login (rendering Auth/Login for guests only) and POST /login.
func Login(r *web.Request) *web.Response {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		return showLogin(r)
	case http.MethodPost:
		return storeLogin(r)
	default:
		return web.Abort(http.StatusMethodNotAllowed)
	}
}

func showLogin(r *web.Request) *web.Response {
	if laravelauth.Check(r) {
		return redirectDashboard(r)
	}

	return inertia.Render("Auth/Login", nil)
}

func storeLogin(r *web.Request) *web.Response {
	form, err := r.Validate[LoginInput]()
	if err != nil {
		return web.Fail(err)
	}

	if err := laravelauth.AttemptThrottled(r, form.Email, form.Password, form.Remember, rate.PerMinute(maxLoginAttemptsPerMinute)); err != nil {
		return web.Fail(err)
	}

	user := models.CurrentUser(r)
	if user == nil || user.ID <= 0 {
		if logoutErr := laravelauth.Logout(r); logoutErr != nil {
			return web.Fail(logoutErr)
		}

		return web.Invalid("email", "Unable to complete sign-in.")
	}

	activeTenantID, err := firstActiveTenantID(r, user.ID)
	if err != nil {
		if logoutErr := laravelauth.Logout(r); logoutErr != nil {
			return web.Fail(errors.Join(err, logoutErr))
		}

		return web.Fail(err)
	}
	if activeTenantID <= 0 {
		if logoutErr := laravelauth.Logout(r); logoutErr != nil {
			return web.Fail(logoutErr)
		}

		return web.Invalid("email", "No active workspace is available for this account.")
	}

	r.Session().Put(middleware.ActiveTenantSessionKey, activeTenantID)

	sessionID := r.Session().ID()
	if err := (services.SessionIndex{}).Track(r, user.ID, sessionID); err != nil {
		if logoutErr := laravelauth.Logout(r); logoutErr != nil {
			return web.Fail(errors.Join(err, logoutErr))
		}

		return web.Fail(err)
	}

	return laravelauth.RedirectIntended("/dashboard")
}

func firstActiveTenantID(ctx context.Context, userID int64) (int64, error) {
	var activeTenantID int64

	err := (services.TenantContext{}).WithUserTx(ctx, userID, func(txCtx context.Context) error {
		ids, queryErr := db.Select[int64](txCtx, `
			SELECT tu.tenant_id
			FROM tenant_users tu
			INNER JOIN tenants t ON t.id = tu.tenant_id
			WHERE tu.user_id = ?
			  AND t.is_active = TRUE
			ORDER BY tu.id ASC
			LIMIT 1
		`, userID)
		if queryErr != nil {
			return queryErr
		}
		if len(ids) > 0 {
			activeTenantID = ids[0]
		}

		return nil
	})
	if err != nil {
		return 0, err
	}

	return activeTenantID, nil
}

func redirectDashboard(r *web.Request) *web.Response {
	if urls.Has(r, "dashboard") {
		return web.RedirectRoute("dashboard")
	}

	return web.Redirect("/dashboard")
}
