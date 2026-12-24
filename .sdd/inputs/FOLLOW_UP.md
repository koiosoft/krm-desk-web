# Follow-Up Items — FEATURE-2026-12-23-182837

Follow-ups identified during cycle `FEATURE-2026-12-23-182837` (tenant-isolated agents, encrypted inboxes, queued conversations/messages, Reverb authorization & presence, and Inertia React messaging UI).

## 1. Fix pre-existing Redis session revocation test failure
- **Where:** `tests/feature/tenant_switch_test.go:431` (`TestTenantSwitchBulkSessionRevocationRedirectsAllSessionsToLogin`)
- **Symptom:** Fails deterministically (both in `make test` and in isolation) with:
  `expected 2 tracked sessions in user_sessions:<id>, got 3`
- **Impact:** All 162 other Go tests pass, but `make test` exits non-zero because of this unrelated test.
- **Goal:** Ensure test Redis state / tracked session creation in `TestTenantSwitchBulkSessionRevocationRedirectsAllSessionsToLogin` accurately matches the expected session count and passes cleanly under `make test`.

## 2. Run local handoff & manual end-to-end verification (`INT015`)
- **Environment variables:** Ensure `.env` includes safe local settings matching `.env.example`:
  - `BROADCAST_CONNECTION=reverb`
  - `REVERB_APP_ID`, `REVERB_APP_KEY`, `REVERB_APP_SECRET`, `REVERB_HOST`, `REVERB_PORT`, `REVERB_SCHEME`
  - `VITE_REVERB_APP_KEY`, `VITE_REVERB_HOST`, `VITE_REVERB_PORT`, `VITE_REVERB_SCHEME`
  - `QUEUE_CONNECTION=redis`, `REDIS_QUEUE_CONNECTION=default`, `REDIS_QUEUE=default`
- **Commands:**
  - `make migrate`
  - `make seed`
  - `make seed SEEDER=demo`
  - `go run . queue:work`
  - `go run . reverb:start`
- **Manual checks:**
  1. Create an encrypted inbox and a conversation in `KOIOSOFT`.
  2. Switch to `DEMO Tenant` via `TenantSwitcher` and confirm full tenant isolation.
  3. Process an outbound message through `queue:work`.
  4. Verify `human`/`ai` agent kind badges and live Reverb updates (new messages, delivery status, internal notes, typing, availability).

## 3. Pass explicit server props for `Conversations/Index` selectors & environment gate
- **Where:** `handlers/conversations/index.go` and `resources/js/pages/Conversations/Index.tsx`
- **Context:** `Conversations/Index.tsx` currently accepts optional `inboxes`, `agents`, `contacts`, `app_env`, and `can_simulate_inbound` props, falling back to deriving selectable active inboxes/agents/contacts from loaded conversations (with manual UUID inputs) and checking `import.meta.env.DEV || import.meta.env.MODE === 'test'` for the simulate-inbound panel.
- **Goal:** Optionally supply tenant-scoped active `inboxes`, `agents`, `contacts`, and `can_simulate_inbound` directly from `handlers/conversations/index.go` so the creation form and simulate-inbound visibility are strictly server-driven.

## 4. Consolidate remaining realtime event types under `resources/js/types/`
- **Where:** `resources/js/lib/realtime.ts` -> `resources/js/types/inbox.ts`, `resources/js/types/agent.ts`, `resources/js/types/index.ts`
- **Context:** `InboxUpdatedEvent` and `AvailabilityUpdatedEvent` are currently defined in `resources/js/lib/realtime.ts`, while the other conversation realtime event types live in `resources/js/types/conversation.ts`.
- **Goal:** Move `InboxUpdatedEvent` and `AvailabilityUpdatedEvent` into `resources/js/types/` and re-export them from `resources/js/types/index.ts` so all broadcast event payload contracts live in one canonical location.
