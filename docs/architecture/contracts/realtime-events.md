# Contratos en Tiempo Real (Reverb)

> **Fuentes:** `routes/channels.go`, `ws/authorization.go`, `ws/broadcast.go` y `resources/js/lib/realtime.ts`.
> Echo usa `namespace: false` y prefijo `.` en los nombres de evento.

| Canal | Tipo | Auth | Evento | Emisor Go | Payload TS | Listener React | Estado |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `tenant.{tenant_uuid}.inboxes` | privado | `ws.AuthorizeTenantInboxes` (`tenant_users` + `tenants.is_active`) | `.inbox.updated` | `ws/broadcast.go` | `InboxUpdatedEvent` | `subscribeTenantInboxes.onInboxUpdated` | `[IMPLEMENTED]` |
| `tenant.{tenant_uuid}.inboxes` | privado | `ws.AuthorizeTenantInboxes` | `.conversation.created` | `ws/broadcast.go` | `ConversationCreatedEvent` | `subscribeTenantInboxes.onConversationCreated` | `[IMPLEMENTED]` |
| `tenant.{tenant_uuid}.inboxes` | privado | `ws.AuthorizeTenantInboxes` | `.conversation.updated` | `ws/broadcast.go` | `ConversationUpdatedEvent` | `subscribeTenantInboxes.onConversationUpdated` | `[IMPLEMENTED]` |
| `tenant.{tenant_uuid}.inboxes` | privado | `ws.AuthorizeTenantInboxes` | `.conversation.assigned` | `ws/broadcast.go` | `ConversationAssignedEvent` | `subscribeTenantInboxes.onConversationAssigned` | `[IMPLEMENTED]` |
| `tenant.{tenant_uuid}.inboxes` | privado | `ws.AuthorizeTenantInboxes` | `.message.received` | `ws/broadcast.go` | `MessageReceivedEvent` | `subscribeTenantInboxes.onMessageReceived` | `[IMPLEMENTED]` |
| `tenant.{tenant_uuid}.inboxes` | privado | `ws.AuthorizeTenantInboxes` | `.message.sent` | `ws/broadcast.go` | `MessageSentEvent` | `subscribeTenantInboxes.onMessageSent` / `onDeliveryStatusUpdated` | `[IMPLEMENTED]` |
| `tenant.{tenant_uuid}.inboxes` | privado | `ws.AuthorizeTenantInboxes` | `.availability.updated` | `ws/broadcast.go` | `AvailabilityUpdatedEvent` | `subscribeTenantInboxes.onAvailabilityUpdated` | `[IMPLEMENTED]` |
| `tenant.{tenant_uuid}.conversation.{conversation_uuid}` | privado | `ws.AuthorizeConversation` (membresía + conversación en tenant bajo RLS) | `.conversation.created` | `ws/broadcast.go` | `ConversationCreatedEvent` | `subscribeConversation.onConversationCreated` | `[IMPLEMENTED]` |
| `tenant.{tenant_uuid}.conversation.{conversation_uuid}` | privado | `ws.AuthorizeConversation` | `.conversation.updated` | `ws/broadcast.go` | `ConversationUpdatedEvent` | `subscribeConversation.onConversationUpdated` | `[IMPLEMENTED]` |
| `tenant.{tenant_uuid}.conversation.{conversation_uuid}` | privado | `ws.AuthorizeConversation` | `.conversation.assigned` | `ws/broadcast.go` | `ConversationAssignedEvent` | `subscribeConversation.onConversationAssigned` | `[IMPLEMENTED]` |
| `tenant.{tenant_uuid}.conversation.{conversation_uuid}` | privado | `ws.AuthorizeConversation` | `.message.received` | `ws/broadcast.go` | `MessageReceivedEvent` | `subscribeConversation.onMessageReceived` | `[IMPLEMENTED]` |
| `tenant.{tenant_uuid}.conversation.{conversation_uuid}` | privado | `ws.AuthorizeConversation` | `.message.sent` | `ws/broadcast.go` | `MessageSentEvent` | `subscribeConversation.onMessageSent` / `onDeliveryStatusUpdated` | `[IMPLEMENTED]` |
| `tenant.{tenant_uuid}.conversation.{conversation_uuid}` | privado | `ws.AuthorizeConversation` | `.internal_note.created` | `ws/broadcast.go` | `InternalNoteEvent` | `subscribeConversation.onInternalNoteCreated` | `[IMPLEMENTED]` |
| `tenant.{tenant_uuid}.conversation.{conversation_uuid}` | privado | `ws.AuthorizeConversation` | `.attachment.updated` | `ws/broadcast.go` | `AttachmentUpdatedEvent` | `subscribeConversation.onAttachmentUpdated` | `[IMPLEMENTED]` |
| `tenant.{tenant_uuid}.conversation.{conversation_uuid}` | privado | `ws.AuthorizeConversation` | `.conversation.typing` | `ws/broadcast.go` | `ConversationTypingEvent` | `subscribeConversation.onTyping` | `[IMPLEMENTED]` |
