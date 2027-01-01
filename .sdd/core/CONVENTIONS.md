# Project Conventions & Programming Style

## 1. Skills & Framework Alignment
Implementation and review tasks **MUST** consult the verified skill folders under `.agents/skills/`:
- `writing-laravel-go-apps`
- `database-and-models`
- `validation-and-input`
- `auth-and-authorization`
- `queues-and-workflows`
- `testing-laravel-go-apps`
- `inertia-frontend`
- `ui-ast-to-react` (when implementing or reviewing UI from `docs/ui-specs/` ASTs)
- `upgrading-laravel-go` (when upgrading the framework)

## 2. Layering & Dependencies
- Handlers **MUST** stay lean and resource-oriented, delegating reusable business logic to services and persistence concerns to models or DB helpers.
- Models **MUST NOT** depend on HTTP handlers or Inertia responses.
- **Channel capabilities:** Centralize supported channel helpers in `models/inbox.go` to avoid import cycles between `models` and `inbox`.
- Avoid speculative repositories or abstract wrapper layers; prefer direct, cohesive domain functions and shallow structure.

## 3. Naming Conventions
- Go packages, types, and functions **MUST** follow idiomatic Go naming with clear domain terms.
- Routes and handlers **SHOULD** follow standard resource-oriented CRUD verbs. Non-CRUD operations **SHOULD** live in focused sub-resource handler packages.
- TypeScript/React components **MUST** use `PascalCase`; hooks and utilities **MUST** use `camelCase`; Inertia page paths **MUST** reflect route/domain structure.
- Database objects (tables, columns, indexes, roles) **MUST** use consistent `snake_case`.
- API and Inertia JSON payload keys **MUST** use `snake_case` (matching database columns), while local TypeScript variables, hooks, and utilities **MUST** use `camelCase`.

## 4. Realtime Broadcasting (`ws.Broadcaster`)
- All realtime emissions **MUST** go through the typed `ws.Broadcaster` port (`ws/broadcaster.go`). Direct calls to `ws.Publish*` outside `ws/` are forbidden.
- Transactional broadcasts **MUST** execute strictly **post-COMMIT**.
- Tests **MUST** inject `ws.RecordingBroadcaster` instead of hitting a live Reverb server.

## 5. External HTTP, Transactions & Clock
- **Never** hold an open PostgreSQL transaction during external HTTP calls (LLM, Embeddings, WhatsApp Cloud API). Read/claim state in a short transaction, perform I/O outside, then commit results in a second short transaction.
- Use `date.Now(ctx)` instead of `time.Now()` for deterministic clock behavior in tests and domain logic.

## 6. Error Handling & Responses
- Errors **MUST** be handled explicitly and **MUST NOT** be silently swallowed.
- Distinguish domain/validation errors from infrastructure errors so HTTP and Inertia responses return consistent, user-safe errors without leaking internal details.

## 7. Context, Concurrency & State
- Request or task context **MUST** be passed explicitly across layers.
- Avoid global mutable state.
- Cache keys **SHOULD** be designed to support tenant scoping from day one.

## 8. Frontend Coding Style
- TypeScript **MUST** remain strict without `any`. The escape hatches `any`, `@ts-ignore`, and `eslint-disable` are forbidden; disabling a rule requires fixing the violation instead.
- Server-derived data **SHOULD** flow through Inertia props rather than duplicated global client state; local component state **SHOULD** stay scoped to UI interactions.
- Reusable UI **MUST** compose shadcn/ui primitives and use semantic CSS variables instead of hardcoded colors.
- Reusable hooks **MUST NOT** couple directly to Inertia page props; they take explicit typed options and accept injectable side-effect collaborators.
- State reducers **MUST** be pure and side-effect free: no ambient clock or DOM reads, with the current instant passed in explicitly, and monotonic guards applied when merging timestamps.
- Presentational badge and indicator components **MUST** be pure functions of their props and live under their domain components directory.

## 9. Testing, Verification & SDD Closure Discipline
- Tests **MUST** focus on application behavior rather than framework internals.
- Changes **MUST** use minimal, scoped diffs matching sibling files and avoid unrelated refactoring.
- Backend code **MUST** stay formatted (`gofmt`), vetted (`go vet ./...`), and race-checked on critical packages.
- Frontend code **MUST** pass `npm run types:check`, `npm run check` (`vp check`, 0 errors / 0 warnings), and builds.
- **UI verification (`run_ui: true`)** requires both `npx vitest run` (`jsdom`) for unit/component tests and **Playwright** (`@playwright/test`) for real-browser verification (computed layout, desktop/mobile breakpoints, `@container` queries, overflow/scroll containment, and critical interactive flows). Cypress and Puppeteer are forbidden.
- **SDD Closure Discipline:** Never mark artifacts as `Completed` or approve ACKs with an empty `## Justification`. Every closure **MUST** include real CLI execution evidence (exit codes and test counts); UI closures **MUST** include Playwright CLI execution evidence alongside Vitest.

## 10. Domain Invariants (Localization, Pause Audit & Presence)
- **Language-agnostic backend:** System-generated internal notes persist closed ASCII event codes (`system_event`) and bounded parameters under a sanitized whitelist (`system_params`), while retaining `body` for backwards compatibility.
- **Unified AI pause audit:** Human intervention paths (`TakeControl`, `Assign`, `StoreMessage`) preserve the original pause cause and timestamp (`ai_paused_at`, `ai_pause_reason`) when already set, avoiding overwriting the root cause of a handoff.
- **BD ↔ Redis presence consistency:** The periodic heartbeat preserves manual `away` status across all branches (including Redis cache-miss), promoting only from `offline`.
