---
description: Sprint 2B-2A — Automation core, E6 stuck-outbound recovery, post-COMMIT AI turn reconciler, and additive backend/Inertia/Reverb contracts for the operational inbox (PR-7 prerequisite)
category: SDD
run_ui: true
---

# Feature Plan

## 0. Summary
Sprint 2B-2A completes KRM-Desk's operational backend and resilience core ahead of real KOIOSOFT (Tenant #1) WhatsApp dogfooding and locks in all additive HTTP, Inertia, and Reverb contracts required by the modular `Conversations/Index.tsx` refactor (Sprint 2B-2B / `PR-7`). It delivers migration `000190` (`conversations.unread_count` + operational partial indexes), a deterministic `automation` scheduler (inactivity closure to `abandoned` + Human-to-Bot reopen bounce for `abandoned`/`resolved`), `E6` recovery for stuck `processing` outbound messages, an idempotent post-COMMIT `DispatchAITurn` reconciler using `ai_turn_logs` as its append-only witness (no `outbox_events` table), 1-click Human/IA control endpoints, combined inbox filters with `tab_counts`/`filtered_total`, sanitized JEV/RAG traces (`ai_turn_traces`), and Ciclo B micro-cleanup.

## 1. Scope
- **In scope:**
  - Forward-only migration `2024_01_01_000190_add_conversation_unread_count_and_automation_indexes.go` registered in `database/migrations/migrations.go`.
  - Business rules for `unread_count` across inbound ingestion (`ProcessIncomingMessageJob`, `SimulateInbound`), Sofía AI turns (`PersistAITurn` smart silence on `sent`/`ask_text`, preserved on `handoff_human`/`fallback_handoff`), and human actions (`StoreMessage`, `take-control`, `read`), exposed in `models/conversation.go` (`safeConversation`) and `handlers/conversations/index.go` (`ConversationProp` / `conversationRow`).
  - Deterministic `automation` core driven by `go.laravel.com/date` (`date.Now(ctx)`), configured via `config/automation.go` and registered in `commands/schedule.go` and `jobs/jobs.go`:
    - Inactivity closure (`services/automation_inactivity.go` + `jobs/close_abandoned_conversations_job.go`, scheduled `EveryTenMinutes()`).
    - Automatic Human-to-Bot reopen bounce on `abandoned`/`resolved` conversations receiving an inbound message (coordinated update in `jobs/process_incoming_message.go`).
  - Resilience jobs registered in `commands/schedule.go` and `jobs/jobs.go`:
    - **`E6` recovery** (`services/outbound_recovery.go` + `jobs/recover_stuck_outbound_messages_job.go`, scheduled `EveryMinute()`) + update `.sdd/inputs/FOLLOW_UP.md` marking `E6` resolved. (`SendOutgoingMessageJob` already updates `updated_at = date.Now(ctx)` when claiming `processing`, so no change is needed there.)
    - **Post-COMMIT `DispatchAITurn` reconciler** (`services/ai_turn_reconciler.go` + `jobs/reconcile_missed_ai_turns_job.go`, scheduled `EveryMinute()`) using `ai_turn_logs` as append-only witness.
  - Additive config environment variables in `.env.example` and `config/automation.go` (`LoadAutomation()` with defaults and fail-fast validation).
  - Additive HTTP/Inertia/Reverb contracts in `routes/web.go` and `handlers/conversations/`:
    - `POST /conversations/{uuid}/take-control`
    - `POST /conversations/{uuid}/return-to-ai`
    - `POST /conversations/{uuid}/read`
    - Automatic human takeover in `StoreMessage` when a human agent sends an outbound reply.
    - Combined filters (`inbox_uuids`, `channels`, `tab`, `ai_state`, `window`, `category`, `q`), `tab_counts`, `filtered_total`, and sanitized `ai_turn_traces` (via `AITurnTraceProp` on `Show` / `renderIndex`).
  - Ciclo B micro-cleanup: deep-copy assertion on nested `updated_fields` in `ws/recording_broadcaster_test.go` (`TestRecordingBroadcasterSnapshotIsolation`, asserting against `[]any` after JSON round-trip) and verification of 0 direct `ws.Publish*` calls in non-test production code outside `ws/`.
  - UI regression tests strictly under `npx vitest run` (`jsdom`, `run_ui: true`, zero Playwright) confirming `Conversations/Index.tsx` and `Inboxes/Index.tsx` remain backwards-compatible with the additive props and 0 production edits under `resources/js/**`.
- **Out of scope (with rationale):**
  - Modular refactor and visual redesign of `Conversations/Index.tsx` — deferred to Sprint 2B-2B (`PR-7`).
  - Visual UI for `automation` rules, JEV, and Knowledge — deferred to Sprint 4.
  - Meta / MercadoLibre channels and `PR-8` (`Inboxes/Index.tsx` + `lib/realtime.ts`) — deferred to Sprint 3.
  - Full-text / `pg_trgm` search over `messages.body` — deferred; Sprint 2B-2A searches indexable contact/subject columns only.
  - `outbox_events` table — explicitly rejected; `ai_turn_logs` serves as the append-only witness.
  - Refactoring existing `ws.Publish*` test calls inside `tests/feature/inertia_hardening_regression_test.go` — excluded from the production grep gate (`*_test.go`).
  - Playwright / Cypress / Puppeteer — prohibited.
- **Assumptions and dependencies:**
  - `webhook_tenants WHERE is_active = true` exists and is trigger-synced from `tenants` (pre-RLS index with no secrets).
  - 19/19 tenant-scoped tables already have `ENABLE + FORCE ROW LEVEL SECURITY` after migration `000180`.
  - `ws.Broadcaster` (`ReverbBroadcaster` + `RecordingBroadcaster`) is the sole realtime emission port.
  - `models.IsSupportedInboxChannel` centralizes valid inbox channel values.
  - `go.laravel.com v0.4.0` docs under `.agents/skills/` (`queues-and-workflows`, `database-and-models`, `writing-laravel-go-apps`, `testing-laravel-go-apps`, `inertia-frontend`) are the source of truth for `schedule`, `model.Builder[T]`, `db.Table`, and `date.Now(ctx)`.

## 2. Data model
No new tables are created; the database remains at **19/19 tenant-scoped tables** with `ENABLE + FORCE ROW LEVEL SECURITY`, 0 improper simple FKs, and 0 `SECURITY DEFINER` functions.

| Entity | Fields / Indexes | Relationships | Migration |
|---|---|---|---|
| `conversations` | Add `unread_count INTEGER NOT NULL DEFAULT 0 CHECK (unread_count >= 0)` (`DEFAULT 0` + `NOT NULL` is metadata-only in PG 18; the inline `CHECK` performs a brief single scan on the small table). Partial index `(tenant_id, status, last_message_at) WHERE status = 'open'` (`CREATE INDEX IF NOT EXISTS`). | Existing composite tenant FKs unchanged | `2024_01_01_000190_add_conversation_unread_count_and_automation_indexes.go` |
| `messages` | Partial index `(tenant_id, updated_at) WHERE direction = 'outbound' AND delivery_status = 'processing'` (`CREATE INDEX IF NOT EXISTS`, accelerates `E6`). | Existing composite tenant FKs unchanged | `2024_01_01_000190_add_conversation_unread_count_and_automation_indexes.go` |
| `ai_turn_logs` | Index `(tenant_id, trigger_message_id) WHERE trigger_message_id IS NOT NULL` (`CREATE INDEX IF NOT EXISTS`, accelerates reconciler `NOT EXISTS` under `krm_app` + `FORCE RLS`; composite FK does not auto-index). | Existing composite tenant FKs unchanged | `2024_01_01_000190_add_conversation_unread_count_and_automation_indexes.go` |

> **Index creation note:** All `CREATE INDEX IF NOT EXISTS` statements run inside the migration transaction without `CONCURRENTLY`, which is acceptable for the current small table sizes in Sprint 2B-2A. If table volume grows later, future indexes should use a separate non-transactional `CONCURRENTLY` migration.

### `unread_count` State Rules
- **Inbound message (`ProcessIncomingMessageJob`, `SimulateInbound`):** `unread_count = unread_count + 1` atomically in the ingest transaction.
- **Sofía AI turn (`PersistAITurn`):**
  - `outcome = 'sent'` or `ask_text` → reset `unread_count = 0`.
  - `handoff_human` or `fallback_handoff` → preserve `unread_count` (do not reset; if `0`, keep `>= 1` so human operators are alerted).
- **Human actions (`StoreMessage` outbound human, `take-control`, `POST /conversations/{uuid}/read`):** reset `unread_count = 0`.
- **JSON exposure:** add `UnreadCount` to `safeConversation` in `models/conversation.go` as well as `ConversationProp` and `conversationRow` in `handlers/conversations/index.go`.

### Human-to-Bot Reopen Decision Matrix (B1 + B3)
`updateConversationOnInbound` already extends `messaging_window_expires_at` via `GREATEST(COALESCE(messaging_window_expires_at, ?), ?)` (+24h); no new window code is required.

Reopening `resolved` is a **coordinated multi-point change** (do not leave it half-done, or the conversation will be found but silently remain `resolved`):
1. `findReopenableConversation` `baseQuery()` `WhereIn` — include `models.ConversationStatusResolved` alongside `Open` and `Abandoned`.
2. Fallback `WhereNull("external_thread_id")` — inherits the updated `baseQuery()`.
3. Precedence — keep `OrderByDesc("id")` (most recent wins if multiple match).
4. `updateConversationOnInbound` SQL — update `status = CASE WHEN status IN ('abandoned', 'resolved') THEN 'open' ELSE status END` (currently only handles `abandoned`).
5. Tests — verify same UUID, no new conversation created, `messaging_window_expires_at >= now + 24h`, and all 5 rows below.

| Previous `status` | `ai_paused` | `assigned_agent.kind` | Reopen Bounce Action |
|---|---|---|---|
| `abandoned` / `resolved` | `false` | any | **Bounce YES** → `open`, clear `ai_paused*`, assign `inbox.default_ai_agent_id` (if active AI), system `internal_note`, post-COMMIT events + `DispatchAITurn` |
| `abandoned` / `resolved` | `true` | any | **Bounce YES** → terminal state; clear stale `ai_paused*`, assign `inbox.default_ai_agent_id` (if active AI), system `internal_note`, post-COMMIT events + `DispatchAITurn` |
| `open` | `true` | any | **NO bounce** (protects active human pause) |
| `open` | `false` | `human` | **NO bounce** (protects active human assignment) |
| `open` | `false` | `ai` / `nil` | **NO bounce** (already active; normal `ProcessAITurnJob` flow applies) |

### Environment Configuration (`.env.example` + `config/automation.go`)
- `AUTOMATION_ABANDONED_AFTER_HOURS=24` (`> 0`)
- `OUTBOUND_PROCESSING_TIMEOUT_MINUTES=5` (`> 0`)
- `OUTBOUND_MAX_RECOVERY_ATTEMPTS=3` (`>= 1`; caps total `SendOutgoingMessageJob` claims, not just E6 cycles)
- `AI_RECONCILE_WINDOW_MINUTES=15` (`> 0`)
- `AI_RECONCILE_GRACE_SECONDS=120` (`> 0`, aligned with `aiAttachmentWaitRetryFor = 2 * time.Minute` + `coalesce_window_ms` so the reconciler does not race legitimate `queue.Release` attachment waits)

## 3. Contracts

### HTTP Endpoints (`routes/web.go`, under `auth.Authenticate{}` + `middleware.TenantContextTx{}`)
| Method | Path | Behavior | Errors |
|---|---|---|---|
| `POST` | `/conversations/{uuid}/take-control` | Resolves active `kind = 'human'` agent for the current user in the active tenant. Inside `WithTenantTx`: sets `assigned_agent_id = humanAgent.ID`, `ai_paused = true`, `ai_paused_at = date.Now(ctx)`, `ai_pause_reason = 'human_takeover'`, `unread_count = 0`, inserts system `internal_note`. Post-COMMIT: emits `.conversation.assigned`, `.conversation.updated`, `.internal_note.created` via `ws.Broadcaster`. | `403` sanitized if user has no active human agent in tenant (consistent with `StoreMessage`); `404` if conversation not found under RLS. |
| `POST` | `/conversations/{uuid}/return-to-ai` | Requires `status = 'open'`. Resolves `inbox.default_ai_agent_id` (must be `kind = 'ai'` and `is_active = true`). Inside `WithTenantTx`: sets `assigned_agent_id = aiAgent.ID`, clears `ai_paused`, `ai_paused_at`, `ai_pause_reason`, inserts system `internal_note`. Post-COMMIT: emits `.conversation.assigned`, `.conversation.updated`, `.internal_note.created` via `ws.Broadcaster`. | `422` sanitized if conversation is not `open` or inbox has no active `default_ai_agent_id`; `404` if not found under RLS. |
| `POST` | `/conversations/{uuid}/read` | Idempotent. Inside `WithTenantTx`: if `unread_count > 0`, sets `unread_count = 0` and `updated_at = date.Now(ctx)`. Post-COMMIT: emits `.conversation.updated` via `ws.Broadcaster` only when state changed (`> 0` → `0`). Returns JSON `{"uuid": ..., "unread_count": 0}` when `r.ExpectsJSON()`, otherwise Inertia redirect (consistent with `UpdateStatus`). | `404` if not found under RLS. |
| `POST` | `/conversations/{uuid}/messages` (`StoreMessage`) | When a human agent sends `direction = 'outbound'` (not `internal_note`): also resets `unread_count = 0`; if assigned to AI, unassigned, or `ai_paused = true` without a human agent, assigns `assigned_agent_id = humanAgent.ID`, sets `ai_paused = true` (`ai_pause_reason = 'human_takeover'` if unset), and emits `.conversation.assigned` / `.conversation.updated` post-COMMIT via `ws.Broadcaster`. | Existing validation/auth errors preserved. |

### Query Parameters & Filter Semantics (`GET /conversations`, shared with `Show` via `renderIndex`)
- `inbox_uuids`: list or CSV of valid tenant `inbox.uuid` values.
- `channels`: values validated against `models.IsSupportedInboxChannel`.
- `tab`: `'open' | 'unassigned' | 'mine' | 'closed'`
  - `open`: `status = 'open'` (includes `unassigned` and `mine` — total open count).
  - `unassigned`: `status = 'open' AND (assigned_agent_id IS NULL OR (ai_paused = true AND COALESCE(a.kind, '') <> 'human'))` (an inactive, deleted, or non-human agent counts as non-human so pending JEV handoffs always appear in `Unassigned`).
  - `mine`: `status = 'open'` assigned to the current user's human agent.
  - `closed`: `status IN ('abandoned', 'resolved')`.
- `ai_state` / `ai_control_state`:
  - `'human'` if `assigned_agent.kind = 'human'`
  - `'ai_paused'` if `ai_paused = true`
  - `'ai_active'` otherwise (includes unassigned + `inbox.default_ai_agent_id`).
- `window`: `'expiring'` (active 24h window with `<= 4h` left, constant `ConversationWindowExpiringThreshold = 4 * time.Hour`) | `'expired'` (`messaging_window_expires_at <= now`).
- `category`: inbox category.
- `q`: sanitized text search (escaped `%`/`_` for `ILIKE`) over indexable columns only: `contacts.name`, `contacts.email`, `contacts.phone`, `conversations.subject` (`messages.body` is excluded in Sprint 2B-2A).

### Additive Inertia & Realtime Payloads (`snake_case`, zero `BIGINT` / secrets)
- **Conversation list items:** add `unread_count`, `ai_paused`, `ai_pause_reason`, `ai_control_state` (`'ai_active' | 'ai_paused' | 'human'`).
- **List props (both `Index` and `Show` via `renderIndex`):**
  - `tab_counts: { open, unassigned, mine, closed }` — computed in a single `COUNT(*) FILTER (WHERE ...)` query over the base filtered scope (`tenant_id`, `inbox_uuids`, `channels`, `category`, `ai_state`, `window`, `q`) **without** applying `tab`.
  - `filtered_total` — count respecting all active filters including `tab` (alias of `pagination.total`).
- **Detail props (`Show` / `selectedUUID != ""` only; omitted on `Index`):**
  - `ai_turn_traces` (bounded to latest 50 turns from `ai_turn_logs`), built with a dedicated handler struct `AITurnTraceProp` using `LEFT JOIN messages` (for `trigger_message_uuid` / `response_message_uuid`) and `LEFT JOIN agents` (for `agent_name`) — **not** `models.AITurnLog.MarshalJSON()`:
    `uuid`, `trigger_message_uuid`, `response_message_uuid`, `agent_name`, `outcome`, `jev_verdict`, `reason`, `retrieval_mode`, `retrieved_chunks` (`item_uuid`, `collection_uuid`, `chunk_index`, `source`, `score`), `retry_count`, `total_tokens`, `total_latency_ms`, `created_at`.
- **Reverb events (via `ws.Broadcaster`, post-COMMIT):**
  - `.message.received` and `.conversation.updated` include `unread_count` set to the **persisted post-COMMIT value** (after `+1` or reset, never the prior value).
  - Exact `UpdatedFields` per operation:

| Operation | `UpdatedFields` |
|---|---|
| `POST /conversations/{uuid}/read` | `["unread_count"]` |
| `POST /conversations/{uuid}/take-control` | `["ai_paused", "ai_paused_at", "ai_pause_reason", "assigned_agent_id", "unread_count"]` |
| `POST /conversations/{uuid}/return-to-ai` | `["ai_paused", "ai_paused_at", "ai_pause_reason", "assigned_agent_id"]` |
| Inactivity closure (`abandoned`) | `["status"]` |
| Human-to-Bot reopen bounce | `["status", "ai_paused", "ai_paused_at", "ai_pause_reason", "assigned_agent_id"]` |
| `StoreMessage` outbound (takeover) | `["ai_paused", "ai_paused_at", "ai_pause_reason", "assigned_agent_id", "unread_count", "last_message_at"]` |

### `E6` Fixed Error Literal
- When `attempts >= OUTBOUND_MAX_RECOVERY_ATTEMPTS`, set `last_error = "delivery failed: processing timeout exceeded"` (constant in `services/outbound_recovery.go`; do not copy original `last_error` or pass through `sanitizeDeliveryError`).

### Security & Redaction
- Never expose `id` (`BIGINT`), `agent_id`, `user_id`, `default_ai_agent_id`, `ai_profile_id`, `encrypted_config`, `encrypted_api_key`, `webhook_secret`, raw vectors, private disk paths, or unsanitized `last_error`.

## 4. Solution architecture

```mermaid
flowchart LR
  S["schedule.Schedule (commands/schedule.go)"] --> J1["CloseAbandonedConversationsJob (EveryTenMinutes)"]
  S --> J2["RecoverStuckOutboundMessagesJob / E6 (EveryMinute)"]
  S --> J3["ReconcileMissedAITurnsJob (EveryMinute)"]

  J1 --> WT["webhook_tenants WHERE is_active = true"]
  J2 --> WT
  J3 --> WT

  WT --> TX["services.WithTenantOnlyTx(ctx, tenantID, ...)"]
  TX --> SKIP["FOR UPDATE SKIP LOCKED + date.Now(ctx)"]
  SKIP --> COMMIT["COMMIT"]
  COMMIT --> POST["Post-COMMIT: ws.Broadcaster / SendOutgoingMessageJob / DispatchAITurn"]

  ING["ProcessIncomingMessageJob / SimulateInbound"] --> BOUNCE["Reopen abandoned/resolved -> Human-to-Bot"]
  BOUNCE --> POST

  UI["HTTP / Inertia (handlers/conversations/)"] --> TX
```

- **Key decisions:**
  1. **Tenant enumeration via `webhook_tenants`:** Periodic jobs read `(tenant_id, tenant_uuid)` from `webhook_tenants WHERE is_active = true` and process each tenant independently inside `services.WithTenantOnlyTx(ctx, tenantID, ...)`. Zero cross-tenant business queries and zero `FORCE RLS` bypasses.
  2. **Deterministic time:** All thresholds (`abandonedAfter`, `processingTimeout`, `reconcileWindow`, `gracePeriod`, `ConversationWindowExpiringThreshold`) and updated timestamps use `date.Now(ctx)` so tests can deterministically advance time with `client.TravelTo(t)`.
  3. **Concurrency safety:** Both `E6` and inactivity closure claim bounded batches using `FOR UPDATE SKIP LOCKED`. Concurrency tests run against a real disposable migrated DB (following `pool_concurrency_test.go`, not `RefreshDatabase`, because `QueueConnection=sync` in tests would mask concurrency).
  4. **Post-COMMIT discipline:** All `ws.Broadcaster` emissions and Redis job dispatches (`SendOutgoingMessageJob`, `ProcessAITurnJob`) execute strictly after transaction commit, propagating errors explicitly (never silenced inside `db.AfterCommit`).
  5. **Idempotent reconciler scope (without `outbox_events`):** Reconciler covers **only** lost post-COMMIT dispatches (absence of any `ai_turn_logs` row for `(tenant_id, trigger_message_id)`). It does **not** retry turns that already wrote `ai_turn_logs` (including `outcome = 'error'`, `skipped_preturn`, `discarded_race`). It uses `AI_RECONCILE_GRACE_SECONDS=120` to stay clear of `ProcessAITurnJob`'s 2-minute `WaitAttachment` retry window, and excludes messages with `status = 'pending'` attachments when `media_policy = 'analyze_with_ai'`.
- **Code patterns to follow:**
  - Resource-oriented handlers in `handlers/conversations/` delegating reusable logic to `services/`.
  - `model.Builder[T]` / `model.Query[T]()` and `*db.Query` (`db.Table(...)`) in `WhereIn`/`WhereExists`.
  - Job registration in `jobs/jobs.go` (`var All = []any{...}`) and schedule registration in `commands/schedule.go`.
  - `ws.Broadcaster` injection with `ws.RecordingBroadcaster` for offline tests.

## 5. Code example
```go
// Illustrative pattern for periodic per-tenant execution (automation, E6, reconciler).
func (j CloseAbandonedConversationsJob) Handle(ctx context.Context) error {
	now := date.Now(ctx)
	tenants, err := services.ListActiveWebhookTenants(ctx)
	if err != nil {
		return err
	}

	var firstErr error
	for _, t := range tenants {
		result, err := services.CloseAbandonedForTenant(ctx, t.TenantID, t.TenantUUID, now)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		// Strictly post-COMMIT: emit via ws.Broadcaster.
		for _, ev := range result.UpdatedEvents {
			if pubErr := broadcast.PublishConversationUpdated(ctx, ev); pubErr != nil && firstErr == nil {
				firstErr = pubErr
			}
		}
	}
	return firstErr
}
```

## 6. Impact on existing specs
| Spec | Impact | Action |
|---|---|---|
| `.sdd/core/specs/DATABASE_RLS.md` | Preserves 19/19 tenant-scoped tables with `ENABLE + FORCE RLS`; adds column + partial indexes in `000190`. | No spec change required; verify invariant post-migrate. |
| `.sdd/core/specs/ENVIRONMENT.md` | Adds 5 automation/resilience env vars to `.env.example` and `config/automation.go`. | Document in `.env.example` during implementation. |
| `.sdd/core/specs/FRONTEND_UI.md` | Zero production UI changes in Sprint 2B-2A; additive props only. | No spec change required. |
| `.sdd/inputs/FOLLOW_UP.md` | `E6` (stuck `processing` outbound recovery) is closed by this feature. | Update `E6` status to resolved once implemented and tested. |

## 7. Acceptance criteria
- [ ] `make migrate` applies `2024_01_01_000190_add_conversation_unread_count_and_automation_indexes.go` cleanly on both `000180` and a fresh DB; 19/19 tenant-scoped tables keep `ENABLE + FORCE ROW LEVEL SECURITY`, 0 improper simple FKs, 0 `SECURITY DEFINER` functions, least-privilege `krm_app`.
- [ ] `unread_count` increments on inbound, resets to `0` on Sofía `sent`/`ask_text`, preserves on `handoff_human`/`fallback_handoff`, and resets to `0` on human `StoreMessage`, `take-control`, and `POST /conversations/{uuid}/read`; exposed in `safeConversation`, `ConversationProp`, `.message.received`, and `.conversation.updated` with the **persisted post-COMMIT value**.
- [ ] Inactivity automation transitions idle `open` conversations past `AUTOMATION_ABANDONED_AFTER_HOURS` (based on `COALESCE(last_message_at, created_at)`, covering `last_message_at IS NULL` and recent `updated_at`) to `abandoned`, creates a system `internal_note`, and emits post-COMMIT via `ws.Broadcaster` isolated per tenant (`WithTenantOnlyTx`).
- [ ] Coordinated B1 reopen on `abandoned` or `resolved` inbound: reuses the **same conversation UUID**, creates no new conversation, sets `status = 'open'`, extends `messaging_window_expires_at >= now + 24h`, clears `ai_paused*`, assigns active `inbox.default_ai_agent_id`, creates system `internal_note`, emits via `ws.Broadcaster`, and enqueues `ProcessAITurnJob` post-COMMIT. All 5 rows of the B3 decision matrix pass.
- [ ] `E6` recovers outbound messages stuck in `processing` past `OUTBOUND_PROCESSING_TIMEOUT_MINUTES`: `attempts < max` → `pending` + re-dispatch post-COMMIT; `attempts >= max` → `failed` with exact `last_error = "delivery failed: processing timeout exceeded"` + `.message.sent` post-COMMIT. Concurrency verified with `FOR UPDATE SKIP LOCKED` on a disposable DB (no double dispatch). `.sdd/inputs/FOLLOW_UP.md` updated marking `E6` resolved.
- [ ] Post-COMMIT reconciler detects an orphaned inbound message (no `ai_turn_logs` row) after `AI_RECONCILE_GRACE_SECONDS` (120s) and within `AI_RECONCILE_WINDOW_MINUTES`, dispatches exactly 1 `ProcessAITurnJob` under `WithTenantOnlyTx`, and dispatches 0 on subsequent runs, outside the window, for `outcome = 'error'`, or when an attachment is `pending` with `media_policy = 'analyze_with_ai'`.
- [ ] Feature tests verify `take-control` (`403` without human agent), `return-to-ai` (`422` if not `open` or no active `default_ai_agent_id`), `read` (JSON + redirect, idempotent), automatic human takeover in `StoreMessage`, `tab = 'unassigned'` with inactive agent (`COALESCE(a.kind, '') <> 'human'`), `tab_counts` computed without `tab`, `filtered_total` matching `pagination.total`, combined filters (`inbox_uuids`, `channels`, `tab`, `ai_state`, `window`, `category`, `q` on indexable fields), `ai_turn_traces` populated with real `trigger_message_uuid`/`response_message_uuid` on `Show` only, and exact `UpdatedFields` per operation.
- [ ] `TestRecordingBroadcasterSnapshotIsolation` asserts deep-copy isolation when mutating nested `updated_fields` (handling `[]any` from JSON round-trip).
- [ ] `grep -rn "ws\.Publish" --include="*.go" . | grep -v "^./ws/" | grep -v "_test.go"` returns **0** matches.
- [ ] `npx vitest run` (`jsdom`, `run_ui: true`, zero Playwright) confirms `Conversations/Index.tsx` and `Inboxes/Index.tsx` render cleanly with the additive props; `git diff --name-only --diff-filter=ACMR -- resources/js/ ':(exclude)*.test.tsx' ':(exclude)*.test.ts'` confirms 0 production edits under `resources/js/**`.
- [ ] CLI gates all exit `0`: `go build ./...`, `go vet ./...`, `make test`, `env -i PATH HOME DATABASE_URL=$DB_TEST_URL go test -count=1 ./...`, `DATABASE_URL=$DB_TEST_URL go test -race ./ws/... ./services/... ./jobs/... ./handlers/...`, `npm run types:check`, `npm run check` (`0 errors`, `0 warnings`), `npm run build`, `npm run build:ssr`, `npx vitest run`.

## 8. Implementation notes
Suggested slicing order:
1. Migration `000190` + `models/conversation.go` (`unread_count` + `safeConversation`) + `config/automation.go` & `.env.example`.
2. `unread_count` business rules in `ProcessIncomingMessageJob`, `SimulateInbound`, and `PersistAITurn` + `conversation/events.go` (`UnreadCount`).
3. `services/automation_inactivity.go` + `jobs/close_abandoned_conversations_job.go` + coordinated B1/B3 Human-to-Bot reopen bounce in `jobs/process_incoming_message.go`.
4. `services/outbound_recovery.go` + `jobs/recover_stuck_outbound_messages_job.go` (`E6`) + update `.sdd/inputs/FOLLOW_UP.md`.
5. `services/ai_turn_reconciler.go` + `jobs/reconcile_missed_ai_turns_job.go`, register all 3 jobs in `jobs/jobs.go` and `commands/schedule.go`.
6. `handlers/conversations/` endpoints (`take-control`, `return-to-ai`, `read`, `StoreMessage` takeover) + `renderIndex` combined filters, `tab_counts`, `filtered_total`, and `AITurnTraceProp`.
7. Ciclo B micro-cleanup (`ws/recording_broadcaster_test.go` nested `updated_fields` assertion + production `ws.Publish*` grep check).
8. Vitest compatibility tests (`jsdom`) + full CLI gate verification.
