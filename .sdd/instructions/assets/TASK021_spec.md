## Specification: TASK021
Add database/seeders/koiosoft_ai_seeder.go to create or update the KOIOSOFT tenant's provider, primary/decision models, profile, agent configuration, and inbox AI anchor using tenant-scoped natural keys rather than creating duplicates.
Read OPENROUTER_API_KEY and the specified model slug environment settings in database/seeders/koiosoft_ai_seeder.go instead of embedding credentials or model selection in source.
Encrypt ai_providers.encrypted_api_key with go.laravel.com/crypt in database/seeders/koiosoft_ai_seeder.go, using APP_KEY and APP_PREVIOUS_KEYS as configured by the application.
Keep the seeder in database/seeders/koiosoft_ai_seeder.go idempotent and tenant-scoped, use date.Now(ctx) for timestamps, and make no external provider HTTP calls.
Keep credentials and forbidden internal identifiers out of seeder output and errors in database/seeders/koiosoft_ai_seeder.go.