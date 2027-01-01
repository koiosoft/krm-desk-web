# Frontend & UI Base Contract

## 1. Stack & Tooling Invariants
- The frontend **MUST** use the installed React, TypeScript, Tailwind CSS v4, Inertia v3, and Vite (`vp`) tooling.
- Code formatting and linting run via `npm run check` (`vp check`), expecting **0 errors, 0 warnings**.
- Unit and UI component tests run via **`npx vitest run`** (`jsdom` environment), paired with real-browser validation via **Playwright** (`@playwright/test`) for computed layout, desktop/mobile breakpoints, `@container` queries, overflow/scroll containment, and critical interactive flows. Cypress and Puppeteer **MUST NOT** be introduced.
- Vue.js and Pinia **MUST NOT** be introduced.
- Tailwind v3 configuration patterns incompatible with Tailwind CSS v4 **MUST NOT** be introduced.
- **Test files MUST NOT ship in the client or SSR bundle.** Unit/component specs (`*.test.ts`, `*.test.tsx`) and Playwright specs (`*.spec.ts`, `e2e/**`) are excluded from the Inertia page glob at build time, so no test module reaches the production or SSR output.
- **Documentation trees MUST NOT participate in lint/format gates.** The documentation directory is excluded from `vp check` so prose edits never affect the 0-error/0-warning contract.
## 2. Component & Alias Structure
- Shared UI primitives (shadcn/ui) and class-name composition helpers **MUST** follow the project's configured `@/*` path alias and reside cleanly under the frontend source tree.
- **Reusable hooks directory:** Cross-cutting client logic **MUST** live in the shared hooks directory (`resources/js/hooks/`) rather than inside a page component.
- **Hook decoupling from page props:** A reusable hook **MUST** receive its inputs as explicit typed options and **MUST NOT** read Inertia page props directly. Side-effectful collaborators (navigation, partial reload, transport) **MUST** be injectable so the hook is unit-testable without a live router.
- **SSR safety:** Any hook touching browser-only APIs **MUST** guard them behind a browser-environment check so server rendering and client hydration remain identical and error-free.

## 3. White-Label Token Convention
- Theme styling **MUST** use semantic CSS custom properties (such as `--primary`, `--primary-foreground`, `--accent`, `--accent-foreground`, `--background`, and `--foreground`) rather than hardcoded brand colors.
- When tenant or white-label branding is introduced, brand-specific tokens **SHOULD** map into these semantic tokens so reusable components remain theme-agnostic without per-component overrides.

## 4. Two-Layer Token Doctrine
- **Layer-1 (Tenant-Owned Branding Tokens):** Tenant-configurable visual identity MUST be constrained to brand-level semantic CSS custom properties (`--primary`, `--primary-foreground`, `--accent`, `--accent-foreground`, `--background`, and `--foreground`, plus derived surface/border tokens). Layer-1 tokens drive brand chrome and interactive accents while keeping shared UI primitives theme-agnostic.
- **Layer-2 (Fixed Operational Tokens):** Operational status, channel identity, unread indicators, and presence indicators MUST use fixed, non-tenant-overridable semantic tokens so urgency and channel meaning remain consistent across every workspace.
- **`--channel-*` Naming Convention:** Communication channel accents MUST use the `--channel-*` custom property prefix (for example `--channel-whatsapp`, `--channel-email`, `--channel-livechat`, `--channel-instagram`, and corresponding foreground/surface tokens where needed).
- **Light/Dark Mode Mappings:** Both Layer-1 and Layer-2 tokens MUST define explicit light and dark theme mappings with legible foreground/background contrast in each polarity. Components MUST reference token names rather than branching on hardcoded color values per theme.
- **Operational Indicator Independence:** Unread indicator colors and agent/contact presence-dot colors MUST remain independent of tenant primary colors. Changes to a tenant's Layer-1 branding MUST NOT alter unread badges or presence-dot semantics.
- **Automated Token Contract:** Layer-2 tokens MUST be enumerated by an automated style test that fails when a required operational token is missing, renamed, or left without a light/dark mapping. The token layer is a verifiable contract, not a convention.
- **Design-Artifact Consumption:** Layer-2 token definitions originate from the approved design-artifact specification, so prototype color literals **MUST** be translated into named tokens at implementation time rather than carried into source.

## 4.1. Visual Density & Surface Rules
- **Flat Operational Hierarchy:** List views and workspace panels MUST use flat tonal separation and `1px` hairline borders rather than nested card-in-card containers or drop shadows on conversation rows.
- **4px Rhythm & Radii:** Padding, gaps, and layout proportions MUST follow a `4px` base grid. Interactive controls and panels use subtle radii (`rounded-md` / `rounded-lg`), while status pills, filter chips, unread badges, and avatars use full pill radii (`rounded-full`).
- **Numeric Legibility & Motion:** Timestamps, counters, and operational timers MUST apply `tabular-nums`. Interactive state transitions stay crisp (`100ms–180ms`) with no decorative looping animations.
- **Tenant-Agnostic Chrome:** Shell navigation, workspace switchers, and identity labels MUST read dynamically from active tenant and user props rather than hardcoding tenant names or brand literals.
- **Standard Iconography:** Interface icons MUST use `lucide-react` (`16px`, `strokeWidth={1.75}`), paired with `--channel-*` semantic tokens for channel micro-icons.

## 5. Native Typed Localization
- **Exact Dictionary Parity:** The `es` and `en` translation dictionaries MUST maintain exact key parity. Missing, extra, or untyped keys between `es` and `en` MUST fail type checking or automated localization tests.
- **Deterministic Server-Prop Locale Resolution:** The active locale MUST be resolved deterministically from Inertia server-shared props on both initial SSR and client hydration, defaulting to `es` when no explicit preference is set.
- **JSON-Persisted Confirmed Preference:** Updating the user's language preference MUST be sent via `POST /locale` with a JSON payload and persisted on the server. The UI MUST reflect the confirmed locale returned by the server rather than relying on unconfirmed client-only storage.
- **Closed System-Event Catalogue:** System-generated timeline and audit events MUST be localized through a closed catalogue mapping canonical event keys to typed, whitelisted interpolation parameters. Arbitrary raw strings from outside the catalogue MUST NOT be interpolated dynamically.
- **SSR Guards:** Localization helpers, formatters, and locale-switching hooks MUST be SSR-safe and MUST guard browser-only APIs so server-side rendering and client hydration produce identical markup without runtime errors.

## 6. Design-Artifact Consumption Protocol
- **Artifact Roles (`docs/ui-specs/`):**
  - `ast.json` is the **primary structural blueprint** (region topology, container nesting, grouping, element ordering, spacing rhythm, and layout density).
  - `screen.png` is the **visual and proportional reference** (hierarchy, alignment, truncation balance, and relative proportions, without pixel-identical rigidity).
  - `code.html` is **non-normative and MUST NOT be consumed** as implementation source; markup, inline styles, or utility dumps MUST NOT be copied from it.
- **Source-of-Truth Precedence:** Conflicts between design artifacts and application constraints MUST resolve in strict descending order:
  1. Backend contracts, Inertia props, and domain invariants (real status enums `open`, `abandoned`, `resolved`—never invented states such as `Pending`).
  2. `FRONTEND_UI.md` and `resources/css/app.css` (Layer-1 White-Label tokens, Layer-2 fixed operational tokens, `shadcn/ui` primitives, `lucide-react`, and `resources/js/i18n/`).
  3. `ast.json` (layout hierarchy, component boundaries, grouping, and desktop/mobile structural pairing).
  4. `screen.png` (visual proportion and readability verification).
- **Mandatory Skill Consultation:** Any task creating, modifying, or reviewing UI derived from `docs/ui-specs/` **MUST** follow `.agents/skills/ui-ast-to-react/SKILL.md` to translate the AST IR into React, Tailwind v4, `shadcn/ui`, `lucide-react`, semantic tokens, and typed `i18n` keys.

## 7. Realtime Live-State Architecture
- **Pure Typed Reducer Ownership:** On Realtime-governed screens, live state **MUST** be derived by a single pure, fully typed reducer over named actions. Event handlers **MUST** dispatch actions rather than mutate state fields directly.
- **Purity of the Reducer:** The reducer **MUST NOT** read the clock, the DOM, or any ambient mutable state. Time-dependent transitions **MUST** receive an explicit injected instant, and timestamp merging **MUST** use a monotonic guard so a stale or out-of-order value can never overwrite a newer one.
- **Isolated Effect Cycles:** Subscription and timer lifecycles **MUST** be split into dedicated, narrowly-scoped effect cycles, one per concern (tenant/presence, active conversation, timers). Browser-only work inside a cycle **MUST** be guarded by a browser-environment check.
- **Single-Flight Partial Reloads:** Realtime-triggered Inertia partial reloads **MUST** be single-flight with coalescing: at most one reload in flight per screen, burst triggers collapse into a single queued follow-up, and the exact prop allow-list for the screen **MUST** be declared in one place rather than duplicated per trigger.
- **Unmount Safety:** Scheduled reloads and timers **MUST** be abandoned once the component is unmounted, and a queued follow-up reload **MUST NOT** fire after unmount.
- **Presentation Extraction:** Presentational badge/indicator components **MUST** live under the domain components directory and **MUST** be pure functions of their props, with no data access or subscription logic.
- **Canonical Filter Serialization:** Filter state **MUST** serialize through one canonical builder shared with the server's filter contract, so client-built query strings and hrefs stay byte-compatible with server-side filter parsing.
