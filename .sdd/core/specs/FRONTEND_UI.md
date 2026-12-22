# Frontend & UI Base Contract

## 1. Stack Invariants
- The frontend **MUST** use the installed React, TypeScript, Tailwind CSS v4, Inertia, and Vite tooling.
- Vue.js and Pinia **MUST NOT** be introduced.
- Tailwind v3 configuration patterns incompatible with Tailwind CSS v4 **MUST NOT** be introduced.

## 2. Component & Alias Structure
- Shared UI primitives (shadcn/ui) and class-name composition helpers **MUST** follow the project's configured `@/*` path alias and reside cleanly under the frontend source tree.

## 3. White-Label Token Convention
- Theme styling **MUST** use semantic CSS custom properties (such as `--primary`, `--primary-foreground`, `--accent`, `--accent-foreground`, `--background`, and `--foreground`) rather than hardcoded brand colors.
- When tenant or white-label branding is introduced, brand-specific tokens **SHOULD** map into these semantic tokens so reusable components remain theme-agnostic without per-component overrides.
