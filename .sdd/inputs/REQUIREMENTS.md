# REQUERIMIENTO SDD: SPRINT 2A — WEBHOOKS, WHATSAPP REAL Y MEDIA (KRM-DESK)

## 1. Objetivo
Habilitar la recepción y envío real de mensajería externa en **KRM-Desk** sobre la base cerrada de Sprint 1 (`agents`, `inboxes`, `conversations`, `messages`, colas Redis y Reverb), implementando:
1. El módulo **`webhook`** multi-tenant con verificación criptográfica de firma y ruteo seguro sin otorgar `BYPASSRLS` al rol runtime.
2. El driver real de **`whatsapp`** (WhatsApp Cloud API / Meta) reemplazando el stub en la fábrica de canales (texto, media en 2 pasos, estados de entrega y ventana de 24h).
3. El módulo **`attachment` / `media`** con aislamiento RLS y almacenamiento privado.
4. Dos anclajes estructurales en `conversations` (`interaction_type` y `messaging_window_expires_at`) para que el motor IA, DECISION MODEL (JEV) y `automation` de Sprint 2B encajen sin refactorizar tablas ni esconder dimensiones de negocio en `channel_metadata JSONB`.

---

## 2. Guardrails y Verificación Previa Obligatoria
- **Clean Room / AGPLv3:** Reimplementación 100% limpia y propietaria. Prohibido copiar código fuente de LibreDesk.
- **Framework Truth (`go.laravel.com v0.4.0`):** Consultar `.agents/skills/` (`writing-laravel-go-apps`, `database-and-models`, `validation-and-input`, `auth-and-authorization`, `queues-and-workflows`, `testing-laravel-go-apps`, `inertia-frontend`) antes de redactar `.sdd/plans/FEATURE.md`. Verificar en particular:
  1. Cómo registrar rutas públicas de webhook sin middleware de sesión ni CSRF (y con lectura del raw body para validar HMAC).
  2. Manejo de subida multipart (`multipart/form-data`), streaming de descarga de archivos y storage privado en `go.laravel.com v0.4.0`.
- **Contratos heredados de Sprint 1:**
  - Cifrado en reposo delegando en `go.laravel.com/crypt` (`APP_KEY` + `APP_PREVIOUS_KEYS`).
  - Jobs en Redis siempre con `tenant_id` y `tenant_uuid` explícitos en el payload, ejecutando BD dentro de `TenantContext.WithTenantOnlyTx(...)` y broadcasts/encolados siempre post-COMMIT (`AfterCommit`).
  - Nunca exponer `id` (`BIGINT`), `agent_id`, `user_id`, `encrypted_config`, `access_token`, `app_secret` ni `webhook_secret` en respuestas HTTP, props de Inertia, broadcasts de Reverb ni `messages.last_error`.
  - RLS real en toda tabla de dominio nueva (`ENABLE ROW LEVEL SECURITY` + `FORCE ROW LEVEL SECURITY` + 4 políticas explícitas usando `NULLIF(current_setting('app.current_tenant_id', true), '')::bigint`).
- **Aislamiento de tests:** Prohibido ejecutar `FlushDB` sobre Redis DB 0. Todo cliente HTTP hacia Meta/WhatsApp debe ser inyectable/mockeable (`httptest.Server`) para que `make test` corra 100% offline.
- **Testing UI:** `run_ui: false` (no instalar Playwright ni vitest/jsdom en este sprint).

---

## 3. Modelo de Datos y Políticas RLS (PostgreSQL)

### 3.1. Extensión ligera de `conversations` (Anclajes para Sprint 2B y Sprint 3)
Agregar mediante migración *forward-only*:
- `interaction_type` (`TEXT` NOT NULL DEFAULT `'direct_message'`, `CHECK (interaction_type IN ('direct_message', 'post_comment', 'public_question', 'email', 'livechat'))`) — dimensión dura de negocio.
  - **Backfill en la migración:** actualizar filas existentes según `inboxes.channel` (`'email'` → `'email'`, `'livechat'` → `'livechat'`, resto → `'direct_message'`). Dado que `conversations` e `inboxes` tienen `FORCE ROW LEVEL SECURITY`, envolver el `UPDATE` del backfill desactivando temporalmente `FORCE ROW LEVEL SECURITY` en ambas tablas y restaurándolo dentro de la misma transacción.
- `messaging_window_expires_at` (`TIMESTAMPTZ` NULL) — fecha/hora de expiración de la ventana de respuesta libre (ej. 24h desde el último mensaje entrante de WhatsApp), usada por el driver de envío, el compositor en UI y futuras reglas de `automation`.

### 3.2. Índice adicional en `messages`
- Agregar índice parcial `(tenant_id, external_message_id) WHERE external_message_id IS NOT NULL` para que los webhooks de estado (`statuses[]`, que solo traen `wamid` sin `conversation_id`) resuelvan el mensaje sin *full scan*.
- Mantener el `CHECK` actual de `messages.delivery_status IN ('pending', 'processing', 'sent', 'failed')` sin alterarlo; permitir `messages.body = ''` cuando el mensaje tenga al menos un adjunto.

### 3.3. Nueva tabla `attachments` (con RLS)
- Columnas:
  - `id` (`BIGINT` identity PK)
  - `tenant_id` (`BIGINT` NOT NULL, FK → `tenants.id` ON DELETE CASCADE)
  - `uuid` (`UUID` NOT NULL UNIQUE) — único identificador expuesto externamente
  - `conversation_id` (`BIGINT` NOT NULL, FK → `conversations.id` ON DELETE CASCADE)
  - `message_id` (`BIGINT` NOT NULL, FK → `messages.id` ON DELETE CASCADE) — siempre enlazado atómicamente al mensaje (sin archivos huérfanos en este sprint)
  - `storage_disk` (`TEXT` NOT NULL DEFAULT `'local'`, `CHECK (storage_disk IN ('local', 's3'))`)
  - `storage_path` (`TEXT` NOT NULL) — ruta relativa segura dentro del almacenamiento privado (`tenants/{tenant_uuid}/...`)
  - `original_filename` (`TEXT` NOT NULL)
  - `mime_type` (`TEXT` NOT NULL)
  - `size_bytes` (`BIGINT` NOT NULL, `CHECK (size_bytes >= 0)`)
  - `external_media_id` (`TEXT` NULL) — ID de media del proveedor externo (ej. WhatsApp Media ID)
  - `status` (`TEXT` NOT NULL DEFAULT `'ready'`, `CHECK (status IN ('pending', 'ready', 'failed'))`)
  - `last_error` (`TEXT` NULL)
  - `created_at`, `updated_at` (`TIMESTAMPTZ`)
- Índices:
  - `(tenant_id, message_id)`
  - `(tenant_id, conversation_id, created_at ASC)`
  - Índice único parcial `(tenant_id, external_media_id) WHERE external_media_id IS NOT NULL` (evita descargas duplicadas de un mismo media entrante).
- **RLS:** `ENABLE ROW LEVEL SECURITY` + `FORCE ROW LEVEL SECURITY` con las 4 políticas explícitas (`FOR SELECT`, `FOR INSERT WITH CHECK`, `FOR UPDATE USING + WITH CHECK`, `FOR DELETE USING`) usando `tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::bigint`.

### 3.4. Tabla índice de ruteo `webhook_endpoints` (Sin RLS, sin secretos)
- Como los webhooks externos llegan sin sesión de usuario (`app.current_user_id` y `app.current_tenant_id` vacíos) y `tenants` e `inboxes` tienen `FORCE ROW LEVEL SECURITY`, **prohibido** otorgar `BYPASSRLS` a `krm_app` o conectar con `krm_migrator` en runtime.
- Crear una tabla de índice ligero `webhook_endpoints` **sin RLS** y **sin ningún secreto ni configuración**:
  - `inbox_id` (`BIGINT` PRIMARY KEY, FK → `inboxes.id` ON DELETE CASCADE)
  - `tenant_id` (`BIGINT` NOT NULL, FK → `tenants.id` ON DELETE CASCADE)
  - `tenant_uuid` (`UUID` NOT NULL)
  - `inbox_uuid` (`UUID` NOT NULL)
  - `channel` (`TEXT` NOT NULL)
  - `tenant_is_active` (`BOOLEAN` NOT NULL DEFAULT TRUE)
  - `inbox_is_active` (`BOOLEAN` NOT NULL DEFAULT TRUE)
  - `deleted_at` (`TIMESTAMPTZ` NULL)
  - Índice `UNIQUE (tenant_uuid, inbox_uuid)`.
- Mantener `webhook_endpoints` sincronizada automáticamente mediante triggers PostgreSQL sobre `inboxes` (insert/update/soft-delete) y `tenants` (cambio de `is_active`), incluyendo backfill idempotente en la migración (con `NO FORCE ROW LEVEL SECURITY` transaccional sobre `tenants` e `inboxes` para poblar filas existentes).
- **Flujo en runtime:** el handler de webhook consulta `webhook_endpoints` por `(tenant_uuid, inbox_uuid)` verificando `tenant_is_active = TRUE`, `inbox_is_active = TRUE`, `deleted_at IS NULL` y `channel` coincidente para obtener `tenant_id` e `inbox_id`. Inmediatamente después abre `TenantContext.WithTenantOnlyTx(ctx, tenantID, ...)` y lee `inboxes.encrypted_config` y `inboxes.webhook_secret` bajo RLS estándar.

---

## 4. Backend: Módulos del Sprint 2A

### 4.1. Módulo `webhook`
- **Rutas públicas (sin `auth`, sin `TenantContextTx`, sin CSRF):**
  - `GET /webhooks/{channel}/{tenant_uuid}/{inbox_uuid}` — verificación de challenge del proveedor (para `whatsapp`: valida `hub.mode == "subscribe"` y `hub.verify_token` en tiempo constante contra la configuración cifrada del inbox leída bajo `WithTenantOnlyTx`, y responde `200 text/plain` con `hub.challenge`; `403` si falla).
  - `POST /webhooks/{channel}/{tenant_uuid}/{inbox_uuid}` — recepción de eventos entrantes.
- **Reglas de seguridad obligatorias:**
  - Limitar tamaño máximo del body entrante (ej. 2 MB) y leer el payload crudo antes de parsear JSON.
  - Verificar vía `webhook_endpoints` que el tenant y el inbox existan, estén activos, no borrados y que `channel` de la URL coincida exactamente con el del inbox (`404` si no).
  - Verificar firma criptográfica en tiempo constante (`hmac.Equal`) usando el secreto descifrado vía `go.laravel.com/crypt`:
    - Para `whatsapp`: header `X-Hub-Signature-256` (`sha256=<hex>`) validado con `app_secret` (o `webhook_secret` si `app_secret` está vacío). Rechazar con `401 Unauthorized` / `403 Forbidden` si falta o no coincide, antes de encolar nada.
  - Responder rápido (`200 OK` / `202 Accepted`) delegando el procesamiento a colas Redis.
  - Si un webhook entrega `external_message_id` ya procesado, mantener idempotencia silenciosa sin duplicar mensajes ni fallar con `500`.

### 4.2. Driver Real `whatsapp` (WhatsApp Cloud API / Meta)
- Reemplazar el stub `whatsapp` en la fábrica `ChannelDriver` del módulo `inbox`.
- **Configuración cifrada (`encrypted_config` para `channel = 'whatsapp'`):**
  - Campos tipados: `phone_number_id` (requerido), `access_token` (requerido), `verify_token` (requerido), `app_secret` (opcional; fallback a `webhook_secret` del inbox), `waba_id` (opcional), `api_version` (default configurable vía env, ej. `v21.0`).
  - Validar en `POST /inboxes` / `PUT /inboxes/{uuid}` cuando `channel = 'whatsapp'` (en `PUT`, conservar `access_token`, `verify_token` y `app_secret` previos si llegan vacíos/omitidos).
  - Exponer en respuestas solo indicadores no sensibles (`phone_number_id`, `waba_id`, `api_version`, `has_access_token`, `has_verify_token`, `has_app_secret`), nunca los secretos.
- **Ingesta entrante (`POST /webhooks/whatsapp/{tenant_uuid}/{inbox_uuid}`):**
  - Soportar payloads estándar de WhatsApp Cloud API (`entry[].changes[].value`):
    - **Mensajes entrantes (`messages[]`):** normalizar `text` y adjuntos básicos (`image`, `document`, `audio`, `video` con caption opcional). Encolar `ProcessIncomingMessageJob` con:
      - `tenant_id`, `tenant_uuid`, `inbox_id`, `interaction_type = 'direct_message'`
      - `external_thread_id` = número normalizado del remitente (`from`), `external_message_id` = `wamid`
      - `channel_metadata` solo con extras de proveedor (`wa_wamid`, `wa_message_type`, `wa_profile_name`)
      - **Regla de hilo:** reutilizar la conversación activa (`status IN ('open', 'abandoned')`) que coincida por `(tenant_id, inbox_id, external_thread_id)` (reabriendo `abandoned -> open`); crear una conversación nueva solo si no existe ninguna o si la anterior está `'resolved'`.
      - **Ventana de 24h monotónica:** actualizar `conversations.messaging_window_expires_at = GREATEST(COALESCE(messaging_window_expires_at, '-infinity'), received_at + INTERVAL '24 hours')` para que webhooks retrasados nunca acorten una ventana más reciente.
      - Emisión post-COMMIT del evento `MessageReceived` y broadcast Reverb.
      - **Adjuntos entrantes (2 pasos):** si el mensaje trae media (`external_media_id`) y no fue descartado por duplicidad de `wamid`, crear la fila `attachments` en estado `'pending'` vinculada a ese `message_id` dentro de `ProcessIncomingMessageJob` y encolar `DownloadWhatsAppMediaJob` en `AfterCommit` (payload: `tenant_id`, `tenant_uuid`, `attachment_id`, `inbox_id`, `external_media_id`). El job realiza:
        1. `GET /{api_version}/{media_id}` con Bearer `access_token` → obtiene `url` temporal.
        2. Valida que `url` sea `https://` y pertenezca a la lista blanca de hosts permitidos de Meta/WhatsApp (configurable/inyectable en tests para prevención de SSRF), descarga el binario con Bearer `access_token` acotado con `io.LimitReader` a `MAX_ATTACHMENT_BYTES`, verifica MIME real por magic bytes, guarda en storage privado y marca `status = 'ready'` (o `'failed'` con `last_error` sanitizado), emitiendo broadcast Reverb post-COMMIT.
    - **Estados de entrega (`statuses[]`):** procesar `sent`, `delivered`, `read` y `failed` en cola (`ProcessWhatsAppStatusJob`), localizando el mensaje por `(tenant_id, external_message_id)`:
      - `sent`, `delivered` y `read` mantienen `messages.delivery_status = 'sent'`; solo `failed` transiciona `delivery_status = 'failed'` guardando `last_error` sanitizado.
      - Guardar la progresión granular en `channel_metadata.wa_status` de forma monotónica (`sent < delivered < read`, sin retroceder ante webhooks desordenados) y emitir broadcast Reverb post-COMMIT al hilo.
- **Despacho saliente (`SendOutgoingMessageJob` → `WhatsAppDriver.Send`):**
  - Verificar `conversations.messaging_window_expires_at`: si es `NULL` o está vencida (`<= now`), fallar de forma controlada (`delivery_status = 'failed'`, `last_error = 'WhatsApp 24-hour messaging window has expired'`) sin enviar llamada inválida a Meta.
  - **Texto puro:** `POST https://graph.facebook.com/{api_version}/{phone_number_id}/messages` con Bearer `access_token`.
  - **Mensaje con adjunto (flujo de 2 pasos, 1 adjunto por mensaje en Sprint 2A):**
    1. Subir el archivo desde el disco privado a `POST https://graph.facebook.com/{api_version}/{phone_number_id}/media` (`multipart/form-data`) obteniendo `media_id` de Meta.
    2. Enviar `POST https://graph.facebook.com/{api_version}/{phone_number_id}/messages` referenciando `{ "id": "<media_id>" }`. Para `image`/`video`/`document`, enviar `messages.body` como `caption` si no está vacío; para `audio` (donde Meta no admite `caption`), omitir `caption` en la llamada de media.
  - Guardar el `wamid` devuelto por Meta en `messages.external_message_id`, emitir evento `MessageSent` (o marcar `failed` con `last_error` sanitizado sin filtrar `access_token`) y difundir por Reverb post-COMMIT.
  - Inyectar base URL / `http.Client` (y lista de hosts permitidos de media) para testear todo el flujo con `httptest.Server` sin salida a internet.

### 4.3. Módulo `attachment` / `media`
- **Almacenamiento privado abstraído (`MediaStorage`):**
  - Implementación `local` por defecto guardando bajo `storage/app/private/tenants/{tenant_uuid}/{yyyy}/{mm}/{uuid}{ext}` (nunca en `public/`). Interfaz limpia preparada para disco `s3` (S3/Cloudflare R2) por env vars.
- **Validaciones de seguridad:**
  - Lista blanca de MIME types: imágenes (`image/jpeg`, `image/png`, `image/webp`), documentos (`application/pdf`), audio (`audio/ogg`, `application/ogg`, `audio/mpeg`, `audio/mp4`, `audio/aac`, `audio/amr` — incluyendo explícitamente `application/ogg` porque `http.DetectContentType` en Go clasifica así las notas de voz Ogg/Opus de WhatsApp), video (`video/mp4`).
  - Tope de tamaño configurable (`MAX_ATTACHMENT_BYTES`, default 16 MB).
  - Validar MIME real inspeccionando magic bytes (`http.DetectContentType` / encabezado), sin confiar solo en la extensión o `Content-Type` del cliente.
  - Sanitizar `original_filename` contra path traversal.
- **Endpoints protegidos (`auth` + `TenantContextTx`):**
  - **`POST /conversations/{uuid}/messages`:** acepta tanto JSON (solo texto) como `multipart/form-data` (texto opcional + hasta 1 archivo `attachment` en Sprint 2A). Requiere agente humano activo (`403 Forbidden` si no). En una única transacción crea el mensaje (`body` puede ser `""` si hay adjunto), persiste el archivo en storage privado y la fila `attachments` (`status = 'ready'`), y en `AfterCommit` encola `SendOutgoingMessageJob` (o difunde `internal_note` si aplica). Si falla la transacción en BD, limpia el archivo escrito en disco.
  - **`GET /attachments/{uuid}`:** sirve el archivo solo si pertenece al tenant activo (validado bajo RLS, `404` si no), con headers seguros (`X-Content-Type-Options: nosniff`, `Content-Disposition` seguro con filename sanitizado, `Cache-Control: private, no-store`).

---

## 5. Frontend Mínimo (Corte Vertical Sprint 2A)
*(Cambios quirúrgicos sobre las vistas actuales; el refactor modular de `Conversations/Index.tsx` y los controles de IA/DECISION MODEL (JEV) se harán en Sprint 2B).*
- **Tipos TS (`resources/js/types/`):**
  - Añadir `AttachmentSummary` (`uuid`, `original_filename`, `mime_type`, `size_bytes`, `status`, `download_url`), `InteractionType`, y los campos `interaction_type`, `messaging_window_expires_at` en `Conversation` y `attachments` en `Message` (re-exportados desde `resources/js/types/index.ts`).
- **`Inboxes/Index`:**
  - Cuando el canal seleccionado es `'whatsapp'`, mostrar campos dedicados (`phone_number_id`, `access_token`, `verify_token`, `app_secret`, `waba_id`, `api_version`) sin repoblar secretos en edición y mostrando indicadores `Configurado`.
  - Mostrar la URL de webhook lista para copiar (`/webhooks/whatsapp/{tenant_uuid}/{inbox_uuid}`).
- **`Conversations/Index`:**
  - Renderizar adjuntos (`attachments`) dentro de cada burbuja de mensaje (vista previa segura para imágenes `ready`, reproductor/enlace de descarga `/attachments/{uuid}` para audio/video/documentos, e indicador de estado `pending`/`failed`).
  - Permitir seleccionar hasta 1 archivo en el compositor y enviarlo vía `multipart/form-data` a `POST /conversations/{uuid}/messages` (habilitando el envío con `body` vacío si hay archivo adjunto).
  - Mostrar un banner/aviso discreto sobre el compositor cuando `inbox.channel === 'whatsapp'` y `messaging_window_expires_at` sea nula o esté expirada (deshabilitando el envío saliente libre mientras la ventana esté cerrada).

---

## 6. Criterios de Aceptación (Definition of Done)

### Gate Automático (verificado por suite y reviewers)
1. **RLS y seguridad en `attachments` y `webhook_endpoints` (`make test`):**
   - Feature tests bajo `SET LOCAL ROLE krm_app` (incluyendo `INSERT` sin `id` explícito para validar `USAGE` en secuencias) prueban aislamiento completo (`SELECT`, `INSERT`, `UPDATE`, `DELETE`) entre Tenant #1 y Tenant #2 en `attachments`, y que `GET /attachments/{uuid}` de otro tenant devuelve `404`.
   - Tests verifican que `krm_app` mantiene `rolbypassrls = false` y que los triggers mantienen `webhook_endpoints` sincronizada al crear, desactivar o borrar lógicamente un inbox y al desactivar un tenant.
2. **Webhooks y WhatsApp Cloud API (100% mockeado con `httptest.Server`):**
   - `GET` challenge válido devuelve `200` + `hub.challenge`; `verify_token` inválido devuelve `403`.
   - `POST` con `X-Hub-Signature-256` inválida o ausente devuelve `401`/`403` sin encolar jobs; tenant o inbox inactivo/borrado o canal distinto devuelve `404`.
   - `POST` válido normaliza texto + media (incluyendo nota de voz `application/ogg`), establece `interaction_type = 'direct_message'`, reutiliza conversación `open`/`abandoned` o crea nueva si la previa está `resolved`, actualiza `messaging_window_expires_at` de forma monotónica (`GREATEST`), es idempotente ante `wamid` repetido, descarga media en 2 pasos con validación de host/tamaño y procesa `statuses` sin retroceder `wa_status`.
   - `SendOutgoingMessageJob` con `WhatsAppDriver` envía texto y media en 2 pasos (`POST /media` → `POST /messages`) contra el mock, guarda `wamid`, bloquea envíos con ventana de 24h expirada y nunca filtra `access_token` en `last_error`.
3. **Media / Attachments:**
   - Tests verifican validación de MIME por magic bytes (incluyendo `application/ogg` aceptado y ejecutable/HTML disfrazado rechazado), rechazo por `MAX_ATTACHMENT_BYTES`, protección contra path traversal, almacenamiento fuera de `public/`, limpieza en disco ante fallo de transacción y `403 Forbidden` si un miembro no-agente intenta enviar mensaje con adjunto.
4. **Calidad en verde:** `go build ./...`, `go vet ./...`, `make test` (0 fallos, sin `FlushDB` sobre DB 0), `npm run types:check`, `npm run check`, `npm run build` y `npm run build:ssr` salen con código `0`.

### Handoff Local (obligatorio en el resumen de cierre del agente)
- Listar todas las variables nuevas añadidas a `.env.example` (ej. `MEDIA_DISK`, `MAX_ATTACHMENT_BYTES`, `WHATSAPP_API_VERSION`, hosts permitidos de media si aplica) que deban copiarse a `.env`.
- Indicar comandos exactos en local (`make migrate`, `queue:work`, `reverb:start`, servidor web).
- Proveer pasos breves de verificación manual con `curl` (calculando firma HMAC `X-Hub-Signature-256`) probando un webhook de WhatsApp entrante con texto/adjunto y un envío saliente en `KOIOSOFT` confirmando aislamiento total respecto a `DEMO Tenant`.

---

## 7. Fuera de Alcance (NO implementar en Sprint 2A)
- **Sprint 2B (dic 28 – ene 2/3):** Fábrica agnóstica de proveedores LLM (`LLMDriver`, arrancando con protocolo estándar `openai_compatible` para OpenRouter u otros proveedores), tablas `ai_providers`, `ai_models`, `ai_profiles` (con `primary_model_id` y `decision_model_id` / *System 1* independientes), `agent_ai_configs`, `ai_turn_logs`, Pipeline `PreProcess` → Core → `PostProcess`, Supervisor DECISION MODEL (JEV) (Pre-Turno + Auditor Post-Borrador), Reglas Plataforma vs. Negocio, motor `automation` core y refactor modular de `Conversations/Index.tsx`.
- **Sprint 3 (ene 1–14):** Instagram DM / Facebook Messenger (Meta Graph API), tabla `agent_social_posts` con exclusividad por post, y MercadoLibre (pre-venta + post-venta `pack_id` + worker OAuth 6h).
- **Sprint 4 (ene 15–31):** `KRM-Desk/Widget` propio (construido limpio en React/TS + Shadow DOM, sin `libre-adapter`), RBAC (`role`/`authz`), UI White-Label / DECISION MODEL (JEV) / `automation`, créditos 1x/5x y reporte de pagos.