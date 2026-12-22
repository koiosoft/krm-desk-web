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
Initialize Layer 0 bootstrap for KRM-Desk on Laravel for Go: stand up local data infrastructure (PostgreSQL 16 with a non-superuser, NOBYPASSRLS krm_app role and a separate krm_migrator owner role, plus Redis 7) in Docker via compose.yaml, add a single 3-stage production docker/Dockerfile with .dockerignore, configure .env.example (and the local-only .env) for krm_app/DB_MIGRATE_URL and Redis drivers, initialize the shadcn/ui base (install clsx, tailwind-merge, lucide-react; create components.json, resources/js/lib/utils.ts, resources/js/components/ui/, and Tailwind v4 theme variables in resources/css/app.css) on top of React 19.3 + TypeScript 5.9 + Inertia v3 + Vite Plus, and provide a root Makefile exposing infra-up, infra-down, migrate, test, and docker-build targets.

## Task List
- TASK001 [ ] Create docker/postgres/init.sql so that PostgreSQL initializes with idempotent, cloud-portable role grants: enable pgcrypto and uuid-ossp with IF NOT EXISTS; create krm_migrator (LOGIN, password krm_migrator_dev_password, USAGE and CREATE on schema public) and krm_app (LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS, password krm_dev_password) using idempotent DO $$ ... END $$; blocks checking pg_roles (do NOT use CREATE ROLE IF NOT EXISTS); grant krm_app only USAGE on schema public plus DML (SELECT, INSERT, UPDATE, DELETE) on existing tables and USAGE on existing sequences; include both ALTER DEFAULT PRIVILEGES FOR ROLE krm_migrator IN SCHEMA public and a role-less ALTER DEFAULT PRIVILEGES IN SCHEMA public fallback for managed PostgreSQL owners (RDS, DigitalOcean, Neon) without hardcoding FOR ROLE postgres; note in SQL comments that managed DBs may require granting krm_migrator membership to the admin user before ALTER DEFAULT PRIVILEGES FOR ROLE krm_migrator. [ASSET: ./assets/TASK001_spec.md]
## SKILLS_REQUIRED: [database-and-models]
- TASK002 [ ] Create compose.yaml defining ONLY two services: postgres (postgres:16-alpine, POSTGRES_DB=krm_desk, POSTGRES_PASSWORD=postgres_dev_password, port published on 127.0.0.1:5432:5432, persistent named volume, pg_isready -U postgres -d krm_desk healthcheck, ./docker/postgres/init.sql mounted read-only into /docker-entrypoint-initdb.d/init.sql:ro) and redis (redis:7-alpine, port published on 127.0.0.1:6379:6379, persistent named volume mounted at /data with --appendonly yes, and redis-cli ping healthcheck). [ASSET: ./assets/TASK002_spec.md]
- TASK003 [ ] Create docker/Dockerfile as the single 3-stage production build (frontend-builder on Node 22/24 Alpine running npm ci and npm run build; backend-builder on Golang 1.27 Alpine running CGO_ENABLED=0 GOOS=linux go build -o /out/app .; runtime on Alpine with ca-certificates and tzdata, WORKDIR, ENTRYPOINT/CMD, copying /out/app from backend-builder, preserving static repo files under public/ such as public/favicon.ico alongside compiled public/build assets from frontend-builder, creating storage/app/private, storage/app/public, storage/framework/sessions, and storage/logs and chowning them to the non-root user before USER), and create .dockerignore excluding node_modules, .git, storage/logs/*, .env, .env.* (keeping !.env.example), /app (anchored to root so storage/app/ is preserved), and temp files (*.tmp, *.log, .DS_Store, tmp/). [ASSET: ./assets/TASK003_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK004 [ ] Update .env.example (committed) and local .env (never committed) so that DATABASE_URL uses krm_app with krm_dev_password against database krm_desk with ?sslmode=disable, DB_MIGRATE_URL uses krm_migrator with krm_migrator_dev_password against database krm_desk with ?sslmode=disable, REDIS_URL points to redis://127.0.0.1:6379, SESSION_DRIVER, CACHE_STORE, and QUEUE_CONNECTION are set to redis, exact Reverb variables (REVERB_APP_ID, REVERB_APP_KEY, REVERB_APP_SECRET, REVERB_HOST, REVERB_PORT, REVERB_SCHEME, VITE_REVERB_APP_KEY, VITE_REVERB_HOST, VITE_REVERB_PORT, VITE_REVERB_SCHEME) are included, and APP_KEY is empty/placeholder in .env.example with a real key generated only in local .env — neither file may use the postgres superuser in DATABASE_URL. [ASSET: ./assets/TASK004_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK007 [ ] Install the shadcn/ui runtime dependencies (clsx, tailwind-merge, lucide-react) BEFORE TASK005 so package.json and regenerated package-lock.json include them explicitly and npm ci passes cleanly. [ASSET: ./assets/TASK007_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK005 [ ] Create components.json at the project root configured for Tailwind CSS v4 (tailwind.config: "", tailwind.css: "resources/css/app.css", cssVariables: true, exact @/* aliases matching tsconfig.json), create resources/js/lib/utils.ts exporting the cn() helper combining clsx and tailwind-merge, and ensure resources/js/components/ui/ exists (tracked via .gitkeep or initial file). [ASSET: ./assets/TASK005_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK006 [ ] Update resources/css/app.css using Tailwind CSS v4 syntax (@import "tailwindcss"; and @theme inline / CSS variables) to define white-label semantic tokens (--background, --foreground, --primary, --primary-foreground, --accent, --accent-foreground) ready for theming (while @tailwindcss/vite remains in vite.config.ts). [ASSET: ./assets/TASK006_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK008 [ ] Create Makefile at the project root with .PHONY and exact targets: infra-up, infra-down, migrate (loading .env via set -a; [ -f .env ] && . ./.env; set +a;, failing fast if DB_MIGRATE_URL is empty, and running Laravel for Go migrations with DATABASE_URL="$$DB_MIGRATE_URL"), test (go test ./...), and docker-build (docker build -f docker/Dockerfile -t krm-desk:bootstrap .). [ASSET: ./assets/TASK008_spec.md]
- TASK009 [ ] Run the Layer 0 verification suite so all bootstrap completion criteria pass: make infra-up brings postgres and redis to healthy; DB checks confirm krm_app has rolsuper=false, rolbypassrls=false, rolcreatedb=false, rolcreaterole=false, has_schema_privilege('krm_app','public','CREATE')=false, has_schema_privilege('krm_app','public','USAGE')=true, zero tables owned by krm_app in public, and pgcrypto/uuid-ossp installed; make migrate runs base migrations as krm_migrator leaving tables owned by krm_migrator; DML smoke test confirms krm_app can read/write tables created by krm_migrator; welcome route (/) returns HTTP 200 using krm_app and Redis-backed drivers; npm run types:check, npm run check, npm run build, go vet ./..., and go test ./... pass; docker build -f docker/Dockerfile -t krm-desk:bootstrap . exits with code 0 and image check confirms id -u != 0, writable storage/, public/favicon.ico + Vite build output present, and no .env or node_modules inside the image; native Laravel for Go layout is preserved with no Vue/Pinia or Sprint 1 domain tables/RLS policies; and .sdd/core/CONVENTIONS.md contains the snake_case JSON/API payload rule. [ASSET: ./assets/TASK009_spec.md]
## SKILLS_REQUIRED: [testing-laravel-go-apps, database-and-models]
## End Task List

## Reviewer List
- TASK001:
    - ACK001 [ ] docker/postgres/init.sql exists
    - ACK002 [ ] Script uses IF NOT EXISTS for extensions and idempotent DO $$ ... END $$; blocks checking pg_roles for roles (no CREATE ROLE IF NOT EXISTS), verified by re-running init.sql cleanly
    - ACK003 [ ] Script enables pgcrypto extension
    - ACK004 [ ] Script enables uuid-ossp extension
    - ACK005 [ ] Script creates krm_migrator role with LOGIN, password krm_migrator_dev_password, and explicit USAGE, CREATE on schema public
    - ACK006 [ ] Script creates krm_app role with LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS and password krm_dev_password
    - ACK007 [ ] Script grants krm_app only USAGE on schema public (no DDL/table ownership)
    - ACK008 [ ] Script grants krm_app DML (SELECT, INSERT, UPDATE, DELETE) on existing tables in schema public
    - ACK009 [ ] Script grants krm_app USAGE on existing sequences in schema public
    - ACK010 [ ] Script includes ALTER DEFAULT PRIVILEGES FOR ROLE krm_migrator IN SCHEMA public for TABLES (DML) and SEQUENCES (USAGE), with SQL comment noting managed-DB membership requirement
    - ACK011 [ ] Script includes role-less ALTER DEFAULT PRIVILEGES IN SCHEMA public fallback for managed DB owners
    - ACK012 [ ] Script does not hardcode FOR ROLE postgres
- TASK002:
    - ACK013 [ ] compose.yaml exists at project root
    - ACK014 [ ] postgres service uses postgres:16-alpine image
    - ACK015 [ ] postgres service publishes port on 127.0.0.1:5432:5432 (not expose only)
    - ACK016 [ ] postgres service has a persistent named volume
    - ACK017 [ ] postgres service has a pg_isready -U postgres -d krm_desk healthcheck
    - ACK018 [ ] postgres service mounts ./docker/postgres/init.sql into /docker-entrypoint-initdb.d/init.sql:ro (read-only)
    - ACK019 [ ] postgres service sets POSTGRES_DB=krm_desk and POSTGRES_PASSWORD=postgres_dev_password
    - ACK020 [ ] redis service uses redis:7-alpine image
    - ACK021 [ ] redis service publishes port on 127.0.0.1:6379:6379 (not expose only)
    - ACK022 [ ] redis service mounts persistent named volume at /data with --appendonly yes
    - ACK023 [ ] redis service has a redis-cli ping healthcheck
    - ACK082 [ ] compose.yaml defines ONLY postgres and redis services
- TASK003:
    - ACK024 [ ] docker/Dockerfile exists
    - ACK025 [ ] Only a single Dockerfile exists in the repository, using 3 stages named frontend-builder, backend-builder, and runtime
    - ACK026 [ ] frontend-builder uses a Node Alpine base image (Node 22/24)
    - ACK027 [ ] frontend-builder runs npm ci
    - ACK028 [ ] frontend-builder runs npm run build
    - ACK029 [ ] backend-builder uses a Golang 1.27 Alpine base image
    - ACK030 [ ] backend-builder runs CGO_ENABLED=0 GOOS=linux go build -o /out/app .
    - ACK031 [ ] runtime uses an Alpine base image
    - ACK032 [ ] runtime installs ca-certificates
    - ACK033 [ ] runtime installs tzdata
    - ACK034 [ ] runtime sets WORKDIR and ENTRYPOINT/CMD, and copies /out/app from frontend/backend build pipeline (backend-builder)
    - ACK035 [ ] runtime preserves repo static files under public/ (e.g., public/favicon.ico) alongside compiled Vite build output from frontend-builder
    - ACK036 [ ] runtime creates storage/app/private, storage/app/public, storage/framework/sessions, and storage/logs and chowns them to the non-root runtime user before USER
    - ACK037 [ ] runtime executes as a non-root user
    - ACK038 [ ] .dockerignore exists at project root
    - ACK039 [ ] .dockerignore excludes node_modules
    - ACK040 [ ] .dockerignore excludes .git
    - ACK041 [ ] .dockerignore excludes storage/logs/*
    - ACK042 [ ] .dockerignore excludes .env and .env.* while keeping !.env.example
    - ACK043 [ ] .dockerignore anchors exclusion as /app (not bare app or **/app), preserving storage/app/
    - ACK044 [ ] .dockerignore excludes concrete temp-file globs (*.tmp, *.log, .DS_Store, tmp/)
- TASK004:
    - ACK045 [ ] .env.example is updated with new entries
    - ACK046 [ ] .env.example DATABASE_URL uses krm_app with krm_dev_password, database krm_desk, and ?sslmode=disable
    - ACK047 [ ] .env.example defines DB_MIGRATE_URL using krm_migrator with krm_migrator_dev_password, database krm_desk, and ?sslmode=disable
    - ACK048 [ ] .env.example REDIS_URL points to redis://127.0.0.1:6379
    - ACK049 [ ] .env.example sets SESSION_DRIVER=redis
    - ACK050 [ ] .env.example sets CACHE_STORE=redis
    - ACK051 [ ] .env.example sets QUEUE_CONNECTION=redis
    - ACK052 [ ] .env.example includes exact REVERB_APP_ID, REVERB_APP_KEY, REVERB_APP_SECRET, REVERB_HOST, REVERB_PORT, REVERB_SCHEME, VITE_REVERB_APP_KEY, VITE_REVERB_HOST, VITE_REVERB_PORT, and VITE_REVERB_SCHEME keys
    - ACK053 [ ] .env.example includes APP_KEY left empty or as a placeholder (real key generated only in local .env)
    - ACK054 [ ] Local .env mirrors .env.example with a valid APP_KEY and git check-ignore .env confirms it is untracked
    - ACK055 [ ] Neither .env.example nor local .env uses the postgres superuser in DATABASE_URL
- TASK007:
    - ACK065 [ ] package.json explicitly includes clsx, tailwind-merge, and lucide-react
    - ACK066 [ ] package-lock.json is regenerated/updated to reflect clsx, tailwind-merge, and lucide-react
    - ACK067 [ ] npm ci passes cleanly after the updates
- TASK005:
    - ACK056 [ ] components.json exists at project root
    - ACK057 [ ] components.json configures Tailwind CSS v4 (tailwind.config: "", tailwind.css: "resources/css/app.css", cssVariables: true)
    - ACK058 [ ] components.json defines exact @/* aliases matching tsconfig.json
    - ACK059 [ ] resources/js/lib/utils.ts exists
    - ACK060 [ ] utils.ts exports a cn() helper that combines clsx and tailwind-merge
    - ACK083 [ ] resources/js/components/ui/ exists (tracked via .gitkeep or initial file)
- TASK006:
    - ACK061 [ ] resources/css/app.css is updated
    - ACK062 [ ] app.css defines semantic white-label CSS variables (--background, --foreground, --primary, --primary-foreground, --accent, --accent-foreground)
    - ACK063 [ ] app.css is compatible with Tailwind CSS v4
    - ACK064 [ ] app.css uses @import "tailwindcss"; and Tailwind v4 CSS variables / @theme inline (while vite.config.ts retains @tailwindcss/vite)
- TASK008:
    - ACK068 [ ] Makefile exists at project root and declares .PHONY targets
    - ACK069 [ ] Makefile exposes an infra-up target
    - ACK070 [ ] Makefile exposes an infra-down target
    - ACK071 [ ] Makefile migrate target loads .env (set -a; [ -f .env ] && . ./.env; set +a;), fails fast if DB_MIGRATE_URL is empty, and passes DATABASE_URL="$$DB_MIGRATE_URL"
    - ACK072 [ ] Makefile exposes a test target running go test ./...
    - ACK073 [ ] Makefile exposes a docker-build target running docker build -f docker/Dockerfile -t krm-desk:bootstrap .
- TASK009:
    - ACK074 [ ] make infra-up brings postgres and redis services to healthy state
    - ACK075 [ ] DB check confirms krm_app has rolsuper=false, rolbypassrls=false, rolcreatedb=false, rolcreaterole=false, has_schema_privilege('krm_app','public','CREATE')=false, has_schema_privilege('krm_app','public','USAGE')=true, zero tables owned by krm_app in public, and pgcrypto/uuid-ossp installed
    - ACK076 [ ] Base migrations run explicitly via make migrate and leave tables owned by krm_migrator
    - ACK077 [ ] Welcome route (/) responds with HTTP 200 using krm_app and Redis-backed drivers
    - ACK078 [ ] npm run types:check passes without errors
    - ACK079 [ ] npm run build passes without errors or critical warnings
    - ACK080 [ ] go vet ./..., go test ./..., and npm run check pass cleanly
    - ACK081 [ ] docker build -f docker/Dockerfile -t krm-desk:bootstrap . exits with code 0 and image/container check confirms id -u != 0, writable storage/, public/favicon.ico + Vite build output present, and no .env or node_modules inside the image
    - ACK084 [ ] Native Laravel for Go root layout preserved (.agents/, AGENTS.md, CLAUDE.md, public/, storage/), no Vue/Pinia added, and no Sprint 1 domain tables/RLS policies created
    - ACK085 [ ] DML smoke test confirms krm_app can read/write tables created by krm_migrator
    - ACK086 [ ] .sdd/core/CONVENTIONS.md contains the snake_case JSON/API payload rule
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