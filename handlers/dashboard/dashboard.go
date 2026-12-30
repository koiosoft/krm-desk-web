package dashboard

import (
	"context"
	"net/http"
	"time"

	laravelauth "go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	appconfig "app/config"
	"app/middleware"
	"app/models"
	"app/services"
)

// UserProp represents the sanitized authenticated user exposed to Inertia pages.
type UserProp struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// TenantProp represents a tenant workspace exposed to Inertia pages.
type TenantProp struct {
	UUID          string  `json:"uuid"`
	Name          string  `json:"name"`
	Slug          string  `json:"slug"`
	BrandPrimary  string  `json:"brand_primary"`
	BrandAccent   string  `json:"brand_accent"`
	LogoURL       *string `json:"logo_url"`
	DefaultLocale string  `json:"default_locale"`
}

// MembershipProp represents the user's membership in the active tenant.
type MembershipProp struct {
	Role         string     `json:"role" db:"role"`
	Availability string     `json:"availability" db:"availability"`
	LastActiveAt *time.Time `json:"last_active_at" db:"last_active_at"`
}

type tenantRow struct {
	ID            int64   `db:"id"`
	UUID          string  `db:"uuid"`
	Name          string  `db:"name"`
	Slug          string  `db:"slug"`
	BrandPrimary  string  `db:"brand_primary"`
	BrandAccent   string  `db:"brand_accent"`
	LogoURL       *string `db:"logo_url"`
	DefaultLocale string  `db:"default_locale"`
}

// Show handles GET /dashboard and renders the Inertia Dashboard page with the
// authenticated user's active tenant, available tenants, and current membership.
func Show(r *web.Request) *web.Response {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	user := models.CurrentUser(r)
	if user == nil || user.ID <= 0 || !r.HasSession() {
		return web.Redirect("/login")
	}

	activeTenantID, ok := r.Session().Value[int64](middleware.ActiveTenantSessionKey)
	if !ok || activeTenantID <= 0 {
		return web.Redirect("/login")
	}

	tenants, activeTenant, found, err := loadActiveTenants(r, user.ID, activeTenantID)
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return invalidateAndRedirect(r, user.ID)
	}

	membership, err := loadMembership(r, activeTenantID, user.ID)
	if err != nil {
		if db.IsNotFound(err) {
			return invalidateAndRedirect(r, user.ID)
		}

		return web.Fail(err)
	}

	appDefault := ""
	if localeCfg := appconfig.LocaleFrom(r); localeCfg != nil {
		appDefault = localeCfg.Default
	}
	tenantDefault := activeTenant.DefaultLocale

	return inertia.Render("Dashboard", inertia.Props{
		"auth.user": UserProp{
			Name:  user.Name,
			Email: user.Email,
		},
		"active_tenant": activeTenant,
		"tenants":       tenants,
		"membership":    membership,
		"locale":        models.ResolveLocale(user.Locale, &tenantDefault, appDefault),
	})
}

func loadActiveTenants(ctx context.Context, userID, activeTenantID int64) ([]TenantProp, TenantProp, bool, error) {
	rows, err := db.Select[tenantRow](ctx, `
		SELECT t.id, t.uuid, t.name, t.slug, t.brand_primary, t.brand_accent, t.logo_url, t.default_locale
		FROM tenants t
		INNER JOIN tenant_users tu ON tu.tenant_id = t.id
		WHERE tu.user_id = ?
		  AND t.is_active = TRUE
		ORDER BY t.id ASC
	`, userID)
	if err != nil {
		return nil, TenantProp{}, false, err
	}

	tenants := make([]TenantProp, 0, len(rows))
	var activeTenant TenantProp
	found := false

	for _, row := range rows {
		prop := TenantProp{
			UUID:          row.UUID,
			Name:          row.Name,
			Slug:          row.Slug,
			BrandPrimary:  row.BrandPrimary,
			BrandAccent:   row.BrandAccent,
			LogoURL:       row.LogoURL,
			DefaultLocale: row.DefaultLocale,
		}
		tenants = append(tenants, prop)
		if row.ID == activeTenantID {
			activeTenant = prop
			found = true
		}
	}

	return tenants, activeTenant, found, nil
}

func loadMembership(ctx context.Context, tenantID, userID int64) (MembershipProp, error) {
	return db.SelectOne[MembershipProp](ctx, `
		SELECT tu.role, tu.availability, tu.last_active_at
		FROM tenant_users tu
		INNER JOIN tenants t ON t.id = tu.tenant_id
		WHERE tu.tenant_id = ?
		  AND tu.user_id = ?
		  AND t.is_active = TRUE
		LIMIT 1
	`, tenantID, userID)
}

func invalidateAndRedirect(r *web.Request, userID int64) *web.Response {
	if config.From(r).Session.Driver == "redis" && r.HasSession() {
		if sessionID := r.Session().ID(); sessionID != "" {
			if err := (services.SessionIndex{}).RevokeOne(r, userID, sessionID); err != nil {
				return web.Fail(err)
			}
		}
	}

	if err := laravelauth.Logout(r); err != nil {
		return web.Fail(err)
	}

	inertia.ClearHistory(r)

	return web.Redirect("/login")
}
