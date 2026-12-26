# ADR-001: Multi-tenant con RLS en PostgreSQL

- **Estado:** Aceptado / Implementado
- **Contexto:** KRM-Desk es una plataforma SaaS multi-tenant donde ningún usuario ni job debe leer o modificar datos de otro tenant.
- **Decisión:**
  - Habilitar `ENABLE ROW LEVEL SECURITY` y `FORCE ROW LEVEL SECURITY` en tablas de dominio (`tenants`, `tenant_users`, `contacts`, `visitors`, `contact_notes`, `agents`, `inboxes`, `conversations`, `messages`, `attachments`).
  - Usar variables locales de transacción via `set_config(..., true)`: `app.current_tenant_id` y `app.current_user_id`.
  - Exponer tres helpers en `services/tenant_context.go`:
    - `WithUserTx`: solo `app.current_user_id` (para resolver membresías antes de elegir tenant).
    - `WithTenantTx`: `app.current_tenant_id` + `app.current_user_id` (peticiones autenticadas).
    - `WithTenantOnlyTx`: solo `app.current_tenant_id` (jobs/webhooks sin `user_id`).
  - Separar roles de BD: `krm_app` (sin bypass de RLS, permisos `SELECT/INSERT/UPDATE/DELETE`) y `krm_migrator` (usado por `DB_MIGRATE_URL` en `Makefile` para DDL y backfills).
- **Consecuencias:** El aislamiento se aplica en el motor de BD aunque una consulta omita `WHERE tenant_id = ?`. Los backfills entre tenants en migraciones deben suspender `FORCE ROW LEVEL SECURITY` dentro de una transacción controlada.
