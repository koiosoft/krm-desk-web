# Environment Configuration Contract

## 1. Credential Separation
- Environment configuration **MUST** maintain distinct connection variables:
  - `DATABASE_URL` — runtime least-privilege role (`krm_app`).
  - `DB_MIGRATE_URL` — schema migration owner role (`krm_migrator`).
  - `DB_TEST_URL` — superuser URL used solely by `make test` / `laraveltest.RefreshDatabase` to create ephemeral test databases (`krm_desk_test_N`).
- Runtime code **MUST NOT** rely on `DB_MIGRATE_URL` or `DB_TEST_URL`. RLS tests drop privileges (e.g., `SET LOCAL ROLE krm_app`).

## 2. Backing Services & Locale
- Sessions, caching, and queues default to Redis (`SESSION_DRIVER=redis`, `CACHE_STORE=redis`, `QUEUE_CONNECTION=redis`).
- Storage defaults to local disk (`FILESYSTEM_DISK=local`, `MEDIA_DISK=local`, `MAX_ATTACHMENT_BYTES=16777216`).
- Application locale default: `APP_LOCALE=es` (validated against supported locales; invalid, empty, or absent values fall back safely to `es`).

## 3. Realtime, WhatsApp & Security Keys
- Reverb variables: `BROADCAST_CONNECTION=reverb`, `REVERB_APP_ID`, `REVERB_APP_KEY`, `REVERB_APP_SECRET`, `REVERB_HOST`, `REVERB_PORT`, `REVERB_SCHEME`, and matching `VITE_REVERB_*` keys.
- WhatsApp Cloud API: `WHATSAPP_API_VERSION=v21.0`, `WHATSAPP_MEDIA_ALLOWED_HOSTS`.
- Application encryption key: `APP_KEY` (placeholder in `.env.example`).

## 4. AI Provider & Knowledge Seeders (`AI_*`)
Optional configuration consumed by `make seed SEEDER=koiosoft-ai` and `make seed SEEDER=koiosoft-knowledge`:
- `AI_PROVIDER_NAME`
- `AI_PROVIDER_BASE_URL`
- `AI_PROVIDER_API_KEY`
- `AI_PRIMARY_MODEL_SLUG`
- `AI_DECISION_MODEL_SLUG`
- `AI_EMBEDDING_MODEL_SLUG=openai/text-embedding-3-small`
- `AI_HTTP_REFERER`
- `AI_APP_TITLE`

## 5. Automation, Outbound Recovery & AI Reconciliation
Defaults in `.env.example`:
- `AUTOMATION_ABANDONED_AFTER_HOURS=24`
- `OUTBOUND_PROCESSING_TIMEOUT_MINUTES=5`
- `OUTBOUND_MAX_RECOVERY_ATTEMPTS=3`
- `AI_RECONCILE_WINDOW_MINUTES=15`
- `AI_RECONCILE_GRACE_SECONDS=120` *(coupled with `aiTurnUniqueFor = 300s`: grace must remain below the uniqueness window to avoid premature duplicate re-enqueueing)*

## 6. Secret Hygiene
- Real `.env` files containing credentials or keys **MUST** remain untracked and **MUST NOT** be committed to version control or copied into container images.
