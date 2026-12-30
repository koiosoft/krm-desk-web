# REQUERIMIENTO SDD: MICRO-CICLO PRE-2B-2B — CIERRE DE MICRO-BRECHAS PASO 0 Y BASE BACKEND DE LOCALIZACIÓN (i18n) (KRM-DESK)

## 1. Objetivo y Línea Base Real (30 Dic 2026 — Post Sprint 2B-2A y Sincronización Documental)
Cerrar los últimos micro-contratos backend detectados en el **Paso 0** del diseño congelado de `/conversations` y dejar lista la base backend de localización (**español LATAM por defecto + inglés opcional**, SSR-safe) para que **Sprint 2B-2B (`PR-7`)** se ejecute como un ciclo puramente de React/TypeScript sin sorpresas ni cambios en Go a mitad del refactor.

- **Línea base verificada (30 Dic 2026):**
  - Última migración: `2024_01_01_000190_add_conversation_unread_count_and_automation_indexes.go` (**30 tablas**, **19/19 tablas tenant-scoped** con `ENABLE + FORCE ROW LEVEL SECURITY`, **0 FKs simples indebidas** / 28 FKs compuestas verificadas, **0 funciones `SECURITY DEFINER`**, `krm_app` con privilegios mínimos, extensión `vector 1.0.0` en `krm_desk` y `template1`).
  - Puerto `ws.Broadcaster` con **0 llamadas `ws.Publish*` fuera de `ws/`**.
  - Todos los gates en `exit 0`: `go build ./...`, `go vet ./...`, `make test`, `env -i ... go test -count=1 ./...`, `go test -race ./ws/... ./services/... ./jobs/... ./handlers/...`, `npm run types:check`, `npm run check` (`0 errors / 0 warnings`), `npm run build`, `npm run build:ssr`, `npx vitest run` (`6` archivos / `52` tests).
  - Documentación sincronizada en `.sdd/core/`, `docs/` y `ARCHITECTURE.md`; `.sdd/inputs/FOLLOW_UP.md` con 0 ítems pendientes.

### Alcance exacto (4 bloques cortos + `run_ui: true`)
1. **Bloque 1 — Migración `000200` + Preferencia de Idioma SSR-safe (`locale` + `POST /locale`):**
   - Añadir `tenants.default_locale` (`DEFAULT 'es'`) y `users.locale` (`NULL`), variable `APP_LOCALE=es` en `.env.example` / `config/`, resolución determinística `user.locale → tenant.default_locale → APP_LOCALE` en shared Inertia `PageProps`, y endpoint autenticado `POST /locale`.
2. **Bloque 2 — Códigos estructurados `system_event` en `messages.channel_metadata`:**
   - Persistir metadatos estructurados independientes del idioma (`system_event` + `system_params` sanitizados) en todas las notas internas generadas por el sistema (sin romper `body`), y proyectarlos de forma segura en `MessageProp` para que React traduzca las tarjetas del timeline en `es` o `en`.
3. **Bloque 3 — Cierre de las 3 Micro-Brechas del Paso 0 (0 tablas nuevas, 0 cambios de esquema):**
   - **`item_title`** en `ai_turn_traces[].retrieved_chunks` (lookup agrupado bajo RLS sobre `knowledge_items`).
   - **`open_count`** en `inboxes` de `GET /conversations` (conteo agrupado bajo RLS de conversaciones `open`).
   - **`POST /conversations/{uuid}/assign`** (reasignación manual a agente humano activo del mismo tenant) y **`POST /presence/availability`** (cambio explícito `online` / `away` / `offline` desde Navbar, protegido para que `heartbeat` no sobrescriba `away`).
4. **Bloque 4 — Validación UI aditiva (`run_ui: true`, cero Playwright):**
   - **0 cambios de producción bajo `resources/js/**`**; regresión exclusivamente en `npx vitest run` (`jsdom`) + `npm run check` en `exit 0` (`0 errors / 0 warnings`).

---

## 2. Guardrails e Invariantes de Arquitectura (`.sdd/core/`)

- **Clean Room / AGPLv3:** Código 100% propio. Quedan estrictamente excluidos `.reversa/`, `_reversa_sdd/` y `_reversa_docs/`.
- **Framework Truth (`go.laravel.com v0.4.0`):** Consultar `.agents/skills/` (`database-and-models`, `validation-and-input`, `writing-laravel-go-apps`, `testing-laravel-go-apps`, `inertia-frontend`) antes de planificar. Usar exclusivamente `model.Builder[T]` / `model.Query[T]()` y `*db.Query` (`db.Table(...)`) en `WhereIn`/`WhereExists`.
- **PostgreSQL 18 + RLS + Multi-Tenant:**
  - **19/19 tablas tenant-scoped** mantienen `ENABLE + FORCE ROW LEVEL SECURITY`, **0 FKs simples indebidas**, **0 funciones `SECURITY DEFINER`**, `krm_app` con privilegios mínimos.
  - La migración `000200` solo realiza `ALTER TABLE ... ADD COLUMN` de metadatos en `tenants` y `users` (0 tablas nuevas, 0 relajaciones de RLS, 0 `UPDATE` masivos de backfill).
- **Disciplina Post-COMMIT, `ws.Broadcaster` y Reloj Determinístico:**
  - Toda emisión en tiempo real (`POST /conversations/{uuid}/assign`, `POST /presence/availability`) DEBE usar **`ws.Broadcaster`** (0 llamadas directas a `ws.Publish*` fuera de `ws/`), **estrictamente post-COMMIT**, y probarse con `ws.RecordingBroadcaster`.
  - Usar **`go.laravel.com/date` (`date.Now(ctx)`)** para todos los timestamps actualizados (`ai_paused_at`, `last_active_at`, `updated_at`).
- **Seguridad y redacción:**
  - Jamás exponer `id` (`BIGINT`), `agent_id`, `user_id`, `ai_profile_id`, `encrypted_config`, `encrypted_api_key`, `webhook_secret`, vectores crudos ni rutas privadas de disco en `PageProps`, respuestas HTTP, `ai_turn_traces`, `system_params` o eventos Reverb.
- **Testing y UI (`run_ui: true`, cero Playwright):**
  - Mantener `run_ui: true` en `.sdd/plans/FEATURE.md`; correr pruebas UI exclusivamente en **`npx vitest run` (`jsdom`)**. Prohibido Playwright, Cypress o Puppeteer.
  - **0 cambios en archivos de producción bajo `resources/js/**`** (solo `*.test.ts(x)` si se añaden pruebas de contrato aditivo). Todo archivo TS/TSX debe mantener `npm run check` en **`exit 0` (`0 errors`, `0 warnings`)**.
  - Tests 100% offline; prohibido `FlushDB` en Redis DB 0.

---

## 3. Bloque 1 — Migración `000200` y Base Backend de Localización (i18n)

### 3.1. Migración *forward-only* `database/migrations/2024_01_01_000200_add_locale_preferences.go`
Registrar en `database/migrations/migrations.go`.
1. **`tenants`:**
   - `ALTER TABLE tenants ADD COLUMN default_locale TEXT NOT NULL DEFAULT 'es' CHECK (default_locale IN ('es', 'en'));`
2. **`users`:**
   - `ALTER TABLE users ADD COLUMN locale TEXT NULL CHECK (locale IS NULL OR locale IN ('es', 'en'));`
3. **Modelos (`models/tenant.go`, `models/user.go`, `models/locale.go` o helper compartido en `models/`):**
   - Definir constantes y helpers canónicos en `models/` (ej. `LocaleES = "es"`, `LocaleEN = "en"`, `SupportedLocales() []string`, `IsSupportedLocale(string) bool`, `NormalizeLocale(string) (string, bool)`).
   - Mapear `DefaultLocale string` (`db:"default_locale,default"`, `json:"default_locale"`) en `models.Tenant` y `Locale *string` (`db:"locale"`, `json:"locale"`) en `models.User`.

### 3.2. Configuración y Resolución SSR-safe en Shared `PageProps`
1. **`.env.example` y `config/`:**
   - Añadir `APP_LOCALE=es` en `.env.example` y cargarlo en `config/` con validación segura (si viene vacío o no soportado, fallback a `"es"`).
2. **Resolución determinística en middleware / shared props de Inertia:**
   - Exponer en shared `PageProps` (en todas las vistas autenticadas y públicas/login):
     - `locale`: string resuelto con precedencia exacta:
       1. `user.locale` (si usuario autenticado y `user.locale` es un idioma soportado).
       2. `tenant.default_locale` (si hay tenant activo y valor soportado).
       3. `APP_LOCALE` (default `"es"`).
     - `supported_locales`: `["es", "en"]`.
   - Esta resolución en el servidor garantiza que **`npm run build:ssr`** y la hidratación en navegador rendericen exactamente el mismo idioma sin *hydration mismatch*.

### 3.3. Endpoint `POST /locale`
- Registrar `POST /locale` bajo el middleware autenticado (`Authenticate`) en `routes/web.go`.
- Payload aceptado: `{"locale": "es" | "en"}` (JSON o form).
- Validación estricta contra `models.IsSupportedLocale`: si es inválido o vacío → HTTP `422` sanitizado sin mutar BD.
- Si es válido: actualizar `users.locale` del usuario autenticado (`updated_at = date.Now(ctx)`), sin requerir ni alterar políticas RLS de tablas tenant-scoped, y retornar respuesta exitosa (`200` JSON `{"locale": "..."}` para peticiones JSON/XHR o redirect back para Inertia, alineado con el patrón existente en handlers del repo).

---

## 4. Bloque 2 — Códigos Estructurados `system_event` en Notas Internas del Sistema

En lugar de acoplar PostgreSQL a textos fijos en un solo idioma, aprovechar la columna existente `messages.channel_metadata` (`JSONB`) para etiquetar las notas internas generadas automáticamente (`direction = 'internal_note'`, `sender_type = 'system'`):

1. **Catálogo cerrado de códigos ASCII (`models/`):**
   - `inactivity_abandoned` *(cierre por inactividad en `services/automation_inactivity.go`)*
   - `reopen_human_to_bot` *(rebote automático al reabrir conversación en `jobs/process_incoming_message.go` y `handlers/conversations/actions.go`)*
   - `human_takeover` *(toma de control humano en `handlers/conversations/control.go` y traspaso en `handlers/conversations/messages.go`)*
   - `return_to_ai` *(retorno a agente IA en `handlers/conversations/control.go`)*
   - `agent_assigned` *(asignación manual en `POST /conversations/{uuid}/assign`)*
   - `jev_handoff` *(derivación a humano por Supervisor JEV en `services/ai_turn_persistence.go`)*
   - `media_policy_handoff` *(derivación por política de media a 0 tokens / fallback visión en `services/ai_turn_persistence.go`)*
   - `ai_fallback_handoff` *(derivación por fallo de proveedor LLM en `services/ai_turn_persistence.go`)*
2. **Estructura en `messages.channel_metadata`:**
   - Guardar `{"system_event": "<code>", "system_params": { ... }}` con únicamente parámetros seguros y acotados (ej. `agent_name`, `reason` ya pasado por `SanitizeAITurnLogError` y truncado; **nunca** `BIGINT`, claves, rutas ni PII extra).
   - **Retrocompatibilidad total:** Mantener el campo `body` poblado exactamente como hasta hoy para no romper tests existentes ni clientes sin diccionario.
3. **Proyección aditiva en `MessageProp` (`handlers/conversations/` y evento `.internal_note.created` si aplica):**
   - Exponer en `MessageProp` (solo para notas de sistema o como campos opcionales `omitempty` / `null`):
     - `system_event *string` (`json:"system_event,omitempty"`)
     - `system_params map[string]string` (`json:"system_params,omitempty"`)
   - Extraídos de forma defensiva desde `messages.channel_metadata` (sin volcar el `channel_metadata` crudo entero al frontend).

---

## 5. Bloque 3 — Cierre de las 3 Micro-Brechas del Paso 0 (0 Migraciones Extra)

*(Nota de alcance: `category` permanece en **solo lectura** heredada de `inboxes.category`; NO se crea columna ni endpoint de edición de categoría por conversación.)*

### 5.1. `item_title` en `ai_turn_traces[].retrieved_chunks`
- En `handlers/conversations/ai_turn_traces.go`:
  - Añadir `ItemTitle string \`json:"item_title"\`` a `AITurnTraceChunkProp`.
  - Tras cargar las trazas de la conversación (máx. 50 turnos), recolectar el conjunto único de `item_uuid` presentes en sus `retrieved_chunks` y ejecutar **1 sola consulta agrupada** (`WHERE uuid IN (...)`) sobre `knowledge_items` dentro de la misma transacción tenant RLS para resolver `item_uuid → title`.
  - Sanitizar `title` (trim, longitud acotada ej. ≤ 160 runas, sin rutas/secretos).
  - Si un `item_uuid` ya no existe en `knowledge_items` (ítem borrado o histórico), asignar un fallback determinístico limpio: `fmt.Sprintf("Snippet #%d", chunk.ChunkIndex+1)` (o `"Snippet"` si `chunk_index < 0`), sin exponer `BIGINT` ni fallar la carga de trazas.

### 5.2. `open_count` en `inboxes` de `GET /conversations`
- En `handlers/conversations/index.go`:
  - Añadir `OpenCount int \`json:"open_count"\`` a `ConversationInboxProp`.
  - Calcular los conteos con **1 sola consulta agrupada** bajo tenant RLS (`SELECT inbox_id, COUNT(*) FROM conversations WHERE status = 'open' GROUP BY inbox_id`) y mapear a cada inbox devuelto en props (default `0` si el inbox no tiene conversaciones abiertas).
  - Mantener consistencia estricta con el aislamiento RLS del tenant actual.

### 5.3. Asignación manual de agente (`POST /conversations/{uuid}/assign`)
- Registrar `POST /conversations/{uuid}/assign` en `routes/web.go` bajo `Authenticate + TenantContextTx` con `Where("uuid", routing.UUID)`.
- Payload: `{"agent_uuid": "<uuid>"}`.
- Validación y seguridad multi-tenant (dentro de `WithTenantTx`):
  - Cargar conversación por `uuid` bajo RLS (404 si no existe o pertenece a otro tenant).
  - Validar `agent_uuid` como UUID válido y consultar `agents` bajo RLS exigiendo `kind = 'human'` AND `is_active = true`. Si no existe, pertenece a otro tenant, es `kind = 'ai'` o está inactivo → retornar HTTP `422` sanitizado sin mutar estado (para pasar a IA ya existe `POST /conversations/{uuid}/return-to-ai`).
  - Actualizar conversación con `date.Now(ctx)`:
    - `assigned_agent_id = targetAgent.ID`
    - `ai_paused = true`
    - `ai_paused_at = now` (preservar valor previo si ya estaba pausada o actualizar consistentemente)
    - `ai_pause_reason = 'human_takeover'` **solo si** estaba vacío/nulo (no pisar razones previas como `jev_handoff`).
    - `unread_count = 0`
  - Crear `internal_note` del sistema con `channel_metadata`: `system_event = "agent_assigned"`, `system_params = {"agent_name": targetAgent.DisplayName}`.
- **Post-COMMIT (vía `ws.Broadcaster`):** emitir `.conversation.assigned`, `.conversation.updated` (con `unread_count` y campos actualizados) e `.internal_note.created`.

### 5.4. Disponibilidad interactiva en Navbar (`POST /presence/availability`)
- Inspeccionar `handlers/presence/presence.go` y `routes/web.go`.
- Registrar `POST /presence/availability` bajo `Authenticate + TenantContextTx`.
- Payload: `{"availability": "online" | "away" | "offline"}` (valores canónicos del modelo; cualquier otro valor → HTTP `422` sanitizado).
- Dentro de `WithTenantTx`:
  - Actualizar `tenant_memberships.availability` (y `last_active_at = date.Now(ctx)` cuando sea `"online"` o `"away"`) para el usuario autenticado en el tenant actual.
- **Post-COMMIT (vía `ws.Broadcaster`):** emitir `.availability.updated` si el estado cambió (reutilizando exactamente el contrato de evento existente).
- **Protección crítica en `POST /presence/heartbeat`:**
  - Verificar y ajustar `Heartbeat` para que cuando el usuario ya eligió explícitamente `availability = 'away'`, el heartbeat periódico actualice `last_active_at = date.Now(ctx)` **sin sobrescribir `away` de vuelta a `online`** (solo promueve `offline → online` o conserva `online`/`away`). Cubrir este invariante con un test dedicado.

---

## 6. Bloque 4 — Validación UI Aditiva (`run_ui: true`, cero Playwright)

1. **Cero cambios en producción bajo `resources/js/**`:**
   - No modificar `AppLayout.tsx`, `Conversations/Index.tsx`, `Inboxes/Index.tsx`, `lib/realtime.ts` ni crear `resources/js/i18n/` todavía (eso pertenece a **Sprint 2B-2B**).
2. **Pruebas UI en `vitest` + `jsdom`:**
   - Verificar que `Conversations/Index.tsx` e `Inboxes/Index.tsx` renderizan limpiamente con los nuevos props aditivos (`locale`, `supported_locales`, `inboxes[].open_count`, `ai_turn_traces[].retrieved_chunks[].item_title`, `messages[].system_event`, `messages[].system_params`).
   - Confirmar `npm run check` (`vp check`) en **`exit 0` (`0 errors`, `0 warnings`)** y `npx vitest run` en `exit 0` sin errores de consola.

---

## 7. Criterios de Aceptación Binarios (Definition of Done)

### 7.1. Gate Automático (Pasa / Falla)
1. **Migración `000200` y localización backend:**
   - [ ] `make migrate` aplica `000200` limpiamente sobre `000190` y en BD nueva; **19/19 tablas tenant-scoped** mantienen `ENABLE + FORCE ROW LEVEL SECURITY`, **0 FKs simples indebidas**, **0 `SECURITY DEFINER`**.
   - [ ] `APP_LOCALE=es` documentado en `.env.example`; shared `PageProps` expone `locale` y `supported_locales` respetando estrictamente la precedencia `user.locale → tenant.default_locale → APP_LOCALE ('es')` tanto en respuestas autenticadas como SSR.
   - [ ] `POST /locale` persiste `'es'` o `'en'` en `users.locale` y rechaza valores inválidos con HTTP `422`.
2. **Códigos `system_event` en notas de sistema:**
   - [ ] Todas las notas internas del sistema (`inactivity_abandoned`, `reopen_human_to_bot`, `human_takeover`, `return_to_ai`, `agent_assigned`, `jev_handoff`, `media_policy_handoff`, `ai_fallback_handoff`) persisten `system_event` y `system_params` sanitizados en `messages.channel_metadata` preservando `body`.
   - [ ] `GET /conversations/{uuid}` proyecta `system_event` y `system_params` de forma segura en `MessageProp` sin exponer `BIGINT`, secretos ni `channel_metadata` crudo.
3. **Cierre de las 3 micro-brechas del Paso 0:**
   - [ ] `ai_turn_traces[].retrieved_chunks` incluye `item_title` resuelto en una sola consulta agrupada bajo RLS (con fallback determinístico si el ítem fue eliminado) y verificado contra aislamiento `KOIOSOFT` ↔ `DEMO Tenant`.
   - [ ] `inboxes` en `GET /conversations` incluye `open_count` exacto por inbox bajo RLS (`0` cuando no hay abiertas).
   - [ ] `POST /conversations/{uuid}/assign` reasigna a un agente `kind = 'human'` activo del mismo tenant, pausa IA preservando `ai_pause_reason` previo, resetea `unread_count = 0`, crea nota con `system_event = "agent_assigned"`, emite post-COMMIT vía `ws.Broadcaster` y rechaza agentes de otro tenant, inactivos o `kind = 'ai'` con `422`/`404`.
   - [ ] `POST /presence/availability` actualiza `online` / `away` / `offline`, emite `.availability.updated` vía `ws.Broadcaster` post-COMMIT, rechaza valores inválidos con `422`, y `POST /presence/heartbeat` **no** sobrescribe `away` a `online`.
4. **Invariantes y UI (`run_ui: true`, cero Playwright):**
   - [ ] `git grep -n 'ws.Publish' -- '*.go' ':!ws/*' ':!*_test.go'` → **0 resultados**.
   - [ ] `git diff --name-only -- resources/js/` confirma **0 cambios en archivos de producción** bajo `resources/js/**`.
   - [ ] `run_ui: true` en `.sdd/plans/FEATURE.md`; pruebas UI ejecutadas únicamente en **`npx vitest run` (`jsdom`)**.
5. **Suites completas:**
   - [ ] `go build ./...`, `go vet ./...`, `make test` → **`exit 0`**, 0 FAIL, 0 SKIP.
   - [ ] `env -i PATH="$PATH" HOME="$HOME" DATABASE_URL="$DB_TEST_URL" go test -count=1 ./...` → **`exit 0`**, 0 FAIL, 0 SKIP.
   - [ ] `DATABASE_URL="$DB_TEST_URL" go test -race ./ws/... ./services/... ./jobs/... ./handlers/...` → **`exit 0`**.
   - [ ] `npm run types:check`, `npm run check` (`0 errors`, `0 warnings`), `npm run build`, `npm run build:ssr`, `npx vitest run` → **`exit 0`**.

### 7.2. Handoff Local al Cierre
1. Variable `APP_LOCALE=es` añadida a `.env.example` y migración `000200` aplicada en `krm_desk` vía `make migrate`.
2. Resumen exacto de contratos listos para **Sprint 2B-2B (`PR-7`)**:
   - Shared `PageProps`: `locale`, `supported_locales`, `membership.availability`.
   - Endpoints: `POST /locale`, `POST /presence/availability`, `POST /conversations/{uuid}/assign`.
   - Props aditivos: `inboxes[].open_count`, `ai_turn_traces[].retrieved_chunks[].item_title`, `messages[].system_event`, `messages[].system_params`.
3. Salida de los comandos de verificación del punto 7.1.5.

---

## 8. Fuera de Alcance (NO implementar en este Micro-Ciclo)
- **Sprint 2B-2B (`PR-7`, siguiente ciclo):** Diccionarios `resources/js/i18n/` (`es.ts` + `en.ts` + helper `t()`), selector visual de idioma/disponibilidad en `AppLayout`, y refactor modular de `Conversations/Index.tsx` según las 7 capturas de Stitch.
- **Categoría editable por conversación:** Descartada (se muestra en solo lectura desde `inboxes.category`).
- **Traductor backend de validadores del framework:** Fuera de alcance v1.
- **Playwright / Cypress / Puppeteer:** Prohibidos.