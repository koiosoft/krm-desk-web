---
protocol: FEATURE
mode_auto: true
run_unit: true
run_integration: true
run_ui: false
run_dod: true
code_context_lines: 200
---
## Current Objective
Sprint 1A multi-tenant foundation for KRM-Desk on Laravel for Go v0.4.0: PostgreSQL Row-Level Security schema (tenants, users, tenant_users, contacts, visitors, contact_notes), idempotent KOIOSOFT seeder driven by KRM_ADMIN_EMAIL/KRM_ADMIN_PASSWORD/KRM_ADMIN_NAME, Redis-backed local auth and sessions, per-request tenant-context transaction middleware with set_config('app.current_tenant_id', ...) and set_config('app.current_user_id', ...), POST /tenant/switch with membership revalidation and structured audit log, minimal Inertia v3 + React + TypeScript + Tailwind v4 + shadcn/ui shell (Login, AppLayout with dynamic --primary/--accent/--primary-foreground CSS tokens, Dashboard with Tenant Switcher and Logout).

## Key Artifacts (to focus on)
- **Files**: database/migrations/migrations.go, database/migrations/2024_01_01_000010_create_tenants_table.go, database/migrations/2024_01_01_000020_create_tenant_users_table.go, database/migrations/2024_01_01_000030_create_contacts_table.go, database/migrations/2024_01_01_000040_create_visitors_table.go, database/migrations/2024_01_01_000050_create_contact_notes_table.go, database/migrations/2024_01_01_000060_enable_tenant_rls_policies.go, database/seeders/koiosoft_tenant_seeder.go, .env.example, models/tenant.go, models/tenant_user.go, models/contact.go, models/visitor.go, models/contact_note.go, services/tenant_context.go, services/session_index.go, services/contact_resolver.go, services/agent_cache.go, validators/logo_url.go, middleware/tenant_context_tx.go, handlers/auth/login.go, handlers/auth/logout.go, handlers/dashboard/dashboard.go, handlers/tenant_switch/tenant_switch.go, routes/web.go, bootstrap/app.go, resources/js/layouts/AppLayout.tsx, resources/js/pages/Auth/Login.tsx, resources/js/pages/Dashboard.tsx, resources/js/types/tenant.ts
- **Classes/Interfaces**: models.Tenant, models.TenantUser, models.Contact, models.Visitor, models.ContactNote, services.TenantContext, services.SessionIndex, services.ContactResolver, services.AgentCache, validators.LogoURL, middleware.TenantContextTx
- **Configuration**: KRM_ADMIN_EMAIL, KRM_ADMIN_PASSWORD, KRM_ADMIN_NAME, DB_MIGRATE_URL, DB_TEST_URL, REDIS_URL, APP_URL

## Task List

- TASK001 [ ] Create the `tenants` migration and the `models.Tenant` struct for the root workspace table. [ASSET: ./assets/TASK001_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK002 [ ] Create the `tenant_users` migration and the `models.TenantUser` struct for tenant membership rows. [ASSET: ./assets/TASK002_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK003 [ ] Create the `contacts` migration and the `models.Contact` struct for tenant-scoped contact records. [ASSET: ./assets/TASK003_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK004 [ ] Create the `visitors` migration and the `models.Visitor` struct for tenant-scoped visitor rows. [ASSET: ./assets/TASK004_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK005 [ ] Create the `contact_notes` migration and the `models.ContactNote` struct for tenant-scoped notes on contacts. [ASSET: ./assets/TASK005_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK006 [ ] Add a forward-only migration that enables and forces Row Level Security on all multi-tenant tables and creates the exact policies. [ASSET: ./assets/TASK006_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK007 [ ] Implement the idempotent KOIOSOFT tenant seeder and update `.env.example` with non-sensitive placeholders. [ASSET: ./assets/TASK007_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK008 [ ] Implement the `services.TenantContext` package that wraps DB transactions with the per-request RLS settings. [ASSET: ./assets/TASK008_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK009 [ ] Implement the `services.SessionIndex` package that tracks and revokes Redis session IDs per user. [ASSET: ./assets/TASK009_spec.md]
## SKILLS_REQUIRED: [auth-and-authorization, writing-laravel-go-apps]
- TASK010 [ ] Implement the `services.ContactResolver` package that idempotently resolves or creates contacts inside an RLS transaction. [ASSET: ./assets/TASK010_spec.md]
## SKILLS_REQUIRED: [database-and-models, validation-and-input, writing-laravel-go-apps]
- TASK011 [ ] Implement the `services.AgentCache` package with tenant-scoped agent presence cache and debounce keys. [ASSET: ./assets/TASK011_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK012 [ ] Implement the `validators.LogoURL` helper that restricts white-label logos to safe sources. [ASSET: ./assets/TASK012_spec.md]
## SKILLS_REQUIRED: [validation-and-input, writing-laravel-go-apps]
- TASK013 [ ] Implement the `middleware.TenantContextTx` middleware that opens the per-request RLS transaction and propagates its context. [ASSET: ./assets/TASK013_spec.md]
## SKILLS_REQUIRED: [auth-and-authorization, writing-laravel-go-apps]
- TASK014 [ ] Implement the `POST /login` and `POST /logout` resource handlers under `handlers/auth/`. [ASSET: ./assets/TASK014_spec.md]
## SKILLS_REQUIRED: [auth-and-authorization, validation-and-input, writing-laravel-go-apps]
- TASK015 [ ] Implement the `GET /dashboard` handler that renders Inertia `Dashboard` with shared props. [ASSET: ./assets/TASK015_spec.md]
## SKILLS_REQUIRED: [auth-and-authorization, inertia-frontend, writing-laravel-go-apps]
- TASK016 [ ] Implement the `POST /tenant/switch` handler with membership revalidation and structured audit logging. [ASSET: ./assets/TASK016_spec.md]
## SKILLS_REQUIRED: [auth-and-authorization, validation-and-input, writing-laravel-go-apps]
- TASK017 [ ] Wire routes and middleware in `routes/web.go` and `bootstrap/app.go`. [ASSET: ./assets/TASK017_spec.md]
## SKILLS_REQUIRED: [auth-and-authorization, writing-laravel-go-apps]
- TASK018 [ ] Implement `resources/js/layouts/AppLayout.tsx` with dynamic white-label CSS tokens, Tenant Switcher, and Logout. [ASSET: ./assets/TASK018_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, writing-laravel-go-apps]
- TASK019 [ ] Implement the Inertia `Login` page and shared TypeScript types for tenant/membership data. [ASSET: ./assets/TASK019_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, writing-laravel-go-apps]
- TASK020 [ ] Implement the Inertia `Dashboard` page rendering tenant branding and the Tenant Switcher trigger. [ASSET: ./assets/TASK020_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, writing-laravel-go-apps]

## End Task List

## Unit Test List

- UNIT001 [ ] Add unit tests for `validators.LogoURL` in `validators/logo_url_test.go` covering allowed and rejected inputs (empty, /storage/, https://, data:, javascript:, http://, file://, relative paths not under /storage/).
- UNIT002 [ ] Add unit tests for `services.ContactResolver` email/phone normalization in `services/contact_resolver_test.go` (mixed-case email is trimmed + lowercased; phone is trimmed; nil pointers skip normalization; lookup vs insert paths).
- UNIT003 [ ] Add unit tests for `services.AgentCache` key formatting and TTL values in `services/agent_cache_test.go` (key shape `tenant:{id}:agent:{user_id}` and debounce suffix, TTL 10m/30s).
- UNIT004 [ ] Add unit tests for `services.SessionIndex.Track` / `RevokeOne` / `RevokeAll` using a miniredis fake in `services/session_index_test.go` (Track adds to `user_sessions:<userID>`; RevokeAll removes both the index set and the underlying session keys).

## End Unit Test List

## Integration Test List

- INT001 [ ] Add RLS isolation feature tests under `tests/feature/rls_isolation_test.go` that grant `USAGE` on schema/sequences and DML on all RLS tables to `krm_app` in the test DB, then `SET LOCAL ROLE krm_app`, and prove Tenant #1 vs Tenant #2 cannot see each other's `tenant_users`, `contacts`, `visitors`, `contact_notes` rows, and that membership-only `SELECT` on `tenants` is enforced (a user with no membership sees zero tenants).
- INT002 [ ] Add a connection-pool concurrency leak test under `tests/feature/pool_concurrency_test.go` that runs N parallel goroutines for Tenant #1 and Tenant #2 under `SET LOCAL ROLE krm_app` against the same app `db` / `pgx` connection pool and asserts zero `app.current_tenant_id` leakage between goroutines (each goroutine only ever sees its own tenant's rows).
- INT003 [ ] Add auth feature tests under `tests/feature/auth_test.go` covering: valid login redirects to `/dashboard` and stores `active_tenant_id` in session; invalid credentials return field-level error via `web.Fail`/`web.Invalid`; login is rejected for a user with 0 active tenant memberships (explicitly revoking any session created by `auth.AttemptThrottled`, no `active_tenant_id = 0` session remains); password policy (12–72 bytes, bcrypt) is enforced on user creation/password change (not pre-blocking login format); CSRF is enforced on `POST /login`, `POST /logout`, and `POST /tenant/switch`; logout removes the session from `user_sessions:<userID>` and a subsequent HTTP request with that cookie redirects to `/login`.
- INT004 [ ] Add tenant switch + bulk session revocation feature tests under `tests/feature/tenant_switch_test.go` covering: `POST /tenant/switch` with valid `tenant_uuid` updates `active_tenant_id` and emits a structured audit log entry with `user_id`, `from_tenant_id`, `to_tenant_id`, `ip`, `timestamp`; switching to an inactive or non-member tenant returns 403 without modifying `active_tenant_id`; bulk revocation via `services.SessionIndex.RevokeAll` deletes all underlying session keys so subsequent requests with any of those cookies redirect to `/login`.

## End Integration Test List

## UI Test List

- UIT001 [ ] Omitted in Sprint 1A (`run_ui: false`); do not install Playwright or create `tests/e2e/sprint_1a.spec.ts`.

## End UI Test List

## Reviewer List

- TASK001:
    - ACK001 [ ] Migration `create_tenants_table` is registered in `migrations.All` and creates `tenants` with `id BIGINT PK`, `uuid UNIQUE NOT NULL`, `slug UNIQUE NOT NULL`, `is_active BOOLEAN DEFAULT TRUE`, `logo_url TEXT NULL`, and `created_at`/`updated_at` timestamps.
    - ACK002 [ ] `models.Tenant` compiles with snake_case JSON tags, `LogoURL *string`, and an explicit `db` tag binding to the `tenants` table.
- TASK002:
    - ACK003 [ ] Migration creates `tenant_users` with `role TEXT DEFAULT 'agent' CHECK (role IN ('admin','agent'))`, `availability TEXT DEFAULT 'offline' CHECK (availability IN ('online','away','offline'))`, `last_active_at TIMESTAMPTZ NULL`, and a `UNIQUE (tenant_id, user_id)` index.
    - ACK004 [ ] `models.TenantUser` compiles with nullable `LastActiveAt *time.Time`, snake_case JSON tags, and correct FK column tags.
- TASK003:
    - ACK005 [ ] Migration creates `contacts` with `uuid UNIQUE NOT NULL`, nullable `email`/`phone`/`external_id`, FK to `tenants.id`, and partial lookup indexes on `(tenant_id, email)` and `(tenant_id, phone)` for non-null values.
    - ACK006 [ ] `models.Contact` compiles with nullable `Email *string`, `Phone *string`, `ExternalID *string` pointers, and snake_case JSON tags.
- TASK004:
    - ACK007 [ ] Migration creates `visitors` with `uuid UNIQUE NOT NULL`, nullable `contact_id` FK to `contacts.id` with `ON DELETE SET NULL`, nullable `last_seen_at`, and tenant FK.
    - ACK008 [ ] `models.Visitor` compiles with `ContactID *int64`, `LastSeenAt *time.Time` nullable pointers and snake_case JSON tags.
- TASK005:
    - ACK009 [ ] Migration creates `contact_notes` with non-null FKs to `tenants.id`, `contacts.id`, `users.id` and a non-null `body TEXT`.
    - ACK010 [ ] `models.ContactNote` compiles with snake_case JSON tags matching the table columns.
- TASK006:
    - ACK011 [ ] Migration enables and forces RLS on `tenants`, `tenant_users`, `contacts`, `visitors`, and `contact_notes`.
    - ACK012 [ ] All `CREATE POLICY` statements use `NULLIF(current_setting('app.current_tenant_id', true), '')::bigint` and `NULLIF(current_setting('app.current_user_id', true), '')::bigint` with no occurrence of unguarded `''::bigint` casts.
    - ACK013 [ ] `tenants` SELECT policy uses an `EXISTS` subquery against `tenant_users` matching `app.current_user_id`; `tenant_users` SELECT policy is dual (own membership by tenant_id OR any membership by user_id).
- TASK007:
    - ACK014 [ ] Seeder runs under migration privileges (`DB_MIGRATE_URL`, never `BYPASSRLS` on `krm_app`), reads `KRM_ADMIN_EMAIL`, `KRM_ADMIN_PASSWORD`, `KRM_ADMIN_NAME` from env, and aborts without writing when `KRM_ADMIN_EMAIL` is empty or `KRM_ADMIN_PASSWORD` is empty or outside 12–72 bytes.
    - ACK015 [ ] Re-running the seeder leaves exactly one `tenants` row with `slug = 'koiosoft'`, exactly one `users` row with `email = KRM_ADMIN_EMAIL`, and exactly one `tenant_users` row with `role = 'admin'`.
    - ACK016 [ ] `.env.example` contains `KRM_ADMIN_EMAIL`, `KRM_ADMIN_PASSWORD`, and `KRM_ADMIN_NAME` keys with safe placeholders.
- TASK008:
    - ACK017 [ ] `WithTenantTx` opens a transaction, calls `set_config('app.current_tenant_id', ..., true)` and `set_config('app.current_user_id', ..., true)`, and propagates `txCtx` to `fn`.
    - ACK018 [ ] `WithUserTx` sets `app.current_user_id` only and still propagates the transaction context.
    - ACK019 [ ] No code path uses `context.Background()` inside the callback.
- TASK009:
    - ACK020 [ ] `Track` adds `sessionID` to `user_sessions:<userID>`.
    - ACK021 [ ] `RevokeAll` deletes both the `user_sessions:<userID>` index entry and every underlying Redis session key matching the framework's session prefix; subsequent HTTP requests using those cookies redirect to `/login`.
    - ACK022 [ ] Key format matches the framework's native Redis session store.
- TASK010:
    - ACK023 [ ] `ResolveOrCreate` returns the existing `contacts` row when `(tenant_id, email)` or `(tenant_id, phone)` matches, and never duplicates.
    - ACK024 [ ] Email normalization applies `strings.TrimSpace(strings.ToLower(...))`; phone normalization applies `strings.TrimSpace(...)`.
    - ACK025 [ ] Function runs only inside an active transaction with `app.current_tenant_id` set (RLS enforced).
- TASK011:
    - ACK026 [ ] Presence key uses exact format `tenant:{id}:agent:{user_id}` with 10-minute TTL.
    - ACK027 [ ] Debounce key uses exact format `tenant:{id}:agent:{user_id}:last_active_debounce` with 30-second TTL.
    - ACK028 [ ] No key is written without `tenant:{id}:` prefix.
- TASK012:
    - ACK029 [ ] `LogoURL("")` returns nil.
    - ACK030 [ ] `LogoURL("/storage/tenants/koiosoft.png")` returns nil.
    - ACK031 [ ] `LogoURL("https://cdn.example.com/logo.png")` returns nil.
    - ACK032 [ ] `LogoURL("data:image/png;base64,xxx")` returns an error.
    - ACK033 [ ] `LogoURL("javascript:alert(1)")` returns an error.
    - ACK034 [ ] `LogoURL("http://example.com/logo.png")` returns an error.
- TASK013:
    - ACK035 [ ] Middleware opens a DB transaction, sets `app.current_tenant_id` and `app.current_user_id` with `is_local = true`, and propagates `txCtx` via `r.WithContext(txCtx)` to `next`.
    - ACK036 [ ] Unauthenticated requests bypass this middleware without touching the database.
- TASK014:
    - ACK037 [ ] `POST /login` rejects users with 0 active tenant memberships without setting `active_tenant_id = 0` and surfaces a field-level error via `web.Fail`/`web.Invalid`.
    - ACK038 [ ] Password policy (12–72 bytes, `bcrypt`) is enforced on creation/password change (not pre-blocking `POST /login` format), and CSRF is enforced on `POST /login`.
    - ACK039 [ ] `POST /login` stores `active_tenant_id` in the Redis session and tracks the session ID in `user_sessions:<userID>`.
    - ACK040 [ ] `POST /logout` removes the session from `user_sessions:<userID>`, invalidates the session, and redirects to `/login`.
- TASK015:
    - ACK041 [ ] `GET /dashboard` is auth-protected and runs inside the tenant-context transaction.
    - ACK042 [ ] Shared props are emitted in `snake_case`: `auth.user`, `active_tenant`, `tenants`, `membership`, `status`.
    - ACK043 [ ] `auth.user` contains only `name` and `email`; no `password_hash`, `remember_token`, or internal `tenant_id` leaks.
- TASK016:
    - ACK044 [ ] `POST /tenant/switch` validates `tenant_uuid` as a UUID and rejects malformed values with a field-level error.
    - ACK045 [ ] Membership revalidation requires `tenants.is_active = TRUE`; unauthorized requests return 403 without modifying `active_tenant_id`.
    - ACK046 [ ] Authorized requests update the Redis session `active_tenant_id` and emit a structured log with `user_id`, `from_tenant_id`, `to_tenant_id`, `ip`, and `timestamp`.
- TASK017:
    - ACK047 [ ] `GET /login` is guest-only; `POST /login`, `POST /logout`, `POST /tenant/switch`, `GET /dashboard` are wired with the correct names and middleware.
    - ACK048 [ ] All `POST` mutations route through the native `web` middleware so CSRF is enforced.
    - ACK049 [ ] `TenantContextTx` runs on authenticated dashboard routes (and NOT on `POST /tenant/switch` or `POST /logout`).
- TASK018:
    - ACK050 [ ] AppLayout renders the active tenant name and logo (or initials) sourced from `active_tenant` props.
    - ACK051 [ ] AppLayout sets `--primary`, `--accent`, and a luminance-computed `--primary-foreground` so contrast is readable against the chosen brand color.
    - ACK052 [ ] Tenant Switcher lists all active `tenants` shared props and POSTs `{ tenant_uuid }` to `/tenant/switch` with the selected tenant's `uuid`.
    - ACK053 [ ] Logout button POSTs to `/logout` via `<Form>` from `@inertiajs/react`.
- TASK019:
    - ACK054 [ ] `resources/js/types/tenant.ts` exports `TenantSummary`, `Membership`, `AuthUser`, and `PageProps` with the exact field shapes from the spec (snake_case).
    - ACK055 [ ] `Login.tsx` submits via `<Form>` to `/login`, surfaces field-level errors, and uses shadcn/ui primitives with Tailwind v4 semantic tokens.
- TASK020:
    - ACK056 [ ] `Dashboard.tsx` wraps content in `AppLayout` and renders `auth.user.name`, `active_tenant` branding, and the current membership badges.
    - ACK057 [ ] `Dashboard.tsx` relies on the single Tenant Switcher in `AppLayout` (no duplicate uncoupled dropdown trigger).
    - ACK058 [ ] Component compiles under strict TypeScript using the shared `PageProps` type with no `any`.

## End Reviewer List
