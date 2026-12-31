---
description: Feature plan for Sprint 2B-2B Ola 3A (App Shell + Bandeja Base de /conversations)
category: SDD
---

# Feature Plan

## 0. Summary
Renew the authenticated application shell (`resources/js/layouts/AppLayout.tsx`) and replace the legacy conversation list column, header, and pagination in `resources/js/pages/Conversations/Index.tsx` with a modular **Bandeja Base** (`InboxScopeRibbon`, `ConversationsToolbar`, `ThreadList`, and `ThreadRow`). This wave connects the Olas 1 and 2 foundations (`resources/js/i18n/`, `POST /locale`, `POST /presence/availability`, Layer-1/Layer-2 tokens, `shadcn/ui` primitives, `useConversationFilters`, and `useConversationsRealtime`) for the first time in UI while keeping the legacy thread viewer (`L1223–L1726`, including `MessageComposer`) and manual test cards (`L566–L918`) operational as a bridge until Ola 4.

## 1. Scope
- **In scope:**
  - Optional `resources/js/components/ui/scroll-area.tsx` built on the already-installed `radix-ui` (`^1.9.1`) barrel (no `package.json` changes).
  - Redesign `resources/js/layouts/AppLayout.tsx`: `52px` Desktop top bar / compact 1-row Mobile bar, optional `fullHeight?: boolean` workspace mode (`h-dvh overflow-hidden` for `/conversations`, standard scroll for `Dashboard` and `Inboxes`), White-Label Layer-1 token preservation (`--primary`, `--primary-foreground`, `--accent`), `resources/js/i18n/` labels, locale selector (`POST /locale` + `router.reload({ only: ['locale'] })`), and global availability selector (`POST /presence/availability`) with optional controlled `availability` / `connectionStatus` props from `/conversations` so Reverb subscriptions are never duplicated.
  - New `resources/js/components/conversations/InboxScopeRibbon.tsx`: active inbox pills with channel micro-icons (`--channel-*`), removable `×` chips, visual cap (`3` Desktop / `1` Mobile), `+N more ▾` `<Popover>` listing inboxes with `open_count`, `Show all inboxes` reset action, and real `filtered_total` counter.
  - New `resources/js/components/conversations/ConversationsToolbar.tsx`: `[Filters (N)]` trigger button with active count badge, 1-click quick tabs (`Open`, `Unassigned`, `Mine`, `Closed`) showing `tab_counts`, reactive search input `q` (debounced with cleanup + `Enter` + clear `×`), and exception-only Reverb reconnection banner (`disconnected` / `reconnecting` / `failed`).
  - New `resources/js/components/conversations/ThreadList.tsx` and `ThreadRow.tsx`: CSS `@container` progressive degradation in Desktop, compact 3-line layout in Mobile (`<768px`), channel micro-icon, contact/preview, AI mode badge (`Sofía IA` / `AI Paused` / `Human`), real DB status badge (`Open` / `Abandoned` / `Resolved` — never `Pending`), WhatsApp 24h window indicator (`<4h` warning / expired), `unread_count` badge, assigned agent/typing indicator, timestamp (`tabular-nums`), accessible selection (`aria-current="true"`), empty states, and pagination over `conversations.meta` / `filtered_total`.
  - Complete any missing `es` / `en` dictionary keys in `resources/js/i18n/{es,en}.ts` while keeping strict compile-time key parity.
  - Bridge integration in `resources/js/pages/Conversations/Index.tsx`: wire `AppLayout`, `InboxScopeRibbon`, `ConversationsToolbar`, and `ThreadList` in place of the legacy list/header (`L497–L555`, `L922–L1221`), preserving the bridge thread viewer (`L1223–L1726`), `MessageComposer`, and `Create manual test conversation` card (`L566–L918`).
  - Dedicated Vitest (`jsdom`) unit/component tests: `AppLayout.test.tsx`, `InboxScopeRibbon.test.tsx`, `ConversationsToolbar.test.tsx`, `ThreadList.test.tsx`, plus regression verification on existing suites.
- **Out of scope (with rationale):**
  - Any backend Go changes (`*.go`, migrations, routes) — all required endpoints (`POST /locale`, `POST /presence/availability`, `GET /conversations` filters) already exist.
  - `resources/js/components/conversations/MessageComposer.tsx` — frozen bridge component until Ola 4 (`Index.composer-remount.test.tsx`).
  - `<FiltersContent/>` collapsible Desktop sidebar and Mobile `85dvh` Bottom Sheet — deferred to **Ola 3B (`2B-2B.3B`)**.
  - `<ConversationDetail/>` overlay/pin/fullscreen, `(i)` AI traces popover (`item_title`), `Take Control` / `Return to AI` / `Assign` / `Resolve` / `Read` actions, `system_event` rendering, and removal of legacy test cards — deferred to **Ola 4 (`2B-2B.4`)**.
  - Visual redesign of `Dashboard.tsx` and `Inboxes/Index.tsx` beyond inheriting the updated `AppLayout.tsx` — deferred to **Sprint 3 (`PR-8`)**.
  - `resources/js/ssr.tsx` creation and browser E2E harnesses (Playwright/Cypress/Puppeteer).
- **Assumptions and dependencies:**
  - `PageProps` already provides `locale`, `supported_locales`, `membership?.availability`, `active_tenant`, `tenants`, and `auth`.
  - `docs/ui-specs/conversations/01-desktop-list`, `05-mobile-list`, and the `+N more ▾` popover of `04-desktop-popovers` are used strictly as structural/proportional blueprints (`code.html` is never consumed).
  - Existing hooks `useConversationFilters` and `useConversationsRealtime` and libs `i18n/`, `presence.ts`, `brand.ts`, and `conversation-utils.ts` are reused without coupling them to Inertia page props.

## 2. Data model
No database schema changes or migrations are required. Ola 3A is **frontend-only** and consumes the existing Inertia contracts:

| Entity | Fields (consumed) | Relationships | Migration |
|---|---|---|---|
| `PageProps` (shared) | `locale`, `supported_locales`, `active_tenant`, `tenants`, `auth.user`, `membership.availability` | Shared across `AppLayout` pages (`Dashboard`, `Inboxes`, `Conversations`) | None |
| `Conversation` (list item) | `uuid`, `status` (`open` \| `abandoned` \| `resolved`), `ai_control_state`, `unread_count`, `messaging_window_expires_at`, `last_message_preview`, `last_message_at`, `contact`, `inbox`, `assigned_agent`, `category` | Rendered by `ThreadRow` within `ThreadList` | None |
| `ConversationFilters` | `tab`, `q`, `inbox_uuids`, `channels`, `status`, `category`, `assigned_agent_uuid`, `ai_state`, `window` | Managed by `useConversationFilters` | None |
| `Inbox` | `uuid`, `name`, `channel`, `open_count` | Consumed by `InboxScopeRibbon` and `+N more ▾` popover | None |
| `ConversationTabCounts` | `open`, `unassigned`, `mine`, `closed` | Consumed by `ConversationsToolbar` quick tabs | None |

## 3. Contracts
- **API/endpoints consumed (existing backend):**
  - `POST /locale` via `updateUserLocale(nextLocale)` (`@/i18n`) → on confirmed JSON `{ locale }`, triggers `router.reload({ only: ['locale'] })`.
  - `POST /presence/availability` via `updatePresenceAvailability(next)` (`@/lib/presence`).
  - `GET /conversations` via `useConversationFilters` (`buildFilterQueryParams` / `buildHref`) with `tab`, `q`, `inbox_uuids`, pagination params.
- **Component contracts:**
  - `AppLayoutProps`: `{ title?: string; fullHeight?: boolean; availability?: string; connectionStatus?: ConnectionStatus; onAvailabilityChange?: (next: AgentAvailability) => void; children: ReactNode }`.
  - `InboxScopeRibbonProps`: `{ inboxes: Inbox[]; selectedInboxUuids: string[]; filteredTotal: number; locale: SupportedLocale; onToggleInbox: (uuid: string) => void; onClearInboxes: () => void }`.
  - `ConversationsToolbarProps`: `{ activeTab?: ConversationTab; tabCounts: ConversationTabCounts; searchQuery: string; activeFilterCount: number; connectionStatus?: ConnectionStatus; locale: SupportedLocale; onTabChange: (tab: ConversationTab) => void; onSearchChange: (q: string) => void; onToggleFilters?: () => void; onClearFilters?: () => void }`.
  - `ThreadListProps`: `{ conversations: Conversation[]; meta: PaginatedData<Conversation>['meta']; selectedConversationUuid: string | null; typingIndicators: Record<string, TypingIndicatorEntry>; hasActiveFilters: boolean; nowMs: number; locale: SupportedLocale; buildHref: (uuid: string | null) => string; onSelectConversation: (uuid: string) => void; onPageChange: (page: number) => void; onClearFilters: () => void }`.
- **Errors & resilience:**
  - Failed `POST /locale` displays a non-destructive inline/translated error (`locale.error`) without crashing or mutating confirmed state.
  - Failed `POST /presence/availability` leaves confirmed availability intact and invokes safe error handling.
  - Realtime disconnects render the warning banner (`--warning-container`, `--on-warning-container`, `--warning-border`) only when `connectionStatus` is `disconnected` / `reconnecting` / `failed`.

## 4. Solution architecture
```mermaid
flowchart LR
    Page["Conversations/Index.tsx (bridge)"] --> Layout["AppLayout (52px Desktop / 1-row Mobile)"]
    Page --> Filters["useConversationFilters"]
    Page --> RT["useConversationsRealtime"]
    RT -->|"liveAvailability, connectionStatus"| Layout
    Filters --> Ribbon["InboxScopeRibbon (+N more Popover)"]
    Filters --> Toolbar["ConversationsToolbar (Tabs, Search, Filters N)"]
    RT -->|"connectionStatus"| Toolbar
    RT -->|"liveConversations, typingIndicators, nowMs"| List["ThreadList (@container)"]
    List --> Row["ThreadRow (Desktop @container / Mobile 3-line)"]
    List --> Bridge["Legacy Thread Viewer + MessageComposer (unchanged)"]
```

- **Decisions:**
  - **No duplicate Realtime in `AppLayout`:** `AppLayout` never opens Echo/Reverb subscriptions or presence heartbeats; `/conversations` passes `liveAvailability` and `connectionStatus` down, while `Dashboard`/`Inboxes` fall back to `props.membership?.availability`.
  - **Workspace scroll isolation:** `fullHeight` applies `h-dvh overflow-hidden` only on `/conversations`, leaving `Dashboard` and `Inboxes` on standard document scroll.
  - **Deterministic SSR localization:** `resolveLocale(props.locale)` is used exclusively (never `navigator.language`), guaranteeing zero hydration mismatch.
  - **Canonical status discipline:** Only `open`, `abandoned`, and `resolved` are rendered — `Pending` from the visual mockup is explicitly excluded.
- **Code patterns to follow:**
  - Strictly follow `.agents/skills/ui-ast-to-react/SKILL.md` when translating `docs/ui-specs/conversations/01-desktop-list/ast.json`, `05-mobile-list/ast.json`, and the `+N more ▾` block of `04-desktop-popovers/ast.json` (never copy `code.html`, `svgMarkup` paths, or empty `SizedBox` spacer `<div>`s; extract one repeatable template per mock list; pair `flex-1` with `min-w-0` / `min-h-0`).
  - Strictly typed React + TS (`0` `any`, `0` `@ts-ignore`, `0` `eslint-disable`).
  - Layer-1 White-Label tokens (`--primary`, `--primary-foreground`, `--accent`) and Layer-2 operational tokens (`--channel-*`, `--ai-*`, `--warning-*`, `--expired-*`, `--unread-badge`, `--emerald-dot`).
  - Flat `1px` hairline hierarchy, `4px` spacing rhythm, `tabular-nums` for counters/timestamps, `lucide-react` (`16px`, `strokeWidth={1.75}`).
  - Reuse existing `ConversationBadges.tsx` and `isWhatsAppWindowExpired` from `@/lib/conversation-utils`.

## 5. Code example
```tsx
// Illustrative AppLayout prop integration in Conversations/Index.tsx
<AppLayout
    title={pageTitle}
    fullHeight
    availability={liveAvailability}
    connectionStatus={connectionStatus}
>
    <div className="flex h-full min-h-0 flex-1 flex-col overflow-hidden">
        <InboxScopeRibbon
            inboxes={inboxes}
            selectedInboxUuids={normalizedFilters.inbox_uuids ?? []}
            filteredTotal={filteredTotal ?? conversations.meta.total}
            locale={resolvedLocale}
            onToggleInbox={handleToggleInbox}
            onClearInboxes={handleClearInboxes}
        />
        <ConversationsToolbar
            activeTab={normalizedFilters.tab}
            tabCounts={tabCounts}
            searchQuery={normalizedFilters.q ?? ''}
            activeFilterCount={activeFilterCount}
            connectionStatus={connectionStatus}
            locale={resolvedLocale}
            onTabChange={handleTabChange}
            onSearchChange={handleSearchChange}
            onToggleFilters={handleToggleFilters}
            onClearFilters={clearFilters}
        />
        {/* ThreadList (@container) + Bridge thread viewer */}
    </div>
</AppLayout>
```

## 6. Impact on existing specs
| Spec | Impact | Action |
|---|---|---|
| `.sdd/core/specs/FRONTEND_UI.md` | Consumes Two-Layer tokens, Native i18n, AST protocol, and Realtime architecture in UI for the first time | No normative change required; mark implementation progress in Ola 3A closure |
| `.sdd/core/CONVENTIONS.md` | Follows strict TS, hook decoupling, SSR safety, and Vitest-only conventions | No change required |
| `.sdd/core/SPEC.md` | Frontend visual renovation progresses from "in progress (foundations only)" to "App Shell + Bandeja Base integrated" | Update status line during post-implementation `SPEC_UPDATE` |

## 7. Acceptance criteria
- [ ] `AppLayout.tsx` renders `52px` Desktop / 1-row Mobile navbar, preserves White-Label tokens (`--primary`, `--primary-foreground`, `--accent`), uses `resources/js/i18n/` from `PageProps.locale`, and wires `POST /locale` + `POST /presence/availability` without breaking `Dashboard` or `Inboxes`.
- [ ] `InboxScopeRibbon.tsx`, `ConversationsToolbar.tsx`, `ThreadList.tsx`, and `ThreadRow.tsx` (plus `scroll-area.tsx` if needed, with no new `package.json` deps) compile under strict TS with `0` `any`, `0` `@ts-ignore`, and `0` `eslint-disable`.
- [ ] UI tasks follow `.agents/skills/ui-ast-to-react/SKILL.md` over `01-desktop-list`, `05-mobile-list`, and the `+N more ▾` popover of `04-desktop-popovers` using `shadcn/ui`, `lucide-react` (no raw `svgMarkup`), and Layer-1/Layer-2 semantic tokens (zero `code.html` copied, zero raw hex, zero `Pending`, zero empty spacer `<div>`s).
- [ ] `ThreadList`/`ThreadRow` uses `@container` progressive degradation on Desktop and 3-line layout on Mobile, showing `--channel-*` micro-icons, AI mode (`Sofía IA` / `AI Paused` / `Human`), real DB status (`Open` / `Abandoned` / `Resolved`), WhatsApp 24h window indicator, `unread_count`, and pagination over `filtered_total`.
- [ ] `Conversations/Index.tsx` integrates the new inbox shell while keeping the legacy thread viewer (`L1223–L1726`), `MessageComposer` (zero remounts), and manual test card (`L566–L918`) operational until Ola 4.
- [ ] `resources/js/i18n/{es,en}.ts` keeps exact compile-time key parity and zero hydration mismatch (`npm run build:ssr` exits `0`).
- [ ] `git diff --name-only` confirms **0 changes in `*.go`**, **0 changes in `MessageComposer.tsx`**, and **0 changes in `docs/ui-specs/**`**.
- [ ] New unit/component tests (`AppLayout.test.tsx`, `InboxScopeRibbon.test.tsx`, `ConversationsToolbar.test.tsx`, `ThreadList.test.tsx`) and all existing suites pass (`>= 164` tests).
- [ ] All CLI gates pass with exit `0`: `npm run types:check`, `npm run check` (`0 errors / 0 warnings`), `npm run build`, `npm run build:ssr` (`0` `*.test*` chunks), `npx vitest run`.

## 8. Implementation notes
1. Add any missing `es`/`en` keys in `resources/js/i18n/{es,en}.ts` first (and optional `scroll-area.tsx`).
2. Update `AppLayout.tsx` + write `AppLayout.test.tsx`.
3. Implement `InboxScopeRibbon.tsx`, `ConversationsToolbar.tsx`, `ThreadList.tsx`, and `ThreadRow.tsx` + their dedicated Vitest test files.
4. Wire the new components into `Conversations/Index.tsx` preserving the bridge thread viewer and manual test card.
5. Run all existing regression tests (`Index.composer-remount.test.tsx`, `Inboxes/Index.*.test.tsx`, `Index.pagination-errors.test.tsx`, `Index.hardening-regression.test.tsx`, `Index.additive-props.test.tsx`, `tokens.test.ts`) and CLI gates.
