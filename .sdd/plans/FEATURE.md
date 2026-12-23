---
description: Feature plan for Sprint 1A — Multi-tenant foundation with PostgreSQL Row-Level Security (RLS), Redis-backed local auth and sessions, identity/contact models, and minimal Inertia + React + shadcn/ui shell.
category: SDD
---

# Feature Plan

## 0. Summary
Sprint 1A implements the multi-tenant foundation for **KRM-Desk** on **Laravel for Go (`go.laravel.com v0.4.0`)** with strict **PostgreSQL Row-Level Security (RLS)**, Redis-backed local authentication and sessions, core identity and contact tables, and a minimal vertical slice of the frontend (**Inertia v3 + React + TypeScript + Tailwind CSS v4 + shadcn/ui**). It allows an authenticated user to sign in, view the active tenant's white-label branding and metadata on a minimal dashboard, and securely switch between authorized workspaces (*Tenant Switcher*).

## 1. Scope
- **In scope:**
  - PostgreSQL schema and forward-only migrations for `tenants`, `users` (aligned with existing starter `models.User`), `tenant_users`, `contacts`, `visitors`, and `contact_notes`.
  - Strict `ENABLE ROW LEVEL SECURITY` and `FORCE ROW LEVEL SECURITY` policies for `tenant_users`, `contacts`, `visitors`, `contact_notes`, and membership-scoped `SELECT` policy for `tenants`.
  - Idempotent seeder for **KOIOSOFT (Tenant #1)** and its base admin user driven by `KRM_ADMIN_EMAIL`, `KRM_ADMIN_PASSWORD`, and optional `KRM_ADMIN_NAME` (default `"KOIOSOFT Admin"`), documented in `.env.example` with non-sensitive placeholders.
  - Per-request database transaction middleware for authenticated routes setting `set_config('app.current_tenant_id', ..., true)` and `set_config('app.current_user_id', ..., true)` and propagating the transaction `context.Context`.
  - Local authentication using `auth.Session[models.User]{}` and Redis-backed sessions storing `active_tenant_id`, plus a Redis session index (`user_sessions:<userID>`) supporting single and bulk session revocation.
  - CSRF protection on all mutations (`POST /login`, `POST /logout`, `POST /tenant/switch`) via Laravel for Go's native `web` middleware.
  - `POST /tenant/switch` endpoint revalidating active membership in `tenant_users` by target `uuid` and emitting a structured audit log.
  - Password policy (12–72 bytes, `bcrypt`, no forced character composition), idempotent contact resolution by `(tenant_id, email)` or `(tenant_id, phone)`, tenant-scoped Redis cache keys (`tenant:{id}:agent:{user_id}` and `tenant:{id}:agent:{user_id}:last_active_debounce`), and `logo_url` validation.
  - Minimal Inertia + React + TypeScript + Tailwind CSS v4 + shadcn/ui frontend: `Login`, `AppLayout` (with dynamic `--primary` / `--accent` / luminance-computed `--primary-foreground`, tenant logo/name, *Tenant Switcher*, and Logout), and `Dashboard`.
  - Automated feature tests, RLS isolation tests using `SET LOCAL ROLE krm_app`, connection-pool concurrency leak test, and auth/security tests.

- **Out of scope (with rationale):**
  - External tenancy libraries (tenancy and RLS are implemented natively in this repository).
  - Domain modules beyond identity/contacts (`inboxes`, `conversations`, `messages`, channels, WhatsApp, OpenRouter/JEV, Meta, MercadoLibre), deferred to subsequent sprints.
  - `.sdd/inputs/FOLLOW_UP.md` (explicitly excluded for Sprint 1A; only `.sdd/inputs/REQUIREMENTS.md` and Layer 0 core specs are authoritative).
  - Social login, email verification, password reset flows, and self-service tenant registration.
  - Full CRM CRUD UI for contacts, visitors, and notes (Sprint 1A covers backend schema/RLS/resolution logic and the minimal workspace shell).

- **Assumptions and dependencies:**
  - `go.laravel.com v0.4.0` is installed with `postgres.Driver` (`pgx/v5`), `go-redis/v9`, `google/uuid`, and `golang.org/x/crypto`.
  - Local PostgreSQL and Redis run via Docker Compose with healthchecks; `krm_migrator` owns migrations (`DB_MIGRATE_URL` via `make migrate`), `krm_app` (`NOBYPASSRLS`, `NOCREATEDB`) is used at runtime, and `DB_TEST_URL` is used by `make test` for `laraveltest.RefreshDatabase`.
  - `storage/app/` remains writable and excluded from VCS secrets while preserving directory structure.
  - Existing `models/user.go` implements `auth.Authenticatable` and is registered with `auth.Session[models.User]{}` in `bootstrap/app.go`.

## 2. Data model
All tables and columns use `snake_case`. `id` (`BIGINT`) is strictly internal for foreign keys and `app.current_tenant_id`; `uuid` (and `slug` where appropriate) is the only tenant/contact identifier exposed in URLs and Inertia props.

| Entity | Fields | Relationships | Migration |
|---|---|---|---|
| `tenants` | `id` (`BIGINT` PK), `uuid` (`UUID` unique, not null), `name` (`TEXT`), `slug` (`TEXT` unique, not null), `brand_primary` (`TEXT`), `brand_accent` (`TEXT`), `logo_url` (`TEXT` nullable), `is_active` (`BOOLEAN` default `true`), `created_at`, `updated_at` | Root workspace table; referenced by `tenant_users`, `contacts`, `visitors`, `contact_notes`. RLS enabled + forced (`FOR SELECT` via `EXISTS` in `tenant_users` matching `app.current_user_id`). | `create_tenants_table` |
| `users` | `id` (`BIGINT` PK), `email` (`TEXT` unique, not null), `password` (`TEXT`, mapped to `User.Password` with `json:"-"`), `name` (`TEXT`), `email_verified_at` (`TIMESTAMPTZ` nullable), `remember_token` (`TEXT` nullable, `json:"-"`), `created_at`, `updated_at` | Global identity table; referenced by `tenant_users.user_id` and `contact_notes.author_user_id`. Matches starter `0001_01_01_000000_create_users_table.go` so `auth.Session[models.User]` and `auth.AttemptThrottled` work without ambiguity. | Existing starter migration (verified/aligned) |
| `tenant_users` | `id` (`BIGINT` PK), `tenant_id` (FK → `tenants.id`), `user_id` (FK → `users.id`), `role` (`TEXT` default `'agent'`, `CHECK (role IN ('admin', 'agent'))`), `availability` (`TEXT` default `'offline'`, `CHECK (availability IN ('online', 'away', 'offline'))`), `last_active_at` (`TIMESTAMPTZ` nullable), `created_at`, `updated_at` | Belongs to `tenants` and `users`; unique index `(tenant_id, user_id)`. RLS enabled + forced: dual `FOR SELECT` (`tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::bigint OR user_id = NULLIF(current_setting('app.current_user_id', true), '')::bigint`); writes (`INSERT`/`UPDATE`/`DELETE`) restricted to `tenant_id`. | `create_tenant_users_table` |
| `contacts` | `id` (`BIGINT` PK), `tenant_id` (FK → `tenants.id`), `uuid` (`UUID` unique, not null), `name` (`TEXT`), `email` (`TEXT` nullable), `phone` (`TEXT` nullable), `external_id` (`TEXT` nullable), `created_at`, `updated_at` | Belongs to `tenants`; unique/lookup indexes on `(tenant_id, email)` and `(tenant_id, phone)` where not null. RLS enabled + forced (strict `tenant_id`). | `create_contacts_table` |
| `visitors` | `id` (`BIGINT` PK), `tenant_id` (FK → `tenants.id`), `uuid` (`UUID` unique, not null), `contact_id` (nullable FK → `contacts.id`), `last_seen_at` (`TIMESTAMPTZ` nullable), `created_at`, `updated_at` | Belongs to `tenants`, optional `contacts`. RLS enabled + forced (strict `tenant_id`). | `create_visitors_table` |
| `contact_notes` | `id` (`BIGINT` PK), `tenant_id` (FK → `tenants.id`), `contact_id` (FK → `contacts.id`), `author_user_id` (FK → `users.id`), `body` (`TEXT`), `created_at`, `updated_at` | Belongs to `tenants`, `contacts`, and `users`. RLS enabled + forced (strict `tenant_id`). | `create_contact_notes_table` |

**RLS Policies Migration:** Forward-only migration(s) apply `ENABLE ROW LEVEL SECURITY`, `FORCE ROW LEVEL SECURITY`, and explicit `CREATE POLICY` statements using `NULLIF(current_setting('app.current_tenant_id', true), '')::bigint` and `NULLIF(current_setting('app.current_user_id', true), '')::bigint`. The `NULLIF(..., '')` guard is mandatory because after a `SET LOCAL` transaction ends on a pooled connection, PostgreSQL may return `''` rather than `NULL`, and `''::bigint` throws `22P02`.

## 3. Contracts
- **API / Web endpoints (all `POST` mutations require native CSRF verification):**
  - `GET /login` (name: `login`) — Guest-only; renders Inertia `Auth/Login`.
  - `POST /login` — Validates `email` and `password` (12–72 bytes on creation/policy checks; auth attempt throttled with `auth.AttemptThrottled` / `web.Fail(err)`), queries memberships with `app.current_user_id` in a transaction requiring `tenants.is_active = true`. If the user has 0 active tenant memberships, login is rejected without creating a session with `active_tenant_id = 0`. Otherwise stores `active_tenant_id` in Redis session, registers session ID in Redis `user_sessions:<userID>`, and redirects to `/dashboard`.
  - `POST /logout` — Authenticated; removes session ID from `user_sessions:<userID>`, invalidates session, redirects to `login`.
  - `GET /dashboard` (name: `dashboard`) — Authenticated + tenant-context tx middleware; renders Inertia `Dashboard` with shared props (`auth.user`, `active_tenant`, `tenants`, `membership`, `status`).
  - `POST /tenant/switch` (name: `tenant.switch`) — Authenticated; validates `{ tenant_uuid: string }` (UUID format), revalidates active membership in `tenant_users` with `tenants.is_active = true` inside a transaction with `app.current_user_id`, updates `active_tenant_id` in session if authorized (otherwise returns `403`/authorization error), emits structured log (`user_id`, `from_tenant_id`, `to_tenant_id`, `ip`, `timestamp`), redirects back/to dashboard.

- **Events / Service signatures (internal contracts):**
  - `services.TenantContext`:
    - `WithUserTx(ctx context.Context, userID int64, fn func(txCtx context.Context) error) error`
    - `WithTenantTx(ctx context.Context, tenantID, userID int64, fn func(txCtx context.Context) error) error`
  - `services.SessionIndex`:
    - `Track(ctx context.Context, userID int64, sessionID string) error`
    - `RevokeOne(ctx context.Context, userID int64, sessionID string) error`
    - `RevokeAll(ctx context.Context, userID int64) error` (must use the exact Redis session key prefix/format of `go.laravel.com v0.4.0`'s Redis session store so the actual session entries are deleted, not only `user_sessions:<userID>`).
  - `services.ContactResolver`:
    - `ResolveOrCreate(ctx context.Context, tenantID int64, input ContactInput) (models.Contact, error)` (idempotent by `(tenant_id, email)` or `(tenant_id, phone)` under active RLS transaction; normalizes email with `strings.TrimSpace(strings.ToLower(email))` before lookup and insert).
  - `services.AgentCache`:
    - Key `tenant:{id}:agent:{user_id}` (TTL 10m)
    - Debounce key `tenant:{id}:agent:{user_id}:last_active_debounce` (TTL 30s)
  - `validators.LogoURL(raw string) error`: allows only `/storage/...` relative paths or valid `https://` URLs; rejects `data:` and `javascript:`.

- **Inertia shared props (`snake_case`):**
  - `active_tenant`: `{ uuid, name, slug, brand_primary, brand_accent, logo_url }`
  - `tenants`: `Array<{ uuid, name, slug, brand_primary, brand_accent, logo_url }>`
  - `membership`: `{ role, availability, last_active_at }`
  - `auth.user`: `{ name, email }` (never exposing `password_hash`, `remember_token`, or internal `tenant_id` in URLs)

- **Errors:**
  - Validation failures return `web.Fail(err)` or `web.Invalid(field, message)` so Inertia displays field-level errors without leaking SQL/internal details.
  - Unauthorized tenant switch returns `403 Forbidden` (or redirect/authorization error) without modifying `active_tenant_id`.
  - Unauthenticated requests to protected routes redirect to `login`.

## 4. Solution architecture
```mermaid
flowchart LR
  U[Browser / Inertia React] -->|POST /login + CSRF| A[Auth Handler]
  A -->|Verify bcrypt| DB[(PostgreSQL)]
  A -->|Track session| R[(Redis Session + user_sessions:id)]
  U -->|GET /dashboard| M[Auth + TenantCtx Middleware]
  M -->|BEGIN + set_config app.current_user_id / tenant_id| DB
  M -->|Propagate tx context| H[Dashboard Handler]
  H -->|Shared props snake_case| U
  U -->|POST /tenant/switch uuid + CSRF| S[Tenant Switch Handler]
  S -->|Revalidate membership tx| DB
  S -->|Update active_tenant_id| R
  S -->|Structured audit log| L[Logger]
```

- **Decisions:**
  - **Per-request transaction scoping:** Authenticated routes run inside a middleware that opens a PostgreSQL transaction, calls `set_config('app.current_tenant_id', ..., true)` and `set_config('app.current_user_id', ..., true)`, and passes `r.WithContext(txCtx)` (verified in `go.laravel.com@v0.4.0/web/request.go:173`) to `next(...)` so all downstream handlers and `model.Query` calls execute inside the active transaction. The `is_local = true` flag plus `NULLIF(..., '')` in RLS policies guarantees zero leakage and no `22P02` errors across pooled connections.
  - **No ambient `context.Background()`:** Every model/query call inside handlers and services receives the request/tx `context.Context`.
  - **UUID externalization:** Routes, Inertia props, and `POST /tenant/switch` use `uuid` (or `slug` where readable); internal `BIGINT` IDs stay server-side for foreign keys and `app.current_tenant_id`.
  - **Redis-backed sessions & revocation:** Use native Redis session storage for `active_tenant_id` and maintain a lightweight `user_sessions:<userID>` set in Redis for bulk revocation on password change or account deactivation.
  - **White-label semantic tokens:** `AppLayout` injects `--primary`, `--accent`, and luminance-computed `--primary-foreground` from `active_tenant` props so all `shadcn/ui` primitives stay theme-agnostic.
  - **Admin seeder credentials:** Read `KRM_ADMIN_EMAIL`, `KRM_ADMIN_PASSWORD`, and optional `KRM_ADMIN_NAME` (default `"KOIOSOFT Admin"`) from environment variables; upsert idempotently on `tenants.slug = 'koiosoft'` and `users.email`.

- **Code patterns to follow:**
  - Resource-oriented handlers under `handlers/` (`handlers/auth/`, `handlers/dashboard/`, `handlers/tenant_switch/`).
  - Models under `models/` (`tenant.go`, `tenant_user.go`, `contact.go`, `visitor.go`, `contact_note.go`) embedding `model.Model`, using `snake_case` `json` tags and pointers for nullable columns.
  - Policies as `auth.Ability[models.User]` functions alongside their models where applicable.
  - Forward-only migrations registered in `database/migrations/migrations.go` (`migrations.All`).
  - Frontend pages in `resources/js/pages/Auth/Login.tsx` and `resources/js/pages/Dashboard.tsx`, layout in `resources/js/layouts/AppLayout.tsx`, using `@/*` aliases, `<Form>`/`<Link>` from `@inertiajs/react`, strict TypeScript without `any`, and Tailwind CSS v4 semantic variables.

## 5. Code example
```go
// Illustrative per-request RLS transaction setup in services/tenant_context.go
func WithTenantTx(ctx context.Context, tenantID, userID int64, fn func(txCtx context.Context) error) error {
	return db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', $1, true)", strconv.FormatInt(tenantID, 10)); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_user_id', $1, true)", strconv.FormatInt(userID, 10)); err != nil {
			return err
		}
		return fn(txCtx)
	})
}
```
*(Exact `db.Transaction` / `db.Exec` signatures to be verified against the installed `go.laravel.com v0.4.0` `docs/database.md` during implementation.)*

## 6. Impact on existing specs
| Spec | Impact | Action |
|---|---|---|
| `.sdd/core/SPEC.md` | Sprint 1A introduces the first domain tables (`tenants`, `users`, `tenant_users`, `contacts`, `visitors`, `contact_notes`) deferred from Layer 0. | Keep Layer 0 invariant; add Sprint 1A spec after implementation if needed. |
| `.sdd/core/specs/DATABASE_RLS.md` | Adds concrete table-level RLS policies and test helper granting `USAGE`/DML to `krm_app` before `SET LOCAL ROLE krm_app`. | Compliant; no breaking change required. |
| `.sdd/core/specs/ENVIRONMENT.md` | Adds `KRM_ADMIN_EMAIL`, `KRM_ADMIN_PASSWORD`, and optional `KRM_ADMIN_NAME` placeholders in `.env.example`. | Update `.env.example` during implementation. |
| `.sdd/core/specs/FRONTEND_UI.md` | Realizes semantic token mapping (`--primary`, `--accent`, computed `--primary-foreground`) in `AppLayout`. | Compliant; no breaking change required. |
| `.sdd/core/specs/INFRA_DOCKER.md` | Uses existing `make migrate` (`DB_MIGRATE_URL`) and `make test` (`DB_TEST_URL`) entrypoints. | Compliant; no breaking change required. |
| `.sdd/core/CONVENTIONS.md` | Enforces `snake_case` Inertia props, `camelCase` local TS, `PascalCase` components, strict TS, and lean resource handlers. | Compliant; no breaking change required. |

## 7. Acceptance criteria
- [ ] Forward-only migrations create `tenants`, `tenant_users` (with `CHECK (role IN ('admin', 'agent'))` default `'agent'` and `CHECK (availability IN ('online', 'away', 'offline'))` default `'offline'`), `contacts`, `visitors`, and `contact_notes` with `ENABLE` + `FORCE ROW LEVEL SECURITY` and exact policies from Section 2.
- [ ] Idempotent seeder upserts KOIOSOFT (`slug = 'koiosoft'`) and its admin user from `KRM_ADMIN_EMAIL`, `KRM_ADMIN_PASSWORD`, and optional `KRM_ADMIN_NAME` (default `"KOIOSOFT Admin"`), with safe placeholders in `.env.example`.
- [ ] RLS test helper grants `USAGE` on schema/sequences and DML on tables to `krm_app` in the `RefreshDatabase` test DB before executing `SET LOCAL ROLE krm_app`.
- [ ] Feature tests prove Tenant #1 vs Tenant #2 isolation under `SET LOCAL ROLE krm_app` across `tenant_users`, `contacts`, `visitors`, `contact_notes`, and membership-only `SELECT` on `tenants`.
- [ ] Concurrent pool leak test runs parallel goroutines for Tenant #1 and Tenant #2 under `SET LOCAL ROLE krm_app` against the same connection pool with zero `app.current_tenant_id` leakage.
- [ ] Tests cover valid/invalid login (including rejecting users with 0 active tenant memberships and inactive tenants), password policy (12–72 bytes, `bcrypt`), CSRF enforcement on `/login`, `/logout`, and `/tenant/switch`, bulk session revocation via `user_sessions:<userID>` (asserting a subsequent HTTP request with the revoked session cookie is rejected and redirects to `/login`), Tenant Switcher membership revalidation (including revoked/inactive access), structured audit logging, email normalization in `ContactResolver`, and `logo_url` validation (rejecting `data:` and `javascript:`).
- [ ] Minimal E2E flow works in browser: Login with KOIOSOFT admin → `Dashboard` renders tenant branding with readable contrast → *Tenant Switcher* updates active context and CSS tokens → Logout clears Redis session.
- [ ] Quality gate passes: `go vet ./...`, `make test`, `npm run types:check`, `npm run check`, and `npm run build`.

## 8. Implementation notes
1. **Migrations & Seeder:** Add migrations for `tenants`, `tenant_users`, `contacts`, `visitors`, `contact_notes`, and RLS policies; register them in `database/migrations/migrations.go`; implement idempotent KOIOSOFT seeder and update `.env.example`.
2. **Backend Core:** Add models under `models/`, `services/tenant_context.go`, `services/session_index.go`, `services/contact_resolver.go`, `services/agent_cache.go`, and `logo_url` validator.
3. **Middleware & Handlers:** Register tenant-context transaction middleware, auth handlers (`login`, `logout`), `dashboard` handler, and `tenant_switch` handler in `routes/web.go` and `bootstrap/app.go`.
4. **Frontend Shell:** Build `AppLayout`, `Login`, and `Dashboard` with `shadcn/ui` primitives, dynamic semantic CSS variables with luminance contrast calculation, and strict TypeScript types.
5. **Verification:** Add RLS helper, isolation/concurrency tests, and auth/security feature tests; run the full quality gate (`go vet ./...`, `make test`, `npm run types:check`, `npm run check`, `npm run build`).
