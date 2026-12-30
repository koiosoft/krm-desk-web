# Informe Técnico del Frontend Pre-2B-2B (`PR-7` / `/conversations`)

> **Alcance:** Auditoría de línea base en solo lectura antes de iniciar la descomposición incremental de `/conversations` en 4 olas (*Strangler Fig*).  
> **Frontera Clean Room / AGPLv3:** Excluidos estrictamente `.reversa/`, `_reversa_sdd/` y `_reversa_docs/`.  
> **Regla de esta pasada:** Cero cambios en código, tests, `.sdd/core/` ni `docs/`. Único archivo creado: `.sdd/inputs/FRONTEND_AUDIT_PRE_2B2B.md`.

---

## 1. Resumen Ejecutivo y Línea Base

### 1.1 Archivos clave y métricas reales
| Área | Archivo | Líneas / Estado | Observaciones |
| --- | --- | --- | --- |
| Vista monolítica | `resources/js/pages/Conversations/Index.tsx` | **2,739** líneas | No existe `Conversations/Show.tsx`; tanto `/conversations` como `/conversations/{uuid}` renderizan esta misma página. |
| Compositor | `resources/js/components/conversations/MessageComposer.tsx` | ~24.7 KB | Ya extraído; consume `POST /conversations/{uuid}/messages` (L50, L392, L399) y `POST /conversations/{uuid}/typing` (L54, L237). |
| Layout autenticado | `resources/js/layouts/AppLayout.tsx` | **154** líneas | Renderiza `TenantSwitcher`, navegación (`Dashboard`, `Inboxes`, `Conversations`), nombre de usuario y `Log out`. Inyecta tokens White-Label en `document.documentElement` (L71–L83). |
| White-Label | `resources/js/lib/brand.ts` | **114** líneas | `buildBrandCssVariables` deriva `--primary`, `--primary-foreground` y `--accent` con cálculo WCAG de contraste. |
| Realtime (Reverb) | `resources/js/lib/realtime.ts` | ~25.2 KB | Encapsula `getRealtimeClient`, `getRealtimeSocketId`, `getRealtimeConnectionStatus`, `onRealtimeConnectionChange`, `subscribeTenantInboxes`, `subscribeConversation`, `readCsrfHeaders`, `isBrowser`. |
| Presencia | `resources/js/lib/presence.ts` | **359** líneas | Encapsula `startPresenceHeartbeat`, `stopPresenceHeartbeat`, `sendPresenceHeartbeat` (`/presence/heartbeat`) y `sendPresenceDisconnect` (`/presence/disconnect`). TTL 90s / intervalo 30s. |
| Entrypoint | `resources/js/app.tsx` | **9** líneas | `createInertiaApp({ serverHead: true, progress: { color: '#F53003' } })`. **No existe `resources/js/ssr.tsx`.** |
| CSS / Tailwind | `resources/css/app.css` | **93** líneas | Tailwind v4 (`@import 'tailwindcss';`, `@theme inline`). Tokens en `oklch(...)` bajo `:root` y `.dark`. |
| Utilidades | `resources/js/lib/utils.ts` | **6** líneas | Helper `cn(...inputs: ClassValue[])` con `clsx` + `tailwind-merge`. |
| Contrato base | `.sdd/core/specs/FRONTEND_UI.md` | **15** líneas | Exige React + TS + Tailwind v4 + Inertia v3 + `vp check` (0 errores/warnings) + `npx vitest run` (`jsdom`). Prohíbe Vue, Pinia y E2E browser harnesses. |

### 1.2 Primitivas `shadcn/ui` instaladas (`resources/js/components/ui/`)
Actualmente solo hay **7 primitivas**:
- `avatar.tsx`
- `badge.tsx`
- `button.tsx`
- `card.tsx`
- `dropdown-menu.tsx`
- `input.tsx`
- `label.tsx`

### 1.3 Insumos visuales en disco (`docs/ui-specs/`)
Árbol actual verificado:
```text
docs/ui-specs/
└── conversations/
    └── design-system.json
```
- **Confirmado:** `docs/ui-specs/conversations/design-system.json` existe (35 líneas).
- **Pendiente:** Todavía **no existen** las subcarpetas `01-desktop-list/` a `07-mobile-chat-fullscreen/` con `code.html`, `DESIGN.md` o `screen.png`.

### 1.4 Tipos TypeScript (`resources/js/types/`)
- `index.ts` (39 líneas): re-exporta los tipos de `agent.ts`, `conversation.ts`, `inbox.ts` y `tenant.ts`.
- `tenant.ts` (32 líneas): `TenantSummary` ya incluye `default_locale?: string` (L13). `PageProps` aún **no** declara `locale` ni `supported_locales`.
- `inbox.ts` (56 líneas): `Inbox` ya incluye `open_count?: number` (L31).
- `conversation.ts` (290 líneas): `ConversationInbox` ya incluye `open_count?: number` (L59); `Message` ya incluye `system_event?: string` y `system_params?: Record<string, string>` (L102–L103); `AITurnTraceChunk` ya incluye `item_title: string` (L119). **Faltan** en `Conversation`: `unread_count`, `ai_paused`, `ai_pause_reason`, `ai_control_state`; en `ConversationsPageProps`: `tab_counts`, `filtered_total`, `ai_turn_traces`; en `ConversationFilters`: `inbox_uuids`, `channels`, `tab`, `ai_state`, `window`, `q`.
- `agent.ts` (17 líneas): `Agent`, `AgentKind`, `AvailabilityUpdatedEvent`.

---

## 2. Brechas de Tokens, Primitivas e i18n

| Categoría | Requerido por `design-system.json` / Contrato `000200` | Existente hoy en disco | Brecha / Riesgo |
| --- | --- | --- | --- |
| **Tokens de marca (White-Label)** | `design-system.json` define `"primary": "#0F172A"`, `"on-primary": "#FFFFFF"`, `"secondary": "#F1F5F9"`. | `app.css` define `--primary`, `--primary-foreground`, `--accent` en `oklch(...)` dentro de `:root`/`.dark` y `@theme inline` (L17–L73). `AppLayout.tsx` (L71–L83) sobreescribe `--primary`, `--primary-foreground` y `--accent` en `document.documentElement`. | **Colisión controlada:** la capa White-Label pisa `--primary`/`--accent` en runtime. Los tokens semánticos nuevos de Stitch **no** deben sobrescribir `--primary`/`--accent` dinámicos del tenant. |
| **Tokens semánticos de dominio** | `ai-container`, `on-ai-container`, `ai-border`, `warning-container`, `on-warning-container`, `warning-border`, `expired-container`, `on-expired-container`, `expired-border`, `note-container`, `on-note-container`, `note-border`, `unread-badge`, `on-unread-badge`, `emerald-dot`, `whatsapp-brand`, `instagram-brand`, `mercadolibre-brand`, `livechat-brand`, `email-brand`. | **Ausentes** en `resources/css/app.css`. | Deben agregarse en `:root` (con variante `.dark` cuando aplique) y mapearse en `@theme inline` de Tailwind v4 para habilitar utilidades semánticas sin colores hardcoded. |
| **Primitivas `shadcn/ui`** | Para las 7 pantallas congeladas: `Popover`, `Sheet`/`Drawer`, `Select`, `Tabs`, `Tooltip`, `ScrollArea`, `Separator`, `Textarea`, `Dialog` (además de las 7 existentes). | Solo `avatar`, `badge`, `button`, `card`, `dropdown-menu`, `input`, `label`. | Faltan al menos `popover`, `sheet` (o `drawer`), `select`, `tabs`, `tooltip`, `separator`, `textarea`, `dialog`. Hoy `Index.tsx` usa clases raw (`SELECT_CLASS_NAME` L138, `TEXTAREA_CLASS_NAME` L141). |
| **i18n / `locale`** | Shared props `locale`, `supported_locales: ["es", "en"]`, `TenantProp.default_locale`, y endpoint `POST /locale`. | `TenantSummary.default_locale?: string` existe en `types/tenant.ts` (L13). `PageProps` **no** expone `locale` ni `supported_locales`. **No** hay diccionario i18n ni selector/llamada a `POST /locale` en `AppLayout.tsx`. | Toda la UI de `AppLayout.tsx`, `Index.tsx` y `MessageComposer.tsx` está hardcoded en inglés. |
| **Presencia / disponibilidad** | `POST /presence/heartbeat`, `POST /presence/disconnect`, `POST /presence/availability`. | `lib/presence.ts` implementa `heartbeat` y `disconnect` (L11–L12). **`POST /presence/availability` no está implementado en frontend.** | Falta helper `updatePresenceAvailability` en `lib/presence.ts` y control de selector `online`/`away`/`offline` en el App Shell o barra de presencia. |
| **Props aditivos `000200`** | `Conversation`: `unread_count`, `ai_paused`, `ai_pause_reason`, `ai_control_state`. Página: `tab_counts`, `filtered_total`, `ai_turn_traces`. `ConversationInbox.open_count`. `Message.system_event` / `system_params`. | Parcial: `open_count`, `system_event`, `system_params`, `item_title` ya están en `types/`. Faltan los campos de control IA, `unread_count`, `tab_counts`, `filtered_total`, `ai_turn_traces` y filtros avanzados en `types/conversation.ts`. | Actualizar `types/conversation.ts` y `types/tenant.ts` es el primer paso seguro antes de construir componentes nuevos. |

---

## 3. Anatomía de `Conversations/Index.tsx` y `AppLayout`

### 3.1 `resources/js/pages/Conversations/Index.tsx` (2,739 líneas)
| Bloque / Responsabilidad | Rangos de líneas | Símbolos principales |
| --- | --- | --- |
| Tipos locales, constantes y mapas de canal/estado | L82–L168 | `ConversationsIndexPageProps`, `SelectableInbox`, `CreateConversationFormData`, `TypingIndicatorEntry`, `CHANNEL_LABELS`, `CHANNEL_ICONS`, `STATUS_LABELS`, `DELIVERY_STATUS_LABELS`, `SELECT_CLASS_NAME`, `TEXTAREA_CLASS_NAME`, `TYPING_EXPIRY_MS`, `INITIAL_CREATE_FORM` |
| Helpers puros de URL, filtros, mensajes, adjuntos, ventana 24 h y errores | L169–L443 | `formatUtcTimestamp`, `isInboxSelectableForCreation`, `buildFilterQueryParams`, `buildConversationHref`, `compareIsoTimestampsAsc`, `upsertThreadMessage`, `formatAttachmentBytes`, `buildAttachmentUrl`, `isWhatsAppWindowExpired`, `upsertAttachmentOnMessage`, `sortConversationsByRecency`, `resolveAgentSummary`, `extractSimulateErrorMessage`, `getStatusBadgeVariant`, `getConnectionDotClass`, `getAvailabilityDotClass` |
| Subcomponentes inline reutilizables | L444–L638 | `AgentKindBadge` (L444), `DeliveryStatusIndicator` (L459), `InboxHistoryBadges` (L488), `MessageAttachments` (L509) |
| Estado local, memorización y refs para callbacks Reverb | L639–L848 | `ConversationsIndex`, `createForm = useForm(...)` (L675), `knownAgents` (L739), `knownAgentsMap` (L762), `activeAgentsForAssignment` (L770), `availableInboxesForCreation` (L772), `knownContacts` (L790), `discoveredCategories` (L804), refs (L826–L829) |
| Suscripción presencia y Reverb (nivel tenant) | L849–L1026 | `startPresenceHeartbeat` (L849), `subscribeTenantInboxes` (L869), recargas selectivas `router.reload({ only: ['conversations'] })` (L916, L925, L966) |
| Suscripción Reverb (nivel conversación) y expiración de typing | L1027–L1229 | `subscribeConversation` (L1027), timer `window.setInterval` para expiración de typing/ventana 24 h (L1211–L1227) |
| Callbacks de compositor, navegación de filtros, cambio de estado y simulación inbound | L1230–L1464 | `handleComposerMessageCreated` (L1230), `router.get(...)` filtros/selección (L1268, L1293), `router.post(.../status)` (L1375), `fetch(.../simulate-inbound)` (L1430) |
| Derivaciones de render | L1465–L1501 | `hasActiveFilters`, `hasSelectedConversation`, `activeTypers`, errores de `createForm`, `isWhatsappExpired`, `whatsappExpiredReason` |
| JSX — Formulario de nueva conversación manual | L1502–L1930 | `<Card aria-label="Create manual test conversation">` (L1575) |
| JSX — Panel de lista de conversaciones, filtros y paginación | L1931–L2231 | `aria-label="Conversation list"` (L1931), `aria-label="Assigned agent UUID"` (L2038), `<ul aria-label="Conversations">` (L2089), `aria-label="Conversation pagination"` (L2186) |
| JSX — Panel de hilo seleccionado, controles de estado, mensajes, compositor y simulador inbound | L2232–L2739 | `aria-label="Conversation thread"` (L2232), `aria-label="Conversation status controls"` (L2362), `aria-label="Thread messages"` (L2417), `<MessageComposer>`, `<Card aria-label="Simulate inbound message">` (L2618) |

### 3.2 Eventos Reverb y endpoints HTTP/Inertia consumidos hoy
- **Reverb (`lib/realtime.ts`):**
  - Canal tenant (`subscribeTenantInboxes`, L869): reconcilia lista de conversaciones y dispara `router.reload({ only: ['conversations'] })` en L916, L925, L966.
  - Canal conversación (`subscribeConversation`, L1027): reconcilia mensajes, adjuntos, typing e indicadores en vivo.
- **Endpoints HTTP/Inertia consumidos hoy:**
  - `GET /conversations` / `GET /conversations/{uuid}` vía `router.get` (L1268, L1293).
  - `POST /conversations/{uuid}/status` vía `router.post` (L1375–L1376).
  - `POST /conversations/{uuid}/messages` vía `fetch` en `MessageComposer.tsx` (L50, L392, L399).
  - `POST /conversations/{uuid}/typing` vía `fetch` en `MessageComposer.tsx` (L54, L237).
  - `POST /conversations/{uuid}/simulate-inbound` vía `fetch` en `Index.tsx` (L1430).
  - `POST /presence/heartbeat` y `POST /presence/disconnect` vía `lib/presence.ts` (L11–L12).
- **Endpoints del contrato `000200` aún NO consumidos en frontend:**
  - `POST /conversations/{uuid}/take-control`
  - `POST /conversations/{uuid}/return-to-ai`
  - `POST /conversations/{uuid}/assign`
  - `POST /conversations/{uuid}/read`
  - `POST /presence/availability`
  - `POST /locale`

### 3.3 `resources/js/layouts/AppLayout.tsx` (154 líneas)
- **Props consumidos hoy:** `active_tenant`, `tenants`, `auth`, `name` (L63).
- **Pendiente respecto a `000200`:** no consume `locale` ni `supported_locales`, no expone selector de idioma ni selector de disponibilidad (`online`/`away`/`offline`), ni indicador global de conexión WebSocket (actualmente vive dentro de `Conversations/Index.tsx`).

---

## 4. Impacto en la Suite Vitest Actual

Se inventariaron **8 archivos** (`52` casos `it`/`test` detectados por grep estático en disco):

| Archivo de test | Casos | Área | Acoplamiento al monolito / Riesgo | Estrategia por ola |
| --- | --- | --- | --- | --- |
| `resources/js/lib/realtime.test.ts` | 21 | Cliente Reverb, canales, CSRF, eventos | **Bajo** (unit/contrato puro) | Reutilizable sin cambios en Olas 1–4. |
| `resources/js/pages/Inboxes/Index.additive-contracts.test.tsx` | 3 | Contratos de `/inboxes` | **Bajo** (no toca `/conversations`) | Sin impacto directo; mantener verde en CI. |
| `resources/js/pages/Inboxes/Index.additive-props.test.tsx` | 1 | Props aditivos de `/inboxes` | **Bajo** | Sin impacto directo. |
| `resources/js/pages/Inboxes/Index.hardening-regression.test.tsx` | 6 | Regresiones de `/inboxes` | **Bajo** | Sin impacto directo. |
| `resources/js/pages/Conversations/Index.additive-props.test.tsx` | 1 | Props aditivos de `/conversations` | **Medio** (renderiza `Index.tsx`) | Ampliar en Ola 1 con `tab_counts`, `ai_control_state`, `unread_count` y `locale`. |
| `resources/js/pages/Conversations/Index.composer-remount.test.tsx` | 3 | Estabilidad del `MessageComposer` al cambiar props/eventos | **Alto** (acoplado al DOM/montaje de `Index.tsx`) | Mantener intacto como red de seguridad en Olas 1–2; actualizar selectores solo en Ola 3 si cambia el contenedor del chat. |
| `resources/js/pages/Conversations/Index.hardening-regression.test.tsx` | 5 | Regresiones de Reverb, typing, adjuntos, seguridad | **Alto** (acoplado a `aria-label` y estructura de `Index.tsx`) | Proteger durante extracción de hooks (Ola 2) y adaptar selectores en Olas 3–4. |
| `resources/js/pages/Conversations/Index.pagination-errors.test.tsx` | 12 | Paginación, errores de `createForm`, filtros | **Alto** (acoplado a `aria-label="Conversation list"`, `"Conversation pagination"`, etc.) | Preservar `aria-label` estables durante Olas 2–3; actualizar únicamente al sustituir controles raw por primitivas `shadcn/ui`. |

### 4.1 Seguridad SSR (`npm run build:ssr`)
- Se detectaron **19** referencias a `window.` / `document.` entre `Index.tsx`, `MessageComposer.tsx`, `presence.ts` y `realtime.ts`.
- `realtime.ts` ya expone el guard `isBrowser()`, pero los nuevos hooks (`useConversationFilters`, `useConversationsRealtime`, `useLocale`) deben mantener todas las llamadas a `window`/`document` dentro de `useEffect` o protegidas con `isBrowser()`.
- No se detectó uso de `localStorage` ni `sessionStorage` en esos 4 archivos.

---

## 5. Mapa de Cortes Seguros por Ola (Olas 1 a 4)

### Ola 1 — Fundaciones: Tokens, Primitivas `shadcn/ui`, Tipos `000200` e i18n mínimo
- **Archivos nuevos:**
  - Primitivas faltantes en `resources/js/components/ui/`: `popover.tsx`, `sheet.tsx`, `select.tsx`, `tabs.tsx`, `tooltip.tsx`, `separator.tsx`, `textarea.tsx`, `dialog.tsx`.
  - Helper/diccionario i18n mínimo (p. ej. `resources/js/lib/i18n.ts` o `resources/js/lib/locale.ts`) con soporte `es`/`en` y helper para `POST /locale`.
- **Archivos modificados:**
  - `resources/css/app.css`: agregar tokens semánticos de `design-system.json` sin colisionar con `--primary`/`--accent` White-Label.
  - `resources/js/types/tenant.ts`: agregar `locale?: string`, `supported_locales?: string[]` a `PageProps`.
  - `resources/js/types/conversation.ts`: agregar campos `000200` (`unread_count`, `ai_paused`, `ai_pause_reason`, `ai_control_state`, `tab_counts`, `filtered_total`, `ai_turn_traces`, filtros extendidos).
  - `resources/js/lib/presence.ts`: agregar `updatePresenceAvailability` (`POST /presence/availability`).
- **Puente / Compatibilidad:** `Conversations/Index.tsx` **no se refactoriza visualmente** en Ola 1; sigue 100% funcional con su UI actual.
- **Tests Vitest:** Ampliar `Index.additive-props.test.tsx` y añadir unit tests para helpers de i18n/disponibilidad.

### Ola 2 — Extracción *Strangler Fig* de Hooks y Helpers (sin cambiar DOM)
- **Archivos nuevos:**
  - `resources/js/lib/conversation-utils.ts` (helpers puros hoy en `Index.tsx` L169–L443).
  - `resources/js/hooks/useConversationFilters.ts` (sincronización de filtros, URL query params y paginación).
  - `resources/js/hooks/useConversationsRealtime.ts` (encapsula `startPresenceHeartbeat`, `subscribeTenantInboxes`, `subscribeConversation`, timers de typing/ventana 24 h).
  - `resources/js/components/conversations/ConversationBadges.tsx` (`AgentKindBadge`, `DeliveryStatusIndicator`, `InboxHistoryBadges`, `MessageAttachments` extraídos de L444–L638).
- **Archivos modificados:** `resources/js/pages/Conversations/Index.tsx` pasa a delegar en los hooks/módulos extraídos manteniendo el mismo JSX y `aria-label`.
- **Puente / Compatibilidad:** Todos los contratos y selectores DOM actuales se preservan; los 52 tests existentes deben seguir pasando sin reescribir aserciones.
- **Tests Vitest:** Re-ejecutar suite completa + tests unitarios opcionales para `conversation-utils.ts`.

### Ola 3 — App Shell, Lista de Threads, Filtros y Barra de Presencia/Locale
- **Archivos nuevos:**
  - Componentes de lista/filtros bajo `resources/js/components/conversations/` (ribbon de tabs con `tab_counts`, filtros combinados con `Popover`/`Select`/`Sheet`, tarjeta de thread con `unread_count` y badges de canal/IA).
  - Controles de `locale` (`POST /locale`) y disponibilidad (`POST /presence/availability`) en `AppLayout.tsx`.
- **Archivos modificados:** `resources/js/layouts/AppLayout.tsx` y el bloque L1931–L2231 de `Conversations/Index.tsx`.
- **Puente / Compatibilidad:** El visor de hilo (`aria-label="Conversation thread"`) y `MessageComposer` permanecen sin cambios estructurales; solo se reemplaza la columna de lista/filtros.
- **Tests Vitest:** Actualizar selectores en `Index.pagination-errors.test.tsx` que dependan del markup raw de `<select>` o paginación; añadir tests para tabs, `unread_count` y filtros combinados.

### Ola 4 — Visor de Chat, Acciones de Control IA (`TakeControl`, `ReturnToAI`, `Assign`, `Read`) y Trazas IA
- **Archivos nuevos:**
  - Componentes del visor de hilo bajo `resources/js/components/conversations/` (header con acciones `TakeControl` / `ReturnToAI` / `Assign` / `Resolve`, renderer de notas de sistema usando `system_event` + `system_params`, panel/drawer de trazas IA `ai_turn_traces` con `item_title`, vista móvil fullscreen).
- **Archivos modificados:** Bloque L2232–L2739 de `Conversations/Index.tsx` (quedando como shell delgado que orquesta layout + lista + hilo).
- **Puente / Compatibilidad:** Se mantiene `MessageComposer` con su contrato estable de `onMessageCreated` para evitar remounts.
- **Tests Vitest:** Adaptar `Index.composer-remount.test.tsx` y `Index.hardening-regression.test.tsx` al nuevo visor; añadir cobertura para `TakeControl`, `ReturnToAI`, `Assign`, `MarkRead` y `system_event`.

---

## 6. Riesgos y Decisiones Abiertas (antes de `REQUIREMENTS.md` de Ola 1)

1. **Insumos Stitch incompletos en disco:** Solo existe `docs/ui-specs/conversations/design-system.json`; faltan las 7 carpetas `01-desktop-list/` a `07-mobile-chat-fullscreen/` con `code.html`, `DESIGN.md` y `screen.png`. Las Olas 3 y 4 no deberían congelar markup definitivo sin esos arte-factos o confirmación explícita del diseño.
2. **Estrategia de i18n (sin librería instalada):** `package.json` no incluye `react-i18next` ni equivalente. Debe decidirse si Ola 1 usa un diccionario ligero TS nativo (`es`/`en`) o instala una dependencia externa.
3. **Resolución de colisión White-Label vs. `design-system.json`:** `AppLayout.tsx` (L71–L83) sobreescribe `--primary`, `--primary-foreground` y `--accent` en runtime. Se debe confirmar qué elementos del nuevo diseño usan el color dinámico del tenant y cuáles usan tokens fijos de superficie/borde/estado.
4. **Ausencia de `resources/js/ssr.tsx`:** `package.json` define `"build:ssr": "vp build && vp build --ssr"`, pero no se encontró `resources/js/ssr.tsx` en el repo. Verificar si la verificación SSR se hará solo con `vp build --ssr` sobre `app.tsx` o si se requiere un entrypoint dedicado.
5. **Reconciliación de recargas parciales en Realtime:** `Conversations/Index.tsx` aún llama `router.reload({ only: ['conversations'] })` en L916, L925 y L966 ante ciertos eventos Reverb. En Ola 2–3 conviene definir si también debe recargar `tab_counts` y `filtered_total` para mantener consistencia numérica en vivo.
