---
description: SPRINT 1B — Agents, Inbox, Conversation y Tiempo Real (KRM-Desk)
category: SDD
---

# Feature Plan

## 0. Summary
Implement the multi-tenant messaging core for **KRM-Desk** on **Laravel for Go (`go.laravel.com v0.4.0`)**, **PostgreSQL (RLS)**, **Redis** (queues & presence), and **Reverb** (WebSockets). It introduces `agents` as the unified tenant actor for humans and AI, plus the `inbox`, `conversation`, and `ws` modules and a minimal Inertia + React + TypeScript + Tailwind CSS v4 + shadcn/ui vertical slice for managing inboxes, conversations, and realtime updates with strict tenant isolation.

## 1. Scope
- **In scope:**
  - New RLS-protected tables: `agents`, `inboxes`, `conversations`, `messages` (plus idempotent `agents` backfill in migration and seeders).
  - `services.TenantContext.WithTenantOnlyTx(ctx, tenantID, fn)` for background jobs without `user_id`.
  - `inbox` module: `ChannelDriver` interface & registry (`email`, `livechat`, `whatsapp`, `meta`, `mercadolibre` safe stubs), encryption at rest via `go.laravel.com/crypt` (`APP_KEY` + `APP_PREVIOUS_KEYS`), email address normalization/validation, CRUD + toggle + rotate-secret + soft delete.
  - `conversation` module: queue-backed `ProcessIncomingMessageJob` and `SendOutgoingMessageJob` (explicit `tenant_id` + `tenant_uuid` payloads), atomic `pending -> processing -> sent/failed` transition, idempotent inbound messages (`external_message_id`), internal notes, active human agent check (`403 Forbidden` if missing), domain events (`ConversationCreated`, `ConversationAssigned`, `MessageReceived`, `MessageSent`, `ConversationUpdated`) with empty stub listeners, and `simulate-inbound` endpoint restricted to `local`/`testing`.
  - `ws` module: Reverb private channel authorization in `routes/channels.go`, presence tracking via `POST /presence/heartbeat` and `POST /presence/disconnect` using Redis ZSET with 60–90s TTL expiration, and `CheckAgentOfflineJob` (30s grace period).
  - Frontend vertical slice: TypeScript types (`agent.ts`, `inbox.ts`, `conversation.ts`, barrel `index.ts`), `AppLayout.tsx` nav links (`Dashboard`, `Inboxes`, `Conversations`), `Inboxes/Index`, and unified split-pane `Conversations/Index` served by both `GET /conversations` and `GET /conversations/{uuid}`.
  - `.env.example` updates for Reverb/queue variables if missing.
- **Out of scope (with rationale):**
  - `users` and `tenant_users` schema changes (Sprint 1A stays untouched; not every `tenant_users` member must be an `agent`).
  - `ai_profiles`, `ai_models`, `agent_ai_configs`, `teams`/`team_agents`, or AI columns on `agents` (deferred to Sprint 2 and Wave 3).
  - Real external channel integrations/webhooks/polling goroutines (drivers are safe stubs in Sprint 1B).
  - Playwright / automated browser tests (`run_ui: false`).
  - Modifying `tenants` RLS policies (`tenants_select_membership` stays unchanged; Jobs carry `tenant_uuid` in their payload).
- **Assumptions and dependencies:**
  - `go.laravel.com v0.4.0` provides `go.laravel.com/crypt`, Redis queues, and Reverb broadcasting (`reverb:start`, `BROADCAST_CONNECTION=reverb`).
  - Migrations execute under `DB_MIGRATE_URL` (`krm_migrator`); runtime executes under `krm_app` (`NOBYPASSRLS`); tests use `DB_TEST_URL` and drop privileges with `SET LOCAL ROLE krm_app` for RLS checks.
  - Only `uuid` (e.g., `tenant_uuid`, `inbox_uuid`, `conversation_uuid`, `agent_uuid`) and `slug` are exposed externally; internal `id`, `agent_id`, and `user_id` stay strictly internal.

## 2. Data model
All primary keys `id` use `BIGINT` identity (`table.ID()`). `users` and `tenant_users` are **not** altered.

| Entity | Fields | Relationships & Constraints | Migration |
|---|---|---|---|
| `agents` | `id`, `tenant_id`, `uuid` (UNIQUE), `kind` (`'human' \| 'ai'`), `user_id` (NULL), `display_name`, `is_active` (DEFAULT `TRUE`), `created_at`, `updated_at` | FK `tenant_id -> tenants.id ON DELETE CASCADE`; composite FK `(tenant_id, user_id) -> tenant_users(tenant_id, user_id) ON DELETE CASCADE` (`MATCH SIMPLE`); `CHECK ((kind='human' AND user_id IS NOT NULL) OR (kind='ai' AND user_id IS NULL))`; partial `UNIQUE (tenant_id, user_id) WHERE user_id IS NOT NULL`. | `create_agents_table` (includes idempotent backfill from `tenant_users` using transactional `NO FORCE ROW LEVEL SECURITY` + restore and `ON CONFLICT (tenant_id, user_id) WHERE user_id IS NOT NULL DO NOTHING`) |
| `inboxes` | `id`, `tenant_id`, `uuid` (UNIQUE), `name`, `channel` (`'email' \| 'livechat' \| 'whatsapp' \| 'meta' \| 'mercadolibre'`), `category` (DEFAULT `'general'`), `encrypted_config` (`TEXT`), `webhook_secret` (`TEXT`), `from_address` (NULL), `from_name_template` (NULL), `reply_to_address` (NULL), `is_active` (DEFAULT `TRUE`), `deleted_at` (NULL), `created_at`, `updated_at` | FK `tenant_id -> tenants.id ON DELETE CASCADE`; partial indexes `(tenant_id, category)` and `(tenant_id, channel)` `WHERE deleted_at IS NULL`. | `create_inboxes_table` |
| `conversations` | `id`, `tenant_id`, `uuid` (UNIQUE), `inbox_id`, `contact_id`, `assigned_agent_id` (NULL), `status` (`'open' \| 'abandoned' \| 'resolved'`, DEFAULT `'open'`), `subject` (NULL), `external_thread_id` (NULL), `channel_metadata` (`JSONB` DEFAULT `'{}'`), `last_message_at` (NULL), `created_at`, `updated_at` | FK `tenant_id -> tenants.id ON DELETE CASCADE`; FK `inbox_id -> inboxes.id ON DELETE NO ACTION`; FK `contact_id -> contacts.id ON DELETE NO ACTION` (never `RESTRICT`, so `DELETE FROM tenants` cascades cleanly); FK `assigned_agent_id -> agents.id ON DELETE SET NULL`; indexes `(tenant_id, status, last_message_at DESC)`, partial `(tenant_id, assigned_agent_id) WHERE assigned_agent_id IS NOT NULL`, partial `(tenant_id, inbox_id, external_thread_id) WHERE external_thread_id IS NOT NULL`. | `create_conversations_table` |
| `messages` | `id`, `tenant_id`, `uuid` (UNIQUE), `conversation_id`, `direction` (`'inbound' \| 'outbound' \| 'internal_note'`), `sender_type` (`'contact' \| 'agent' \| 'system'`), `sender_agent_id` (NULL), `body`, `delivery_status` (`'pending' \| 'processing' \| 'sent' \| 'failed'`), `external_message_id` (NULL), `channel_metadata` (`JSONB` DEFAULT `'{}'`), `attempts` (`INT` DEFAULT `0`), `last_error` (NULL), `created_at`, `updated_at` | FK `tenant_id -> tenants.id ON DELETE CASCADE`; FK `conversation_id -> conversations.id ON DELETE CASCADE`; FK `sender_agent_id -> agents.id ON DELETE NO ACTION` (never `RESTRICT`; blocks deleting agents with history while allowing `DELETE FROM tenants` cascade); `CHECK ((sender_type='agent' AND sender_agent_id IS NOT NULL) OR (sender_type IN ('contact','system') AND sender_agent_id IS NULL))`; index `(tenant_id, conversation_id, created_at ASC)`; partial `UNIQUE (tenant_id, conversation_id, external_message_id) WHERE external_message_id IS NOT NULL`. | `create_messages_table` |

- **RLS policies** (all 4 tables): `ENABLE ROW LEVEL SECURITY` + `FORCE ROW LEVEL SECURITY` with explicit policies for `FOR SELECT`, `FOR INSERT WITH CHECK`, `FOR UPDATE USING ... WITH CHECK`, and `FOR DELETE USING` using:
  `tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::bigint`.
- **Seeders:** Update `database/seeders/koiosoft_tenant_seeder.go` and `database/seeders/demo_tenant_seeder.go` to idempotently upsert the admin's `agents (kind = 'human')` row using the same transactional `NO FORCE ROW LEVEL SECURITY` + restore pattern.

## 3. Contracts
- **API / Web Endpoints** (all protected by `auth`, `TenantContextTx`, and CSRF on mutations unless noted):
  - **Inboxes:**
    - `GET /inboxes` — list active/non-deleted tenant inboxes (`deleted_at IS NULL`); never exposes decrypted `encrypted_config` or `webhook_secret`; includes `has_secret` and read-only `webhook_url`: `/webhooks/{channel}/{tenant_uuid}/{inbox_uuid}`.
    - `POST /inboxes` — create inbox (generates `uuid` and encrypted `webhook_secret`). Returns `303` redirect with one-time session flash `revealed_webhook_secret` (never persisted in normal Inertia props).
    - `PUT /inboxes/{uuid}` — update inbox metadata/config (validates/normalizes email fields when `channel = 'email'`). Preserves existing `encrypted_config` when the payload omits `config`.
    - `POST /inboxes/{uuid}/toggle` — toggle `is_active`.
    - `POST /inboxes/{uuid}/rotate-secret` — rotate `webhook_secret` and return `303` redirect with one-time session flash `revealed_webhook_secret`.
    - `DELETE /inboxes/{uuid}` — soft delete (`deleted_at`).
  - **Conversations:**
    - `GET /conversations` — renders `Conversations/Index` with `selected_conversation = null`, filterable by `category`, `status`, and optional `assigned_agent_uuid`. Continues displaying historical conversations belonging to soft-deleted inboxes.
    - `GET /conversations/{uuid}` — renders `Conversations/Index` (unified split-pane) with `selected_conversation` + messages loaded (including historical conversations from soft-deleted inboxes).
    - `POST /conversations` — create manual test conversation using `services.ContactResolver`. Rejects soft-deleted or inactive inboxes. Enqueues/broadcasts `ConversationCreated` **after COMMIT** via `AfterCommit`.
    - `POST /conversations/{uuid}/messages` — requires active human `agents` row for the current user (`403 Forbidden` if absent). Handled cleanly by the message composer UI (via JSON `fetch` or explicit `403` handling) without triggering Inertia's raw error overlay. For outbound: inserts `pending` message and dispatches `SendOutgoingMessageJob` **after COMMIT**. For `internal_note`: inserts `sent` message with `sender_type = 'agent'` and broadcasts **after COMMIT** only to the internal agent channel (no driver dispatch).
    - `POST /conversations/{uuid}/simulate-inbound` — only enabled in `local`/`testing`; dispatches `ProcessIncomingMessageJob` with `sender_type = 'contact'` and `sender_agent_id = NULL`.
    - `POST /conversations/{uuid}/status` — transition status (`open`, `resolved`, `abandoned`).
    - `POST /conversations/{uuid}/typing` — **JSON endpoint** (`200`/`204`, called via `fetch` + CSRF, never Inertia). Requires an active human `agents` row (does not emit without one); emits ephemeral typing event exposing `agent_uuid` and `agent_kind`.
  - **Presence (JSON endpoints, `200`/`204` via `fetch` + CSRF, never Inertia):**
    - `POST /presence/heartbeat` — registers/refreshes `socket_id` in Redis ZSET `tenant:{tenant_id}:agent:{user_id}:sockets` with score `now + 90s` (60–90s TTL), updates `tenant_users.availability = 'online'` and debounced `last_active_at`.
    - `POST /presence/disconnect` — removes `socket_id` from Redis ZSET, purges expired entries, and if none remain active, dispatches `CheckAgentOfflineJob` delayed by `30s`.
- **Reverb Channels (`routes/channels.go`):**
  - Register **without** the `private-` prefix in Go (Laravel/Reverb prepends `private-` on the wire):
    - `channel.Private("tenant.{tenant_uuid}.inboxes", ...)` → wire name `private-tenant.{tenant_uuid}.inboxes`
    - `channel.Private("tenant.{tenant_uuid}.conversation.{conversation_uuid}", ...)` → wire name `private-tenant.{tenant_uuid}.conversation.{conversation_uuid}`
  - Authorization validates active `tenant_users` membership + `tenants.is_active = TRUE` inside `WithUserTx` (non-agent members may subscribe and read). For conversation channels, also verifies the conversation exists inside `WithTenantTx`. Rejects cross-tenant or foreign conversation subscriptions.
- **Jobs (Redis queue):**
  - `ProcessIncomingMessageJob` — payload includes explicit `tenant_id` and `tenant_uuid` (plus inbox/contact/external IDs and message body). Runs DB work inside `WithTenantOnlyTx(ctx, tenantID, ...)`, resolves contact via `ContactResolver` if needed, inserts idempotently, updates `last_message_at`, reopens `abandoned -> open`, then **post-COMMIT** dispatches `MessageReceived` and broadcasts to Reverb.
  - `SendOutgoingMessageJob` — payload includes explicit `tenant_id` and `tenant_uuid` (plus `message_id`). Runs DB work inside `WithTenantOnlyTx`, performs atomic `pending -> processing` update, increments `attempts`, calls `ChannelDriver.Send`, updates to `sent` (or `failed` with sanitized `last_error`), then **post-COMMIT** dispatches `MessageSent` and broadcasts status update to Reverb.
  - `CheckAgentOfflineJob` — payload includes `tenant_id`, `tenant_uuid`, `user_id`, and optional `agent_uuid`. Purges expired sockets from Redis ZSET `tenant:{tenant_id}:agent:{user_id}:sockets`; only if zero active sockets remain, updates `tenant_users.availability = 'offline'` inside `WithTenantTx` and **post-COMMIT** broadcasts availability change (with `agent_uuid` omitted/`null` if user has no `agents` row).
- **Domain Events (with empty stub listeners registered in `listeners.All`):**
  - `ConversationCreated`, `ConversationAssigned`, `MessageReceived`, `MessageSent`, `ConversationUpdated`.
  - External/broadcast payloads expose only `tenant_uuid`, `inbox_uuid`, `conversation_uuid`, `agent_uuid`, and `agent_kind` (`'human' | 'ai'`).
- **Errors:**
  - `403 Forbidden` when a `tenant_users` member without an active human `agents` row calls `POST /conversations/{uuid}/messages`.
  - `404 Not Found` for cross-tenant or non-existent UUIDs.
  - `422 Unprocessable Entity` for invalid channel, email format, or status transitions.
  - Sanitized `last_error` on `messages` when a channel driver fails (no secrets leaked).

## 4. Solution architecture
```mermaid
flowchart LR
  UI["Inertia React UI<br/>(Inboxes / Split-Pane Conversations)"] -->|HTTP + CSRF| H["Handlers<br/>(inboxes, conversations, presence)"]
  H -->|WithTenantTx| DB[("PostgreSQL (RLS)<br/>agents, inboxes, conversations, messages")]
  H -->|Enqueue w/ tenant_id + tenant_uuid| Q[("Redis Queue")]
  H -->|ZSET socket TTL 60-90s| R[("Redis Presence")]
  Q --> J["Jobs<br/>(ProcessIncoming / SendOutgoing / CheckAgentOffline)"]
  J -->|WithTenantOnlyTx| DB
  J -->|Send| D["ChannelDriver Registry<br/>(5 safe stubs)"]
  J -->|Post-COMMIT broadcast| WS["Reverb WebSockets<br/>(private-tenant.{uuid}.*)"]
  WS -->|Live events| UI
```
- **Decisions:**
  1. Reuse `go.laravel.com/crypt` directly for `encrypted_config` and `webhook_secret` (`APP_KEY` + `APP_PREVIOUS_KEYS` rotation).
  2. Register Reverb channels in `routes/channels.go` **without** the `private-` prefix so wire names are `private-tenant.{tenant_uuid}.inboxes` and `private-tenant.{tenant_uuid}.conversation.{conversation_uuid}`.
  3. Presence uses `POST /presence/heartbeat` + `POST /presence/disconnect` backed by a Redis ZSET (`tenant:{tenant_id}:agent:{user_id}:sockets`) with per-socket expiration (60–90s), purging expired sockets before evaluating offline state so abrupt tab closes recover automatically.
  4. Add `TenantContext.WithTenantOnlyTx(ctx, tenantID, fn)` for jobs without `user_id`, carry `tenant_uuid` alongside `tenant_id` in job payloads (no RLS change on `tenants`), and run job enqueues + Reverb broadcasts **after COMMIT** — both in Jobs and in HTTP handlers under `middleware.TenantContextTx` (using the framework's `AfterCommit` if available in `v0.4.0`, or an `AfterCommit(ctx, fn)` helper on `services.TenantContext`).
  5. Use a unified **split-pane (Master-Detail)** `Conversations/Index` page served by both `GET /conversations` (`selected_conversation = null`) and `GET /conversations/{uuid}` (`selected_conversation` loaded). Desktop keeps the list and Reverb subscriptions mounted while switching threads; mobile (`< lg`) switches between list and full-screen thread with a back link to `/conversations`.
- **Code patterns to follow:**
  - Resource-oriented lean handlers under `handlers/` (sub-resource packages for non-CRUD verbs if needed).
  - Canonical TypeScript types in `resources/js/types/{agent,inbox,conversation}.ts` with `snake_case` payload keys, re-exported from `resources/js/types/index.ts`.
  - Semantic CSS custom properties / shadcn/ui primitives for all UI elements (no hardcoded brand colors).
  - Register all jobs in `jobs.All` and all listeners in `listeners.All`.

## 5. Code example
```go
// services/tenant_context.go — addition for background jobs without user_id
func (TenantContext) WithTenantOnlyTx(ctx context.Context, tenantID int64, fn func(txCtx context.Context) error) error {
	if fn == nil {
		return errors.New("tenant context: fn is required")
	}

	return db.Transaction(ctx, func(txCtx context.Context) error {
		if err := setLocalSetting(txCtx, tenantSettingKey, tenantID); err != nil {
			return err
		}

		return fn(txCtx)
	})
}

// routes/channels.go — omit "private-" prefix; Reverb prepends it on the wire
channel.Private("tenant.{tenant_uuid}.inboxes", authorizeTenantInboxes)
channel.Private("tenant.{tenant_uuid}.conversation.{conversation_uuid}", authorizeTenantConversation)
```

## 6. Impact on existing specs
| Spec | Impact | Action |
|---|---|---|
| `.sdd/core/specs/DATABASE_RLS.md` | Extends RLS enforcement to `agents`, `inboxes`, `conversations`, `messages` while keeping `tenants` unchanged. | No breaking change; document new RLS tables if needed in post-sprint spec update. |
| `.sdd/core/specs/ENVIRONMENT.md` | Adds Reverb / broadcast environment variables (`BROADCAST_CONNECTION`, `REVERB_*`) to `.env.example`. | Ensure `.env.example` documents safe placeholders. |
| `.sdd/core/specs/FRONTEND_UI.md` | Adds `Inboxes/Index` and split-pane `Conversations/Index` using existing shadcn/ui + semantic token conventions. | No spec change required. |

## 7. Acceptance criteria
- [ ] RLS isolation tests (`SET LOCAL ROLE krm_app`, including `INSERT` without explicit `id`) prove Tenant #2 cannot read, insert, update, or delete Tenant #1 rows in `agents`, `inboxes`, `conversations`, or `messages`.
- [ ] Integrity tests verify composite FK `(tenant_id, user_id)` on `agents`, `CHECK` constraints on `agents` and `messages` (rejecting `'ai'` as `sender_type`, invalid `kind`/`user_id` pairs, and `sender_type='agent'` without `sender_agent_id`), partial unique index on `(tenant_id, user_id)`, and `ON DELETE NO ACTION` on `messages.sender_agent_id` blocking agent deletion with history while allowing `DELETE FROM tenants` cascade.
- [ ] Migration backfill and seeders (`koiosoft_tenant_seeder.go`, `demo_tenant_seeder.go`) create `agents (kind = 'human')` idempotently with no duplicates on re-run.
- [ ] `inbox` tests verify `go.laravel.com/crypt` encryption/decryption (including `APP_PREVIOUS_KEYS`), no exposure of `encrypted_config`/`webhook_secret` in Inertia responses, email normalization/validation, rejection of unknown channels, all 5 channel constants registered, toggle, rotate-secret, and soft delete.
- [ ] Queue/job tests verify `ProcessIncomingMessageJob` and `SendOutgoingMessageJob` run under `WithTenantOnlyTx` with explicit `tenant_id` + `tenant_uuid`, enforce `external_message_id` idempotency, prevent double send (`pending -> processing -> sent`), reopen `abandoned -> open`, persist sanitized `last_error` on failure, and return `403 Forbidden` when a non-agent member attempts `POST /conversations/{uuid}/messages`.
- [ ] Reverb & presence tests verify authorization on `tenant.{tenant_uuid}.inboxes` and `tenant.{tenant_uuid}.conversation.{conversation_uuid}` (including read access for non-agent members), rejection of cross-tenant/foreign subscriptions, Redis ZSET TTL purge + `CheckAgentOfflineJob` 30s grace behavior, and no leakage of internal `id`, `agent_id`, or `user_id` in Inertia or broadcast payloads.
- [ ] `go build ./...`, `go vet ./...`, `make test`, `npm run types:check`, `npm run check`, `npm run build`, and `npm run build:ssr` all exit `0`.

### Local Handoff (required in closing summary)
- **New `.env.example` variables to copy to `.env`:** `BROADCAST_CONNECTION`, `REVERB_*` (`REVERB_APP_ID`, `REVERB_APP_KEY`, `REVERB_APP_SECRET`, `REVERB_HOST`, `REVERB_PORT`, `REVERB_SCHEME`), and `VITE_REVERB_*` for the browser client.
- **Exact local commands:**
  - `make migrate` (applies migrations including idempotent `agents` backfill)
  - `make seed` and `make seed SEEDER=demo` (if needed)
  - Queue worker command (e.g. `go run . queue:work` / `laravel queue:work`)
  - Reverb server command (`go run . reverb:start` / `laravel reverb:start`)
- **Manual verification (`KOIOSOFT` & `DEMO Tenant`):** Create an encrypted inbox and a conversation in `KOIOSOFT`, switch to `DEMO Tenant` via `TenantSwitcher` and confirm it is not visible, send an outbound message processed by the queue worker, and verify the agent kind badge and live Reverb updates.

## 8. Implementation notes
Suggested slicing order:
1. Database migrations (`agents`, `inboxes`, `conversations`, `messages` + RLS + backfill) & seeder updates.
2. `services.TenantContext.WithTenantOnlyTx`, models (`Agent`, `Inbox`, `Conversation`, `Message`), and `inbox` channel registry + `crypt` helper.
3. Domain events/stub listeners, jobs (`ProcessIncomingMessageJob`, `SendOutgoingMessageJob`, `CheckAgentOfflineJob`), and Redis ZSET presence helper.
4. Handlers, routes (`routes/web.go`, `routes/channels.go`), and `.env.example` Reverb keys.
5. Frontend types, `AppLayout.tsx` nav, `Inboxes/Index`, and split-pane `Conversations/Index` with Reverb subscriptions.
6. Feature/RLS/unit test suite and full quality gate verification.
