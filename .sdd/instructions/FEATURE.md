---
protocol: FEATURE
mode_auto: true
run_unit: true
run_integration: true
run_ui: true
run_dod: true
code_context_lines: 200
---
## Current Objective
Close technical debt from BOOTSTRAP and Sprint 1A cycles by syncing white-label tokens to Radix portals via :root, consolidating the TypeScript type surface to a single source of truth, cleaning go.mod dependency hygiene, hardening the Makefile (--wait on infra-up + new seed target), and proving sequence USAGE for the least-privilege krm_app role under RLS — preparing a green repository for Sprint 1B.

## Key Artifacts (to focus on)
- **Files**: resources/js/types/tenant.ts, resources/js/types/index.ts, resources/js/components/TenantSwitcher.tsx, resources/js/layouts/AppLayout.tsx, go.mod, go.sum, Makefile, tests/feature/rls_isolation_test.go
- **Classes/Interfaces**: AuthUser, TenantSummary, Membership, PageProps, AppLayout, TenantSwitcher, buildBrandCssVariables
- **Configuration**: DB_MIGRATE_URL, SEEDER, DATABASE_URL

## Task List

- TASK001 [ ] Make resources/js/types/tenant.ts the single source of truth for AuthUser, TenantSummary (without is_active), Membership, and PageProps (with auth?: { user?: AuthUser | null } | null), preserving the existing snake_case prop keys. [ASSET: ./assets/TASK001_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, writing-laravel-go-apps]
- TASK002 [ ] Convert resources/js/types/index.ts into a pure re-export barrel that only re-exports AuthUser, TenantSummary, Membership, and PageProps from ./tenant, with no duplicated interface declarations of its own. [ASSET: ./assets/TASK002_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, writing-laravel-go-apps]
- TASK003 [ ] Remove the dead tenant.is_active !== false filter from resources/js/components/TenantSwitcher.tsx and rely on the backend's already-active tenant list (ACK054). [ASSET: ./assets/TASK003_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, writing-laravel-go-apps]
- TASK004 [ ] Sync --primary, --primary-foreground, and --accent from active_tenant onto document.documentElement.style inside resources/js/layouts/AppLayout.tsx via a useEffect keyed on activeTenant, with cleanup that removeProperty's all three tokens. Keep the inline style={brandStyle} on the layout root <div> to prevent SSR/hydration color flash. [ASSET: ./assets/TASK004_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, writing-laravel-go-apps]
- TASK005 [ ] Verify go.mod dependency hygiene for github.com/alicebob/miniredis/v2 v2.33.0: confirm it is already in the direct require block (not // indirect) since services/session_index_test.go imports it directly, run go mod tidy and confirm it yields no diff, and confirm go vet ./... stays green. No promotion diff is expected — this is a verification task. [ASSET: ./assets/TASK005_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK006 [ ] Harden the Makefile task runner: change infra-up to docker compose up -d --wait, declare a new seed target in .PHONY, and add the seed recipe that loads .env, fails fast (exit 1 + stderr) on empty DB_MIGRATE_URL, and runs DATABASE_URL="$$DB_MIGRATE_URL" go run . db:seed $$SEEDER with SEEDER ?= koiosoft. [ASSET: ./assets/TASK006_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]

## End Task List

## Unit Test List

(empty)

## End Unit Test List

## Integration Test List

- INT001 [ ] Add an explicit sequence USAGE assertion in tests/feature/rls_isolation_test.go: inside a WithTenantTx transaction context (after SET LOCAL ROLE krm_app), perform an INSERT into a sequence-backed table (e.g. contacts) that omits the explicit id column so it relies on the identity/sequence default, and assert the insert succeeds and returns a non-zero generated id — this proves USAGE on the postgres sequence backing tenants/tenant_users/contacts/visitors/contact_notes for the krm_app runtime role (per docker/postgres/init.sql GRANT USAGE ON ALL SEQUENCES + ALTER DEFAULT PRIVILEGES for FOR ROLE krm_migrator, per DATABASE_RLS.md §5 verification invariants). Do not duplicate the existing id-less "Same Tenant Contact" insert in TestRLSEnforcesCrossTenantWriteIsolation: either add an explicit non-zero-id assertion to that insert or add a dedicated TestRLSAllowsSequenceUsageForRuntimeRole test.

## End Integration Test List

## UI Test List

(empty)

## End UI Test List

## Reviewer List

- TASK001:
    - ACK001 [ ] resources/js/types/tenant.ts exports exactly AuthUser, TenantSummary, Membership, and PageProps
    - ACK002 [ ] TenantSummary has no is_active field
    - ACK003 [ ] TenantMembership and AppPageProps are no longer present in tenant.ts
    - ACK004 [ ] PageProps.auth is shaped as auth?: { user?: AuthUser | null } | null
    - ACK005 [ ] snake_case keys (brand_primary, brand_accent, logo_url, last_active_at) are preserved
- TASK002:
    - ACK006 [ ] resources/js/types/index.ts contains only export type statements re-exporting from ./tenant
    - ACK007 [ ] TenantMembership and AppPageProps are no longer exported from index.ts
    - ACK008 [ ] AuthUser, TenantSummary, Membership, and PageProps are re-exported via export type
    - ACK009 [ ] npm run types:check passes after the barrel change (consumers compile)
- TASK003:
    - ACK010 [ ] resources/js/components/TenantSwitcher.tsx contains no reference to tenant.is_active
    - ACK011 [ ] The component still derives its list of switchable tenants directly from the tenants prop
    - ACK012 [ ] The TenantSummary import path still resolves through @/types
    - ACK013 [ ] No other unrelated changes are introduced into TenantSwitcher.tsx
- TASK004:
    - ACK014 [ ] resources/js/layouts/AppLayout.tsx contains a useEffect keyed on activeTenant
    - ACK015 [ ] The effect setProperty's --primary, --primary-foreground, and --accent on document.documentElement.style using ROOT_TOKEN_KEYS
    - ACK016 [ ] The effect's cleanup removeProperty's the same three keys
    - ACK017 [ ] The inline style={brandStyle} on the layout root <div> is retained
    - ACK018 [ ] PageProps is imported from @/types (not from the removed AppPageProps)
    - ACK019 [ ] ROOT_TOKEN_KEYS is declared at module scope as ['--primary', '--primary-foreground', '--accent'] as const (literal-union typing for strict key indexing)
- TASK005:
    - ACK020 [ ] go.mod lists github.com/alicebob/miniredis/v2 v2.33.0 in the direct require block (already true before the task)
    - ACK021 [ ] github.com/alicebob/miniredis/v2 is absent from the // indirect block of go.mod
    - ACK022 [ ] go mod tidy produces no diff at all (expected outcome; the direct/indirect placement is already correct)
    - ACK023 [ ] go vet ./... passes after the tidy
- TASK006:
    - ACK024 [ ] infra-up runs docker compose up -d --wait
    - ACK025 [ ] seed appears in the .PHONY declaration
    - ACK026 [ ] SEEDER defaults to koiosoft via ?=
    - ACK027 [ ] make seed with empty DB_MIGRATE_URL exits 1 and prints a stderr error
    - ACK028 [ ] make seed with DB_MIGRATE_URL set runs DATABASE_URL="$$DB_MIGRATE_URL" go run . db:seed $$SEEDER
    - ACK029 [ ] make -n infra-up and make -n seed both print their respective commands without executing them

## End Reviewer List
