---
description: Follow-up requirements — deferred items, pending refinements, or open threads carried over from a previous cycle.
category: SDD
---

## BOOTSTRAP Cycle Follow-ups (`BOOTSTRAP-2026-12-22-125333`)

- **Doc drift on `Makefile` `test` target (`DB_TEST_URL`):** Update `.sdd/core/specs/ENVIRONMENT.md` (and historical references if desired) to document `DB_TEST_URL` (used exclusively by `make test` for `laraveltest.RefreshDatabase` while keeping `krm_app` strictly `NOCREATEDB` and `NOBYPASSRLS`) and note that Sprint 1 RLS tests must drop privileges (e.g., `SET LOCAL ROLE krm_app`) so RLS is enforced.
- **Verify Vite `@/` alias resolution:** `vite.config.ts` does not declare an explicit `resolve.alias` for `@`. Confirm `@/*` imports resolve cleanly during `npm run build` once the first shadcn/ui components are added under `resources/js/components/ui/`.
- **Optional `make infra-up` wait flag:** Consider changing `docker compose up -d` in `Makefile` to `docker compose up -d --wait` so `make infra-up` blocks until PostgreSQL and Redis report `healthy`.
- **Sequence `USAGE` smoke test:** During Sprint 1 migrations/tests, explicitly exercise `USAGE` on a sequence as `krm_app` (already granted in `docker/postgres/init.sql`, not yet exercised by base table DML smoke test).
- **Task audit trail:** Append the live `docker/postgres/init.sql` idempotency re-run output (exit code 0) to `.sdd/logs/development-cycles/BOOTSTRAP-2026-12-22-125333/tasks/TASK001.md` if needed for archive completeness.
