package inboxes

import (
	"context"
	"net/http"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/urls"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/inbox"
	"app/middleware"
	"app/models"
	"app/services"
)

// StoreInput carries the validated request payload for POST /inboxes.
type StoreInput struct {
	Name     string       `json:"name"`
	Channel  string       `json:"channel"`
	Category *string      `json:"category"`
	Config   inbox.Config `json:"config"`
	IsActive *bool        `json:"is_active"`
	inbox.EmailFields
}

// Rules validates inbox name, supported channel, optional category, and
// email-channel address fields.
func (f *StoreInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.Max(255)),
		rule.Field(&f.Channel, rule.Required, rule.Func(func(_ context.Context, field validation.Field) error {
			if !models.IsSupportedInboxChannel(field.String()) {
				return field.Fail("The :attribute must be one of: " + strings.Join(models.SupportedInboxChannels(), ", ") + ".")
			}

			return nil
		})),
		rule.Field(&f.Category, rule.Max(100)),
		rule.Field(&f.FromAddress, inbox.EmailAddressRule{}),
		rule.Field(&f.ReplyToAddress, inbox.EmailAddressRule{}),
	)
}

// Store handles POST /inboxes by validating input, encrypting channel config
// and a newly generated webhook secret inside a tenant-scoped RLS transaction,
// flashing revealed_webhook_secret once, and returning a 303 redirect.
func Store(r *web.Request) *web.Response {
	if r.Method != http.MethodPost {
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

	form, err := r.Validate[StoreInput]()
	if err != nil {
		return web.Fail(err)
	}

	category := models.InboxCategoryGeneral
	if form.Category != nil {
		if trimmed := strings.TrimSpace(*form.Category); trimmed != "" {
			category = trimmed
		}
	}

	var (
		plaintext    string
		unauthorized bool
	)

	err = (services.TenantContext{}).WithTenantTx(r, activeTenantID, user.ID, func(txCtx context.Context) error {
		if _, membershipErr := loadMembership(txCtx, activeTenantID, user.ID); membershipErr != nil {
			if db.IsNotFound(membershipErr) {
				unauthorized = true
				return nil
			}
			return membershipErr
		}

		target := models.Inbox{
			TenantID: activeTenantID,
			UUID:     str.UUID7(),
			Name:     strings.TrimSpace(form.Name),
			Channel:  form.Channel,
			Category: category,
		}

		if err := inbox.ApplyEmailFields(txCtx, &target, form.EmailFields); err != nil {
			return err
		}

		secret, err := prepareCreateInbox(txCtx, &target, form.Config)
		if err != nil {
			return err
		}

		if err := model.Create(txCtx, &target); err != nil {
			return err
		}

		if form.IsActive != nil && !*form.IsActive {
			if err := model.Update(txCtx, &target, db.Values{"is_active": false}); err != nil {
				return err
			}
		}

		plaintext = secret

		return nil
	})
	if err != nil {
		return web.Fail(err)
	}
	if unauthorized {
		return invalidateAndRedirect(r, user.ID)
	}

	if err := inbox.FlashRevealedWebhookSecret(r, plaintext); err != nil {
		return web.Fail(err)
	}

	return redirectInboxesIndex(r)
}

func prepareCreateInbox(ctx context.Context, target *models.Inbox, cfg inbox.Config) (string, error) {
	if models.InboxChannelHasExternalConfig(target.Channel) {
		waCfg, err := inbox.WhatsAppConfigFromConfig(cfg)
		if err != nil {
			return "", err
		}
		return inbox.PrepareCreateWhatsApp(ctx, target, waCfg)
	}

	return inbox.PrepareCreate(ctx, target, cfg)
}

func redirectInboxesIndex(r *web.Request) *web.Response {
	if urls.Has(r, "inboxes.index") {
		return web.RedirectRoute("inboxes.index").WithStatus(http.StatusSeeOther)
	}

	return web.Redirect("/inboxes").WithStatus(http.StatusSeeOther)
}
