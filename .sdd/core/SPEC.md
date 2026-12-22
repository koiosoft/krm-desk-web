# KRM-Desk Core Specification

## 1. Architecture Overview
KRM-Desk is built on **Laravel for Go** with an **Inertia + React + TypeScript + Tailwind CSS v4** frontend. The repository **MUST** preserve the native Laravel for Go root layout, including:

- `bootstrap/`, `routes/`, `handlers/`, `models/`, `services/`, `commands/`, `jobs/`, `events/`, `listeners/`, `database/`, `resources/`, `public/`, `storage/`, and `tests/`.
- Framework and agent metadata at root (`.agents/`, `AGENTS.md`, `CLAUDE.md`, `go.mod`, `package.json`).

The application **MUST NOT** be moved into a subdirectory.

## 2. Global Guardrails
- **Framework truth:** Agents **MUST** consult the installed Laravel for Go documentation via the repository skills under `.agents/skills/` before using framework APIs. Laravel PHP APIs **MUST NOT** be assumed or imitated.
- **Frontend stack guardrail:** The frontend **MUST** use React, TypeScript, Tailwind CSS v4, and shadcn/ui exclusively. Vue.js and Pinia **MUST NOT** be introduced.
- **Clean Room / License guardrail:** Development **MUST** remain clean-room and AGPLv3-compliant. Source code from LibreDesk **MUST NOT** be copied into this repository.
- **Least-privilege & RLS readiness:** Database access **MUST** separate runtime least-privilege credentials from schema migration ownership from day one.

## 3. Sub-Spec Registry
| Sub-Spec | Path | Responsibility |
|---|---|---|
| Conventions | [CONVENTIONS.md](CONVENTIONS.md) | Programming style agreements, layering, naming, error handling, and verified skills |
| Database & RLS | [specs/DATABASE_RLS.md](specs/DATABASE_RLS.md) | Least-privilege runtime role, migration ownership, idempotent/cloud-portable init |
| Infra & Docker | [specs/INFRA_DOCKER.md](specs/INFRA_DOCKER.md) | Hybrid dev topology, single multi-stage non-root image, asset separation, task runner |
| Environment | [specs/ENVIRONMENT.md](specs/ENVIRONMENT.md) | Credential separation, backing service drivers, realtime/encryption keys, secret hygiene |
| Frontend & UI | [specs/FRONTEND_UI.md](specs/FRONTEND_UI.md) | React/Tailwind v4/shadcn/ui invariants and white-label semantic CSS token rules |

## 4. Scope Boundaries
This Layer 0 corpus governs infrastructure invariants, packaging, environment contracts, and programming conventions. Domain entities (`tenants`, `inboxes`, `conversations`, `messages`), table-specific RLS policies, multi-tenant authentication flows, and external integrations (WhatsApp, OpenRouter/JEV, Meta, MercadoLibre) are deferred to Sprint 1 specifications.
