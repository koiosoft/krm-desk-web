## Specification: TASK003
Production container | Single 3-stage docker/Dockerfile (frontend-builder, backend-builder, runtime Alpine) | Minimal, non-root static Go binary + compiled assets; only one Dockerfile in the repo.
Resolved (resources/resources.go): Verified that resources/resources.go only embeds views (//go:embed views); compiled Vite assets under public/ are not embedded in the Go binary, so frontend-builder output is copied directly into the runtime stage (not backend-builder).
Backend runtime | Go 1.27 + Laravel for Go v0.4.0 | Already installed in go.mod.
Frontend stack | React 19.3, TypeScript 5.9, Tailwind CSS 4.3, Inertia v3 (@inertiajs/react), Vite Plus (vp) | Already installed in package.json and vite.config.ts.
- frontend-builder (Node 22/24 Alpine): npm ci + npm run build.
- backend-builder (Golang 1.27 Alpine): CGO_ENABLED=0 GOOS=linux go build -o /out/app .
- runtime (Alpine with ca-certificates and tzdata): set WORKDIR and ENTRYPOINT/CMD, copy /out/app from backend-builder, preserve repo static files under public/ (e.g., public/favicon.ico) alongside compiled public/build output from frontend-builder, create storage/app/private, storage/app/public, storage/framework/sessions, and storage/logs and chown them to the non-root user before USER.
- .dockerignore: exclude node_modules, .git, storage/logs/*, .env and .env.* (keeping !.env.example), /app (anchored to root so storage/app/ is preserved), and concrete temp-file globs (*.tmp, *.log, .DS_Store, tmp/).
