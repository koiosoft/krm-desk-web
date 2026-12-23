---
description: Feature plan — ejecutar las acciones de .sdd/inputs/FOLLOW_UP.md (correcciones técnicas, higiene de dependencias y DX post-Bootstrap/Sprint 1A) antes del Sprint 1B.
category: SDD
---

# Feature Plan

## 0. Summary

This plan covers the five consolidated follow-up actions from `.sdd/inputs/FOLLOW_UP.md`
that close technical debt left after the `BOOTSTRAP` and `Sprint 1A` cycles, without
introducing business functionality. It makes white-label branding reach Radix portals by
syncing tenant tokens onto `:root`, consolidates the duplicated TypeScript type surface,
cleans `go.mod` dependency hygiene, hardens the `Makefile` (healthcheck wait + `seed`
target), and explicitly proves sequence `USAGE` for the least-privilege `krm_app` role
under RLS. The outcome is a clean, green repository ready for Sprint 1B.

## 1. Scope

### In scope

1. **2.1 White-label tokens in portals** — reactively sync `--primary`, `--primary-foreground`,
   `--accent` onto `document.documentElement.style` from `AppLayout.tsx` when `active_tenant`
   changes, with cleanup on unmount. Inline `style={brandStyle}` on the layout root is **kept**
   (prevents SSR/hydration color flash); the `:root` sync is additive.
2. **2.2 TypeScript type consolidation** — `resources/js/types/tenant.ts` becomes the single
   source of truth (`AuthUser`, `TenantSummary`, `Membership`, `PageProps`);
   `resources/js/types/index.ts` becomes a pure re-export barrel. Drop `TenantMembership` and
   `AppPageProps`; remove the dead `tenant.is_active !== false` check from `TenantSwitcher.tsx`
   (do **not** re-add `is_active` to `TenantSummary`); reconcile `auth` to
   `auth?: { user?: AuthUser | null }`.
3. **2.3 `go.mod` hygiene (verification)** — `github.com/alicebob/miniredis/v2 v2.33.0` is **already** in the direct
   `require` block (confirmed in the current tree; `services/session_index_test.go` imports it directly), so
   `go mod tidy` is expected to yield **no diff**. Confirm the placement holds and keep `go.sum` clean.
4. **2.4 `Makefile` DX** — `infra-up` uses `docker compose up -d --wait`; add a `seed` target
   (declared in `.PHONY`) that loads `.env`, fails fast on empty `DB_MIGRATE_URL`, and runs
   `DATABASE_URL="$$DB_MIGRATE_URL" go run . db:seed $$SEEDER` with `SEEDER ?= koiosoft`.
5. **2.5 RLS sequence `USAGE` verification** — ensure `tests/feature/rls_isolation_test.go`
   contains an `INSERT` without an explicit `id` performed under `SET LOCAL ROLE krm_app`,
   exercising `USAGE` on the backing sequence.

### Out of scope (with rationale)

- **New business tables, migrations, or Sprint 1B endpoints** — explicitly excluded by
  FOLLOW_UP §4.
- **Modifying closed historical logs** under
  `.sdd/logs/development-cycles/BOOTSTRAP-2026-12-22-125333/` — explicitly excluded, they are
  historical records.
- **Introducing `is_active` back into `TenantSummary`** — the backend only emits active tenants
  (decided in ACK054); the frontend check is dead code to be removed, not the type widened.
- **Changing the seeders themselves** — the `koiosoft` seeder is already idempotent and
  correct; only the task-runner entrypoint is added.
- **New UI components or prototypes** — none apply; a UI prototype/AST extraction is not
  needed for these changes.

### Assumptions and dependencies

- `go.laravel.com v0.4.0` exposes a `db:seed` console command taking an optional `SEEDER`
  positional argument (verified in `seed.go`: `Arguments() → {Name: "SEEDER"}`). `go run .`
  is the accepted CLI entrypoint (`AGENTS.md`: `go run . <command>` when the `laravel` CLI is
  absent).
- `database/seeders/seeders.go` registers `koiosoft` as a named seeder (`Name: "koiosoft"`),
  so `db:seed koiosoft` resolves.
- The `koiosoft` seeder requires the migrator role (`DB_MIGRATE_URL`) because it does
  `ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY` (a table-owner operation) before upserting;
  `make seed` therefore reuses `DB_MIGRATE_URL`, consistent with `make migrate`.
- `compose.yaml` declares `healthcheck` for both `postgres` and `redis`, so `--wait` has
  something to wait on.
- The test database used by `tests.New` (via `laraveltest.RefreshDatabase`) is created from
  migrations only, so the RLS suite grants schema/sequence/DML privileges to `krm_app` itself
  (already present in `seedRLSIsolationFixture`) before `SET LOCAL ROLE krm_app`.

## 2. Data model

No schema changes. This feature is corrective. Existing entities touched only by read-only
consumption of types/props:

| Entity | Fields | Relationships | Migration |
|---|---|---|---|
| `tenants` | unchanged (`id`, `uuid`, `name`, `slug`, `brand_primary`, `brand_accent`, `logo_url`, `is_active`, timestamps) | root of tenant-scoped tables | none — no change |
| `tenant_users` | unchanged (`tenant_id`, `user_id`, `role`, `availability`, `last_active_at`) | belongs to `tenants`, `users` | none — no change |
| (postgres sequences) | implicit `BIGSERIAL`-equivalent backing identity sequences for `tenants`, `tenant_users`, `contacts`, `visitors`, `contact_notes` | owned by each table's `id` column | none — only *verified* under `krm_app` |

> No migration is added. Sequence `USAGE` for `krm_app` is already granted by
> `docker/postgres/init.sql` (`GRANT USAGE ON ALL SEQUENCES …` + `ALTER DEFAULT PRIVILEGES`
> for `FOR ROLE krm_migrator` and the role-less fallback); item 2.5 proves it at test time.

## 3. Contracts

### Files & signatures affected

- **`resources/js/types/tenant.ts`** (source of truth)
  - `AuthUser { name: string; email: string }`
  - `TenantSummary { uuid; name; slug; brand_primary; brand_accent; logo_url: string | null }`
    — **no `is_active`**.
  - `Membership { role: string; availability: string; last_active_at: string | null }`
  - `PageProps { name?: string; auth?: { user?: AuthUser | null } | null; active_tenant?: TenantSummary | null; tenants?: TenantSummary[]; membership?: Membership | null; status?: string | null; [key: string]: unknown }`
- **`resources/js/types/index.ts`** (barrel)
  - `export type { AuthUser, TenantSummary, Membership, PageProps } from './tenant';`
  - Delete `TenantMembership` and `AppPageProps` (and the duplicated interfaces).
- **`resources/js/layouts/AppLayout.tsx`**
  - Import `PageProps` (and `Membership` only if needed) from `@/types`.
  - Keep `brandStyle = buildBrandCssVariables(activeTenant)` and `style={brandStyle}` on the
    layout root `<div>`.
  - Add `useEffect(() => { … }, [activeTenant])` writing the three tokens to
    `document.documentElement.style`, returning a cleanup that `removeProperty`s all three.
- **`resources/js/components/TenantSwitcher.tsx`**
  - Remove the dead `tenant.is_active !== false` filter (`tenants.filter(...)` → use `tenants`
    directly).
  - Keep `TenantSummary` import from `@/types` (barrel still exports it).
- **`resources/js/lib/brand.ts`** — unchanged public API; `buildBrandCssVariables` returns
  exactly `--primary`, `--primary-foreground`, `--accent`, which is what the effect writes.
- **`go.mod` / `go.sum`** — no change expected: `github.com/alicebob/miniredis/v2 v2.33.0` is already in the
  direct `require (...)` block and absent from `// indirect`. `go mod tidy` must be a no-op.
- **`Makefile`**
  - `infra-up: docker compose up -d --wait`
  - `SEEDER ?= koiosoft`
  - New `seed` target, declared in `.PHONY` (alongside the existing targets), loading `.env`,
    fail-fast on empty `DB_MIGRATE_URL`, then
    `DATABASE_URL="$$DB_MIGRATE_URL" go run . db:seed $$SEEDER`.
- **`tests/feature/rls_isolation_test.go`** — a test (or assertion block) performing an
  `INSERT` without `id` under `SET LOCAL ROLE krm_app` and asserting the generated `id` is
  non-zero / the insert succeeds, proving sequence `USAGE`.

### Errors

- No new HTTP/API surface. No new error types.
- The Makefile `seed` target fails fast with exit code 1 and a stderr message when
  `DB_MIGRATE_URL` is empty/unset (mirrors the existing `migrate` target contract).
- `go mod tidy` must leave the build green (`go vet ./...`); a failure here is a hard gate.

## 4. Solution architecture

```mermaid
flowchart LR
  subgraph Frontend
    A[server: active_tenant props] --> B[AppLayout<br/>buildBrandCssVariables]
    B --> C[style={brandStyle} on layout root div<br/>KEEP: avoids SSR/hydration flash]
    B --> D[useEffect: write --primary /<br/>--primary-foreground / --accent<br/>to documentElement.style]
    D --> E[Radix portals<br/>DropdownMenu / Dialog / Select / Popover]
    E --> F[branding reflects active tenant]
    G[TenantSwitcher<br/>removed dead is_active filter] --> A
  end
  subgraph Types
    T1[types/tenant.ts<br/>single source of truth] --> T2[types/index.ts<br/>re-export barrel]
    T2 --> H[AppLayout / TenantSwitcher / lib/brand]
    T1 --> I[pages/Dashboard / pages/Auth/Login]
  end
  subgraph TaskRunner
    M1[make infra-up<br/>docker compose up -d --wait] --> M2[postgres + redis healthy]
    M3[make seed<br/>SEEDER ?= koiosoft] --> M4[db:seed koiosoft<br/>DATABASE_URL=DB_MIGRATE_URL]
  end
  subgraph Backend
    R1[tests/feature/rls_isolation_test.go] --> R2[SET LOCAL ROLE krm_app]
    R2 --> R3[INSERT without explicit id<br/>exercises sequence USAGE]
  end
```

### Decisions

1. **Additive `:root` sync, not a replacement.** Keep the inline `style={brandStyle}` on the
   layout root (SSR/hydration flash prevention) and *also* mirror the three tokens onto
   `document.documentElement.style` in a `useEffect` keyed on `activeTenant`. This is the
   minimum-risk change that reaches Radix portals.
2. **Cleanup semantics.** The effect returns a cleanup calling
   `removeProperty('--primary')`, `removeProperty('--primary-foreground')`,
   `removeProperty('--accent')` so unmounting the layout restores the CSS `:root` defaults.
3. **`tenant.ts` is the single source of truth.** `index.ts` becomes a re-export barrel.
   No `is_active` on `TenantSummary`; the dead `is_active !== false` filter is removed from
   `TenantSwitcher`. `auth` reconciled to `auth?: { user?: AuthUser | null }`.
4. **`DB_MIGRATE_URL` for `make seed`.** The seeder needs table-owner privileges (FORCE RLS
   relaxation on `tenants`), so reusing the migrator URL is correct and consistent with
   `make migrate`.
5. **`SEEDER ?= koiosoft` default, overridable.** Running bare `make seed` seeds only
   `koiosoft`; `make seed SEEDER=` (empty) runs all registered seeders. Keeps the demo
   `database` seeder out of the default dev path.
6. **Sequence usage verified by an id-less insert**, not by inspecting grants — behavioral
   proof that `krm_app` can `nextval` the identity sequence.

### Code patterns to follow

- **`CONVENTIONS.md` §3 (Naming):** `snake_case` for API/Inertia JSON and DB columns;
  `camelCase` for local TS vars/hooks; `PascalCase` components. The type barrel must preserve
  the existing `snake_case` prop keys (`brand_primary`, `logo_url`, `last_active_at`).
- **`CONVENTIONS.md` §6 (Frontend):** strict TS without `any`; compose shadcn/ui primitives;
  semantic CSS variables, never hardcoded colors.
- **`CONVENTIONS.md` §7 (Testing/Change hygiene):** minimal scoped diffs matching sibling
  files; no unrelated refactoring; backend formatted/vetted, frontend typecheck/lint green.
- **`FRONTEND_UI.md` §3 (White-Label Tokens):** brand tokens map into semantic tokens
  (`--primary`, `--primary-foreground`, `--accent`) so components stay theme-agnostic.
- **`DATABASE_RLS.md` §5 (Verification Invariants):** runtime DML operations succeed on tables
  and sequences created by the migration owner role.
- **`INFRA_DOCKER.md` §5 (Task Runner):** root task runner exposes concise entrypoints;
  `seed` is a natural addition alongside `migrate`/`test`.
- **`writing-laravel-go-apps` skill:** seeders are wired via `bootstrap/app.go`
  (`Seeders: seeders.All`); CLI invocation via `go run . <command>`.
- **`inertia-frontend` skill:** server-derived data flows via Inertia props; local state only
  for UI interactions.

## 5. Code example

```tsx
// resources/js/types/tenant.ts — SOURCE OF TRUTH (unchanged shape; no is_active)
export interface Membership {
    role: string;
    availability: string;
    last_active_at: string | null;
}

export interface PageProps {
    name?: string;
    auth?: { user?: AuthUser | null } | null;
    active_tenant?: TenantSummary | null;
    tenants?: TenantSummary[];
    membership?: Membership | null;
    status?: string | null;
    [key: string]: unknown;
}

// resources/js/types/index.ts — BARREL ONLY
export type { AuthUser, TenantSummary, Membership, PageProps } from './tenant';

// resources/js/layouts/AppLayout.tsx — additive :root sync
import { useEffect } from 'react';
import type { PageProps } from '@/types';
import { buildBrandCssVariables, getTenantInitials } from '@/lib/brand';

const ROOT_TOKEN_KEYS = ['--primary', '--primary-foreground', '--accent'] as const;

export function AppLayout({ title, children }: AppLayoutProps) {
    const { active_tenant: activeTenant, tenants = [], auth, name: appName } =
        usePage<PageProps>().props;
    const brandStyle = buildBrandCssVariables(activeTenant);

    useEffect(() => {
        const root = document.documentElement;
        const tokens = buildBrandCssVariables(activeTenant);
        for (const key of ROOT_TOKEN_KEYS) root.style.setProperty(key, tokens[key]);
        return () => {
            for (const key of ROOT_TOKEN_KEYS) root.style.removeProperty(key);
        };
    }, [activeTenant]);

    return <div style={brandStyle} className="min-h-screen bg-background text-foreground">…</div>;
}

// resources/js/components/TenantSwitcher.tsx — dead filter removal
// BEFORE: const activeTenants = tenants.filter((tenant) => tenant.is_active !== false);
// AFTER:  tenants already contains only active tenants (backend filters is_active = TRUE)
const activeTenants = tenants;
```

```makefile
# Makefile — additions
.PHONY: infra-up infra-down migrate seed test docker-build

infra-up:
	docker compose up -d --wait

SEEDER ?= koiosoft

seed:
	set -a; [ -f .env ] && . ./.env; set +a; \
	if [ -z "$$DB_MIGRATE_URL" ]; then \
		echo "Error: DB_MIGRATE_URL is empty or unset" >&2; \
		exit 1; \
	fi; \
	DATABASE_URL="$$DB_MIGRATE_URL" go run . db:seed $$SEEDER
```

```go
// tests/feature/rls_isolation_test.go — sequence USAGE proof under krm_app
// Inside the existing WithTenantTx context (after SET LOCAL ROLE krm_app):
// no explicit `id` column in the INSERT list -> relies on the identity/sequence default.
if _, err := db.Exec(txCtx, `
	INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at)
	VALUES (?, gen_random_uuid(), 'Sequence Usage Contact', NOW(), NOW())
`, fix.tenant1ID); err != nil {
	return fmt.Errorf("expected sequence USAGE for krm_app without explicit id: %w", err)
}
```

```bash
# Dependency hygiene (item 2.3)
go mod tidy   # expected no-op: miniredis/v2 is already a direct requirement
```

## 6. Impact on existing specs

| Spec | Impact | Action |
|---|---|---|
| `.sdd/core/CONVENTIONS.md` | None — changes conform to naming, strict TS, minimal-diff, and testing rules. | No change; compliant. |
| `.sdd/core/specs/FRONTEND_UI.md` | Realizes §3 white-label token convention for portals: brand tokens mapped into semantic `--primary`/`--primary-foreground`/`--accent` at `:root`. | No change; the invariant is now better honored (portal theming). |
| `.sdd/core/specs/DATABASE_RLS.md` | §5 verification invariant (runtime DML on sequences created by the migrator) is made explicit in tests. | No change; strengthened verification evidence. |
| `.sdd/core/specs/INFRA_DOCKER.md` | §5 task runner gains a `seed` entrypoint; `infra-up` waits for healthchecks. | No change required; the contract already allows concise entrypoints. Consider noting `seed` as an additive entrypoint in the spec if a spec-update cycle is desired — **out of scope for this feature**, propose via `.sdd/inputs/SPEC_UPDATE.md` if wanted. |
| `.sdd/core/specs/ENVIRONMENT.md` | None — no new env vars; `.env.example` is unchanged (KRM_ADMIN_* already present). | No change. |
| `.sdd/core/SPEC.md` | None. | No change. |

## 7. Acceptance criteria

- [ ] `resources/js/types/tenant.ts` is the single source of truth for `AuthUser`,
      `TenantSummary`, `Membership`, `PageProps`; `resources/js/types/index.ts` is a pure
      re-export barrel (`AuthUser`, `TenantSummary`, `Membership`, `PageProps`).
- [ ] `TenantSummary` does **not** contain `is_active`; `TenantMembership` and `AppPageProps`
      are removed; `auth` is `auth?: { user?: AuthUser | null }`.
- [ ] `TenantSwitcher.tsx` no longer references `tenant.is_active`.
- [ ] `AppLayout.tsx` syncs `--primary`, `--primary-foreground`, `--accent` to
      `document.documentElement.style` in a `useEffect` keyed on `active_tenant`, with cleanup
      calling `removeProperty` on all three; the inline `style={brandStyle}` on the layout root
      is retained.
- [ ] `go.mod` lists `github.com/alicebob/miniredis/v2` in the direct `require` block and not in
      `// indirect` (already true); `go mod tidy` produces no diff and `go vet ./...` stays green.
- [ ] `Makefile` `.PHONY` includes `seed`; `infra-up` runs
      `docker compose up -d --wait`; `make seed` loads `.env`, fails fast (exit 1 + stderr) on
      empty `DB_MIGRATE_URL`, and runs `DATABASE_URL="$$DB_MIGRATE_URL" go run . db:seed $$SEEDER`
      with `SEEDER ?= koiosoft`.
- [ ] `make seed` is idempotent: re-running leaves exactly one `tenants` row with
      `slug = 'koiosoft'`, one admin `users` row, and one `tenant_users` row with `role = 'admin'`.
- [ ] `tests/feature/rls_isolation_test.go` contains at least one `INSERT` without an explicit
      `id` executed under `SET LOCAL ROLE krm_app`, and it succeeds (proving sequence `USAGE`).
- [ ] Verification gate green:
      - [ ] `go vet ./...`
      - [ ] `make test` (with `DB_TEST_URL`) — RLS suite passes
      - [ ] `npm run types:check`
      - [ ] `npm run check`
      - [ ] `npm run build` and `npm run build:ssr`
- [ ] Closing summary includes the mandatory **Local Handoff**: state whether `.env.example`,
      migrations, or local commands changed (expected: `.env.example` unchanged, no migrations,
      new `make seed` and changed `make infra-up` commands to run locally).

## 8. Implementation notes

Proposed slicing (a suggestion, not a fixed checklist):

1. **Types first (2.2)** — invert `index.ts` into a barrel over `tenant.ts`, delete
   `TenantMembership`/`AppPageProps`, update `AppLayout.tsx`/`TenantSwitcher.tsx` imports, and
   remove the dead `is_active` filter. Run `npm run types:check` to catch import fallout before
   touching anything else.
2. **Token sync (2.1)** — add the `useEffect` to `AppLayout.tsx`; keep the inline style. Verify
   in a browser that DropdownMenu portal items inherit `--primary`/`--accent` after a tenant
   switch, and that unmount restores `:root` defaults.
3. **Makefile (2.4)** — add `.PHONY` entry `seed`, `SEEDER ?= koiosoft`, and the `seed` recipe;
   switch `infra-up` to `--wait`. Verify with `make -n infra-up`, `make -n seed`, and a
   temp-dir fail-fast run with empty `DB_MIGRATE_URL` (mirroring the `migrate` target).
4. **`go.mod` (2.3)** — `go mod tidy` should be a no-op; confirm `miniredis` is already direct and
   `go vet ./...` is clean. Do not manufacture a diff.
5. **RLS sequence test (2.5)** — add the id-less `INSERT` assertion under `SET LOCAL ROLE
   krm_app` in the existing suite (inside `TestRLSEnforcesCrossTenantWriteIsolation` or a new
   `TestRLSAllowsSequenceUsageForRuntimeRole`). Keep the ephemeral-test-DB grants intact.
6. **Full gate** — run the DoD commands in FOLLOW_UP §3 and record the Local Handoff.

Open-risk note for the implementer: item 2.5 may already be partially satisfied by the
existing "Same Tenant Contact" insert in `TestRLSEnforcesCrossTenantWriteIsolation`, which
already omits `id` under `krm_app`. Confirm whether it publicly *asserts* the sequence-usage
contract; if it does not, add the explicit test rather than relying on incidental coverage.

⚠️
