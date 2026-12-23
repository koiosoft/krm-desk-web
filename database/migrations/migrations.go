package migrations

import "go.laravel.com/db"

var All = []db.Migration{
	{Name: "0001_01_01_000000_create_users_table", Run: createUsersTable},
	{Name: "0001_01_01_000001_create_sessions_table", Run: createSessionsTable},
	{Name: "0001_01_01_000002_create_cache_table", Run: createCacheTable},
	{Name: "0001_01_01_000003_create_jobs_table", Run: createJobsTable},
	{Name: "2024_01_01_000010_create_tenants_table", Run: createTenantsTable},
	{Name: "2024_01_01_000020_create_tenant_users_table", Run: createTenantUsersTable},
	{Name: "2024_01_01_000030_create_contacts_table", Run: createContactsTable},
	{Name: "2024_01_01_000040_create_visitors_table", Run: createVisitorsTable},
	{Name: "2024_01_01_000050_create_contact_notes_table", Run: createContactNotesTable},
	{Name: "2024_01_01_000060_enable_tenant_rls_policies", Run: enableTenantRLSPolicies},
}
