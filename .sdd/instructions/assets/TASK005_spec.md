## Specification: TASK005
Prerequisite: Execute TASK007 before TASK005 so clsx, tailwind-merge, and lucide-react are already installed.
UI component base | shadcn/ui + white-label CSS variables | Required for KRM-Desk theming.
Frontend stack | React 19.3, TypeScript 5.9, Tailwind CSS 4.3, Inertia v3 (@inertiajs/react), Vite Plus (vp).
Create:
- components.json at project root configured for Tailwind CSS v4 (tailwind.config: "", tailwind.css: "resources/css/app.css", cssVariables: true, exact @/* aliases matching tsconfig.json).
- resources/js/lib/utils.ts exporting the cn() helper combining clsx and tailwind-merge.
- resources/js/components/ui/ directory (tracked via .gitkeep or initial file).
