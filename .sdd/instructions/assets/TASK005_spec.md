## Specification: TASK005
Update database/seeders/koiosoft_tenant_seeder.go to upsert the tenant admin's human agents row, adding the missing agent rather than assuming every tenant_users member must become an agent.
Update database/seeders/demo_tenant_seeder.go to upsert the tenant admin's human agents row without creating duplicates on repeated runs.
Use transactional NO FORCE ROW LEVEL SECURITY followed by restoration of FORCE ROW LEVEL SECURITY in both seeder files, matching the migration backfill's idempotent conflict handling.