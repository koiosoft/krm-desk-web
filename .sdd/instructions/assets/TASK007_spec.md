## Specification: TASK007
Execution order: Run TASK007 BEFORE TASK005 so imports resolve immediately.
Explicitly install shadcn/ui runtime dependencies: clsx, tailwind-merge, and lucide-react.
Regenerate package-lock.json and verify npm ci passes cleanly.
Dependency managers | go mod (backend) and npm (frontend) | Matches existing go.mod/go.sum and package.json/package-lock.json.
