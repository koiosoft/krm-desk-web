# Notas de Esquema (lo que `tbls` no refleja)

## 1. Políticas RLS (Row-Level Security)

Las migraciones habilitan `ENABLE ROW LEVEL SECURITY` y `FORCE ROW LEVEL SECURITY` en:
`tenants`, `tenant_users`, `contacts`, `visitors`, `contact_notes`, `agents`, `inboxes`, `conversations`, `messages`, `attachments`.

Variables de sesión locales a transacción (`set_config(key, val, true)` en `services/tenant_context.go`):
- `app.current_tenant_id`
- `app.current_user_id`

Políticas clave:
- `tenants`: `SELECT` solo si existe membresía en `tenant_users` para `app.current_user_id`.
- `tenant_users`: `SELECT` dual (`tenant_id = current_tenant_id OR user_id = current_user_id`). `INSERT/UPDATE/DELETE` por `tenant_id`.
- Resto de tablas de dominio: `SELECT/INSERT/UPDATE/DELETE` estrictamente acotados a `tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::bigint`.

## 2. Contextos transaccionales (`services/tenant_context.go`)

- `WithUserTx(ctx, userID, fn)`: fija solo `app.current_user_id` (para resolver membresías y autorizar canales Reverb antes de fijar tenant).
- `WithTenantTx(ctx, tenantID, userID, fn)`: fija ambos settings (middleware `TenantContextTx` en rutas autenticadas).
- `WithTenantOnlyTx(ctx, tenantID, fn)`: fija solo `app.current_tenant_id` (jobs y procesamiento de webhooks sin `user_id`).

## 3. Roles de PostgreSQL

- `krm_app`: rol de runtime de la aplicación; sujeto a `FORCE ROW LEVEL SECURITY` y con grants explícitos `SELECT, INSERT, UPDATE, DELETE` (y `USAGE` en secuencias como `attachments_id_seq`).
- `krm_migrator`: rol usado por `DB_MIGRATE_URL` en `Makefile` para migraciones, DDL y backfills (donde se suspende `FORCE ROW LEVEL SECURITY` temporalmente dentro de una transacción).

## 4. Rol de `webhook_tenants` y `webhook_endpoints` (resolución pre-RLS)

Los webhooks públicos (`GET|POST /webhooks/{channel}/{tenant_uuid}/{inbox_uuid}`) son stateless y llegan **sin sesión, sin `user_id` y sin `tenant_id` numérico**. Dado que `tenants` e `inboxes` tienen `FORCE ROW LEVEL SECURITY`, no pueden consultarse antes de conocer `tenant_id`.

Por ello existen dos tablas espejo **sin RLS**:
- `webhook_tenants`: mapea `tenant_uuid` → `tenant_id` e `is_active`.
- `webhook_endpoints`: mapea `inbox_uuid` → `(inbox_id, tenant_id, channel, is_active, deleted_at)`.

Triggers de sincronización automática (`create_webhook_routing_indexes.go`):
- `tenants_sync_webhook_tenant` (`AFTER INSERT OR UPDATE ON tenants` → `sync_webhook_tenant()`).
- `inboxes_sync_webhook_endpoint` (`AFTER INSERT OR UPDATE ON inboxes` → `sync_webhook_endpoint()`).

Flujo: el handler resuelve `tenant_id` e `inbox_id` vía estas tablas sin RLS, verifica `is_active`, `deleted_at IS NULL` y coincidencia de `channel`, y luego abre `WithTenantOnlyTx(ctx, tenantID, ...)` para leer `inboxes.encrypted_config` / `webhook_secret` y persistir mensajes/adjuntos bajo RLS.

## 5. FKs compuestas y políticas `ON DELETE`

- `agents_tenant_user_foreign`: FK compuesta `(tenant_id, user_id) -> tenant_users(tenant_id, user_id) MATCH SIMPLE ON DELETE CASCADE` (`database/migrations/2024_01_01_000070_create_agents_table.go`). *(Nota: la migración real usa `CASCADE`, no `NO ACTION`.)*
- **Efecto combinado actual:** borrar un registro en `tenant_users` sin mensajes elimina su fila en `agents` (`ON DELETE CASCADE`), mientras que si existen mensajes asociados el `ON DELETE NO ACTION` en `messages.sender_agent_id` frena el borrado (pendiente decidir en Sprint 2B si se usa desactivación lógica o migración a `ON DELETE NO ACTION`).
- `ON DELETE NO ACTION` (preserva historial):
  - `conversations.inbox_id -> inboxes(id)`
  - `conversations.contact_id -> contacts(id)`
  - `messages.sender_agent_id -> agents(id)`
  - `contact_notes.author_user_id -> users(id)`
- `ON DELETE SET NULL`:
  - `conversations.assigned_agent_id -> agents(id)`
  - `visitors.contact_id -> contacts(id)`

## 6. Índices parciales e invariantes no obvios

- `agents_tenant_id_user_id_unique`: `UNIQUE (tenant_id, user_id) WHERE user_id IS NOT NULL` (múltiples agentes `ai` permitidos por tenant).
- `inboxes_tenant_id_category_index` y `inboxes_tenant_id_channel_index`: `WHERE deleted_at IS NULL`.
- `conversations_tenant_id_assigned_agent_id_index`: `WHERE assigned_agent_id IS NOT NULL`.
- `conversations_tenant_id_inbox_id_external_thread_id_index`: `WHERE external_thread_id IS NOT NULL`.
- `messages_tenant_id_conversation_id_external_message_id_unique`: `WHERE external_message_id IS NOT NULL` (idempotencia por conversación).
- `messages_tenant_id_external_message_id_index`: `WHERE external_message_id IS NOT NULL`.
- `attachments_tenant_id_external_media_id_unique`: `WHERE external_media_id IS NOT NULL` (idempotencia de descarga de media).
