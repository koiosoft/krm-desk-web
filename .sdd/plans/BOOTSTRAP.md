---
description: Bootstrap Layer 0 for KRM-Desk on Laravel for Go — Docker data infra (PostgreSQL 16 with real RLS role + Redis 7), multi-stage production Dockerfile, environment config, shadcn/ui base, and Makefile.
category: SDD
---

# Bootstrap Plan

## 0. Summary
Condition the existing Laravel for Go (`v0.4.0`) repository for KRM-Desk Sprint 1 without altering the native framework root layout. Local development runs PostgreSQL 16 (with a non-superuser, `NOBYPASSRLS` application role `krm_app`) and Redis 7 in Docker via `compose.yaml`, while Laravel for Go and Vite Plus run natively on the host. Production packaging uses a single 3-stage `docker/Dockerfile`, and the frontend initializes shadcn/ui with white-label CSS variables on top of React 19, TypeScript, Tailwind CSS v4, and Inertia v3.

## 1. Assumptions and resolved decisions
- **Resolved (Migrations role):** Do **not** grant DDL/table ownership to `krm_app` (table owners bypass RLS in PostgreSQL unless `FORCE ROW LEVEL SECURITY` is set on every table). Migrations run via a separate `DB_MIGRATE_URL` owner role (`krm_migrator` or provider owner), while `krm_app` (`NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS`) receives only `USAGE` on `public`, DML (`SELECT, INSERT, UPDATE, DELETE`) on tables, and `USAGE` on sequences.
- **Resolved (Cloud-portable `init.sql`):** `docker/postgres/init.sql` must be idempotent (`IF NOT EXISTS` guards) and cloud-portable—do not hardcode `FOR ROLE postgres`; include `ALTER DEFAULT PRIVILEGES FOR ROLE krm_migrator IN SCHEMA public` (for tables and sequences created by migrations) plus a role-less `ALTER DEFAULT PRIVILEGES IN SCHEMA public` fallback for managed PostgreSQL owners (RDS, DigitalOcean, Neon).
- **Resolved (Local DB passwords):** Placeholder dev passwords are confirmed for `.env.example` and `compose.yaml`: `postgres_dev_password` (`postgres`), `krm_migrator_dev_password` (`krm_migrator`), and `krm_dev_password` (`krm_app`).
- **Resolved (`resources/resources.go`):** Verified that `resources/resources.go` only embeds `views` (`//go:embed views`); compiled Vite assets under `public/` are **not** embedded in the Go binary, so `frontend-builder` output is copied directly into the `runtime` stage (not `backend-builder`).
- **Assumption:** `SESSION_DRIVER`, `CACHE_STORE`, and `QUEUE_CONNECTION` are switched from `database` to `redis` in `.env.example` / `.env` to leverage the Redis 7 container from day one.
- **Assumption:** `resources/css/app.css` uses Tailwind CSS v4 (`@tailwindcss/vite`); shadcn/ui will be initialized compatible with Tailwind v4 and the existing `@/*` alias in `tsconfig.json`.
- **Assumption:** Existing local `.env` will be updated alongside `.env.example` (never committed).
- **Open questions:** None. All open questions are resolved; planning phase is closed and ready for execution.

## 2. Stack and initial structure
| Area | Decision | Rationale |
|---|---|---|
| Backend runtime | Go `1.27` + Laravel for Go `v0.4.0` | Already installed in `go.mod`; native host execution gives fast agent iteration. |
| Frontend stack | React `19.3`, TypeScript `5.9`, Tailwind CSS `4.3`, Inertia v3 (`@inertiajs/react`), Vite Plus (`vp`) | Already installed in `package.json` and `vite.config.ts`. |
| UI component base | shadcn/ui + white-label CSS variables (`--primary`, `--accent`, etc.) | Required by `BOOTSTRAP.md` for KRM-Desk theming. |
| Database (local) | PostgreSQL `16-alpine` in Docker with `pgcrypto` + `uuid-ossp` and `krm_app` role | Enforces real RLS from day one (`rolsuper = false`, `rolbypassrls = false`). |
| Cache / Sessions / Queue | Redis `7-alpine` in Docker | Already wired via `github.com/redis/go-redis/v9` and `REDIS_URL` in `.env.example`. |
| Production container | Single 3-stage `docker/Dockerfile` (`frontend-builder`, `backend-builder`, `runtime` Alpine) | Minimal, non-root static Go binary + compiled assets; single Dockerfile policy. |
| Task runner | Root `Makefile` | Standard shortcuts: `infra-up`, `infra-down`, `migrate`, `test`, `docker-build`. |
| Dependency managers | `go mod` (backend) and `npm` (frontend) | Matches existing `go.mod`/`go.sum` and `package.json`/`package-lock.json`. |
| Testing & checks | `go test ./...`, `go vet ./...`, `npm run types:check`, `npm run check`, `npm run build` | Native commands defined in `AGENTS.md` and `package.json`. |

## 3. Folder layout
Existing Laravel for Go root directories remain untouched. Only the following files/folders are added or updated:

```text
.
├── compose.yaml                  # NEW: postgres:16-alpine + redis:7-alpine
├── .dockerignore                 # NEW: exclude node_modules, .git, .env, storage/logs/*
├── Makefile                      # NEW: infra-up, infra-down, migrate, test, docker-build
├── .env.example                  # UPDATE: krm_app DATABASE_URL, Redis drivers, Reverb defaults
├── .env                          # UPDATE (local only): mirrors .env.example with local APP_KEY
├── docker/
│   ├── Dockerfile                # NEW: 3-stage production build (node -> go -> alpine)
│   └── postgres/
│       └── init.sql              # NEW: pgcrypto, uuid-ossp, krm_app role + default privileges
├── resources/
│   ├── css/
│   │   └── app.css               # UPDATE: shadcn/ui theme & white-label CSS variables
│   └── js/
│       ├── lib/
│       │   └── utils.ts          # NEW: shadcn/ui cn() helper
│       └── components/
│           └── ui/               # NEW: shadcn/ui base directory
└── components.json               # NEW: shadcn/ui config (Tailwind v4, @/* aliases)
```

## 4. Base conventions
- **Naming:** Follow native Laravel for Go conventions (`handlers/`, `models/`, `services/`, `database/migrations/`, `resources/js/pages/`). Do not move the app into `/app` or any subdirectory.
- **Formatting/style:**
  - Go: `gofmt -w .` and `go vet ./...`.
  - Frontend: `npm run check` (`vp check` with `tabWidth: 4`, `singleQuote: true`, `printWidth: 120` from `vite.config.ts`).
- **Database & RLS:** Application connections must always use `krm_app` (`NOSUPERUSER`, `NOBYPASSRLS`). Never use `postgres` in `DATABASE_URL`.
- **Docker:** Single `docker/Dockerfile` only; no separate Stage Dockerfile. Runtime container runs as a non-root user.
- **Scope guard:** Do not create KRM-Desk domain tables (`tenants`, `inboxes`, `conversations`, `messages`), multi-tenant auth, RLS policies, or external integrations.

## 5. Runnable skeleton (first iteration)
- [ ] **Task 1 — Create `docker/postgres/init.sql`**: Write an **idempotent** (`IF NOT EXISTS` guards) and **cloud-portable** script that enables `pgcrypto` and `uuid-ossp`, creates `krm_migrator` (owner role for migrations with `CREATE` on `public`) and `krm_app` (`LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS`), grants `krm_app` **only** `USAGE` on `public` (no DDL/table ownership), and includes both `ALTER DEFAULT PRIVILEGES FOR ROLE krm_migrator IN SCHEMA public` (for DML `SELECT, INSERT, UPDATE, DELETE` on tables and `USAGE` on sequences) and a role-less `ALTER DEFAULT PRIVILEGES IN SCHEMA public` fallback (without hardcoding `FOR ROLE postgres`) for managed DB owners.
- [ ] **Task 2 — Create `compose.yaml`**: Define only `postgres` (`postgres:16-alpine`, port `5432`, persistent volume, `pg_isready` healthcheck, mount `./docker/postgres/init.sql` into `/docker-entrypoint-initdb.d/`, `POSTGRES_PASSWORD=postgres_dev_password`) and `redis` (`redis:7-alpine`, port `6379`, persistent volume, `redis-cli ping` healthcheck).
- [ ] **Task 3 — Create `docker/Dockerfile` and `.dockerignore`**:
  - `frontend-builder` (Node 22/24 Alpine): `npm ci` + `npm run build`.
  - `backend-builder` (Golang 1.27 Alpine): `CGO_ENABLED=0 GOOS=linux go build -o /out/app .` (no need to copy Vite build output here since `resources/resources.go` only embeds `views`).
  - `runtime` (Alpine with `ca-certificates` and `tzdata`): copy `/out/app`, compiled `public/` assets from `frontend-builder`, minimal `storage/` tree, and run as non-root user.
  - `.dockerignore`: exclude `node_modules`, `.git`, `storage/logs/*`, `.env`, `app`, and temp files.
- [ ] **Task 4 — Configure `.env.example` (and local `.env`)**: Point `DATABASE_URL` to `krm_app` (`krm_dev_password`), add `DB_MIGRATE_URL` pointing to `krm_migrator` (`krm_migrator_dev_password`), point `REDIS_URL` to `redis://127.0.0.1:6379`, set `SESSION_DRIVER=redis`, `CACHE_STORE=redis`, `QUEUE_CONNECTION=redis`, and include base Reverb variables (`REVERB_*`, `VITE_REVERB_*`) and `APP_KEY`.
- [ ] **Task 5 — Initialize shadcn/ui base**: Add `components.json`, `resources/js/lib/utils.ts`, and update `resources/css/app.css` with Tailwind v4 theme variables ready for white-labeling (`--primary`, `--accent`, etc.). Install only the minimal shadcn/ui dependencies needed (e.g., `clsx`, `tailwind-merge`, `lucide-react` if required).
- [ ] **Task 6 — Create `Makefile`**: Add `infra-up`, `infra-down`, `migrate` (runs Laravel for Go migrations with `DATABASE_URL="$DB_MIGRATE_URL"`), `test`, and `docker-build` targets.
- [ ] **Task 7 — Smoke test & verify all Definition of Done checks**:
  - `make infra-up` and verify both `postgres` and `redis` reach `healthy`.
  - Query `pg_roles` for `krm_app` confirming `rolsuper = false` and `rolbypassrls = false`.
  - Run base migrations via Laravel for Go and verify the welcome route (`/`) responds.
  - Run `npm run types:check && npm run build`.
  - Run `go test ./...`.
  - Run `make docker-build` (`docker build -f docker/Dockerfile -t krm-desk:bootstrap .`) and verify exit code `0`.

## 6. Bootstrap completion criteria
- [ ] `docker compose up -d` starts `postgres` and `redis` in `healthy` state.
- [ ] `pg_roles` confirms `krm_app` has `rolsuper = false` and `rolbypassrls = false`.
- [ ] Laravel for Go connects to PostgreSQL and Redis, runs base migrations without error, and serves `/`.
- [ ] Vite Plus compiles React + TypeScript + Tailwind v4 + shadcn/ui without errors or critical warnings.
- [ ] `go test ./...` passes cleanly.
- [ ] `docker build -f docker/Dockerfile -t krm-desk:bootstrap .` exits with code `0`.
- [ ] `Makefile` exposes `infra-up`, `infra-down`, `migrate`, `test`, and `docker-build`.
