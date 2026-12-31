# Frontend & UI Base Contract

## 1. Stack & Tooling Invariants
- The frontend **MUST** use the installed React, TypeScript, Tailwind CSS v4, Inertia v3, and Vite (`vp`) tooling.
- Code formatting and linting run via `npm run check` (`vp check`), expecting **0 errors, 0 warnings**.
- Unit and UI component tests run exclusively via **`npx vitest run`** (`jsdom` environment). Browser E2E harnesses (Playwright, Cypress, Puppeteer) **MUST NOT** be introduced.
- Vue.js and Pinia **MUST NOT** be introduced.
- Tailwind v3 configuration patterns incompatible with Tailwind CSS v4 **MUST NOT** be introduced.
- **Test files MUST NOT ship in the client or SSR bundle.** Spec files (`*.test.ts`, `*.test.tsx`) are excluded from the Inertia page glob at build time, so no test module reaches the production or SSR output.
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

## 5. Native Typed Localization
- **Exact Dictionary Parity:** The `es` and `en` translation dictionaries MUST maintain exact key parity. Missing, extra, or untyped keys between `es` and `en` MUST fail type checking or automated localization tests.
- **Deterministic Server-Prop Locale Resolution:** The active locale MUST be resolved deterministically from Inertia server-shared props on both initial SSR and client hydration, defaulting to `es` when no explicit preference is set.
- **JSON-Persisted Confirmed Preference:** Updating the user's language preference MUST be sent via `POST /locale` with a JSON payload and persisted on the server. The UI MUST reflect the confirmed locale returned by the server rather than relying on unconfirmed client-only storage.
- **Closed System-Event Catalogue:** System-generated timeline and audit events MUST be localized through a closed catalogue mapping canonical event keys to typed, whitelisted interpolation parameters. Arbitrary raw strings from outside the catalogue MUST NOT be interpolated dynamically.
- **SSR Guards:** Localization helpers, formatters, and locale-switching hooks MUST be SSR-safe and MUST guard browser-only APIs so server-side rendering and client hydration produce identical markup without runtime errors.

## 6. Design-Artifact Consumption Protocol
- **AST Hierarchy Translation:** When implementing UI from design artifacts, engineers MUST translate the structural layout hierarchy (regions, grouping, spacing rhythm, and component boundaries) into idiomatic React components and TypeScript props.
- **Prohibited Prototype Transcription:** Direct transcription of static prototype markup, inline styles, or hardcoded prototype color literals into application source files **MUST NOT** be performed.
- **Primitive & Icon Mapping:** Visual elements from design artifacts MUST map onto existing shared shadcn/ui primitives under `@/*` and the project's standard icon library rather than introducing ad-hoc markup or duplicated SVG assets.
- **Hierarchy & Token Verification:** Before completing a UI change derived from a design artifact, contributors MUST verify that the rendered DOM hierarchy preserves the intended layout structure and that all colors, spacing, and interactive states resolve through Layer-1 and Layer-2 semantic tokens.

## 7. Realtime Live-State Architecture
- **Pure Typed Reducer Ownership:** On Realtime-governed screens, live state **MUST** be derived by a single pure, fully typed reducer over named actions. Event handlers **MUST** dispatch actions rather than mutate state fields directly.
- **Purity of the Reducer:** The reducer **MUST NOT** read the clock, the DOM, or any ambient mutable state. Time-dependent transitions **MUST** receive an explicit injected instant, and timestamp merging **MUST** use a monotonic guard so a stale or out-of-order value can never overwrite a newer one.
- **Isolated Effect Cycles:** Subscription and timer lifecycles **MUST** be split into dedicated, narrowly-scoped effect cycles, one per concern (tenant/presence, active conversation, timers). Browser-only work inside a cycle **MUST** be guarded by a browser-environment check.
- **Single-Flight Partial Reloads:** Realtime-triggered Inertia partial reloads **MUST** be single-flight with coalescing: at most one reload in flight per screen, burst triggers collapse into a single queued follow-up, and the exact prop allow-list for the screen **MUST** be declared in one place rather than duplicated per trigger.
- **Unmount Safety:** Scheduled reloads and timers **MUST** be abandoned once the component is unmounted, and a queued follow-up reload **MUST NOT** fire after unmount.
- **Presentation Extraction:** Presentational badge/indicator components **MUST** live under the domain components directory and **MUST** be pure functions of their props, with no data access or subscription logic.
- **Canonical Filter Serialization:** Filter state **MUST** serialize through one canonical builder shared with the server's filter contract, so client-built query strings and hrefs stay byte-compatible with server-side filter parsing.
