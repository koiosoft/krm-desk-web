# Database & RLS Readiness

## 1. Purpose
Define the normative database role separation and Row-Level Security (RLS) readiness invariants for KRM-Desk so tenant isolation can be enforced reliably from day one.

## 2. Role Separation Invariants
- **Runtime least privilege:** The application runtime **MUST** connect using a dedicated least-privilege role that is neither a superuser, nor a role/database creator, nor capable of bypassing RLS.
- **No runtime ownership:** The runtime role **MUST NOT** own schema tables or hold DDL privileges in the application schema.
- **Migration ownership:** Schema migrations **MUST** execute under a separate dedicated owner role with schema-modification privileges, distinct from the runtime role.
- **Default privileges:** The runtime role **MUST** automatically receive only schema usage, data-manipulation permissions on tables, and usage permissions on sequences created by the migration owner role, with a safe fallback for managed PostgreSQL providers where the owner role may differ.

## 3. Initialization Contract
- Database initialization **MUST** be idempotent so repeated executions succeed safely without failing on existing roles, extensions, or grants.
- Database initialization **MUST** remain cloud-portable and **MUST NOT** assume or hardcode the default superuser role name of a single hosting environment.
- Required cryptographic and UUID database extensions **SHOULD** be enabled during initialization rather than ad hoc inside application code.

## 4. Migration Contract
- Schema changes **MUST** be applied through forward-only migrations executed with the migration owner credentials.
- Runtime application startup **MUST NOT** require DDL privileges.

## 5. Verification Invariants
- The runtime role lacks superuser, bypass-RLS, and table-ownership privileges.
- Runtime data-manipulation operations succeed on tables and sequences created by the migration owner role.
- **Inspecting RLS-guarded tables:** The `tenants` table enforces `FORCE ROW LEVEL SECURITY`
  and carries only a `SELECT` policy, so the migration owner role (`DB_MIGRATE_URL`,
  `krm_migrator`) returns **zero rows** when queried directly even though the data is present.
  For ad-hoc inspection use the superuser test connection (`DB_TEST_URL`), not the migration
  connection. Seeders work around this by temporarily running
  `ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY` inside their transaction and restoring it.
