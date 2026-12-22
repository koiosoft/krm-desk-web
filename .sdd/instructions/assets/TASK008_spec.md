## Specification: TASK008
Task runner | Root Makefile with .PHONY declaration.
Expose exact targets:
- infra-up: start Docker backing services.
- infra-down: stop Docker backing services.
- migrate: load .env (set -a; [ -f .env ] && . ./.env; set +a;), fail fast if DB_MIGRATE_URL is empty, and run Laravel for Go migrations with DATABASE_URL="$$DB_MIGRATE_URL".
- test: go test ./...
- docker-build: docker build -f docker/Dockerfile -t krm-desk:bootstrap .
