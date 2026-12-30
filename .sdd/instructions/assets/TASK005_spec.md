## Specification: TASK005
Create config/locale.go with RegisterLocale(app *laravel.Registrar) error and LocaleFrom(ctx context.Context) *Locale, following the existing config/automation.go and config/media.go registration and context-resolution patterns instead of direct os.Getenv access.
Load APP_LOCALE through app.Env() in config/locale.go, replacing absent, empty, or unsupported configuration with es.
Add APP_LOCALE=es to .env.example as the application locale default.