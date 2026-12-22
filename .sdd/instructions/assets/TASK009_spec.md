## Specification: TASK009
Run the full Layer 0 verification suite:
- make infra-up brings postgres and redis to healthy state.
- DB check confirms krm_app has rolsuper=false, rolbypassrls=false, rolcreatedb=false, rolcreaterole=false, has_schema_privilege('krm_app','public','CREATE')=false, has_schema_privilege('krm_app','public','USAGE')=true, zero tables owned by krm_app in public, and pgcrypto/uuid-ossp installed.
- Base migrations run explicitly via make migrate and leave tables owned by krm_migrator.
- DML smoke test confirms krm_app can read/write tables created by krm_migrator.
- Welcome route (/) responds with HTTP 200 using krm_app and Redis-backed drivers.
- npm run types:check, npm run check, npm run build, go vet ./..., and go test ./... pass cleanly.
- docker build -f docker/Dockerfile -t krm-desk:bootstrap . exits with code 0, and image/container check confirms id -u != 0, writable storage/, public/favicon.ico + Vite build output present, and no .env or node_modules inside the image.
- Native Laravel for Go layout preserved (.agents/, AGENTS.md, CLAUDE.md, public/, storage/), no Vue/Pinia added, and no Sprint 1 domain tables/RLS policies created.
- .sdd/core/CONVENTIONS.md contains the snake_case JSON/API payload rule.
