# Mapa de Frontend (`resources/js/`)

## Páginas Inertia (`resources/js/pages/`)

| Archivo | Propósito | Estado |
| --- | --- | --- |
| `Welcome.tsx` | Landing pública (`/`) | `[IMPLEMENTED]` |
| `Auth/Login.tsx` | Inicio de sesión (`/login`) | `[IMPLEMENTED]` |
| `Dashboard.tsx` | Panel principal del tenant (`/dashboard`) | `[IMPLEMENTED]` |
| `Conversations/Index.tsx` | Bandeja y detalle de conversación (`/conversations`, `/conversations/{uuid}`) | `[IMPLEMENTED]` |
| `Inboxes/Index.tsx` | Gestión de inboxes y secretos webhook (`/inboxes`) | `[IMPLEMENTED]` |
| `Error.tsx` | Página de error HTTP / fallback | `[IMPLEMENTED]` |

## Layouts y componentes

- **Layout:** `resources/js/layouts/AppLayout.tsx`
- **Dominio:** `components/TenantSwitcher.tsx`, `components/conversations/MessageComposer.tsx`
- **Artwork:** `resources/js/welcome/artwork.tsx`
- **`shadcn/ui` (`components/ui/`):** `avatar.tsx`, `badge.tsx`, `button.tsx`, `card.tsx`, `dropdown-menu.tsx`, `input.tsx`, `label.tsx`

## Libs / Helpers (`resources/js/lib/`)

- `realtime.ts`: cliente `laravel-echo` + `pusher-js` para Reverb con conteo de referencias por canal, limpieza de canales de tenants extranjeros y type guards por payload.
- `presence.ts`: heartbeat y disconnect de disponibilidad del agente.
- `brand.ts`: branding por tenant (`brand_primary`, `brand_accent`, `logo_url`).
- `utils.ts`: utilidades de clases Tailwind.

## Tokens `:root` (`resources/css/app.css`)

- **Estado:** resuelto. Variables CSS Tailwind v4 (`oklch`) definidas en `:root` y `.dark`, mapeadas con `@theme inline` (`--color-background`, `--color-primary`, `--color-destructive`, `--radius-*`, etc.).

## Tipos TS compartidos (`resources/js/types/`)

- **Estado de consolidación:** resuelto (separados por dominio y reexportados desde `index.ts`).
  - `agent.ts`: `AgentKind` (`'human' | 'ai'`), `Agent` (solo `uuid`, `kind`, `display_name`, `is_active` — nunca `user_id` ni IDs numéricos), `AvailabilityUpdatedEvent` (`agent_uuid`, `agent_kind`).
  - `conversation.ts`: `Conversation`, `ConversationDetail`, `Message`, `Attachment`, `Contact`, `ConversationInbox`, `PaginatedData<T>`, y eventos Reverb (`Conversation*Event`, `Message*Event`, `InternalNoteEvent`, `AttachmentUpdatedEvent`, `ConversationTypingEvent`).
  - `inbox.ts`: `INBOX_CHANNELS`, `Inbox`, `WhatsAppConfig` (solo flags `has_*`), `InboxFlashData`, `InboxUpdatedEvent`.
  - `tenant.ts`: `AuthUser`, `TenantSummary`, `Membership`, `PageProps`.

## Propiedad de estado y suscripciones

| Componente / Página | Props Inertia | Estado local clave | Hooks / Libs | Eventos Reverb | Mutaciones HTTP |
| --- | --- | --- | --- | --- | --- |
| `AppLayout.tsx` | `active_tenant`, `tenants`, `membership` | — | `lib/brand.ts`, `lib/presence.ts` | — | `POST /presence/heartbeat`, `/presence/disconnect` (vía `presence.ts`) |
| `TenantSwitcher.tsx` | `active_tenant`, `tenants` | estado del menú dropdown | `useForm` / `router` | — | `POST /tenant/switch` |
| `Conversations/Index.tsx` | `ConversationsPageProps` (`conversations`, `selected_conversation`, `filters`) | `liveConversations`, `liveSelectedConversation`, `liveAvailability`, `connectionStatus`, `typingAgents`, filtros, form crear conversación | `lib/realtime.ts`, `useState`, `useEffect`, `useMemo`, `useRef` | `subscribeTenantInboxes` + `subscribeConversation` (`.conversation.*`, `.message.*`, `.internal_note.created`, `.attachment.updated`, `.conversation.typing`, `.availability.updated`) | `POST /conversations`, `POST /conversations/{uuid}/status`, `POST /conversations/{uuid}/simulate-inbound`, `POST /conversations/{uuid}/typing` |
| `MessageComposer.tsx` | props de conversación/canal | borrador, adjuntos, envío/error | `router` / `useForm` | — | `POST /conversations/{uuid}/messages` |
| `Inboxes/Index.tsx` | `inboxes`, `InboxFlashData` | `editingInbox`, `replaceConfig`, `busyAction`, `dismissedSecret`, `copiedKey`, confirmaciones `rotate`/`delete` | `lib/realtime.ts`, `useState`, `useEffect`, `useRef` | `.inbox.updated` (si suscrito al canal de tenant) | `POST /inboxes`, `PUT /inboxes/{uuid}`, `POST /inboxes/{uuid}/toggle`, `DELETE /inboxes/{uuid}`, `POST /inboxes/{uuid}/rotate-secret` |
