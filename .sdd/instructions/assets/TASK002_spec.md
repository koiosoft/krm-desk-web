## Specification: TASK002
Database (local) | PostgreSQL 16-alpine in Docker with pgcrypto + uuid-ossp and krm_app role | Enforces real RLS from day one (rolsuper = false, rolbypassrls = false).
Cache / Sessions / Queue | Redis 7-alpine in Docker | Already wired via github.com/redis/go-redis/v9 and REDIS_URL in .env.example.
Resolved (Local DB passwords): Placeholder dev passwords are confirmed for .env.example and compose.yaml: postgres_dev_password (postgres), krm_migrator_dev_password (krm_migrator), and krm_dev_password (krm_app).
Create compose.yaml defining ONLY two services:
- postgres: postgres:16-alpine, POSTGRES_DB=krm_desk, POSTGRES_PASSWORD=postgres_dev_password, port published on 127.0.0.1:5432:5432 (not expose only), persistent named volume, pg_isready -U postgres -d krm_desk healthcheck, and ./docker/postgres/init.sql mounted read-only into /docker-entrypoint-initdb.d/init.sql:ro.
- redis: redis:7-alpine, port published on 127.0.0.1:6379:6379 (not expose only), persistent named volume mounted at /data with --appendonly yes, and redis-cli ping healthcheck.
