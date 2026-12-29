# REQUERIMIENTO SDD: CICLO B — PUERTO BROADCASTER, CIERRE RESIDUAL PR-1 Y GATE CI FRONTEND (KRM-DESK)

## 1. Objetivo y Línea Base Real (Post Sprint 2B-3 — 29 Dic 2026)
Ejecutar el bloque acotado de fronteras hexagonales ligeras e higiene de CI sobre la línea base cerrada y auditada en vivo de **Sprint 2B-3 (`FEATURE-2026-12-27-172016`)**, dejando el puerto `ws.Broadcaster` listo para los emisores de `automation` y el 100% de los gates en verde antes de entrar a **Sprint 2B-2**:

- **Línea base verificada:**
  - **Esquema BD:** última migración `2024_01_01_000180_add_ai_models_timeout_ms_check.go` (sobre `000170` Knowledge Base + `pgvector` y `000160` FKs compuestas).
  - **Aislamiento:** **19/19 tablas tenant-scoped** con `ENABLE + FORCE ROW LEVEL SECURITY` (descubiertas dinámicamente en `tests/feature/ai_rls_test.go`), 0 FKs simples indebidas, 0 funciones `SECURITY DEFINER`, `krm_app` con privilegios mínimos (`NOSUPERUSER`, `NOCREATEDB`, `NOCREATEROLE`, `NOBYPASSRLS`, sin `CREATE` en `public`).
  - **Suites en verde:** `go build ./...`, `go vet ./...`, `make test`, `env -i PATH HOME DATABASE_URL=$DB_TEST_URL go test -count=1 ./...` (`1.257` pruebas en `13/13` paquetes, 0 fallos, 0 omitidas), `npm run types:check`, `npm run build`, `npm run build:ssr` y `npx vitest run` (`4` archivos / `19` tests).
  - **Único gate en rojo (`exit 1`):** `npm run check` (`vp check`) por los **8 warnings preexistentes** (`FU-1`) en `resources/js/pages/Conversations/Index.pagination-errors.test.tsx`.

### Alcance exacto (3 bloques + `run_ui: true`)
1. **Bloque 1 — Puerto `ws.Broadcaster` sobre `ws/broadcast.go` (`ADR PR-3`):** Interfaz `ws.Broadcaster` + adaptador `ReverbBroadcaster` + `RecordingBroadcaster` thread-safe + desacoplamiento de `jobs/` y `handlers/`, preservando intactos los contratos Reverb, la disciplina post-COMMIT, `ws/broadcast_test.go` y la integración RAG de `ProcessAITurnJob`.
2. **Bloque 2 — Cierre residual de `ADR PR-1` (`models/inbox.go` / `inbox/channel_driver.go`):** Eliminación de comparaciones ad-hoc de literales de canal en `models/inbox.go` (y helpers duplicados en `models/` o `handlers/inboxes/`) hacia una única fuente de reglas coherente con `inbox/channel_driver.go`, **sin crear ciclos de importación `models` ↔ `inbox`**.
3. **Bloque 3 — Cierre de `FU-1` (`npm run check` → `exit 0`) + Regresión UI (`run_ui: true`):** Resolución limpia de los 8 warnings en `Index.pagination-errors.test.tsx` y validación de regresión UI exclusivamente sobre `vitest` + `jsdom` (cero Playwright, cero cambios de producción en `resources/js/**`).

---

## 2. Guardrails e Invariantes de Arquitectura (`.sdd/core/`)

- **Clean Room / AGPLv3:** Código 100% propio. Quedan estrictamente excluidos `.reversa/`, `_reversa_sdd/` y `_reversa_docs/`.
- **Framework Truth (`go.laravel.com v0.4.0`):** Consultar `.agents/skills/` (`writing-laravel-go-apps`, `queues-and-workflows`, `testing-laravel-go-apps`, `inertia-frontend`) antes de planificar.
- **Cero cambios de esquema BD:** Este ciclo NO agrega migraciones sobre `000180` ni modifica tablas, políticas RLS, FKs compuestas, índices ni seeders. Las **19/19 tablas tenant-scoped** mantienen `ENABLE + FORCE ROW LEVEL SECURITY` intactas.
- **Preservación estricta de contratos en tiempo real y HTTP:**
  - Canales Reverb inalterados: `tenant.{tenant_uuid}.inboxes` y `tenant.{tenant_uuid}.conversation.{conversation_uuid}`.
  - Eventos Reverb inalterados: `.inbox.updated`, `.conversation.created`, `.conversation.updated`, `.conversation.assigned`, `.message.received`, `.message.sent`, `.availability.updated`, `.internal_note.created`, `.attachment.updated`, `.conversation.typing`.
  - Payloads JSON/Inertia en `snake_case`; prohibido exponer `id` (`BIGINT`), `agent_id`, `user_id`, `default_ai_agent_id`, `encrypted_config`, `encrypted_api_key`, `webhook_secret`, vectores/embeddings crudos ni rutas privadas de disco.
- **Invariante post-COMMIT y garantías de 2B-3:**
  - Toda publicación vía `ws.Broadcaster` DEBE ejecutarse estrictamente **después** del `COMMIT` de PostgreSQL; nunca dentro de una transacción abierta ni silenciando despachos críticos de cola dentro de `db.AfterCommit` (`go.laravel.com/db/tx.go` descarta errores en callbacks de `AfterCommit`).
  - Al cablear `ws.Broadcaster` en `jobs/process_ai_turn_job.go`, mantener intactas todas las garantías de `KnowledgeRetriever`, la reutilización del puntero `Knowledge` en reintentos JEV, la telemetría RAG (`ai_turn_logs`) y la disciplina sin tx abierta durante HTTP.
- **Testing y UI (`run_ui: true` obligatorio, cero Playwright):**
  - Mantener `run_ui: true` en `.sdd/plans/FEATURE.md`.
  - Todas las pruebas UI corren exclusivamente sobre **`npx vitest run` (`jsdom`)**. Prohibido instalar o invocar Playwright, Cypress, Puppeteer o navegadores headless.
  - **Cero modificaciones en archivos de producción bajo `resources/js/**`** (solo tests `*.test.ts(x)`), salvo que una prueba revele un bug real de contrato.
  - Tests 100% offline; prohibido `FlushDB` en Redis DB 0.
- **Regla de cierre (aprendida de la auditoría de 2B-3):**
  - Prohibido declarar el ciclo cerrado con "0 pendientes" sin haber ejecutado **realmente por CLI** todos los comandos del Handoff Local y verificado `exit 0` en cada uno (incluido `npm run check` y `go test -race`).
- **Granularidad SDD:** Agrupar ediciones por paquete/archivo para evitar micro-tareas y ciclos excesivos de revisión.

---

## 3. Bloque 1 — Puerto `ws.Broadcaster` sobre `ws/broadcast.go` (`ADR PR-3`)

1. **Definición de la interfaz `ws.Broadcaster` (`ws/broadcaster.go` o `ws/broadcast.go`):**
   - Inspeccionar todos los publishers de dominio existentes en `ws/broadcast.go` (alineados con `docs/architecture/contracts/realtime-events.md` y el estado actualizado en 2B-3 en `ws/broadcast_test.go`).
   - Definir `type Broadcaster interface` con métodos tipados 1:1 para cada publicación de dominio, preservando exactamente los nombres de canales, nombres de eventos y estructuras de payload JSON `snake_case` actuales.
2. **Adaptador por defecto `ReverbBroadcaster`:**
   - Implementar `ReverbBroadcaster` delegando al mecanismo actual de emisión sobre Reverb (verificado en compilación `var _ Broadcaster = (*ReverbBroadcaster)(nil)`).
   - Exponer constructor limpio (`NewReverbBroadcaster()`) y un proveedor por defecto libre de *data races* (sin mutación no sincronizada de variables globales bajo `go test -race`).
   - Mantener los helpers `Publish*` actuales únicamente si delegan limpiamente o migrar todos los call-sites internos al puerto `ws.Broadcaster` de forma coherente y sin duplicación de lógica de serialización.
3. **Desacoplamiento de `jobs/` y `handlers/`:**
   - Cablear los emisores de `jobs/` (`process_ai_turn_job.go`, `process_incoming_message.go`, `send_outgoing_message.go`, `download_whatsapp_media.go`, `process_whatsapp_status.go`, `check_agent_offline.go` en cada punto donde emitan eventos) para publicar mediante `ws.Broadcaster` inyectable (con fallback seguro a `ReverbBroadcaster` en runtime y helper de inyección seguro en tests, siguiendo el patrón ya usado en `jobs/export_test.go` para `KnowledgeRetriever`/`LLMRegistry`, protegido contra *data races*).
   - Cablear los emisores de `handlers/` (`handlers/conversations/`, `handlers/inboxes/`, `handlers/presence/`) para recibir/resolver `ws.Broadcaster` inyectable con fallback seguro al adaptador Reverb por defecto.
   - Mantener intacta la lógica transaccional y post-COMMIT existente en cada job y handler (incluyendo `ProcessAITurnJob` con RAG y `ProcessIncomingMessageJob` con WhatsApp).
4. **Doble de prueba reutilizable `RecordingBroadcaster` y tests:**
   - Implementar `RecordingBroadcaster` (en `ws/` o `ws/recording_broadcaster.go`) protegido con `sync.Mutex`, capaz de registrar todos los eventos emitidos (canal/tipo/payload), consultarlos de forma segura en tests concurrentes y opcionalmente inyectar errores controlados para probar manejo de fallos de broadcast.
   - Preservar y ampliar `ws/broadcast_test.go` (respetando todas las aserciones agregadas en 2B-3) para verificar:
     - Equivalencia exacta de canales, eventos y payloads `snake_case` de `ReverbBroadcaster` (sin `BIGINT`, secretos ni datos internos de Knowledge/RAG).
     - Seguridad concurrente de `RecordingBroadcaster` y `ReverbBroadcaster` bajo `go test -race`.
     - Tests en `jobs/` (incluyendo `ProcessAITurnJob` y al menos otro job emisor como `ProcessIncomingMessageJob` o `SendOutgoingMessageJob`) y `handlers/` confirmando emisión esperada contra un `RecordingBroadcaster` inyectado, 100% offline y post-COMMIT.

---

## 4. Bloque 2 — Cierre Residual de `ADR PR-1` (`models/inbox.go` / `inbox/channel_driver.go`)

1. **Fuente única de reglas/capacidades de canal sin ciclos de importación:**
   - Inspeccionar las comparaciones literales ad-hoc de canal en `models/inbox.go` (como las verificaciones directas de `"whatsapp"` y equivalentes) y cualquier helper duplicado en `models/` o `handlers/inboxes/`.
   - Inspeccionar el grafo real de imports entre `models/` e `inbox/`:
     - Dado que `inbox/` ya importa `models/` (o viceversa), **está prohibido introducir un ciclo `models` ↔ `inbox`**.
     - Centralizar las constantes y metadatos/capacidades declarativas de canal (los 5 canales soportados: `email`, `livechat`, `whatsapp`, `meta`, `mercadolibre`, exposición de `webhook_url`, etc.) en un único punto de verdad (ya sea en un archivo dedicado dentro del paquete hoja actual `models/` consumido por `inbox/channel_driver.go`, o en un subpaquete hoja sin dependencias de `models` ni `inbox` importado por ambos), de modo que `models/inbox.go`, `handlers/inboxes/` e `inbox/channel_driver.go` lean exactamente la misma definición.
2. **Frontera limpia con el protocolo Meta Cloud API:**
   - **No** tocar los literales `"whatsapp"` en `inbox/whatsapp.go` que corresponden a campos de protocolo de Meta (`messaging_product`, payloads JSON de webhook/Graph API).
3. **Preservación exacta del contrato externo:**
   - `webhook_url` sigue generándose y exponiéndose únicamente para canales habilitados (`whatsapp`).
   - `has_secret`, validación de canales permitidos, soft-delete (`deleted_at`) y redacción de `encrypted_config`, `webhook_secret` y `default_ai_agent_id` permanecen 100% sin cambios.
4. **Tests unitarios y de coherencia:**
   - Verificar en `models/` e `inbox/` que la lista de los 5 canales válidos y las capacidades declarativas (como `webhook_url` solo en `whatsapp`) coinciden 1:1 entre `models/inbox.go` e `inbox/channel_driver.go`, sin regresiones en `handlers/inboxes/`.

---

## 5. Bloque 3 — Cierre de `FU-1` (`npm run check` → `exit 0`) y Regresión UI (`run_ui: true`)

1. **Resolución de los 8 warnings en `resources/js/pages/Conversations/Index.pagination-errors.test.tsx`:**
   - Corregir los 8 warnings preexistentes (`typescript(unbound-method)` y `typescript(no-base-to-string)`) sobre `vi.mocked(router.get)` / `vi.mocked(router.visit)` usando tipado/wrapper limpio (p. ej., anotación/helper tipado del mock sin referencias unbound ni coerción implícita a string).
   - **Prohibido** desactivar reglas globalmente en configuración de linter, borrar casos de prueba o debilitar aserciones existentes (las 11 pruebas del archivo deben seguir ejecutándose y pasando).
   - Confirmar que `npm run check` (`vp check`) sobre todo el repositorio termina con **`exit 0`, `0 errors` y `0 warnings`**.
2. **Validación UI automatizada (`run_ui: true`, exclusivamente `vitest` + `jsdom`, cero Playwright):**
   - Mantener en verde los 4 archivos de Vitest existentes (`19+` tests, incluidos `Inboxes/Index.hardening-regression.test.tsx` y `Conversations/Index.hardening-regression.test.tsx`).
   - Verificar en `vitest` + `jsdom` (ampliando o añadiendo pruebas focalizadas en `*.test.ts(x)` con `0 errors` y `0 warnings` en `vp check`) que:
     - `Inboxes/Index.tsx` sigue renderizando limpiamente el contrato de `Inbox` (`webhook_url` solo para `whatsapp`, `has_secret`, cero secretos ni `BIGINT`) tras el cierre de `PR-1`.
     - `Conversations/Index.tsx` y `resources/js/lib/realtime.ts` suscriben y procesan sin errores de consola los eventos publicados vía `ws.Broadcaster` (`.message.received`, `.message.sent`, `.internal_note.created`, `.conversation.updated`, `.conversation.assigned`, `.inbox.updated`).
   - Complementar con las pruebas de contrato Inertia/HTTP en Go (`make test`) confirmando ausencia de fugas en `/inboxes` y `/conversations`.

---

## 6. Criterios de Aceptación Binarios (Definition of Done)

### 6.1. Gate Automático (Pasa / Falla)
1. **Puerto `ws.Broadcaster` (`ADR PR-3`):**
   - [ ] Existe la interfaz `ws.Broadcaster` implementada por `ReverbBroadcaster` (verificada en compilación) cubriendo todos los publishers de dominio de `ws/broadcast.go`.
   - [ ] Los emisores de `jobs/` (incluido `process_ai_turn_job.go`) y `handlers/` emiten a través de `ws.Broadcaster` inyectable, preservando estrictamente la ejecución post-COMMIT y todas las garantías RAG/telemetría de 2B-3.
   - [ ] Existe `RecordingBroadcaster` thread-safe (`sync.Mutex`) reutilizable en tests; `ws/broadcast_test.go` y los tests de `jobs/`/`handlers/` verifican canales, nombres de eventos y payloads `snake_case` sin `BIGINT`, secretos ni fugas de Knowledge/RAG.
2. **Cierre residual `ADR PR-1`:**
   - [ ] Eliminadas las comparaciones ad-hoc duplicadas de canal en `models/inbox.go` (y helpers duplicados en `models/`/`handlers/inboxes/`), centralizadas en una sola fuente coherente con `inbox/channel_driver.go` sin ciclos de importación (`go build ./...` limpio).
   - [ ] Literales de protocolo en `inbox/whatsapp.go` intactos; contratos de `/inboxes` y `/conversations` sin cambios ni fugas.
3. **Gate CI Frontend (`FU-1`) y Regresión UI (`run_ui: true`):**
   - [ ] `npm run check` (`vp check`) finaliza con **`exit 0` (`0 errors`, `0 warnings`)** en todo el repositorio (los 8 warnings de `Index.pagination-errors.test.tsx` resueltos sin borrar ni debilitar pruebas).
   - [ ] `run_ui: true` en `.sdd/plans/FEATURE.md`, ejecutado únicamente con **`npx vitest run` (`jsdom`)** (cero Playwright/Cypress/Puppeteer) cubriendo `Inboxes/Index.tsx`, `Conversations/Index.tsx` y `resources/js/lib/realtime.ts`.
   - [ ] `git diff --name-only -- resources/js/` confirma **0 cambios en archivos de producción** bajo `resources/js/**` (solo `*.test.ts(x)`).
4. **Integridad de BD y Suites Completas:**
   - [ ] **0 migraciones nuevas** sobre `2024_01_01_000180_add_ai_models_timeout_ms_check.go`; **19/19 tablas tenant-scoped** mantienen `ENABLE + FORCE ROW LEVEL SECURITY` (verificado por `tests/feature/ai_rls_test.go`).
   - [ ] `go build ./...` → **`exit 0`**.
   - [ ] `go vet ./...` → **`exit 0`**.
   - [ ] `make test` → **`exit 0`**, 0 FAIL, 0 SKIP (sin pérdida de cobertura sobre la línea base de `1.257` pruebas).
   - [ ] `env -i PATH HOME DATABASE_URL=$DB_TEST_URL go test -count=1 ./...` → **`exit 0`**, 0 FAIL, 0 SKIP.
   - [ ] `go test -race ./ws/... ./inbox/... ./models/... ./jobs/... ./handlers/...` → **`exit 0`**.
   - [ ] `npm run types:check`, `npm run check`, `npm run build`, `npm run build:ssr`, `npx vitest run` → **`exit 0`** todos.

### 6.2. Handoff Local Obligatorio al Cierre (Verificación Real por CLI)
Antes de declarar el ciclo cerrado con "0 pendientes", ejecutar **realmente por CLI** y reportar la salida/estado real de:
1. **Backend Go:**
   - `go build ./...`
   - `go vet ./...`
   - `make test`
   - `env -i PATH HOME DATABASE_URL=$DB_TEST_URL go test -count=1 ./...`
   - `go test -race ./ws/... ./inbox/... ./models/... ./jobs/... ./handlers/...`
2. **Frontend / CI Gate:**
   - `npm run types:check`
   - `npm run check` *(confirmando explícitamente `exit 0`, `0 errors`, `0 warnings`)*
   - `npm run build`
   - `npm run build:ssr`
   - `npx vitest run`
3. **Referencia para Sprint 2B-2:**
   - Firma final de `ws.Broadcaster`, patrón de inyección en `jobs/` y `handlers/`, y ejemplo breve de uso de `RecordingBroadcaster` para que `automation`, `E6` y el reconciliador post-COMMIT en **Sprint 2B-2** nazcan desacoplados desde el día 1.
   - Confirmación explícita de 0 migraciones nuevas sobre `000180` y 0 cambios en componentes de producción React.

---

## 7. Fuera de Alcance (NO implementar en Ciclo B)
- **`ADR PR-2` (`application/ProcessInboundMessage`):** Diferido post-dogfooding por riesgo de regresión sobre el flujo transaccional de WhatsApp.
- **Sprint 2B-2 (siguiente ciclo):** Motor `automation` core (inactividad `abandoned`, rebote Human-to-Bot), recuperación `E6`, reconciliador periódico post-COMMIT sobre `ai_turn_logs`, y `PR-7` (refactor modular de `Conversations/Index.tsx` + control 1 clic Humano/IA + trazas).
- **Sprint 3+:** `PR-8` (`Inboxes/Index.tsx` + refactor `lib/realtime.ts`), canales Meta (IG/FB) y MercadoLibre, `KRM-Desk/Widget`, RBAC y CRUD visual de IA/Knowledge.
- **Descartados definitivamente:** `PR-5` (`contact_resolver` sin ORM), `PR-6` (mover `TenantContext`/`local_media_storage` a `infra/`) y Playwright/Cypress/Puppeteer.