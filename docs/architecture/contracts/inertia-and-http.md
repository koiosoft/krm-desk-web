# Contratos Inertia y HTTP

> **Fuente:** salida real de `go run . route:list` y `routes/{web,webhooks,api,channels}.go`.

| Método | Ruta | Tipo | Handler Go | Página React | Props / Payload | Estado |
| --- | --- | --- | --- | --- | --- | --- |
| `GET\|HEAD` | `/up` | JSON/Health | health check | — | `200 OK` | `[IMPLEMENTED]` |
| `GET\|HEAD` | `/` | Inertia | `welcome.Show` | `Welcome.tsx` | `PageProps` | `[IMPLEMENTED]` |
| `GET\|HEAD` | `/login` | Inertia | `auth.Login` | `Auth/Login.tsx` | `PageProps` | `[IMPLEMENTED]` |
| `POST` | `/login` | Auth | `auth.Login` | — | credenciales de sesión | `[IMPLEMENTED]` |
| `POST` | `/logout` | Auth | `auth.Logout` | — | invalida sesión | `[IMPLEMENTED]` |
| `POST` | `/tenant/switch` | Auth/Inertia | `tenant_switch.Switch` | — | `tenant_uuid` | `[IMPLEMENTED]` |
| `GET\|HEAD` | `/dashboard` | Inertia | `dashboard.Show` | `Dashboard.tsx` | `PageProps` | `[IMPLEMENTED]` |
| `GET\|HEAD` | `/attachments/{uuid}` | Storage | `attachment.Show` | — | stream del adjunto bajo RLS | `[IMPLEMENTED]` |
| `GET\|HEAD` | `/conversations` | Inertia | `conversations.Index` | `Conversations/Index.tsx` | `ConversationsPageProps` | `[IMPLEMENTED]` |
| `POST` | `/conversations` | Inertia | `conversations.Store` | — | crear conversación | `[IMPLEMENTED]` |
| `GET\|HEAD` | `/conversations/{uuid}` | Inertia | `conversations.Show` | `Conversations/Index.tsx` | `ConversationsPageProps` + `selected_conversation` | `[IMPLEMENTED]` |
| `POST` | `/conversations/{uuid}/messages` | Inertia/JSON | `conversations.StoreMessage` | — | `body`, dirección/tipo, adjuntos | `[IMPLEMENTED]` |
| `POST` | `/conversations/{uuid}/status` | Inertia/JSON | `conversations.UpdateStatus` | — | `status` (`open`/`abandoned`/`resolved`) | `[IMPLEMENTED]` |
| `POST` | `/conversations/{uuid}/simulate-inbound` | JSON (dev/test) | `conversations.SimulateInbound` | — | solo si `APP_ENV` es `local` o `testing` | `[IMPLEMENTED]` |
| `POST` | `/conversations/{uuid}/typing` | JSON | `conversations.Typing` | — | indicador de escritura | `[IMPLEMENTED]` |
| `GET\|HEAD` | `/inboxes` | Inertia | `inboxes.Index` | `Inboxes/Index.tsx` | `Inbox[]` + `InboxFlashData` | `[IMPLEMENTED]` |
| `POST` | `/inboxes` | Inertia | `inboxes.Store` | — | config inbox; flash `revealed_webhook_secret` | `[IMPLEMENTED]` |
| `PUT` | `/inboxes/{uuid}` | Inertia | `inboxes.Update` | — | actualización parcial de inbox | `[IMPLEMENTED]` |
| `POST` | `/inboxes/{uuid}/toggle` | Inertia | `inboxes.Toggle` | — | alterna `is_active` | `[IMPLEMENTED]` |
| `DELETE` | `/inboxes/{uuid}` | Inertia | `inboxes.Destroy` | — | soft delete (`deleted_at`) | `[IMPLEMENTED]` |
| `POST` | `/inboxes/{uuid}/rotate-secret` | Inertia | `inboxes.RotateSecret` | — | rota `webhook_secret`; flash one-time | `[IMPLEMENTED]` |
| `POST` | `/presence/heartbeat` | JSON | `presence.Heartbeat` | — | mantiene agente `online` | `[IMPLEMENTED]` |
| `POST` | `/presence/disconnect` | JSON | `presence.Disconnect` | — | marca agente desconectado | `[IMPLEMENTED]` |
| `GET\|HEAD` | `/api/version` | JSON | `routes.version` | — | versión de app | `[IMPLEMENTED]` |
| `GET\|HEAD` | `/webhooks/{channel}/{tenant_uuid}/{inbox_uuid}` | Webhook | `webhook.Verify` | — | verificación challenge sin sesión/CSRF | `[IMPLEMENTED]` |
| `POST` | `/webhooks/{channel}/{tenant_uuid}/{inbox_uuid}` | Webhook | `webhook.Receive` | — | evento entrante sin sesión/CSRF | `[IMPLEMENTED]` |
| `POST` | `/broadcasting/auth` | Auth/WS | `routing.(*Channels).Authorize` | — | autoriza canales privados Reverb | `[IMPLEMENTED]` |
| `GET\|HEAD\|PUT` | `/storage/private/local/{path...}` | Storage | `mountedDisk.serve` | — | disco privado local | `[IMPLEMENTED]` |
| `GET\|HEAD\|PUT` | `/storage/{path...}` | Storage | `mountedDisk.serve` | — | disco público | `[IMPLEMENTED]` |
| `GET\|HEAD` | `/{fallback...}` | Inertia | Closure (`404`) | `Error.tsx` | error HTTP | `[IMPLEMENTED]` |
| `GET\|HEAD` | `/api/{fallback...}` | JSON | `notFound` | — | `404` JSON | `[IMPLEMENTED]` |
