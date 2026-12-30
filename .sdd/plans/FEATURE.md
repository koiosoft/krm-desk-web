---
description: Feature plan — Sprint 2B-2B Ola 1 (2B-2B.1): frontend foundations for PR-7 /conversations redesign — semantic Layer-2 CSS tokens, 9 missing shadcn/ui primitives, contract 000200 TypeScript delta, native typed i18n module, and updatePresenceAvailability client. Zero Go changes, zero visual/DOM regression.
category: SDD
run_ui: true
---

# Feature Plan

## 0. Summary

Ola 1 builds the **foundations** that the modular redesign of `/conversations` (`PR-7`) will consume, without changing a single pixel of the three protected surfaces (`Conversations/Index.tsx`, `Inboxes/Index.tsx`, `AppLayout.tsx`). It delivers the Layer-2 semantic CSS token system (operational status/AI/channel palette that is orthogonal to the tenant's white-label `--primary`), the 9 missing `shadcn/ui` primitives, the additive TypeScript delta for contract `000200`, a dependency-free typed i18n module (`es`/`en` + `POST /locale`), and the `POST /presence/availability` client. The value is that Olas 2–4 can then delete the monolith without ever inventing a token, a primitive, a type, or a translation key on the fly.

## 1. Scope

### In scope

**B1 — Layer-2 semantic tokens (`resources/css/app.css`)**
- Keep `:root`, `.dark`, and `@theme inline` Layer-1 `shadcn/ui` tokens byte-identical, and never touch `--primary`, `--primary-foreground`, `--accent` (injected at runtime by `AppLayout.tsx` L71–L83 + `resources/js/lib/brand.ts`).
- Add the 24 Layer-2 operational tokens in `:root` with the frozen palette hexes from `docs/ui-specs/krm_desk_design_system.md`, plus a legible `.dark` variant, plus a `--color-*` mapping in `@theme inline` so Tailwind v4 can emit `bg-ai-container`, `text-on-warning-container`, `border-note-border`, etc.
- Token names follow **REQUIREMENTS.md**, not the design-system yaml: channel micro-icons are `--channel-whatsapp`, `--channel-instagram`, `--channel-mercadolibre`, `--channel-livechat`, `--channel-email` (the design system calls the first four `whatsapp-brand`/`instagram-brand`/`mercadolibre-brand`/`livechat-brand` and defines **no** email token).
- Update `.sdd/core/specs/FRONTEND_UI.md` with the normative two-layer token doctrine, the i18n module convention, and the AST consumption protocol (exact normative text in §6).

**B2 — 9 missing `shadcn/ui` primitives (`resources/js/components/ui/`)**
- New files: `popover.tsx`, `sheet.tsx`, `select.tsx`, `tabs.tsx`, `tooltip.tsx`, `separator.tsx`, `textarea.tsx`, `dialog.tsx`, `checkbox.tsx`.
- **Zero new entries in `package.json`** — every Radix primitive they need is already re-exported by the umbrella `radix-ui` package the existing 7 primitives import from (`import { Dialog as DialogPrimitive } from 'radix-ui'`).
- `sheet.tsx` is not a Radix primitive: it is a shadcn-style wrapper composing `Dialog` with a `side` prop, supporting `side="bottom"` for the mobile Bottom Sheets.
- `scroll-area.tsx` is **deferred to Ola 3** (`ScrollArea` is available in `radix-ui`, but no file in this wave consumes it).

**B3 — Contract `000200` TypeScript delta (`resources/js/types/`)**
- `conversation.ts`: add `AIControlState`, `ConversationTab`, `ConversationWindowFilter`, `ConversationTabCounts`, `AITurnTrace` — the **full 13-field projection** serialized by `handlers/conversations/ai_turn_traces.go :: AITurnTraceProp`, since the written contract doc omits the field list; extend `Conversation`, `ConversationsPageProps`, `ConversationFilters`. All 6 new filter fields are **optional**.
- `tenant.ts`: add `locale?: string` and `supported_locales?: string[]` to `PageProps`.
- `agent.ts`: declare `export type AgentAvailability = 'online' | 'away' | 'offline'` — the single source of truth. Re-export from `types/index.ts` and from `lib/presence.ts`.
- `types/index.ts`: re-export every new public type and const.
- Leave `AvailabilityUpdatedEvent.availability` and `Membership.availability` as `string` in this wave (narrowing them would force edits to `Index.tsx`, `Dashboard.tsx`, and `AppLayout.tsx`, which are protected).
- All fields already on disk (`TenantSummary.default_locale`, `Inbox.open_count`, `ConversationInbox.open_count`, `Message.system_event`, `Message.system_params`, `AITurnTraceChunk.item_title`) remain untouched.

**B4 — Native typed i18n module (`resources/js/i18n/`)**
- `es.ts` (master dictionary, `as const`), `en.ts` (typed strictly against `keyof typeof es` so `tsc --noEmit` proves parity), `index.ts` (locale resolution, translator, system-event formatter, `POST /locale` client).
- Pure layer + unit tests. **No production component imports it in this wave** (the protected surfaces must not change), so no `useLocale` hook is exported yet.
- `updateUserLocale` uses plain `fetch`, never `@inertiajs/react`.

**B5 — Availability client (`resources/js/lib/presence.ts`)**
- Add `updatePresenceAvailability(availability)` + re-export `AgentAvailability`. Keep `startPresenceHeartbeat`, `stopPresenceHeartbeat`, `sendPresenceHeartbeat`, `sendPresenceDisconnect` byte-identical.

**B6 — Tests (`run_ui: true`, exclusively `npx vitest run` in `jsdom`)**
- New: `resources/js/i18n/i18n.test.ts` (parity, interpolation, the 8 system events + fallback, `POST /locale` + SSR guard).
- New: `resources/js/lib/presence.availability.test.ts` (`POST /presence/availability` + CSRF/`X-Socket-ID` headers + SSR guard + no `socket_id` in the body).
- New: `resources/js/components/ui/primitives.test.tsx` (render coverage for the 9 primitives: `Sheet` default/side variants, `Dialog` accessibility, `Select`/`Tabs`/`Checkbox`/`Textarea`/`Separator`/`Popover`/`Tooltip` behavior, `data-slot` and `className` merging). Kept out of `Index.additive-props.test.tsx`, which stays a conversations contract test.
- Rewritten: `resources/js/pages/Conversations/Index.additive-props.test.tsx` — drop every duplicated local interface and consume the `000200` fields straight from `@/types`.
- All 52 existing `it`/`test` cases across the 8 test files must stay green.

### Out of scope (with rationale)

- **Any `*.go` change** — every endpoint (`POST /locale`, `POST /presence/availability`, …) already exists and is contract-verified. Hard guardrail.
- **Any visual or DOM change** to `Conversations/Index.tsx` (2,739 lines), `Inboxes/Index.tsx`, or `AppLayout.tsx` — including their `aria-label`s. This is the zero-regression guarantee of the wave.
- **Strangler Fig hook extraction** (`useConversationFilters`, `useConversationsRealtime`, `conversation-utils.ts`, `ConversationBadges.tsx`) → Ola 2 (`2B-2B.2`).
- **New `AppLayout`, inbox ribbon, toolbar, `ThreadList`/`ThreadRow`** → Ola 3A (`2B-2B.3A`).
- **Filters Sidebar / Bottom Sheet, `ScrollArea`, `router.reload({ only: ['locale'] })` selector wiring** → Ola 3B (`2B-2B.3B`).
- **New `<ConversationDetail/>`, the `(i)` panel, `ai_turn_traces` rendering, retirement of the monolith / legacy test cards** → Ola 4 (`2B-2B.4`).
- **`resources/js/ssr.tsx`** — must not be created; `npm run build:ssr` must keep exiting `0` over the existing `app.tsx` entry.
- **`react-i18next` (or any external i18n library), Vue, Pinia, `code.html` markup, `ColorARGB` literals** — prohibited by the requirements and the stack guardrail.
- **`docs/architecture/frontend/` update** — post-Ola 4 closure.
- **`.reversa/`, `_reversa_sdd/`, `_reversa_docs/`** — Clean Room / AGPLv3 exclusion.

### Assumptions and dependencies

- **Baseline:** post-`FEATURE-2026-12-30-120419` / migration `000200`; `git status` clean on `main` for `resources/js` and `resources/css`.
- **Assumption (ratified):** token names come from REQUIREMENTS.md, palette hexes from `docs/ui-specs/krm_desk_design_system.md`. Where the two disagree on a name, the requirement wins.
- **Assumption (ratified):** `AgentAvailability` is **not** wired into `AvailabilityUpdatedEvent.availability` or `Membership.availability` in this wave; they stay `string` so `Dashboard.tsx` L23–L28 and `Index.tsx` L432–L442 keep compiling untouched.
- **Assumption (ratified):** the 6 new `ConversationFilters` fields are optional; `ConversationsPageProps.filters` therefore stays backward-compatible with every existing fixture.
- **Assumption (ratified):** `--emerald-dot` and `--unread-badge` are Layer-2 **fixed** operational tokens; they are never derived from the tenant's `--primary`.
- **Assumption (ratified):** the 24 `.dark` values in §2.1 are **approved** (2026-12-30, reviewer sign-off). They are no longer a proposal and `app.css` may be written against them as-is — no further approval gate.
- **Dependency:** `.sdd/core/specs/FRONTEND_UI.md` is updated inside this same wave (§6) — the token doctrine is what makes the naming decision normative rather than a code comment.
- **Dependency:** `lucide-react` and `class-variance-authority` are already installed; the 9 primitives consume both exactly like the existing 7.
- **Dependency:** `vitest.config.ts` aliases `@` → `resources/js` and includes `resources/js/**/*.test.{ts,tsx}`; new test files need no config change.
- **Risk that is accepted, not mitigated:** `vite.config.ts` sets `lint.denyWarnings: true`, `typeAware: true`, `typeCheck: true`, so a single `any`, an unbound-method warning, or a `no-base-to-string` slips fails the gate. Every new file must therefore be written to the same standard as the existing primitives from the first draft.

## 2. Data model

No database surface is touched (0 migrations, 0 Go). "Data model" here is the **type and token contract** the wave establishes.

### 2.1 Layer-2 CSS tokens (`resources/css/app.css`)

Block placement: 24 declarations appended at the end of the existing `:root { … }` block; 24 at the end of the existing `.dark { … }` block; 24 `--color-*` mappings appended inside the existing `@theme inline { … }` block. No existing declaration is reordered, renamed, or removed.

| Token (`:root`) | `:root` value (design system) | `.dark` value **(approved)** | `@theme inline` mapping | Used by (later waves) |
|---|---|---|---|---|
| `--surface` | `#FFFFFF` | `#141414` | `--color-surface: var(--surface)` | workspace surfaces |
| `--border-strong` | `#CBD5E1` | `#3F3F46` | `--color-border-strong` | active row / focused divider |
| `--on-surface-variant` | `#475569` | `#A1A1AA` | `--color-on-surface-variant` | secondary text |
| `--on-surface-subtle` | `#64748B` | `#71717A` | `--color-on-surface-subtle` | timestamps, meta |
| `--ai-container` | `#EEF2FF` | `#1E1B4B` | `--color-ai-container` | `Sofía IA` pill bg |
| `--on-ai-container` | `#4338CA` | `#C7D2FE` | `--color-on-ai-container` | `Sofía IA` pill text |
| `--ai-border` | `#C7D2FE` | `#3730A3` | `--color-ai-border` | `Sofía IA` pill border |
| `--warning-container` | `#FEF3C7` | `#422006` | `--color-warning-container` | AI Paused / `<4h` / Reverb banner |
| `--on-warning-container` | `#B45309` | `#FCD34D` | `--color-on-warning-container` | warning text |
| `--warning-border` | `#FDE68A` | `#78350F` | `--color-warning-border` | warning border |
| `--expired-container` | `#FEF2F2` | `#450A0A` | `--color-expired-container` | `24h expired` bg |
| `--on-expired-container` | `#B91C1C` | `#FCA5A5` | `--color-on-expired-container` | expired text |
| `--expired-border` | `#FECACA` | `#7F1D1D` | `--color-expired-border` | expired border |
| `--note-container` | `#FEFCE8` | `#3F2E00` | `--color-note-container` | internal note / JEV handoff (distinct from `--warning-container` in dark) |
| `--on-note-container` | `#854D0E` | `#FDE68A` | `--color-on-note-container` | note text |
| `--note-border` | `#FEF08A` | `#854D0E` | `--color-note-border` | note border (reads against `#3F2E00`) |
| `--unread-badge` | `#2563EB` | `#2563EB` | `--color-unread-badge` | unread counter bg (Layer-2 fixed) |
| `--on-unread-badge` | `#FFFFFF` | `#FFFFFF` | `--color-on-unread-badge` | unread counter text |
| `--emerald-dot` | `#10B981` | `#10B981` | `--color-emerald-dot` | online / Reverb connected dot (Layer-2 fixed) |
| `--channel-whatsapp` | `#16A34A` | `#22C55E` | `--color-channel-whatsapp` | channel micro-icon |
| `--channel-instagram` | `#DB2777` | `#EC4899` | `--color-channel-instagram` | channel micro-icon |
| `--channel-mercadolibre` | `#D97706` | `#F59E0B` | `--color-channel-mercadolibre` | channel micro-icon |
| `--channel-livechat` | `#475569` | `#94A3B8` | `--color-channel-livechat` | channel micro-icon |
| `--channel-email` | `#475569` | `#94A3B8` | `--color-channel-email` | channel micro-icon |

**Count reconciliation.** The requirements enumerate 24 names, grouped as 4 + 3 + 3 + 3 + 3 + 3 + 5. Two facts make the number 24: `--surface`, `--border-strong`, `--on-surface-variant`, `--on-surface-subtle` are 4 (not the 3 a first reading suggests), and `--unread-badge` / `--on-unread-badge` / `--emerald-dot` are 3. **All 24 names must be present**; the two "fixed" ones (`--emerald-dot`, `--unread-badge`) keep identical values in `.dark` by design.

**Hex policy.** `:root` values are literal hex from the design system (`#FFFFFF`), not `oklch()`. This is a deliberate divergence from the Layer-1 tokens (which are `oklch`) because the palette is frozen and compared verbatim against `krm_desk_design_system.md` during review. `app.css` may keep them adjacent to the existing `oklch` block without conversion.

**White-label isolation invariant.** `AppLayout.tsx` L71–L83 writes `--primary`, `--primary-foreground`, `--accent` onto `document.documentElement` at runtime. No Layer-2 token name may collide with those three, nor with any Layer-1 name. The 24 names above satisfy this by construction; the review check is a `grep` for `--primary|--accent` inside the new block.

### 2.2 TypeScript contract delta

| Entity | Fields | Relationships | Migration |
|---|---|---|---|
| `AgentAvailability` (new, `types/agent.ts`) | `'online' \| 'away' \| 'offline'` | single source of truth; re-exported by `types/index.ts` and `lib/presence.ts`; **not** yet used to narrow `AvailabilityUpdatedEvent.availability` or `Membership.availability` | none (additive) |
| `AIControlState` (new, `types/conversation.ts`) | `'ai_active' \| 'ai_paused' \| 'human'` | value of `Conversation.ai_control_state` | none |
| `ConversationTab` (new) | `'open' \| 'unassigned' \| 'mine' \| 'closed'` | value of `ConversationFilters.tab`; keys of `ConversationTabCounts` | none |
| `ConversationWindowFilter` (new) | `'expiring' \| 'expired'` | value of `ConversationFilters.window` | none |
| `ConversationTabCounts` (new) | `open: number; unassigned: number; mine: number; closed: number` | value of `ConversationsPageProps.tab_counts` | none |
| `AITurnTrace` (new) | **all 13 fields of `AITurnTraceProp`**: `uuid: string; outcome: string; retrieved_chunks: AITurnTraceChunk[]; trigger_message_uuid?: string \| null; response_message_uuid?: string \| null; agent_name?: string \| null; jev_verdict?: string \| null; reason?: string \| null; retrieval_mode?: string \| null; retry_count?: number; total_tokens?: number \| null; total_latency_ms?: number \| null; created_at?: string` | element of `ConversationsPageProps.ai_turn_traces`; `retrieved_chunks` uses the existing `AITurnTraceChunk`; the five `*_uuid`/text/`*_count`/`*_ms` fields are nullable in Go (`*string`/`*int`) except `retry_count` (`int`) | none |
| `Conversation` (extended) | `+ unread_count?: number; + ai_paused?: boolean; + ai_pause_reason?: string \| null; + ai_control_state?: AIControlState` | `ai_control_state` is the derived projection of `ai_paused` + assignment | none |
| `ConversationsPageProps` (extended) | `+ tab_counts?: ConversationTabCounts; + filtered_total?: number; + ai_turn_traces?: AITurnTrace[]` | `filtered_total` ≤ `conversations.total` | none |
| `ConversationFilters` (extended) | `+ inbox_uuids?: string[]; + channels?: string[]; + tab?: ConversationTab \| ''; + ai_state?: AIControlState \| ''; + window?: ConversationWindowFilter \| ''; + q?: string` | the 3 existing required fields (`category`, `status`, `assigned_agent_uuid`) stay required | none |
| `PageProps` (extended, `types/tenant.ts`) | `+ locale?: string; + supported_locales?: string[]` | mirrors the shared Inertia props from `bootstrap/app.go` | none |
| `types/index.ts` (extended) | re-export `AgentAvailability`, `AIControlState`, `ConversationTab`, `ConversationTabCounts`, `ConversationWindowFilter`, `AITurnTrace` (and, if exported as consts, their value tuples) | stays the single public barrel | none |

**Optionality policy.** Every field the 000200 contract adds to an existing interface is `?`-optional. Rationale: `ConversationsPageProps.filters` is constructed by hand in `Index.additive-props.test.tsx`, and `Conversation` is constructed by hand in four test files. Mandatory additions would cascade edits into test files this wave is not allowed to refactor beyond the one named in §7.

## 3. Contracts

### 3.1 HTTP contracts consumed (no new routes)

| Endpoint | Request | Response | Error | Owner |
|---|---|---|---|---|
| `POST /locale` | `headers`: `Accept: application/json` (via `readCsrfHeaders()`), `Content-Type: application/json`, CSRF meta/`XSRF-TOKEN`; `credentials: 'same-origin'`; body `{"locale": "es" \| "en"}` | `200 {"locale": "es"}` → returns the confirmed locale | `422` on invalid/empty locale (never mutates DB); non-`ok` → typed error thrown; SSR → resolves `null` | `i18n/index.ts :: updateUserLocale` |
| `POST /presence/availability` | `headers`: `Accept: application/json` (via `readCsrfHeaders()`), `Content-Type: application/json`, CSRF headers, **`X-Socket-ID` only when `getRealtimeSocketId()` is non-empty**; `credentials: 'same-origin'`; body `{"availability": "online" \| "away" \| "offline"}` — **no `socket_id` key** | `200 {"availability": "online", "last_active_at": "…"}` | `422` on invalid availability; `403`/`401` on missing auth; SSR → returns `null` without calling `fetch` | `lib/presence.ts :: updatePresenceAvailability` |

> `postPresenceJson` is **not** reusable for availability: it is private, hard-codes `body: JSON.stringify({ socket_id })`, and returns `null` when `socketId` normalizes to empty. Availability updates must still work for an agent who has no live socket. `updatePresenceAvailability` therefore carries its own `fetch` call.

### 3.2 Module exports added

```ts
// resources/js/types/agent.ts
export type AgentAvailability = 'online' | 'away' | 'offline';

// resources/js/types/index.ts  (additive)
export type { AgentAvailability } from './agent';
export type {
  AIControlState, ConversationTab, ConversationTabCounts,
  ConversationWindowFilter, AITurnTrace,
} from './conversation';

// resources/js/lib/presence.ts  (additive)
export const PRESENCE_AVAILABILITY_ENDPOINT = '/presence/availability';
export type { AgentAvailability } from '@/types';
export interface PresenceAvailabilityResponse {
  availability: string;
  last_active_at: string | null;
}
export function updatePresenceAvailability(
  availability: AgentAvailability,
): Promise<PresenceAvailabilityResponse | null>;

// resources/js/i18n/index.ts
export const SUPPORTED_LOCALES = ['es', 'en'] as const;
export type SupportedLocale = (typeof SUPPORTED_LOCALES)[number];
export const DEFAULT_LOCALE: SupportedLocale = 'es';
export type TranslationKey = keyof typeof es;
export type Translator = (key: TranslationKey, params?: Record<string, string>) => string;
export function resolveLocale(locale?: string | null): SupportedLocale;
export function t(locale: SupportedLocale, key: TranslationKey, params?: Record<string, string>): string;
export function createTranslator(locale: SupportedLocale): Translator;
export function formatSystemEvent(
  locale: SupportedLocale,
  systemEvent: string | null | undefined,
  systemParams: Record<string, string> | null | undefined,
  fallbackBody: string | null | undefined,
): string;
export class LocaleUpdateError extends Error {}
export function updateUserLocale(locale: SupportedLocale): Promise<{ locale: SupportedLocale } | null>;
```

### 3.3 i18n dictionary contract

- `es.ts` is the master, declared `as const`; `en.ts` is `satisfies Record<keyof typeof es, string>` (or an equivalent type-level assertion) so a missing or extra key is a **compile** error, not a test failure.
- Key namespaces (all in Spanish neutral LATAM for `es`): `nav.*` (AppLayout), `availability.*` (`online`/`away`/`offline`), `locale.*` (language selector), `systemEvent.*` (one key per code, below), `status.*` (`open`, `abandoned`, `resolved` — **no** `Pending`), `ai.*` (`ai_active`, `ai_paused`, `human`), `conversations.*` (ribbon, tabs, filter sections, AI/resolve actions, 24h window, composer `reply`/`internal_note`, `(i)` panel headings, Reverb reconnection banner).
- `systemEvent.*` covers the **8 closed ASCII codes** from `models/system_event.go`, verbatim: `inactivity_abandoned`, `reopen_human_to_bot`, `human_takeover`, `return_to_ai`, `agent_assigned`, `jev_handoff`, `media_policy_handoff`, `ai_fallback_handoff`. Parameter whitelist is exactly `agent_name` and `reason` (≤ 200 runes, sanitized by the backend).
- Interpolation is `{param}` substitution over plain text. No HTML, no rich text, no pluralization engine.
- `formatSystemEvent` returns `fallbackBody` verbatim when the code is `null`, empty, or not one of the 8; it never throws and never returns a raw `systemEvent.*` key.
- `resolveLocale` is deterministic and SSR-safe: it never reads `navigator.language`, `localStorage`, or `document`. Unknown/null/undefined → `'es'`.

### 3.4 UI primitive contracts

Every new file in `resources/js/components/ui/` follows the existing house style exactly, as established by the 7 current primitives:

- `import * as React from 'react'` — no default React import.
- Radix via the umbrella barrel only: `import { Popover as PopoverPrimitive } from 'radix-ui'`.
- `import { cn } from '@/lib/utils'`; `class-variance-authority` where variants exist (mirroring `badge.tsx` / `button.tsx`).
- `data-slot="<kebab-name>"` on every exported root, matching `data-slot="badge"` / `data-slot="dropdown-menu-content"`.
- Semantic Tailwind classes only (`bg-popover`, `text-popover-foreground`, `border-border`, `ring-ring/50`) — never a raw hex or a Tailwind palette color like `bg-slate-900`.
- Named `function` exports (not arrow consts), named export list at the bottom.
- Strict types, no `any`, no non-null assertion on a Radix ref.
- SSR-safe: no module-scope access to `window`, `document`, or a Radix imperative handle; nothing that runs outside an effect at import time.
- `sheet.tsx` signature: `Sheet`, `SheetTrigger`, `SheetClose`, `SheetPortal`, `SheetOverlay`, `SheetContent` (with `side?: 'top' | 'right' | 'bottom' | 'left'`, default `'right'`), `SheetHeader`, `SheetFooter`, `SheetTitle`, `SheetDescription` — a `Dialog` composition, not a Radix primitive.
- `select.tsx` exposes `Select`, `SelectTrigger`, `SelectValue`, `SelectContent`, `SelectGroup`, `SelectLabel`, `SelectItem`, `SelectSeparator`, `SelectScrollUpButton`, `SelectScrollDownButton`.

## 4. Solution architecture

```mermaid
flowchart LR
  subgraph CSS["Layer 2 tokens (resources/css/app.css)"]
    T1[":root 24 semantic tokens"]
    T2[".dark 24 legible variants"]
    T3["@theme inline --color-* mappings"]
    T1 --> T3
    T2 --> T3
  end

  subgraph UI["9 shadcn/ui primitives"]
    P1["popover · sheet(bottom) · select · tabs · tooltip · separator · textarea · dialog · checkbox"]
  end

  subgraph TYPES["Contract 000200 (resources/js/types/)"]
    Y1["agent.ts · AgentAvailability"]
    Y2["conversation.ts · AIControlState · ConversationTab · ConversationTabCounts · ConversationWindowFilter · AITurnTrace"]
    Y3["tenant.ts · PageProps.locale / supported_locales"]
    Y4["index.ts · single public barrel"]
    Y1 --> Y4
    Y2 --> Y4
    Y3 --> Y4
  end

  subgraph I18N["resources/js/i18n/ (pure layer)"]
    I1["es.ts master as const"]
    I2["en.ts typed against keyof typeof es"]
    I3["index.ts: resolveLocale · t · createTranslator · formatSystemEvent · updateUserLocale"]
    I1 --> I3
    I2 --> I3
  end

  subgraph LIB["resources/js/lib/"]
    L1["presence.ts · updatePresenceAvailability"]
    L2["realtime.ts · readCsrfHeaders · isBrowser · getRealtimeSocketId"]
    L3["utils.ts · cn"]
  end

  T3 --> P1
  L3 --> P1
  Y4 --> I3
  Y1 --> L1
  L2 --> I3
  L2 --> L1

  I3 -->|"POST /locale"| BE[(Backend contract 000200)]
  L1 -->|"POST /presence/availability"| BE

  P1 -.->|"consumed by"| W2["Ola 2-4 components"]
  I3 -.->|"consumed by"| W2
  Y4 -.->|"consumed by"| W2

  GUARD["PROTECTED — untouched this wave: Conversations/Index.tsx · Inboxes/Index.tsx · AppLayout.tsx"]
```

### Decisions

| # | Decision | Rationale |
|---|---|---|
| D1 | Zero new npm dependencies | `radix-ui ^1.9.1` already re-exports `Dialog`, `Popover`, `Select`, `Tabs`, `Tooltip`, `Separator`, `Checkbox`, `ScrollArea`, `Portal`. Adding `@radix-ui/react-*` packages would fork the import style of the existing 7 primitives. |
| D2 | `sheet.tsx` is a `Dialog` composition, not a Radix import | No `Sheet` primitive exists in Radix; shadcn's `Sheet` is a `Dialog` with a `side` variant. `side="bottom"` is the mobile Bottom Sheet the frozen screens require. |
| D3 | `scroll-area.tsx` deferred to Ola 3 | No consumer in this wave; adding it now would ship an untested primitive and inflate the zero-regression surface. |
| D4 | 24 tokens, names from REQUIREMENTS.md, hexes from the design system | The two sources disagree on the channel names, and the design system has no email token at all. Requirement names win; the design system owns the palette. |
| D5 | `--emerald-dot` and `--unread-badge` are Layer-2 **fixed** | White-label brand injection touches only `--primary`, `--primary-foreground`, `--accent`. Deriving a counter/dot color from `--primary` would make the unread badge inherit the tenant's brand and break the frozen contrast pairs. |
| D6 | Layer-2 hexes are literal in `:root`, not `oklch()` | The palette is frozen and reviewed verbatim against `krm_desk_design_system.md`. Conversion would obscure the review. |
| D7 | Six new `ConversationFilters` fields are optional | Preserves every hand-built fixture in 4 test files without edits outside this wave's scope. |
| D8 | `AgentAvailability` is declared but not used to narrow existing `string` fields | Narrowing `AvailabilityUpdatedEvent.availability` / `Membership.availability` would force edits inside `Index.tsx`, `Dashboard.tsx`, `AppLayout.tsx` — the protected files. |
| D9 | i18n ships as a pure layer with no consumers | The protected surfaces must not change, so wiring a `useLocale` hook would create dead code and risk an accidental import. |
| D10 | `updateUserLocale` uses `fetch`, never `@inertiajs/react` | `POST /locale` answers `303 + ClearHistory` when it detects `X-Inertia`; sending `Accept: application/json` keeps it on the `200 {"locale": …}` branch and keeps `i18n/` free of a framework coupling. |
| D11 | `updatePresenceAvailability` does **not** reuse `postPresenceJson` | That helper hard-codes `socket_id` in the body and bails out when the socket id normalizes to empty. Availability must work with no live socket. |
| D12 | `X-Socket-ID` is attached **only** when `getRealtimeSocketId()` returns a non-empty trimmed string | Mirrors the existing pattern in `Index.tsx` L1417–L1420 and `MessageComposer.tsx` L60–L63; avoids sending the literal header value `"null"`/`""`. |
| D13 | SSR safety is per-callsite, not `resources/js/ssr.tsx` | No `ssr.tsx` exists and none may be created. Every new helper guards `window`/`document`/`localStorage` with `isBrowser()` or inside `useEffect`. |
| D14 | Tests rewritten to consume `@/types`, not local mirrors | The duplicate-interface mirror in `Index.additive-props.test.tsx` is exactly what hides a broken contract delta. |
| D15 | `AITurnTrace` is typed with all **13** fields from `handlers/conversations/ai_turn_traces.go :: AITurnTraceProp`, not the 4 the contract doc implies | `docs/architecture/contracts/inertia-and-http.md` names only `retrieved_chunks` and never enumerates the trace fields; the Go struct is the only authoritative source. Typing 4 of 13 would force reopening `types/conversation.ts` in Ola 4 when the `(i)` panel renders `jev_verdict`, `retrieval_mode`, `total_tokens`, `total_latency_ms`, `agent_name`. |
| D16 | `updateUserLocale` hardens against `response.redirected` and a non-JSON `content-type`, not just `!response.ok` | An expired session can answer `200` with an HTML login page; `!response.ok` is false there and `response.json()` would throw a raw `SyntaxError` instead of the typed `LocaleUpdateError`. |
| D17 | `updatePresenceAvailability` wraps its `fetch` in `try/catch` with an optional `onError`, matching `postPresenceJson` | Without it a network failure or an invalid JSON body rejects the promise, contradicting the documented convention of resolving to `null` and reporting through a callback. |
| D18 | The 24 `.dark` values in §2.1 are **approved** and are the contract for `app.css`; `--note-container` is `#3F2E00` (not `#422006`) and `--note-border` is `#854D0E`, so the note pill stays distinguishable from the warning pill in dark mode | Reviewer sign-off 2026-12-30. Without the deviation, `--note-container` and `--warning-container` would share `#422006` and the two states would differ only by border. |
| D19 | `updateUserLocale` returns `Promise<{ locale: SupportedLocale } \| null>` and resolves `null` on the SSR path | The earlier `Promise<{ locale: SupportedLocale }>` signature forced the executor either to echo the requested locale as a fabricated "confirmation" — contradicting ACK054 — or to throw on SSR, contradicting the "zero fetch calls" AC. Resolving `null` mirrors `updatePresenceAvailability` and makes `null` mean "not confirmed by the server". |
| D20 | Primitive render coverage lives in a dedicated `resources/js/components/ui/primitives.test.tsx`, **approved in scope** (reviewer sign-off 2026-12-30), not inside `Index.additive-props.test.tsx` | `Index.additive-props.test.tsx` is a conversations contract test; hosting nine unrelated primitive suites there makes it unreadable and couples primitive coverage to one page. Adding one test file is compatible with the zero-regression guarantee because it touches no production surface. |

### Code patterns to follow

- **Primitive composition:** copy the `badge.tsx` / `button.tsx` shape — `cva` for variants, `Slot.Root` for `asChild`, `React.ComponentProps<'tag'>` for props, `data-slot` on the root, `cn(...)` for merging.
- **Radix import:** `import { Select as SelectPrimitive } from 'radix-ui'` — one barrel import, aliased per component, never per-submodule.
- **Naming:** `PascalCase` components, `camelCase` hooks/utilities (`CONVENTIONS.md` §3). Inertia prop keys stay `snake_case` in the types even though local variables are `camelCase`.
- **Fetch + CSRF:** the existing `readCsrfHeaders({ 'Content-Type': 'application/json' })` composition, then `credentials: 'same-origin'`, then a conditional `X-Socket-ID` — the exact block already used by `Index.tsx` L1414–L1420.
- **SSR guard:** the `if (!isBrowser() || typeof fetch !== 'function') return null;` shape from `presence.ts :: postPresenceJson`.
- **Error discipline:** `CONVENTIONS.md` §6 — errors are explicit and never swallowed. `updateUserLocale` throws a typed `LocaleUpdateError` when `!response.ok || response.redirected` or when the payload is not JSON; `updatePresenceAvailability` follows the existing `presence.ts` convention — `try/catch`, resolve to `null`, and surface via an optional `onError` callback — because its callers are fire-and-forget UI controls.
- **No `any`,** no `as unknown as` **in production code** (a test-only cast to inject fixtures remains acceptable and is already the established pattern).
- **Test style:** mirror `Index.additive-props.test.tsx` — `vi.mock` per boundary, `beforeEach` spy on `console.error`, `afterEach` `cleanup()`, assertions on visible text, `expect(consoleErrorSpy).not.toHaveBeenCalled()`.

## 5. Code example

Four illustrative excerpts of the proposed approach; not complete files.

**A. `resources/js/lib/presence.ts` — availability client (additive, appended after `sendPresenceDisconnect`)**

```ts
export const PRESENCE_AVAILABILITY_ENDPOINT = '/presence/availability';

export type { AgentAvailability } from '@/types';

export interface PresenceAvailabilityResponse {
    availability: string;
    last_active_at: string | null;
}

/**
 * Sends `POST /presence/availability` with the explicit target state.
 * Deliberately independent from `postPresenceJson`: that helper requires a
 * socket id in the body, and an agent may change availability with no live socket.
 * Safe to invoke during SSR (returns `null`).
 */
export async function updatePresenceAvailability(
    availability: AgentAvailability,
    options?: { onError?: (error: unknown) => void },
): Promise<PresenceAvailabilityResponse | null> {
    if (!isBrowser() || typeof fetch !== 'function') {
        return null;
    }

    try {
        const headers = readCsrfHeaders({ 'Content-Type': 'application/json' });
        const socketId = getRealtimeSocketId();
        if (typeof socketId === 'string' && socketId.trim().length > 0) {
            headers['X-Socket-ID'] = socketId.trim();
        }

        const response = await fetch(PRESENCE_AVAILABILITY_ENDPOINT, {
            method: 'POST',
            credentials: 'same-origin',
            headers,
            body: JSON.stringify({ availability }),
        });

        if (!response.ok || response.redirected) {
            options?.onError?.(new Error(`Presence availability request failed with status ${response.status}`));
            return null;
        }

        const contentType = response.headers.get('content-type') ?? '';
        if (!contentType.includes('application/json')) {
            return null;
        }

        return (await response.json()) as PresenceAvailabilityResponse;
    } catch (error) {
        options?.onError?.(error);
        return null;
    }
}
```

**B. `resources/js/i18n/index.ts` — translator and system-event formatter**

```ts
export const SUPPORTED_LOCALES = ['es', 'en'] as const;
export type SupportedLocale = (typeof SUPPORTED_LOCALES)[number];
export const DEFAULT_LOCALE: SupportedLocale = 'es';

const DICTIONARIES: Record<SupportedLocale, Record<TranslationKey, string>> = { es, en };

export function resolveLocale(locale?: string | null): SupportedLocale {
    const normalized = typeof locale === 'string' ? locale.trim().toLowerCase() : '';
    return (SUPPORTED_LOCALES as readonly string[]).includes(normalized)
        ? (normalized as SupportedLocale)
        : DEFAULT_LOCALE;
}

export function t(locale: SupportedLocale, key: TranslationKey, params?: Record<string, string>): string {
    const template = DICTIONARIES[locale][key] ?? DICTIONARIES[DEFAULT_LOCALE][key];
    if (!params) {
        return template;
    }
    return template.replace(/\{(\w+)\}/g, (match, name: string) =>
        Object.hasOwn(params, name) ? params[name] : match,
    );
}

const SYSTEM_EVENT_CODES = [
    'inactivity_abandoned', 'reopen_human_to_bot', 'human_takeover', 'return_to_ai',
    'agent_assigned', 'jev_handoff', 'media_policy_handoff', 'ai_fallback_handoff',
] as const;

export function formatSystemEvent(
    locale: SupportedLocale,
    systemEvent: string | null | undefined,
    systemParams: Record<string, string> | null | undefined,
    fallbackBody: string | null | undefined,
): string {
    const code = typeof systemEvent === 'string' ? systemEvent.trim() : '';
    if (!(SYSTEM_EVENT_CODES as readonly string[]).includes(code)) {
        return fallbackBody ?? '';
    }

    const allowed: Record<string, string> = {};
    for (const name of ['agent_name', 'reason']) {
        const value = systemParams?.[name];
        if (typeof value === 'string' && value.trim().length > 0) {
            allowed[name] = value.trim();
        }
    }

    return t(locale, `systemEvent.${code}` as TranslationKey, allowed);
}
```

**C. `resources/js/components/ui/sheet.tsx` — Dialog composition with a `side` variant**

```tsx
import * as React from 'react';
import { cva, type VariantProps } from 'class-variance-authority';
import { Dialog as DialogPrimitive } from 'radix-ui';

import { cn } from '@/lib/utils';

const sheetVariants = cva('fixed z-50 flex flex-col gap-4 bg-background shadow-lg', {
    variants: {
        side: {
            right: 'inset-y-0 right-0 h-full w-3/4 border-l sm:max-w-sm',
            left: 'inset-y-0 left-0 h-full w-3/4 border-r sm:max-w-sm',
            top: 'inset-x-0 top-0 border-b',
            bottom: 'inset-x-0 bottom-0 max-h-[85dvh] rounded-t-xl border-t',
        },
    },
    defaultVariants: { side: 'right' },
});

const Sheet = DialogPrimitive.Root;
const SheetTrigger = DialogPrimitive.Trigger;
const SheetClose = DialogPrimitive.Close;
const SheetPortal = DialogPrimitive.Portal;

function SheetOverlay({ className, ...props }: React.ComponentProps<typeof DialogPrimitive.Overlay>) {
    return (
        <DialogPrimitive.Overlay
            data-slot="sheet-overlay"
            className={cn('fixed inset-0 z-50 bg-black/50', className)}
            {...props}
        />
    );
}

function SheetContent({
    className,
    side = 'right',
    children,
    ...props
}: React.ComponentProps<typeof DialogPrimitive.Content> & VariantProps<typeof sheetVariants>) {
    return (
        <SheetPortal>
            <SheetOverlay />
            <DialogPrimitive.Content
                data-slot="sheet-content"
                data-side={side}
                className={cn(sheetVariants({ side }), className)}
                {...props}
            >
                {children}
            </DialogPrimitive.Content>
        </SheetPortal>
    );
}

export {
    Sheet, SheetTrigger, SheetClose, SheetPortal, SheetOverlay,
    SheetContent, SheetHeader, SheetFooter, SheetTitle, SheetDescription,
};
```

**D. The one durable contract test — `Index.additive-props.test.tsx` after the rewrite**

```tsx
import type {
    AITurnTrace, Agent, Contact, Conversation, ConversationDetail, ConversationFilters,
    ConversationInbox, ConversationsPageProps, PaginatedData, TenantSummary,
} from '@/types';

// Legacy props the backend sends but ConversationsPageProps does not declare yet.
// Everything from contract 000200 (locale, supported_locales, tab_counts, filtered_total,
// ai_turn_traces, unread_count, ai_control_state, open_count, system_event, system_params,
// item_title) is consumed straight from @/types, so this test doubles as a contract test:
// a field renamed or dropped on either side fails `tsc --noEmit`, not the assertion.
type LegacyIndexProps = ConversationsPageProps & {
    inboxes?: ConversationInbox[];
    agents?: Agent[];
    contacts?: Contact[];
    can_simulate_inbound?: boolean;
};
```

## 6. Impact on existing specs

| Spec | Impact | Action |
|---|---|---|
| `.sdd/core/SPEC.md` | None — §3 "SSR-Safe Localization Base" and §5 vocabulary already describe the backend; §4 sub-spec registry already lists `specs/FRONTEND_UI.md` with the right responsibility wording. | No change. |
| `.sdd/core/CONVENTIONS.md` | None — §8 already mandates `any`-free TypeScript, shadcn/ui composition, and semantic CSS variables; §10 already records the 8-code `system_event` contract and the BD↔Redis presence rule. | No change. |
| **`.sdd/core/specs/FRONTEND_UI.md`** | **Affected — must be rewritten in this wave.** It grows from 15 to ~55 lines: three new normative sections (two-layer token doctrine, i18n convention, AST consumption protocol) plus a `--channel-*` naming clause. Must follow `.sdd/templates/core/SPEC.md` discipline: brief, normative, no literal code, no `Pending`, no `@components/*.html`. | **Update in this wave** — normative text below. |
| `.sdd/core/specs/DESIGN_SYSTEM.md` | None by this wave. Declares the frozen design system; the palette has not changed. | No change. |
| `.sdd/inputs/REQUIREMENTS.md` | None — this plan implements it; it is not edited. | No change. |
| `docs/architecture/contracts/inertia-and-http.md` | None — read-only evidence for §2.2 and §3.1. No route, payload, or status changes. | No change. |
| `docs/architecture/contracts/realtime-events.md` | None — this wave adds no event type and no listener. | No change. |
| `docs/architecture/frontend/` | Deferred to post-Ola 4 closure per REQUIREMENTS.md §5. | No change now. |
| `docs/ui-specs/krm_desk_design_system.md` | None — read-only source of the 24 hexes. Its `*-brand` channel names are superseded for CSS purposes by `--channel-*`; the divergence is recorded in `FRONTEND_UI.md`, not in the design system file. | No change. |

### 6.1 Normative text to apply to `.sdd/core/specs/FRONTEND_UI.md`

> Replace the file body (keep the `# Frontend & UI Base Contract` title). Sections 1–3 are preserved verbatim from the current file; sections 4–6 are appended.

```markdown
## 4. Two-Layer Token Doctrine

Theme tokens are normative in exactly two layers, and the layers MUST NOT be merged.

- **Layer 1 — white-label, tenant-scoped.** `--primary`, `--primary-foreground`, and `--accent` are owned by the tenant. They are injected at runtime onto the document root from the active tenant record. Components MUST consume them only through semantic utilities and MUST NOT redefine, hardcode, or override them.
- **Layer 2 — operational, project-fixed.** Status, AI-autonomy, warning, expiry, internal-note, unread, availability, and channel-identity colours are application semantics, not branding: they MUST be identical for every tenant and MUST NOT be derived from Layer 1. Layer 2 tokens are declared on the root scope, have a legible dark-mode variant, and are mapped to Tailwind v4 colour utilities so components never emit a literal colour value.
- **Naming authority.** The canonical Layer 2 names cover surfaces and borders, AI containers, warning containers, expired containers, note containers, unread counters, the presence dot, and one colour per channel. Channel tokens are named by channel identity (`--channel-*`) and take their palette values from the frozen design system. Additional palette names present in the design system are advisory and MUST NOT be introduced as a second vocabulary.
- **Adding a token.** A new token MUST belong to exactly one layer, MUST declare both light and dark values, MUST be mapped as a Tailwind colour utility, and MUST be recorded here before any component consumes it.

## 5. Native Typed Localization

- **No external i18n library.** The frontend MUST NOT introduce a third-party localization dependency. Localization is a typed, dependency-free module that holds a master dictionary and a second dictionary type-constrained to the master's key set, so key parity is a compile-time guarantee rather than a runtime check.
- **Deterministic resolution.** The active locale is derived only from server-provided page props, resolving deterministically with a safe default. The browser's ambient language preferences, client storage, and any document-level inspection MUST NOT be consulted, so server-side rendering and client hydration always agree.
- **Server-owned preference.** A locale change MUST be persisted through the existing authenticated localization endpoint as a JSON request and MUST treat the endpoint's confirmed value as authoritative; a rejected request surfaces as an error and MUST NOT silently mutate the displayed locale.
- **System-note rendering.** Structured system-note metadata is rendered from a closed catalogue of backend event codes with a bounded parameter whitelist; an absent or unrecognized code renders the sanitized message body unchanged. A raw code MUST NEVER reach the interface.
- **SSR safety.** Any helper that touches browser globals MUST guard them or run inside an effect.

## 6. Design-Artifact Consumption Protocol

- **AST is the geometric plan.** Frozen screens are described by a per-view JSON abstract syntax tree. The tree's hierarchy, layering, and spacing are the normative input; it is translated into the project's existing component primitives, icon set, and Tailwind v4 utilities.
- **Prohibited inputs.** The accompanying prototype markup MUST NOT be copied, imported, or inlined, and its literal colour encodings MUST NOT be transcribed. Colour MUST arrive through the two-layer tokens of §4.
- **Mapping discipline.** Interactive elements of the tree MUST resolve to an existing primitive; a missing primitive MUST be added to the shared primitive set first, and only then consumed. Iconography MUST come from the project's icon library.
- **Verification.** A screen is considered implemented when the rendered component hierarchy matches the tree's hierarchy and every visual value resolves to a token or a utility, with no literal colour and no prototype markup in the source tree.
```

## 7. Acceptance criteria

**B1 — Tokens**
- [ ] `resources/css/app.css` declares all **24** Layer-2 tokens in `:root` with the design-system hexes **and** a `.dark` variant for each, and maps each as a `--color-*` entry inside the existing `@theme inline` block.
- [ ] The `.dark` block matches the approved values in §2.1 verbatim — including the two deviations recorded in D18: `--note-container: #3F2E00` and `--note-border: #854D0E`.
- [ ] `git diff resources/css/app.css` shows **zero** modified or removed lines inside the existing `:root` / `.dark` / `@theme inline` declarations; the only changes are additions.
- [ ] `grep -n -- '--primary\|--primary-foreground\|--accent' resources/css/app.css` finds those three names only in their pre-existing Layer-1 declarations — no Layer-2 token name collides.
- [ ] `--emerald-dot` and `--unread-badge` hold the same value in `:root` and `.dark` (Layer-2 fixed, per §2.1).
- [ ] No Tailwind palette utility or literal hex is introduced into any file under `resources/js/components/` or `resources/js/i18n/`.

**B2 — Primitives**
- [ ] `resources/js/components/ui/` contains exactly 9 new files: `popover.tsx`, `sheet.tsx`, `select.tsx`, `tabs.tsx`, `tooltip.tsx`, `separator.tsx`, `textarea.tsx`, `dialog.tsx`, `checkbox.tsx` — and `scroll-area.tsx` is **absent**.
- [ ] `git diff package.json package-lock.json` is empty: **zero** new dependencies.
- [ ] Every new primitive imports Radix only from the `radix-ui` barrel (`from 'radix-ui'`), uses `cn()` from `@/lib/utils`, carries a `data-slot` attribute on its exported root, and contains no `any`.
- [ ] `sheet.tsx` exports a `side` prop accepting `'top' | 'right' | 'bottom' | 'left'` and defaults to `'right'`; a render test proves `side="bottom"` produces a distinguishable `data-side="bottom"`.
- [ ] `npm run types:check` exits `0` and `npm run check` exits `0` with `0 errors` and `0 warnings` after the 9 files land.

**B3 — Types**
- [ ] `resources/js/types/conversation.ts` exports `AIControlState`, `ConversationTab`, `ConversationWindowFilter`, `ConversationTabCounts`, `AITurnTrace`; `Conversation` gains `unread_count?`, `ai_paused?`, `ai_pause_reason?`, `ai_control_state?`; `ConversationsPageProps` gains `tab_counts?`, `filtered_total?`, `ai_turn_traces?`; `ConversationFilters` gains the 6 optional fields.
- [ ] `AITurnTrace` declares all 13 fields of `AITurnTraceProp` (`uuid`, `trigger_message_uuid`, `response_message_uuid`, `agent_name`, `outcome`, `jev_verdict`, `reason`, `retrieval_mode`, `retrieved_chunks`, `retry_count`, `total_tokens`, `total_latency_ms`, `created_at`), with the nullable Go pointers typed `| null` and optional; a field-by-field comparison against `handlers/conversations/ai_turn_traces.go` L47–L59 finds no missing key.
- [ ] `ConversationTabCounts` keys are `open`, `unassigned`, `mine`, `closed` — matching the JSON tags of `ConversationTabCountsProp` (`handlers/conversations/filters.go` L67–L72), not the `*_count` DB column names.
- [ ] `resources/js/types/tenant.ts` adds `locale?: string` and `supported_locales?: string[]` to `PageProps`.
- [ ] `resources/js/types/agent.ts` is the **only** declaration of `AgentAvailability = 'online' | 'away' | 'offline'`; it is re-exported from `resources/js/types/index.ts` and from `resources/js/lib/presence.ts`; `grep -rn "type AgentAvailability" resources/js` returns exactly one declaration.
- [ ] `AvailabilityUpdatedEvent.availability` and `Membership.availability` are still typed `string` (unchanged), and `Dashboard.tsx`, `Conversations/Index.tsx`, `AppLayout.tsx` compile with zero edits.
- [ ] `TenantSummary.default_locale`, `Inbox.open_count`, `ConversationInbox.open_count`, `Message.system_event`, `Message.system_params`, `AITurnTraceChunk.item_title` are still present and unchanged.
- [ ] `resources/js/types/index.ts` re-exports every new public type; `grep` for each new name in `index.ts` returns at least one hit.

**B4 — i18n**
- [ ] `resources/js/i18n/es.ts`, `en.ts`, `index.ts` exist. `en.ts` is type-constrained against `keyof typeof es`, and a deliberate removal of one key in `en.ts` makes `npm run types:check` fail (parity proven by compilation, not by test).
- [ ] `systemEvent.*` covers the **8 exact** backend codes; each has an `es` and an `en` string; the whitelist is exactly `agent_name` and `reason`.
- [ ] `formatSystemEvent` returns `fallbackBody` verbatim for a `null`, empty, or unrecognized code, interpolates `agent_name`/`reason` for a recognized code, and never returns a raw `systemEvent.*` key.
- [ ] `resolveLocale` returns `'es'` for `null`, `undefined`, `''`, `'fr'`, `'ES'` (case-insensitive accept), and never reads `navigator`, `localStorage`, or `document` (asserted by a test that stubs `navigator.language = 'en-US'` and still resolves `'es'`).
- [ ] `updateUserLocale` issues exactly one `POST /locale` with `Accept: application/json`, `Content-Type: application/json`, `credentials: 'same-origin'`, and CSRF headers — asserted by a spy on `fetch` — and throws `LocaleUpdateError` when `!response.ok`, when `response.redirected` is true (an expired session returning an HTML login page with `200`), or when `content-type` is not `application/json`.
- [ ] `updateUserLocale` performs **zero** `fetch` calls when `isBrowser()` is false, resolving to `null` (SSR guard asserted) — mirroring `updatePresenceAvailability`'s SSR contract, and never echoing a fabricated "confirmed" locale.
- [ ] No production component under `resources/js/pages/` or `resources/js/layouts/` or `resources/js/components/` imports `@/i18n`.

**B5 — Presence**
- [ ] `resources/js/lib/presence.ts` exports `updatePresenceAvailability` and `PRESENCE_AVAILABILITY_ENDPOINT === '/presence/availability'`, and re-exports `AgentAvailability`.
- [ ] `startPresenceHeartbeat`, `stopPresenceHeartbeat`, `sendPresenceHeartbeat`, `sendPresenceDisconnect` are unchanged (diff shows additions only).
- [ ] `updatePresenceAvailability('away')` issues a `POST /presence/availability` whose JSON body is exactly `{"availability":"away"}` — **no `socket_id` key** — with `Accept: application/json`, `Content-Type: application/json`, `credentials: 'same-origin'`, CSRF headers, and `X-Socket-ID` present only when `getRealtimeSocketId()` returns a non-empty string (both branches asserted).
- [ ] `updatePresenceAvailability` performs **zero** `fetch` calls when `isBrowser()` is false, resolving to `null`.
- [ ] `updatePresenceAvailability` resolves to `null` — never rejects — when `fetch` throws or the body is not JSON, and reports the failure through the optional `onError` callback (both paths asserted).
- [ ] `postPresenceJson` is not modified and is not called by `updatePresenceAvailability`.

**B6 — Tests and gates**
- [ ] `resources/js/i18n/i18n.test.ts`, `resources/js/lib/presence.availability.test.ts`, and `resources/js/components/ui/primitives.test.tsx` exist and pass under `npx vitest run`.
- [ ] `Index.additive-props.test.tsx` contains **no** locally-declared interface duplicating a `@/types` field: `AITurnTrace`, `Conversation`, `ConversationDetail`, `ConversationsPageProps`, `PaginatedData`, `TenantSummary`, `Message`, `Contact`, `ConversationInbox` are all imported from `@/types`.
- [ ] `Index.additive-props.test.tsx` **compiles** a full `000200` page payload — `locale`, `supported_locales`, `tab_counts`, `filtered_total`, `ai_turn_traces` (all 13 trace fields), `unread_count`, `ai_control_state`, `open_count`, `system_event`, `system_params`, `item_title` — through the `@/types` barrel, so a contract drift fails `tsc --noEmit`. Because `Conversations/Index.tsx` renders none of these props in Ola 1, the **runtime** assertion is limited to clean render (`console.error` not called) and the legacy `body` fallback; the field coverage is asserted at the type level, never by a tautological `expect(props.x).toBe(...)`.
- [ ] The remaining local intersection, if any, is limited to props not declared in `ConversationsPageProps` (`inboxes`, `agents`, `contacts`, `can_simulate_inbound`).
- [ ] All 52 pre-existing `it`/`test` cases across the 8 test files still pass; `npx vitest run` reports the total count equal to or greater than the baseline.
- [ ] `git diff --name-only HEAD` contains **zero** `*.go` files, **zero** migration files, and **zero** changes under `database/`.
- [ ] `git diff --name-only HEAD` contains **no** `resources/js/pages/Conversations/Index.tsx`, `resources/js/pages/Inboxes/Index.tsx`, or `resources/js/layouts/AppLayout.tsx`.
- [ ] `resources/js/ssr.tsx` does not exist.
- [ ] `.sdd/core/specs/FRONTEND_UI.md` documents the two token layers, the i18n convention, and the AST consumption protocol, and the text contains no `Pending`, no `@components/*.html` reference, and no literal code block.
- [ ] All five gates exit `0`: `npm run types:check`, `npm run check` (0 errors / 0 warnings), `npm run build`, `npm run build:ssr`, `npx vitest run`.

## 8. Implementation notes

> A proposed sequence, not a fixed checklist. The ordering exists because each step removes a dependency from the next.

1. **CSS tokens → `FRONTEND_UI.md`.** Tokens first because the primitives and the future screens reference the utilities, and the spec text is what makes the naming decision normative. The 24 `.dark` values in §2.1 are already approved, so this step has no external gate. Gate: `vp check` + `vp build` still exit `0` on a file whose only change is additive CSS.
2. **Types.** Land the contract delta **before** any code consumes it. Nothing in this wave imports the new types yet, so this is the cheapest place to absorb a naming error. Gate: `npm run types:check` — this alone proves the delta is additive, because the protected files compile untouched.
3. **Primitives.** Nine files, one pass. `sheet.tsx`, `select.tsx`, and `dialog.tsx` are the only ones with real logic; `separator.tsx`, `textarea.tsx`, and `checkbox.tsx` are thin. Gate: `npm run check` with `denyWarnings: true` — the strictest signal in the repo, and it is unforgiving.
4. **i18n.** Dictionary keys before wiring, `es.ts` then `en.ts` then `index.ts`. The parity guarantee is a compile error, so it is verified by `types:check`, not by reading. Gate: `npm run types:check` + the new `i18n.test.ts`.
5. **Presence.** The smallest change in the wave — one exported function plus one constant, appended to a file that already has all the imports it needs (`isBrowser`, `readCsrfHeaders`, `getRealtimeSocketId` are all already imported at the top of `presence.ts`). Verify the diff is additive-only against the four protected functions.
6. **Tests.** Rewrite `Index.additive-props.test.tsx` last so it can consume the finished `@/types` barrel in one edit. Then the three new test files. Then run the full suite and confirm the baseline count.
7. **Final sweep.** `git diff --name-only HEAD` is the zero-regression proof: it must show exactly the 9 new primitive files, 3 new i18n files, 3 new test files (`i18n.test.ts`, `presence.availability.test.ts`, `components/ui/primitives.test.tsx`), and modifications to only `resources/css/app.css`, `resources/js/types/{agent,conversation,tenant,index}.ts`, `resources/js/lib/presence.ts`, `resources/js/pages/Conversations/Index.additive-props.test.tsx`, and `.sdd/core/specs/FRONTEND_UI.md`. Anything else is out of scope by definition.

**Slicing hint.** If the wave needs to be split for review, the natural cut is B1+B3 (tokens + types — zero executable surface, cheapest to revert) followed by B2 (primitives), then B4+B5 (two independent clients), then B6. B2 does not depend on B1, B4, or B5; it depends only on `resources/js/lib/utils.ts`.
