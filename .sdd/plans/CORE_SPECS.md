---
description: Core-specs plan for KRM-Desk Layer 0 (Bootstrap) on Laravel for Go — architecture invariants and programming style agreements to support task generation and execution.
category: SDD
---

# Core Specs Plan

## 0. Scope
This plan defines the **initial normative core corpus** for **KRM-Desk** on **Laravel for Go**, keeping specs strictly at the level of **architecture invariants and programming style agreements**. Implementation specifics (literal SQL statements, CLI flags, image patch tags, ports, mount paths, and local dev placeholders) belong in `.sdd/plans/BOOTSTRAP.md` and task execution—not in `.sdd/core/`.

In scope (Layer 0 / Bootstrap only):
- Central architecture invariants & sub-spec registry (`SPEC.md`).
- Programming style agreements & project conventions (`CONVENTIONS.md`).
- Database least-privilege & RLS readiness invariants (`DATABASE_RLS.md`).
- Hybrid dev topology & production packaging contracts (`INFRA_DOCKER.md`).
- Environment configuration & secret hygiene contracts (`ENVIRONMENT.md`).
- Frontend UI architecture & white-label token rules (`FRONTEND_UI.md`).

Out of scope (deferred to Sprint 1 specs):
- Domain tables (`tenants`, `inboxes`, `conversations`, `messages`), table-specific RLS policies, multi-tenant auth flows, and external integrations (WhatsApp, OpenRouter/JEV, Meta, MercadoLibre).

## 1. Corpus inventory
| Spec | Current location | Exists | State | Action |
|---|---|---|---|---|
| Central Spec & Registry | `.sdd/core/SPEC.md` | no | missing | create |
| Project Conventions | `.sdd/core/CONVENTIONS.md` | no | missing | create |
| Database & RLS Roles | `.sdd/core/specs/DATABASE_RLS.md` | no | missing | create (fragment) |
| Infra, Docker & Makefile | `.sdd/core/specs/INFRA_DOCKER.md` | no | missing | create (fragment) |
| Environment Config | `.sdd/core/specs/ENVIRONMENT.md` | no | missing | create (fragment) |
| Frontend & UI Base | `.sdd/core/specs/FRONTEND_UI.md` | no | missing | create (fragment) |

## 2. Planned spec changes

### 2.1 Central Spec & Registry
- Target: `.sdd/core/SPEC.md`
- Sections touched: `## 1. Architecture Overview`, `## 2. Global Guardrails`, `## 3. Sub-Spec Registry`, `## 4. Scope Boundaries`
- Contract / invariants (MUST/SHOULD/MAY):
  - The repository **MUST** preserve the native Laravel for Go root layout, including `bootstrap/`, `routes/`, `handlers/`, `models/`, `services/`, `commands/`, `jobs/`, `events/`, `listeners/`, `database/`, `resources/`, `public/`, `storage/`, and `tests/`. The application **MUST NOT** be moved into a subdirectory.
  - Agents **MUST** consult the installed Laravel for Go documentation via the repository skills before using framework APIs and **MUST NOT** assume Laravel PHP APIs.
  - **Frontend guardrail:** The frontend **MUST** use React, TypeScript, Tailwind CSS v4, and shadcn/ui exclusively. Vue.js and Pinia **MUST NOT** be introduced.
  - **Clean Room / License guardrail:** Development **MUST** remain clean-room and AGPLv3-compliant; source code from LibreDesk **MUST NOT** be copied into this repository.
  - `.sdd/core/SPEC.md` **MUST** list and link every sub-spec under `.sdd/core/specs/`.
- Violations: Relocating native root directories, introducing disallowed frontend frameworks, copying AGPLv3 source code, or assuming PHP Laravel APIs.
- Validation: Structural review confirming preserved root directories and registry links matching `.sdd/core/specs/`.

### 2.2 Project Conventions & Programming Style
- Target: `.sdd/core/CONVENTIONS.md`
- Sections touched: `## 1. Skills & Framework Alignment`, `## 2. Layering & Dependencies`, `## 3. Naming Conventions`, `## 4. Error Handling & Responses`, `## 5. Context, Concurrency & State`, `## 6. Frontend Coding Style`, `## 7. Testing & Change Hygiene`
- Contract / style rules (MUST/SHOULD/MAY):
  - **Skills alignment:** Tasks **MUST** reference the verified skill folders under `.agents/skills/` (`writing-laravel-go-apps`, `database-and-models`, `validation-and-input`, `auth-and-authorization`, `queues-and-workflows`, `testing-laravel-go-apps`, `inertia-frontend`, and `upgrading-laravel-go` when upgrading the framework).
  - **Layering & dependency direction:** Handlers **MUST** stay lean and resource-oriented, delegating reusable business logic to services and persistence concerns to models/DB helpers. Models **MUST NOT** depend on HTTP handlers or Inertia responses. Avoid speculative repositories or abstract wrapper layers.
  - **Naming conventions:**
    - Go packages, types, and functions **MUST** follow idiomatic Go naming with clear domain names.
    - Routes and handlers **SHOULD** follow standard resource-oriented CRUD verbs; non-CRUD operations **SHOULD** use focused sub-resource handler packages.
    - TypeScript/React components **MUST** use PascalCase; hooks and utilities **MUST** use camelCase; Inertia page paths **MUST** match route/domain structure.
    - Database objects (tables, columns, indexes, roles) **MUST** use consistent `snake_case`.
    - API/Inertia payload keys **SHOULD** stay consistent across backend structs and frontend TypeScript types.
  - **Error handling & response contracts:** Errors **MUST** be handled explicitly (never silently swallowed). Distinguish domain/validation errors from infrastructure errors so HTTP/Inertia responses return consistent, user-safe errors without leaking internal details.
  - **Context, concurrency & state:** Request/task context **MUST** be passed explicitly across layers. Avoid global mutable state. Caching keys **SHOULD** be designed to support tenant scoping from day one.
  - **Frontend coding style:** TypeScript **MUST** remain strict without `any`. Server-derived data **SHOULD** flow via Inertia props rather than duplicated global client state; local component state **SHOULD** remain scoped to UI interactions. Components **MUST** compose shadcn/ui primitives and use semantic CSS variables instead of hardcoded colors.
  - **Testing & change hygiene:** Tests **MUST** focus on application behavior (not framework internals) and use minimal, scoped diffs matching sibling files. Go code **MUST** stay formatted and vetted; frontend code **MUST** pass typecheck and lint/format checks.
- Violations: Business logic stuffed into handlers, swallowed errors, global mutable state, `any` in TypeScript, hardcoded palette colors, or unrelated refactoring diffs.
- Validation: Standard project vet, test, typecheck, and lint/format checks pass cleanly.

### 2.3 Database & RLS Readiness
- Target: `.sdd/core/specs/DATABASE_RLS.md`
- Sections touched: `## 1. Purpose`, `## 2. Role Separation Invariants`, `## 3. Initialization Contract`, `## 4. Migration Contract`, `## 5. Verification Invariants`
- Contract / invariants (MUST/SHOULD/MAY):
  - **Runtime least privilege:** The application runtime **MUST** connect using a dedicated least-privilege role that is neither a superuser, nor a role/database creator, nor capable of bypassing RLS, and **MUST NOT** own schema tables.
  - **Migration ownership:** Schema migrations **MUST** execute under a separate dedicated owner role with schema-modification privileges, distinct from the runtime role.
  - **Default privileges:** The runtime role **MUST** automatically receive only schema usage, data-manipulation permissions on tables, and usage permissions on sequences created by the migration owner role (with a safe fallback for managed PostgreSQL providers where the owner role may vary).
  - **Idempotent & cloud-portable initialization:** Database initialization **MUST** be idempotent so repeated runs succeed safely, and **MUST** remain cloud-portable without assuming the default superuser name of a single hosting environment.
  - **Required extensions:** Required UUID/cryptographic database extensions **SHOULD** be enabled during initialization rather than ad hoc inside application code.
- Violations: Runtime connecting as superuser, runtime owning tables, non-idempotent initialization, or hardcoding a provider-specific admin role name.
- Validation: Confirm the runtime role lacks superuser, bypass-RLS, and table-ownership privileges, and that runtime DML succeeds on tables created by the migration role.

### 2.4 Infra, Docker & Task Runner Contracts
- Target: `.sdd/core/specs/INFRA_DOCKER.md`
- Sections touched: `## 1. Hybrid Development Topology`, `## 2. Production Packaging Contract`, `## 3. Asset & Template Separation`, `## 4. Runtime Hygiene & Exclusions`, `## 5. Task Runner Contract`
- Contract / invariants (MUST/SHOULD/MAY):
  - **Hybrid dev topology:** Backing data services (relational database and in-memory store for cache/sessions/queues) **MUST** run in containers with persistent storage and healthchecks during local development, while the backend application and frontend dev server run natively on the host.
  - **Single multi-stage production image:** Production packaging **MUST** use a single multi-stage container build producing a minimal runtime image executing as a non-root user. Separate environment-specific Dockerfiles (such as a dedicated Stage image) **MUST NOT** be created.
  - **Static assets vs. embedded templates:** Backend templates are embedded inside the application binary, while compiled frontend static assets live on disk. The packaging pipeline **MUST** preserve that separation by placing compiled static assets into the runtime filesystem without needlessly coupling them into the backend compilation stage.
  - **Writable runtime storage:** The runtime container **MUST** provide a writable storage layout owned by the non-root runtime user.
  - **Build context exclusions:** The container build context **MUST** exclude VCS metadata, installed dependency directories, local environment/secret files, log files, temporary artifacts, and any precompiled root binary—without excluding persistent application storage paths that must remain intact (e.g., `storage/app/`).
  - **Task runner responsibilities:** The root task runner **MUST** provide concise entrypoints covering: starting local backing services, stopping local backing services, running schema migrations with the migration role credentials, executing the test suite, and building the production container image.
- Violations: Multiple Dockerfiles, root execution in the runtime image, missing service healthchecks, leaking secrets or logs into build context, or accidentally ignoring `storage/app/`.
- Validation: Local backing services reach healthy state; production image builds cleanly and runs non-root with writable storage.

### 2.5 Environment Configuration Contract
- Target: `.sdd/core/specs/ENVIRONMENT.md`
- Sections touched: `## 1. Credential Separation`, `## 2. Backing Services`, `## 3. Realtime & Security Keys`, `## 4. Secret Hygiene`
- Contract / invariants (MUST/SHOULD/MAY):
  - **Credential separation:** Environment configuration **MUST** maintain distinct connection variables for runtime database access (least-privilege role) and schema migration execution (owner role).
  - **Backing services:** Sessions, caching, and queues **MUST** be configured to use the in-memory data store service rather than relational database tables once local infra is active.
  - **Realtime & encryption keys:** Configuration templates **MUST** document baseline realtime broadcasting (Reverb) variables and the application encryption key using safe, non-sensitive placeholders.
  - **Secret hygiene:** Real environment files containing credentials or keys **MUST** remain untracked and **MUST NOT** be committed to version control or copied into container images.
- Violations: Reusing migration/admin credentials for runtime, committing `.env`, or omitting baseline Reverb/encryption key definitions from the template.
- Validation: Configuration template lists all required keys with safe placeholders; local runtime connects using least-privilege DB credentials and Redis-backed drivers.

### 2.6 Frontend & UI Base Contract
- Target: `.sdd/core/specs/FRONTEND_UI.md`
- Sections touched: `## 1. Stack Invariants`, `## 2. Component & Alias Structure`, `## 3. White-Label Token Convention`
- Contract / invariants (MUST/SHOULD/MAY):
  - **Stack invariants:** Frontend **MUST** use the installed React, TypeScript, Tailwind CSS v4, Inertia, and Vite tooling. Tailwind v3 configuration patterns incompatible with Tailwind v4 **MUST NOT** be introduced.
  - **Component & alias structure:** Shared UI primitives (shadcn/ui) and class-name composition helpers **MUST** follow the project's configured `@/*` path alias and reside cleanly under the frontend source tree.
  - **White-label CSS token convention:** Theme styling **MUST** use semantic CSS custom properties (`--primary`, `--primary-foreground`, `--accent`, `--accent-foreground`, `--background`, `--foreground`, etc.) rather than hardcoded brand colors. When tenant/white-label branding is introduced later, brand-specific tokens **SHOULD** map into these semantic tokens so components remain theme-agnostic without per-component overrides.
- Violations: Introducing Vue/Pinia, breaking the `@/*` alias, using hardcoded hex/color values inside reusable UI components, or mixing incompatible Tailwind v3 configuration.
- Validation: Frontend typecheck, lint/format, and production asset build succeed with zero critical warnings.

## 3. Core edits to plan (files)
| File | Action | Reason |
|---|---|---|
| `.sdd/core/SPEC.md` | create | Central invariants, global guardrails, and sub-spec registry |
| `.sdd/core/CONVENTIONS.md` | create | Programming style agreements and Laravel for Go skill references |
| `.sdd/core/specs/DATABASE_RLS.md` | create | Normative least-privilege DB & RLS readiness invariants |
| `.sdd/core/specs/INFRA_DOCKER.md` | create | Normative hybrid dev topology & multi-stage packaging contracts |
| `.sdd/core/specs/ENVIRONMENT.md` | create | Normative configuration, credential separation & secret hygiene contracts |
| `.sdd/core/specs/FRONTEND_UI.md` | create | Normative React/Tailwind v4/shadcn/ui & white-label token convention |

## 4. Conflicts and resolutions
- **Skills folder verification:** Checked `.agents/skills/` directly. All Laravel for Go skills referenced in this plan exist verbatim (`writing-laravel-go-apps`, `database-and-models`, `validation-and-input`, `auth-and-authorization`, `queues-and-workflows`, `testing-laravel-go-apps`, `inertia-frontend`, `upgrading-laravel-go`). No discrepancies found.
- **No spec conflicts detected.** All invariants align with `.sdd/plans/BOOTSTRAP.md` and `AGENTS.md`, while keeping implementation details out of `.sdd/core/`.

## 5. Execution checklist
Registry obligations to fulfil when this plan is later executed:
- [ ] Create `.sdd/core/SPEC.md` with preserved root directories (including `public/` and `storage/`), global guardrails, and sub-spec registry.
- [ ] Create `.sdd/core/CONVENTIONS.md` with programming style agreements and verified `.agents/skills/` references.
- [ ] Create `.sdd/core/specs/DATABASE_RLS.md` (invariants only, no literal SQL).
- [ ] Create `.sdd/core/specs/INFRA_DOCKER.md` (contracts only, no image tags/flags/commands).
- [ ] Create `.sdd/core/specs/ENVIRONMENT.md` (contracts only, no literal passwords/URIs).
- [ ] Create `.sdd/core/specs/FRONTEND_UI.md` (stack invariants & white-label token convention).
- [ ] Confirm `.sdd/core/*` contains zero implementation-level leaks from `.sdd/plans/BOOTSTRAP.md`.
