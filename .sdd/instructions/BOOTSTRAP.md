---
protocol: BOOTSTRAP
mode_auto: true
run_unit: false
run_integration: false
run_ui: false
run_dod: false
code_context_lines: 200
---
## Current Objective
Initialize Layer 0 bootstrap for KRM-Desk on Laravel for Go: stand up local data infrastructure (PostgreSQL 16 with a non-superuser, NOBYPASSRLS krm_app role and a separate krm_migrator owner role, plus Redis 7) in Docker via compose.yaml, add a single 3-stage production docker/Dockerfile with .dockerignore, configure .env.example (and the local-only .env) for krm_app/DB_MIGRATE_URL and Redis drivers, initialize the shadcn/ui base (components.json, resources/js/lib/utils.ts, Tailwind v4 theme variables in resources/css/app.css, and minimal deps) on top of React 19.3 + TypeScript 5.9 + Inertia v3 + Vite Plus, and provide a root Makefile exposing infra-up, infra-down, migrate, test, and docker-build targets.

## Task List
- TASK001 [ ] Create docker/postgres/init.sql so that PostgreSQL initializes with idempotent, cloud-portable role grants: enable pgcrypto and uuid-ossp; create krm_migrator (owner for migrations with CREATE on schema public) and krm_app (LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS); grant krm_app only USAGE on schema public plus DML (SELECT, INSERT, UPDATE, DELETE) on tables and USAGE on sequences; and include both ALTER DEFAULT PRIVILEGES FOR ROLE krm_migrator IN SCHEMA public and a role-less ALTER DEFAULT PRIVILEGES IN SCHEMA public fallback for managed PostgreSQL owners (RDS, DigitalOcean, Neon) without hardcoding FOR ROLE postgres. [ASSET: ./assets/TASK001_spec.md]
## SKILLS_REQUIRED: [database-and-models]
- TASK002 [ ] Create compose.yaml so that Docker Compose starts only local data infrastructure: a postgres service (postgres:16-alpine on port 5432 with persistent volume, pg_isready healthcheck, ./docker/postgres/init.sql mounted into /docker-entrypoint-initdb.d/, POSTGRES_PASSWORD=postgres_dev_password) and a redis service (redis:7-alpine on port 6379 with persistent volume and a redis-cli ping healthcheck). [ASSET: ./assets/TASK002_spec.md]
- TASK003 [ ] Create docker/Dockerfile as a single 3-stage production build (frontend-builder on a Node Alpine base running npm ci and npm run build; backend-builder on Golang 1.27 Alpine producing a static Go binary via CGO_ENABLED=0 GOOS=linux go build -o /out/app .; runtime on Alpine with ca-certificates and tzdata that copies /out/app from backend-builder and the compiled public/ assets from frontend-builder, creates a minimal storage/ tree, and runs as a non-root user), and create .dockerignore to exclude node_modules, .git, storage/logs/*, .env, app, and temp files from the build context. [ASSET: ./assets/TASK003_spec.md]
- TASK004 [ ] Update .env.example (committed) and the local .env (never committed) so that DATABASE_URL uses krm_app with krm_dev_password, DB_MIGRATE_URL points to krm_migrator with krm_migrator_dev_password, REDIS_URL points to redis://127.0.0.1:6379, SESSION_DRIVER, CACHE_STORE, and QUEUE_CONNECTION are set to redis, base Reverb variables (REVERB_* and VITE_REVERB_*) are included, and APP_KEY is present — application connections must always use krm_app and never the postgres superuser. [ASSET: ./assets/TASK004_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK005 [ ] Create components.json at the project root so shadcn/ui initializes for Tailwind CSS v4 with the existing @/* alias from tsconfig.json, and create resources/js/lib/utils.ts exposing the cn() helper required by shadcn/ui components (combining clsx and tailwind-merge). [ASSET: ./assets/TASK005_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK006 [ ] Update resources/css/app.css so it defines the shadcn/ui white-label CSS variables (--primary, --accent, etc.) ready for theming and is compatible with Tailwind CSS v4 via @tailwindcss/vite. [ASSET: ./assets/TASK006_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK007 [ ] Install the minimal shadcn/ui runtime dependencies (clsx, tailwind-merge, lucide-react as required) so package.json and the regenerated package-lock.json reflect the shadcn/ui base dependencies required by utils.ts and the components/ui base directory. [ASSET: ./assets/TASK007_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK008 [ ] Create Makefile at the project root so common operations are exposed: infra-up, infra-down, migrate (running Laravel for Go migrations with DATABASE_URL set to $DB_MIGRATE_URL), test, and docker-build. [ASSET: ./assets/TASK008_spec.md]
- TASK009 [ ] Run the Layer 0 verification suite so all bootstrap completion criteria pass: make infra-up brings postgres and redis to healthy, pg_roles confirms krm_app has rolsuper=false and rolbypassrls=false, Laravel for Go runs base migrations and serves the welcome route (/), npm run types:check and npm run build pass, go test ./... passes, and docker build -f docker/Dockerfile -t krm-desk:bootstrap . exits with code 0. [ASSET: ./assets/TASK009_spec.md]
## SKILLS_REQUIRED: [testing-laravel-go-apps]
## End Task List

## Reviewer List
- TASK001:
    - ACK001 [ ] docker/postgres/init.sql exists
    - ACK002 [ ] Script uses IF NOT EXISTS guards for idempotency
    - ACK003 [ ] Script enables pgcrypto extension
    - ACK004 [ ] Script enables uuid-ossp extension
    - ACK005 [ ] Script creates krm_migrator role with CREATE on schema public
    - ACK006 [ ] Script creates krm_app role with LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS
    - ACK007 [ ] Script grants krm_app only USAGE on schema public (no DDL/table ownership)
    - ACK008 [ ] Script grants krm_app DML (SELECT, INSERT, UPDATE, DELETE) on tables
    - ACK009 [ ] Script grants krm_app USAGE on sequences
    - ACK010 [ ] Script includes ALTER DEFAULT PRIVILEGES FOR ROLE krm_migrator IN SCHEMA public for tables and sequences
    - ACK011 [ ] Script includes role-less ALTER DEFAULT PRIVILEGES IN SCHEMA public fallback for managed DB owners
    - ACK012 [ ] Script does not hardcode FOR ROLE postgres
- TASK002:
    - ACK013 [ ] compose.yaml exists at project root
    - ACK014 [ ] postgres service uses postgres:16-alpine image
    - ACK015 [ ] postgres service exposes port 5432
    - ACK016 [ ] postgres service has a persistent named volume
    - ACK017 [ ] postgres service has a pg_isready healthcheck
    - ACK018 [ ] postgres service mounts ./docker/postgres/init.sql into /docker-entrypoint-initdb.d/
    - ACK019 [ ] postgres service sets POSTGRES_PASSWORD=postgres_dev_password
    - ACK020 [ ] redis service uses redis:7-alpine image
    - ACK021 [ ] redis service exposes port 6379
    - ACK022 [ ] redis service has a persistent named volume
    - ACK023 [ ] redis service has a redis-cli ping healthcheck
- TASK003:
    - ACK024 [ ] docker/Dockerfile exists
    - ACK025 [ ] Dockerfile uses 3 stages named frontend-builder, backend-builder, and runtime
    - ACK026 [ ] frontend-builder uses a Node Alpine base image (Node 22/24)
    - ACK027 [ ] frontend-builder runs npm ci
    - ACK028 [ ] frontend-builder runs npm run build
    - ACK029 [ ] backend-builder uses a Golang 1.27 Alpine base image
    - ACK030 [ ] backend-builder runs CGO_ENABLED=0 GOOS=linux go build -o /out/app .
    - ACK031 [ ] runtime uses an Alpine base image
    - ACK032 [ ] runtime installs ca-certificates
    - ACK033 [ ] runtime installs tzdata
    - ACK034 [ ] runtime copies /out/app from the backend-builder stage
    - ACK035 [ ] runtime copies compiled public/ assets from the frontend-builder stage
    - ACK036 [ ] runtime creates a minimal storage/ tree
    - ACK037 [ ] runtime executes as a non-root user
    - ACK038 [ ] .dockerignore exists at project root
    - ACK039 [ ] .dockerignore excludes node_modules
    - ACK040 [ ] .dockerignore excludes .git
    - ACK041 [ ] .dockerignore excludes storage/logs/*
    - ACK042 [ ] .dockerignore excludes .env
    - ACK043 [ ] .dockerignore excludes app
    - ACK044 [ ] .dockerignore excludes temp files
- TASK004:
    - ACK045 [ ] .env.example is updated with new entries
    - ACK046 [ ] .env.example DATABASE_URL uses krm_app user with krm_dev_password
    - ACK047 [ ] .env.example defines DB_MIGRATE_URL using krm_migrator with krm_migrator_dev_password
    - ACK048 [ ] .env.example REDIS_URL points to redis://127.0.0.1:6379
    - ACK049 [ ] .env.example sets SESSION_DRIVER=redis
    - ACK050 [ ] .env.example sets CACHE_STORE=redis
    - ACK051 [ ] .env.example sets QUEUE_CONNECTION=redis
    - ACK052 [ ] .env.example includes REVERB_* and VITE_REVERB_* variables
    - ACK053 [ ] .env.example includes APP_KEY
    - ACK054 [ ] Local .env is updated to mirror .env.example with a valid APP_KEY and is never committed
    - ACK055 [ ] DATABASE_URL does not use the postgres superuser
- TASK005:
    - ACK056 [ ] components.json exists at project root
    - ACK057 [ ] components.json configures Tailwind CSS v4
    - ACK058 [ ] components.json respects the @/* alias from tsconfig.json
    - ACK059 [ ] resources/js/lib/utils.ts exists
    - ACK060 [ ] utils.ts exports a cn() helper that combines clsx and tailwind-merge
- TASK006:
    - ACK061 [ ] resources/css/app.css is updated
    - ACK062 [ ] app.css defines white-label CSS variables including --primary and --accent
    - ACK063 [ ] app.css is compatible with Tailwind CSS v4
    - ACK064 [ ] app.css uses @tailwindcss/vite
- TASK007:
    - ACK065 [ ] package.json is updated with minimal shadcn/ui runtime dependencies (clsx, tailwind-merge, lucide-react as required)
    - ACK066 [ ] package-lock.json is regenerated/updated to reflect the new dependencies
    - ACK067 [ ] npm install completes without errors after the updates
- TASK008:
    - ACK068 [ ] Makefile exists at project root
    - ACK069 [ ] Makefile exposes an infra-up target
    - ACK070 [ ] Makefile exposes an infra-down target
    - ACK071 [ ] Makefile exposes a migrate target that uses $DB_MIGRATE_URL as DATABASE_URL when invoking Laravel for Go migrations
    - ACK072 [ ] Makefile exposes a test target
    - ACK073 [ ] Makefile exposes a docker-build target
- TASK009:
    - ACK074 [ ] make infra-up brings the postgres and redis services to a healthy state
    - ACK075 [ ] pg_roles query confirms krm_app has rolsuper=false and rolbypassrls=false
    - ACK076 [ ] Laravel for Go migrations run successfully against the database
    - ACK077 [ ] Welcome route (/) responds successfully
    - ACK078 [ ] npm run types:check passes without errors
    - ACK079 [ ] npm run build passes without errors or critical warnings
    - ACK080 [ ] go test ./... passes cleanly
    - ACK081 [ ] docker build -f docker/Dockerfile -t krm-desk:bootstrap . exits with code 0
## End Reviewer List

## Unit Test List
(empty)
## End Unit Test List

## Integration Test List
(empty)
## End Integration Test List

## UI Test List
(empty)
## End UI Test List
