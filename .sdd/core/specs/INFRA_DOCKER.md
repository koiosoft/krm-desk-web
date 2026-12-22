# Infrastructure, Docker & Task Runner Contracts

## 1. Hybrid Development Topology
- Local development **MUST** follow a hybrid model: backing data services (relational database and in-memory store for cache, sessions, and queues) run in containers with persistent volumes and healthchecks.
- The backend application and frontend dev server run natively on the host for fast iteration.

## 2. Production Packaging Contract
- Production packaging **MUST** use a single multi-stage container build producing a minimal runtime image executing as a non-root user.
- Separate environment-specific Dockerfiles (such as a dedicated Stage image) **MUST NOT** be created.

## 3. Asset & Template Separation
- Backend templates are embedded inside the application binary, while compiled frontend static assets live on disk.
- The packaging pipeline **MUST** preserve this separation by copying compiled static frontend assets directly into the runtime filesystem without needlessly coupling them into the backend compilation stage.

## 4. Runtime Hygiene & Exclusions
- The runtime container **MUST** provide a writable storage layout owned by the non-root runtime user.
- The container build context **MUST** exclude VCS metadata, installed dependency directories, local environment/secret files, log files, temporary artifacts, and any precompiled root binary.
- Exclusions **MUST NOT** strip persistent application storage paths that need to remain intact (such as `storage/app/`).

## 5. Task Runner Contract
The root task runner **MUST** expose concise entrypoints covering:
- Starting local backing services.
- Stopping local backing services.
- Running schema migrations using the migration owner credentials.
- Executing the test suite using the dedicated `DB_TEST_URL` credential (keeping the runtime role unprivileged).
- Building the production container image.
