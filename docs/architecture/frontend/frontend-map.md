# Mapa de Frontend (`resources/js/`)

> **Última actualización:** 2026-12-31 — cierre de **Ola 1 (`2B-2B.1`, `FEATURE-2026-12-30-183340`)** y **Ola 2 (`2B-2B.2`, commit `3554f75`)**.
> **Leyenda:** `[IMPLEMENTED]` · `[IN_PROGRESS]` · `[PLANNED]`

## Páginas Inertia (`resources/js/pages/`)

| Archivo | Propósito | Estado |
| --- | --- | --- |
| `Welcome.tsx` | Landing pública (`/`) | `[IMPLEMENTED]` |
| `Auth/Login.tsx` | Inicio de sesión (`/login`) | `[IMPLEMENTED]` |
| `Dashboard.tsx` | Panel principal del tenant (`/dashboard`) | `[IMPLEMENTED]` |
| `Conversations/Index.tsx` | Bandeja y detalle de conversación (`/conversations`, `/conversations/{uuid}`) — **shell puente** de `1,731` LOC que conserva la UI y cards heredadas hasta Olas 3A–4 | `[IN_PROGRESS]` |
| `Inboxes/Index.tsx` | Gestión de inboxes y secretos webhook (`/inboxes`) | `[IMPLEMENTED]` |
| `Error.tsx` | Página de error HTTP / fallback | `[IMPLEMENTED]` |

## Layouts y componentes

- **Layout:** `resources/js/layouts/AppLayout.tsx` (`154` LOC). Consume de `PageProps`: `active_tenant`, `tenants`, `auth.user`, `name`; inyecta White-Label vía `lib/brand.ts` (`buildBrandCssVariables`) sobre las claves raíz `--primary`, `--primary-foreground`, `--accent`, además de `Avatar` con iniciales del tenant. Sin `locale`/`presence` cableados en UI todavía (Ola 3A). Estado: `[IMPLEMENTED]` base · `[IN_PROGRESS]` renovación visual.
- **Dominio:** `components/TenantSwitcher.tsx`, `components/conversations/MessageComposer.tsx`, `components/conversations/ConversationBadges.tsx` (extraído en Ola 2: `AgentKindBadge`, `DeliveryStatusIndicator`, `InboxHistoryBadges`, `MessageAttachments` — componentes puros de props).
- **Artwork:** `resources/js/welcome/artwork.tsx`
- **`shadcn/ui` (`components/ui/`) — 16 primitivas:** `avatar.tsx`, `badge.tsx`, `button.tsx`, `card.tsx`, `checkbox.tsx`, `dialog.tsx`, `dropdown-menu.tsx`, `input.tsx`, `label.tsx`, `popover.tsx`, `select.tsx`, `separator.tsx`, `sheet.tsx`, `tabs.tsx`, `textarea.tsx`, `tooltip.tsx` (las 9 nuevas de Ola 1: `checkbox`, `dialog`, `popover`, `select`, `separator`, `sheet`, `tabs`, `textarea`, `tooltip`). Cubiertas por `primitives.test.tsx`.

## Hooks (`resources/js/hooks/`)

Directorio estándar para hooks reutilizables desacoplados de `usePage()`: reciben opciones tipadas y colaboradores de efectos inyectables (`reload`, `visit`) para testabilidad y SSR safety.

- `useConversationFilters.ts` (`145` LOC): normalización aislada de filtros y navegación Inertia; expone `normalizedFilters`, `hasActiveFilters`, `applyFilters`, `clearFilters`, `buildHref`.
- `useConversationsRealtime.ts` (`549` LOC): propiedad reducer-backed del estado en vivo y ciclos `useEffect` aislados (tenant/presencia, conversación activa, timers) con guard `isBrowser()`. Programa recargas parciales Inertia **single-flight con coalescing** (`reloadInFlightRef` / `reloadQueuedRef`) sobre `only: ['conversations', 'tab_counts', 'filtered_total', 'inboxes']`.

## Libs / Helpers (`resources/js/lib/`)

- `realtime.ts`: cliente `laravel-echo` + `pusher-js` para Reverb con conteo de referencias por canal, limpieza de canales de tenants extranjeros y type guards por payload (`isBrowser`, `getRealtimeConnectionStatus`, `onRealtimeConnectionChange`).
- `presence.ts` (`425` LOC): heartbeat y disconnect de disponibilidad del agente, más `updatePresenceAvailability` contra `POST /presence/availability` (Ola 1). Constantes `PRESENCE_*_ENDPOINT`, `SOCKET_PRESENCE_TTL_MS`, `PRESENCE_HEARTBEAT_INTERVAL_MS` y cola serializada `requestQueue`.
- `conversation-utils.ts` (`862` LOC): helpers puros del dominio de conversaciones (formato UTC, tamaño de adjuntos, ventana 24h WhatsApp, upsert/ordenamiento de mensajes y conversaciones, `resolveAgentSummary`, `getAvailabilityDotClass`, `extractSimulateErrorMessage`) + **serialización CSV canónica de filtros** en `buildFilterQueryParams` (alineada con `ConversationFilters.QueryValues()` del backend) y `buildConversationHref` + `conversationLiveReducer` tipado de **12 acciones** (`sync-conversations`, `upsert-conversation`, `apply-inbox-update`, `apply-conversation-update`, `apply-conversation-assign`, `merge-thread-message`, `upsert-attachment`, `set-typing`, `expire-typing`, `set-connection-status`, `set-availability`, `set-clock`), con `nowMs` inyectado y guards monotónicos.
- `brand.ts`: branding por tenant (`brand_primary`, `brand_accent`, `logo_url`).
- `utils.ts`: utilidades de clases Tailwind.

## i18n (`resources/js/i18n/`)

Localización nativa tipada: **88 llaves** con paridad estricta `es`/`en`.

- `es.ts` / `en.ts`: diccionarios con paridad exacta de llaves (verificada en `i18n.test.ts`).
- `index.ts` (`169` LOC): `SUPPORTED_LOCALES`, `DEFAULT_LOCALE = 'es'`, `resolveLocale`, `t`, `createTranslator`, `formatSystemEvent` (catálogo cerrado `SYSTEM_EVENT_KEYS` con parámetros whitelisteados `agent_name` / `reason`), `LocaleUpdateError` y `updateUserLocale` contra `POST /locale`. Estado: `[IMPLEMENTED]` en capa `lib`/`i18n`; **pendiente de cableado visual en `AppLayout` (Ola 3A)**.

## Tokens (`resources/css/app.css`)

- **Estado:** `[IMPLEMENTED]`. Tailwind v4 con `@import 'tailwindcss'` y `@import 'tw-animate-css'`.
- **Layer-1 (branding de tenant):** `--background`, `--foreground`, `--primary`, `--primary-foreground`, `--accent`, `--accent-foreground`, `--radius`, etc., con mapeo explícito light/dark.
- **Layer-2 (24 tokens operativos fijos, no sobrescribibles por tenant):** `--surface`, `--border-strong`, `--on-surface-variant`, `--on-surface-subtle`, `--ai-container`, `--on-ai-container`, `--ai-border`, `--warning-container`, `--on-warning-container`, `--warning-border`, `--expired-container`, `--on-expired-container`, `--expired-border`, `--note-container`, `--on-note-container`, `--note-border`, `--unread-badge`, `--on-unread-badge`, `--emerald-dot`, `--channel-whatsapp`, `--channel-instagram`, `--channel-mercadolibre`, `--channel-livechat`, `--channel-email`. Todos expuestos vía `@theme inline`.
- **Validación:** `resources/css/tokens.test.ts` verifica la presencia y el mapeo light/dark de la capa operativa.

## Tipos TS compartidos (`resources/js/types/`)

- **Estado de consolidación:** resuelto (separados por dominio y reexportados desde `index.ts`).
  - `agent.ts`: `AgentKind` (`'human' | 'ai'`), `Agent` (solo `uuid`, `kind`, `display_name`, `is_active` — nunca `user_id` ni IDs numéricos), `AvailabilityUpdatedEvent` (`agent_uuid`, `agent_kind`), más el tipo canónico de disponibilidad.
  - `conversation.ts`: `Conversation`, `ConversationDetail`, `Message`, `Attachment`, `Contact`, `ConversationInbox`, `PaginatedData<T>`, eventos Reverb (`Conversation*Event`, `Message*Event`, `InternalNoteEvent`, `AttachmentUpdatedEvent`, `ConversationTypingEvent`) y `ConversationsPageProps` con `inboxes?`, `agents?`, `contacts?` promovidos a opcionales en Ola 2, junto con `tab_counts?` y `filtered_total?`. Incluye los tipos de contrato introducidos en `000200`.
  - `inbox.ts`: `INBOX_CHANNELS`, `Inbox`, `WhatsAppConfig` (solo flags `has_*`), `InboxFlashData`, `InboxUpdatedEvent`.
  - `tenant.ts`: `AuthUser`, `TenantSummary` (con `default_locale?`), `Membership`, `PageProps` (con `locale?` y `supported_locales?`).
## Propiedad de estado y suscripciones

| Componente / Página | Props Inertia | Estado local clave | Hooks / Libs | Eventos Reverb | Mutaciones HTTP |
| --- | --- | --- | --- | --- | --- |
| `AppLayout.tsx` (`154` LOC) | `active_tenant`, `tenants`, `auth.user`, `name` (vía `PageProps`); `locale`/`supported_locales` disponibles pero **sin cablear** (Ola 3A) | — | `lib/brand.ts` (`buildBrandCssVariables` → claves raíz `--primary`, `--primary-foreground`, `--accent`), `lib/presence.ts` | — | `POST /presence/heartbeat`, `/presence/disconnect`, `/presence/availability` (vía `presence.ts`) |
| `TenantSwitcher.tsx` | `active_tenant`, `tenants` | estado del menú dropdown | `useForm` / `router` | — | `POST /tenant/switch` |
| `Conversations/Index.tsx` (`1,731` LOC, shell puente) | `ConversationsPageProps` (`conversations`, `selected_conversation`, `filters`, `inboxes?`, `agents?`, `contacts?`, `tab_counts?`, `filtered_total?`) | Estado de orquestación del shell + formulario de creación; el estado en vivo lo posee `conversationLiveReducer` | `hooks/useConversationFilters`, `hooks/useConversationsRealtime`, `lib/conversation-utils.ts`, `lib/realtime.ts`, `components/conversations/ConversationBadges.tsx`, `components/conversations/MessageComposer.tsx` | `subscribeTenantInboxes` + `subscribeConversation` (`.conversation.*`, `.message.*`, `.internal_note.created`, `.attachment.updated`, `.conversation.typing`, `.availability.updated`) | `POST /conversations`, `POST /conversations/{uuid}/status`, `POST /conversations/{uuid}/assign`, `POST /conversations/{uuid}/simulate-inbound`, `POST /conversations/{uuid}/typing`; recargas parciales Inertia `only: ['conversations','tab_counts','filtered_total','inboxes']` |
| `MessageComposer.tsx` | props de conversación/canal | borrador, adjuntos, envío/error | `router` / `useForm` | — | `POST /conversations/{uuid}/messages` |
| `Inboxes/Index.tsx` | `inboxes`, `InboxFlashData` | `editingInbox`, `replaceConfig`, `busyAction`, `dismissedSecret`, `copiedKey`, confirmaciones `rotate`/`delete` | `lib/realtime.ts`, `useState`, `useEffect`, `useRef` | `.inbox.updated` (si suscrito al canal de tenant) | `POST /inboxes`, `PUT /inboxes/{uuid}`, `POST /inboxes/{uuid}/toggle`, `DELETE /inboxes/{uuid}`, `POST /inboxes/{uuid}/rotate-secret` |
