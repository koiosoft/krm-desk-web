SEEDER ?= koiosoft

.PHONY: infra-up infra-down migrate seed test docker-build

infra-up:
	docker compose up -d --wait

infra-down:
	docker compose down

migrate:
	set -a; [ -f .env ] && . ./.env; set +a; \
	if [ -z "$$DB_MIGRATE_URL" ]; then \
		echo "Error: DB_MIGRATE_URL is empty or unset" >&2; \
		exit 1; \
	fi; \
	DATABASE_URL="$$DB_MIGRATE_URL" go run . migrate

seed:
	APP_ENV_SET=$${APP_ENV+1}; \
	ORIG_APP_ENV="$$APP_ENV"; \
	set -a; [ -f .env ] && . ./.env; set +a; \
	if [ -n "$$APP_ENV_SET" ]; then export APP_ENV="$$ORIG_APP_ENV"; fi; \
	if [ -z "$$DB_MIGRATE_URL" ]; then \
		echo "Error: DB_MIGRATE_URL is empty or unset" >&2; \
		exit 1; \
	fi; \
	DATABASE_URL="$$DB_MIGRATE_URL" go run . db:seed $(SEEDER)

test:
	set -a; [ -f .env ] && . ./.env; set +a; \
	if [ -z "$$DB_TEST_URL" ]; then \
		echo "Error: DB_TEST_URL is empty or unset" >&2; \
		exit 1; \
	fi; \
	DATABASE_URL="$$DB_TEST_URL" go test ./...

docker-build:
	docker build -f docker/Dockerfile -t krm-desk:bootstrap .
