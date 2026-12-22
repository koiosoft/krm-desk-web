# Environment Configuration Contract

## 1. Credential Separation
- Environment configuration **MUST** maintain distinct connection variables for runtime database access (least-privilege role) and schema migration execution (owner role).
- Runtime code **MUST NOT** rely on migration or administrative database credentials.
- Test database creation **MUST** use a dedicated `DB_TEST_URL` variable (invoked by `make test` for `laraveltest.RefreshDatabase`) so the runtime role (`krm_app`) remains strictly `NOCREATEDB` and `NOBYPASSRLS`. Sprint 1 RLS tests **MUST** drop privileges (e.g., `SET LOCAL ROLE krm_app`) so RLS policies are enforced.

## 2. Backing Services
- Sessions, caching, and queues **MUST** be configured to use the in-memory data store service rather than relational database tables once local infrastructure is active.

## 3. Realtime & Security Keys
- Environment templates **MUST** document baseline realtime broadcasting (Reverb) variables and the application encryption key using safe, non-sensitive placeholders.

## 4. Secret Hygiene
- Real environment files containing credentials or keys **MUST** remain untracked and **MUST NOT** be committed to version control or copied into container images.
