package inboxes

import (
	"context"
	"fmt"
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

// InboxProp represents a sanitized, non-deleted inbox exposed to Inertia pages
// using UUID-based public references without encrypted_config or webhook_secret.
type InboxProp struct {
	UUID             string                         `json:"uuid"`
	Name             string                         `json:"name"`
	Channel          string                         `json:"channel"`
	Category         string                         `json:"category"`
	FromAddress      *string                        `json:"from_address"`
	FromNameTemplate *string                        `json:"from_name_template"`
	ReplyToAddress   *string                        `json:"reply_to_address"`
	IsActive         bool                           `json:"is_active"`
	HasSecret        bool                           `json:"has_secret"`
	WebhookURL       string                         `json:"webhook_url"`
	WhatsAppConfig   *models.WhatsAppConfigResponse `json:"whatsapp_config,omitzero"`
	CreatedAt        time.Time                      `json:"created_at"`
	UpdatedAt        time.Time                      `json:"updated_at"`
}

// IndexFilters carries optional query string filters for GET /inboxes.
type IndexFilters struct {
	Active *bool `json:"active"`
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

type inboxRow struct {
	UUID             string    `db:"uuid"`
	Name             string    `db:"name"`
	Channel          string    `db:"channel"`
	Category         string    `db:"category"`
	EncryptedConfig  string    `db:"encrypted_config"`
	FromAddress      *string   `db:"from_address"`
	FromNameTemplate *string   `db:"from_name_template"`
	ReplyToAddress   *string   `db:"reply_to_address"`
	IsActive         bool      `db:"is_active"`
	HasSecret        bool      `db:"has_secret"`
	CreatedAt        time.Time `db:"created_at"`
	UpdatedAt        time.Time `db:"updated_at"`
}

// Index handles GET /inboxes inside a tenant-scoped RLS transaction and renders
// the Inboxes/Index Inertia page with non-deleted inboxes for the active tenant.
func Index(r *web.Request) *web.Response {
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

	filters, err := r.Query[IndexFilters]()
	if err != nil {
		return web.Fail(err)
	}

	var (
		tenants      []TenantProp
		activeTenant TenantProp
		membership   MembershipProp
		inboxes      []InboxProp
		unauthorized bool
	)

	err = (services.TenantContext{}).WithTenantTx(r, activeTenantID, user.ID, func(txCtx context.Context) error {
		var found bool
		var loadErr error
		tenants, activeTenant, found, loadErr = loadActiveTenants(txCtx, user.ID, activeTenantID)
		if loadErr != nil {
			return loadErr
		}
		if !found {
			unauthorized = true
			return nil
		}

		membership, loadErr = loadMembership(txCtx, activeTenantID, user.ID)
		if loadErr != nil {
			if db.IsNotFound(loadErr) {
				unauthorized = true
				return nil
			}
			return loadErr
		}

		inboxes, loadErr = loadInboxes(txCtx, activeTenantID, activeTenant.UUID, filters.Active)
		return loadErr
	})
	if err != nil {
		return web.Fail(err)
	}
	if unauthorized {
		return invalidateAndRedirect(r, user.ID)
	}

	appDefault := ""
	if localeCfg := appconfig.LocaleFrom(r); localeCfg != nil {
		appDefault = localeCfg.Default
	}
	tenantDefault := activeTenant.DefaultLocale

	return inertia.Render("Inboxes/Index", inertia.Props{
		"auth.user": UserProp{
			Name:  user.Name,
			Email: user.Email,
		},
		"active_tenant": activeTenant,
		"tenants":       tenants,
		"membership":    membership,
		"inboxes":       inboxes,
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

func loadInboxes(ctx context.Context, tenantID int64, tenantUUID string, activeFilter *bool) ([]InboxProp, error) {
	query := db.Table("inboxes").
		Select(
			"uuid",
			"name",
			"channel",
			"category",
			"encrypted_config",
			"from_address",
			"from_name_template",
			"reply_to_address",
			"is_active",
			"created_at",
			"updated_at",
		).
		SelectRaw("COALESCE(webhook_secret, '') <> '' AS has_secret").
		WhereEq("tenant_id", tenantID).
		WhereNull("deleted_at")

	if activeFilter != nil {
		query = query.WhereEq("is_active", *activeFilter)
	}

	rows, err := query.
		OrderByDesc("is_active").
		OrderBy("id").
		Get[inboxRow](ctx)
	if err != nil {
		return nil, err
	}

	inboxes := make([]InboxProp, 0, len(rows))
	for _, row := range rows {
		var waCfg *models.WhatsAppConfigResponse
		if models.InboxChannelHasExternalConfig(row.Channel) {
			var waErr error
			waCfg, waErr = models.Inbox{
				Channel:         row.Channel,
				EncryptedConfig: row.EncryptedConfig,
			}.SafeWhatsAppConfig(ctx)
			if waErr != nil {
				return nil, waErr
			}
		}

		webhookURL := ""
		if models.InboxChannelSupportsWebhookURL(row.Channel) {
			webhookURL = fmt.Sprintf("/webhooks/%s/%s/%s", row.Channel, tenantUUID, row.UUID)
		}

		inboxes = append(inboxes, InboxProp{
			UUID:             row.UUID,
			Name:             row.Name,
			Channel:          row.Channel,
			Category:         row.Category,
			FromAddress:      row.FromAddress,
			FromNameTemplate: row.FromNameTemplate,
			ReplyToAddress:   row.ReplyToAddress,
			IsActive:         row.IsActive,
			HasSecret:        row.HasSecret,
			WebhookURL:       webhookURL,
			WhatsAppConfig:   waCfg,
			CreatedAt:        row.CreatedAt,
			UpdatedAt:        row.UpdatedAt,
		})
	}

	return inboxes, nil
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
