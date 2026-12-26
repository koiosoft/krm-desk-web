# REQUERIMIENTO SDD: SPRINT 2A-HARDENING — CIERRE DE FOLLOW-UP (KRM-DESK)

## 1. Objetivo
Ejecutar un micro-ciclo de endurecimiento sobre el cierre de Sprint 2A (`FEATURE-2026-12-24-191247`, commit `9a3cb07`) tomando como fuente de entrada los hallazgos documentados en **`.sdd/inputs/FOLLOW_UP.md`**, resolviendo las brechas de seguridad multi-tenant, robustez del pipeline y cobertura E2E antes de iniciar el Sprint 2B, y difiriendo explícitamente los ajustes que corresponden al refactor de Sprint 2B.

---

## 2. Fuente de Entrada y Alcance Exacto sobre `.sdd/inputs/FOLLOW_UP.md`

Leer `.sdd/inputs/FOLLOW_UP.md` como referencia detallada de archivos, líneas y hallazgos, aplicando el siguiente recorte obligatorio:

### 2.1. Incluido — Prioridad 1 (Seguridad e integridad)
- **Ítem 1 (`S1`):** Validar `phone_number_id` (y `waba_id` cuando esté configurado) contra la inbox resuelta en `handlers/webhook/handler.go`, descartando `entry`/`change` que no coincidan. Añadir tests de rechazo.
- **Ítem 2 (`S2`):** Rechazar o filtrar claves reservadas (`whatsapp_*`, `wa_*`) en `form.ChannelMetadata` en handlers de creación de conversaciones y mensajes, y asegurar que nunca se confíe en metadata provista por el cliente como destinatario (`to` / `wa_id`).
- **Ítem 3 (`S3`):** Endurecer `config/media.go` (`ValidateURL`, `normalizeAllowlistEntry`) exigiendo puerto `443` para `https://` (permitiendo puerto arbitrario solo en loopback para tests) y rechazando IPs privadas, link-local y loopback fuera de modo test.
- **Ítem 4 (`S4` — CON AJUSTE OBLIGATORIO):** En Meta / WhatsApp Cloud API, la URL temporal del paso 2 (`lookaside.fbsbx.com`) normalmente **sí requiere** `Authorization: Bearer <accessToken>` en la petición inicial al host validado. Por lo tanto:
  - **NO eliminar** `Authorization: Bearer` de la petición inicial dirigida al host permitido de Meta.
  - **SÍ garantizar** en `CheckRedirect` (`inbox/whatsapp.go`) que el header `Authorization` **nunca se reenvíe** si ocurre una redirección hacia un host distinto (manteniendo además la revalidación de esquema, puerto y allowlist en cada salto). Añadir test unitario verificando que el token no se filtra en redirecciones cross-host.

### 2.2. Incluido — Prioridad 2 (Robustez y consistencia)
- **Ítem 5 (`E1`):** No responder `202 Accepted` si falla `queue.Dispatch` en `handlers/webhook/handler.go`; capturar/verificar el error de encolado, responder `500` para que Meta reintente y reportar el conteo `queued` real.
- **Ítem 6 (`E2`):** Usar exclusivamente `detectedMIME` (magic bytes) en envío de media saliente (`inbox/whatsapp.go`), eliminando la sobrescritura con `att.MimeType`.
- **Ítem 7 (`E3`):** Limpiar el archivo recién escrito en disco cuando `affected == 0` en `jobs/download_whatsapp_media.go`.
- **Ítem 8 (`E4`):** Manejar conflicto de `(tenant_id, external_media_id)` en `jobs/process_incoming_message.go` con `ON CONFLICT (tenant_id, external_media_id) WHERE external_media_id IS NOT NULL DO NOTHING` sin abortar la transacción del mensaje entrante.
- **Ítem 10 (`E7`):** Derivar y fijar `conv.InteractionType` a partir de `inb.Channel` en `handlers/conversations/store.go` (`email -> email`, `livechat -> livechat`, resto -> `direct_message`).
- **Ítem 11 (`E8`, `E10`, `E11`):**
  - `E8`: Validar `deleted_at IS NULL` e `is_active = TRUE` sobre la inbox en `handlers/conversations/messages.go`.
  - `E10`: Filtrar `direction = 'outbound'` (e `inbox_id` cuando esté disponible) al buscar por `external_message_id` en `jobs/process_whatsapp_status.go`.
  - `E11`: En `shouldApplyWhatsAppStatus`, si `incomingStatus == "failed"` y `currentDeliveryStatus == models.MessageDeliveryStatusFailed`, retornar `false`.
- **Ítem 12 (`E9`):** Hacer clamp de `resolveInboundEventTime` al rango `[now - 24h, now]` en `jobs/process_incoming_message.go`.
- **Ítem 13 (`E5` — solo documentación):** Dejar documentado en comentario/contrato del job que la deduplicación garantiza idempotencia cuando existe `external_message_id` (`wamid`).

### 2.3. Incluido — Prioridad 3 y Prioridad 4 (solo ajustes quirúrgicos sin migraciones)
- **De Prioridad 3:**
  - Asegurar sanitización estricta de `last_error` en `MessageProp` (`handlers/conversations/index.go` y `messages.go`).
  - Tratar `phone_number_id` vacío en `MergeWhatsAppConfig` como campo no-secreto (no preservarlo silenciosamente si se envía vacío explícito).
  - Asegurar `page: null` en `gapLink` para coincidir con `PaginationLink.page: number | null`.
- **De Prioridad 4:**
  - Añadir `key={conversation.uuid}` en `<MessageComposer />` dentro de `resources/js/pages/Conversations/Index.tsx` (evita fuga de borrador/estado al cambiar de conversación).

### 2.4. Incluido — Prioridad 5 (Cobertura de tests faltante)
- **`INT003`:** Añadir aserción explícita verificando que `GET`/`POST /webhooks/...` con `SESSION_DRIVER=redis` no crean claves de sesión en Redis.
- **`INT005` y `INT008`:** Crear `tests/feature/whatsapp_messaging_test.go` cubriendo de extremo a extremo (con `httptest.Server` y colas Redis aisladas):
  - Flujo entrante: webhook firmado -> cola -> worker -> descarga de media en 2 pasos -> adjunto `ready` en BD y disco privado.
  - Flujo saliente y estados: envío real de texto y media en 2 pasos contra `httptest.Server`, persistencia de `wamid`, estados fuera de orden (`sent`/`delivered`/`read`/`failed`) y bloqueo por ventana de 24h expirada (permitiendo `internal_note`).
- **`INT010`:** Añadir prueba feature verificando explícitamente aislamiento de eventos, mensajes, adjuntos y colas entre los dos tenants semilla (`KOIOSOFT` y `DEMO Tenant`).
- **Defensa en profundidad:** Revisar JOINs en `handlers/conversations/index.go` para incluir `tenant_id` en las cláusulas `ON` donde corresponda.

---

## 3. Fuera de Alcance (Diferido Explícitamente — NO implementar aquí)
- **NO crear nuevas migraciones de base de datos** en este ciclo (diferir el `CHECK (status <> 'ready' OR storage_path <> '')` de Prioridad 3).
- **Ítem 9 (`E6`):** Recuperación periódica de mensajes atascados en `processing` (se abordará junto al scheduler de `automation` en Sprint 2B).
- **Resto de Prioridad 3:** Omisión de `webhook_url` en canales sin webhook activo y cambios cosméticos de revalidación/eventos.
- **Resto de Prioridad 4 (Frontend):** Tick de `nowMs`, estado de `activeEditingInbox`, filtrado de typing propio, cleanup de `handleCopy`, copy de banner/placeholder y `ws.PublishInboxUpdated` (se abordarán dentro del refactor modular de `Conversations/Index.tsx` y mejoras UI de Sprint 2B).

---

## 4. Guardrails
- **Testing UI:** `run_ui: true` (vitest + jsdom + @testing-library/react instalados; alineado con `.sdd/instructions/FEATURE.md` y `.sdd/config.json`).
- **Aislamiento de tests:** Prohibido `FlushDB` sobre Redis DB 0. Todos los tests deben correr 100% offline usando `httptest.Server` y `t.TempDir()`.
- **RLS y secretos:** Mantener `krm_app` con `rolbypassrls = false` y no filtrar `id`, `agent_id`, `user_id`, `access_token`, `app_secret` ni `webhook_secret` en respuestas, logs, broadcasts ni `last_error`.
- **Limpieza de `FOLLOW_UP.md` al cierre:** Una vez completado y verificado el ciclo, actualizar `.sdd/inputs/FOLLOW_UP.md` removiendo los ítems resueltos y conservando únicamente los ítems diferidos de la sección 3 como insumos para Sprint 2B.

---

## 5. Criterios de Aceptación (Definition of Done)
1. Todos los ítems incluidos en la sección 2 (incluyendo el ajuste de `S4` sobre `CheckRedirect` sin romper el `Bearer` inicial a Meta) están implementados con tests unitarios y de integración que verifican explícitamente cada caso.
2. `tests/feature/whatsapp_messaging_test.go` cubre los flujos E2E entrante, saliente/estados y aislamiento `KOIOSOFT` ↔ `DEMO Tenant`, y `tests/feature/webhooks_test.go` verifica cero creación de sesiones en Redis.
3. No se introdujeron migraciones nuevas ni cambios fuera del alcance de la sección 2.
4. `go build ./...`, `go vet ./...`, `make test` (0 fallos), `npm run types:check`, `npm run check`, `npm run build` y `npm run build:ssr` terminan con código `0`.
5. `.sdd/inputs/FOLLOW_UP.md` queda actualizado reflejando únicamente los pendientes diferidos para Sprint 2B.