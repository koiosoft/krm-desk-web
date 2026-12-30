package config

import (
	"context"
	"errors"

	laravel "go.laravel.com"
	laravelconfig "go.laravel.com/config"

	"app/models"
)

// DefaultAppLocale is the fallback application locale used when APP_LOCALE is
// absent, empty, or unsupported.
const DefaultAppLocale = models.LocaleES

// Locale holds the resolved application default locale configuration.
type Locale struct {
	// Default is the normalized canonical application locale code (e.g. "es" or "en").
	Default string
}

// DefaultLocale returns a Locale configuration populated with DefaultAppLocale.
func DefaultLocale() Locale {
	return Locale{
		Default: DefaultAppLocale,
	}
}

// LoadLocale reads APP_LOCALE from env (or the process environment when env is
// nil), replacing absent, empty, or unsupported values with DefaultAppLocale ("es").
func LoadLocale(env *laravelconfig.Env) Locale {
	raw, ok := lookupEnv(env, "APP_LOCALE")
	if !ok {
		return DefaultLocale()
	}

	normalized, valid := models.NormalizeLocale(raw)
	if !valid {
		return DefaultLocale()
	}

	return Locale{
		Default: normalized,
	}
}

// RegisterLocale loads locale configuration from app.Env() and registers *Locale
// as an application service accessible via LocaleFrom(ctx).
func RegisterLocale(app *laravel.Registrar) error {
	if app == nil {
		return errors.New("config: registrar is required")
	}

	cfg := LoadLocale(app.Env())
	app.Services(&cfg)
	return nil
}

// LocaleFrom returns the registered *Locale configuration from ctx's application.
func LocaleFrom(ctx context.Context) *Locale {
	return laravel.ServicesOf[*Locale](ctx)
}
