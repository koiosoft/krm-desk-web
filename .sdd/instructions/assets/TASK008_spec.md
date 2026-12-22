## Specification: TASK008
Task runner | Root Makefile | Standard shortcuts: infra-up, infra-down, migrate, test, docker-build.
Testing & checks | go test ./..., go vet ./..., npm run types:check, npm run check, npm run build | Native commands defined in AGENTS.md and package.json.
Task 6 — Create Makefile: Add infra-up, infra-down, migrate (runs Laravel for Go migrations with DATABASE_URL="$DB_MIGRATE_URL"), test, and docker-build targets.