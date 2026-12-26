## Specification: TASK021
Add database/seeders/koiosoft_ai_seeder.go to create or update the KOIOSOFT tenant's provider, primary/decision models, profile, agent configuration, and inbox AI anchor using tenant-scoped natural keys rather than creating duplicates.
Read OPENROUTER_API_KEY and the specified model slug environment settings in database/seeders/koiosoft_ai_seeder.go instead of embedding credentials or model selection in source.
Encrypt ai_providers.encrypted_api_key with go.laravel.com/crypt in database/seeders/koiosoft_ai_seeder.go, using APP_KEY and APP_PREVIOUS_KEYS as configured by the application.
Keep the seeder in database/seeders/koiosoft_ai_seeder.go idempotent and tenant-scoped, use date.Now(ctx) for timestamps, and make no external provider HTTP calls.
Keep credentials and forbidden internal identifiers out of seeder output and errors in database/seeders/koiosoft_ai_seeder.go.


## Updated Lookup & Env Conventions
- Lookup tenant by `tenants.slug = 'koiosoft'`, AI agent `display_name = 'Sofía'` (`kind = 'ai'`), and active WhatsApp inbox (`channel = 'whatsapp'`, `deleted_at IS NULL`).
- Set `app.current_tenant_id` inside the seeder transaction to satisfy `FORCE RLS`.
- Use provider-agnostic env vars: `AI_PROVIDER_NAME`, `AI_PROVIDER_BASE_URL`, `AI_PROVIDER_API_KEY`, `AI_PRIMARY_MODEL_SLUG`, `AI_DECISION_MODEL_SLUG`, `AI_HTTP_REFERER`, `AI_APP_TITLE`.
