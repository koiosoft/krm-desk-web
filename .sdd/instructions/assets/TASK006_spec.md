## Specification: TASK006
UI component base | shadcn/ui + white-label CSS variables (--primary, --accent, etc.) | Required by BOOTSTRAP.md for KRM-Desk theming.
Assumption: resources/css/app.css uses Tailwind CSS v4 (@tailwindcss/vite); shadcn/ui will be initialized compatible with Tailwind v4 and the existing @/* alias in tsconfig.json.
Task 5 — Initialize shadcn/ui base: Add components.json, resources/js/lib/utils.ts, and update resources/css/app.css with Tailwind v4 theme variables ready for white-labeling (--primary, --accent, etc.).