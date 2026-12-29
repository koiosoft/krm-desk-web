# REQUERIMIENTO SDD: SPRINT 2B-2A — AUTOMATION CORE, RECUPERACIÓN E6, RECONCILIADOR POST-COMMIT Y CONTRATOS BACKEND PARA BANDEJA OPERATIVA (KRM-DESK)

## 1. Objetivo y Línea Base Real (Post Ciclo B — 29 Dic 2026)
Completar el núcleo operativo y de resiliencia backend previo al *dogfooding* real de **KOIOSOFT (Tenant #1)** en WhatsApp y cerrar al 100% los contratos HTTP/Inertia/Reverb que consumirá el refactor modular de `Conversations/Index.tsx` (**Sprint 2B-2B / `PR-7`**):

- **Línea base verificada (`FEATURE-2026-12-29-125752`):**
  - Última migración: `2024_01_01_000180_add_ai_models_timeout_ms_check.go` (**19/19 tablas tenant-scoped** con `ENABLE + FORCE ROW LEVEL SECURITY`, 0 FKs simples indebidas, 0 funciones `SECURITY DEFINER`, `krm_app` con privilegios mínimos).
  - Puerto `ws.Broadcaster` (`ReverbBroadcaster` + `RecordingBroadcaster` con inyección lock-free `atomic.Pointer`), capacidades de canal centralizadas en `models/inbox.go`, y todos los gates en `exit 0` (`make test`, `go test -count=1 ./...`, `npm run types:check`, `npm run check` con `0 errors / 0 warnings`, `npm run build`, `npm run build:ssr`, `npx vitest run`).

### Alcance exacto de Sprint 2B-2A (Backend + Contratos Aditivos + `run_ui: true`)
1. **Migración `000190` — `conversations.unread_count` e índices operativos:** Columna `unread_count` con regla de silencio inteligente cuando Sofía resuelve, sin nuevas tablas (mantiene 19/19 tablas con `FORCE RLS`).
2. **Motor Core `automation` + Scheduler periódico (determinístico con `go.laravel.com/date`):**
   - Cierre automático por inactividad (`status = 'abandoned'`).
   - Rebote automático **Human-to-Bot** al reabrir conversaciones `abandoned` o `resolved` con un nuevo mensaje entrante (nueva ventana 24h).
3. **Resiliencia operativa:**
   - **Cierre de `E6` (`.sdd/inputs/FOLLOW_UP.md`):** Recuperación periódica de mensajes salientes atascados en `delivery_status = 'processing'`.
   - **Reconciliador periódico post-COMMIT para `DispatchAITurn`:** Recuperación idempotente sin tabla `outbox_events`, usando `ai_turn_logs` como testigo append-only por tenant (`WithTenantOnlyTx`, ventana acotada ~15 min).
4. **Contratos Backend/Inertia/Reverb para la nueva interfaz (`2B-2B`):**
   - Control Humano ↔ IA en 1 clic (`POST /conversations/{uuid}/take-control`, `POST /conversations/{uuid}/return-to-ai`) y lectura explícita (`POST /conversations/{uuid}/read`), más traspaso automático a humano al responder un operador en `StoreMessage`.
   - Filtros combinados, `tab_counts` y `filtered_total` en `GET /conversations` (aditivos y 100% retrocompatibles con la UI actual).
   - Proyección sanitizada de trazas JEV/RAG (`ai_turn_logs`) en `GET /conversations/{uuid}`.
5. **Micro-limpieza de arrastre de Ciclo B:** Aserción de copia profunda sobre payload anidado (`updated_fields`) en `ws/recording_broadcaster_test.go` y verificación de 0 llamadas directas a `ws.Publish*` fuera de `ws/` (incluyendo `handlers/inboxes/`).
6. **Validación UI obligatoria (`run_ui: true`, cero Playwright):** Pruebas exclusivamente en `npx vitest run` (`jsdom`) confirmando retrocompatibilidad de `Conversations/Index.tsx` e `Inboxes/Index.tsx` con los props aditivos, 0 cambios de producción en `resources/js/**` y `npm run check` en `exit 0` (`0 errors`, `0 warnings`).

---

## 2. Guardrails e Invariantes de Arquitectura (`.sdd/core/`)

- **Clean Room / AGPLv3:** Código 100% propio. Quedan excluidos `.reversa/`, `_reversa_sdd/` y `_reversa_docs/`.
- **Framework Truth (`go.laravel.com v0.4.0`):** Consultar `.agents/skills/` (`queues-and-workflows`, `database-and-models`, `writing-laravel-go-apps`, `testing-laravel-go-apps`, `inertia-frontend`) antes de planificar —en particular la API exacta de tareas programadas (`schedule`) y despachos en `go.laravel.com v0.4.0`. Usar exclusivamente `model.Builder[T]` / `model.Query[T]()` y `*db.Query` (`db.Table(...)`) en `WhereIn`/`WhereExists`.
- **PostgreSQL 18 + RLS + Multi-Tenant en tareas periódicas:**
  - Ninguna tarea periódica (`automation`, `E6`, reconciliador) puede ejecutar consultas de negocio cross-tenant ni desactivar `FORCE RLS`.
  - Para enumerar tenants activos en el scheduler/jobs periódicos, leer `(tenant_id, tenant_uuid)` desde la tabla índice pre-RLS **`webhook_tenants WHERE is_active = true`** (que no contiene secretos y ya se sincroniza por trigger sobre `tenants`), y ejecutar el procesamiento de **cada tenant aisladamente dentro de `services.WithTenantOnlyTx(ctx, tenantID, ...)`**.
  - **19/19 tablas tenant-scoped** mantienen `ENABLE + FORCE ROW LEVEL SECURITY`, **0 FKs simples indebidas**, **0 funciones `SECURITY DEFINER`**, `krm_app` con privilegios mínimos.
- **Reloj determinístico y concurrencia:**
  - Usar **`go.laravel.com/date` (`date.Now(ctx)`)** para todos los umbrales de inactividad (`abandoned`), timeout `processing` (`E6`), ventana de reconciliación y timestamps actualizados, de modo que todo sea testeable de forma determinística con `client.TravelTo(t)`.
  - Usar `FOR UPDATE SKIP LOCKED` al reclamar filas en `E6` o jobs periódicos para evitar duplicación con múltiples workers; probar concurrencia real sobre BD desechable migrada (patrón `pool_concurrency_test.go`, no `RefreshDatabase`).
- **Disciplina Post-COMMIT y `ws.Broadcaster`:**
  - Todos los eventos de tiempo real nuevos DEBEN emitirse a través de **`ws.Broadcaster`** (inyectable para tests con `ws.RecordingBroadcaster`) y **strictly post-COMMIT**.
  - Todo despacho crítico a Redis (`SendOutgoingMessageJob`, `ProcessAITurnJob`) DEBE ocurrir **después** de cerrar la transacción, propagando errores explícitamente (nunca silenciado dentro de `db.AfterCommit`).
- **Seguridad y redacción:**
  - Nunca exponer `id` (`BIGINT`), `agent_id`, `user_id`, `default_ai_agent_id`, `encrypted_config`, `encrypted_api_key`, `webhook_secret`, vectores crudos ni rutas privadas de disco en respuestas HTTP, props Inertia, broadcasts Reverb o `last_error`.
- **Frontend / Testing (`run_ui: true`, cero Playwright):**
  - Mantener `run_ui: true` en `.sdd/plans/FEATURE.md`; correr pruebas UI exclusivamente en **`npx vitest run` (`jsdom`)**. Prohibido Playwright, Cypress o Puppeteer.
  - **0 cambios en archivos de producción bajo `resources/js/**`** (los cambios visuales de `Conversations/Index.tsx` corresponden a Sprint 2B-2B / `PR-7`). Todo archivo `*.test.ts(x)` editado o añadido debe mantener `npm run check` en **`exit 0` (`0 errors`, `0 warnings`)**.
  - Tests 100% offline; prohibido `FlushDB` en Redis DB 0.
- **Regla de cierre por CLI real:** Ejecutar realmente por CLI todos los gates del Handoff Local antes de cerrar el ciclo.

---

## 3. Bloque 1 — Migración `000190`: `conversations.unread_count` e Índices Operativos

Crear migración *forward-only* `database/migrations/2024_01_01_000190_add_conversation_unread_count_and_automation_indexes.go` y registrarla en `database/migrations/migrations.go`.

1. **Columna `unread_count` en `conversations`:**
   - `ALTER TABLE conversations ADD COLUMN unread_count INTEGER NOT NULL DEFAULT 0 CHECK (unread_count >= 0);`
   - *(En PostgreSQL 18, `ADD COLUMN ... DEFAULT 0` es operación de metadatos sin `UPDATE` de backfill ni necesidad de relajar `FORCE RLS`.)*
2. **Índices operativos (si no existen ya equivalentes) encabezados por `tenant_id`:**
   - Índice parcial para `E6` en `messages`: `(tenant_id, updated_at) WHERE direction = 'outbound' AND delivery_status = 'processing'`.
   - Índice parcial para `automation` (`abandoned`) en `conversations`: `(tenant_id, status, last_message_at) WHERE status = 'open'`.
   - Índice para testigo de reconciliación en `ai_turn_logs`: `(tenant_id, trigger_message_id) WHERE trigger_message_id IS NOT NULL` (acelera el `NOT EXISTS` del reconciliador bajo `krm_app` + `FORCE RLS`).
3. **Reglas de negocio de `unread_count`:**
   - **Mensaje entrante (`ProcessIncomingMessageJob` y `SimulateInbound`):** incrementa atómicamente `unread_count = unread_count + 1` dentro de la misma transacción de persistencia del mensaje.
   - **Silencio inteligente de Sofía IA (`PersistAITurn`):**
     - Si el turno termina en `outcome = 'sent'` (respuesta aprobada y enviada sin derivación) → resetea `unread_count = 0` dentro de la transacción de persistencia.
     - Si el turno termina en `handoff_human` o `fallback_handoff` (JEV, `media_policy`, fallo LLM) → **conserva `unread_count`** sin resetearlo (si venía en `0`, asegurar al menos `1` o mantener el acumulado) para alertar al equipo humano en la bandeja.
     - En `ask_text` (respuesta automática a 0 tokens sin pausa) → resetea `unread_count = 0`.
   - **Acciones humanas (`StoreMessage` outbound humano, `Take Control` y `POST /conversations/{uuid}/read`):** resetean `unread_count = 0`.
   - **Sincronización en vivo:** Exponer `unread_count` en `models/conversation.go` (JSON `snake_case`), props Inertia y en los payloads de `.message.received` y `.conversation.updated` emitidos vía `ws.Broadcaster`.

---

## 4. Bloque 2 — Motor Core `automation` y Scheduler Periódico

Configuración vía variables de entorno en `.env.example` (con defaults seguros en `config/`):
- `AUTOMATION_ABANDONED_AFTER_HOURS=24` *(entero > 0; tiempo de inactividad para marcar `abandoned`)*
- `OUTBOUND_PROCESSING_TIMEOUT_MINUTES=5` *(entero > 0; umbral de atasco `E6`)*
- `OUTBOUND_MAX_RECOVERY_ATTEMPTS=3` *(entero >= 1; tope total de intentos en `E6`)*
- `AI_RECONCILE_WINDOW_MINUTES=15` *(entero > 0; ventana hacia atrás del reconciliador post-COMMIT)*
- `AI_RECONCILE_GRACE_SECONDS=30` *(entero > 0; margen mínimo > `coalesce_window_ms` para no competir con jobs recién encolados)*

### 4.1. Cierre automático por inactividad (`abandoned`)
- Servicio `services/automation_inactivity.go` + job periódico `jobs/close_abandoned_conversations_job.go` (registrado en `jobs.All` y en el scheduler de la app, ej. cada 5–15 min).
- Por cada tenant activo (resuelto desde `webhook_tenants WHERE is_active = true`), dentro de `WithTenantOnlyTx`:
  - Seleccionar en lotes acotados (con `FOR UPDATE SKIP LOCKED`) conversaciones con `status = 'open'` donde `COALESCE(last_message_at, created_at) <= date.Now(ctx) - abandonedAfter` (y opcionalmente también si `messaging_window_expires_at IS NOT NULL && messaging_window_expires_at <= date.Now(ctx)` solo si además superó la inactividad configurada —usar el umbral único `abandonedAfter` basado en `COALESCE(last_message_at, created_at)` para comportamiento predecible).
  - Transicionar `status = 'abandoned'`, `updated_at = date.Now(ctx)` y crear `internal_note` (`direction = 'internal_note'`, `sender_type = 'system'`, `sender_agent_id = NULL`) con mensaje fijo sanitizado indicando cierre por inactividad.
  - **Post-COMMIT:** emitir `.conversation.updated` y `.internal_note.created` vía `ws.Broadcaster`.

### 4.2. Rebote automático Human-to-Bot al reabrir conversación
- En la ingesta de mensaje entrante (`ProcessIncomingMessageJob` y `SimulateInbound`), **dentro de la transacción de ingesta**, cuando la conversación existente estaba en `status IN ('abandoned', 'resolved')`:
  1. Reabrir la conversación: `status = 'open'`.
  2. Si el inbox tiene `default_ai_agent_id != NULL` apuntando a un agente `kind = 'ai'` activo del mismo tenant:
     - Limpiar `ai_paused = false`, `ai_paused_at = NULL`, `ai_pause_reason = NULL`.
     - Reasignar `assigned_agent_id = inbox.default_ai_agent_id`.
     - Crear `internal_note` (`sender_type = 'system'`) indicando reapertura automática y reasignación al agente IA.
     - Marcar para emitir `.conversation.updated`, `.conversation.assigned` e `.internal_note.created` **post-COMMIT** vía `ws.Broadcaster`.
     - Evaluar y encolar `ProcessAITurnJob` post-COMMIT siguiendo el flujo estándar de coalescencia.
  3. **Invariante de seguridad operativa:** Si la conversación ya estaba en `status = 'open'` con un agente humano asignado o `ai_paused = true`, **NUNCA** debe rebotar sola a la IA al llegar un nuevo mensaje.

---

## 5. Bloque 3 — Resiliencia: Recuperación `E6` (`FOLLOW_UP.md`) y Reconciliador Post-COMMIT

### 5.1. Recuperación `E6` de mensajes salientes atascados en `processing`
- Verificar que `SendOutgoingMessageJob` actualiza `updated_at = date.Now(ctx)` al reclamar un mensaje pasando `delivery_status = 'processing'`.
- Servicio `services/outbound_recovery.go` + job periódico `jobs/recover_stuck_outbound_messages_job.go` (registrado en `jobs.All` y en el scheduler, ej. cada 1–2 min).
- Por cada tenant activo (`webhook_tenants`), dentro de `WithTenantOnlyTx`:
  - Seleccionar en lotes acotados (`FOR UPDATE SKIP LOCKED`) mensajes con `direction = 'outbound'`, `delivery_status = 'processing'` y `updated_at <= date.Now(ctx) - processingTimeout`.
  - Para cada mensaje reclamado:
    - **Caso recuperable (`attempts < maxRecoveryAttempts`):** pasar `delivery_status = 'pending'`, `updated_at = date.Now(ctx)`, guardar nota sanitizada en `last_error` si procede o limpiarlo, y acumular en lista de re-despacho post-COMMIT.
    - **Caso agotado (`attempts >= maxRecoveryAttempts`):** pasar `delivery_status = 'failed'`, `updated_at = date.Now(ctx)`, `last_error = "delivery failed: processing timeout exceeded"` (sanitizado fijo), y acumular evento `.message.sent` (estado de entrega actualizado) para broadcast post-COMMIT.
- **Post-COMMIT (fuera de tx):**
  - Para cada mensaje recuperable: despachar `SendOutgoingMessageJob` propagando/registrando fallos sin perder el resto del lote.
  - Para cada mensaje agotado: emitir `.message.sent` vía `ws.Broadcaster`.
- Actualizar `.sdd/inputs/FOLLOW_UP.md` marcando **`E6` como resuelto** una vez implementado y probado.

### 5.2. Reconciliador periódico post-COMMIT para `DispatchAITurn` (sin tabla `outbox_events`)
- Servicio `services/ai_turn_reconciler.go` + job periódico `jobs/reconcile_missed_ai_turns_job.go` (registrado en `jobs.All` y en el scheduler, ej. cada 1–2 min).
- Por cada tenant activo (`webhook_tenants`), dentro de `WithTenantOnlyTx`:
  - Calcular ventana `[now - reconcileWindow, now - gracePeriod]` usando `date.Now(ctx)`.
  - Buscar conversaciones con `status = 'open'`, `ai_paused = false`, con agente IA elegible (`assigned_agent` con `kind = 'ai'` activo o `assigned_agent_id IS NULL` + `inbox.default_ai_agent_id` activo) y sin ventana 24h expirada (`messaging_window_expires_at IS NULL OR messaging_window_expires_at > now`).
  - Identificar el **último mensaje `inbound`** de cada conversación candidata cuyo `created_at` caiga dentro de `[now - reconcileWindow, now - gracePeriod]`, que sea posterior al último mensaje `outbound` de la conversación, y para el cual:
    1. **NO exista** ninguna fila en `ai_turn_logs` con `tenant_id = ... AND trigger_message_id = msg.id` (testigo append-only).
    2. **NO exista** un adjunto en `status = 'pending'` si el perfil IA tiene `media_policy = 'analyze_with_ai'` y `primary_model.supports_vision = true` (evita interferir con la espera de `DownloadWhatsAppMediaJob`).
  - Cerrar tx y, **post-COMMIT**, despachar `ProcessAITurnJob` (reutilizando `services.DispatchAITurn` con `EnqueuedAt = date.Now(ctx)` y delay `0` o `coalesce_window_ms`) para cada trigger huérfano detectado.
- **Propiedad idempotente:** si un turno ya generó cualquier registro en `ai_turn_logs` (incluido `sent`, `handoff_human`, `ask_text`, `skipped_preturn`, `discarded_race`), el reconciliador jamás vuelve a re-encolar ese `trigger_message_id`; y si un mensaje más nuevo ya llegó, `ProcessAITurnJob` absorbe los triggers obsoletos por coalescencia.

---

## 6. Bloque 4 — Contratos Backend/Inertia para la Bandeja Operativa (`Sprint 2B-2B`)

Todos los cambios en `GET /conversations` y `GET /conversations/{uuid}` son **estrictamente aditivos y retrocompatibles** con el `Conversations/Index.tsx` actual.

### 6.1. Endpoints de control 1 clic y lectura explícita (`routes/web.go` + `handlers/conversations/`)
Registrar bajo el middleware autenticado + tenant context existente:
1. **`POST /conversations/{uuid}/take-control`:**
   - Resuelve el agente `kind = 'human'` activo del usuario autenticado dentro del tenant actual (si el usuario no tiene agente humano activo en ese tenant, retornar HTTP `403` o `422` sanitizado sin mutar estado).
   - Dentro de `WithTenantTx`: asigna `assigned_agent_id = humanAgent.ID`, fija `ai_paused = true`, `ai_paused_at = date.Now(ctx)`, `ai_pause_reason = 'human_takeover'`, resetea `unread_count = 0`, y crea `internal_note` (`sender_type = 'system'`) indicando toma de control humano.
   - **Post-COMMIT:** emite `.conversation.assigned`, `.conversation.updated` e `.internal_note.created` vía `ws.Broadcaster`.
2. **`POST /conversations/{uuid}/return-to-ai`:**
   - Resuelve el agente `kind = 'ai'` destino del tenant (priorizando `inbox.default_ai_agent_id` si es `kind = 'ai'` y `is_active = true`; si no, el agente IA activo configurado del tenant o error `422` sanitizado si no existe ninguno).
   - Valida que la conversación esté `open` (si no, retorna `422` sanitizado).
   - Dentro de `WithTenantTx`: asigna `assigned_agent_id = aiAgent.ID`, limpia `ai_paused = false`, `ai_paused_at = NULL`, `ai_pause_reason = NULL`, y crea `internal_note` (`sender_type = 'system'`) indicando retorno a atención por agente IA.
   - **Post-COMMIT:** emite `.conversation.assigned`, `.conversation.updated` e `.internal_note.created` vía `ws.Broadcaster`.
3. **`POST /conversations/{uuid}/read`:**
   - Dentro de `WithTenantTx`: si `unread_count > 0`, actualiza `unread_count = 0` y `updated_at = date.Now(ctx)` (operación idempotente; si ya era `0` responde éxito sin emitir ruido innecesario).
   - **Post-COMMIT:** si cambió de `> 0` a `0`, emite `.conversation.updated` vía `ws.Broadcaster`.
4. **Coherencia automática en `POST /conversations/{uuid}/messages` (`StoreMessage`):**
   - Cuando un agente humano envía un mensaje `direction = 'outbound'` (no `internal_note`), además de persistir y despachar el mensaje: resetear `unread_count = 0`, y si la conversación tenía un agente IA asignado o estaba sin agente asignado (o `ai_paused = true` sin humano), asignar `assigned_agent_id = humanAgent.ID` y asegurar `ai_paused = true` (`ai_pause_reason = 'human_takeover'` si no tenía razón previa), emitiendo `.conversation.assigned` / `.conversation.updated` post-COMMIT vía `ws.Broadcaster`.

### 6.2. Filtros combinados, contadores y trazas JEV/RAG en `GET /conversations` y `GET /conversations/{uuid}`
1. **Parámetros de consulta aditivos en `GET /conversations` (y compartidos en `Show`):**
   - `inbox_uuids` (lista o CSV de `inbox.uuid` válidos del tenant)
   - `channels` (valores válidos desde `models.IsSupportedInboxChannel`)
   - `tab`: `'open'` | `'unassigned'` | `'mine'` | `'closed'` (donde `'closed'` agrupa `status IN ('abandoned', 'resolved')`, `'unassigned'` cubre `status = 'open' AND assigned_agent_id IS NULL` o `ai_paused = true` sin humano asignado —definir semántica exacta y documentarla en tests: `status = 'open' AND (assigned_agent_id IS NULL OR (ai_paused = true AND assigned_agent.kind != 'human'))` para que los handoffs pendientes de JEV aparezcan inmediatamente en `Unassigned`, y `'mine'` cubre `status = 'open'` asignadas al agente humano del usuario actual)
   - `ai_state`: `'ai_active'` | `'ai_paused'` | `'human'`
   - `window`: `'expiring'` (ventana 24h activa con `<= 4h` restantes) | `'expired'` (`messaging_window_expires_at <= now`)
   - `category`: categoría del inbox
   - `q`: búsqueda textual sanitizada (nombre/teléfono/email de contacto o asunto/cuerpo reciente bajo RLS)
2. **Props aditivos seguros (todos en `snake_case`, cero `BIGINT` ni secretos):**
   - En cada item de conversación: `unread_count`, `ai_paused`, `ai_pause_reason`, `ai_control_state` (`'ai_active' | 'ai_paused' | 'human'`).
   - En props de listado: `tab_counts: { open, unassigned, mine, closed }` (calculados bajo el mismo scope de inboxes/filtros activos de canal) y `filtered_total`.
   - En `GET /conversations/{uuid}` (`selected_conversation` o prop hermano `ai_turn_traces`): lista acotada (ej. últimos 50 turnos) de trazas sanitizadas desde `ai_turn_logs` con `uuid`, `trigger_message_uuid`, `response_message_uuid`, `agent_name`, `outcome`, `jev_verdict`, `reason`, `retrieval_mode`, `retrieved_chunks` (`item_uuid`, `collection_uuid`, `chunk_index`, `source`, `score`), `retry_count`, `total_tokens`, `total_latency_ms`, `created_at` (jamás exponer `id`, `agent_id`, `ai_profile_id`, claves ni `last_error` sin sanitizar).

### 6.3. Micro-limpieza de arrastre de Ciclo B
1. En `ws/recording_broadcaster_test.go` (`TestRecordingBroadcasterSnapshotIsolation`): añadir aserción que mute un elemento anidado (ej. `Payload["updated_fields"].([]any)[0]`) en el snapshot devuelto por `Events()` y confirme que la copia interna del recorder permanece intacta.
2. Verificar con barrido y test/ACK que existen **0 llamadas directas** a funciones de paquete `ws.Publish*` fuera de `ws/` (revisando explícitamente `handlers/inboxes/` además de `handlers/conversations/`, `handlers/presence/` y `jobs/`).

---

## 7. Criterios de Aceptación Binarios (Definition of Done)

### 7.1. Gate Automático (Pasa / Falla)
1. **Migración `000190` e integridad RLS:**
   - [ ] `make migrate` aplica `000190` limpiamente sobre `000180` y sobre una BD nueva.
   - [ ] **19/19 tablas tenant-scoped** mantienen `ENABLE + FORCE ROW LEVEL SECURITY`, **0 FKs simples indebidas**, **0 funciones `SECURITY DEFINER`**, `krm_app` con privilegios mínimos.
   - [ ] `unread_count` incrementa en inbound, se resetea a `0` cuando Sofía responde `outcome = 'sent'` o `ask_text`, se conserva en `handoff_human` / `fallback_handoff`, y se resetea a `0` en respuesta humana, `take-control` y `POST /conversations/{uuid}/read`.
2. **Automation Core (determinístico con `date.Now(ctx)` / `TravelTo`):**
   - [ ] Conversaciones `open` inactivas más allá de `AUTOMATION_ABANDONED_AFTER_HOURS` pasan a `abandoned`, crean `internal_note` del sistema y emiten vía `ws.Broadcaster` post-COMMIT (aisladas por tenant bajo `WithTenantOnlyTx`).
   - [ ] Un nuevo mensaje `inbound` sobre una conversación `abandoned` o `resolved` en un inbox con `default_ai_agent_id` activo la reabre (`open`), limpia `ai_paused`, reasigna al agente IA, emite vía `ws.Broadcaster` y encola `ProcessAITurnJob` post-COMMIT.
   - [ ] Una conversación `open` con agente humano o `ai_paused = true` NO rebota a IA al llegar un nuevo mensaje.
3. **Resiliencia (`E6` y Reconciliador Post-COMMIT):**
   - [ ] **`E6`:** mensajes `outbound` atascados en `processing` más allá del timeout con `attempts < max` pasan a `pending` y re-despachan `SendOutgoingMessageJob` post-COMMIT; los que alcanzan `attempts >= max` pasan a `failed` con `last_error` sanitizado fijo y emiten `.message.sent` vía `ws.Broadcaster`. Verificado con concurrencia real (`FOR UPDATE SKIP LOCKED`, sin doble despacho) en BD desechable.
   - [ ] `.sdd/inputs/FOLLOW_UP.md` actualizado marcando `E6` resuelto.
   - [ ] **Reconciliador post-COMMIT:** simula un fallo de `DispatchAITurn` tras COMMIT (mensaje inbound persistido sin fila en `ai_turn_logs`), avanza el reloj con `TravelTo` más allá del grace period y confirma que el reconciliador detecta y despacha exactamente 1 `ProcessAITurnJob` bajo `WithTenantOnlyTx`; una segunda corrida tras existir `ai_turn_logs` (o para mensajes más viejos que la ventana de 15 min) despacha 0 jobs.
4. **Endpoints de control, filtros y trazas JEV/RAG:**
   - [ ] Tests de feature verifican `POST /conversations/{uuid}/take-control`, `POST /conversations/{uuid}/return-to-ai` y `POST /conversations/{uuid}/read` con aislamiento multi-tenant (`KOIOSOFT` ↔ `DEMO Tenant`), emisión post-COMMIT sobre `ws.RecordingBroadcaster`, y traspaso a humano en `StoreMessage`.
   - [ ] Tests verifican filtros combinados (`inbox_uuids`, `channels`, `tab`, `ai_state`, `window`, `category`, `q`), `tab_counts`, `filtered_total`, y `ai_turn_traces` sanitizadas sin `BIGINT`, secretos ni vectores crudos.
5. **Micro-limpieza Ciclo B y Validación UI (`run_ui: true`, cero Playwright):**
   - [ ] `TestRecordingBroadcasterSnapshotIsolation` valida aislamiento ante mutación de campos anidados (`updated_fields`).
   - [ ] 0 llamadas directas a `ws.Publish*` fuera de `ws/`.
   - [ ] `run_ui: true` en `.sdd/plans/FEATURE.md`; pruebas UI ejecutadas únicamente con **`npx vitest run` (`jsdom`)** confirmando que `Conversations/Index.tsx` e `Inboxes/Index.tsx` renderizan sin errores con los nuevos props aditivos.
   - [ ] `git diff --name-only -- resources/js/` confirma **0 cambios en archivos de producción** bajo `resources/js/**`.
6. **Suites Completas (Verificación Real por CLI):**
   - [ ] `go build ./...`, `go vet ./...`, `make test` → **`exit 0`**, 0 FAIL, 0 SKIP.
   - [ ] `env -i PATH HOME DATABASE_URL=$DB_TEST_URL go test -count=1 ./...` → **`exit 0`**, 0 FAIL, 0 SKIP.
   - [ ] `DATABASE_URL=$DB_TEST_URL go test -race ./ws/... ./services/... ./jobs/... ./handlers/...` → **`exit 0`**.
   - [ ] `npm run types:check`, `npm run check` (`0 errors`, `0 warnings`), `npm run build`, `npm run build:ssr`, `npx vitest run` → **`exit 0`**.

### 7.2. Handoff Local Obligatorio al Cierre (Verificado por CLI)
1. Nuevas variables de entorno en `.env.example` (`AUTOMATION_ABANDONED_AFTER_HOURS`, `OUTBOUND_PROCESSING_TIMEOUT_MINUTES`, `OUTBOUND_MAX_RECOVERY_ATTEMPTS`, `AI_RECONCILE_WINDOW_MINUTES`, `AI_RECONCILE_GRACE_SECONDS`).
2. `make migrate` aplicado en `krm_desk` (confirmando `000190` + 19/19 tablas con `FORCE RLS`).
3. Resumen exacto de los contratos HTTP/Inertia cerrados (`take-control`, `return-to-ai`, `read`, query params de `GET /conversations`, `tab_counts`, `ai_turn_traces`, `unread_count` y eventos Reverb) listo como entrada directa para **Sprint 2B-2B (`PR-7`)**.
4. Salida real por CLI de todos los gates backend y frontend en `exit 0`.

---

## 8. Fuera de Alcance (NO implementar en Sprint 2B-2A)
- **Sprint 2B-2B (`PR-7`, siguiente ciclo):** Refactor modular de `Conversations/Index.tsx` y construcción visual de la nueva bandeja (cinta de inboxes, drawer de filtros, chips de 3 estados, botón 1 clic Humano/IA, badges `unread_count`, trazas JEV/RAG y vista móvil).
- **UI visual de reglas `automation` / JEV / Knowledge:** Sprint 4.
- **Canales Meta / MercadoLibre y `PR-8` (`Inboxes/Index.tsx` + `lib/realtime.ts`):** Sprint 3.
- **Tabla `outbox_events`:** Descartada explícitamente (el reconciliador usa `ai_turn_logs` como testigo append-only).
- **Playwright / Cypress / Puppeteer:** Prohibidos.