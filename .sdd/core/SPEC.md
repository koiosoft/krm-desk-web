# KRM-Desk Core Specification

## 1. Architecture Overview
KRM-Desk is a multi-tenant omnichannel customer support platform built on **Laravel for Go** with an **Inertia v3 + React + TypeScript + Tailwind CSS v4** frontend, PostgreSQL 18 (`pgvector/pgvector:pg18`), Redis 7, and Reverb WebSockets. The repository **MUST** preserve the native Laravel for Go root layout, including:

- `bootstrap/`, `routes/`, `handlers/`, `models/`, `services/`, `commands/`, `jobs/`, `events/`, `listeners/`, `database/`, `resources/`, `public/`, `storage/`, and `tests/`.
- Domain packages at root: `conversation/`, `inbox/`, `llm/`, `middleware/`, `validators/`, and `ws/`.
- Framework and agent metadata at root (`.agents/`, `AGENTS.md`, `CLAUDE.md`, `go.mod`, `package.json`).

The application **MUST NOT** be moved into a subdirectory.

## 2. Global Guardrails
- **Framework truth:** Agents **MUST** consult the installed Laravel for Go documentation via the repository skills under `.agents/skills/` before using framework APIs. Laravel PHP APIs **MUST NOT** be assumed or imitated.
- **Frontend stack guardrail:** The frontend **MUST** use React, TypeScript, Tailwind CSS v4, and shadcn/ui exclusively. Vue.js and Pinia **MUST NOT** be introduced.
- **Clean Room / License guardrail:** Development **MUST** remain clean-room and AGPLv3-compliant. Source code from LibreDesk (or `.reversa/`, `_reversa_sdd/`, `_reversa_docs/`) **MUST NOT** be copied into or referenced from this repository.
- **Least-privilege & RLS enforcement:** Database access **MUST** separate runtime least-privilege credentials (`krm_app`) from schema migration ownership (`krm_migrator`). All 19 tenant-scoped tables enforce `ENABLE + FORCE ROW LEVEL SECURITY`.

## 3. Core Subsystems Implemented (through migration `000200`)
- **Multi-Tenant RLS & Auth:** `WithUserTx`, `WithTenantTx`, `WithTenantOnlyTx`, Redis-backed sessions (`services/session_index.go`), workspace switching (`handlers/tenant_switch`), and presence tracking (`handlers/presence`, `ws/presence.go`, `jobs/check_agent_offline.go`, explicit `POST /presence/availability` with BD/Redis consistency).
- **SSR-Safe Localization Base:** Application locale configuration (`APP_LOCALE`, default `es` with safe fallback), deterministic three-level resolution (user → tenant → app), shared Inertia locale props (`locale`, `supported_locales`), and authenticated preference updates (`POST /locale`).
- **Core Messaging, System Events & Channels:** `inboxes` (with always-present `open_count`), `conversations` (including manual human-agent assignment via `POST /conversations/{uuid}/assign`), `messages` (structured `system_event` / `system_params` metadata with legacy `body` retained), `contacts`, `visitors`, `contact_notes`, `attachments` (`services/local_media_storage.go`), `inbox/email.go`, and `inbox/whatsapp.go` (WhatsApp Cloud API webhook, media download, and delivery status processing).
- **Realtime Broadcasting:** Typed `ws.Broadcaster` port (`ws/broadcaster.go`) with `ReverbBroadcaster` and `RecordingBroadcaster` (for tests). Private channels `tenant.{tenant_uuid}.inboxes` and `tenant.{tenant_uuid}.conversation.{conversation_uuid}`.
- **AI Engine & JEV Supervisor (`llm/`, `services/`, `jobs/`):** `LLMDriver` (`openai_compatible` + `Embed`), `ai_providers`, `ai_models`, `ai_profiles`, `agent_ai_configs`, `ai_turn_logs`, message coalescence, and JEV supervision.
- **Knowledge Base Phase 1 & Hybrid RAG:** `knowledge_collections`, `knowledge_items`, `knowledge_chunks` (`pgvector` `vector`), `ai_profile_knowledge_collections`, `business_snippets`, RRF hybrid search with `lexical_fallback`, and tenant-isolated `item_title` enrichment in retrieved trace chunks.

- **Automation & Recovery (`commands/schedule.go`):** Periodic tenant-iterated tasks (`webhook_tenants WHERE is_active = true` + `WithTenantOnlyTx` + `FOR UPDATE SKIP LOCKED`) covering abandoned conversation transitions, outbound `processing` recovery (`E6`), and post-COMMIT AI turn reconciliation over `ai_turn_logs` (without an `outbox_events` table).
- **Frontend Foundations (modular base complete, visual renovation in progress):** The semantic two-layer token system (tenant-owned Layer-1 plus fixed Layer-2 operational tokens, enforced by an automated token test), the shared `shadcn/ui` primitive library (16 primitives), native typed localization (`es`/`en` dictionaries with strict key parity, deterministic locale resolution, confirmed preference update, closed system-event catalogue), and the extracted reusable layer under `resources/js/hooks/` and `resources/js/lib/` (pure conversation utilities, typed live-state reducer, single-flight Realtime partial reloads, filter serialization) are **implemented**. The visual renovation of `AppLayout` and `/conversations` that consumes these foundations remains **in progress** (Waves 3A–4); the affected page is currently a bridge shell that preserves its legacy UI until those waves land.

## 4. Sub-Spec Registry
| Sub-Spec | Path | Responsibility |
|---|---|---|
| Conventions | [CONVENTIONS.md](CONVENTIONS.md) | Programming style, layering, naming, `ws.Broadcaster`, external-HTTP/tx rules, and SDD closure discipline |
| Database & RLS | [specs/DATABASE_RLS.md](specs/DATABASE_RLS.md) | 19/19 RLS-forced tables, 28 composite FKs, `pgvector` privilege model, and scheduler rules |
| Infra & Docker | [specs/INFRA_DOCKER.md](specs/INFRA_DOCKER.md) | Hybrid dev topology, `pgvector/pgvector:pg18`, `template1`, non-root image, task runner |
| Environment | [specs/ENVIRONMENT.md](specs/ENVIRONMENT.md) | Credential separation, `AI_*`, `AUTOMATION_*`, `OUTBOUND_*`, and `AI_RECONCILE_*` env contracts |
| Frontend & UI | [specs/FRONTEND_UI.md](specs/FRONTEND_UI.md) | React/Tailwind v4/shadcn/ui invariants, `vp check`, `vitest` (`jsdom`), and white-label tokens |

## 5. Canonical Status Vocabulary
Queue states are `Pending` / `In Progress` / `Completed` / `Failed` (worker execution state only). Acceptance is recorded orthogonally per ACK as `approved` / `correction` during Review, with real CLI verification evidence required before closure.
