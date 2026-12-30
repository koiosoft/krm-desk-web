## Specification: TASK008
Add page-level locale to the Dashboard response in handlers/dashboard/dashboard.go, replacing reliance on shared two-level resolution with user.locale → activeTenant.DefaultLocale → APP_LOCALE inside the existing tenant transaction.

Add page-level locale to the Inboxes/Index response in handlers/inboxes/index.go using the same three-level resolution and the already loaded tenant; introduce no additional locale queries or tenant reads outside RLS.

**`TenantProp.DefaultLocale` does not exist yet — this task must create it (verified).** Both handlers have a private `loadActiveTenants` that runs **raw SQL with an explicit column list**, so it will not read `tenants.default_locale` unless the SQL is extended. In each of the two files:

- `handlers/dashboard/dashboard.go:97` — `loadActiveTenants` at `:99` selects `t.id, t.uuid, t.name, t.slug, t.brand_primary, t.brand_accent, t.logo_url` into `tenantRow` (`:42`), mapped to `TenantProp` (`:26`).
- `handlers/inboxes/index.go:164` — `loadActiveTenants` at `:166` issues the identical SELECT into `tenantRow` (`:66`), mapped to `TenantProp` (`:27`).

In each file do all four: (a) add `t.default_locale` to the SELECT column list, (b) add `DefaultLocale string \`db:"default_locale"\`` to the `tenantRow`, (c) add `DefaultLocale string \`json:"default_locale"\`` to the `TenantProp`, (d) map it when building the `prop`.

Without (a)-(d) the three-level override still compiles and still adds no queries, but `activeTenant.DefaultLocale` is always the empty string, so resolution silently falls through to `APP_LOCALE` and the middle tier never applies. A test that seeds `tenants.default_locale = 'en'` with `users.locale = NULL` must observe `locale = 'en'`; that is the guard against this silent failure.

The `tenants` table keeps its existing single SELECT policy; read `default_locale` inside the same transaction, not with an extra query.
