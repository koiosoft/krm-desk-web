# Frontend & UI Base Contract

## 1. Stack & Tooling Invariants
- The frontend **MUST** use the installed React, TypeScript, Tailwind CSS v4, Inertia v3, and Vite (`vp`) tooling.
- Code formatting and linting run via `npm run check` (`vp check`), expecting **0 errors, 0 warnings**.
- Unit and UI component tests run exclusively via **`npx vitest run`** (`jsdom` environment). Browser E2E harnesses (Playwright, Cypress, Puppeteer) **MUST NOT** be introduced.
- Vue.js and Pinia **MUST NOT** be introduced.
- Tailwind v3 configuration patterns incompatible with Tailwind CSS v4 **MUST NOT** be introduced.

## 2. Component & Alias Structure
- Shared UI primitives (shadcn/ui) and class-name composition helpers **MUST** follow the project's configured `@/*` path alias and reside cleanly under the frontend source tree.

## 3. White-Label Token Convention
- Theme styling **MUST** use semantic CSS custom properties (such as `--primary`, `--primary-foreground`, `--accent`, `--accent-foreground`, `--background`, and `--foreground`) rather than hardcoded brand colors.
- When tenant or white-label branding is introduced, brand-specific tokens **SHOULD** map into these semantic tokens so reusable components remain theme-agnostic without per-component overrides.

## 4. Two-Layer Token Doctrine
- **Layer-1 (Tenant-Owned Branding Tokens):** Tenant-configurable visual identity MUST be constrained to brand-level semantic CSS custom properties (`--primary`, `--primary-foreground`, `--accent`, `--accent-foreground`, `--background`, and `--foreground`, plus derived surface/border tokens). Layer-1 tokens drive brand chrome and interactive accents while keeping shared UI primitives theme-agnostic.
- **Layer-2 (Fixed Operational Tokens):** Operational status, channel identity, unread indicators, and presence indicators MUST use fixed, non-tenant-overridable semantic tokens so urgency and channel meaning remain consistent across every workspace.
- **`--channel-*` Naming Convention:** Communication channel accents MUST use the `--channel-*` custom property prefix (for example `--channel-whatsapp`, `--channel-email`, `--channel-web`, `--channel-instagram`, and corresponding foreground/surface tokens where needed).
- **Light/Dark Mode Mappings:** Both Layer-1 and Layer-2 tokens MUST define explicit light and dark theme mappings with legible foreground/background contrast in each polarity. Components MUST reference token names rather than branching on hardcoded color values per theme.
- **Operational Indicator Independence:** Unread indicator colors and agent/contact presence-dot colors MUST remain independent of tenant primary colors. Changes to a tenant's Layer-1 branding MUST NOT alter unread badges or presence-dot semantics.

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
