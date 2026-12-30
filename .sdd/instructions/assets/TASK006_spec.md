## Specification: TASK006
Add appconfig.RegisterLocale(app) in bootstrap/app.go beside RegisterMedia and RegisterAutomation, using the same registration error-handling pattern.

Add locale and supported_locales to share(r) in bootstrap/app.go, changing shared PageProps from having neither field to resolving user.locale → APP_LOCALE and exposing ["es", "en"]. Read application configuration through appconfig.LocaleFrom(ctx).

Keep bootstrap/app.go shared locale resolution independent of tenant reads and browser state; Login and Welcome must inherit the shared two-level resolution without page-specific changes.

Page-level override is already settled — do not re-investigate it. Verified against go.laravel.com v0.4.0:

- `inertia/resolve.go:136-137` merges as `all := maps.Clone(shared); maps.Copy(all, props)`. `maps.Copy` overwrites on key collision, so a page's own `locale` prop replaces the shared one.
- `inertia/inertia.go:52-55` (doc on `Middleware.Share`) and `docs/inertia.md:426,484` state it explicitly: "A page's own prop replaces a shared prop of the same name".
- Therefore the tenant-page locale (TASK008/TASK009) overrides the shared value with no `inertia.Merge`/`inertia.DeepMerge`, no second shared key, and no change to the merge order.
