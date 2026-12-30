# Eventos en Tiempo Real (Reverb) — KRM-Desk

> **Última actualización:** 2026-12-30 (post-Sprint 2B-2A). Verificado contra `ws/broadcaster.go`, `ws/broadcast.go` y `resources/js/lib/realtime.ts`.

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
| `EventConversationAssigned` | `.conversation.assigned` | `conversation` / `inboxes` | |
| `EventMessageReceived` | `.message.received` | `conversation` / `inboxes` | Incluye `unread_count` |
| `EventMessageSent` | `.message.sent` | `conversation` / `inboxes` | |
| `EventInternalNoteCreated` | `.internal_note.created` | `conversation` | |
| `EventAttachmentUpdated` | `.attachment.updated` | `conversation` | |
| `EventTyping` | `.conversation.typing` | `conversation` | |
| `EventAvailabilityUpdated` | `.availability.updated` | `inboxes` | |
