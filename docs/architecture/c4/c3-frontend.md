# C3 — Diagrama de Componentes (Frontend React / Inertia)

> **Fecha:** 2026-12-26 (pre-Sprint 2B) — **Alcance:** Composición real bajo `resources/js/` y `resources/css/app.css`.  
> **Leyenda:** `[IMPLEMENTED]` · `[IN_PROGRESS]` · `[PLANNED]`

```mermaid
flowchart TB
    subgraph Pages["resources/js/pages/ [IMPLEMENTED]"]
        p_welcome["Welcome.tsx"]
        p_login["Auth/Login.tsx"]
        p_dash["Dashboard.tsx"]
        p_conv["Conversations/Index.tsx<br/>(2739 líneas)"]
        p_inbox["Inboxes/Index.tsx<br/>(1524 líneas)"]
        p_err["Error.tsx"]
    end

    subgraph Layout["Layout y Dominio [IMPLEMENTED]"]
        l_app["layouts/AppLayout.tsx<br/>(154 líneas)"]
        c_ts["components/TenantSwitcher.tsx<br/>(120 líneas)"]
        c_mc["components/conversations/MessageComposer.tsx<br/>(667 líneas)"]
        c_art["welcome/artwork.tsx"]
        c_ui["components/ui/*<br/>(shadcn/ui agrupado)"]
    end

    subgraph Libs["resources/js/lib/ [IMPLEMENTED]"]
        lib_rt["lib/realtime.ts<br/>(779 líneas)"]
        lib_pr["lib/presence.ts<br/>(359 líneas)"]
        lib_br["lib/brand.ts<br/>(114 líneas)"]
    end

    subgraph Backend["Frontera HTTP / Reverb [IMPLEMENTED]"]
        ep_http["Inertia / HTTP<br/>(/conversations, /inboxes, /tenant/switch, /presence/*)"]
        ws_inboxes["private-tenant.{uuid}.inboxes"]
        ws_conv["private-tenant.{uuid}.conversation.{uuid}"]
    end

    p_welcome --> c_art
    p_dash --> l_app
    p_conv --> l_app
    p_conv --> c_mc
    p_inbox --> l_app
    l_app --> c_ts
    l_app --> lib_br
    l_app --> lib_pr
    p_conv --> lib_rt
    p_inbox --> lib_rt
    p_login --> c_ui
    p_dash --> c_ui
    p_conv --> c_ui
    p_inbox --> c_ui
    c_mc --> c_ui
    c_ts --> c_ui

    c_ts -->|"POST /tenant/switch"| ep_http
    c_mc -->|"POST /conversations/{uuid}/messages"| ep_http
    p_conv -->|"GET/POST /conversations/*"| ep_http
    p_inbox -->|"POST/PUT/DELETE /inboxes/*"| ep_http
    lib_pr -->|"POST /presence/heartbeat, /disconnect"| ep_http
    lib_rt <-->|"subscribeTenantInboxes"| ws_inboxes
    lib_rt <-->|"subscribeConversation"| ws_conv
```

## Responsabilidades internas actuales (candidatos a extracción en Sprint 2B)

- **`Conversations/Index.tsx` (~2,739 líneas):** concentra helpers de formato/UTC/tamaño de adjuntos, lógica de ventana de 24h de WhatsApp, upsert/ordenamiento de mensajes y conversaciones, 4 subcomponentes JSX en línea (`AgentKindBadge`, `DeliveryStatusIndicator`, `InboxHistoryBadges`, `MessageAttachments`), estado live de Reverb/presencia/typing, filtros, modal/formulario de nueva conversación, acciones de estado y `simulate-inbound`.
- **`Inboxes/Index.tsx` (~1,524 líneas):** concentra builders de configuración WhatsApp (`buildWhatsAppCreateConfig`, `buildWhatsAppUpdateConfig`, `hasWhatsAppConfigChanges`), validación JSON, helpers de URL webhook y errores, subcomponentes en línea (`SecretPresenceBadge`, `FieldError`), estado de copia/flash de secreto, formulario crear/editar y confirmaciones de `rotate-secret`/`toggle`/`delete`.

[← Volver a ARCHITECTURE.md](../../../ARCHITECTURE.md)
