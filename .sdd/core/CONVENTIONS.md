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
- `upgrading-laravel-go` (when upgrading the framework)

## 2. Layering & Dependencies
- Handlers **MUST** stay lean and resource-oriented, delegating reusable business logic to services and persistence concerns to models or DB helpers.
- Models **MUST NOT** depend on HTTP handlers or Inertia responses.
- Avoid speculative repositories or abstract wrapper layers; prefer direct, cohesive domain functions and shallow structure.

## 3. Naming Conventions
- Go packages, types, and functions **MUST** follow idiomatic Go naming with clear domain terms.
- Routes and handlers **SHOULD** follow standard resource-oriented CRUD verbs. Non-CRUD operations **SHOULD** live in focused sub-resource handler packages.
- TypeScript/React components **MUST** use `PascalCase`; hooks and utilities **MUST** use `camelCase`; Inertia page paths **MUST** reflect route/domain structure.
- Database objects (tables, columns, indexes, roles) **MUST** use consistent `snake_case`.
- API and Inertia JSON payload keys **MUST** use `snake_case` (matching database columns), while local TypeScript variables, hooks, and utilities **MUST** use `camelCase`.

## 4. Error Handling & Responses
- Errors **MUST** be handled explicitly and **MUST NOT** be silently swallowed.
- Distinguish domain/validation errors from infrastructure errors so HTTP and Inertia responses return consistent, user-safe errors without leaking internal details.

## 5. Context, Concurrency & State
- Request or task context **MUST** be passed explicitly across layers.
- Avoid global mutable state.
- Cache keys **SHOULD** be designed to support tenant scoping from day one.

## 6. Frontend Coding Style
- TypeScript **MUST** remain strict without `any`.
- Server-derived data **SHOULD** flow through Inertia props rather than duplicated global client state; local component state **SHOULD** stay scoped to UI interactions.
- Reusable UI **MUST** compose shadcn/ui primitives and use semantic CSS variables instead of hardcoded colors.

## 7. Testing & Change Hygiene
- Tests **MUST** focus on application behavior rather than framework internals.
- Changes **MUST** use minimal, scoped diffs matching sibling files and avoid unrelated refactoring.
- Backend code **MUST** stay formatted and vetted; frontend code **MUST** pass typecheck and lint/format checks before closing a task.

## 8. SDD Execution Options (`.sdd/config.json`)
The `execution_options` block in `.sdd/config.json` controls `agent-instructor` cycle behavior:

| Key | Scope | Description |
|---|---|---|
| `logging` | Global (`bool`) | When `true`, writes `workflow.log` inside the cycle log directory with lifecycle events (`in_progress`, `completed`, `failed`). When `false` or omitted, `workflow.log` is not created or modified. |
| `mode_auto` | Per protocol (`BOOTSTRAP`, `FEATURE`) | Runs the protocol autonomously without pausing for confirmation between steps. |
| `run_unit` | Per protocol | Enables the unit test phase (`phase_4_unit_test`). |
| `run_integration` | Per protocol | Enables the integration test phase (`phase_5_integration_test`). |
| `run_ui` | Per protocol | Enables the UI test phase (`phase_6_ui_test`). |
| `run_dod` | Per protocol | Enables Definition of Done (`DOD-TASK*.md`) review artifacts. |

Current defaults in `.sdd/config.json`:
- `logging`: `true`
- `BOOTSTRAP`: `mode_auto: true`, all `run_*` set to `false`
- `FEATURE`: `mode_auto: true`, all `run_*` set to `true`
