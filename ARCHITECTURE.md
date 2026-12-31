# KRM-Desk — Arquitectura y Estado Actual

> **Última actualización:** 2026-12-31
> **Raíz documental:** `web-platform/` (alineada con `docs/qa/`, `docs/architecture/erd/` y `.sdd/inputs/FOLLOW_UP.md`).
> **Nota:** `docs/architecture/erd/schema/` es salida autogenerada por `tbls` (`schema.json` / `schema.svg`) y no debe editarse a mano (`tbls` no instalado en este entorno; regenerar cuando esté disponible).
> **Fuente de verdad:** código real, migraciones Go/SQL hasta `000200`, `psql` sobre `krm_desk`, `go run . route:list` y `go list ./...`.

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
  - [C1 — Contexto (`c1-context.md`)](docs/architecture/c4/c1-context.md)
  - [C2 — Contenedores (`c2-container.md`)](docs/architecture/c4/c2-container.md)
  - [C3 — Componentes Backend Go (`c3-component.md`)](docs/architecture/c4/c3-component.md)
  - [C3 — Componentes Frontend React/Inertia (`c3-frontend.md`)](docs/architecture/c4/c3-frontend.md)
- **Flujos de secuencia (`docs/architecture/flows/`):**
  - [Webhook entrante (`inbound-webhook.md`)](docs/architecture/flows/inbound-webhook.md)
  - [Respuesta de agente (`agent-reply.md`)](docs/architecture/flows/agent-reply.md)
- **Frontend y comunicación:**
  - [Documento maestro (`frontend-and-comms.md`)](docs/architecture/frontend-and-comms.md)
  - [Mapa de frontend (`frontend/frontend-map.md`)](docs/architecture/frontend/frontend-map.md)
  - [Contratos Inertia y HTTP (`contracts/inertia-and-http.md`)](docs/architecture/contracts/inertia-and-http.md)
  - [Eventos en tiempo real Reverb (`contracts/realtime-events.md`)](docs/architecture/contracts/realtime-events.md)

---

## Matriz de estado actual

`[IN_PROGRESS]` marca un área todavía en transición; las filas sin marca están presentes en el código tal como se describen.

### Módulos y paquetes Go

| Módulo / Paquete | Notas |
| --- | --- |
| Auth y sesión (`handlers/auth`, `models/user.go`) | Login, logout; sesiones en Redis (`SESSION_DRIVER=redis`, `services/session_index.go`) |
| Redis (`redis:7-alpine`, `services/session_index.go`) | Sesiones, caché y cola por defecto (`SESSION_DRIVER=redis`, `CACHE_STORE=redis`, `QUEUE_CONNECTION=redis`) |
| Multi-tenant y RLS (`middleware`, `services/tenant_context.go`) | `WithUserTx`, `WithTenantTx`, `WithTenantOnlyTx` |
| Tenant switcher (`handlers/tenant_switch`) | Cambio de workspace activo |
| Inboxes (`handlers/inboxes`, `inbox/config.go`) | CRUD, toggle, rotate secret |
| Conversaciones y mensajes (`handlers/conversations`, `conversation/`) | Listado paginado, detalle, envío, cambio de estado, typing, `POST /conversations/{uuid}/assign`, `system_event` / `system_params` en notas de sistema, `open_count` en inboxes, `item_title` en trazas RAG |
| Localización SSR-safe (`config/locale.go`, `models/locale.go`, `handlers/locale`) | Base backend `APP_LOCALE` (default `es`), resolución 3 niveles (`user` → `tenant` → `app`), props compartidas Inertia `locale` / `supported_locales`, `POST /locale` |
| Adjuntos (`handlers/attachment`, `services/local_media_storage.go`, `services/attachment_validation.go`) | Almacenamiento local; `s3` permitido por CHECK en BD pero sin driver |
| Presencia (`handlers/presence`, `ws/presence.go`, `jobs/check_agent_offline.go`) | Heartbeat (preserva `away` en BD y Redis), `POST /presence/availability`, disconnect y job offline |
| Webhooks (`handlers/webhook`, `routes/webhooks.go`) | Verificación GET y recepción POST sin sesión/CSRF |
| Reverb / Broadcasting (`ws/authorization.go`, `ws/broadcast.go`, `ws/broadcaster.go`, `routes/channels.go`) | Puerto tipado `ws.Broadcaster` (`ReverbBroadcaster` / `RecordingBroadcaster`); canales privados `tenant.{tenant_uuid}.inboxes` y `tenant.{tenant_uuid}.conversation.{conversation_uuid}` |
| Canal Email (`inbox/email.go`) | Driver/configuración implementada |
| Canal WhatsApp Cloud API (`inbox/whatsapp.go`, `jobs/download_whatsapp_media.go`, `jobs/process_whatsapp_status.go`) | Webhook, descarga de media y estados de entrega |
| Canal Livechat `[IN_PROGRESS]` | Valor en `inboxes_channel_check` y `interaction_type`; sin driver en `inbox/` |
| Capa de agentes IA / LLM y Supervisor JEV (`llm/`, `services/`, `jobs/`) | `LLMDriver` (`openai_compatible` + `Embed`), coalescencia, JEV, `ai_providers`, `ai_models`, `ai_profiles`, `agent_ai_configs`, `ai_turn_logs` |
| Base de conocimiento Fase 1 y RAG híbrido (`pgvector`) | `knowledge_collections`, `knowledge_items`, `knowledge_chunks` (`vector` 1.0.0), `ai_profile_knowledge_collections`, RRF híbrido con `lexical_fallback` |
| Scheduler / `automation` (`commands/schedule.go`, `E6`) | Transición a `abandoned`, recuperación de salientes `processing` (`E6`), reconciliador post-COMMIT sobre `ai_turn_logs` (sin tabla `outbox_events`) |

### Tablas de base de datos (30)

| Grupo | Tablas |
| --- | --- |
| Dominio / Canales (13) | `tenants`, `tenant_users`, `users`, `agents`, `contacts`, `visitors`, `contact_notes`, `inboxes`, `conversations`, `messages`, `attachments`, `webhook_tenants`, `webhook_endpoints` |
| Motor IA (5) | `ai_providers`, `ai_models`, `ai_profiles`, `agent_ai_configs`, `ai_turn_logs` |
| Base de Conocimiento / RAG (4) | `knowledge_collections`, `knowledge_items`, `knowledge_chunks`, `ai_profile_knowledge_collections` |
| Infraestructura (8) | `migrations`, `sessions`, `cache`, `cache_locks`, `jobs`, `job_batches`, `job_batch_jobs`, `failed_jobs` |

> **Nota de runtime:** las 7 tablas de infraestructura (`sessions`, `cache`, `cache_locks`, `jobs`, `job_batches`, `job_batch_jobs`, `failed_jobs`) existen en PostgreSQL por el esquema base de Laravel for Go, pero el runtime por defecto en `.env.example` usa **Redis** (`SESSION_DRIVER=redis`, `CACHE_STORE=redis`, `QUEUE_CONNECTION=redis`).

### Vistas React / Inertia

| Vista | Ruta |
| --- | --- |
| `Welcome.tsx` | `GET /` |
| `Auth/Login.tsx` | `GET /login` |
| `Dashboard.tsx` | `GET /dashboard` |
| `Conversations/Index.tsx` | `GET /conversations`, `GET /conversations/{uuid}` |
| `Inboxes/Index.tsx` | `GET /inboxes` |
| `Error.tsx` | Fallback / errores HTTP |

> **Nota de transición:** `Conversations/Index.tsx` es hoy un **shell de orquestación** (`1,731` LOC) que conserva la UI y las cards heredadas mientras se completa la renovación visual. Los cimientos modulares ya existen: tokens semánticos de dos capas (`resources/css/app.css` + `resources/css/tokens.test.ts`), 16 primitivas `shadcn/ui` en `resources/js/components/ui/`, localización nativa tipada en `resources/js/i18n/`, y la capa reutilizable en `resources/js/hooks/` y `resources/js/lib/`. La renovación visual de `AppLayout`, `/conversations` y `/inboxes` permanece `[IN_PROGRESS]`.

### Métricas verificadas

| Métrica | Valor |
| --- | --- |
| Archivos de test Vitest | `17` |
| Tests Vitest | `164` |
| Archivos limpios en `npm run check` | `69` |
| Chunks `*.test*` en build cliente / SSR | `0` |
| `Conversations/Index.tsx` | `1,731` LOC (era `2,739`) |
| Primitivas `shadcn/ui` | `16` (7 previas + 9 nuevas) |
| Tokens operativos Layer-2 | `24` |
| Llaves de diccionario `i18n` (`es` = `en`) | `88` |
| Follow-ups abiertos | `0` |

---

## Cierres SDD y pendientes abiertos (`FOLLOW_UP.md`)

Ciclos registrados en `.sdd/logs/development-cycles/`:
- `BOOTSTRAP-2026-12-22-125333` — Bootstrap base de Laravel for Go + Inertia + Docker.
- `FEATURE-2026-12-22-204940` — Núcleo multi-tenant + RLS.
- `FEATURE-2026-12-23-123809` — Consolidación de tipos TS de tenant (`tenant.ts` / barrel `index.ts`), limpieza de `TenantSwitcher`, sincronización de tokens `:root` en `AppLayout`, verificación de `go.mod` y endurecimiento del `Makefile` (`infra-up --wait`, `seed`).
- `FEATURE-2026-12-23-182837` — `agents`, `inboxes`, `conversations`, `messages` y Reverb.
- `FEATURE-2026-12-24-121504` — Props de conversaciones acotadas por tenant en `handlers/conversations/index.go`, consumo en `Conversations/Index.tsx` y reubicación de tipos de eventos Reverb en sus módulos de dominio.
- `FEATURE-2026-12-24-191247` — Mensajería externa, `attachments`, `webhook_tenants` y `webhook_endpoints`.
- `FEATURE-2026-12-25-134150` — Integración WhatsApp Cloud API y limpieza post-cierre.
- `FEATURE-2026-12-30-120419` — Micro-ciclo PRE-2B-2B (`23/23` tareas): localización SSR-safe (`000200`), catálogo cerrado `system_event`, `item_title` en trazas RAG, `open_count` en inboxes, asignación manual (`POST /conversations/{uuid}/assign`) y disponibilidad explícita (`POST /presence/availability`).
- `FEATURE-2026-12-30-183340` — `17/17` tareas: capa operativa de tokens semánticos Layer-2 en `resources/css/app.css`, 9 primitivas `shadcn/ui` nuevas (total `16`), ampliación de contratos TS (`conversation`, `agent`, `tenant`, `index`), localización nativa tipada `es`/`en` con paridad estricta (`resources/js/i18n/`) y cliente de disponibilidad `POST /presence/availability` en `lib/presence.ts`.
- `FEATURE-2026-12-31-125215` — `7/7` tareas: promoción de props opcionales de dominio a `ConversationsPageProps`, utilidades puras y `conversationLiveReducer` (12 acciones) en `lib/conversation-utils.ts`, hooks `useConversationFilters` y `useConversationsRealtime` en `resources/js/hooks/`, extracción de `components/conversations/ConversationBadges.tsx` y conversión de `Conversations/Index.tsx` en shell de orquestación sin cambio de comportamiento observable (`2,739` → `1,731` LOC).

Estado de pendientes conocidos (`.sdd/inputs/FOLLOW_UP.md`):
- **0 ítems abiertos.** `E6` (recuperación de mensajes salientes atascados en `processing`) quedó resuelto en el ciclo `FEATURE-2026-12-29-200612` junto con el scheduler de `automation` y el reconciliador post-COMMIT de `ai_turn_logs`.
- **Resuelto en código actual:**
  - Override de `APP_ENV` en `make seed`: implementado en `Makefile` (`APP_ENV_SET` / `ORIG_APP_ENV`).
  - Tokens `:root`: definidos en `resources/css/app.css` con variables CSS Tailwind v4 (`oklch`).
  - Consolidación de tipos TS: separados en `resources/js/types/{agent,conversation,inbox,tenant,index}.ts`.

---

## Frontera Clean Room AGPLv3

KRM-Desk se desarrolla bajo aislamiento estricto de sala limpia (*clean room*). El código fuente en `web-platform/` (`handlers/`, `models/`, `services/`, `inbox/`, `jobs/`, `ws/`, `resources/js/`) no copia código ni esquemas protegidos por AGPLv3. Las carpetas `.reversa/`, `_reversa_sdd/` y `_reversa_docs/` (así como cualquier artefacto de referencia externa o ingeniería inversa) quedan estrictamente excluidas de escaneos, inventarios y dependencias de compilación. Ver [ADR-003](docs/adr/003-clean-room-agplv3.md).

---

## Hallazgos y discrepancias

1. **`agents_tenant_user_foreign` usa `ON DELETE CASCADE`, no `ON DELETE NO ACTION`:** la migración `2024_01_01_000070_create_agents_table.go` define `ON DELETE CASCADE` para la FK compuesta `(tenant_id, user_id) -> tenant_users(tenant_id, user_id)`. En contraste, `ON DELETE NO ACTION` sí está presente en `conversations.inbox_id`, `conversations.contact_id`, `messages.sender_agent_id` y `contact_notes.author_user_id`. **Efecto combinado actual:** borrar un registro en `tenant_users` sin mensajes elimina su fila en `agents` (`ON DELETE CASCADE`), mientras que si existen mensajes asociados el `ON DELETE NO ACTION` en `messages.sender_agent_id` frena el borrado. La baja de un `tenant_users` con mensajes asociados queda bloqueada por esa FK: no está definido si el borrado debe resolverse por desactivación lógica o por migración a `ON DELETE NO ACTION`.
2. **Canales en CHECK vs drivers implementados:** `inboxes_channel_check` admite `('email', 'livechat', 'whatsapp', 'meta', 'mercadolibre')`, pero en `inbox/` solo existen drivers para `email` y `whatsapp`.
3. **Discos de almacenamiento en `attachments`:** `attachments_storage_disk_check` admite `('local', 's3')`, pero solo `services/local_media_storage.go` está implementado.
4. **Ruta `/conversations/{uuid}/simulate-inbound`:** registrada condicionalmente solo cuando `APP_ENV` es `local` o `testing` (`routes/web.go`).
5. **Política de `FOLLOW_UP.md`:** el archivo vive en `.sdd/inputs/FOLLOW_UP.md` (no en la raíz de `web-platform/`). Los ítems registrados ahí (`APP_ENV` en `make seed`, tokens `:root`, consolidación de tipos TS y `E6`) están resueltos en el código actual.
6. **Flag literal `supports_vision` ausente:** no aparece en los archivos inspeccionados de `models/` ni `database/migrations/`; la validación vigente de adjuntos reside en `services/attachment_validation.go` e `inbox/channel_driver.go`.
