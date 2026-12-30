# Infrastructure, Docker & Task Runner Contracts

## 1. Hybrid Development Topology
- Local development **MUST** follow a hybrid model: backing data services (`pgvector/pgvector:pg18` for PostgreSQL 18 + `pgvector` and `redis:7-alpine` for cache, sessions, and queues) run in containers with persistent volumes and healthchecks.
- The backend application and frontend dev server run natively on the host for fast iteration.

## 2. PostgreSQL & `pgvector` Initialization
- PostgreSQL runs the **`pgvector/pgvector:pg18`** image.
- The `vector` extension (`1.0.0`) **MUST** be installed during initialization (`init.sql`) in both **`krm_desk`** and **`template1`**.
- Installing `vector` in `template1` ensures `laraveltest.RefreshDatabase` ephemeral test databases (`krm_desk_test_N`) inherit `vector` automatically without granting superuser rights to `krm_migrator` or `krm_app`.

## 3. Production Packaging Contract
- Production packaging **MUST** use a single multi-stage container build producing a minimal runtime image executing as a non-root user.
- Separate environment-specific Dockerfiles (such as a dedicated Stage image) **MUST NOT** be created.

## 4. Asset & Template Separation
- Backend templates are embedded inside the application binary, while compiled frontend static assets live on disk.
- The packaging pipeline **MUST** preserve this separation by copying compiled static frontend assets directly into the runtime filesystem without needlessly coupling them into the backend compilation stage.

## 5. Runtime Hygiene & Exclusions
- The runtime container **MUST** provide a writable storage layout owned by the non-root runtime user.
- The container build context **MUST** exclude VCS metadata, installed dependency directories, local environment/secret files, log files, temporary artifacts, and any precompiled root binary.
- Exclusions **MUST NOT** strip persistent application storage paths that need to remain intact (such as `storage/app/`).

## 6. Task Runner Contract
The root `Makefile` exposes concise entrypoints covering:
- Starting/stopping local backing services (`infra-up`, `infra-down`).
- Running schema migrations using `DB_MIGRATE_URL` (`make migrate`).
- Seeding KOIOSOFT and optional dev/AI/knowledge seeders (`make seed`).
- Executing the test suite using `DB_TEST_URL` (`make test`).
- Building the production container image.
