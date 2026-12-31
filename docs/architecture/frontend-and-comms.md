# Frontend y Comunicación (Documento Maestro)

Este documento coordina los tres contratos de frontend y transporte de KRM-Desk:

1. **[frontend/frontend-map.md](frontend/frontend-map.md)**
   - **Cubre:** páginas TSX/Inertia, layouts, las 16 primitivas `shadcn/ui`, componentes de dominio (`components/conversations/`), hooks reutilizables (`resources/js/hooks/`), libs (`realtime.ts`, `presence.ts`, `brand.ts`, `conversation-utils.ts`), localización nativa (`resources/js/i18n/`), tokens Layer-1/Layer-2 (`resources/css/app.css` + `tokens.test.ts`) y tipos TS compartidos (`resources/js/types/`).
   - **NO cubre:** rutas HTTP del servidor, middleware, lógica SQL ni esquemas de BD.
2. **[contracts/inertia-and-http.md](contracts/inertia-and-http.md)**
   - **Cubre:** inventario completo de rutas reales extraídas de `go run . route:list`, tipo de frontera, handler Go, vista React y payloads/props.
   - **NO cubre:** eventos WebSocket ni estructura interna de componentes UI.
3. **[contracts/realtime-events.md](contracts/realtime-events.md)**
   - **Cubre:** canales privados de Reverb, autorización, nombres de evento con punto inicial (`.event`), emisores Go, tipos TS y listeners en `realtime.ts`.
   - **NO cubre:** peticiones HTTP/Inertia ni diseño de tablas.

## Recorrido extremo a extremo

- **Acción de usuario (ej. respuesta de agente):** `MessageComposer.tsx` → `POST /conversations/{uuid}/messages` → `middleware.TenantContextTx` (`WithTenantTx`) → `handlers/conversations.StoreMessage` → `messages` / `attachments` en PostgreSQL bajo RLS → job `send_outgoing_message` → Reverb `.message.sent` → `subscribeConversation` en `realtime.ts`. Ver [flows/agent-reply.md](flows/agent-reply.md).
- **Mensaje entrante:** proveedor externo → `POST /webhooks/{channel}/{tenant_uuid}/{inbox_uuid}` → `webhook_tenants` / `webhook_endpoints` (sin RLS) → `WithTenantOnlyTx` → `jobs/process_incoming_message` → `contacts` / `conversations` / `messages` / `attachments` → Reverb `.message.received` → `realtime.ts`. Ver [flows/inbound-webhook.md](flows/inbound-webhook.md).
- **Modelo de datos:** [erd/erd-summary.md](erd/erd-summary.md) y [erd/erd-notes.md](erd/erd-notes.md).
- **Componentes frontend:** [c4/c3-frontend.md](c4/c3-frontend.md).

## Flujo de comunicaciones frontend (post-Olas `2B-2B.1` / `2B-2B.2`)

- **Recargas parciales Reverb consolidadas:** los tres disparadores Reverb sobre `/conversations` se resuelven hoy en `resources/js/hooks/useConversationsRealtime.ts`, que posee el estado en vivo vía `conversationLiveReducer` y programa **una** recarga parcial Inertia **single-flight con coalescing** sobre `only: ['conversations', 'tab_counts', 'filtered_total', 'inboxes']`. Un estallido de eventos se colapsa en una única recarga en cola; las recargas pendientes se abandonan al desmontar. Ya no hay lógica de suscripción ni de recarga dentro de `Conversations/Index.tsx`.
- **Clientes HTTP nuevos, aún sin cableado visual:** `resources/js/i18n/index.ts` expone `updateUserLocale` contra `POST /locale` y `resources/js/lib/presence.ts` expone `updatePresenceAvailability` contra `POST /presence/availability`. Ambos clientes están `[IMPLEMENTED]` en la capa `lib/`/`i18n/`; su consumo visual en `AppLayout` queda pendiente para **Ola 3A** (`AppLayout` hoy no lee `locale` / `supported_locales`).
- **Serialización CSV canónica de filtros:** `buildFilterQueryParams` en `resources/js/lib/conversation-utils.ts` produce la query string canónica de filtros, alineada con `ConversationFilters.QueryValues()` del backend, de modo que los hrefs construidos en cliente y el parseo del servidor permanecen compatibles byte a byte.
- **Protección del bundle:** el plugin `exclude-inertia-test-pages` en `vite.config.ts` inyecta las exclusiones `!./pages/**/*.test.{ts,tsx}` y `!./Pages/**/*.test.{ts,tsx}` en el glob de Inertia, garantizando `0` chunks `*.test*` en el bundle de producción y en SSR. `docs/**` queda excluido del gate `vp check`.

## Regla de mantenimiento

- **Nueva pantalla Inertia:** actualizar `frontend/frontend-map.md` y `contracts/inertia-and-http.md`.
- **Nuevo hook, utilidad de dominio o token Layer-2:** actualizar `frontend/frontend-map.md` y, si cambia la composición de componentes, `c4/c3-frontend.md`.
- **Nueva llave de diccionario `i18n`:** actualizar `resources/js/i18n/{es,en}.ts` manteniendo la paridad estricta `es`/`en`.
- **Nuevo endpoint HTTP / webhook:** actualizar `contracts/inertia-and-http.md` (y `flows/` si cambia un flujo principal).
- **Nuevo evento o canal Reverb:** actualizar `contracts/realtime-events.md` y los tipos en `resources/js/types/`.
