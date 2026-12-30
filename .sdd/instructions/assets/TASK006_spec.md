## Specification: TASK006
Add appconfig.RegisterLocale(app) in bootstrap/app.go beside RegisterMedia and RegisterAutomation, using the same registration error-handling pattern.
Add locale and supported_locales to share(r) in bootstrap/app.go, changing shared PageProps from having neither field to resolving user.locale → APP_LOCALE and exposing ["es", "en"]. Read application configuration through appconfig.LocaleFrom(ctx).
Keep bootstrap/app.go shared locale resolution independent of tenant reads and browser state; Login and Welcome must inherit the shared two-level resolution without page-specific changes.
Confirm the installed go.laravel.com v0.4.0 Inertia merge behavior while wiring bootstrap/app.go so page-level locale overrides shared locale rather than being overwritten.