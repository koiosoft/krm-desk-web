## Specification: TASK022
Register the KOIOSOFT AI seeder in the existing seeder entry-point source file using the project's established optional seeding convention, replacing the absence of a supported invocation path.
Add safe optional AI seeder placeholders to .env.example for OPENROUTER_API_KEY and the agreed model slug environment variables; include no real credentials and leave existing APP_KEY configuration behavior unchanged.
Keep this configuration change limited to backend seeding in the entry-point file and .env.example; do not add React CRUD pages or AI HTTP endpoints.