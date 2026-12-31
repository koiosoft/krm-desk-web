# C3 — Diagrama de Componentes (Frontend React / Inertia)

> **Fecha:** 2026-12-31 (cierre Ola 1 `2B-2B.1` + Ola 2 `2B-2B.2`, commit `3554f75`) — **Alcance:** Composición real bajo `resources/js/` y `resources/css/app.css`.  
> **Leyenda:** `[IMPLEMENTED]` · `[IN_PROGRESS]` · `[PLANNED]`

```mermaid
flowchart TB
    subgraph Pages["resources/js/pages/ [IMPLEMENTED]"]
        p_welcome["Welcome.tsx"]
        p_login["Auth/Login.tsx"]
        p_dash["Dashboard.tsx"]
        p_conv["Conversations/Index.tsx<br/>(1731 líneas · shell puente)"]
        p_inbox["Inboxes/Index.tsx<br/>(1524 líneas)"]
        p_err["Error.tsx"]
    end

    subgraph Layout["Layout y Dominio [IMPLEMENTED]"]
        l_app["layouts/AppLayout.tsx<br/>(154 líneas)"]
        c_ts["components/TenantSwitcher.tsx<br/>(120 líneas)"]
        c_mc["components/conversations/MessageComposer.tsx<br/>(667 líneas)"]
        c_cb["components/conversations/ConversationBadges.tsx<br/>(extraído en Ola 2)"]
        c_art["welcome/artwork.tsx"]
        c_ui["components/ui/*<br/>(16 primitivas shadcn/ui)"]
    end

    subgraph Hooks["resources/js/hooks/ [IMPLEMENTED]"]
        h_filters["useConversationFilters.ts<br/>(145 líneas)"]
        h_realtime["useConversationsRealtime.ts<br/>(549 líneas · single-flight)"]
    end

    subgraph I18n["resources/js/i18n/ [IMPLEMENTED]"]
        i_idx["i18n/index.ts<br/>(88 llaves es/en)"]
    end

    subgraph Libs["resources/js/lib/ [IMPLEMENTED]"]
        lib_rt["lib/realtime.ts<br/>(779 líneas)"]
        lib_pr["lib/presence.ts<br/>(425 líneas · availability)"]
        lib_br["lib/brand.ts<br/>(114 líneas)"]
        lib_cu["lib/conversation-utils.ts<br/>(862 líneas · reducer 12 acciones)"]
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
    p_conv --> c_cb
    p_conv --> h_filters
    p_conv --> h_realtime
    p_conv --> lib_cu
    h_realtime --> lib_cu
    h_realtime --> lib_rt
    h_filters --> lib_cu
    h_realtime -->|"router.reload (single-flight)"| ep_http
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
    lib_pr -->|"POST /presence/heartbeat, /disconnect, /availability"| ep_http
    i_idx -->|"POST /locale"| ep_http
    l_app -.->|"pendiente cableado visual (Ola 3A)"| i_idx
    lib_rt <-->|"subscribeTenantInboxes"| ws_inboxes
    lib_rt <-->|"subscribeConversation"| ws_conv
```

## Responsabilidades internas actuales (post-Ola 2)

- **`Conversations/Index.tsx` (`1,731` LOC, era `2,739`):** tras la extracción Strangler Fig de `2B-2B.2` es un **shell de orquestación** que conserva la UI y las cards heredadas (secciones: creación de conversación manual, lista/filtros/paginación, hilo/chat/simulador). Ya **no** contiene: helpers puros de dominio, el reducer de estado en vivo, los hooks de filtros ni la suscripción Reverb. La renovación visual permanece `[IN_PROGRESS]` (Olas 3A–4).
- **`resources/js/hooks/` (`[IMPLEMENTED]`):** `useConversationFilters.ts` (`145` LOC) y `useConversationsRealtime.ts` (`549` LOC). Hooks desacoplados de `usePage()`: reciben opciones tipadas y colaboradores inyectables (`reload`, `visit`). El hook Realtime posee el estado en vivo reducer-backed, aísla ciclos `useEffect` (tenant/presencia, conversación activa, timers con guard `isBrowser()`) y consolida las recargas parciales Reverb con **single-flight + coalescing** sobre `only: ['conversations', 'tab_counts', 'filtered_total', 'inboxes']`.
- **`resources/js/lib/conversation-utils.ts` (`862` LOC, `[IMPLEMENTED]`):** helpers puros (formato UTC, tamaño de adjuntos, ventana 24h WhatsApp, upsert/ordenamiento, `resolveAgentSummary`, `getAvailabilityDotClass`), serialización CSV canónica de filtros en `buildFilterQueryParams` alineada con `ConversationFilters.QueryValues()`, y `conversationLiveReducer` tipado de **12 acciones** con `nowMs` inyectado y guards monotónicos.
- **`resources/js/components/conversations/ConversationBadges.tsx` (`[IMPLEMENTED]`):** componentes de presentación puros extraídos en Ola 2 (`AgentKindBadge`, `DeliveryStatusIndicator`, `InboxHistoryBadges`, `MessageAttachments`), junto a `MessageComposer.tsx`.
- **`resources/js/i18n/` (`[IMPLEMENTED]` en capa `lib`/`i18n`):** `88` llaves con paridad estricta `es`/`en`, `resolveLocale`, `t`, `createTranslator`, `formatSystemEvent` y `updateUserLocale` (`POST /locale`). El cliente HTTP está listo; el cableado visual en `AppLayout` queda para Ola 3A.
- **`resources/css/app.css` (`[IMPLEMENTED]`):** `24` tokens Layer-2 operativos + Layer-1 de marca, validados por `resources/css/tokens.test.ts`.
- **`vite.config.ts` (`[IMPLEMENTED]`):** plugin `exclude-inertia-test-pages` que inyecta `!./pages/**/*.test.{ts,tsx}` y `!./Pages/**/*.test.{ts,tsx}` en el glob de Inertia, garantizando `0` chunks `*.test*` en build cliente y SSR; `docs/**` excluido del gate `vp check`.
- **`Inboxes/Index.tsx` (~1,524 LOC, `[IN_PROGRESS]`):** aún concentra builders de configuración WhatsApp, validación JSON, helpers de URL webhook y errores, subcomponentes en línea (`SecretPresenceBadge`, `FieldError`), estado de copia/flash de secreto, formulario crear/editar y confirmaciones de `rotate-secret`/`toggle`/`delete`. Renovación visual pendiente (Olas 3A–4).

[← Volver a ARCHITECTURE.md](../../../ARCHITECTURE.md)
