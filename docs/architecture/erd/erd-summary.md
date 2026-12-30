# Resumen ERD — KRM-Desk (migración `000200`)

> **Última actualización:** 2026-12-30 (cierre `FEATURE-2026-12-30-120419`).
> **Nota:** `docs/architecture/erd/schema/` no se regeneró en esta pasada porque `tbls` no está instalado en el entorno. No editar `schema.json` ni `schema.svg` a mano.

## Conteo real de tablas en `public` (30)

| Grupo | Cantidad | Tablas |
| --- | --- | --- |
| Dominio / Canales | 13 | `tenants`, `tenant_users`, `users`, `agents`, `contacts`, `visitors`, `contact_notes`, `inboxes`, `conversations`, `messages`, `attachments`, `webhook_tenants`, `webhook_endpoints` |
| Motor IA | 5 | `ai_providers`, `ai_models`, `ai_profiles`, `agent_ai_configs`, `ai_turn_logs` |
| Base de Conocimiento / RAG (`pgvector`) | 4 | `knowledge_collections`, `knowledge_items`, `knowledge_chunks`, `ai_profile_knowledge_collections` |
| Infraestructura Laravel for Go | 8 | `migrations`, `sessions`, `cache`, `cache_locks`, `jobs`, `job_batches`, `job_batch_jobs`, `failed_jobs` |

## Adiciones destacadas hasta `000200`
- `tenants`: `default_locale` (`text NOT NULL DEFAULT 'es'`, `CHECK` en `('es', 'en')`) — `2024_01_01_000200_add_locale_preferences`.
- `users`: `locale` (`text NULL`, `CHECK` en `NULL` o `('es', 'en')`) — `2024_01_01_000200_add_locale_preferences`.
- `conversations`: `unread_count`, `ai_paused`, `ai_pause_reason` y nuevos índices de automatización/unread (`2024_01_01_000190_add_conversation_unread_count_and_automation_indexes`).
- `inboxes`: `media_ingestion`, `default_ai_agent_id`.
- `ai_models`: `model_kind` (incluyendo modelos de embedding para RAG).
- `ai_turn_logs`: telemetría RAG (`retrieval_mode`, `retrieved_chunks`, `jev_verdict`, `retry_count`, `total_tokens`, `total_latency_ms`).
- `knowledge_chunks`: columna vectorial respaldada por extensión `vector` (`1.0.0`).
