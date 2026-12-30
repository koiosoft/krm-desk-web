## Specification: TASK009
Add page-level locale in handlers/conversations/index.go for both GET /conversations and GET /conversations/{uuid}, changing shared-only resolution to user.locale → activeTenant.DefaultLocale → APP_LOCALE within the existing WithTenantTx context.

Reuse the already loaded active tenant in handlers/conversations/index.go and preserve all existing conversation props; do not add tenant reads outside RLS or production TypeScript changes.

**`TenantProp.DefaultLocale` does not exist yet — this task must create it (verified).** `loadActiveTenants` in `handlers/conversations/index.go:385` runs **raw SQL with an explicit column list** (`SELECT t.id, t.uuid, t.name, t.slug, t.brand_primary, t.brand_accent, t.logo_url FROM tenants t ...`) into `tenantRow` (`:134`), mapped to `TenantProp` (`:32`). Add all four: (a) `t.default_locale` to the SELECT, (b) `DefaultLocale string \`db:"default_locale"\`` on `tenantRow`, (c) `DefaultLocale string \`json:"default_locale"\`` on `TenantProp`, (d) the mapping in the `prop` construction.

State that `DefaultLocale` on `TenantProp` and the extended SELECT are the SAME shape TASK008 adds in `handlers/dashboard/dashboard.go` and `handlers/inboxes/index.go` — three separate private copies of `loadActiveTenants`/`tenantRow`/`TenantProp` exist and all three must be extended identically, or the locale will differ between pages for the same user.

Without (a)-(d) the override compiles but `activeTenant.DefaultLocale` is always empty and the middle precedence tier never applies. Cover it with a test seeding `tenants.default_locale = 'en'` and `users.locale = NULL` on both `/conversations` and `/conversations/{uuid}`.

Note `GET /conversations/{uuid}` renders through the same `renderIndex` path, so one resolution covers both routes; do not add a second lookup.
