# FOLLOW_UP — Sprint 2A (Webhooks, WhatsApp Real y Media)

**Origen:** Cierre del ciclo `FEATURE-2026-12-25-134150` (hardening de WhatsApp). Sustituye a la auditoría de `FEATURE-2026-12-24-191247`.
**Estado:** Los ítems de **Prioridad 1** y **Prioridad 2** de la auditoría anterior están **resueltos** en este ciclo (ver "Resuelto en este ciclo"). Lo que queda abierto son contratos menores, frontend diferido y deuda de cobertura de tests.

---

## Resuelto en este ciclo (`FEATURE-2026-12-25-134150`)

| Ítem previo | TASK | Estado |
|---|---|---|
| `S1` — validar `phone_number_id` / WABA contra la inbox receptora | TASK004 | ✅ `entryMatchesInbox` / `changeMatchesInbox` en `normalizeWhatsAppPayload` |
| `S2` — restringir `channel_metadata` del cliente | TASK006, TASK007 | ✅ `stripReservedMetadata` en ambas fronteras; fallbacks `to`/`wa_id` eliminados de `resolveWhatsAppRecipient` |
| `S3` — endurecer allowlist de medios (SSRF) | TASK001 | ✅ producción exige HTTPS/443; rechaza privadas, link-local, loopback (gate también en `ValidateURL`) |
| `S4` — no enviar `Authorization: Bearer` en redirecciones | TASK002 | ✅ `Authorization` eliminado al cambiar hostname o puerto efectivo; cada hop revalidado |
| `E1` — no responder `202` cuando falla el dispatch | TASK005 | ✅ dispatch fuera de `AfterCommit`; `web.Fail` → 500 |
| `E2` — usar `detectedMIME` como fuente única | TASK003 | ✅ bloque de sobrescritura eliminado |
| `E3` — limpiar archivo cuando `affected == 0` | TASK010 | ✅ borrado con `context.WithoutCancel` |
| `E4` — `external_media_id` repetido sin abortar la tx | TASK011 | ✅ `ON CONFLICT DO NOTHING RETURNING` |
| `E7` — fijar `InteractionType` en `POST /conversations` | TASK008 | ✅ `interactionTypeForChannel` |
| `E8` / `E10` / `E11` — checks de estado | TASK009, TASK013 | ✅ `is_active`/`deleted_at`; `direction = outbound` + inbox; guard de `failed` repetido |
| `E9` — acotar `resolveInboundEventTime` | TASK012 | ✅ clamp inclusivo `[now-24h, now]` |
| `E5` — dedup sin `wamid` | TASK011 | ✅ documentado: la garantía de idempotencia solo aplica con `wamid` |
| `last_error` en `MessageProp` | TASK014 | ✅ `sanitizeLastError` en ambas superficies |
| `phone_number_id` vacío en `MergeWhatsAppConfig` | TASK016 | ✅ patrón `Present` → 422 en vez de preservar |
| `PaginationLink.page` → `page: null` en gaps | TASK017 | ✅ `conversationPaginationProp` (app-side; el framework no es parcheable) |
| `key={conversation.uuid}` en `<MessageComposer>` | TASK018 | ✅ |
| `INT003` / `INT005` / `INT008` / `INT010` — cobertura E2E | INT001–INT010 | ✅ escritos y verdes |
| Defensa en profundidad en JOINs | TASK015 | ✅ tenant en las cláusulas `ON` |

**Sigue diferido (no se tocó en este ciclo):** `E6` (recuperación de mensajes atascados en `processing` — Sprint 2B, junto al scheduler de `automation`), y el resto de **Prioridad 4 (Frontend)** del listado original.

---

## Prioridad 1 — Cobertura de tests (deuda nueva de este ciclo)

### 1. Aserciones vacuas en UIT002 (mitad de paginación) — `REQUIRES_CORRECTION`
- **Ubicación:** `resources/js/pages/Conversations/Index.pagination-errors.test.tsx` (suite de 12 tests, vitest+jsdom).
- **Problema:** tres aserciones no discriminan:
  1. El test "server link contract" alimenta su propio espejo escrito a mano (`buildServerLinks()`, que reproduce la regla gap/disabled → `page: null`) y asierta lo que ese espejo produjo — **sin intervención del servidor**. No puede detectar un `conversationPaginationProp` revertido.
  2. El loop "ningún control renderizado corresponde a un link de página nula" cruza el espejo contra el DOM, que está vacío porque la página no renderiza el array `links` — nunca falla.
  3. El tercero no es falso, pero es solo una tolerance-claim.
- **Acción:** reemplazar el espejo por una aserción que pase por el handler real (o por `conversationPaginationProp` directamente), de modo que el test falle si TASK017 se revierte. Mientras tanto la cobertura real de TASK017 es `handlers/conversations/index_test.go` (5 subtests) e INT010 (376 conversaciones / 16 páginas, HTTP real).
- **Nota:** lo demás de UIT002 sí vale: la mitad de errores (sanitizado `last_error`), que `"..."` no esté en el DOM, que todo anchor con `page=` apunte a un entero válido, y que los clicks solo despachen `?page=4`/`?page=6`.

### 2. Falta test de regresión para el escenario exacto de ACK002
- **Ubicación:** `config/media_test.go`.
- **Problema:** no existe un test que construya una allowlist en test-mode, cambie `APP_ENV` a `production` y vuelva a llamar `ValidateURL` contra una IP insegura. El gate está aplicado y verificado por inspección, pero sin test de regresión.
- **Acción:** añadir el test negativo descrito.

### 3. Observaciones no bloqueantes de UIT001
- El stub de fetch se instala antes del render y su POST async de typing resuelve después de las aserciones — podría dar un promise rejection suelto en un runner más estricto.
- Los tests nunca avanzan el `setTimeout` de 3 s de typing-idle — timers pendientes al finalizar (benigno en jsdom; a tener en cuenta con fake timers en CI).
- `getByRole('textbox')` asume exactamente un textbox en la sección del composer — se cumple hoy.

---

## Prioridad 2 — Deuda técnica

### 4. `mediaTestModeEnabled()` lee el `APP_ENV` del proceso
- **Ubicación:** `config/media.go:511` — `os.Getenv("APP_ENV")`, no el `laravelconfig.Env` inyectado.
- **Problema:** correr `go test` con `APP_ENV=production` en el entorno del proceso hace fallar tres tests de relajación de loopback. Con el `.env` del repo (`APP_ENV=local`) la suite está verde.
- **Nota:** la decisión de usar el APP_ENV de proceso fue deliberada (producción y unset quedan estrictos). Impacto bajo: producción no puede activar test mode.
- **Acción (futuro):** pasar el `Env` resuelto a `ValidateURL` (o una variante que lo reciba) para atar la relajación al `APP_ENV` de la app, no al del proceso. No reabrir en este sprint.

### 5. Contradicción documental sobre `run_ui`
- **Ubicación:** `.sdd/inputs/REQUIREMENTS.md:60` vs `.sdd/instructions/FEATURE.md` (frontmatter) y `.sdd/config.json`.
- **Problema:** REQUIREMENTS.md dice `run_ui: false` y "no instalar Playwright ni vitest/jsdom"; la instruction y config.json dicen `run_ui: true`. El ciclo se cerró con `RUN_UI=true` por la instruction, y se instaló vitest+jsdom+@testing-library/react. Los dos documentos siguen en conflicto.
- **Acción:** decidir cuál manda y corregir el otro.

---

## Prioridad 3 — Contratos y consistencia de datos (heredado, no tocado)

- **`webhook_url` en `handlers/inboxes/index.go`:** omite o vacía `webhook_url` para canales que no tienen endpoint de webhook activo (hoy se emite para todos, aunque devuelven `404` fuera de `whatsapp`).
- **`messaging_window_expires_at` en eventos/broadcasts:** mantener consistencia para que el frontend distinga "sin cambios" de "limpiado (`null`)".
- **CHECK en BD para `attachments`:** considerar añadir `CHECK (status <> 'ready' OR storage_path <> '')` — explícitamente diferido (no crear migraciones en este ciclo).
- **Revalidación en `PUT /inboxes/{uuid}`:** cuando `config` se omite en un canal `whatsapp` sin cambio de canal, verificar que la configuración efectiva siga siendo válida.

---

## Prioridad 4 — Frontend (diferido a Sprint 2B)

- Limpiar `draft` y estado de envío al cambiar de hilo en `MessageComposer.tsx` (el `key` de TASK018 lo cubre por remount; falta el reset explícito).
- Evitar estado fantasma de `activeEditingInbox` al combinar edición con `preserveState` en `resources/js/pages/Inboxes/Index.tsx`.
- Asegurar que `nowMs` se mantenga actualizado para re-evaluar la expiración de ventana WhatsApp en `Conversations/Index.tsx`.
- Filtrar eventos de typing emitidos por el propio usuario.
- Añadir cleanup al `setTimeout` de `handleCopy` en `Inboxes/Index.tsx`.
- Evitar `v21.0` hardcodeado en el placeholder/copy de `Inboxes/Index.tsx`; diferenciar el copy del banner cuando la conversación nunca tuvo ventana vs. expiró.
- Revisar si `ws.PublishInboxUpdated` debe emitirse desde los handlers de `inboxes/` para alimentar `.inbox.updated` en tiempo real.
- Renderizar el array `links` de paginación en `Conversations/Index.tsx` (hoy solo usa `prev_page_url`/`next_page_url`); cuando se haga, UIT002 podrá asertar sobre los gaps reales.
