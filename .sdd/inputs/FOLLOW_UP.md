# FOLLOW_UP — Sprint 2A (Webhooks, WhatsApp Real y Media)

**Origen:** Auditoría post-cierre del ciclo `FEATURE-2026-12-24-191247` (`commit 9a3cb07`).
**Estado:** Ningún hallazgo bloqueante; los ítems de **Prioridad 1** y **Prioridad 2** deben resolverse antes de producción con múltiples tenants compartiendo Meta App.

---

## Prioridad 1 — Seguridad e integridad

### 1. Validar que `phone_number_id` / WABA pertenezcan a la inbox receptora (`S1`)
- **Ubicación:** `handlers/webhook/handler.go` (`normalizeWhatsAppPayload`, `resolveWhatsAppSigningSecret`).
- **Problema:** La firma HMAC solo acredita que el payload fue firmado con el `app_secret` compartido de la Meta App, pero `normalizeWhatsAppPayload` no compara `val.Metadata.PhoneNumberID` contra `cfg.PhoneNumberID` de la inbox resuelta. Si dos tenants/inboxes comparten `app_secret`, un evento firmado puede inyectarse en la inbox de otro tenant.
- **Acción:** Pasar `cfg.PhoneNumberID` (y `cfg.WABAID` cuando esté configurado) a `normalizeWhatsAppPayload` y descartar cualquier `change` / `entry` que no coincida con la inbox resuelta. Añadir tests de rechazo para `phone_number_id` distinto.

### 2. Restringir `channel_metadata` controlado por el cliente (`S2`)
- **Ubicación:** `handlers/conversations/messages.go`, `jobs/send_outgoing_message.go`, `jobs/process_whatsapp_status.go`.
- **Problema:** `messages.go` persiste `form.ChannelMetadata` sin filtrar; `send_outgoing_message.go` lo preserva; `process_whatsapp_status.go` lee `whatsapp_status` / `wa_status` de ahí para decidir la monotonía. Un agente que envíe `{"whatsapp_status":"delivered"}` puede hacer que se ignoren eventos `failed` reales posteriores.
- **Acción:** Rechazar o eliminar claves reservadas (`whatsapp_*`, `wa_*`) en `form.ChannelMetadata` (o aplicar allowlist explícita) en los handlers de creación de mensajes y conversaciones; no confiar en metadata del cliente como destinatario (`to` / `wa_id`).

### 3. Endurecer allowlist de medios contra SSRF (`S3`)
- **Ubicación:** `config/media.go` (`ValidateURL`, `normalizeAllowlistEntry`).
- **Problema:** `ValidateURL` no restringe el puerto y `normalizeAllowlistEntry` no bloquea IPs privadas o link-local (p. ej. `169.254.169.254`).
- **Acción:** Exigir puerto `443` para `https://` (permitir puerto arbitrario solo en loopback para tests) y rechazar IPs privadas, link-local y loopback fuera del modo de test.

### 4. No enviar `Authorization: Bearer` en descarga de media / redirecciones (`S4`)
- **Ubicación:** `inbox/whatsapp.go:629` (`downloadValidatedMedia`).
- **Problema:** Se adjunta `Authorization: Bearer <accessToken>` al GET del paso 2 (`lookaside.fbsbx.com` / `.fbsbx.com` / `.fbcdn.net` / `.whatsapp.net`) y puede reenviarse en redirecciones hacia subdominios o hosts permitidos.
- **Acción:** Omitir `Authorization` en el paso 2 si la URL es pre-firmada (o restringirlo estrictamente al host exacto de Meta requerido), y asegurar que nunca se reenvíe tras una redirección a otro host.

---

## Prioridad 2 — Robustez y consistencia

### 5. No responder `202` cuando falla `queue.Dispatch` en `AfterCommit` (`E1`)
- **Ubicación:** `handlers/webhook/handler.go:186-209`.
- **Problema:** `services.AfterCommit` / `db.Transaction` no devuelve el `AfterCommitError` al caller, por lo que si falla el `INSERT` en `jobs`, el endpoint igual responde `202 Accepted` y Meta no reintenta (pérdida de mensajes/estados).
- **Acción:** Despachar los jobs fuera de `AfterCommit` o capturar/verificar el error de encolado y responder `500` cuando falle el dispatch (el reintento de Meta es seguro gracias a la deduplicación por `wamid`). Reportar el conteo `queued` real.

### 6. Usar `detectedMIME` como fuente única en envío de media saliente (`E2`)
- **Ubicación:** `inbox/whatsapp.go:431-434`.
- **Problema:** Se sobrescribe `detectedMIME` (obtenido por magic bytes) con `att.MimeType` si este está en la allowlist.
- **Acción:** Eliminar la sobrescritura y usar exclusivamente `detectedMIME`.

### 7. Limpiar archivo en disco cuando `affected == 0` en descarga de media (`E3`)
- **Ubicación:** `jobs/download_whatsapp_media.go:156-158`.
- **Problema:** Si el `UPDATE ... WHERE status = 'pending'` afecta `0` filas después de haber guardado el archivo, el handler devuelve `nil` sin eliminar el archivo recién escrito (huérfano en disco).
- **Acción:** Invocar la limpieza del archivo guardado también cuando `affected == 0`.

### 8. Manejar `external_media_id` repetido sin abortar la transacción entrante (`E4`)
- **Ubicación:** `jobs/process_incoming_message.go:134`.
- **Problema:** `model.Create(txCtx, &att)` no maneja conflicto contra el índice único `(tenant_id, external_media_id)`, por lo que un `external_media_id` repetido revierte toda la transacción del mensaje entrante.
- **Acción:** Usar `ON CONFLICT (tenant_id, external_media_id) WHERE external_media_id IS NOT NULL DO NOTHING` y reutilizar la fila existente si aplica.

### 9. Recuperar mensajes atascados en `processing` (`E6`)
- **Ubicación:** `jobs/send_outgoing_message.go`.
- **Problema:** Si el worker muere o falla la persistencia tras enviar a Meta, el reintento ve `delivery_status != 'pending'` y devuelve `nil`, dejando el mensaje indefinidamente en `processing`.
- **Acción:** Incorporar lease/timeout sobre `processing` (o job de barrido periódico) para reencolar o marcar `failed` de forma segura.

### 10. Fijar `InteractionType` en `POST /conversations` (`E7`)
- **Ubicación:** `handlers/conversations/store.go:147-157`.
- **Problema:** No se asigna `conv.InteractionType`, por lo que conversaciones nuevas de canales `email` o `livechat` se guardan con el default `'direct_message'`.
- **Acción:** Derivar `InteractionType` a partir de `inb.Channel` (reutilizando la misma regla que `jobs/process_incoming_message.go`: `email -> email`, `livechat -> livechat`, otros -> `direct_message`).

### 11. Endurecer checks de estado en `process_whatsapp_status.go` y `messages.go` (`E8`, `E10`, `E11`)
- **`E8` (`handlers/conversations/messages.go`):** Filtrar `deleted_at IS NULL` e `is_active = TRUE` al validar la inbox del mensaje saliente para no aceptar mensajes en una inbox eliminada/inactiva.
- **`E10` (`jobs/process_whatsapp_status.go`):** Filtrar `direction = 'outbound'` (e `inbox_id` cuando venga informado) en el `WHERE` de búsqueda por `external_message_id` para evitar colisión con un mensaje `inbound`.
- **`E11` (`jobs/process_whatsapp_status.go:235-241`):** En `shouldApplyWhatsAppStatus`, cuando `incomingStatus == "failed"`, retornar `false` si `currentDeliveryStatus == models.MessageDeliveryStatusFailed`.

### 12. Acotar `resolveInboundEventTime` (`E9`)
- **Ubicación:** `jobs/process_incoming_message.go`.
- **Problema:** Un `timestamp` futuro en `ChannelMetadata` extiende `messaging_window_expires_at` más allá de `now + 24h`.
- **Acción:** Hacer clamp del timestamp entrante al rango `[now - 24h, now]`.

### 13. Deduplicar mensajes entrantes sin `wamid` cuando sea posible (`E5`)
- **Ubicación:** `jobs/process_incoming_message.go`.
- **Problema:** La idempotencia actual solo opera cuando `ExternalMessageID != nil`.
- **Acción:** Documentar la garantía explícita (solo con `wamid`) o añadir un identificador idempotente de evento para reintentos sin `wamid`.

---

## Prioridad 3 — Contratos y consistencia de datos

- **`last_error` en `MessageProp`:** Asegurar por contrato que nunca se expongan detalles internos en `handlers/conversations/index.go` y `messages.go`.
- **`webhook_url` en `handlers/inboxes/index.go`:** Omitir o vaciar `webhook_url` para canales que no tienen endpoint de webhook activo (hoy se emite para todos, aunque devuelven `404` fuera de `whatsapp`).
- **`messaging_window_expires_at` en eventos/broadcasts:** Mantener consistencia para que el frontend distinga "sin cambios" de "limpiado (`null`)".
- **CHECK en BD para `attachments`:** Considerar añadir `CHECK (status <> 'ready' OR storage_path <> '')` en una futura migración.
- **Revalidación en `PUT /inboxes/{uuid}`:** Cuando `config` se omite en un canal `whatsapp` sin cambio de canal, verificar que la configuración efectiva siga siendo válida si aplica.
- **`phone_number_id` vacío en `MergeWhatsAppConfig`:** Tratarlo como campo no-secreto (no preservarlo silenciosamente si se envía vacío explícito).
- **`PaginationLink.page`:** Asegurar que `gapLink` incluya `page: null` para coincidir con el tipo `number | null`.

---

## Prioridad 4 — Frontend

- Añadir `key={conversation.uuid}` en `<MessageComposer />` dentro de `resources/js/pages/Conversations/Index.tsx` para evitar que `draft` o `isSubmitting` persistan al cambiar de conversación.
- Limpiar `draft` y estado de envío al cambiar de hilo en `MessageComposer.tsx`.
- Evitar estado fantasma de `activeEditingInbox` al combinar edición con `preserveState` en `resources/js/pages/Inboxes/Index.tsx` (usar `uuid` en lugar de objeto cacheado o resetear al completar).
- Asegurar que `nowMs` se mantenga actualizado para re-evaluar la expiración de ventana WhatsApp en `Conversations/Index.tsx`.
- Filtrar eventos de typing emitidos por el propio usuario.
- Añadir cleanup al `setTimeout` de `handleCopy` en `Inboxes/Index.tsx`.
- Evitar `v21.0` hardcodeado en el placeholder/copy de `Inboxes/Index.tsx` y diferenciar el copy del banner cuando la conversación WhatsApp nunca tuvo ventana vs. expiró.
- Revisar si `ws.PublishInboxUpdated` debe emitirse desde los handlers de `inboxes/` para alimentar `.inbox.updated` en tiempo real.

---

## Prioridad 5 — Cobertura de tests faltante

- **`INT003` (Redis session keys):** Añadir aserción explícita verificando que requests `GET`/`POST /webhooks/...` con `SESSION_DRIVER=redis` no crean claves de sesión en Redis.
- **`INT005` (E2E entrante):** Crear `tests/feature/whatsapp_messaging_test.go` cubriendo webhook firmado -> cola Redis aislada -> worker -> descarga `httptest.Server` -> adjunto `ready` en BD y disco.
- **`INT008` (E2E saliente + estados):** Cubrir en `tests/feature/whatsapp_messaging_test.go` envío real de texto/media contra `httptest.Server`, persistencia de `wamid`, estados fuera de orden y bloqueo por ventana expirada.
- **`INT010` (Aislamiento `KOIOSOFT` ↔ `DEMO Tenant`):** Añadir prueba feature que use explícitamente los dos tenants semilla (`KOIOSOFT` y `DEMO Tenant`) verificando aislamiento de eventos, mensajes, adjuntos y colas.
- **Defensa en profundidad en queries:** Revisar JOINs en `handlers/conversations/index.go` para incluir `tenant_id` en las cláusulas `ON` cuando sea apropiado.
