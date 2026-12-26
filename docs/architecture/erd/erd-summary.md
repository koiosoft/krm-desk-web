# Resumen Consolidado del Esquema ERD (21 tablas)

> **Fuente primaria:** `docs/architecture/erd/schema/schema.json` (generado por `tbls`), contrastado con `database/migrations/`.
> **Diagrama completo:** [schema.svg](schema/schema.svg).
> Para políticas RLS, roles, triggers e invariantes no reflejados por `tbls`, ver [erd-notes.md](erd-notes.md).

---

## Dominio / Canales (13 tablas)

### `tenants`
Workspace multi-tenant raíz.

| Columna | Tipo | Nulo | Default | Clave / nota |
| --- | --- | --- | --- | --- |
| `id` | `bigint` | No | `nextval('tenants_id_seq')` | PK |
| `uuid` | `uuid` | No | — | UNIQUE (`tenants_uuid_unique`) |
| `name` | `text` | No | — | |
| `slug` | `text` | No | — | UNIQUE (`tenants_slug_unique`) |
| `brand_primary` | `text` | No | — | |
| `brand_accent` | `text` | No | — | |
| `logo_url` | `text` | Sí | — | |
| `is_active` | `boolean` | No | `true` | |
| `created_at` | `timestamptz` | Sí | — | |
| `updated_at` | `timestamptz` | Sí | — | |

### `users`
Cuentas globales de autenticación.

| Columna | Tipo | Nulo | Default | Clave / nota |
| --- | --- | --- | --- | --- |
| `id` | `bigint` | No | `nextval('users_id_seq')` | PK |
| `name` | `varchar(255)` | No | — | |
| `email` | `varchar(255)` | No | — | UNIQUE (`users_email_unique`) |
| `email_verified_at` | `timestamp(6)` | Sí | — | |
| `password` | `varchar(255)` | No | — | |
| `remember_token` | `varchar(100)` | Sí | — | |
| `created_at` | `timestamp(6)` | Sí | — | |
| `updated_at` | `timestamp(6)` | Sí | — | |

### `tenant_users`
Membresía usuario ↔ tenant, rol y disponibilidad.

| Columna | Tipo | Nulo | Default | Clave / nota |
| --- | --- | --- | --- | --- |
| `id` | `bigint` | No | `nextval('tenant_users_id_seq')` | PK |
| `tenant_id` | `bigint` | No | — | FK → `tenants(id)` ON DELETE CASCADE; UNIQUE `(tenant_id, user_id)` |
| `user_id` | `bigint` | No | — | FK → `users(id)` ON DELETE CASCADE; UNIQUE `(tenant_id, user_id)` |
| `role` | `text` | No | `'agent'` | CHECK `IN ('admin','agent')` |
| `availability` | `text` | No | `'offline'` | CHECK `IN ('online','away','offline')` |
| `last_active_at` | `timestamptz` | Sí | — | |
| `created_at` | `timestamptz` | Sí | — | |
| `updated_at` | `timestamptz` | Sí | — | |

### `agents`
Agentes de atención (`human` vinculado a `tenant_users` o `ai` sin `user_id`).

| Columna | Tipo | Nulo | Default | Clave / nota |
| --- | --- | --- | --- | --- |
| `id` | `bigint` | No | `nextval('agents_id_seq')` | PK |
| `tenant_id` | `bigint` | No | — | FK → `tenants(id)` CASCADE; parte de FK compuesta `(tenant_id, user_id)` |
| `uuid` | `uuid` | No | — | UNIQUE (`agents_uuid_unique`) |
| `kind` | `text` | No | — | CHECK `agents_kind_user_check` (`human`/`ai`) |
| `user_id` | `bigint` | Sí | — | FK compuesta → `tenant_users(tenant_id, user_id)` CASCADE |
| `display_name` | `text` | No | — | |
| `is_active` | `boolean` | No | `true` | |
| `created_at` | `timestamptz` | Sí | — | |
| `updated_at` | `timestamptz` | Sí | — | |

### `contacts`
Contactos externos por tenant.

| Columna | Tipo | Nulo | Default | Clave / nota |
| --- | --- | --- | --- | --- |
| `id` | `bigint` | No | `nextval('contacts_id_seq')` | PK |
| `tenant_id` | `bigint` | No | — | FK → `tenants(id)` ON DELETE CASCADE |
| `uuid` | `uuid` | No | — | UNIQUE (`contacts_uuid_unique`) |
| `name` | `text` | No | — | |
| `email` | `text` | Sí | — | |
| `phone` | `text` | Sí | — | |
| `external_id` | `text` | Sí | — | |
| `created_at` | `timestamptz` | Sí | — | |
| `updated_at` | `timestamptz` | Sí | — | |

### `visitors`
Visitantes anónimos o vinculados a un contacto.

| Columna | Tipo | Nulo | Default | Clave / nota |
| --- | --- | --- | --- | --- |
| `id` | `bigint` | No | `nextval('visitors_id_seq')` | PK |
| `tenant_id` | `bigint` | No | — | FK → `tenants(id)` ON DELETE CASCADE |
| `uuid` | `uuid` | No | — | UNIQUE (`visitors_uuid_unique`) |
| `contact_id` | `bigint` | Sí | — | FK → `contacts(id)` ON DELETE SET NULL |
| `last_seen_at` | `timestamptz` | Sí | — | |
| `created_at` | `timestamptz` | Sí | — | |
| `updated_at` | `timestamptz` | Sí | — | |

### `contact_notes`
Notas internas asociadas a un contacto.

| Columna | Tipo | Nulo | Default | Clave / nota |
| --- | --- | --- | --- | --- |
| `id` | `bigint` | No | `nextval('contact_notes_id_seq')` | PK |
| `tenant_id` | `bigint` | No | — | FK → `tenants(id)` ON DELETE CASCADE |
| `contact_id` | `bigint` | No | — | FK → `contacts(id)` ON DELETE CASCADE |
| `author_user_id` | `bigint` | No | — | FK → `users(id)` ON DELETE NO ACTION |
| `body` | `text` | No | — | |
| `created_at` | `timestamptz` | Sí | — | |
| `updated_at` | `timestamptz` | Sí | — | |

### `inboxes`
Canales configurados por tenant con secretos cifrados.

| Columna | Tipo | Nulo | Default | Clave / nota |
| --- | --- | --- | --- | --- |
| `id` | `bigint` | No | `nextval('inboxes_id_seq')` | PK |
| `tenant_id` | `bigint` | No | — | FK → `tenants(id)` ON DELETE CASCADE |
| `uuid` | `uuid` | No | — | UNIQUE (`inboxes_uuid_unique`) |
| `name` | `text` | No | — | |
| `channel` | `text` | No | — | CHECK `IN ('email','livechat','whatsapp','meta','mercadolibre')` |
| `category` | `text` | No | `'general'` | |
| `encrypted_config` | `text` | No | — | Nunca serializado al frontend |
| `webhook_secret` | `text` | No | — | Nunca serializado al frontend (solo flash en creación/rotación) |
| `from_address` | `text` | Sí | — | |
| `from_name_template` | `text` | Sí | — | |
| `reply_to_address` | `text` | Sí | — | |
| `deleted_at` | `timestamptz` | Sí | — | Soft delete |
| `is_active` | `boolean` | No | `true` | |
| `created_at` | `timestamptz` | Sí | — | |
| `updated_at` | `timestamptz` | Sí | — | |

### `conversations`
Hilos de atención entre un contacto y un inbox.

| Columna | Tipo | Nulo | Default | Clave / nota |
| --- | --- | --- | --- | --- |
| `id` | `bigint` | No | `nextval('conversations_id_seq')` | PK |
| `tenant_id` | `bigint` | No | — | FK → `tenants(id)` ON DELETE CASCADE |
| `uuid` | `uuid` | No | — | UNIQUE (`conversations_uuid_unique`) |
| `inbox_id` | `bigint` | No | — | FK → `inboxes(id)` ON DELETE NO ACTION |
| `contact_id` | `bigint` | No | — | FK → `contacts(id)` ON DELETE NO ACTION |
| `assigned_agent_id` | `bigint` | Sí | — | FK → `agents(id)` ON DELETE SET NULL |
| `status` | `text` | No | `'open'` | CHECK `IN ('open','abandoned','resolved')` |
| `interaction_type` | `text` | No | `'direct_message'` | CHECK `IN ('direct_message','post_comment','public_question','email','livechat')` |
| `messaging_window_expires_at` | `timestamptz` | Sí | — | Ventana de mensajería externa (p. ej. 24h WhatsApp) |
| `subject` | `text` | Sí | — | |
| `external_thread_id` | `text` | Sí | — | |
| `channel_metadata` | `jsonb` | No | `'{}'::jsonb` | |
| `last_message_at` | `timestamptz` | Sí | — | |
| `created_at` | `timestamptz` | Sí | — | |
| `updated_at` | `timestamptz` | Sí | — | |

### `messages`
Mensajes entrantes, salientes y notas internas.

| Columna | Tipo | Nulo | Default | Clave / nota |
| --- | --- | --- | --- | --- |
| `id` | `bigint` | No | `nextval('messages_id_seq')` | PK |
| `tenant_id` | `bigint` | No | — | FK → `tenants(id)` ON DELETE CASCADE |
| `uuid` | `uuid` | No | — | UNIQUE (`messages_uuid_unique`) |
| `conversation_id` | `bigint` | No | — | FK → `conversations(id)` ON DELETE CASCADE |
| `direction` | `text` | No | — | CHECK `IN ('inbound','outbound','internal_note')` |
| `sender_type` | `text` | No | — | CHECK `IN ('contact','agent','system')` |
| `sender_agent_id` | `bigint` | Sí | — | FK → `agents(id)` ON DELETE NO ACTION; CHECK `messages_sender_agent_check` |
| `body` | `text` | No | — | |
| `delivery_status` | `text` | No | — | CHECK `IN ('pending','processing','sent','failed')` |
| `external_message_id` | `text` | Sí | — | |
| `channel_metadata` | `jsonb` | No | `'{}'::jsonb` | |
| `attempts` | `integer` | No | `0` | |
| `last_error` | `text` | Sí | — | |
| `created_at` | `timestamptz` | Sí | — | |
| `updated_at` | `timestamptz` | Sí | — | |

### `attachments`
Metadata de adjuntos multimedia asociados a mensajes.

| Columna | Tipo | Nulo | Default | Clave / nota |
| --- | --- | --- | --- | --- |
| `id` | `bigint` | No | IDENTITY | PK |
| `tenant_id` | `bigint` | No | — | FK → `tenants(id)` ON DELETE CASCADE |
| `uuid` | `uuid` | No | — | UNIQUE (`attachments_uuid_unique`) |
| `conversation_id` | `bigint` | No | — | FK → `conversations(id)` ON DELETE CASCADE |
| `message_id` | `bigint` | No | — | FK → `messages(id)` ON DELETE CASCADE |
| `storage_disk` | `text` | No | `'local'` | CHECK `IN ('local','s3')` |
| `storage_path` | `text` | No | — | Nunca expuesto al frontend |
| `original_filename` | `text` | No | — | |
| `mime_type` | `text` | No | — | |
| `size_bytes` | `bigint` | No | — | CHECK `size_bytes >= 0` |
| `external_media_id` | `text` | Sí | — | Índice único parcial `(tenant_id, external_media_id) WHERE NOT NULL` |
| `status` | `text` | No | `'ready'` | CHECK `IN ('pending','ready','failed')` |
| `last_error` | `text` | Sí | — | |
| `created_at` | `timestamptz` | No | `now()` | |
| `updated_at` | `timestamptz` | No | `now()` | |

### `webhook_tenants`
Índice de enrutamiento pre-RLS de tenants para webhooks públicos.

| Columna | Tipo | Nulo | Default | Clave / nota |
| --- | --- | --- | --- | --- |
| `tenant_id` | `bigint` | No | — | PK; FK → `tenants(id)` ON DELETE CASCADE |
| `tenant_uuid` | `uuid` | No | — | UNIQUE (`webhook_tenants_tenant_uuid_unique`) |
| `is_active` | `boolean` | No | — | Sincronizado por trigger `tenants_sync_webhook_tenant` |

### `webhook_endpoints`
Índice de enrutamiento pre-RLS de inboxes para webhooks públicos.

| Columna | Tipo | Nulo | Default | Clave / nota |
| --- | --- | --- | --- | --- |
| `inbox_id` | `bigint` | No | — | PK; FK → `inboxes(id)` ON DELETE CASCADE |
| `tenant_id` | `bigint` | No | — | FK → `tenants(id)` ON DELETE CASCADE |
| `inbox_uuid` | `uuid` | No | — | UNIQUE (`webhook_endpoints_inbox_uuid_unique`) |
| `channel` | `text` | No | — | Sincronizado por trigger `inboxes_sync_webhook_endpoint` |
| `is_active` | `boolean` | No | — | |
| `deleted_at` | `timestamptz` | Sí | — | |

---

## Infraestructura (8 tablas)

### `migrations`
| Columna | Tipo | Nulo | Default | Clave / nota |
| --- | --- | --- | --- | --- |
| `id` | `integer` | No | `nextval('migrations_id_seq')` | PK |
| `migration` | `varchar(255)` | No | — | |
| `batch` | `integer` | No | — | |

### `sessions`
| Columna | Tipo | Nulo | Default | Clave / nota |
| --- | --- | --- | --- | --- |
| `id` | `varchar(255)` | No | — | PK |
| `user_id` | `bigint` | Sí | — | |
| `ip_address` | `varchar(45)` | Sí | — | |
| `user_agent` | `text` | Sí | — | |
| `payload` | `text` | No | — | |
| `last_activity` | `timestamp(6)` | No | — | |

### `cache`
| Columna | Tipo | Nulo | Default | Clave / nota |
| --- | --- | --- | --- | --- |
| `key` | `varchar(255)` | No | — | PK |
| `value` | `text` | No | — | |
| `expiration` | `timestamp(6)` | No | — | |

### `cache_locks`
| Columna | Tipo | Nulo | Default | Clave / nota |
| --- | --- | --- | --- | --- |
| `key` | `varchar(255)` | No | — | PK |
| `owner` | `varchar(255)` | No | — | |
| `expiration` | `timestamp(6)` | No | — | |

### `jobs`
| Columna | Tipo | Nulo | Default | Clave / nota |
| --- | --- | --- | --- | --- |
| `id` | `bigint` | No | `nextval('jobs_id_seq')` | PK |
| `queue` | `varchar(255)` | No | — | |
| `payload` | `text` | No | — | |
| `attempts` | `integer` | No | `0` | |
| `reserved_at` | `timestamp(6)` | Sí | — | |
| `available_at` | `timestamp(6)` | No | — | |
| `created_at` | `timestamp(6)` | No | — | |

### `job_batches`
| Columna | Tipo | Nulo | Default | Clave / nota |
| --- | --- | --- | --- | --- |
| `id` | `varchar(36)` | No | — | PK |
| `name` | `varchar(255)` | Sí | — | |
| `total_jobs` | `integer` | No | — | |
| `pending_jobs` | `integer` | No | — | |
| `failed_jobs` | `integer` | No | — | |
| `options` | `text` | No | — | |
| `cancelled_at` | `timestamp(6)` | Sí | — | |
| `created_at` | `timestamp(6)` | No | — | |
| `finished_at` | `timestamp(6)` | Sí | — | |

### `job_batch_jobs`
| Columna | Tipo | Nulo | Default | Clave / nota |
| --- | --- | --- | --- | --- |
| `batch_id` | `varchar(36)` | No | — | PK compuesta |
| `job_id` | `varchar(36)` | No | — | PK compuesta |
| `status` | `varchar(16)` | No | — | |

### `failed_jobs`
| Columna | Tipo | Nulo | Default | Clave / nota |
| --- | --- | --- | --- | --- |
| `id` | `bigint` | No | `nextval('failed_jobs_id_seq')` | PK |
| `job_id` | `varchar(36)` | No | — | UNIQUE (`failed_jobs_job_id_unique`) |
| `connection` | `varchar(255)` | No | — | |
| `queue` | `varchar(255)` | No | — | |
| `payload` | `text` | No | — | |
| `error` | `text` | No | — | |
| `failed_at` | `timestamp(6)` | No | — | |
