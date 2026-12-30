package locale

import (
	"context"
	"net/http"

	laravelauth "go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/models"
)

// UpdateInput carries the preferred locale submitted to POST /locale.
type UpdateInput struct {
	Locale string `json:"locale"`
}

// Rules validates that locale is present and normalizes to a supported locale.
func (f *UpdateInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Locale, rule.Required, rule.Func(func(_ context.Context, field validation.Field) error {
			if _, ok := models.NormalizeLocale(field.String()); !ok {
				return field.Fail("The selected :attribute is invalid.")
			}

			return nil
		})),
	)
}

// Update handles POST /locale by validating the requested locale, persisting
// users.locale for the authenticated user without a tenant transaction, and
// returning either 200 JSON or a 303 Inertia redirect back with cleared history.
func Update(r *web.Request) *web.Response {
	if r.Method != http.MethodPost {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	user := models.CurrentUser(r)
	if user == nil || user.ID <= 0 {
		return web.Fail(laravelauth.ErrUnauthenticated)
	}

	form, err := r.Validate[UpdateInput]()
	if err != nil {
		return web.Fail(err)
	}

	locale, ok := models.NormalizeLocale(form.Locale)
	if !ok {
		return web.Invalid("locale", "The selected locale is invalid.")
	}

	affected, err := model.Query[models.User]().
		WhereEq("id", user.ID).
		Update(r, db.Values{"locale": locale})
	if err != nil {
		return web.Fail(err)
	}
	if affected == 0 {
		return web.Fail(laravelauth.ErrUnauthenticated)
	}

	updatedLocale := locale
	user.Locale = &updatedLocale

	if r.Header.Get("X-Inertia") != "" && !r.ExpectsJSON() {
		if r.HasSession() {
			inertia.ClearHistory(r)
		}

		return web.Back().WithStatus(http.StatusSeeOther)
	}

	return web.JSON(map[string]string{
		"locale": locale,
	})
}
