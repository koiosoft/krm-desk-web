---
description: Plan de arquitectura para Sprint 2A — Webhooks multi-tenant, WhatsApp Cloud API real, adjuntos/media privados y anclajes de Sprint 2B.
category: SDD
---

# Feature Plan: Sprint 2A — Webhooks, WhatsApp Real y Media

## 0. Summary
Implementar la recepción y envío real de mensajería externa en **KRM-Desk** sobre la base cerrada de Sprint 1 (`agents`, `inboxes`, `conversations`, `messages`, colas Redis y Reverb). El corte vertical entrega: (1) módulo `webhook` multi-tenant stateless con verificación HMAC y ruteo seguro sin `BYPASSRLS`, (2) driver real `whatsapp` (WhatsApp Cloud API / Meta) para texto, media en 2 pasos, estados de entrega y ventana de 24h, (3) módulo `attachment` / `media` con aislamiento RLS y almacenamiento privado `local`, y (4) los dos anclajes estructurales en `conversations` (`interaction_type` y `messaging_window_expires_at`) requeridos por Sprint 2B.

---

## 1. Scope
- **In scope:**
  - Migración *forward-only* para:
    - `conversations`: `interaction_type` (con backfill transaccional) y `messaging_window_expires_at`.
    - `messages`: índice parcial `(tenant_id, external_message_id) WHERE external_message_id IS NOT NULL`.
    - Nueva tabla `attachments` con RLS (`ENABLE` + `FORCE ROW LEVEL SECURITY` y 4 políticas explícitas).
    - Nuevas tablas índice `webhook_tenants` y `webhook_endpoints` sin RLS y sin secretos, mantenidas por triggers usando únicamente `NEW` (ningún trigger consulta tablas con RLS).
  - Rutas públicas *stateless* `GET/POST /webhooks/{channel}/{tenant_uuid}/{inbox_uuid}` (sin prefijo `/api`, sin sesión, sin CSRF, sin `auth`, sin `TenantContextTx`).
  - Driver real `whatsapp` en la fábrica `inbox.Driver(...)` con configuración cifrada vía `go.laravel.com/crypt`.
  - Jobs en Redis con `tenant_id` y `tenant_uuid` explícitos:
    - Extensión de `ProcessIncomingMessageJob` (permitir `body = ""` con adjunto, `interaction_type`, ventana 24h monotónica, creación atómica de fila `attachments` `'pending'` y despacho `AfterCommit` de `DownloadWhatsAppMediaJob`).
    - Nuevo `DownloadWhatsAppMediaJob` (flujo de 2 pasos con allowlist de hosts Meta/WhatsApp, validación en `CheckRedirect` contra SSRF, timeouts explícitos e `io.LimitReader`).
    - Nuevo `ProcessWhatsAppStatusJob` (manejo seguro de `wamid` no encontrado sin fallo fatal, progresión monotónica `sent < delivered < read` sin retroceder `wa_status`, y `failed` con `last_error` sanitizado).
    - Extensión de `SendOutgoingMessageJob` (validación de ventana 24h solo para `direction = 'outbound'` en WhatsApp — `internal_note` sigue permitido, soporte de 1 adjunto por mensaje en 2 pasos `POST /media` -> `POST /messages`).
  - Módulo `attachment` / `media` con interfaz `MediaStorage`, implementación `local` operativa (factory lee `MEDIA_DISK`, default `local`, error fail-fast si es `s3` u otro no soportado), validación MIME por magic bytes (incluyendo `application/ogg`), límite `MAX_ATTACHMENT_BYTES` y endpoint `GET /attachments/{uuid}`.
  - Extensión de `POST /conversations/{uuid}/messages` para aceptar JSON o `multipart/form-data` (1 archivo `attachment` opcional, `body` opcional si hay adjunto).
  - Corte vertical mínimo en frontend: tipos TS, campos dedicados `whatsapp` + URL webhook en `Inboxes/Index`, render de adjuntos + selector de 1 archivo + banner de ventana 24h expirada en `Conversations/Index`.
  - Tests 100% offline con `httptest.Server`, sin `FlushDB` sobre Redis DB 0.
- **Out of scope (with rationale):**
  - Driver/SDK `s3` (S3/Cloudflare R2): solo se deja la interfaz `MediaStorage` y el error explícito fail-fast en la fábrica si `MEDIA_DISK=s3` para no sumar dependencias en Sprint 2A.
  - Múltiples adjuntos por mensaje (Sprint 2A limita a 1 adjunto por mensaje saliente).
  - Sprint 2B: `LLMDriver`, `ai_providers`, `ai_models`, `ai_profiles`, `agent_ai_configs`, `ai_turn_logs`, DECISION MODEL (JEV), motor `automation` y refactor modular de `Conversations/Index.tsx`.
  - Sprint 3: Instagram DM, Facebook Messenger, `agent_social_posts` y MercadoLibre.
  - Sprint 4: `KRM-Desk/Widget`, RBAC (`role`/`authz`), UI White-Label y créditos.
  - Tests UI (`run_ui: false`; no instalar Playwright ni vitest/jsdom).
- **Assumptions and dependencies:**
  - `go.laravel.com/crypt` (`APP_KEY` + `APP_PREVIOUS_KEYS`) y `services.TenantContext.WithTenantOnlyTx(...)` / `services.AfterCommit(...)` ya operan desde Sprint 1.
  - El rol de runtime `krm_app` mantiene `rolbypassrls = false`.
  - La configuración de `bootstrap/app.go` permite montar un grupo raíz *stateless* (sin middleware `web` ni prefijo `/api`) para `/webhooks/...`. Si el router requiere un helper dedicado, se encapsula en `routes/webhooks.go`.

---

## 2. Data model

| Entity | Fields | Relationships | Migration |
|---|---|---|---|
| `conversations` *(extend)* | `interaction_type TEXT NOT NULL DEFAULT 'direct_message'` (`CHECK IN ('direct_message','post_comment','public_question','email','livechat')`), `messaging_window_expires_at TIMESTAMPTZ NULL` | Existing FKs to `tenants`, `inboxes`, `contacts`, `agents` | Forward-only migration; backfill `interaction_type` from `inboxes.channel` (`email`->`email`, `livechat`->`livechat`, resto->`direct_message`) envolviendo el `UPDATE` con `NO FORCE ROW LEVEL SECURITY` / `FORCE ROW LEVEL SECURITY` transaccional en ambas tablas. |
| `messages` *(index)* | Sin nuevas columnas. Mantener `delivery_status CHECK IN ('pending','processing','sent','failed')`. Permitir `body = ''` si tiene adjunto. | Existing FKs | Índice parcial `(tenant_id, external_message_id) WHERE external_message_id IS NOT NULL`. |
| `attachments` *(new, RLS)* | `id BIGINT` identity PK, `tenant_id BIGINT NOT NULL`, `uuid UUID NOT NULL UNIQUE`, `conversation_id BIGINT NOT NULL`, `message_id BIGINT NOT NULL`, `storage_disk TEXT NOT NULL DEFAULT 'local'` (`CHECK IN ('local','s3')`), `storage_path TEXT NOT NULL`, `original_filename TEXT NOT NULL`, `mime_type TEXT NOT NULL`, `size_bytes BIGINT NOT NULL` (`CHECK >= 0`), `external_media_id TEXT NULL`, `status TEXT NOT NULL DEFAULT 'ready'` (`CHECK IN ('pending','ready','failed')`), `last_error TEXT NULL`, `created_at/updated_at TIMESTAMPTZ` | FK `tenant_id -> tenants.id CASCADE`, FK `conversation_id -> conversations.id CASCADE`, FK `message_id -> messages.id CASCADE` | `ENABLE` + `FORCE ROW LEVEL SECURITY` con 4 políticas explícitas (`SELECT`, `INSERT`, `UPDATE`, `DELETE`) usando `tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::bigint`. Índices: `(tenant_id, message_id)`, `(tenant_id, conversation_id, created_at ASC)`, único parcial `(tenant_id, external_media_id) WHERE external_media_id IS NOT NULL`. |
| `webhook_tenants` *(new, sin RLS, sin secretos)* | `tenant_id BIGINT PRIMARY KEY`, `tenant_uuid UUID NOT NULL UNIQUE`, `is_active BOOLEAN NOT NULL` | FK `tenant_id -> tenants.id CASCADE` | Mantenida por trigger sobre `tenants` usando solo `NEW` (sin leer tablas con RLS). Backfill idempotente en migración (`NO FORCE ROW LEVEL SECURITY` transaccional). |
| `webhook_endpoints` *(new, sin RLS, sin secretos)* | `inbox_id BIGINT PRIMARY KEY`, `tenant_id BIGINT NOT NULL`, `inbox_uuid UUID NOT NULL UNIQUE`, `channel TEXT NOT NULL`, `is_active BOOLEAN NOT NULL`, `deleted_at TIMESTAMPTZ NULL` | FK `inbox_id -> inboxes.id CASCADE`, FK `tenant_id -> tenants.id CASCADE` | Mantenida por trigger sobre `inboxes` usando solo `NEW` (sin consultar `tenants` ni tablas con RLS). Backfill idempotente en migración (`NO FORCE ROW LEVEL SECURITY` transaccional). |

---

## 3. Contracts

### API / endpoints
- **`GET /webhooks/{channel}/{tenant_uuid}/{inbox_uuid}`** *(público, stateless, sin `/api`, sin sesión/CSRF)*
  - Valida ruta haciendo `JOIN` entre `webhook_endpoints` y `webhook_tenants` por `(tenant_uuid, inbox_uuid)` verificando `webhook_tenants.is_active = TRUE`, `webhook_endpoints.is_active = TRUE`, `webhook_endpoints.deleted_at IS NULL` y `channel` coincidente (`404` si falla).
  - Para `whatsapp`: lee configuración cifrada bajo `WithTenantOnlyTx`, valida `hub.mode == "subscribe"` y `hub.verify_token` en tiempo constante (`hmac.Equal`). Responde `200 text/plain` con `hub.challenge`, o `403` si falla.
- **`POST /webhooks/{channel}/{tenant_uuid}/{inbox_uuid}`** *(público, stateless, sin `/api`, sin sesión/CSRF)*
  - Limita el body a 2 MB y lee bytes crudos antes de parsear JSON.
  - Verifica `webhook_endpoints JOIN webhook_tenants` (`404` si no existe/inactivo/borrado/canal distinto).
  - Abre `WithTenantOnlyTx` para leer `encrypted_config` y `webhook_secret`.
  - Verifica `X-Hub-Signature-256` (`sha256=<hex>`) con `hmac.Equal` usando `app_secret` (o `webhook_secret` como fallback). Si falta o no coincide: `401`/`403` sin encolar jobs.
  - Encola `ProcessIncomingMessageJob` (para `messages[]`) y `ProcessWhatsAppStatusJob` (para `statuses[]`) y responde `200 OK` / `202 Accepted`.
  - Con firma válida pero eventos/tipos no soportados (`reaction`, `sticker`, `location`, payload vacío, etc.), responde `200 OK` ignorándolos sin error.
- **`POST /conversations/{uuid}/messages`** *(protegido: `auth` + `TenantContextTx`, requiere agente humano activo)*
  - Acepta `application/json` (solo texto) o `multipart/form-data` (`body` opcional si incluye 1 archivo `attachment`).
  - Transacción atómica: crea `messages` + escribe archivo en storage privado + crea `attachments` (`status = 'ready'`). En fallo de BD, elimina archivo en disco. En `AfterCommit`, encola `SendOutgoingMessageJob` (o difunde `internal_note`).
- **`GET /attachments/{uuid}`** *(protegido: `auth` + `TenantContextTx`)*
  - Consulta bajo RLS (`404` si pertenece a otro tenant o no existe).
  - Sirve stream con `X-Content-Type-Options: nosniff`, `Content-Disposition` seguro con filename sanitizado y `Cache-Control: private, no-store`.
- **`POST /inboxes` y `PUT /inboxes/{uuid}`** *(protegidos)*
  - Cuando `channel = 'whatsapp'`, valida `phone_number_id`, `access_token`, `verify_token` (en `PUT`, conserva secretos previos si llegan vacíos/omitidos).
  - Respuestas exponen solo `phone_number_id`, `waba_id`, `api_version`, `has_access_token`, `has_verify_token`, `has_app_secret`.

### Events / signatures
- `MediaStorage` interface (`Save`, `Open`, `Delete`) con fábrica `NewMediaStorage(cfg)` que lee `MEDIA_DISK` (default `local`) y falla de forma explícita si se configura `s3` u otro disco no soportado.
- `inbox.Driver("whatsapp")` devuelve el driver real de WhatsApp Cloud API con `http.Client`, base URL y allowlist de hosts de media inyectables para tests.
- Payloads de cola Redis incluyen siempre `tenant_id` y `tenant_uuid`.

### Errors
- Webhook inexistente/inactivo/borrado/canal distinto → `404`.
- Challenge `verify_token` inválido → `403`.
- Firma HMAC ausente o inválida → `401` / `403`.
- Usuario no-agente intentando enviar mensaje con adjunto → `403`.
- Adjunto de otro tenant → `404`.
- `MEDIA_DISK=s3` → error explícito fail-fast al inicializar `MediaStorage`.
- Ventana de 24h expirada en envío saliente WhatsApp → bloquea únicamente mensajes `direction = 'outbound'` (`delivery_status = 'failed'`, `last_error = 'WhatsApp 24-hour messaging window has expired'`); permite seguir creando `internal_note` tanto en backend como en el compositor de `Conversations/Index`.
- Nunca filtrar `id`, `agent_id`, `user_id`, `encrypted_config`, `access_token`, `app_secret` ni `webhook_secret` en respuestas HTTP, props de Inertia, broadcasts ni `last_error`.

---

## 4. Solution architecture

```mermaid
flowchart LR
  Meta["Meta / WhatsApp Cloud API"] -->|"GET/POST /webhooks/{channel}/{tenant_uuid}/{inbox_uuid}"| WH["Webhook Handler (stateless)"]
  WH -->|"JOIN sin secretos"| WE[("webhook_endpoints + webhook_tenants (sin RLS)")]
  WH -->|"WithTenantOnlyTx + HMAC"| Q["Redis Queue"]
  Q --> PIM["ProcessIncomingMessageJob"]
  Q --> PWS["ProcessWhatsAppStatusJob"]
  PIM -->|"AfterCommit"| DWM["DownloadWhatsAppMediaJob"]
  DWM -->|"2-step GET + allowlist"| Meta
  DWM --> MS["MediaStorage (local private)"]
  Agent["Agent UI (Inertia)"] -->|"POST /conversations/{uuid}/messages"| CM["StoreMessage Handler"]
  CM --> MS
  CM -->|"AfterCommit"| SOM["SendOutgoingMessageJob"]
  SOM -->|"2-step POST /media -> /messages"| Meta
  Agent -->|"GET /attachments/{uuid}"| AT["Attachment Handler (RLS)"]
  AT --> MS
```

- **Decisions:**
  - Separar `webhook_tenants` y `webhook_endpoints` evita que el trigger de `inboxes` consulte `tenants` (que tiene `FORCE ROW LEVEL SECURITY`) cuando corre `INSERT INTO inboxes` sin `app.current_user_id`. Ambos triggers usan únicamente `NEW`.
  - `routes/webhooks.go` (o grupo raíz stateless en `bootstrap/app.go`) garantiza `/webhooks/...` exacto sin prefijo `/api` y sin crear sesiones en Redis.
  - `MediaStorage` queda desacoplado para enchufar S3/R2 en un sprint posterior sin refactorizar handlers ni jobs. `LocalMediaStorage` valida que ninguna ruta relativa escape de `rootDir`; tests usan `t.TempDir()`; `storage/app/private/` debe estar en `.gitignore`.
  - Allowlist de hosts de media + validación en `CheckRedirect` + timeouts explícitos en `http.Client` + `io.LimitReader(MAX_ATTACHMENT_BYTES)` + `http.DetectContentType` (incluyendo `application/ogg`) cierran SSRF (incluyendo redirecciones), DoS y spoofing de MIME.
  - `GREATEST(...)` en `messaging_window_expires_at` y progresión monotónica en `wa_status` (`sent < delivered < read`) toleran webhooks retrasados o desordenados.
- **Code patterns to follow:**
  - Handlers lean en `handlers/<resource>/`, lógica reutilizable en `services/`, modelos sin dependencias HTTP/Inertia.
  - Claves JSON en `snake_case`; variables TS en `camelCase`.
  - Transacciones RLS siempre vía `services.TenantContext.WithTenantOnlyTx(...)` y efectos externos (queue/broadcast) vía `services.AfterCommit(...)`.
  - Sanitización de `last_error` reutilizando/extendiendo `sanitizeDeliveryError` de `jobs/send_outgoing_message.go`.

---

## 5. Code example

```go
// services/media_storage.go
package services

import (
	"context"
	"fmt"
	"io"
)

type MediaStorage interface {
	Save(ctx context.Context, path string, r io.Reader) error
	Open(ctx context.Context, path string) (io.ReadCloser, error)
	Delete(ctx context.Context, path string) error
}

func NewMediaStorage(disk string, rootDir string) (MediaStorage, error) {
	switch disk {
	case "", "local":
		return NewLocalMediaStorage(rootDir), nil
	case "s3":
		return nil, fmt.Errorf("media storage disk %q is not implemented yet", disk)
	default:
		return nil, fmt.Errorf("unsupported media storage disk %q", disk)
	}
}
```

---

## 6. Impact on existing specs

| Spec | Impact | Action |
|---|---|---|
| `.sdd/core/specs/DATABASE_RLS.md` | Añade tabla `attachments` (con RLS) y tablas índice `webhook_tenants` + `webhook_endpoints` (sin RLS, sin secretos) mantenidas por triggers usando solo `NEW`. | Documentar excepción controlada de `webhook_tenants`/`webhook_endpoints` y nueva tabla `attachments` en `DATABASE_RLS.md`. |
| `.sdd/core/specs/ENVIRONMENT.md` | Nuevas variables en `.env.example`: `MEDIA_DISK`, `MAX_ATTACHMENT_BYTES`, `WHATSAPP_API_VERSION` y allowlist de hosts media si aplica. | Actualizar `ENVIRONMENT.md` y `.env.example` al implementar. |
| `.sdd/core/specs/FRONTEND_UI.md` | Sin cambios de arquitectura UI (solo tipos y corte mínimo en `Inboxes/Index` y `Conversations/Index`). | Ninguna. |
| `.sdd/core/SPEC.md` | Sin cambios estructurales. | Ninguna. |

---

## 7. Acceptance criteria
- [ ] Feature tests bajo `SET LOCAL ROLE krm_app` (incluyendo `INSERT` sin `id` explícito para cubrir `USAGE` en la secuencia de `attachments`) confirman aislamiento RLS completo (`SELECT`, `INSERT`, `UPDATE`, `DELETE`) en `attachments` y `404` al acceder `GET /attachments/{uuid}` de otro tenant.
- [ ] Tests verifican `krm_app` con `rolbypassrls = false` y sincronización de `webhook_tenants` + `webhook_endpoints` vía triggers (usando solo `NEW`) al crear, desactivar o borrar lógicamente un inbox y al desactivar un tenant.
- [ ] `GET /webhooks/whatsapp/{tenant_uuid}/{inbox_uuid}` válido devuelve `200` + `hub.challenge`; `verify_token` inválido devuelve `403`.
- [ ] `POST /webhooks/whatsapp/{tenant_uuid}/{inbox_uuid}` con firma inválida/ausente devuelve `401`/`403` sin encolar jobs; tenant/inbox inactivo/borrado/canal distinto devuelve `404`; firma válida con eventos/tipos no soportados (`reaction`, `sticker`, `location`, payload vacío) devuelve `200 OK` ignorándolos sin error.
- [ ] `POST` válido normaliza texto + media (incluyendo `application/ogg`), fija `interaction_type = 'direct_message'`, reutiliza conversación `open`/`abandoned`, actualiza `messaging_window_expires_at` con `GREATEST`, es idempotente por `wamid`, descarga media en 2 pasos con validación de host/esquema en `CheckRedirect` + timeouts explícitos + límite de tamaño, y `ProcessWhatsAppStatusJob` maneja `wamid` no encontrado sin fallo fatal avanzando `wa_status` de forma monotónica.
- [ ] `SendOutgoingMessageJob` con `WhatsAppDriver` envía texto y media en 2 pasos contra `httptest.Server`, guarda `wamid`, bloquea envíos `direction = 'outbound'` con ventana de 24h expirada (permitiendo `internal_note` en backend y UI) y nunca filtra `access_token` en `last_error`.
- [ ] Validación de MIME por magic bytes (`application/ogg` aceptado, ejecutable/HTML disfrazado rechazado), tope `MAX_ATTACHMENT_BYTES`, anti path traversal (`LocalMediaStorage` impide escapar de `rootDir`, tests usan `t.TempDir()`), almacenamiento fuera de `public/` con `storage/app/private/` en `.gitignore`, limpieza en disco ante fallo de BD y `403` si un no-agente envía adjunto.
- [ ] `go build ./...`, `go vet ./...`, `make test`, `npm run types:check`, `npm run check`, `npm run build` y `npm run build:ssr` terminan con código `0`.

### Local Handoff (obligatorio en el resumen de cierre del developer)
- Listar todas las variables nuevas añadidas a `.env.example` (ej. `MEDIA_DISK`, `MAX_ATTACHMENT_BYTES`, `WHATSAPP_API_VERSION`, allowlist de hosts media si aplica) para copiar a `.env`.
- Indicar comandos exactos en local (`make migrate`, `queue:work`, `reverb:start`, servidor web).
- Proveer pasos breves de verificación manual con `curl` (calculando firma HMAC `X-Hub-Signature-256`) probando un webhook de WhatsApp entrante con texto/adjunto y un envío saliente en `KOIOSOFT`, confirmando aislamiento total respecto a `DEMO Tenant`.

---

## 8. Implementation notes
Secuencia sugerida para slicing de tareas:
1. Migración forward-only (`conversations`, índice `messages`, `attachments` + RLS, `webhook_endpoints` + triggers) y modelos Go (`Attachment`, `Conversation`).
2. `MediaStorage` (`local` + fábrica fail-fast) + validaciones MIME/magic bytes/path traversal + `GET /attachments/{uuid}`.
3. Driver `whatsapp` (config cifrada, `Send` texto y 2 pasos media, allowlist hosts, `http.Client`/base URL inyectables).
4. Rutas stateless `/webhooks/{channel}/{tenant_uuid}/{inbox_uuid}` + handler HMAC + jobs (`ProcessIncomingMessageJob`, `DownloadWhatsAppMediaJob`, `ProcessWhatsAppStatusJob`, `SendOutgoingMessageJob`).
5. Extensión de `POST /conversations/{uuid}/messages` (`multipart/form-data`) y `POST/PUT /inboxes` (campos `whatsapp`).
6. Frontend mínimo (`resources/js/types/`, `Inboxes/Index`, `Conversations/Index`).
7. Suite de tests RLS + webhooks + WhatsApp mock + media y actualización de `.env.example`.
