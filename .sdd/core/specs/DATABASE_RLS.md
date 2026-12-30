# Database & RLS Readiness

## 1. Purpose
Define the normative database role separation and Row-Level Security (RLS) invariants for KRM-Desk as implemented through migration `2024_01_01_000200_add_locale_preferences` (purely additive on `tenants` and `users`; **30 tables**, **19/19 tenant-scoped with `ENABLE + FORCE RLS`**, and **28 composite FKs** unchanged).

## 2. Role Separation Invariants
- **Runtime least privilege (`krm_app`):** `rolsuper = f`, `rolcreatedb = f`, `rolcreaterole = f`, `rolbypassrls = f`, `has_schema_privilege('krm_app', 'public', 'CREATE') = f`.
- **No runtime ownership:** `krm_app` **MUST NOT** own schema tables or hold DDL privileges in `public`.
- **Migration ownership (`krm_migrator`):** Schema migrations execute under `DB_MIGRATE_URL`, distinct from `krm_app`.
- **Zero `SECURITY DEFINER`:** There are **0** `SECURITY DEFINER` functions in non-system schemas.

## 3. Tenant-Scoped Tables with `ENABLE + FORCE ROW LEVEL SECURITY` (19/19)
All 19 tenant-scoped tables enforce `relrowsecurity = true AND relforcerowsecurity = true`:
- **4 explicit policies** (`SELECT`, `INSERT`, `UPDATE`, `DELETE`) — 18 tables:
  `agent_ai_configs`, `agents`, `ai_models`, `ai_profile_knowledge_collections`, `ai_profiles`, `ai_providers`, `ai_turn_logs`, `attachments`, `contact_notes`, `contacts`, `conversations`, `inboxes`, `knowledge_chunks`, `knowledge_collections`, `knowledge_items`, `messages`, `tenant_users`, `visitors`.
- **1 explicit policy** (`SELECT` only) — 1 table:
  `tenants`.

## 4. Composite Foreign Keys & `ON DELETE` Rules
- **Tenant-scoped FK invariant:** References between tenant-scoped tables use composite foreign keys `(tenant_id, <col>)` — currently **28 composite FKs** verified in `krm_desk`.
- **Nullable columns:** Use `ON DELETE SET NULL (<col>)` (PostgreSQL 15+ column-list syntax) so `tenant_id` is never nulled on parent deletion.
- **Tenant cascades:** Preserve `ON DELETE NO ACTION` on references where tenant deletion cascades or history must not be silently orphaned.
- **Single-column exception:** `webhook_endpoints_inbox_id_foreign` (`webhook_endpoints.inbox_id -> inboxes.id`) lives on the non-RLS webhook lookup table; all tenant-scoped-to-tenant-scoped references remain composite.

## 5. `pgvector` Extension Privilege Model
- `vector` (v1.0.0) is installed by superuser in `docker/postgres/init.sql` in both **`krm_desk`** and **`template1`** so ephemeral test databases (`krm_desk_test_N`) inherit it automatically.
- Migrations include a non-superuser `DO $$` guard so `krm_migrator` does not require superuser privileges when `vector` is already present.

## 6. Periodic Scheduler & RLS Pattern
- Background tasks in `commands/schedule.go` enumerate active tenants from `webhook_tenants WHERE is_active = true`, then open `WithTenantOnlyTx` per tenant and claim rows using `FOR UPDATE SKIP LOCKED` to remain RLS-safe and horizontally safe.

## 7. Verification Invariants
- Inspecting RLS-guarded tables directly with `krm_migrator` returns **zero rows**; use `DB_TEST_URL` (superuser) for ad-hoc inspection or `SET LOCAL ROLE krm_app` inside RLS tests.
