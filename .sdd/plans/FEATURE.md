---
description: Feature plan for Sprint 2B-2B Ola 4 (2B-2B.4) — modular chat viewer ConversationDetail, (i) details panel, 8 system_event rendering, real operational actions, final 24h composer, and retirement of the legacy bridge/monolith from Conversations/Index.tsx.
category: SDD
run_ui: true
---

# Feature Plan — Ola 4 (`2B-2B.4`): Visor de Chat Modular, Panel `(i)` y Retiro del Monolito

## 0. Summary

Complete the modular redesign of `/conversations` (`PR-7`) by shipping a decoupled, props-typed
`<ConversationDetail/>` thread viewer (non-blocking Desktop overlay, `Pin` side-by-side at `≥1440px`,
"Open in separate tab" `↗` deep link, and Mobile fullscreen), the `<ThreadDetailsContent/>` `(i)` panel (thread metadata,
agent assignment via `POST /assign`, and RAG supervision traces showing `item_title`), localized
rendering of the 8 `system_event` codes, real operational actions (`Take Control`, `Return to AI`,
`Resolve`, `POST /read`), and the final 24h-window `MessageComposer`. The legacy bridge viewer,
inbound-message simulator, and manual-test-conversation card are retired from
`Conversations/Index.tsx`, leaving the page as a clean orchestrator.

This is a **frontend + tests only** feature: all required Go endpoints and Inertia props already
exist and are verified on disk. The value is closing `PR-7`'s Ola 4 with zero backend churn and
preserving every existing gate (Vitest, Playwright, `types:check`, `check`, `build`, `build:ssr`).

## 1. Scope

- **In scope:**
  - New `resources/js/components/conversations/ConversationDetail.tsx` + subcomponents:
    overlay (768–1439px, default at ≥1440px), `Pin` (`≥1440px` only), `↗` "Open in separate tab"
    deep link (filter-preserving, Desktop-only), Mobile fullscreen (`<768px`), and an
    empty/unselected state.
  - New `resources/js/components/conversations/ThreadDetailsContent.tsx` — the `(i)` panel body,
    mounted once (Popover on Desktop `≥768px`, Sheet on Mobile `<768px`).
  - Chat header with `Take Control` / `Return to AI` / `Resolve`, status + channel + 24h-window
    badges, `Mark as read` (`POST /read`) orchestration from `Index.tsx`.
  - Message timeline: customer inbound, human agent outbound (delivery status + `tabular-nums`
    timestamp), Sofía IA outbound (`--ai-*` identity), and the 8 `system_event` codes localized
    in `es`/`en` with safe `system_params` interpolation and graceful fallback.
  - `MessageComposer.tsx` evolved to its final 24h presentation (`expiring <4h` `--warning-*`,
    `expired` `--expired-*`), preserving the **zero-remount invariant**.
  - Retirement of the legacy bridge viewer (`Conversation thread`, `Conversation status controls`,
    `Thread messages`), the inbound simulator (`Simulate inbound message`, `Open simulator`,
    `Customer message body`), and the `Create manual test conversation` / `New conversation` card
    from `Index.tsx`, plus their orphaned state/handlers.
  - i18n parity work for all new Ola 4 strings in `resources/js/i18n/{es,en}.ts`.
  - Test work: two new Vitest suites (`ConversationDetail.test.tsx`, `ThreadDetailsContent.test.tsx`),
    `FiltersContent.test.tsx` H-2 case, regression updates to the four `Index.*` suites, and a new
    `e2e/conversations-detail.spec.ts` plus harness extension in `e2e/support/inertia-fixtures.ts`
    (H-1 parity fix) and a `1440×900` Playwright project.
- **Out of scope (with rationale):**
  - **Any Go change** (`*.go`, migrations, routes): all Ola 4 endpoints and props are already
    exposed and verified (`routes/web.go`, `handlers/conversations/*`). The feature is explicitly
    frontend-only to keep the contract frozen.
  - **New npm dependencies**: must reuse the 16 installed `resources/js/components/ui/` primitives
    (no `scroll-area.tsx`), `lucide-react`, Tailwind v4 tokens, native i18n, and `@playwright/test`.
  - **WhatsApp HSM templates outside the 24h window**: not implemented in Go; the composer only
    reflects the backend `messaging_window_expires_at` contract and does not invent template logic.
  - **`Pending` conversation state**: forbidden — only `open`, `abandoned`, `resolved` exist
    (`pending` is a message delivery status only, via `DELIVERY_STATUS_LABELS`).
  - **Documentation sync** (`docs/architecture/c4/c3-frontend.md`, `frontend-map.md`,
    `frontend-and-comms.md`, `SPEC.md`, `ARCHITECTURE.md`) and manual visual QA: deferred to `PR-7`
    closure after Ola 4.
  - **`Dashboard.tsx` / `Inboxes/Index.tsx` visual + i18n migration (`PR-8`), Meta Graph API and
    MercadoLibre**: Sprint 3.
  - Consuming `code.html` or emitting inline `<svg>` from `svgMarkup`, or raw hex/`ColorARGB`
    literals: forbidden by the design-artifact consumption protocol.
- **Assumptions and dependencies:**
  - Contracts verified on disk: `POST /conversations/{uuid}/assign`, `/read`, `/take-control`,
    `/return-to-ai`, `/status` in `routes/web.go`; JSON response shape
    `{uuid, ai_paused, ai_pause_reason, assigned_agent_uuid, unread_count, updated_at}` from
    `controlResponse` (`handlers/conversations/control.go`); assign payload is `{agent_uuid}`
    (`AssignInput`), with `422` + `errors.agent_uuid` when the agent is not active human.
  - Existing props/types are complete: `Message.system_event` / `system_params`,
    `Conversation.messaging_window_expires_at`, `AITurnTraceChunk.item_title`,
    `ConversationStatusCounts`, `ConversationsPageProps.ai_turn_traces`,
    `ConversationDetail.messages`.
  - Existing i18n already contains the 8 `systemEvent.*` keys in both locales and
    `formatSystemEvent(locale, systemEvent, systemParams, fallbackBody)` with a whitelisted param
    set (`agent_name`, `reason`) in `resources/js/i18n/index.ts`.
  - Existing reusable pieces: `AgentKindBadge`, `DeliveryStatusIndicator`, `MessageAttachments`
    (`ConversationBadges.tsx`); `CHANNEL_ICONS` / `CHANNEL_LABELS` / `CHANNEL_COLOR_CLASSES`,
    `STATUS_LABELS`, `DELIVERY_STATUS_LABELS`, `getWhatsAppWindowState`,
    `isWhatsAppWindowExpired`, `WHATSAPP_WINDOW_EXPIRING_THRESHOLD_MS` (`conversation-utils.ts`).
  - Layer-2 tokens exist in both polarities (`app.css`): `--ai-container`, `--on-ai-container`,
    `--ai-border`, `--warning-container`, `--on-warning-container`, `--warning-border`,
    `--expired-container`, `--on-expired-container`, `--expired-border`, `--note-container`,
    `--on-note-container`, `--note-border`, `--unread-badge`, `--emerald-dot`, `--channel-*`.
  - Baseline gates are green (Vitest `235/235`, Playwright `21/21`, `types:check`, `check`,
    `build`, `build:ssr`) and must remain green after Ola 4.

## 2. Data model

No migrations, no schema changes. This feature is purely presentational over existing Inertia
props and types. The table documents the **existing** entities the feature consumes and their
role in the new components.

| Entity | Fields (existing) | Relationships | Migration |
|---|---|---|---|
| `ConversationDetail` | extends `Conversation`: `messages: Message[]` | `inbox: ConversationInbox`, `contact: Contact`, `assigned_agent: Agent \| null` | None (read-only prop) |
| `Conversation` | `uuid`, `status` (`open`\|`abandoned`\|`resolved`), `interaction_type`, `messaging_window_expires_at?`, `subject`, `unread_count?`, `ai_paused?`, `ai_pause_reason?`, `ai_control_state?` (`ai_active`\|`ai_paused`\|`human`), `last_message_at`, `channel_metadata` | belongs to `inbox` + `contact`; optional `assigned_agent` | None |
| `Message` | `uuid`, `direction` (`inbound`\|`outbound`\|`internal_note`), `sender_type` (`contact`\|`agent`\|`system`), `sender_agent: Agent \| null`, `body`, `delivery_status` (`pending`\|`processing`\|`sent`\|`failed`), `system_event?`, `system_params?`, `attachments?`, `created_at` | parent `ConversationDetail`; `attachments: Attachment[]` | None |
| `AITurnTrace` | `uuid`, `outcome`, `jev_verdict?`, `reason?`, `retrieval_mode?`, `retry_count?`, `total_tokens?`, `total_latency_ms?`, `agent_name?`, `created_at?` | `retrieved_chunks: AITurnTraceChunk[]` | None |
| `AITurnTraceChunk` | `item_uuid`, `collection_uuid`, `chunk_index`, `source`, `score`, `item_title` | belongs to `AITurnTrace` | None |
| `Agent` | `uuid`, `display_name`, `kind` (`human`\|`ai`), `is_active` | referenced by `Conversation.assigned_agent` and `agents[]` prop | None |
| `ConversationStatusCounts` | `Record<ConversationStatus, number>` | derived server-side via `LoadConversationStatusCounts` (`ApplyBaseConversationFilters`) | None |
| `ConversationTabCounts` | `open`, `unassigned`, `mine`, `closed` | derived via `LoadConversationTabCounts` | None (unchanged) |

**Local (client-only) state — no persistence, no schema:**
- `ThreadDetailsContent` receives typed props only (conversation, agents, traces, locale, callbacks).
- `ConversationDetail` holds only ephemeral UI state (pin toggle, composer draft/handled in
  `MessageComposer`, popover/sheet open state).
- The `POST /read` dedup marker lives in a `useRef` in `Index.tsx` (see §4 Decisions).

## 3. Contracts

- **API/endpoints (consumed, already implemented in Go — DO NOT modify):**
  - `POST /conversations/{uuid}/take-control` → `{uuid, ai_paused, ai_pause_reason, assigned_agent_uuid, unread_count, updated_at}`.
    Enabled when `ai_control_state ∈ {ai_active, ai_paused}`.
  - `POST /conversations/{uuid}/return-to-ai` → same JSON shape. Enabled when
    `ai_control_state ∈ {human, ai_paused}`.
  - `POST /conversations/{uuid}/status` body `{status}` where `status ∈ {open, abandoned, resolved}`
    (never `Pending`) → same JSON shape.
  - `POST /conversations/{uuid}/assign` body `{agent_uuid}` → same JSON shape; `422` with
    `{message, errors: {agent_uuid: [..]}}` when the agent is not an active human agent.
  - `POST /conversations/{uuid}/read` → idempotent; clears `unread_count > 0` to `0`.
  - Existing message-send endpoint (unchanged) used by `MessageComposer`.
  - **Inertia navigation contract:** all five control actions use `router.post(url, payload, { preserveState: true, preserveScroll: true, onStart, onError, onFinish })`, matching the established pattern in `Index.tsx` (`handleStatusTransition`). Inertia carries the session/CSRF credentials and the `X-Inertia` headers — **no hand-rolled `fetch`** is used for these five. (Raw `fetch` + `readCsrfHeaders()` — emitting `X-CSRF-TOKEN` + `X-XSRF-TOKEN` — stays only for the unchanged composer/upload/typing paths.)
  - **Request vs response field names:** the **`assign` request body key is `agent_uuid`** (`AssignInput.AgentUUID`, `json:"agent_uuid"`), never `assigned_agent_uuid`. `assigned_agent_uuid` exists **only** in the `controlResponse` **response** payload. The Playwright `POST /assign` stub must read/assert `agent_uuid` in the request and return the `controlResponse` shape.
  - **Reconciliation & zero-remount:** post-COMMIT reload props flow through `sync-conversations` (same uuid ⇒ same `MessageComposer` key), and post-COMMIT broadcasts flow through `apply-conversation-update` / `apply-conversation-assign`; neither remounts the composer.
  - **`↗` deep link:** `↗` is an `<a href={buildConversationHref(uuid, activeFilters)} target="_blank" rel="noopener noreferrer">` ("Open in separate tab", i18n `conversations.actions.openInNewTab`) — filter-preserving, Desktop-only, not an in-panel expand.
  - **HTTP branch of the five endpoints (verified on disk):** under `X-Inertia: true` (what `router.post` sends; `ExpectsJSON()==false`) every one of the five answers **`303` → `/conversations/{uuid}`** (protocol-valid Inertia redirect; `assign`/`control` validation → Inertia error bag). Under `Accept: application/json` (`ExpectsJSON()==true`) they answer **200 JSON** (`controlResponse`; `read` → `{uuid, unread_count:0}`; invalid agent → `422 {message, errors:{agent_uuid}}`). Playwright stubs mirror the branch the call uses.
  - **RAG footer link (verified in `AITurnTraceProp`):** traces carry `trigger_message_uuid` / `response_message_uuid`; the `RAG: N sources • JEV Approved` footer shows iff a trace links to the Sofía IA message, otherwise it is omitted (no invented data).
  - **Composer mode:** `Reply / Internal Note` (`outbound | internal_note`) is preserved and functional in `MessageComposer.tsx`.
  - **Category:** read-only in the `(i)` panel (no Go endpoint edits it; no dead control).
- **Events/signatures:**
  - New component props (typed, `PascalCase` components, `camelCase` props):
    - `<ConversationDetail conversation={ConversationDetail} agents={Agent[]} aiTurnTraces={AITurnTrace[]} locale={SupportedLocale} nowMs={number} mode={'overlay'|'pinned'|'fullscreen'} onClose={} onTogglePin={} onToggleDetails={} onTakeControl={} onReturnToAi={} onResolve={} onAssignAgent={} onMessageCreated={} />`
    - `<ThreadDetailsContent conversation={ConversationDetail} agents={Agent[]} aiTurnTraces={AITurnTrace[]} locale={SupportedLocale} onAssignAgent={(agentUuid: string) => void} />`
  - Presentational components (badges/indicators) are pure functions of props per `FRONTEND_UI.md §7`.
  - i18n: reuse `formatSystemEvent(locale, system_event, system_params, body)`. New keys follow
    existing `conversations.*` namespaces (see §6 impact) and must keep exact `es`/`en` parity.
- **Errors:**
  - Operations must surface explicit, user-safe errors (no swallowed failures, per `CONVENTIONS §6`).
  - `onError` handlers read the first error from the Inertia error bag (reuse existing
    `readErrorFromRecord(errors, field)` helper in `Index.tsx`).
  - Failures must NOT loop or retry `POST /read`; the dedup marker is set before the request and
    only reset on thread change or confirmed `unread_count === 0`.
  - Unrecognized/absent `system_event` or `system_params` falls back to the raw `body` text
    (`formatSystemEvent` already returns `fallbackBody`).
  - Missing/empty `item_title` renders a clean fallback (e.g. a neutral label) — never blank markup
    or a broken chip.

## 4. Solution architecture

```mermaid
flowchart LR
  subgraph Page["Conversations/Index.tsx (orchestrator)"]
    IDX[Page: live state via useConversationsRealtime<br/>+ useRef read-dedup]
  end
  IDX -->|selected + actions| CD[ConversationDetail.tsx]
  IDX -->|agents, traces, locale| CD
  CD --> HDR[Chat header: badges + actions]
  CD --> TL[Message timeline]
  CD --> CMP[MessageComposer 24h]
  CD --> TDC[ThreadDetailsContent / (i)]
  HDR -->|onTakeControl/onReturnToAi/onResolve| IDX
  TDC -->|onAssignAgent| IDX
  IDX -->|router.post preserveState/Scroll| API[(Go: assign/read/take-control/return-to-ai/status)]
  API -->|JSON props / reload| IDX
  REALTIME[useConversationsRealtime<br/>conversationLiveReducer] --> IDX
  IDX --> FL[FiltersSidebar / FiltersSheet]
  IDX --> TRL[ThreadList]
  IDX --> RIB[InboxScopeRibbon / Toolbar]
```

- **Decisions:**
  1. **`<ConversationDetail/>` is decoupled from `usePage()`** — it receives typed props and
     callbacks, staying presentational/interactive. Only `Index.tsx` owns data orchestration,
     `router.post`, and the read-dedup ref.
  2. **Panel `(i)` mounting — one active instance:** `ThreadDetailsContent` is rendered **once**,
     not per breakpoint. Desktop (`≥768px`) renders it inside a `Popover` anchored to the header's
     `info-traces-btn` (matches `04-desktop-popovers/ast.json` `info-traces-popover`); Mobile
     (`<768px`) renders it inside a `Sheet`. A single tri-state (`isDesktop: boolean | null`,
     SSR-safe, `isBrowser()` guard only in `useEffect`, never in initial state) chooses the
     container. The Popover constrains height with `max-h-* overflow-y-auto` for long traces.
     Exactly one instance is mounted at a time → no duplicated IDs/labels.
  3. **`Pin` (`≥1440px`) layout and coexistence with `FiltersSidebar`:**
     - `Pin` is **only** rendered at `≥1440px` (via the same SSR-safe tri-state ladder:
       `<768` mobile fullscreen, `768–1439` overlay, `≥1440` default overlay + `Pin` toggle).
     - The chat container and `ThreadList` are siblings in the existing
       `flex min-h-0 flex-1 overflow-hidden` row (`Index.tsx` lines ~582–640). In pinned mode the
       detail panel occupies a fixed-basis right column beside `ThreadList`; `ThreadList` keeps
       `min-w-0 flex-1` and its `@container` progressive degradation, and the whole row must keep
       `scrollWidth <= innerWidth` (no horizontal overflow).
     - **Coexistence rule (deterministic, no runtime DOM measurement):** the pinned layout is
       defined by **explicit fixed widths**, not by measuring the DOM at runtime. In the existing
       flex row the columns are: `FiltersSidebar` `w-[290px] shrink-0` (when open) +
       `ThreadList` `min-w-0 flex-1` (flexible, degrades via `@container` with **no enforced
       minimum pixel width**) + pinned `ConversationDetail` as a **fixed-basis** column
       (`shrink-0`, e.g. `w-[clamp(360px,32vw,480px)]`, never wider than 480px). At `1440px`
       the worst case is `290 + 480 = 770px` of fixed columns, leaving `≥670px` for the flexible
       `ThreadList` — so **both may coexist unconditionally at `≥1440px`**. The rule is a
       compile-time constant layout choice: `Pin` **does not** close `FiltersSidebar` and
       **never** computes widths in JS. The `scrollWidth <= innerWidth` assertion remains a
       **verification** (Playwright `1440×900`) of that deterministic geometry, not a runtime
       branch. `ThreadList` keeps `min-w-0 flex-1` so a shrinking viewport degrades the list
       via `@container` rather than producing horizontal overflow; if a future breakpoint or
       wider pinned column would exceed the fixed budget, the fallback is a compile-time
       constant (close `FiltersSidebar` when `Pin` is on), still with no DOM measurement.
  4. **`POST /read` orchestration (in `Index.tsx`, dedup by active uuid):**
     - An effect watches the active selected conversation. When `selected?.unread_count > 0` and
       the active uuid is not already the marked one and no request is in flight for that uuid,
       it fires `POST /conversations/{uuid}/read` (preserveState/preserveScroll).
     - A `useRef` holds `{lastMarkedUuid, inFlightUuid}`. Set `lastMarkedUuid` **before** the
       request so re-renders with the same uuid never re-fire. Reset the mark when the selected
       uuid changes, and clear it when the server confirms `unread_count === 0` (so a later reopen
       with new unread can mark again).
     - On failure: do **not** retry in a loop (no auto-rearm for the same uuid in the same
       session). On late responses: if the active uuid is no longer the in-flight uuid, discard the
       callback's effects (guard by uuid comparison in `onSuccess`/`onError`).
  5. **`system_event` rendering** reuses `formatSystemEvent` (closed catalogue, whitelisted params)
     — no new locale interpolation logic, no arbitrary string interpolation.
  6. **24h composer** derives window state solely from `getWhatsAppWindowState(expiresAt, nowMs)` /
     `isWhatsAppWindowExpired`, honoring `WHATSAPP_WINDOW_EXPIRING_THRESHOLD_MS` (`4h`). No template
     logic is invented; `expired` reflects the backend contract (existing `isOutboundBlocked`/
     `outboundDisabled` path).
  7. **Zero-remount invariant** preserved: `MessageComposer` remains a single mount keyed by the
     selected conversation uuid (`key={liveSelectedConversation.uuid}`), so live message appends,
     trace updates, and same-thread partial reloads never remount it.
  8. **H-1 parity fix:** `e2e/support/inertia-fixtures.ts` computes `status_counts` from the
     conversations filtered by the **base** filters (all of `status`, `category`, `inbox_uuids`,
     `channels`, `assigned_agent_uuid`, `ai_state`, `window`, `q` — everything except `tab`),
     matching Go's `ApplyBaseConversationFilters`.
  9. **Transport & reconciliation of the control endpoints (`take-control`, `return-to-ai`,
     `assign`, `status`, `read`) — via Inertia `router.post`, not raw `fetch`:**
     - **Verified on disk (do not assume):** Inertia's `router.post` sends
       `X-Inertia: true` + `X-Requested-With: XMLHttpRequest` + `Accept: text/html,
       application/xhtml+xml` (`node_modules/@inertiajs/core`). In the Go handlers
       `r.ExpectsJSON()` is therefore **false**, so `take-control`, `return-to-ai`, `assign`,
       `status` (via `controlResponse` → `redirectConversationShow`) and `read` (via
       `redirectConversationShow`) all answer **`303 See Other` → `Location: /conversations/{uuid}`**
       — a **protocol-valid Inertia redirect**, not a JSON body. Confirmed by the Go tests
       (`assign_test.go` `WithHeader("X-Inertia","true")` → `AssertStatus(303)`, `read_test.go`
       idem). When the request instead carries `Accept: application/json` (`r.ExpectsJSON()` true)
       the handlers answer **HTTP 200 JSON** — `controlResponse` shape for the four control
       endpoints and `{ uuid, unread_count: 0 }` for `read`. Both branches exist in the same
       handler (`if r.ExpectsJSON() { JSON } else { redirectConversationShow }`).
     - **Therefore: `router.post` is the correct, Inertia-valid transport for all five**
       (`take-control`, `return-to-ai`, `assign`, `status`, `read`), with `preserveState: true,
       preserveScroll: true, onStart, onError, onFinish` (the `handleStatusTransition` pattern in
       `Index.tsx`). Inertia follows the 303, reloads the page props, keeps the component mounted,
       and attaches CSRF via the session/XSRF cookies — **no hand-rolled `fetch`** for these five.
       Validation failures (`assign`/`control` `422`) reach `onError(errors)` as an Inertia error
       bag because the handler emits `web.InvalidErrors(...)` on the `X-Inertia` branch.
       Raw `fetch` + `readCsrfHeaders()` (emitting `X-CSRF-TOKEN` + `X-XSRF-TOKEN` +
       `Accept: application/json`) stays **only** for the unchanged composer / attachment upload /
       typing paths — never for the five control endpoints.
     - **Reconciliation without remount:** `router.post` with `preserveState: true` keeps the page
       component instance mounted. The server's post-COMMIT reload delivers fresh
       `selected_conversation` / `conversations` props, which `Index.tsx` feeds into
       `useConversationsRealtime`; the `sync-conversations` action of `conversationLiveReducer`
       replaces the list and selected conversation **for the same uuid**, so `MessageComposer`
       (keyed by `liveSelectedConversation.uuid`) is **not** remounted. The live `conversation.updated`
       / `conversation.assigned` broadcasts (published after COMMIT by Go) further reconcile via
       `apply-conversation-update` / `apply-conversation-assign` reducers — same invariant: same
       uuid ⇒ same composer mount. Any local optimistic flag (e.g. `isUpdating`/`updatingStatusTarget`)
       lives in `Index.tsx` and clears in `onFinish`, never in a way that changes the composer's key.
     - **Response shape depends on the Accept header, not on the caller's wishes:**
       - On the **Inertia branch** (`router.post`, `X-Inertia: true`, `ExpectsJSON()==false`) all
         five answer **`303 See Other` → `/conversations/{uuid}`** and Inertia re-renders with fresh
         props; `assign`/`control` validation failures answer as an Inertia error bag
         (`web.InvalidErrors`, e.g. `errors.agent_uuid`), read by `readErrorFromRecord(...)`.
       - On the **JSON branch** (`Accept: application/json`, `ExpectsJSON()==true`): the four
         control endpoints answer `controlResponse` → `{ uuid, ai_paused, ai_pause_reason,
         assigned_agent_uuid, unread_count, updated_at }` (HTTP 200), `assign` invalid agent →
         `422 { message, errors: { agent_uuid: [...] } }`, `status` validation → `422`, and `read`
         → `{ uuid, unread_count: 0 }`.
       - **Playwright stubs must match this**: a stub for a `router.post` call returns `303` +
         `Location: /conversations/{uuid}` (then the page re-renders with the updated props);
         a stub for a JSON-`Accept` call returns `200` with the JSON bodies above. The stub for
         `assign` reads `agent_uuid` from the request body in **both** shapes.
     - **Assign payload key is `agent_uuid` (never `assigned_agent_uuid`):** the request body is
       `JSON.stringify({ agent_uuid })` — matching `AssignInput.AgentUUID` (`json:"agent_uuid"`).
       The **response** field `assigned_agent_uuid` is a different, read-only field and is never
       sent back as a request key. This same `{ agent_uuid }` body is what the Playwright fixture
       stub for `POST /conversations/{uuid}/assign` must accept and assert (the stub reads
       `agent_uuid` from the request body and returns the `controlResponse` JSON shape) — no
       `assigned_agent_uuid` in the request shape anywhere.
  10. **`↗` (expand) button semantics — unambiguous:** the header `↗` button is an
      **"Open in separate tab"** deep link (existing i18n key
      `conversations.actions.openInNewTab`), **not** an in-panel full-width expand. It renders as
      an anchor `<a href={buildConversationHref(conversation.uuid, activeFilters)} target="_blank"
      rel="noopener noreferrer">` — the existing `buildConversationHref(uuid, filters)` produces
      `/conversations/{uuid}?<serialized filters>`, preserving the active filters (category, status,
      agent, inbox_uuids, channels, tab, ai_state, window, q) in the new tab. It is rendered on
      Desktop only (≥768px); the Mobile fullscreen already occupies the whole viewport, so `↗` is
      not shown there (`←` handles the back action instead). No in-panel expand-to-full-width
      behavior is implied by `↗`; the `Pin` toggle is the only in-panel layout-expansion control.
  11. **Visual parity with `02`/`04`/`07`, with Go-backend precedence (no invented data):**
      - **`Reply / Internal Note` toggle is preserved** in `MessageComposer.tsx` — it already
        exists (`mode: ComposerMode = 'outbound' | 'internal_note'`, `setMode('outbound')` /
        `setMode('internal_note')`, `data-`/aria-pressed on the two buttons). The Ola 4 restyle
        (24h window chrome, safe-area padding) must keep this toggle functional and visible; it
        must **not** be removed or collapsed into a dead control.
      - **The `RAG: N sources • JEV Approved` footer under the Sofía IA bubble is derived only
        from real Go props.** `AITurnTrace` exposes `trigger_message_uuid` and
        `response_message_uuid` (confirmed in `AITurnTraceProp`), so a trace **is** linkable to a
        message: render the footer for a Sofía IA message iff there is a trace with
        `response_message_uuid === message.uuid` (or `trigger_message_uuid === message.uuid`),
        showing its `retrieved_chunks.length` and `jev_verdict`. If no matching trace exists,
        **omit the footer entirely** — never invent counts or verdicts.
      - **`Category` in the `(i)` panel is read-only metadata.** No Go endpoint exists to edit a
        conversation's category (`routes/web.go` has none) and **0 `*.go` changes** are allowed, so
        the panel shows `Category` as a static label/value only — no edit control, no dead button.
      - **The Mobile header `⋯` menu groups only real, existing actions** (never an empty menu):
        e.g. the status transition to `open`/`abandoned`/`resolved` (`POST /status`) and "Open in
        separate tab"; the primary `Return to AI` / `Resolve` remain dedicated buttons per the
        `07` AST (`mobile-return-ai-btn`, `mobile-resolve-btn`). If the available actions for a
        given state would be empty, the `⋯` trigger is not rendered at all.
  12. **Playwright harness — state-mutating stubs for the five `router.post` endpoints:**
      when stubbing `take-control`, `return-to-ai`, `assign`, `status`, and `read`, the fixture
      must **mutate its in-memory dataset before answering `303` + `Location:
      /conversations/{uuid}`**, so the subsequent `GET` with `X-Inertia: true` returns the
      **updated** conversation (e.g. `unread_count: 0`, new `status`, `ai_paused`,
      `ai_pause_reason`, `assigned_agent` / `assigned_agent_uuid`). The subsequent Inertia `GET`
      must also preserve the **active filters/context** (the same query string the client
      navigated with) and must not remount `MessageComposer` (same selected uuid ⇒ same mount).
      A stub that answers `303` without mutating state would make the post-redirect reload return
      stale props and hide real regressions.
- **Code patterns to follow:**
  - Component composition of the 16 `shadcn/ui` primitives + `lucide-react` (`16px`,
    `strokeWidth={1.75}`) + semantic Layer-1/Layer-2 token classes (never raw hex).
  - `cn()` for className composition; `tabular-nums` for timestamps/counters/timers.
  - SSR-safe tri-state breakpoint detection (existing `Index.tsx` `isDesktop` pattern).
  - `router.post(..., { preserveState: true, preserveScroll: true, onStart, onError, onSuccess })`.
  - Existing `getWhatsAppWindowState`/`isWhatsAppWindowExpired`, `CHANNEL_*`, `STATUS_LABELS`,
    `DELIVERY_STATUS_LABELS`, `formatSystemEvent`, `AgentKindBadge`, `DeliveryStatusIndicator`,
    `MessageAttachments`, `buildHref`/`buildPageHref`/`buildFilterQueryParams`.
  - Pure presentational badges; realtime state only through `conversationLiveReducer`.

## 5. Code example

Illustrative shape of the new components (types, props, and the read-dedup orchestration). Not
intended to be copied verbatim; it fixes the contract and the patterns.

```tsx
// resources/js/components/conversations/ConversationDetail.tsx
import type { Agent, AITurnTrace, ConversationDetail as ConversationDetailProp, Message } from '@/types';

export type DetailMode = 'overlay' | 'pinned' | 'fullscreen';

export interface ConversationDetailProps {
    conversation: ConversationDetailProp;
    agents: Agent[];
    aiTurnTraces: AITurnTrace[];
    locale: string;
    nowMs: number;
    mode: DetailMode;
    detailsOpen: boolean;
    onToggleDetails: () => void;
    onClose: () => void;
    onTogglePin: () => void;
    onTakeControl: () => void;
    onReturnToAi: () => void;
    onResolve: () => void;
    onAssignAgent: (agentUuid: string) => void;
    onMessageCreated: (message: Message) => void;
}

// Header badges are pure functions of props; Sofía IA uses Layer-2 --ai-* tokens.
function ChatHeader({ conversation, locale, onTakeControl, onReturnToAi, onResolve, onToggleDetails }: ...) {
    const aiState = conversation.ai_control_state ?? 'ai_active';
    return (
        <header className="flex shrink-0 items-center justify-between gap-2 border-b border-border bg-surface px-4 py-3">
            {/* avatar + handler pill (AgentKindBadge) + channel/status/24h badges */}
            {/* actions: Take Control (ai_active|ai_paused) / Return to AI (human|ai_paused) / Resolve */}
            <button aria-label={t(locale, 'conversations.detail.toggle')} onClick={onToggleDetails}>
                <Info className="size-4" strokeWidth={1.75} aria-hidden="true" />
            </button>
        </header>
    );
}

// Timeline: system events render through the closed catalogue formatter.
function SystemEventRow({ message, locale }: { message: Message; locale: string }) {
    return (
        <div className="flex justify-center">
            <span className="rounded-md border border-note-border bg-note-container px-2.5 py-1 text-xs text-on-note-container tabular-nums">
                {formatSystemEvent(locale, message.system_event, message.system_params, message.body)}
            </span>
        </div>
    );
}
```

```tsx
// resources/js/components/conversations/ThreadDetailsContent.tsx (the (i) body)
export interface ThreadDetailsContentProps {
    conversation: ConversationDetailProp;
    agents: Agent[];
    aiTurnTraces: AITurnTrace[];
    locale: string;
    onAssignAgent: (agentUuid: string) => void;
}

// Trace chunk renders item_title with a clean fallback; latency/tokens only when finite.
function TraceChunk({ chunk, locale }: { chunk: AITurnTraceChunk; locale: string }) {
    const title = chunk.item_title?.trim();
    return <li className="truncate text-xs text-on-surface-variant">{title || t(locale, 'conversations.traces.untitled')}</li>;
}

function TraceMeta({ trace }: { trace: AITurnTrace }) {
    return (
        <span className="text-[11px] text-on-surface-subtle tabular-nums">
            {typeof trace.total_latency_ms === 'number' && Number.isFinite(trace.total_latency_ms)
                ? `${trace.total_latency_ms} ms` : null}
            {typeof trace.total_tokens === 'number' && Number.isFinite(trace.total_tokens)
                ? ` · ${trace.total_tokens} tok` : null}
        </span>
    );
}
```

```tsx
// resources/js/pages/Conversations/Index.tsx — read dedup orchestration (additive)
const readMarkRef = useRef<{ lastMarkedUuid: string | null; inFlightUuid: string | null }>({
    lastMarkedUuid: null,
    inFlightUuid: null,
});

useEffect(() => {
    const target = liveSelectedConversation;
    if (!target || (target.unread_count ?? 0) <= 0) {
        // server confirmed 0 (or nothing selected) — allow re-marking later
        readMarkRef.current.lastMarkedUuid = null;
        return;
    }
    if (readMarkRef.current.inFlightUuid === target.uuid) return;
    if (readMarkRef.current.lastMarkedUuid === target.uuid) return;

    readMarkRef.current.lastMarkedUuid = target.uuid; // mark before request → no loop on re-render
    readMarkRef.current.inFlightUuid = target.uuid;

    router.post(
        `/conversations/${encodeURIComponent(target.uuid)}/read`,
        {},
        {
            preserveState: true,
            preserveScroll: true,
            onSuccess: () => {
                if (readMarkRef.current.inFlightUuid !== target.uuid) return; // thread changed → discard
                readMarkRef.current.inFlightUuid = null;
            },
            onError: () => {
                // do NOT re-arm for this uuid (no retry loop)
                if (readMarkRef.current.inFlightUuid === target.uuid) {
                    readMarkRef.current.inFlightUuid = null;
                }
            },
        },
    );
}, [liveSelectedConversation?.uuid, liveSelectedConversation?.unread_count]);
```

```mermaid
sequenceDiagram
    participant U as User
    participant IDX as Index.tsx
    participant API as Go endpoints
    U->>IDX: Open thread (unread_count > 0)
    IDX->>IDX: useRef mark uuid, set inFlight
    IDX->>API: POST /conversations/{uuid}/read
    API-->>IDX: 200 + reload (unread_count=0)
    IDX->>IDX: clear mark when confirmed 0
    U->>IDX: Click Take Control
    IDX->>API: POST /take-control (preserveState/Scroll)
    API-->>IDX: {ai_paused, ai_pause_reason, ...}
    U->>IDX: Open (i), pick agent
    IDX->>API: POST /assign {agent_uuid}
```

## 6. Impact on existing specs

| Spec | Impact | Action |
|---|---|---|
| `.sdd/core/SPEC.md` | §3 "Frontend Foundations … the affected page is currently a bridge shell that preserves its legacy UI" becomes outdated once the bridge is retired. | **No edit in this role.** Flag for post-Ola-4 doc sync (`PR-7` closure) to update the "bridge shell" sentence. |
| `.sdd/core/specs/FRONTEND_UI.md` | No normative change. Feature **complies** with §1 (stack/testing), §2 (alias/hooks/SSR safety), §3/§4 (two-layer tokens, flat hierarchy, 4px rhythm, `tabular-nums`, `lucide-react`), §5 (native i18n parity, closed system-event catalogue), §6 (design-artifact precedence — `code.html` not consumed), §7 (pure reducer, single-flight reloads, presentational badges). | **None** (compliance confirmed; no spec edit required). |
| `.sdd/core/CONVENTIONS.md` | No change. Feature follows §8 (strict TS, no `any`/`@ts-ignore`/`eslint-disable`, semantic tokens, pure badges) and §9 (UI verification requires Vitest + Playwright). | **None.** |
| `.sdd/core/specs/DATABASE_RLS.md`, `INFRA_DOCKER.md`, `ENVIRONMENT.md` | No impact — zero backend/schema/env changes. | **None.** |
| `.sdd/core/specs/FRONTEND_UI.md §6` (design-artifact protocol) | Consumed: `02-desktop-chat-panel`, `04-desktop-popovers` (i-block), `07-mobile-chat-fullscreen` `ast.json` + `screen.png` as structural/visual blueprint; `code.html` excluded. | **None** (protocol followed). |
| Documentation (`docs/architecture/c4/c3-frontend.md`, `frontend-map.md`, `frontend-and-comms.md`, `ARCHITECTURE.md`) | Not part of this role's writable artifact; becomes relevant at `PR-7` closure. | **Deferred** to post-Ola-4 doc sync (out of scope here). |
| `docs/architecture/contracts/inertia-and-http.md` | H-1 fix aligns the e2e fixture `status_counts` computation with the documented contract (`ApplyBaseConversationFilters`, excluding `tab`). | **No contract edit**; the fixture is made to match the contract. |

## 7. Acceptance criteria

**A. Deliverables compile & comply**
- [ ] `<ConversationDetail/>` implements overlay (768–1439px, default ≥1440), `Pin` (`≥1440px`
      only), `↗` "Open in separate tab" deep link, and Mobile fullscreen (`<768px`, `←` back), using only the 16 installed
      `ui/` primitives + `lucide-react` + Layer-1/Layer-2 tokens (no `code.html`, no raw hex, no
      `Pending`, no `scroll-area.tsx`, no new npm deps).
- [ ] `<ThreadDetailsContent/>` (`(i)`) mounts exactly one instance (Popover on Desktop `≥768px`,
      Sheet on Mobile `<768px`), with no duplicated IDs/labels; Popover height is bounded with
      internal scroll (`max-h-* overflow-y-auto`).
- [ ] `MessageComposer.tsx` presents the final 24h state (`expiring <4h` `--warning-*`, `expired`
      `--expired-*`) bound to `messaging_window_expires_at` (no invented template logic).
- [ ] `npm run types:check` exits 0; `npm run check` reports `0 errors / 0 warnings`; the codebase
      contains `0 any`, `0 @ts-ignore`, `0 eslint-disable` in touched files.

**B. Contracts wired**
- [ ] `Take Control` (`ai_active`/`ai_paused`), `Return to AI` (`human`/`ai_paused`), `Resolve`
      (`POST /status` with `open`/`abandoned`/`resolved` only) call the existing Go endpoints with
      `preserveState`/`preserveScroll`, disabled-while-sending, and explicit error handling.
- [ ] `POST /conversations/{uuid}/assign` fires from the `(i)` `Select` (active agents + unassigned
      option) and sends **`{ agent_uuid }`** (never `assigned_agent_uuid`); a `422` surfaces
      `errors.agent_uuid`; an assigned agent not in the active list stays representable.
- [ ] The five control endpoints (`take-control`, `return-to-ai`, `assign`, `status`, `read`) are
      invoked via Inertia `router.post` with `preserveState`/`preserveScroll` (no hand-rolled
      `fetch`), matching the verified handler branches: under `X-Inertia: true` they answer a
      `303` Inertia redirect (validation failures as an Inertia error bag), under
      `Accept: application/json` they answer 200 JSON (`controlResponse` / `{uuid, unread_count:0}`
      / `422`). Reconciliation flows through `sync-conversations` /
      `apply-conversation-update` / `apply-conversation-assign` and does **not** remount
      `MessageComposer`. Playwright stubs mirror the branch each call uses and read `agent_uuid`.
- [ ] The header `↗` button is an "Open in separate tab" `<a>` deep link
      (`buildConversationHref(uuid, activeFilters)`, `target="_blank"`, `rel="noopener noreferrer"`,
      i18n `conversations.actions.openInNewTab`) that preserves active filters; it is Desktop-only
      and is **not** an in-panel expand (the `Pin` toggle is the only layout-expansion control).
- [ ] `MessageComposer.tsx` keeps the **`Reply / Internal Note`** toggle (`outbound | internal_note`)
      functional and visible after the 24h restyle.
- [ ] The `RAG: N sources • JEV Approved` footer under a Sofía IA bubble renders **only** when a
      real trace links to that message (`response_message_uuid`/`trigger_message_uuid`); with no
      matching trace the footer is omitted (no invented counts/verdict).
- [ ] `Category` in the `(i)` panel is read-only metadata (no edit control, no dead button; 0
      `*.go`).
- [ ] The Mobile header `⋯` menu contains only real existing actions (status transition /
      "Open in separate tab"); it is not rendered when no action is available.
- [ ] `POST /read` fires once per opened thread with `unread_count > 0`, does not loop or
      duplicate across re-renders, does not retry on failure, discards late responses after the
      active thread changes, and re-arms after the server confirms `unread_count === 0`.
- [ ] The 8 `system_event` codes render localized in `es`/`en` via `formatSystemEvent`, with safe
      `system_params` interpolation and a controlled fallback for unknown codes/missing params.
- [ ] The `(i)` panel shows `item_title` per RAG chunk (clean fallback when null/empty) and renders
      verdict (`jev_verdict`/`outcome`), `reason`, and `total_latency_ms`/`total_tokens` only when
      `Number.isFinite` (with `tabular-nums`).

**C. Monolith retirement & invariants**
- [ ] The legacy bridge viewer, inbound simulator, and `Create manual test conversation` card
      (and their orphaned state/handlers) are fully removed from `Conversations/Index.tsx`; the
      page is a clean orchestrator of `AppLayout`, `InboxScopeRibbon`, `ConversationsToolbar`,
      `FiltersSidebar`/`FiltersSheet`, `ThreadList`, and `<ConversationDetail/>`.
- [ ] `Index.composer-remount.test.tsx` stays green (zero remounts of `MessageComposer` on live
      messages / same-thread reloads).
- [ ] `Pin` at `≥1440px` uses a **deterministic fixed-width layout** (no runtime DOM
      measurement): `FiltersSidebar` `w-[290px] shrink-0` + `ThreadList` `min-w-0 flex-1` +
      pinned `ConversationDetail` fixed-basis (`shrink-0`, ≤480px). `Pin` does **not** close
      `FiltersSidebar` and never computes widths in JS. Playwright `1440×900` verifies
      `ThreadList` width shrinks and `scrollWidth <= innerWidth` holds with `FiltersSidebar`
      both open and closed.
- [ ] No `resources/js/ssr.tsx` is created; no direct `window.matchMedia` read in initial React
      state; `npm run build:ssr` exits 0 with `0` `*.test*`/`*.spec*` chunks.

**D. Tests & gates (all `exit 0`)**
- [ ] New `ConversationDetail.test.tsx`: overlay / `Pin` (`≥1440`) / Mobile fullscreen (`←`),
      customer/human/Sofía IA bubbles, the 8 `system_event` in `es`/`en`, actions
      `Take Control`/`Return to AI`/`Resolve`, single `POST /read` on `unread_count > 0`, composer
      24h states active/expiring/expired.
- [ ] New `ThreadDetailsContent.test.tsx`: thread metadata, agent change via `POST /assign`, traces
      with `item_title` present and absent, and absence of duplicated IDs/labels.
- [ ] `FiltersContent.test.tsx`: explicit case with `statusCounts={{ open: 0, abandoned: 0, resolved: 0 }}`
      asserting the `0` digit renders on all three status buttons (H-2 closed).
- [ ] `e2e/support/inertia-fixtures.ts` derives `status_counts` from base-filtered conversations
      (excluding `tab`) — H-1 closed; harness extended with message/system_event/`ai_turn_traces`
      (`item_title`)/`messaging_window_expires_at` fixtures and `200 OK` stubs for
      `assign/read/take-control/return-to-ai/status` + message send. The five `POST` stubs
      **mutate the fixture dataset before answering `303` + `Location`**, so the post-redirect
      `GET` with `X-Inertia: true` returns updated props (per Decision 12) while preserving the
      active filters and not remounting `MessageComposer`.
- [ ] `playwright.config.ts` includes a `1440×900` desktop project; new `e2e/conversations-detail.spec.ts`
      covers `1280×800` + `900×800` (overlay, no horizontal overflow, independent timeline scroll,
      actions, `(i)` with `item_title` + `POST /assign`, `Esc` close), `1440×900` (`Pin` toggle,
      side-by-side with reduced `ThreadList` width, no overflow), and `390×844` (fullscreen, no
      overflow, composer with `safe-area`, `(i)`, `←` back leaving the list intact) with `0
      console.error`, `0 pageerror`, `0` WebSockets.
- [ ] Existing suites stay green (updated only where they targeted the retired bridge/cards, with
      no weakened assertions on filters, URL, pagination, errors, or SSR): `Index.pagination-errors`,
      `Index.hardening-regression`, `Index.extraction-regression`, `Index.ssr-responsive`,
      `Index.additive-props`, `Inboxes/Index.*`, `tokens.test.ts`, `i18n.test.ts`,
      `FiltersContainers.test.tsx`, `useConversationsRealtime.test.tsx`, `useConversationFilters.test.tsx`.
- [ ] `git diff --name-only` confirms **0 changes in `*.go`** and **0 changes in `docs/ui-specs/**`**.
- [ ] All CLI gates `exit 0`: `npm run types:check`, `npm run check`, `npm run build`,
      `npm run build:ssr`, `npx vitest run` (`≥ 235` tests), `npm run test:e2e` (including the new
      chat scenarios and `1440×900`).

## 8. Implementation notes

Proposal for slicing into tasks (not a fixed checklist):

1. **Foundations first (no UI yet).** H-1 fix in `e2e/support/inertia-fixtures.ts` (`status_counts`
   from base-filtered set) and H-2 test in `FiltersContent.test.tsx`. These are independent and
   lock the contract before touching components.
2. **Extract reading primitives.** Confirm the 8 `systemEvent.*` keys and `formatSystemEvent`
   are reused as-is; add only the new `conversations.detail.*` / `conversations.traces.*` /
   `conversations.composer.*` keys to **both** `es.ts` and `en.ts` in the same change (parity is a
   compile-time gate). Add a small `MessageTimeline`/`SystemEventRow` and a `ChatHeader` as pure
   presentational pieces.
3. **`<ThreadDetailsContent/>`.** Build the `(i)` body (metadata, `Select` for agent assignment,
   traces with `item_title` + conditional `total_latency_ms`/`total_tokens`), then mount it once in
   a `Popover` (Desktop) / `Sheet` (Mobile) driven by the tri-state breakpoint.
4. **`<ConversationDetail/>`.** Assemble header + timeline + composer; add the 3 modes and the
   `Pin` toggle (`≥1440px`). Wire callbacks up to `Index.tsx`.
5. **`Index.tsx` orchestration.** Add the `POST /read` dedup effect, the action handlers
   (`router.post` preserveState/Scroll), the deterministic `Pin` fixed-width budget (no runtime
   DOM measurement), and the
   `isDesktop`/`≥1440` tri-state that already exists. Then **retire** the bridge viewer, simulator,
   and manual-test card plus orphaned state/handlers.
6. **Composer final pass.** Evolve `MessageComposer.tsx` to the 24h presentation via
   `getWhatsAppWindowState`; re-run `Index.composer-remount.test.tsx` early and often to protect the
   zero-remount invariant.
7. **Tests.** New Vitest suites; update the four `Index.*` suites **only** where they assert retired
   bridge/card DOM; extend the Playwright harness and add `e2e/conversations-detail.spec.ts`; add
   the `1440×900` project to `playwright.config.ts`.
8. **Final gate sweep.** Run all CLI gates, confirm `git diff --name-only` shows `0` `*.go` and `0`
   `docs/ui-specs/**` changes, and record CLI evidence for closure.

**Risks to watch:**
- Retiring bridge/card DOM will break specific selectors in `Index.extraction-regression.test.tsx`
  and `Index.hardening-regression.test.tsx` (labels `Conversation thread`, `Conversation status
  controls`, `Thread messages`, `Simulate inbound message`, `Open simulator`, `Customer message
  body`, `Create manual test conversation`, `New conversation`). Migrate those assertions to the
  new `<ConversationDetail/>` / `<ThreadDetailsContent/>` equivalents without weakening filter,
  URL, pagination, or SSR coverage.
- `Pin` + `FiltersSidebar` at `1440×900` is the most fragile layout invariant — it must stay a
  **deterministic fixed-width budget** (`290` + flexible `ThreadList` + pinned column ≤480 →
  `≥670px` for the list), with no runtime DOM measurement. Keep `ThreadList` `min-w-0 flex-1`
  (`@container` degradation) and verify `scrollWidth <= innerWidth` in Playwright `1440×900`
  with filters open and closed.
- The `POST /read` effect must not thrash when `liveSelectedConversation` object identity changes
  on every realtime tick — key the dependency on `uuid` + `unread_count`, not the object reference.
- Keep `MessageComposer` keyed by the selected conversation uuid so the zero-remount invariant
  survives the refactor into `<ConversationDetail/>`.
- **Transport trap:** do not "improve" the five control calls to `fetch` + `Accept: application/json`.
  `router.post` (which sends `X-Inertia: true`) takes the `303` redirect branch — the valid Inertia
  path — and Inertia reloads props without remounting. A JSON-`Accept` `fetch` returns a different
  shape (`controlResponse`) and would bypass the prop reload; keep the two branches distinct and
  mirror them in Playwright stubs.
- **Dead-control trap:** the `Reply / Internal Note` toggle, the `⋯` menu, and `Category` must
  never become inert placeholders — every rendered control maps to a real Go action (or is
  omitted), and the `RAG: N sources` footer is derived from a real trace link, never fabricated.
