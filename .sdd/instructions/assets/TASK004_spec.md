## Specification: TASK004
Assumption: SESSION_DRIVER, CACHE_STORE, and QUEUE_CONNECTION are switched from database to redis in .env.example / .env to leverage the Redis 7 container from day one.
Assumption: Existing local .env is updated alongside .env.example and verified untracked via git check-ignore .env.
Database & RLS: Neither .env.example nor .env may use the postgres superuser in DATABASE_URL.
Configure .env.example (committed) and local .env (never committed):
- DATABASE_URL points to krm_app (krm_dev_password), database krm_desk, with ?sslmode=disable.
- DB_MIGRATE_URL points to krm_migrator (krm_migrator_dev_password), database krm_desk, with ?sslmode=disable.
- REDIS_URL points to redis://127.0.0.1:6379; SESSION_DRIVER=redis, CACHE_STORE=redis, QUEUE_CONNECTION=redis.
- Exact Reverb keys: REVERB_APP_ID, REVERB_APP_KEY, REVERB_APP_SECRET, REVERB_HOST, REVERB_PORT, REVERB_SCHEME, VITE_REVERB_APP_KEY, VITE_REVERB_HOST, VITE_REVERB_PORT, VITE_REVERB_SCHEME.
- APP_KEY left empty or as a placeholder in .env.example; real key generated only in local .env.
