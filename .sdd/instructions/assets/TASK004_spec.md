## Specification: TASK004
Assumption: SESSION_DRIVER, CACHE_STORE, and QUEUE_CONNECTION are switched from database to redis in .env.example / .env to leverage the Redis 7 container from day one.
Assumption: Existing local .env will be updated alongside .env.example (never committed).
Database & RLS: Application connections must always use krm_app (NOSUPERUSER, NOBYPASSRLS). Never use postgres in DATABASE_URL.
Task 4 — Configure .env.example (and local .env): Point DATABASE_URL to krm_app (krm_dev_password), add DB_MIGRATE_URL pointing to krm_migrator (krm_migrator_dev_password), point REDIS_URL to redis://127.0.0.1:6379, set SESSION_DRIVER=redis, CACHE_STORE=redis, QUEUE_CONNECTION=redis, and include base Reverb variables (REVERB_*, VITE_REVERB_*) and APP_KEY.