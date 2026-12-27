---
description: Feature plan — Ciclo A of KRM-Desk: Hardening Sprint 2B-1 close-out plus full multi-tenant integrity hardening (composite composite FKs across the ERD, 23503/R4 verification, sanitization & SSRF hardening, JEV/pretur logic fixes, seeder 25P02 fix, test hygiene). Single plan, 4 blocks, grouped cohesively by module/file.
category: SDD
run_ui: true
---

# Feature Plan — Ciclo A: Hardening Sprint 2B-1 + Blindaje Completo de FKs/RLS (KRM-Desk)

## 0. Summary

Ciclo A closes every real finding confirmed by the 3-pass audit over Sprint 2B-1 (`FEATURE-2026-12-26-163435`) and hardens multi-tenant integrity in PostgreSQL (`ADR PR-4`) from 13 remaining simple FKs to composite `(tenant_id, <col>)` foreign keys across the whole tenant-scoped ERD. It is a **backend-only Go + PostgreSQL migration + seeder + tests** cycle (`run_ui: true` is retained for **regression verification only** — see §7.4; `resources/js/**` production code is untouched). The value is a machine-enforced guarantee that no cross-tenant reference can exist at the storage layer, plus the removal of secret-leak paths, latent logic bugs, and test-suite blind spots that would otherwise propagate into Ciclo B.

**Source of truth:** `.sdd/inputs/REQUIREMENTS.md` and `.sdd/core/*` only. All other `.sdd/inputs/*` files (notably `FOLLOW_UP.md`, which tracks `E6` reserved for Sprint 2B-2) are **explicitly ignored** for Ciclo A.

## 1. Scope

### 1.1 In scope

- **Block 1 — Multi-tenant integrity (blocking, legal):**
  - Forward-only migration `2024_01_01_000160_enforce_composite_tenant_foreign_keys` that guarantees `UNIQUE (tenant_id, id)` on every tenant-scoped parent and replaces the **13 remaining simple FKs** with composite `(tenant_id, <col>)` FKs.
  - Negative FK test battery isolated per **independent transaction**, asserting **`SQLSTATE 23503`** (fixing the `25P02` false green in `ai_profile_agent_config_persistence_test.go`), covering all 13 relations.
  - `R4` query-plan verification via `EXPLAIN (ANALYZE, BUFFERS)` under `SET LOCAL ROLE krm_app` on `conversations`, `messages`, `attachments`, `inboxes`.
- **Block 2 — Security & leak prevention:**
  - `models.SanitizeAITurnLogError` hardening (`Cookie`/`Set-Cookie`, depth-based HTML scanner, `[REDACTED]]` fix).
  - `LogValue()` + `Format()` on `AIProviderSnapshot`, `AIModelSnapshot`, `AIPreTurnSnapshot`.
  - 6 RFC 6890 ranges closed in `llm/ssrf.go`.
  - Safe upper ceiling for `req.TimeoutMS` in `llm/openai_compatible.go`.
- **Block 3 — Logic, telemetry & seeder bugs:**
  - Preserve `TotalTokens` in `JEVSupervisionResult.ApplyToTurnLog`; reject duplicate/uppercase JSON keys in `ParseJEVVerdict`.
  - Decouple `collectCurrentTurnAttachments` from `history_limit` via a dedicated query anchored to `triggerMsg`.
  - Remove the dead `RequestAIPause` field across 3 layers.
  - Fix `25P02` masking in `lookupKoiosoftTenant` and make WhatsApp inbox linking optional in the seeder.
- **Block 4 — Cleanup & test coverage:**
  - `llm/driver.go` (`ErrDriverNotConfigured`, `built.Driver() != driverName` guard, test rename) and `jobs/process_ai_turn_job.go` (redundant `if fallback != nil`).
  - `ResponseFormatJSONSchema` full round-trip test, raw `jobs.payload` deserialization test, `t.Setenv("APP_ENV", "testing")` in the ~11 loopback allowlist tests.
- **Local Handoff** at close (migration + seeder + SQL smoke checks in `krm_desk`).

### 1.2 Out of scope (with rationale)

| Excluded | Rationale |
|---|---|
| Ciclo B: `Broadcaster` over `ws/broadcast.go` (`ADR PR-3`), `PR-1` residual channel comparisons in `models/inbox.go`, `PR-2` evaluation of `application/ProcessInboundMessage` | Sequenced to Ciclo B after Ciclo A closes. |
| Sprint 2B-2: `automation` core engine, `E6` recovery, periodic post-COMMIT reconciler using `ai_turn_logs` as append-only witness (`WithTenantOnlyTx` per tenant, ~15 min window, no `outbox_events`), `PR-7` (`Conversations/Index.tsx` modular refactor + 8 `vp check` warnings) | Reserved for Sprint 2B-2; `FOLLOW_UP.md` is deliberately ignored. |
| Sprint 3+: `PR-8` (`Inboxes/Index.tsx` + `lib/realtime.ts`), Meta/MercadoLibre channels, own widget, RBAC, AI CRUD UI, S3 driver | Explicitly later sprints. |
| Definitively discarded: hexagonal rewrite, `PR-5` (`contact_resolver` without ORM), `PR-6` (moving `TenantContext`/`local_media_storage` to `infra/`), `Location` follow-up on `llm/ssrf.go` redirect errors | Confirmed N/A or withdrawn in audit. |
| Frontend production edits under `resources/js/**`, Playwright/Cypress/Puppeteer/headless browsers | `run_ui: true` is bounded to `vitest` + `jsdom` + `@testing-library/react` regression assertions only (§7.4). |
| New screens / HTML-Tailwind prototypes (`TAIHTO_FLAST`, tier 0) | Not applicable: no new UI is being designed; nothing to parse. |

### 1.3 Assumptions and dependencies

| # | Assumption / dependency | Verification in plan |
|---|---|---|
| A1 | Latest migration is `2024_01_01_000150_create_ai_tables`; `000160` applies on top and on a fresh DB. | Confirmed: `database/migrations/migrations.go` currently ends at `000150`. |
| A2 | **SQLSTATE must remain `23503` after the swap.** The existing composite FKs in `000150` (`ai_models_tenant_provider_foreign`, `agent_ai_configs_tenant_agent_foreign`, `ai_turn_logs_tenant_agent_foreign`, …) and the 13 target FKs are `MATCH SIMPLE`. `MATCH SIMPLE` with a NOT NULL child column still raises FK violation `23503`; do **not** use `MATCH FULL` (that would raise `23514`/`23503` differently and break the guard tests). | §3.2 — omit `MATCH SIMPLE` clause (default) or write it explicitly, never `MATCH FULL`. |
| A3 | `agents` already has `UNIQUE (tenant_id, id)` from `000140`; `ai_providers`, `ai_models`, `ai_profiles` already carry theirs from `000150`. | `000160` creates the missing ones **idempotently** via `pg_constraint` guards. |
| A4 | `ON DELETE SET NULL (<col>)` syntax (PG15+) is available: env is PostgreSQL 16 / 18.3 and `000150` already uses it (`ai_turn_logs_tenant_agent_foreign`). | §3.2 — use the same syntax for the 5 nullable composite FKs. |
| A5 | In the test DB (`krm_desk_test_N`) the ephemeral database is created by `laraveltest` **without** running `docker/postgres/init.sql`, so `krm_app` has no grants there. Tests must grant DML to `krm_app` inside the test (existing pattern in `tests/feature/inboxes_test.go` and `pool_concurrency_test.go`), never `BYPASSRLS` or DDL. | §3.2 / §3.3. |
| A6 | `database/migrations/create_webhook_routing_indexes.go` and `create_attachments.go` are registered under names `2024_01_01_000120` / `2024_01_01_000130` in `migrations.go`; no `000160` name collision. | Confirmed by reading `migrations.go`. |
| A7 | Frontend toolchain already installed: `npm run types:check`, `npm run check`, `npm run build`, `npm run build:ssr`, `npx vitest run` (jsdom + `@testing-library/react`). | §7.4 gate. |

---

## 2. Data model

### 2.1 New / changed constraints (migration `000160`)

| Entity (child) | Constraint | Definition | Relationships | Migration |
|---|---|---|---|---|
| `ai_turn_logs` | `ai_turn_logs_tenant_conversation_foreign` | `(tenant_id, conversation_id) REFERENCES conversations (tenant_id, id) ON DELETE CASCADE` | replaces `ai_turn_logs_conversation_id_foreign` | `000160` |
| `ai_turn_logs` | `ai_turn_logs_tenant_trigger_message_foreign` | `(tenant_id, trigger_message_id) REFERENCES messages (tenant_id, id) ON DELETE SET NULL (trigger_message_id)` | replaces `ai_turn_logs_trigger_message_id_foreign` | `000160` |
| `ai_turn_logs` | `ai_turn_logs_tenant_response_message_foreign` | `(tenant_id, response_message_id) REFERENCES messages (tenant_id, id) ON DELETE SET NULL (response_message_id)` | replaces `ai_turn_logs_response_message_id_foreign` | `000160` |
| `inboxes` | `inboxes_tenant_default_ai_agent_foreign` | `(tenant_id, default_ai_agent_id) REFERENCES agents (tenant_id, id) ON DELETE SET NULL (default_ai_agent_id)` | replaces `inboxes_default_ai_agent_id_foreign` | `000160` |
| `attachments` | `attachments_tenant_conversation_foreign` | `(tenant_id, conversation_id) REFERENCES conversations (tenant_id, id) ON DELETE CASCADE` | replaces `attachments_conversation_id_foreign` | `000160` |
| `attachments` | `attachments_tenant_message_foreign` | `(tenant_id, message_id) REFERENCES messages (tenant_id, id) ON DELETE CASCADE` | replaces `attachments_message_id_foreign` | `000160` |
| `conversations` | `conversations_tenant_assigned_agent_foreign` | `(tenant_id, assigned_agent_id) REFERENCES agents (tenant_id, id) ON DELETE SET NULL (assigned_agent_id)` | replaces `conversations_assigned_agent_id_foreign` | `000160` |
| `conversations` | `conversations_tenant_contact_foreign` | `(tenant_id, contact_id) REFERENCES contacts (tenant_id, id) ON DELETE NO ACTION` | replaces `conversations_contact_id_foreign` | `000160` |
| `conversations` | `conversations_tenant_inbox_foreign` | `(tenant_id, inbox_id) REFERENCES inboxes (tenant_id, id) ON DELETE NO ACTION` | replaces `conversations_inbox_id_foreign` | `000160` |
| `messages` | `messages_tenant_conversation_foreign` | `(tenant_id, conversation_id) REFERENCES conversations (tenant_id, id) ON DELETE CASCADE` | replaces `messages_conversation_id_foreign` | `000160` |
| `messages` | `messages_tenant_sender_agent_foreign` | `(tenant_id, sender_agent_id) REFERENCES agents (tenant_id, id) ON DELETE NO ACTION` | replaces `messages_sender_agent_id_foreign` | `000160` |
| `contact_notes` | `contact_notes_tenant_contact_foreign` | `(tenant_id, contact_id) REFERENCES contacts (tenant_id, id) ON DELETE CASCADE` | replaces `contact_notes_contact_id_foreign` | `000160` |
| `visitors` | `visitors_tenant_contact_foreign` | `(tenant_id, contact_id) REFERENCES contacts (tenant_id, id) ON DELETE SET NULL (contact_id)` | replaces `visitors_contact_id_foreign` | `000160` |

**Deltas for the idempotent guard set** (to add only when missing, checked via `pg_constraint`):

| Parent table | Constraint to add if missing |
|---|---|
| `inboxes` | `inboxes_tenant_id_id_unique UNIQUE (tenant_id, id)` |
| `contacts` | `contacts_tenant_id_id_unique UNIQUE (tenant_id, id)` |
| `conversations` | `conversations_tenant_id_id_unique UNIQUE (tenant_id, id)` |
| `messages` | `messages_tenant_id_id_unique UNIQUE (tenant_id, id)` |
| `agents` | already present from `000140` → verify existence, **do not** recreate |

### 2.2 Index decisions (R4, deterministic — no duplicates)

Existing indexes were audited across migrations `000010`–`000150`. **Three of the four hot-query shapes already have a covering index; only the `messages` hot query needs a new one.**

| Hot query (REQUIREMENTS §3.3) | Existing index | Verdict |
|---|---|---|
| `conversations (tenant_id, status) ORDER BY last_message_at DESC` | `conversations_tenant_id_status_last_message_at_index` (`000090`, exactly `(tenant_id, status, last_message_at DESC)`) | **No new index** |
| `inboxes (tenant_id, deleted_at IS NULL / channel)` | `inboxes_tenant_id_channel_index` (`000080`, `(tenant_id, channel) WHERE deleted_at IS NULL`) + `inboxes_tenant_id_category_index` | **No new index** |
| `attachments (tenant_id, message_id)` and `(tenant_id, conversation_id)` | `attachments_tenant_id_message_id_index` and `attachments_tenant_id_conversation_id_created_at_index` (`create_attachments.go`) | **No new index** |
| `messages (tenant_id, conversation_id) ORDER BY created_at DESC, id DESC` | `messages_tenant_id_conversation_id_created_at_index` (`000100`) is `ASC` only | **Add** `messages_tenant_id_conversation_id_created_at_id_index` = `CREATE INDEX IF NOT EXISTS messages_tenant_id_conversation_id_created_at_id_index ON messages (tenant_id, conversation_id, created_at DESC, id DESC)` in `000160` |

All index DDL in `000160` uses `CREATE INDEX IF NOT EXISTS` so a re-run is a no-op.

### 2.3 Post-migration catalog invariants

- **0 single-column FKs** between tenant-scoped tables, excluding only `tenant_id -> tenants(id)` and `contact_notes.author_user_id -> users(id)` (global table).
- All 15 tenant-scoped tables keep `relrowsecurity = true` and `relforcerowsecurity = true`.
- **0 `SECURITY DEFINER`** functions in `public` and non-system schemas (`pg_proc`).
- `krm_app` retains `NOSUPERUSER`, `NOCREATEDB`, `NOCREATEROLE`, `NOBYPASSRLS`, no `CREATE` in `public`.
- `agents_tenant_user_foreign` is **not** modified.
- `conversations.inbox_id`, `conversations.contact_id`, `messages.sender_agent_id` stay `ON DELETE NO ACTION` (**never** `RESTRICT`) so `DELETE FROM tenants` still cascades.

---

## 3. Contracts

### 3.1 Migration / schema contract

- File: `database/migrations/2024_01_01_000160_enforce_composite_tenant_foreign_keys.go`, function `enforceCompositeTenantForeignKeys(ctx context.Context) error`, registered in `database/migrations/migrations.go` as
  `{Name: "2024_01_01_000160_enforce_composite_tenant_foreign_keys", Run: enforceCompositeTenantForeignKeys}`.
- Forward-only, no destructive rollback logic, idempotent guards via `pg_constraint` / `pg_indexes` lookups.
- Statement order: (1) add missing `UNIQUE (tenant_id, id)`; (2) drop the 13 legacy simple FKs; (3) add the 13 composite FKs; (4) `CREATE INDEX IF NOT EXISTS` for the single missing index.

### 3.2 Function signatures (no public API change)

| Signature | Change |
|---|---|
| `models.SanitizeAITurnLogError(raw string) *string` | behaviour hardens (cookies, nested/truncated HTML, no `[REDACTED]]`); signature unchanged |
| `(*services.AIProviderSnapshot) LogValue() slog.Value`, `Format(f fmt.State, verb rune)` | **new** methods |
| `(*services.AIModelSnapshot) LogValue() slog.Value`, `Format(f fmt.State, verb rune)` | **new** methods |
| `(*services.AIPreTurnSnapshot) LogValue() slog.Value`, `Format(f fmt.State, verb rune)` | **new** methods |
| `llm.maxTimeoutMS` (unexported const) | **new**, `= 600_000` |
| `services.JEVSupervisionResult.ApplyToTurnLog(entry *models.AITurnLog)` | `TotalTokens` composition fixed; signature unchanged |
| `services.ParseJEVVerdict(raw string) (ParsedJEVVerdict, error)` | stricter duplicate/uppercase key rejection; signature unchanged |
| `services.collectCurrentTurnAttachments(...)` | unexported; gains a dedicated DB-backed fetch anchored to `triggerMsg`, no longer derived from the `history_limit` window |
| `AIPreTurnResult.RequestAIPause`, `JEVSupervisionResult.RequestAIPause`, `AITurnPersistenceInput.RequestAIPause` | **removed** (3 layers) |
| `llm.DriverWithClient` | validates `built.Driver() == driverName`, returns a descriptive typed error on mismatch |
| `llm.ErrDriverNotConfigured` | **removed** |

### 3.3 Errors contract

| Error source | Contract |
|---|---|
| Cross-tenant insert on any of the 13 composite FKs | PostgreSQL `SQLSTATE 23503` (`foreign_key_violation`) — a `25P02` result must **fail** the test, never pass it |
| `*req.TimeoutMS > maxTimeoutMS` (and overflow values e.g. `4611686018427387903`) | `invalidRequestErr` sanitized validation error; **no** negative `context.WithTimeout` deadline, **no** HTTP call |
| `built.Driver() != driverName` | descriptive/typed error returned instead of a mismatched driver |
| `ParseJEVVerdict` with duplicate or case-colliding keys (`{"verdict":"HANDOFF_HUMAN","verdict":"APPROVE"}`, `{"Verdict":"HANDOFF_HUMAN","verdict":"APPROVE"}`) | routed to parse failure / safe fallback (`jev_fallback_action`) |
| `lookupKoiosoftTenant` on SQL error | returns the **real** wrapped error `fmt.Errorf("koiosoft ai seeder: lookup koiosoft tenant: %w", lookupErr)`; `sql.ErrNoRows` keeps `koiosoft tenant not found`; **never** `25P02` from an aborted tx |
| Seeder with 0 active WhatsApp inboxes | **non-blocking**: `slog.Warn` notice, seeder still completes the idempotent UPSERT of provider/model/profile/agent `Sofía`/`agent_ai_configs` |
| `llm.isPublicDestinationAddr` on the 6 RFC 6890 ranges | destination rejected (both literal IP and DNS-resolved) |

---

## 4. Solution architecture

```mermaid
flowchart LR
  subgraph DB["PostgreSQL 16 / 18.3"]
    M[("migration 000160<br/>13 composite FKs<br/>UNIQUE (tenant_id, id)<br/>messages DESC index")]
    RLS["RLS: 15/15 tables<br/>ENABLE + FORCE"]
  end

  subgraph VER["Verification (tests/feature)"]
    T23503["23503 battery<br/>13 FKs x independent tx<br/>SET LOCAL ROLE krm_app"]
    TR4["R4 EXPLAIN (ANALYZE, BUFFERS)<br/>2-3 tenants + ANALYZE"]
    TCONST["pg_constraint catalog<br/>0 simple FKs left"]
  end

  subgraph SEC["Hardening (models / llm)"]
    SAN["SanitizeAITurnLogError<br/>cookie + HTML depth + [REDACTED]]"]
    SNAP["*Snapshot LogValue / Format"]
    SSRF["ssrf.go: 6 RFC 6890 ranges"]
    TO["openai_compatible.go<br/>maxTimeoutMS ceiling"]
  end

  subgraph LOGIC["Logic (services / seeder)"]
    JEV["ApplyToTurnLog TotalTokens<br/>ParseJEVVerdict strict keys"]
    ATT["collectCurrentTurnAttachments<br/>decoupled from history_limit"]
    PAUSE["RequestAIPause removed (3 layers)"]
    SEED["koiosoft_ai_seeder<br/>lookupErr before FORCE RLS<br/>optional whatsapp inbox"]
  end

  subgraph UI["UI regression (run_ui: true, bounded)"]
    VIT["npx vitest run (jsdom)<br/>Inboxes/Index, Conversations/Index"]
    PROP["Inertia prop contract<br/>GET /inboxes, /conversations/{uuid}"]
  end

  M --> VER
  RLS --> R4
  M --> UI
  SEC --> VER
  LOGIC --> UI
```

### 4.1 Decisions

| # | Decision | Rationale |
|---|---|---|
| D1 | One migration `000160` performing all 13 FK swaps + missing `UNIQUE (tenant_id, id)` + the single missing index, gated by `pg_constraint`/`pg_indexes` existence checks. | Single forward-only artifact; idempotent re-run; no backtracking on `000160` later. |
| D2 | `MATCH SIMPLE` (default) on every composite FK — never `MATCH FULL`. | Keeps `SQLSTATE 23503` as the observable contract for the negative battery (A2). |
| D3 | `ON DELETE SET NULL (<col>)` on the 5 nullable composite FKs, so `tenant_id` is **never** nulled. | PG15+ syntax; already used by `000150`; avoids making `tenant_id` nullable-by-accident and preserves RLS reachability. |
| D4 | `ON DELETE NO ACTION` (never `RESTRICT`) on `conversations.inbox_id`, `conversations.contact_id`, `messages.sender_agent_id`. | `RESTRICT` would break `DELETE FROM tenants` cascade. |
| D5 | The R4 `EXPLAIN` assertion accepts `Index Scan` / `Index Only Scan` / `Bitmap Index Scan` and fails on `Seq Scan`. | Planner statistics on small fixture sets are noisy; only a heap scan signals a missing index. |
| D6 | Negative FK tests each run in their **own independent transaction** and assert `SQLSTATE 23503`. | Fixes the `25P02` false positive (`ai_profile_agent_config_persistence_test.go:386-403`) where reusing an aborted tx made the error look like a FK violation. |
| D7 | Tests grant DML to `krm_app` **inside the test** in the ephemeral DB (no `BYPASSRLS`, no DDL). | `laraveltest` creates ephemeral databases without `docker/postgres/init.sql`; existing pattern in `tests/feature/inboxes_test.go` and `pool_concurrency_test.go`. |
| D8 | `collectCurrentTurnAttachments` becomes a dedicated query anchored to `triggerMsg`: lower bound = last `outbound` message strictly before `(triggerMsg.CreatedAt, triggerMsg.ID)` (or conversation start), then all `inbound` messages up to and including the trigger. | `history_limit` must only bound the conversational history sent to the LLM prompt, never media-policy evaluation. |
| D9 | `TotalTokens` composition = `max(primaryPrompt+primaryCompletion, existingPrimaryTotal) + decisionTotalTokens`. | Preserves the primary provider's aggregate `usage.total_tokens` when it omits `prompt_tokens`/`completion_tokens` (`0/0`). |
| D10 | HTML redaction becomes a **depth-based structural scanner** analogous to `redactAITurnLogJSONPayloads`. | A regex cannot consume nested/unclosed fragments without leaving `</div></div>` residue. |
| D11 | `lookupKoiosoftTenant` returns on `lookupErr != nil` **before** issuing `ALTER TABLE tenants FORCE ROW LEVEL SECURITY`, letting the transaction `ROLLBACK` restore it. | Avoids `25P02` on an aborted transaction while keeping `tenants.relforcerowsecurity = true` guaranteed. |
| D12 | WhatsApp inbox linking in the seeder is optional (warn, don't abort); `make seed SEEDER=koiosoft-ai` must succeed with 0 active WhatsApp inboxes. | Local `krm_desk` may legitimately have no WhatsApp inbox. |
| D13 | `run_ui: true` is retained for **regression verification only**, restricted to `npx vitest run` (jsdom + `@testing-library/react`) and Go Inertia prop-contract checks in `make test`. No `resources/js/**` production edits; test files only if a regression assertion is needed. | Verifies that nullable FK changes (`ON DELETE SET NULL (<col>)`) do not break existing UI flows (e.g. `assigned_agent: null` after agent deletion). |
| D14 | `TAIHTO_FLAST` (UI prototype tier 0) is **not applicable**. | No new screen is being designed; there is no `code.html` prototype to parse. |
| D15 | Playwright / Cypress / Puppeteer / headless browsers are prohibited. | Not installed; out of the bounded UI gate. |

### 4.2 Code patterns to follow

| Pattern | Where it already lives |
|---|---|
| Migration `statements := []string{...}` + `db.Exec` loop, RLS `ENABLE` + `FORCE` + tenant policies per table | `database/migrations/2024_01_01_000150_create_ai_tables.go`, `...000080_create_inboxes_table.go` |
| Composite FK with `MATCH SIMPLE ON DELETE SET NULL (<col>)` | `ai_turn_logs_tenant_agent_foreign` (`000150:133`) |
| Idempotent DDL guarded by catalog lookup | `000030`, `000110`, `000140` (`if _, err := db.Exec(...)` with `IF NOT EXISTS`/planner checks) |
| Secret redaction + `[REDACTED]` conventions and ordered `regexp` chain | `models/ai_turn_log.go:46-55, 175-186`; `redactAITurnLogJSONPayloads` (:200) |
| `LogValue()` / `Format()` redaction convention | `models.AIProvider` |
| Tenant-scoped queries via `model.Query[T]()` / `model.Create`, `WhereIn` through `*db.Query` | `services/ai_preturn.go:508-537` |
| Ephemeral-DB `krm_app` grant helper for RLS tests | `tests/feature/inboxes_test.go`, `pool_concurrency_test.go` |
| Offline tests: `httptest.Server`, fake drivers/queues, no `FlushDB` on Redis DB 0 | `llm/openai_compatible_test.go`, `tests/feature/*` |
| Skill references | `.agents/skills/database-and-models`, `writing-laravel-go-apps`, `queues-and-workflows`, `testing-laravel-go-apps` |

---

## 5. Code example

Illustrative shape of the migration (not a full file — the implementer expands all 13 statements):

```go
// database/migrations/2024_01_01_000160_enforce_composite_tenant_foreign_keys.go
func enforceCompositeTenantForeignKeys(ctx context.Context) error {
	// 1) Idempotent UNIQUE (tenant_id, id) on every tenant-scoped parent that lacks it.
	uniques := []struct{ table, name string }{
		{"inboxes", "inboxes_tenant_id_id_unique"},
		{"contacts", "contacts_tenant_id_id_unique"},
		{"conversations", "conversations_tenant_id_id_unique"},
		{"messages", "messages_tenant_id_id_unique"},
		{"agents", "agents_tenant_id_id_unique"}, // exists since 000140 -> guarded, never recreated
	}
	for _, u := range uniques {
		if err := ensureUniqueTenantID(ctx, u.table, u.name); err != nil {
			return err
		}
	}

	// 2) Swap the 13 legacy simple FKs for composite (tenant_id, <col>) FKs.
	//    MATCH SIMPLE keeps SQLSTATE 23503 as the observable contract.
	//    SET NULL must target only <col> so tenant_id is never nulled.
	for _, fk := range compositeFKs { // 13 entries from §2.1
		if err := db.Transaction(ctx, func(txCtx context.Context) error {
			if err := dropConstraintIfExists(txCtx, fk.child, fk.legacyName); err != nil {
				return err
			}
			return addConstraintIfMissing(txCtx, fk.child, fk.name, fk.definition)
			// e.g. ALTER TABLE ai_turn_logs
			//        ADD CONSTRAINT ai_turn_logs_tenant_trigger_message_foreign
			//        FOREIGN KEY (tenant_id, trigger_message_id)
			//        REFERENCES messages (tenant_id, id)
			//        ON DELETE SET NULL (trigger_message_id);
		}); err != nil {
			return err
		}
	}

	// 3) R4: the only hot query without a covering index (messages DESC, id DESC).
	if _, err := db.Exec(ctx, `
		CREATE INDEX IF NOT EXISTS messages_tenant_id_conversation_id_created_at_id_index
		ON messages (tenant_id, conversation_id, created_at DESC, id DESC);
	`); err != nil {
		return err
	}
	return nil
}
```

Illustrative shape of the isolated `23503` guard test:

```go
// tests/feature/composite_fk_rls_test.go
// Each cross-tenant insert runs in its OWN transaction: a 25P02 (aborted-tx) result
// must fail the test, never pass it as an FK violation.
err := db.Transaction(ctx, func(txCtx context.Context) error {
	if _, err := db.Exec(txCtx, "SET LOCAL ROLE krm_app"); err != nil {
		return err
	}
	if _, err := db.Exec(txCtx, "SET LOCAL app.current_tenant_id = ?", tenantBID); err != nil {
		return err
	}
	_, err := db.Exec(txCtx, `
		INSERT INTO ai_turn_logs (tenant_id, uuid, conversation_id, /* ... */)
		VALUES (?, gen_random_uuid(), ?, /* ... */)`, tenantBID, tenantAConversationID)
	return err
})
if sqlStateOf(err) != "23503" {
	t.Fatalf("expected SQLSTATE 23503 for cross-tenant composite FK, got %v", err)
}
```

---

## 6. Impact on existing specs

| Spec | Impact | Action |
|---|---|---|
| `.sdd/core/SPEC.md` | None on the Layer-0 corpus itself. §4 defers domain entities and RLS policies to Sprint specs; Ciclo A tightens the ERD without changing the global guardrails (least-privilege role, clean-room, framework truth). | **No edit.** Note only that `SPEC.md` §3 Sub-Spec Registry remains accurate. |
| `.sdd/core/specs/DATABASE_RLS.md` | **Affected.** §5 "Verification Invariants" and §4 "Migration Contract" are the normative home for what `000160` proves: 0 single-column FKs between tenant-scoped tables, `relrowsecurity`/`relforcerowsecurity` 15/15, 0 `SECURITY DEFINER`, and the test-DB grant workaround for `krm_app`. The spec also documents that seeders must temporarily `ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY` — `000160` / §5.4 does not change that, but adds the `lookupErr` ordering rule. | **Propose** a sub-spec addendum adding: (a) composite-FK invariant (0 single-column FKs between tenant-scoped tables), (b) `ON DELETE SET NULL (<col>)` rule for nullable composite FKs and `ON DELETE NO ACTION` (never `RESTRICT`) for the 3 cascade-breaking relations, (c) the ephemeral-DB `krm_app` grant rule for tests. Owner of the edit is a spec role — this plan only flags it. |
| `.sdd/core/specs/ENVIRONMENT.md` | Minor. The `APP_ENV=testing` hygiene requirement for allowlist tests (§6.3 item 3) touches the credential/environment contract: the suite must pass with `DATABASE_URL=$DB_TEST_URL go test ./...` **without** sourcing `.env`. | **Propose** a one-line note that allowlist tests must not rely on ambient `.env` (tests set `APP_ENV=testing`). |
| `.sdd/core/specs/INFRA_DOCKER.md` | None. `krm_desk` grants to `krm_app` are already correct in `docker/postgres/init.sql` (15/15 tables); only test-DB grants are added, inside tests. | **No edit.** |
| `.sdd/core/specs/FRONTEND_UI.md` | None. Zero production edits under `resources/js/**`; no new screens; only existing/new `*.test.tsx` regression assertions (`vitest` + `jsdom`). | **No edit.** |
| `.sdd/core/CONVENTIONS.md` | Consistent. §7 "minimal, scoped diffs", "backend formatted and vetted", "frontend passes typecheck and lint" are exactly the closure gate. §2 layering is respected (migration + services + seeder; no new wrappers). | **No edit.** |
| `.sdd/plans/FEATURE.md` (this file) | Overwritten by this Ciclo A plan. | **This document.** |

---

## 7. Acceptance criteria

All criteria are binary. Every `[ ]` is tied to an executable check or a catalog query.

### 7.1 Migration & 13 composite FKs

- [ ] `make migrate` applies `2024_01_01_000160_enforce_composite_tenant_foreign_keys` cleanly on top of `000150` and on a fresh database.
- [ ] `pg_constraint` query confirms **0 single-column FKs** between tenant-scoped tables (excluding `tenant_id -> tenants(id)` and `contact_notes.author_user_id -> users(id)`).
- [ ] The 5 nullable composite FKs use `ON DELETE SET NULL (<col>)`; `conversations.inbox_id`, `conversations.contact_id`, `messages.sender_agent_id` keep `ON DELETE NO ACTION` (0 `RESTRICT`).
- [ ] `agents_tenant_user_foreign` unchanged.
- [ ] 15/15 tenant-scoped tables keep `relrowsecurity = true` and `relforcerowsecurity = true`.
- [ ] `pg_proc` confirms **0 `SECURITY DEFINER`** functions in `public` and non-system schemas.
- [ ] `CREATE INDEX IF NOT EXISTS messages_tenant_id_conversation_id_created_at_id_index` exists after migration; no duplicate index was added for the 3 already-covered hot queries.

### 7.2 Negative FK tests `SQLSTATE 23503` and `R4`

- [ ] `tests/feature/ai_profile_agent_config_persistence_test.go` isolates each negative insert in its own transaction and requires `SQLSTATE 23503` (a `25P02` fails the test).
- [ ] Automated tests under `SET LOCAL ROLE krm_app` assert `SQLSTATE 23503` in independent transactions for all **13** composite FKs, including the `ai_turn_logs` PoC and `inboxes.default_ai_agent_id`.
- [ ] Tests confirm `ON DELETE SET NULL (<col>)` behaviour by deleting the parent (agent, message, contact) and asserting only `<col> = NULL` while the child row and its `tenant_id` stay intact.
- [ ] Test confirms `DELETE FROM tenants WHERE id = $1` still cascades cleanly with conversations, messages, attachments and `ai_turn_logs` present (no `ON DELETE NO ACTION` failure).
- [ ] Automated `R4` test under `SET LOCAL ROLE krm_app` with rows distributed across **at least 2–3 tenants** and `ANALYZE` run beforehand asserts `Index Scan`, `Index Only Scan` or `Bitmap Index Scan` (no `Seq Scan`) on the 4 hot queries of `conversations`, `messages`, `attachments`, `inboxes`; grants for `krm_app` are created inside the test without `BYPASSRLS` or DDL.

### 7.3 Security & redaction

- [ ] `SanitizeAITurnLogError` redacts `Set-Cookie:` / `cookie=` (case-insensitive), nested HTML into a single `[REDACTED]` (no `</div></div>` residue), truncated/unclosed HTML, and never emits `[REDACTED]]`; `Authorization: Bearer sk-…` → `Authorization: [REDACTED]`.
- [ ] `AIProviderSnapshot`, `AIModelSnapshot`, `AIPreTurnSnapshot` implement `LogValue()` and `Format()`; `fmt.Sprintf("%v / %+v / %#v", snap)` and both `slog` handlers with `slog.Any("snapshot", snap)` never expose `EncryptedAPIKey` or `ExtraHeaders`.
- [ ] `llm/ssrf.go` rejects the 6 RFC 6890 ranges (`192.0.2.0/24`, `198.18.0.0/15`, `198.51.100.0/24`, `203.0.113.0/24`, `240.0.0.0/4`, `192.88.99.0/24`) by literal IP and DNS resolution; accepts legitimate public IPs (e.g. `8.8.8.8`).
- [ ] `llm/openai_compatible.go` rejects `*req.TimeoutMS > maxTimeoutMS` and overflow values (`4611686018427387903`) with a sanitized validation error, no negative deadline, no HTTP call.

### 7.4 Logic, telemetry, seeder and the bounded UI gate

- [ ] `ApplyToTurnLog` preserves the primary `TotalTokens` when the primary provider omits `prompt_tokens`/`completion_tokens` (`total_tokens=900` on `0/0` + decision `100` → `1000`; breakdown `400+200` + `80+20` → `700`).
- [ ] `ParseJEVVerdict` rejects duplicate and case-colliding keys (exact + `Verdict`/`verdict`) and routes them to the safe fallback.
- [ ] `collectCurrentTurnAttachments` applies `media_policy` (`handoff_human`/`ask_text`) at 0 tokens in an inbound burst larger than `history_limit` (e.g. `history_limit = 1`, 3 inbound messages with media on the first and text last).
- [ ] Repository search returns **0 occurrences** of `RequestAIPause`.
- [ ] `koiosoft_ai_seeder.go` checks `lookupErr != nil` **before** restoring `FORCE RLS`, returns the real SQL error (no `25P02`), restores `FORCE RLS` immediately on the success path (`lookupErr == nil`), keeps `tenants.relforcerowsecurity = true`, and seeds idempotently with 0 WhatsApp inboxes (warn notice) and with 1 active inbox (idempotent link).
- [ ] Repo search returns **0 occurrences** of `ErrDriverNotConfigured`; `DriverWithClient` rejects `built.Driver() != driverName`; `TestDefaultDriverContextAndNotConfiguredGuard` renamed; `sanitizedQueueError` has no duplicated branch; `slog.Warn` emitted in the seeder when no active WhatsApp inbox exists.
- [ ] `llm/openai_compatible_test.go` proves the full `ResponseFormatJSONSchema` round-trip (`type == "json_schema"`, `json_schema.name`, `json_schema.strict`, `json_schema.schema`) as observed by the `httptest.Server`.
- [ ] `jobs/process_ai_turn_job_test.go` unmarshals the raw enqueued payload and asserts the exact JSON keys `tenant_uuid`, `conversation_uuid`, `enqueued_at`.
- [ ] `DATABASE_URL=$DB_TEST_URL go test ./...` passes **without** sourcing `.env` (the ~11 `WHATSAPP_MEDIA_ALLOWED_HOSTS` `127.0.0.1` tests set `t.Setenv("APP_ENV", "testing")`).
- [ ] **UI regression (bounded, `run_ui: true`):** `npx vitest run` (jsdom + `@testing-library/react`) renders `Inboxes/Index.tsx` and `Conversations/Index.tsx` cleanly with zero `console.error`/runtime errors, including conversations with `assigned_agent: null` after agent deletion and AI/system messages.
- [ ] **Inertia prop contract (`make test`):** `GET /inboxes` and `GET /conversations/{uuid}` still return intact props and leak **no** internal `BIGINT` IDs or secrets after migration `000160`.
- [ ] **Boundary:** `git diff --name-only` confirms **0 changes** under `resources/js/**` production code (test files only if a regression assertion was needed); no Playwright/Cypress/Puppeteer/headless browser installed or run; `TAIHTO_FLAST` not invoked (not applicable — no prototype, no new screens).

### 7.5 Quality gate

- [ ] `go build ./...`, `go vet ./...`, `make test` → exit 0, 0 FAIL, no unexpected skipped tests.
- [ ] `npm run types:check`, `npm run check` (0 errors), `npm run build`, `npm run build:ssr`, `npx vitest run` → exit 0 (no regressions).
- [ ] **Local Handoff at close (mandatory):** `make migrate` (confirming `000160` applied) in `krm_desk`; `AI_*` vars populated in `.env` (referenced in `.env.example`); `make seed SEEDER=koiosoft-ai` succeeds even with 0 WhatsApp inboxes; `psql` smoke checks on `pg_constraint` (0 simple FKs left), `pg_class` (15/15 `relrowsecurity = t` and `relforcerowsecurity = t`), `has_table_privilege('krm_app', …)` green, and `EXPLAIN (ANALYZE, BUFFERS)` under `SET LOCAL ROLE krm_app` accepting `Index Scan` / `Index Only Scan` / `Bitmap Index Scan` (note: a local DB with 0/few rows may legitimately choose `Seq Scan`; the authoritative gate is the automated R4 test in §7.2); plus `go build ./... && go vet ./... && make test` and `npm run types:check && npm run check && npx vitest run`.

---

## 8. Implementation notes

Proposed slicing — **8 cohesive tasks, grouped by module/file** (not atomized 1-by-1), matching the review-cycle constraint in REQUIREMENTS §2 ("agrupar ediciones por archivo/paquete para evitar micro-tareas").

| Task | Scope (files) | Blocks |
|---|---|---|
| **T1** | `database/migrations/2024_01_01_000160_enforce_composite_tenant_foreign_keys.go` + `database/migrations/migrations.go`: 13 composite FKs, idempotent `UNIQUE (tenant_id, id)`, the single missing `messages` DESC,id DESC index, catalog guards. | 1 |
| **T2** | `tests/feature/composite_fk_rls_test.go` (or extend `ai_migrations_test.go` / `ai_rls_test.go`): fix `ai_profile_agent_config_persistence_test.go:386-403` isolation, 13 x `23503` cross-tenant battery, 5 x `ON DELETE SET NULL (<col>)` assertions, `DELETE FROM tenants` cascade, `R4` `EXPLAIN (ANALYZE, BUFFERS)` with temp `krm_app` grants + 2–3 tenants + `ANALYZE`. | 1 |
| **T3** | `models/ai_turn_log.go` + `models/ai_turn_log_test.go`: cookie patterns, depth-based HTML scanner, `[REDACTED]]` fix. | 2 |
| **T4** | `llm/ssrf.go` (+test), `llm/openai_compatible.go` (+ `maxTimeoutMS`, `ResponseFormatJSONSchema` round-trip test), `llm/driver.go` (+ `driver_test.go` rename + `built.Driver() != driverName` test). | 2, 4 |
| **T5** | `services/ai_preturn.go` + `services/ai_preturn_test.go`: `*Snapshot` `LogValue`/`Format`, `collectCurrentTurnAttachments` decoupled from `history_limit` (dedicated query anchored to `triggerMsg`), remove `RequestAIPause`. | 2, 3 |
| **T6** | `services/ai_supervisor.go` + `services/ai_turn_persistence.go` (+ tests): `ApplyToTurnLog` primary `TotalTokens` fix, `ParseJEVVerdict` duplicate/case hardening, remove remaining `RequestAIPause`. | 3 |
| **T7** | `database/seeders/koiosoft_ai_seeder.go` + `tests/feature/koiosoft_ai_seeder_test.go`: `lookupErr != nil` before `FORCE RLS` restore, optional WhatsApp inbox linking with `slog.Warn`, 0-inbox and 1-inbox idempotency cases, `relforcerowsecurity = true` after error. | 3 |
| **T8** | `jobs/process_ai_turn_job.go` (+ `process_ai_turn_job_test.go` raw payload unmarshal), `t.Setenv("APP_ENV", "testing")` across the ~11 loopback allowlist tests (`config/media_test.go`, `inbox/whatsapp_test.go`, `jobs/download_whatsapp_media_test.go`, `jobs/process_incoming_message_test.go`, `tests/feature/`), plus the bounded UI regression assertions (`*.test.tsx`, `vitest` + `jsdom`) and Inertia prop checks. | 4 |

**Suggested sequence:** T1 → T2 (schema proven before anything else), then T3, T4, T5, T6, T7, T8 in any order. T1 and T2 are the only blocking pair; the rest are independent modules.

**Ordering hazards to keep in mind while implementing:**

- T1 must be applied before T2 can observe `23503` on the 13 composite FKs.
- T5 and T6 both remove `RequestAIPause` from different layers — do both in the same review cycle or a half-removed field will leave dangling test assertions.
- T4's `ResponseFormatJSONSchema` test must be written against the `httptest.Server`'s received JSON, not against the local struct, otherwise it cannot detect serialization drift.
- T7's `lookupErr`-first ordering is load-bearing: restoring `FORCE RLS` before the `lookupErr` check is exactly what masks the real error with `25P02`.
- T8's `t.Setenv("APP_ENV", "testing")` must be added to each individual test function (`t.Setenv` is per-test), not to a package-level `TestMain`.

**Non-goals for the implementer:** do not add rollback/down migrations, do not touch `agents_tenant_user_foreign`, do not grant `BYPASSRLS` or DDL to `krm_app`, do not introduce `MATCH FULL`, and do not modify anything under `resources/js/**` other than `*.test.tsx` regression assertions.
