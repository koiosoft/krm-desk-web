# Notas de ERD, RLS, Roles e Invariantes (migración `000200`)

> **Última actualización:** 2026-12-30 (cierre `FEATURE-2026-12-30-120419`). Verificado con `psql "$DB_MIGRATE_URL"` sobre `krm_desk`.

## 1. Tablas con `ENABLE + FORCE ROW LEVEL SECURITY` (19/19)
- **4 políticas explícitas** (`SELECT`, `INSERT`, `UPDATE`, `DELETE`) en 18 tablas:
  `agent_ai_configs`, `agents`, `ai_models`, `ai_profile_knowledge_collections`, `ai_profiles`, `ai_providers`, `ai_turn_logs`, `attachments`, `contact_notes`, `contacts`, `conversations`, `inboxes`, `knowledge_chunks`, `knowledge_collections`, `knowledge_items`, `messages`, `tenant_users`, `visitors`.
- **1 política explícita** (`SELECT`) en 1 tabla:
  `tenants`.

## 2. Rol runtime `krm_app` y funciones `SECURITY DEFINER`
- `krm_app`: `rolsuper = f`, `rolcreatedb = f`, `rolcreaterole = f`, `rolbypassrls = f`, `has_schema_privilege('krm_app','public','CREATE') = f`.
- Funciones `SECURITY DEFINER` en esquemas no-sistema: **0**.

## 3. Extensión `pgvector`
- `vector` versión `1.0.0` presente tanto en `krm_desk` como en `template1`.

## 4. Foreign Keys compuestas `(tenant_id, <col>)` (28)
Todas las referencias entre tablas tenant-scoped usan FKs compuestas `(tenant_id, <col>)`. Las columnas anulables emplean `ON DELETE SET NULL (<col>)` para no anular `tenant_id`:
- `agent_ai_configs`: `(tenant_id, agent_id)`, `(tenant_id, ai_profile_id)`
- `agents`: `(tenant_id, user_id)` (`ON DELETE CASCADE`)
- `ai_models`: `(tenant_id, ai_provider_id)` (`ON DELETE CASCADE`)
- `ai_profile_knowledge_collections`: `(tenant_id, collection_id)`, `(tenant_id, ai_profile_id)` (`ON DELETE CASCADE`)
- `ai_profiles`: `(tenant_id, decision_model_id)`, `(tenant_id, primary_model_id)`
- `ai_turn_logs`: `(tenant_id, agent_id)`, `(tenant_id, conversation_id)`, `(tenant_id, decision_model_id)`, `(tenant_id, primary_model_id)`, `(tenant_id, ai_profile_id)`, `(tenant_id, response_message_id)`, `(tenant_id, trigger_message_id)`
- `attachments`: `(tenant_id, conversation_id)`, `(tenant_id, message_id)` (`ON DELETE CASCADE`)
- `contact_notes`: `(tenant_id, contact_id)` (`ON DELETE CASCADE`)
- `conversations`: `(tenant_id, assigned_agent_id)` (`ON DELETE SET NULL (assigned_agent_id)`), `(tenant_id, contact_id)`, `(tenant_id, inbox_id)`
- `inboxes`: `(tenant_id, default_ai_agent_id)` (`ON DELETE SET NULL (default_ai_agent_id)`)
- `knowledge_chunks`: `(tenant_id, item_id)` (`ON DELETE CASCADE`)
- `knowledge_collections`: `(tenant_id, embedding_model_id)`
- `knowledge_items`: `(tenant_id, collection_id)` (`ON DELETE CASCADE`)
- `messages`: `(tenant_id, conversation_id)` (`ON DELETE CASCADE`), `(tenant_id, sender_agent_id)`
- `visitors`: `(tenant_id, contact_id)` (`ON DELETE SET NULL (contact_id)`)

Excepción de una sola columna fuera de RLS: `webhook_endpoints_inbox_id_foreign` (`webhook_endpoints.inbox_id -> inboxes.id`).
