---
name: ui-ast-to-react
description: Translate UI AST specs (docs/ui-specs/**/ast.json + screen.png) into idiomatic React, TypeScript, Tailwind CSS v4, shadcn/ui, lucide-react, two-layer semantic tokens, and typed i18n keys for KRM-Desk. Use whenever planning, implementing, or reviewing UI tasks backed by docs/ui-specs/.
---

# UI AST to React (`JSON AST` → KRM-Desk)

## Purpose
Convert pre-generated structural UI ASTs (`ast.json`) and visual references (`screen.png`) under `docs/ui-specs/` into clean, accessible, SSR-safe React + Tailwind v4 + `shadcn/ui` components without copying prototype HTML or hallucinating layout geometry.

The AST is an **intermediate structural blueprint** (using Flutter-style layout primitives such as `Scaffold`, `Row`, `Column`, `Stack`, `Positioned`, `SizedBox`, `EdgeInsets`, `ColorARGB`). Never transpile it literally; always map its geometry into KRM-Desk's web primitives and domain contracts.

---

## 1. Strict Precedence Order
When two sources disagree, always resolve in this order:
1. **Backend contracts & domain invariants** (`docs/architecture/contracts/`, `resources/js/types/`): real enums (`open`, `abandoned`, `resolved` — never `Pending`), real Inertia props (`filtered_total`, `tab_counts`, `open_count`, `ai_control_state`, `system_event`, `system_params`, `item_title`).
2. **Normative UI rules & tokens** (`.sdd/core/specs/FRONTEND_UI.md`, `resources/css/app.css`, `resources/js/i18n/`): Layer-1 White-Label vs. Layer-2 operational tokens, `shadcn/ui` primitives, `lucide-react`, strict TS (`0` `any`, `0` `@ts-ignore`, `0` `eslint-disable`).
3. **`ast.json`** (only for the screen(s) assigned to the current task): region nesting, flex/grid flow, spacing rhythm, typography scale, density, and element ordering.
4. **`screen.png`**: visual proportion, alignment, and readability sanity check.

**Hard Prohibition:** Never open, quote, or copy markup, CSS, inline `<style>`, scripts, or class lists from `code.html`.

---

## 2. Step-by-Step Workflow (Per Task)
1. **Load only scoped views & avoid context bloat:** Open only the `ast.json` and `screen.png` explicitly assigned to the current task. When an `ast.json` contains repeated mock entries (e.g., 7 sample thread rows, multiple messages, or inbox checklists), extract the structural template from **one repeatable item** rather than traversing every sample repetition, and ignore raw `svgMarkup` path strings once the icon concept is identified.
2. **Extract top-level topology:** Identify shell boundaries (separating global chrome owned by `AppLayout.tsx` from page content), scroll containers, sticky headers/toolbars, desktop vs. mobile structural pairings, and component boundaries from `ast.json`.
3. **Map nodes to KRM-Desk primitives:** Use the translation tables in §3 and §4 to convert layout nodes, controls, colors, icons, and text.
4. **Add web-native behaviors not present in static ASTs:** Apply responsive layout rules that a static AST cannot express:
   - Tailwind v4 `@container` queries for progressive column collapse inside resizable panes.
   - `h-dvh overflow-hidden` shell framing, `env(safe-area-inset-bottom)`, `sticky` headers, and controlled native `overflow-y-auto` scroll regions.
   - Interactive primitives (`Popover`, `Sheet`, `Select`, `Tabs`, `Tooltip`, `Dialog`, `Checkbox`) with keyboard navigation and ARIA semantics.
   - **Overlay & backdrop ownership:** Let `Sheet` / `Dialog` own modal backdrops (e.g., `06-mobile-filters-sheet` and mobile `(i)` sheets — never add duplicate manual backdrop `<div>` layers). Keep the desktop conversation panel (`02-desktop-chat-panel`) deliberately **non-blocking** (no dark modal backdrop).
   - Hover/focus-visible affordances (e.g., open-in-full-page actions) and SSR-safe browser guards (`isBrowser()` / `useEffect`).
5. **Wire data and i18n cleanly:**
   - Replace every static label with typed `resources/js/i18n/` keys via `t()` / `createTranslator()` (`es` / `en` parity required).
   - Render system timeline messages through `formatSystemEvent()` (`system_event` + `system_params` with `fallbackBody`) rather than printing raw `message.body`.
   - Keep hooks decoupled from `usePage()` (pass typed options and injectable side effects).
6. **Run the verification checklist (§6)** before marking the task complete.

---

## 3. Structural Node Translation (`TAITHO-FLAST` IR → React + Tailwind v4)

| `ast.json` Node / Property | Target in KRM-Desk | Rules & Nuances |
| --- | --- | --- |
| `Scaffold` | `AppLayout.tsx` shell + page workspace child | Prototype screens include the top navbar inside each view. Map global top navigation to `AppLayout.tsx` and **never** duplicate the navbar inside page components (e.g., `Conversations/Index.tsx`). |
| `Row` + `mainAxisAlignment` / `crossAxisAlignment` | `flex flex-row` + `justify-*` / `items-*` | Map `spaceBetween` → `justify-between`, `center` → `justify-center`/`items-center`, `end` → `justify-end`. |
| `Column` | `flex flex-col` | Preserve vertical rhythm using `gap-*` on the 4px grid. |
| `Wrap` | `flex flex-wrap` | Use for removable filter pills/chips with `gap-1.5` or `gap-2`. |
| `SizedBox` / `SizedBox.shrink` | Parent `gap-*` / padding (or omit) | Translate spacing `SizedBox` into `gap-*` or margin/padding on the 4px grid; discard `SizedBox.shrink`. **Never** emit empty spacer `<div />` elements. |
| `Expanded` / `Flexible` | `flex-1 min-w-0` / `flex-auto min-w-0` | **Always** pair `flex-1` with `min-w-0` (or `min-h-0` in columns) so truncation (`truncate`) and inner scroll actually work. |
| `Stack` + `Positioned` | `relative` + `absolute` | Typical use: channel micro-icon badge pinned to an avatar corner (`-bottom-0.5 -right-0.5`). Avoid absolute positioning for main page layout. |
| `EdgeInsets` / `gap` | Tailwind `p-*`, `px-*`, `py-*`, `gap-*` | Snap to the 4px base grid (`4px` = `1`, `8px` = `2`, `12px` = `3`, `16px` = `4`, `20px` = `5`, `24px` = `6`). |
| `Container` with border / bg | Semantic element (`header`, `nav`, `aside`, `section`, `ul`/`li`) + `border` + semantic bg token | Keep conversation rows flat with `1px` hairline dividers (`divide-y divide-border` or `border-b border-border`). **No card-in-card or row drop shadows.** Use native `overflow-y-auto` for scrollable containers. |
| Fixed pixel `width` / `height` | Fluid layout (`w-full`, `min-w-0`, `max-w-*`, `h-[52px]`, `@container`) | Preserve intentional fixed chrome heights (e.g., `52px` top bar) and panel widths (`~290px` sidebar, `~620px` overlay), but never freeze the viewport canvas width. |
| `Text` (`fontSize`, `fontWeight`) | Semantic text element + `text-xs`/`text-sm`/`text-base` + `font-medium`/`font-semibold` | Apply `tabular-nums` on every timestamp, counter (`open_count`, `filtered_total`, `unread_count`), and countdown timer. |
| `icon` / `svgMarkup` | `lucide-react` component (`className="size-4"`, `strokeWidth={1.75}`) | **Never** paste raw `<svg>` paths from `svgMarkup`. Use `svgMarkup`/`icon` only to identify the icon concept and map to `lucide-react`. |
| Interactive controls (buttons, pills, dropdowns, drawers, inputs, tabs, checkboxes) | Verified primitives in `@/components/ui/*` | Map only to primitives installed in `resources/js/components/ui/`: `Avatar`, `Badge`, `Button`, `Card`, `Checkbox`, `Dialog`, `DropdownMenu`, `Input`, `Label`, `Popover`, `Select`, `Separator`, `Sheet` (`side="bottom"` on mobile), `Tabs`, `Textarea`, `Tooltip`. Do not import unverified primitives (e.g., `ScrollArea` unless explicitly added to the repo). |

---

## 4. Color & Token Translation (`ColorARGB` → Two-Layer CSS Tokens)
**Never** emit hex values (`#0F172A`, `bg-[#EEF2FF]`) or raw `ColorARGB` (`0xFF...`) in `.tsx` files. Map every color intent in `ast.json` to `resources/css/app.css`:

### Layer-1 — Tenant White-Label & Base Surface (re-themable per tenant)
- Primary action / active nav pill: `bg-primary text-primary-foreground`
- Neutral pill / subtle control surface (e.g., `Human` mode badge, inactive pills): `bg-secondary text-secondary-foreground`
- Muted track / subtle container (e.g., `Reply | Internal Note` switch track, empty-state chrome): `bg-muted text-muted-foreground`
- Accent / subtle active surface: `bg-accent text-accent-foreground`
- App canvas & primary surface: `bg-background text-foreground`, `bg-surface`
- Borders & secondary text: `border-border`, `border-border-strong`, `text-on-surface-variant`, `text-on-surface-subtle`

### Layer-2 — Fixed Operational Semantics (NEVER overridden by tenant branding)
- **AI Active (`Sofía IA`):** `bg-ai-container text-on-ai-container border-ai-border`
- **Warning (`AI Paused`, `<4h` WhatsApp window, Reverb disconnected banner):** `bg-warning-container text-on-warning-container border-warning-border`
- **Expired (`24h expired`):** `bg-expired-container text-on-expired-container border-expired-border`
- **Internal Note / JEV Handoff:** `bg-note-container text-on-note-container border-note-border`
- **Unread Counter:** `bg-unread-badge text-on-unread-badge`
- **Online Presence Dot:** `bg-emerald-dot`
- **Channel Micro-Icons:** `text-channel-whatsapp`, `text-channel-instagram`, `text-channel-mercadolibre`, `text-channel-livechat`, `text-channel-email`

---

## 5. What to Discard from Prototype ASTs
- Placeholder brand/tenant/person names (e.g., hardcoded tenant names, sample customers, static counts like `18` vs `42`) and redundant repeated mock items once the single-item layout pattern is captured.
- Invented statuses (`Pending` — real statuses are strictly `open`, `abandoned`, `resolved`).
- Static mock chrome that contradicts `REQUIREMENTS.md` (e.g., removed empty-state cards, fixed left filter cards, "+ New conversation" buttons when out of scope, duplicated top navbars inside page components, or manual backdrop overlays where `Sheet`/`Dialog` already manage dimming).
- Raw `svgMarkup` strings and empty `SizedBox` spacer nodes.
- Non-accessible clickable `<div>` elements (replace with `<button type="button">` or Inertia `<Link>` with explicit `aria-label` / `aria-current`).

---

## 6. Review & Completion Checklist
Before completing or approving any UI task derived from an AST:
- [ ] Only the assigned view(s)' `ast.json` and `screen.png` were consulted; `code.html` was not transcribed.
- [ ] Rendered DOM hierarchy matches the region topology and desktop/mobile structure of `ast.json` without duplicating `AppLayout` chrome, empty spacer `<div>`s, or manual `Sheet`/`Dialog` backdrops (verified in Vitest `jsdom` tests).
- [ ] Zero hardcoded hex/RGB/Tailwind palette colors (`bg-slate-*`, `text-indigo-*`, `bg-[#...]`) where Layer-1 (`primary`, `secondary`, `muted`, `accent`, `surface`, `border`) or Layer-2 semantic tokens apply.
- [ ] Zero inline raw `<svg>` copied from prototypes; all icons come from `lucide-react` and all UI primitives exist in `resources/js/components/ui/`.
- [ ] All user-facing copy comes from `resources/js/i18n/` (`t()` / `createTranslator()` and `formatSystemEvent()` for system messages) with exact `es`/`en` parity and deterministic SSR resolution from `PageProps.locale`.
- [ ] All numeric counters, timestamps, and timers use `tabular-nums`; all flex-truncated children include `min-w-0`.
- [ ] All gates pass with `exit 0`: `npm run types:check`, `npm run check` (`0 errors / 0 warnings`), `npm run build`, `npm run build:ssr`, `npx vitest run`.
- [ ] **Playwright** (`@playwright/test`) passes with `exit 0` across desktop and mobile breakpoints, verifying computed layout, `@container` behavior, overflow/scroll containment, and critical interactive flows.