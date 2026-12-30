# Eventos en Tiempo Real (Reverb) — KRM-Desk

> **Última actualización:** 2026-12-30 (cierre `FEATURE-2026-12-30-120419`, sin cambios en `ws/`). Verificado contra `ws/broadcaster.go`, `ws/broadcast.go` y `resources/js/lib/realtime.ts`.

## 1. Puerto `ws.Broadcaster`
Toda publicación en tiempo real debe pasar por la interfaz tipada `ws.Broadcaster` (`ws/broadcaster.go`):
- **Producción:** `ws.ReverbBroadcaster` (valida que la transacción ya haya hecho `COMMIT` mediante `requireCommitted(ctx)` y valida segmentos de canal).
- **Tests:** `ws.RecordingBroadcaster`.

## 2. Canales privados
- `private-tenant.{tenant_uuid}.inboxes`
- `private-tenant.{tenant_uuid}.conversation.{conversation_uuid}`

## 3. Eventos registrados (`REALTIME_EVENTS` en `resources/js/lib/realtime.ts`)
| Constante Go | Evento Echo | Canal | Notas |
| --- | --- | --- | --- |
| `EventInboxUpdated` | `.inbox.updated` | `inboxes` | Sin IDs internos ni secretos |
| `EventConversationCreated` | `.conversation.created` | `conversation` / `inboxes` | |
| `EventConversationUpdated` | `.conversation.updated` | `conversation` / `inboxes` | Incluye `unread_count` |
| `EventConversationAssigned` | `.conversation.assigned` | `conversation` / `inboxes` | Emitido post-COMMIT por `POST /conversations/{uuid}/assign` junto con `.conversation.updated` e `.internal_note.created` (nunca en rollback) |
| `EventMessageReceived` | `.message.received` | `conversation` / `inboxes` | Incluye `unread_count` |
| `EventMessageSent` | `.message.sent` | `conversation` / `inboxes` | |
| `EventInternalNoteCreated` | `.internal_note.created` | `conversation` | Incluye nota `agent_assigned` emitida post-COMMIT por `assign` |
| `EventAttachmentUpdated` | `.attachment.updated` | `conversation` | |
| `EventTyping` | `.conversation.typing` | `conversation` | |
| `EventAvailabilityUpdated` | `.availability.updated` | `inboxes` | Emitido post-COMMIT por `POST /presence/availability` **solo ante cambio efectivo** de estado |
