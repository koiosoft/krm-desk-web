# Frontend y Comunicación (Documento Maestro)

Este documento coordina los tres contratos de frontend y transporte de KRM-Desk:

1. **[frontend/frontend-map.md](frontend/frontend-map.md)**
   - **Cubre:** páginas TSX/Inertia, layouts, componentes `shadcn/ui`, libs (`realtime.ts`, `presence.ts`, `brand.ts`), tokens `:root` y tipos TS compartidos (`resources/js/types/`).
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

## Regla de mantenimiento

- **Nueva pantalla Inertia:** actualizar `frontend/frontend-map.md` y `contracts/inertia-and-http.md`.
- **Nuevo endpoint HTTP / webhook:** actualizar `contracts/inertia-and-http.md` (y `flows/` si cambia un flujo principal).
- **Nuevo evento o canal Reverb:** actualizar `contracts/realtime-events.md` y los tipos en `resources/js/types/`.
