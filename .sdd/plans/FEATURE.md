---
description: Feature plan for Ciclo B — ws.Broadcaster port (ADR PR-3), residual ADR PR-1 channel capability centralization, and frontend CI gate cleanup (FU-1) with vitest/jsdom regression verification.
category: SDD
run_ui: true
---

# Feature Plan

## 0. Summary
Ciclo B introduces the `ws.Broadcaster` port over `ws/broadcast.go` (`ADR PR-3`) with a default `ReverbBroadcaster` adapter and a thread-safe `RecordingBroadcaster` test double, decoupling `jobs/` and `handlers/` so Sprint 2B-2 (`automation`, `E6`, and post-COMMIT reconcilers) can emit events cleanly. It also closes the residual `ADR PR-1` channel capability duplication between `models/inbox.go`, `inbox/channel_driver.go`, and `handlers/inboxes/` without import cycles, and resolves the 8 pre-existing `vp check` warnings (`FU-1`) in `resources/js/pages/Conversations/Index.pagination-errors.test.tsx` so every backend and frontend CI gate exits `0`.

## 1. Scope
- **In scope:**
  - **Bloque 1 (`ADR PR-3` — `ws.Broadcaster`):**
    - Define `ws.Broadcaster` interface covering all 10 existing domain publishers in `ws/broadcast.go`.
    - Implement `ReverbBroadcaster` (`var _ Broadcaster = (*ReverbBroadcaster)(nil)`), constructor `NewReverbBroadcaster()`, and a race-free default broadcaster provider.
    - Implement thread-safe `RecordingBroadcaster` (`sync.Mutex`) with event recording and optional controlled error injection.
    - Wire `ws.Broadcaster` into all 6 emitter jobs (`check_agent_offline.go`, `download_whatsapp_media.go`, `process_ai_turn_job.go`, `process_incoming_message.go`, `process_whatsapp_status.go`, `send_outgoing_message.go`) and 4 handler files (`handlers/conversations/actions.go`, `handlers/conversations/messages.go`, `handlers/conversations/store.go`, `handlers/presence/presence.go`), using race-free injectable resolvers with safe fallback to `ReverbBroadcaster`.
      - In `jobs/`, the primary chokepoints are the 3 internal wrappers: `publishMessageSent` (`jobs/send_outgoing_message.go:388`, also called by `process_whatsapp_status.go:209`), `publishMessageReceived` (`jobs/process_incoming_message.go:826`), and `publishAttachmentUpdated` (`jobs/download_whatsapp_media.go:557`).
      - In `jobs/process_ai_turn_job.go:337-359`, wire `ws.Broadcaster` inside the `PublishInternalNote` and `PublishConversationUpdated` callbacks passed via `services.AITurnPostCommitDispatchers`. **`services/` is not modified.**
    - Preserve and expand `ws/broadcast_test.go`, plus add offline post-COMMIT tests in `jobs/` and `handlers/` using `RecordingBroadcaster`.
  - **Bloque 2 (`ADR PR-1` — residual closure):**
    - Centralize supported channel list and declarative channel capabilities (`email`, `livechat`, `whatsapp`, `meta`, `mercadolibre`, `SupportsWebhookURL`, etc.) in the existing leaf package `models/` (`models/inbox.go`).
    - Update `inbox/channel_driver.go` and `handlers/inboxes/` (`index.go`, `store.go`, `update.go`) to consume the single source of truth from `models/` with zero import cycles.
    - Add unit/coherence tests in `models/` and `inbox/` verifying 1:1 parity across the 5 channels and capability flags.
  - **Bloque 3 (`FU-1` — frontend CI gate & `run_ui: true`):**
    - Fix all 8 warnings (`typescript(unbound-method)` and `typescript(no-base-to-string)`) in `resources/js/pages/Conversations/Index.pagination-errors.test.tsx` without disabling lint rules, removing tests, or weakening assertions.
    - Verify `npm run check` (`vp check`) exits `0` with `0 errors` and `0 warnings`.
    - Execute UI regression validation (`run_ui: true`) exclusively via `npx vitest run` (`jsdom`) covering `Inboxes/Index.tsx`, `Conversations/Index.tsx`, and `resources/js/lib/realtime.ts`.
- **Out of scope (with rationale):**
  - `ADR PR-2` (`application/ProcessInboundMessage`): deferred post-dogfooding to avoid regression risk on the transactional WhatsApp flow.
  - Sprint 2B-2 features (`automation` engine, `E6` recovery, post-COMMIT reconciler on `ai_turn_logs`, `PR-7` refactor of `Conversations/Index.tsx`).
  - Sprint 3+ features (`PR-8`, Meta/MercadoLibre drivers, widget, RBAC, AI/Knowledge CRUD UI).
  - Database migrations, RLS changes, or seeders (schema stays frozen at `2024_01_01_000180_add_ai_models_timeout_ms_check.go`, 19/19 tenant-scoped tables with `ENABLE + FORCE ROW LEVEL SECURITY`).
  - Production changes under `resources/js/**` (only `*.test.ts(x)` files may be touched).
  - Protocol literals in `inbox/whatsapp.go` (e.g., `messaging_product: "whatsapp"`).
  - Playwright, Cypress, Puppeteer, or any headless browser tooling.
- **Assumptions and dependencies:**
  - Baseline is Sprint 2B-3 (`FEATURE-2026-12-27-172016`), where `go build ./...`, `go vet ./...`, `make test`, `npm run types:check`, `npm run build`, `npm run build:ssr`, and `npx vitest run` are green, and only `npm run check` fails due to the 8 warnings in `Index.pagination-errors.test.tsx`.
  - `inbox/` already imports `app/models`, so placing canonical channel definitions in `models/` guarantees an acyclic dependency graph (`inbox` → `models`).

## 2. Data model
No database migrations, schema changes, RLS policy changes, or seeder changes are introduced in this cycle.

| Entity | Fields | Relationships | Migration |
|---|---|---|---|
| *(None — schema frozen)* | Latest migration remains `2024_01_01_000180_add_ai_models_timeout_ms_check.go` | 19/19 tenant-scoped tables retain `ENABLE + FORCE ROW LEVEL SECURITY` | None |

## 3. Contracts
- **Realtime port (`ws.Broadcaster`):**
  - 1:1 typed methods matching every existing publisher in `ws/broadcast.go`:
    - `PublishInboxUpdated(ctx context.Context, ev InboxUpdated) error`
    - `PublishConversationCreated(ctx context.Context, ev conversation.ConversationCreated) error`
    - `PublishConversationUpdated(ctx context.Context, ev conversation.ConversationUpdated) error`
    - `PublishConversationAssigned(ctx context.Context, ev conversation.ConversationAssigned) error`
    - `PublishMessageReceived(ctx context.Context, ev conversation.MessageReceived) error`
    - `PublishMessageSent(ctx context.Context, ev conversation.MessageSent) error`
    - `PublishInternalNote(ctx context.Context, ev InternalNote) error`
    - `PublishTyping(ctx context.Context, ev Typing) error`
    - `PublishAvailabilityUpdated(ctx context.Context, ev AvailabilityUpdated) error`
    - `PublishAttachmentUpdated(ctx context.Context, ev conversation.AttachmentUpdated) error`
  - **Channels & events unchanged:** `tenant.{tenant_uuid}.inboxes` and `tenant.{tenant_uuid}.conversation.{conversation_uuid}`; events `.inbox.updated`, `.conversation.created`, `.conversation.updated`, `.conversation.assigned`, `.message.received`, `.message.sent`, `.internal_note.created`, `.conversation.typing`, `.availability.updated`, `.attachment.updated`.
  - **JSON payloads unchanged:** strict `snake_case`, zero internal `BIGINT` IDs (`id`, `agent_id`, `user_id`, `default_ai_agent_id`), zero `encrypted_config`, `encrypted_api_key`, `webhook_secret`, raw embeddings, or private disk paths.
- **Channel capabilities (`models` → `inbox` & `handlers/inboxes`):**
  - `models.InboxChannelCapabilities` (or helper functions in `models/inbox.go`):
    - `SupportedInboxChannels() []string` returning `email`, `livechat`, `whatsapp`, `meta`, `mercadolibre`.
    - `IsSupportedInboxChannel(channel string) bool`.
    - `InboxChannelSupportsWebhookURL(channel string) bool` (`true` only for `InboxChannelWhatsApp`).
    - `InboxChannelHasExternalConfig(channel string) bool` (or equivalent capability used by `models/inbox.go` and `handlers/inboxes/` for WhatsApp safe config projection).
  - HTTP/Inertia contracts for `/inboxes` and `/conversations` remain identical (`webhook_url` exposed only for `whatsapp`, `has_secret` boolean, soft-delete `deleted_at`).
- **Errors:**
  - `ws.ErrUncommittedTransaction` continues to be returned if any transactional publish method is called while `db.InTransaction(ctx)` is true.
  - `inbox.ErrUnknownChannel` continues to carry HTTP 422 semantics for unsupported channels.
  - `RecordingBroadcaster` supports injecting a controlled error per call or globally to test broadcast error handling.

## 4. Solution architecture
```mermaid
flowchart LR
  H[handlers/conversations, handlers/presence] --> B[ws.Broadcaster]
  J[jobs/* incl. ProcessAITurnJob] --> B
  B --> R[ws.ReverbBroadcaster]
  B --> T[ws.RecordingBroadcaster]
  R --> Rev[go.laravel.com/broadcast Reverb]

  M[models/inbox.go channel rules] --> I[inbox/channel_driver.go]
  M --> HI[handlers/inboxes/*]
```

- **Decisions:**
  1. **Single delegation direction & race-free injection:** `ReverbBroadcaster` owns validation, `requireCommitted(ctx)`, and `broadcast.From(ctx).Event(ctx, ev)`. Package-level `Publish*` functions become thin wrappers delegating to `NewReverbBroadcaster().Publish*(ctx, ev)` (single acyclic direction, zero duplication). Package-level test hooks in `jobs/` (`export_test.go`) and `handlers/` use `sync.RWMutex` (or `atomic.Pointer`) so concurrent tests under `go test -race` never trigger data races.
  2. **`RecordingBroadcaster` vs `broadcasttest.Fake`:** `broadcasttest.Fake` (`go.laravel.com v0.4.0`) remains the standard tool for HTTP/integration tests using `tests.New(t)`. `ws.RecordingBroadcaster` (`sync.Mutex`) is added specifically for pure unit tests without a `laraveltest` client and for controlled broadcast error injection, which the framework fake does not provide.
  3. **Preserve 2B-3 invariants & leave `services/` untouched:** `jobs/process_ai_turn_job.go` injects `ws.Broadcaster` inside the `services.AITurnPostCommitDispatchers` callbacks without modifying `services/ai_turn_persistence.go`, keeping `KnowledgeRetriever`, pointer reuse across JEV retries, RAG telemetry (`ai_turn_logs`), and no open DB transactions during external HTTP calls.
  4. **Post-COMMIT discipline:** All transactional publishers remain strictly post-COMMIT; `PublishTyping` stays ephemeral (`BroadcastNow() == true`).
  5. **Acyclic `ADR PR-1`:** Placing canonical channel list and capability metadata in `models/inbox.go` avoids creating a new package unnecessarily while preserving the existing `inbox` → `models` and `handlers/inboxes` → `models` dependency direction.
  6. **Test-only frontend changes (`FU-1`):** Resolve `unbound-method` and `no-base-to-string` warnings in `Index.pagination-errors.test.tsx` via typed spy variables/arrow wrappers and explicit string narrowing without touching production components or linter config.
- **Code patterns to follow:**
  - Compile-time interface assertions: `var _ Broadcaster = (*ReverbBroadcaster)(nil)` and `var _ Broadcaster = (*RecordingBroadcaster)(nil)`.
  - `jobs/export_test.go` `With*` override pattern returning a restore closure `func()`.
  - `snake_case` JSON tags and explicit error handling per `.sdd/core/CONVENTIONS.md`.

## 5. Code example
```go
// ws/broadcaster.go
type Broadcaster interface {
	PublishInboxUpdated(ctx context.Context, ev InboxUpdated) error
	PublishConversationCreated(ctx context.Context, ev conversation.ConversationCreated) error
	PublishConversationUpdated(ctx context.Context, ev conversation.ConversationUpdated) error
	PublishConversationAssigned(ctx context.Context, ev conversation.ConversationAssigned) error
	PublishMessageReceived(ctx context.Context, ev conversation.MessageReceived) error
	PublishMessageSent(ctx context.Context, ev conversation.MessageSent) error
	PublishInternalNote(ctx context.Context, ev InternalNote) error
	PublishTyping(ctx context.Context, ev Typing) error
	PublishAvailabilityUpdated(ctx context.Context, ev AvailabilityUpdated) error
	PublishAttachmentUpdated(ctx context.Context, ev conversation.AttachmentUpdated) error
}

type ReverbBroadcaster struct{}

var _ Broadcaster = (*ReverbBroadcaster)(nil)

func NewReverbBroadcaster() *ReverbBroadcaster { return &ReverbBroadcaster{} }

// Usage in tests with RecordingBroadcaster:
rec := ws.NewRecordingBroadcaster()
defer jobs.WithBroadcaster(rec)()
// ... execute job after COMMIT ...
// assert rec.Events() contains expected channel, event name, and snake_case payload
```

## 6. Impact on existing specs
| Spec | Impact | Action |
|---|---|---|
| `.sdd/core/SPEC.md` | None — root layout and stack guardrails unchanged | No edit needed |
| `.sdd/core/CONVENTIONS.md` | Aligned — explicit context, race-free state, minimal diffs | No edit needed |
| `.sdd/core/specs/DATABASE_RLS.md` | None — 0 migrations, 19/19 RLS tables unchanged | No edit needed |
| `.sdd/core/specs/FRONTEND_UI.md` | None — 0 production UI changes | No edit needed |
| `docs/architecture/contracts/realtime-events.md` | Contracts preserved verbatim; `ws.Broadcaster` formalizes the Go port | Optional note during doc update if desired |

## 7. Acceptance criteria
- [ ] `ws.Broadcaster` interface exists and is implemented by `ReverbBroadcaster` and thread-safe `RecordingBroadcaster` (both verified at compile time) covering all 10 domain publishers in `ws/broadcast.go`.
- [ ] All emitters in `jobs/` (all 6 files, via the 3 `publish*` wrappers and `services.AITurnPostCommitDispatchers` in `process_ai_turn_job.go` with `services/` untouched) and `handlers/` (`handlers/conversations/`, `handlers/presence/`) publish via injectable `ws.Broadcaster`, preserving strict post-COMMIT execution and all Sprint 2B-3 RAG/telemetry guarantees.
- [ ] `ws/broadcast_test.go` and tests in `jobs/` and `handlers/` verify exact channels, event names, `snake_case` payloads (no `BIGINT`, secrets, or RAG internals), and race-safety under `go test -race`.
- [ ] Duplicated channel literal checks in `models/inbox.go`, `inbox/channel_driver.go`, and `handlers/inboxes/` are unified via `models/inbox.go` with zero import cycles; protocol literals in `inbox/whatsapp.go` remain untouched.
- [ ] `models/` and `inbox/` unit tests confirm 1:1 parity across the 5 channels and declarative capabilities (including `webhook_url` only for `whatsapp`); `tests/feature/inboxes_test.go` (DB-backed integration test) serves as the regression safety net for `handlers/inboxes/` (which has no package-level `*_test.go`; adding unit tests there is out of scope for this cycle).
- [ ] All 8 warnings in `resources/js/pages/Conversations/Index.pagination-errors.test.tsx` are resolved without disabling rules, deleting tests, or weakening assertions; `npm run check` (`vp check`) exits `0` with `0 errors` and `0 warnings`.
- [ ] `run_ui: true` UI regression checks run exclusively on `npx vitest run` (`jsdom`, zero Playwright) covering `Inboxes/Index.tsx` (asserting against the backend `webhook_url` prop contract rather than relying only on the client-side `getInboxWebhookUrl` fallback at lines 153-159), `Conversations/Index.tsx`, and `resources/js/lib/realtime.ts`.
- [ ] `git diff --name-only -- resources/js/` shows 0 changes to production files under `resources/js/**` (only `*.test.ts(x)`).
- [ ] 0 new migrations beyond `2024_01_01_000180_add_ai_models_timeout_ms_check.go`; `tests/feature/ai_rls_test.go` confirms 19/19 tenant-scoped tables retain `ENABLE + FORCE ROW LEVEL SECURITY`.
- [ ] Local handoff commands all executed via CLI and exit `0`:
  - `go build ./...`
  - `go vet ./...`
  - `make test`
  - `env -i PATH HOME DATABASE_URL=$DB_TEST_URL go test -count=1 ./...`
  - `go test -race ./ws/... ./inbox/... ./models/... ./jobs/... ./handlers/...`
  - `npm run types:check`
  - `npm run check`
  - `npm run build`
  - `npm run build:ssr`
  - `npx vitest run`

## 8. Implementation notes
1. **Slice 1 (`ws/`):** Add `ws/broadcaster.go` (interface, `ReverbBroadcaster` owning validation/`requireCommitted`/`broadcast.From`, default provider) and `ws/recording_broadcaster.go` (`sync.Mutex` recorder + error injection). Turn existing `Publish*` package functions into thin wrappers delegating to `NewReverbBroadcaster().Publish*`. Expand `ws/broadcast_test.go`.
2. **Slice 2 (`jobs/` & `handlers/`):** Add race-free `WithBroadcaster` helpers in `jobs/export_test.go` and `handlers/` test helpers. Wire the 3 `publish*` chokepoint wrappers (covering `send_outgoing_message.go`, `process_whatsapp_status.go`, `process_incoming_message.go`, `download_whatsapp_media.go`), `services.AITurnPostCommitDispatchers` callbacks in `jobs/process_ai_turn_job.go` (no edits to `services/`), `check_agent_offline.go`, and the 4 handler files. Add focused offline tests using `RecordingBroadcaster`.
3. **Slice 3 (`models/` & `inbox/` & `handlers/inboxes/`):** Add `SupportedInboxChannels`, `IsSupportedInboxChannel`, and `InboxChannelSupportsWebhookURL` in `models/inbox.go`; update `inbox/channel_driver.go` and `handlers/inboxes/{index,store,update}.go`; add parity tests in `models/` and `inbox/` and rely on `tests/feature/inboxes_test.go` for `handlers/inboxes/` regression.
4. **Slice 4 (`FU-1` & Vitest UI regression):** Fix the 8 warnings in `resources/js/pages/Conversations/Index.pagination-errors.test.tsx`, verify/extend `vitest` + `jsdom` regression tests for `Inboxes/Index.tsx`, `Conversations/Index.tsx`, and `resources/js/lib/realtime.ts`, and run the full CLI handoff suite.
