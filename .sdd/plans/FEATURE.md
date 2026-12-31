---
description: Feature plan for Sprint 2B-2B Ola 3A (App Shell + Bandeja Base de /conversations)
category: SDD
run_ui: true
---

# Feature Plan

## 0. Summary
Renew the authenticated application shell (`resources/js/layouts/AppLayout.tsx`) and replace the legacy conversation list column, header, and pagination in `resources/js/pages/Conversations/Index.tsx` with a modular **Bandeja Base** (`InboxScopeRibbon`, `ConversationsToolbar`, `ThreadList`, and `ThreadRow`). This wave connects the Olas 1 and 2 foundations (`resources/js/i18n/`, `POST /locale`, `POST /presence/availability`, Layer-1/Layer-2 tokens, `shadcn/ui` primitives, `useConversationFilters`, and `useConversationsRealtime`) for the first time in UI while keeping the legacy thread viewer (`L1223–L1726`, including `MessageComposer`) and manual test cards (`L566–L918`) operational as a bridge until Ola 4.

## 1. Scope
- **In scope:**
  - Redesign `resources/js/layouts/AppLayout.tsx`: `52px` Desktop top bar / compact 1-row Mobile bar, optional `fullHeight?: boolean` workspace mode (`h-dvh overflow-hidden` for `/conversations`, standard scroll for `Dashboard` and `Inboxes`), White-Label Layer-1 token preservation (`--primary`, `--primary-foreground`, `--accent`), `resources/js/i18n/` labels, locale selector (`POST /locale` + `router.reload({ only: ['locale'] })`), and global availability selector (`POST /presence/availability`) with optional controlled `availability` / `connectionStatus` / `onAvailabilityChange` props from `/conversations` so Reverb subscriptions are never duplicated. Safe fallbacks when `locale`, `supported_locales`, or `membership` are absent in `PageProps`.
  - Expose a stable `setAvailability` updater in `resources/js/hooks/useConversationsRealtime.ts` (dispatching `{ type: 'set-availability', availability }`) so `Conversations/Index.tsx` updates local live state after `POST /presence/availability` confirms (since `X-Socket-ID` may exclude the originating socket from the Reverb echo).
  - Add pure, unit-tested helpers in `resources/js/lib/conversation-utils.ts`:
    - `getWhatsAppWindowState(...)` returning `'none' | 'active' | 'expiring' | 'expired'` (guarding `inbox.channel === 'whatsapp'`, `<4h` = `'expiring'`).
    - `buildPageHref(page: number, ...)` composing `buildFilterQueryParams(normalizedFilters)` + `page` (also exposed from `useConversationFilters.ts`) so pagination links preserve all active filters.
    - Typed channel color-class map (`Record<InboxChannel, string>`) mapping `whatsapp → text-channel-whatsapp`, `meta → text-channel-instagram`, `mercadolibre → text-channel-mercadolibre`, `livechat → text-channel-livechat`, `email → text-channel-email` (preserving existing `INBOX_CHANNELS` and `CHANNEL_ICONS` keys without renaming `'meta'`).
  - **Scroll decision:** **No `scroll-area.tsx` in Ola 3A** — use native `flex-1 min-h-0 overflow-y-auto` scroll regions (leaves `primitives.test.tsx` and `tokens.test.ts` untouched).
  - New `resources/js/components/conversations/InboxScopeRibbon.tsx`: active inbox pills with channel micro-icons (`--channel-*`), removable `×` chips, pure-CSS responsive cap (`3` Desktop / `1` Mobile using `hidden md:inline-flex` and responsive `+N more` count without `window.matchMedia`), `+N more ▾` **`<Popover>`** (not `<DropdownMenu>`) listing inboxes with `open_count`, `Show all inboxes` reset action, and real `filtered_total` counter.
  - New `resources/js/components/conversations/ConversationsToolbar.tsx`: `[Filters (N)]` trigger button with active count badge, 1-click quick tabs (`Open`, `Unassigned`, `Mine`, `Closed`) showing `tab_counts` (fallback to zeros if omitted), reactive search input `q` (debounced with clean cancellation on `Enter`, clear `×`, tab switch, and unmount), and exception-only Reverb reconnection banner (`disconnected` / `reconnecting` / `failed`).
  - New `resources/js/components/conversations/ThreadList.tsx` and `ThreadRow.tsx`: CSS `@container` progressive degradation in Desktop, compact 3-line layout in Mobile (`<768px`), channel micro-icon, contact/preview, AI mode badge (`Sofía IA` / `AI Paused` / `Human`), real DB status badge (`Open` / `Abandoned` / `Resolved` — never `Pending`), WhatsApp 24h window indicator via helper, `unread_count` badge, assigned agent/typing indicator, timestamp (`tabular-nums`), accessible selection (`aria-current="true"`), empty states, and URL-based pagination links (`<Link href=...>` with `page` query param, matching existing pagination tests).
  - Complete any missing `es` / `en` dictionary keys in `resources/js/i18n/{es,en}.ts` while keeping strict compile-time key parity.
  - Bridge integration in `resources/js/pages/Conversations/Index.tsx`: wire `AppLayout`, `InboxScopeRibbon`, `ConversationsToolbar`, and `ThreadList` inside a `fullHeight` (`h-dvh overflow-hidden`) layout with isolated `flex-1 min-h-0 overflow-y-auto` scroll regions so the bridge thread viewer (`L1223–L1726`, including `MessageComposer`) and `Create manual test conversation` card (`L566–L918`) remain functional and scrollable until Ola 4.
  - Dedicated Vitest (`jsdom`) unit/component tests: `AppLayout.test.tsx`, `InboxScopeRibbon.test.tsx`, `ConversationsToolbar.test.tsx`, `ThreadList.test.tsx`, plus regression verification on existing suites.
- **Out of scope (with rationale):**
  - Any backend Go changes (`*.go`, migrations, routes) — all required endpoints (`POST /locale`, `POST /presence/availability`, `GET /conversations` filters) already exist.
  - `resources/js/components/conversations/MessageComposer.tsx` — frozen bridge component until Ola 4 (`Index.composer-remount.test.tsx`).
  - `<FiltersContent/>` collapsible Desktop sidebar and Mobile `85dvh` Bottom Sheet — deferred to **Ola 3B (`2B-2B.3B`)**.
  - `<ConversationDetail/>` overlay/pin/fullscreen, `(i)` AI traces popover (`item_title`), `Take Control` / `Return to AI` / `Assign` / `Resolve` / `Read` actions, `system_event` rendering, and removal of legacy test cards — deferred to **Ola 4 (`2B-2B.4`)**.
  - Visual redesign of `Dashboard.tsx` and `Inboxes/Index.tsx` beyond inheriting the updated `AppLayout.tsx` — deferred to **Sprint 3 (`PR-8`)**.
  - `resources/js/ssr.tsx` creation and browser E2E harnesses (Playwright/Cypress/Puppeteer).
- **Assumptions and dependencies:**
  - `PageProps` may omit `locale`, `supported_locales`, or `membership` in some tests/pages; `AppLayout` must fall back safely (`resolveLocale(locale)` → `'es'`, `supported_locales` → `['es', 'en']`, `membership?.availability` → `'offline'`).
  - Existing hooks `useConversationFilters` and `useConversationsRealtime` remain decoupled from `usePage()`.

## 2. Data model
No database schema changes or migrations are required. Ola 3A is **frontend-only** and consumes the existing Inertia contracts verified in `resources/js/types/conversation.ts` and `resources/js/types/tenant.ts`:

| Entity | Fields (consumed) | Relationships | Migration |
|---|---|---|---|
| `PageProps` (shared) | `locale?`, `supported_locales?`, `active_tenant?`, `tenants?`, `auth?.user?`, `membership?.availability?` | Shared across `AppLayout` pages (`Dashboard`, `Inboxes`, `Conversations`) | None |
| `Conversation` (list item) | `uuid`, `status` (`open` \| `abandoned` \| `resolved`), `ai_control_state?`, `unread_count?`, `messaging_window_expires_at?`, `subject`, `last_message_at`, `contact`, `inbox`, `assigned_agent` | Rendered by `ThreadRow` within `ThreadList` | None |
| `ConversationFilters` | `tab?`, `q?`, `inbox_uuids?`, `channels?`, `status`, `category`, `assigned_agent_uuid`, `ai_state?`, `window?` | Managed by `useConversationFilters` | None |
| `ConversationInbox \| Inbox` | `uuid`, `name`, `channel`, `open_count?` | Consumed by `InboxScopeRibbon` and `+N more ▾` popover (matches `ConversationsPageProps.inboxes?: Array<ConversationInbox \| Inbox>`) | None |
| `ConversationTabCounts` | `open`, `unassigned`, `mine`, `closed` | Consumed by `ConversationsToolbar` quick tabs | None |

## 3. Contracts
- **API/endpoints consumed (existing backend):**
  - `POST /locale` via `updateUserLocale(nextLocale)` (`@/i18n`) → on confirmed JSON `{ locale }`, triggers `router.reload({ only: ['locale'] })`.
  - `POST /presence/availability` via `updatePresenceAvailability(next)` (`@/lib/presence`) → on confirmation, invokes `onAvailabilityChange(next)` so `useConversationsRealtime` updates `liveAvailability` without waiting for a self-excluded Reverb broadcast.
  - `GET /conversations` via `useConversationFilters` (`buildFilterQueryParams` / `buildHref`) with `tab`, `q`, `inbox_uuids`, and URL `page` query params.
- **Verified existing hook contracts (on disk):**
  - `useConversationFilters` returns `{ normalizedFilters, hasActiveFilters, applyFilters, clearFilters, buildHref, buildPageHref }`. **Ola 3A addition:** `buildPageHref(page: number): string` composes `buildFilterQueryParams(normalizedFilters)` + `page` (backed by a pure helper in `conversation-utils.ts`) so pagination links (`<Link href=...>`) preserve all active filters.
  - **`activeFilterCount` vs `hasActiveFilters` (intentional divergence):** `activeFilterCount` counts **only** advanced filters reserved for the future sidebar (`channels`, `status`, `category`, `assigned_agent_uuid`, `ai_state`, `window`), excluding `tab`, `q`, and `inbox_uuids` (which have dedicated controls). `hasActiveFilters` (from `useConversationFilters`) continues to include `tab`, `q`, and `inbox_uuids`.
  - `useConversationsRealtime` currently returns `{ liveConversations, liveSelectedConversation, typingIndicators, connectionStatus, liveAvailability, nowMs, handleComposerMessageCreated }`. **Ola 3A addition:** export a stable `setAvailability: (availability: string) => void` callback dispatching `{ type: 'set-availability', availability }`. Note that `nowMs` is initialized in `initialConversationLiveState` and refreshed inside `useEffect` (`dispatch({ type: 'set-clock', nowMs: Date.now() })`) to avoid SSR hydration mismatches.
- **Component contracts:**
  - `AppLayoutProps`: `{ title?: string; fullHeight?: boolean; availability?: string; connectionStatus?: ConnectionStatus; onAvailabilityChange?: (next: AgentAvailability) => void; children: ReactNode }`.
  - `InboxScopeRibbonProps`: `{ inboxes: readonly (ConversationInbox | Inbox)[]; selectedInboxUuids: readonly string[]; filteredTotal: number; locale: SupportedLocale; onToggleInbox: (uuid: string) => void; onClearInboxes: () => void }`.
  - `ConversationsToolbarProps`: `{ activeTab?: ConversationTab | ''; tabCounts?: ConversationTabCounts; searchQuery: string; activeFilterCount: number; connectionStatus?: ConnectionStatus; locale: SupportedLocale; onTabChange: (tab: ConversationTab) => void; onSearchChange: (q: string) => void; onToggleFilters?: () => void; onClearFilters?: () => void }`.
    - **`activeFilterCount` formula:** count only advanced filters (`channels.length > 0`, `status !== ''`, `category.trim() !== ''`, `(assigned_agent_uuid ?? '').trim() !== ''`, `ai_state !== ''`, `window !== ''`). Exclude `tab`, `q`, and `inbox_uuids` because they have dedicated controls.
  - `ThreadListProps`: `{ conversations: readonly Conversation[]; pagination: PaginatedData<Conversation>; selectedConversationUuid: string | null; typingIndicators: Record<string, TypingIndicatorEntry>; hasActiveFilters: boolean; nowMs: number; locale: SupportedLocale; buildHref: (uuid: string | null) => string; buildPageHref: (page: number) => string; onClearFilters: () => void }`.
    - Must render `<nav aria-label="Conversation pagination">` with the translated `Page {current} of {last}` indicator (`Page 5 of 12` in `en`) and `<Link>` `Previous` / `Next` controls using `buildPageHref`.
  - **WhatsApp 24h window helper (`@/lib/conversation-utils`):**
    `getWhatsAppWindowState(conversation: { inbox: { channel: string }; messaging_window_expires_at?: string | null }, nowMs: number): 'none' | 'active' | 'expiring' | 'expired'`.
- **Errors & resilience:**
  - Failed `POST /locale` displays a non-destructive translated error (`locale.error`) without mutating confirmed state.
  - Failed `POST /presence/availability` leaves confirmed availability intact.
  - Realtime disconnects render the warning banner (`--warning-container`, `--on-warning-container`, `--warning-border`) only when `connectionStatus` is `disconnected` / `reconnecting` / `failed`.

## 4. Solution architecture
```mermaid
flowchart LR
    Page["Conversations/Index.tsx (bridge)"] --> Layout["AppLayout (52px Desktop / 1-row Mobile)"]
    Page --> Filters["useConversationFilters"]
    Page --> RT["useConversationsRealtime (+ setAvailability)"]
    RT -->|"liveAvailability, connectionStatus, setAvailability"| Layout
    Filters --> Ribbon["InboxScopeRibbon (CSS cap + Popover)"]
    Filters --> Toolbar["ConversationsToolbar (Tabs, Search, Filters N)"]
    RT -->|"connectionStatus"| Toolbar
    RT -->|"liveConversations, typingIndicators, nowMs"| List["ThreadList (@container, URL Links)"]
    List --> Row["ThreadRow (Desktop @container / Mobile 3-line)"]
    List --> Bridge["Legacy Thread Viewer + MessageComposer (unchanged)"]
```

- **Full-height bridge layout (`Conversations/Index.tsx`):**
  - `AppLayout.tsx` owns the global navbar (`52px` Desktop / 1-row Mobile). `Conversations/Index.tsx` **must NOT** re-render a navbar; it renders only the `InboxScopeRibbon` + `ConversationsToolbar` bands and the scrollable list/thread region (SKILL §3 `Scaffold` — discard the AST's navbar node).
  - Outer shell: `<AppLayout fullHeight>` (`h-dvh overflow-hidden flex flex-col`).
  - Workspace body: `flex-1 min-h-0 flex flex-col overflow-hidden`.
  - Fixed header bands: `InboxScopeRibbon` + `ConversationsToolbar` (`shrink-0`).
  - Main split/scrollable region: `flex-1 min-h-0 overflow-hidden grid` (or `flex`) where the list column scrolls via `flex-1 min-h-0 overflow-y-auto` and the bridge thread viewer (`L1223–L1726` + `MessageComposer`) and legacy `Create manual test conversation` card (`L566–L918`) live inside their own `min-h-0 overflow-y-auto` scroll container so nothing is clipped on any viewport.
- **Audit of existing tests and 3A → 3B bridge (`REQUIREMENTS.md §3.3`):**
  - `Index.pagination-errors.test.tsx`: asserts `navigation` role `'Conversation pagination'`, text `'Page 5 of 12'`, link roles `'Previous'` / `'Next'` (with valid `page` query params), `'No conversations match the current filters'`, and `<aside>` inputs `getByLabelText('Category')` / `getByLabelText('Status')`.
  - `Index.hardening-regression.test.tsx`: asserts `getByLabelText('Status')`, `getByRole('button', { name: 'Apply filters' })`, and `getByRole('button', { name: 'New conversation' })`.
  - `Index.extraction-regression.test.tsx`: covers extracted conversation list/filter/realtime regressions and must remain green with zero weakened assertions.
  - `Index.composer-remount.test.tsx`: targets only the thread viewer / `MessageComposer` — remains **untouched and passing**.
  - `Inboxes/Index.*.test.tsx`: mock `AppLayout` and remain **untouched and passing**.
  - **Bridge strategy for legacy `<aside>` filters (3A → 3B):** The legacy advanced filter panel (`Category`, `Status`, `Assigned agent UUID`, `Apply filters`, and `Reset`) **starts mounted and open by default on Desktop** (collapsible via `[Filters (N)]`), and the bridge preserves the `aria-label="Conversation list"` landmark, contact links as `<a href="/conversations/{uuid}...">`, `New conversation` button, `Open simulator` / `Customer message body`, and empty state `Select a conversation`. All of these are **explicit temporary authorized exceptions**, authorized by **`REQUIREMENTS.md §2` (bridge guardrail until Ola 4)**, which outranks `ui-ast-to-react/SKILL.md §5` ("what to discard") and `docs/ui-specs/krm_desk_design_system.md` per the SKILL's own §1 precedence (backend/domain invariants > normative rules > `ast.json`). They must not be removed during Ola 3A.
  - **Locale impact (`resolveLocale(undefined) === 'es'`):** Existing tests do not pass `locale: 'en'` in fixtures; update test fixtures to pass `locale: 'en'` where English strings are asserted (or explicitly assert localized strings) without weakening any behavioral check.
- **SSR-safe responsive pill cap (`InboxScopeRibbon`):**
  - Render up to 3 pills in the DOM: pill 1 uses `inline-flex`, pills 2–3 use `hidden md:inline-flex`.
  - Apply clamped overflow counts (`Math.max(0, total - 1)` on mobile, `Math.max(0, total - 3)` on desktop) and suppress the `+N more ▾` trigger when the count is `≤ 0` (using `md:hidden` when `2` or `3` inboxes are selected). Keep the inbox `<Popover>` accessible from the scope chip/trigger when `0` or `1` inboxes are selected — **zero** `window.matchMedia` in React state.
- **AST status warning:** `docs/ui-specs/krm_desk_design_system.md` and the `ast.json` mockups include `Pending`, but `Pending` **must never** be rendered anywhere in KRM-Desk (real statuses are strictly `open`, `abandoned`, `resolved`).
- **`jsdom` testing note:** Because `jsdom` does not evaluate CSS `@container` queries, `ThreadList.test.tsx` verifies DOM structure, ARIA attributes, data variants, and presence of responsive/`@container` classes (computed layout verification belongs to manual browser QA).
- **AST Verification Summary (read on disk):**
  - `docs/ui-specs/conversations/01-desktop-list/ast.json`: 2-part root (top chrome: `52px` navbar + ribbon + toolbar; scrollable list of conversation rows + pagination footer).
  - `docs/ui-specs/conversations/05-mobile-list/ast.json`: 5-band vertical stack (1-row header, 1-pill ribbon + `+N more` + count, `[Filters (N)]` + search row, horizontal scrollable tabs, 7-row sample list where each row has **3 lines**: line 1 contact + timestamp + unread badge, line 2 truncated preview, line 3 AI badge + inbox + WhatsApp 24h badge).
  - `docs/ui-specs/conversations/04-desktop-popovers/ast.json`: scoped strictly to the `+N more ▾` popover (channel micro-icon, inbox name, `open_count`/remove `×`, and `Show all inboxes` action).
- **Code patterns to follow:**
  - Strictly follow `.agents/skills/ui-ast-to-react/SKILL.md` (never copy `code.html`, raw `svgMarkup` paths, or empty `SizedBox` spacer `<div>`s; extract one repeatable template per mock list; pair `flex-1` with `min-w-0` / `min-h-0`).
  - Strictly typed React + TS (`0` `any`, `0` `@ts-ignore`, `0` `eslint-disable`).
  - Layer-1 White-Label tokens (`--primary`, `--primary-foreground`, `--accent`) and Layer-2 operational tokens (`--channel-*`, `--ai-*`, `--warning-*`, `--expired-*`, `--unread-badge`, `--emerald-dot`).
  - Flat `1px` hairline hierarchy, `4px` spacing rhythm, `tabular-nums` for counters/timestamps, `lucide-react` (`16px`, `strokeWidth={1.75}`).

## 5. Code example
```tsx
// AppLayout + bidirectional availability sync in Conversations/Index.tsx
<AppLayout
    title={pageTitle}
    fullHeight
    availability={liveAvailability}
    connectionStatus={connectionStatus}
    onAvailabilityChange={setAvailability}
>
    <div className="flex h-full min-h-0 flex-1 flex-col overflow-hidden">
        <div className="shrink-0">
            <InboxScopeRibbon
                inboxes={inboxes ?? []}
                selectedInboxUuids={normalizedFilters.inbox_uuids ?? []}
                filteredTotal={filteredTotal ?? conversations.total}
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
        </div>
        {/* flex-1 min-h-0 scroll regions for ThreadList + bridge thread viewer */}
    </div>
</AppLayout>
```

## 6. Impact on existing specs
| Spec | Impact | Action |
|---|---|---|
| `.sdd/core/specs/FRONTEND_UI.md` | Consumes Two-Layer tokens, Native i18n, AST protocol, and Realtime architecture in UI | No normative change required |
| `.sdd/core/CONVENTIONS.md` | Follows strict TS, hook decoupling, SSR safety, and Vitest-only conventions | No change required |
| `.sdd/core/SPEC.md` | Frontend visual renovation advances | During post-implementation `SPEC_UPDATE`, describe the current implemented state in strict present tense (no wave or cycle references) |

## 7. Acceptance criteria
- [ ] `AppLayout.tsx` renders `52px` Desktop / 1-row Mobile navbar, preserves White-Label tokens (`--primary`, `--primary-foreground`, `--accent`), uses `resources/js/i18n/` from `PageProps.locale` with safe fallbacks, and wires `POST /locale` + `POST /presence/availability` + `onAvailabilityChange` without breaking `Dashboard` or `Inboxes`.
- [ ] `useConversationsRealtime.ts` exposes a stable `setAvailability` updater and `conversation-utils.ts` exposes the pure `getWhatsAppWindowState` helper with unit tests.
- [ ] `InboxScopeRibbon.tsx`, `ConversationsToolbar.tsx`, `ThreadList.tsx`, and `ThreadRow.tsx` compile under strict TS with `0` `any`, `0` `@ts-ignore`, and `0` `eslint-disable` (no `scroll-area.tsx` added and no new `package.json` deps).
- [ ] `InboxScopeRibbon` enforces the 3-Desktop / 1-Mobile pill cap with clamped `Math.max(0, ...)` counts and pure Tailwind responsive classes (no `window.matchMedia`), keeping the popover accessible with `0`–`1` selected inboxes.
- [ ] `ConversationsToolbar` computes `activeFilterCount` strictly from advanced filters (`channels`, `status`, `category`, `assigned_agent_uuid`, `ai_state`, `window`) and cleanly cancels the `q` debounce on `Enter`, clear, tab change, and unmount.
- [ ] UI tasks follow `.agents/skills/ui-ast-to-react/SKILL.md` over `01-desktop-list`, `05-mobile-list`, and the `+N more ▾` popover of `04-desktop-popovers` using `shadcn/ui`, `lucide-react` (no raw `svgMarkup`), and Layer-1/Layer-2 semantic tokens (zero `code.html` copied, zero raw hex, zero `Pending`, zero empty spacer `<div>`s).
- [ ] `ThreadList`/`ThreadRow` uses `@container` progressive degradation on Desktop, 3-line layout on Mobile, URL-based pagination links (`<Link href=...>`), `--channel-*` micro-icons, AI mode (`Sofía IA` / `AI Paused` / `Human`), real DB status (`Open` / `Abandoned` / `Resolved`), WhatsApp 24h window badge, and `unread_count`.
- [ ] `Conversations/Index.tsx` integrates the new inbox shell inside `fullHeight` (`h-dvh overflow-hidden`) with isolated `min-h-0 overflow-y-auto` scroll regions keeping the bridge thread viewer (`L1223–L1726`), `MessageComposer` (zero remounts), and manual test card (`L566–L918`) operational until Ola 4.
- [ ] `resources/js/i18n/{es,en}.ts` keeps exact compile-time key parity and zero hydration mismatch (`npm run build:ssr` exits `0`).
- [ ] `git diff --name-only` confirms **0 changes in `*.go`**, **0 changes in `MessageComposer.tsx`**, and **0 changes in `docs/ui-specs/**`**.
- [ ] New unit/component tests (`AppLayout.test.tsx`, `InboxScopeRibbon.test.tsx`, `ConversationsToolbar.test.tsx`, `ThreadList.test.tsx`) and all existing suites pass (`>= 164` tests).
- [ ] All CLI gates pass with exit `0`: `npm run types:check`, `npm run check` (`0 errors / 0 warnings`), `npm run build`, `npm run build:ssr` (`0` `*.test*` chunks), `npx vitest run`.

## 8. Implementation notes
1. Add any missing `es`/`en` keys in `resources/js/i18n/{es,en}.ts`, add `getWhatsAppWindowState`, `buildPageHref`, and the `Record<InboxChannel, string>` channel color-class map in `conversation-utils.ts` (+ unit tests), expose `buildPageHref` from `useConversationFilters.ts`, and export `setAvailability` from `useConversationsRealtime.ts`.
2. Update `AppLayout.tsx` (with safe fallbacks and optional `fullHeight`/`availability`/`connectionStatus`/`onAvailabilityChange`) + write `AppLayout.test.tsx`.
3. Implement `InboxScopeRibbon.tsx`, `ConversationsToolbar.tsx`, `ThreadList.tsx`, and `ThreadRow.tsx` + their dedicated Vitest test files (verifying DOM/ARIA/variants/`@container` classes in `jsdom`).
4. Wire the new components into `Conversations/Index.tsx` with the `fullHeight` scroll bridge and the default-open collapsible legacy `<aside>` filters bridge (`Category`, `Status`, `Assigned agent UUID`, `Apply filters`, `Reset`).
5. Update test fixtures that assert English copy to pass `locale: 'en'`, verify all regression suites (including `Index.extraction-regression.test.tsx`) and CLI gates.
