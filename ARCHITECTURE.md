# KRM-Desk — Arquitectura y Estado Actual

> **Raíz documental:** `web-platform/` (alineada con `docs/qa/`, `docs/architecture/erd/schema/` y `.sdd/inputs/FOLLOW_UP.md`).
> **Fuente de verdad:** código real, migraciones Go/SQL, `docs/architecture/erd/schema/schema.json`, `go run . route:list` y `go list ./...`.

---

## Índice maestro

- **ADRs (`docs/adr/`):**
  - [001 — Multi-tenant con RLS en PostgreSQL](docs/adr/001-multi-tenant-rls.md)
  - [002 — `agents` vs `tenant_users`](docs/adr/002-agents-vs-tenant-users.md)
  - [003 — Frontera Clean Room AGPLv3](docs/adr/003-clean-room-agplv3.md)
  - [004 — Regulación de media por `supports_vision` e inbox](docs/adr/004-media-supports-vision.md)
- **ERD (`docs/architecture/erd/`):**
  - [Diagrama ERD generado por `tbls` (`schema.svg`)](docs/architecture/erd/schema/schema.svg)
  - [Resumen consolidado de las 21 tablas (`erd-summary.md`)](docs/architecture/erd/erd-summary.md)
  - [Notas de RLS, roles, FKs, triggers e invariantes (`erd-notes.md`)](docs/architecture/erd/erd-notes.md)
- **Diagramas C4 (`docs/architecture/c4/`):**
  - [C1 — Contexto (`c1-context.mmd`)](docs/architecture/c4/c1-context.mmd)
  - [C2 — Contenedores (`c2-container.mmd`)](docs/architecture/c4/c2-container.mmd)
  - [C3 — Componentes (`c3-component.mmd`)](docs/architecture/c4/c3-component.mmd)
- **Flujos de secuencia (`docs/architecture/flows/`):**
  - [Webhook entrante (`inbound-webhook.mmd`)](docs/architecture/flows/inbound-webhook.mmd)
  - [Respuesta de agente (`agent-reply.mmd`)](docs/architecture/flows/agent-reply.mmd)
- **Frontend y comunicación:**
  - [Documento maestro (`frontend-and-comms.md`)](docs/architecture/frontend-and-comms.md)
  - [Mapa de frontend (`frontend/frontend-map.md`)](docs/architecture/frontend/frontend-map.md)
  - [Contratos Inertia y HTTP (`contracts/inertia-and-http.md`)](docs/architecture/contracts/inertia-and-http.md)
  - [Eventos en tiempo real Reverb (`contracts/realtime-events.md`)](docs/architecture/contracts/realtime-events.md)

---

## Matriz de estado actual

Estados permitidos: `[IMPLEMENTED]`, `[IN_PROGRESS]`, `[PLANNED]`.

### Módulos y paquetes Go

| Módulo / Paquete | Estado | Notas |
| --- | --- | --- |
| Auth y sesión (`handlers/auth`, `models/user.go`) | `[IMPLEMENTED]` | Login, logout, sesión en BD |
| Multi-tenant y RLS (`middleware`, `services/tenant_context.go`) | `[IMPLEMENTED]` | `WithUserTx`, `WithTenantTx`, `WithTenantOnlyTx` |
| Tenant switcher (`handlers/tenant_switch`) | `[IMPLEMENTED]` | Cambio de workspace activo |
| Inboxes (`handlers/inboxes`, `inbox/config.go`) | `[IMPLEMENTED]` | CRUD, toggle, rotate secret |
| Conversaciones y mensajes (`handlers/conversations`, `conversation/`) | `[IMPLEMENTED]` | Listado paginado, detalle, envío, cambio de estado, typing |
| Adjuntos (`handlers/attachment`, `services/local_media_storage.go`, `services/attachment_validation.go`) | `[IMPLEMENTED]` | Almacenamiento local; `s3` permitido por CHECK en BD pero sin driver |
| Presencia (`handlers/presence`, `ws/presence.go`, `jobs/check_agent_offline.go`) | `[IMPLEMENTED]` | Heartbeat, disconnect y job offline |
| Webhooks (`handlers/webhook`, `routes/webhooks.go`) | `[IMPLEMENTED]` | Verificación GET y recepción POST sin sesión/CSRF |
| Reverb / Broadcasting (`ws/authorization.go`, `ws/broadcast.go`, `routes/channels.go`) | `[IMPLEMENTED]` | Canales privados `tenant.{tenant_uuid}.inboxes` y `tenant.{tenant_uuid}.conversation.{conversation_uuid}` |
| Canal Email (`inbox/email.go`) | `[IMPLEMENTED]` | Driver/configuración implementada |
| Canal WhatsApp Cloud API (`inbox/whatsapp.go`, `jobs/download_whatsapp_media.go`, `jobs/process_whatsapp_status.go`) | `[IMPLEMENTED]` | Webhook, descarga de media y estados de entrega |
| Canal Livechat | `[IN_PROGRESS]` | Valor en `inboxes_channel_check` y `interaction_type`; sin driver en `inbox/` |
| Canales Meta (Instagram/Facebook) | `[PLANNED]` | Valor `meta` en `inboxes_channel_check`; sin driver ni rutas propias |
| Canal MercadoLibre | `[PLANNED]` | Valor `mercadolibre` en `inboxes_channel_check`; sin driver ni rutas propias |
| Scheduler / `automation` (`E6`) | `[PLANNED]` | Recuperación de mensajes atascados en `processing` diferida a Sprint 2B |

### Tablas de base de datos (21)

| Grupo | Tablas | Estado |
| --- | --- | --- |
| Dominio / Canales (13) | `tenants`, `tenant_users`, `users`, `agents`, `contacts`, `visitors`, `contact_notes`, `inboxes`, `conversations`, `messages`, `attachments`, `webhook_tenants`, `webhook_endpoints` | `[IMPLEMENTED]` |
| Infraestructura (8) | `migrations`, `sessions`, `cache`, `cache_locks`, `jobs`, `job_batches`, `job_batch_jobs`, `failed_jobs` | `[IMPLEMENTED]` |

### Vistas React / Inertia

| Vista | Ruta | Estado |
| --- | --- | --- |
| `Welcome.tsx` | `GET /` | `[IMPLEMENTED]` |
| `Auth/Login.tsx` | `GET /login` | `[IMPLEMENTED]` |
| `Dashboard.tsx` | `GET /dashboard` | `[IMPLEMENTED]` |
| `Conversations/Index.tsx` | `GET /conversations`, `GET /conversations/{uuid}` | `[IMPLEMENTED]` |
| `Inboxes/Index.tsx` | `GET /inboxes` | `[IMPLEMENTED]` |
| `Error.tsx` | Fallback / errores HTTP | `[IMPLEMENTED]` |

---

## Cierres SDD y pendientes abiertos (`FOLLOW_UP.md`)

Ciclos registrados en `.sdd/logs/development-cycles/`:
- `BOOTSTRAP-2026-12-22-125333` — Bootstrap base de Laravel for Go + Inertia + Docker.
- `FEATURE-2026-12-22-204940` — Núcleo multi-tenant + RLS.
- `FEATURE-2026-12-23-123809` — Iteración de dominio/UI.
- `FEATURE-2026-12-23-182837` — `agents`, `inboxes`, `conversations`, `messages` y Reverb.
- `FEATURE-2026-12-24-121504` — Iteración intermedia.
- `FEATURE-2026-12-24-191247` — Mensajería externa, `attachments`, `webhook_tenants` y `webhook_endpoints`.
- `FEATURE-2026-12-25-134150` — Integración WhatsApp Cloud API y limpieza post-cierre.

Estado de pendientes conocidos (`.sdd/inputs/FOLLOW_UP.md`):
- **Abierto — `E6`:** Recuperación de mensajes salientes atascados en `processing` (diferido al scheduler de `automation` en Sprint 2B).
- **Resuelto en código actual:**
  - Override de `APP_ENV` en `make seed`: implementado en `Makefile` (`APP_ENV_SET` / `ORIG_APP_ENV`).
  - Tokens `:root`: definidos en `resources/css/app.css` con variables CSS Tailwind v4 (`oklch`).
  - Consolidación de tipos TS: separados en `resources/js/types/{agent,conversation,inbox,tenant,index}.ts`.

---

## Frontera Clean Room AGPLv3

KRM-Desk se desarrolla bajo aislamiento estricto de sala limpia (*clean room*). El código fuente en `web-platform/` (`handlers/`, `models/`, `services/`, `inbox/`, `jobs/`, `ws/`, `resources/js/`) no copia código ni esquemas protegidos por AGPLv3. Cualquier artefacto de referencia externa o ingeniería inversa queda excluido de este inventario y de las dependencias de compilación. Ver [ADR-003](docs/adr/003-clean-room-agplv3.md).

---

## Hallazgos y discrepancias

1. **`agents_tenant_user_foreign` usa `ON DELETE CASCADE`, no `ON DELETE NO ACTION`:** la migración `2024_01_01_000070_create_agents_table.go` define `ON DELETE CASCADE` para la FK compuesta `(tenant_id, user_id) -> tenant_users(tenant_id, user_id)`. En contraste, `ON DELETE NO ACTION` sí está presente en `conversations.inbox_id`, `conversations.contact_id`, `messages.sender_agent_id` y `contact_notes.author_user_id`.
2. **Canales en CHECK vs drivers implementados:** `inboxes_channel_check` admite `('email', 'livechat', 'whatsapp', 'meta', 'mercadolibre')`, pero en `inbox/` solo existen drivers para `email` y `whatsapp`.
3. **Discos de almacenamiento en `attachments`:** `attachments_storage_disk_check` admite `('local', 's3')`, pero solo `services/local_media_storage.go` está implementado.
4. **Ruta `/conversations/{uuid}/simulate-inbound`:** registrada condicionalmente solo cuando `APP_ENV` es `local` o `testing` (`routes/web.go`).
5. **Política de `FOLLOW_UP.md`:** el archivo vive en `.sdd/inputs/FOLLOW_UP.md` (no en la raíz de `web-platform/`). Los ítems previos (`APP_ENV` en `make seed`, tokens `:root`, consolidación de tipos TS) ya están resueltos en el código actual; solo `E6` sigue abierto.
