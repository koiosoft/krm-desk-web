# REQUERIMIENTO SDD: SPRINT 2B-2B — OLA 3A (`2B-2B.3A`: APP SHELL + BANDEJA BASE DE `/conversations`)

## 1. Objetivo y Línea Base
Renovar el shell autenticado (`resources/js/layouts/AppLayout.tsx`) y reemplazar la columna de lista/cabecera/paginación de `resources/js/pages/Conversations/Index.tsx` (actualmente `L497–L555` y `L922–L1221` de `1,731` LOC) por la nueva **Bandeja Base modular** (`InboxScopeRibbon`, `ConversationsToolbar`, `ThreadList`/`ThreadRow` y paginación), conectando por primera vez en UI los cimientos de Olas 1 y 2 (`resources/js/i18n/`, `POST /locale`, `POST /presence/availability`, tokens Layer-1/Layer-2, primitivas `shadcn/ui`, `useConversationFilters` y `useConversationsRealtime`), **manteniendo operativo como puente el visor de hilo actual (`L1223–L1726`) y las tarjetas de prueba legadas (`L566–L918`) hasta Ola 4**.

- **Línea base verificada (`origin/main`, post-Ola 2 `3554f75` y sincronización documental):**
  - Normativa vigente: `.sdd/core/specs/FRONTEND_UI.md` (doctrina de tokens 2 capas, `i18n` nativo, protocolo AST y arquitectura Realtime) y `.sdd/core/CONVENTIONS.md`.
  - Contratos backend cerrados: `docs/architecture/contracts/inertia-and-http.md` y `docs/architecture/contracts/realtime-events.md`.
  - Mapa frontend vigente: `docs/architecture/frontend/frontend-map.md`, `docs/architecture/c4/c3-frontend.md`, `docs/architecture/frontend-and-comms.md`.
  - **Insumos visuales obligatorios para Ola 3A (leer en disco antes de planificar):**
    - `docs/ui-specs/conversations/01-desktop-list/ast.json` y `screen.png`
    - `docs/ui-specs/conversations/05-mobile-list/ast.json` y `screen.png`
    - `docs/ui-specs/conversations/04-desktop-popovers/ast.json` y `screen.png` (**solo** el bloque del popover `+N more ▾` de inboxes; el bloque `(i)` pertenece a Ola 4)
    - Referencia de sistema de diseño: `docs/ui-specs/krm_desk_design_system.md` (recordando que `resources/css/app.css` estandariza los 5 tokens `--channel-whatsapp`, `--channel-instagram`, `--channel-mercadolibre`, `--channel-livechat` y `--channel-email`).
  - Gates en verde actuales: `npx vitest run` (`17/17` archivos, `164/164` tests), `npm run types:check`, `npm run check` (`0 errors / 0 warnings`), `npm run build`, `npm run build:ssr` (`0` chunks `*.test*`).

---

## 2. Guardrails e Invariantes Obligatorios
- **Solo Frontend:** **0 cambios en Backend Go** (`*.go`, migraciones, rutas). Todos los endpoints (`POST /locale`, `POST /presence/availability`, filtros `000200` en `GET /conversations`) ya existen en el backend.
- **Protocolo estricto de consumo de AST (`FRONTEND_UI.md`):**
  - Leer `ast.json` y `screen.png` como plano geométrico, densidad, jerarquía y proporciones.
  - **Prohibido** copiar HTML, CSS o clases literales desde `code.html`, usar `ColorARGB`/hex crudos en componentes, o introducir `Pending` (solo existen los 3 estados reales de BD: `open`, `abandoned`, `resolved`).
  - Implementar exclusivamente con React + TS estricto (`0` `any`, `0` `@ts-ignore`, `0` `eslint-disable`), Tailwind CSS v4 (tokens Layer-1/Layer-2 de `app.css`), `shadcn/ui` y `lucide-react` (16 px, stroke `1.75px`).
- **White-Label preservado (Layer-1 vs Layer-2):** `AppLayout.tsx` debe seguir inyectando `buildBrandCssVariables` (`--primary`, `--primary-foreground`, `--accent`) en `document.documentElement.style` y en el contenedor raíz, sin que ningún token operativo Layer-2 pise la marca del tenant.
- **Compatibilidad del `AppLayout` compartido:** `Dashboard.tsx` e `Inboxes/Index.tsx` también renderizan dentro de `AppLayout.tsx`. Sus flujos, scroll vertical en páginas estándar y toda la suite `Inboxes/Index.*.test.tsx` deben seguir intactos en verde.
- **Estabilidad de puente hacia Olas 3B y 4:**
  - **No tocar** `resources/js/components/conversations/MessageComposer.tsx`.
  - Mantener operativo el visor de hilo actual (`L1223–L1726`, `aria-label="Conversation thread"`, `aria-label="Conversation status controls"`, `aria-label="Thread messages"`, `aria-label="Simulate inbound message"`) y la tarjeta legada `Create manual test conversation` (`L566–L918`) con scroll accesible dentro del shell nuevo, preservando `Index.composer-remount.test.tsx` intacto.
- **SSR-Safe sin `ssr.tsx`:** No crear `resources/js/ssr.tsx`. Cero accesos sin guard a `window`, `document`, `matchMedia` o timers fuera de `useEffect` / `isBrowser()`. La resolución inicial de idioma (`resolveLocale(locale)`) debe ser 100% determinística desde `PageProps.locale` (sin `navigator.language`, cero *hydration mismatch*).
- **Cero dependencias npm nuevas innecesarias:** Si se crea `resources/js/components/ui/scroll-area.tsx`, debe importar `ScrollArea` desde el barrel `radix-ui` ya instalado (`^1.9.1`), sin tocar `package.json`.
- **Testing (`run_ui: true`, exclusivamente `npx vitest run` en `jsdom`):** Prohibido Playwright, Cypress o Puppeteer.
- **Gates CLI obligatorios (`exit 0`):** `npm run types:check`, `npm run check` (`0 errors / 0 warnings`), `npm run build`, `npm run build:ssr` (`0` chunks `*.test*`), `npx vitest run`.
- **Clean Room / AGPLv3:** Excluir estrictamente `.reversa/`, `_reversa_sdd/` y `_reversa_docs/`.

---

## 3. Verificación Previa Obligatoria en Planificación (antes de cortar tareas)
Al leer el código real para redactar `.sdd/plans/FEATURE.md`:
1. Inspeccionar `docs/ui-specs/conversations/01-desktop-list/{ast.json,screen.png}`, `05-mobile-list/{ast.json,screen.png}` y el popover `+N more ▾` de `04-desktop-popovers/{ast.json,screen.png}` para mapear con exactitud jerarquía, densidad, responsive breakpoints y elementos de cada bloque.
2. Inspeccionar `resources/js/layouts/AppLayout.tsx`, `resources/js/pages/Dashboard.tsx` y `resources/js/pages/Inboxes/Index.tsx` para confirmar:
   - Cómo recibe `AppLayout` la disponibilidad inicial del agente en rutas distintas de `/conversations` (p. ej. `membership?.availability` o props de `PageProps`) y cómo convive con `liveAvailability` de `useConversationsRealtime` en `/conversations` sin duplicar suscripciones Reverb ni heartbeats.
   - Que un modo opcional de shell fijo (`fullHeight` / `h-dvh overflow-hidden` para `/conversations` vs. scroll normal para `Dashboard`/`Inboxes`) evite romper el scroll de otras páginas.
3. Inspeccionar `Index.pagination-errors.test.tsx`, `Index.hardening-regression.test.tsx`, `Index.composer-remount.test.tsx` e `Inboxes/Index.*.test.tsx` para identificar exactamente qué selectores o filtros legados de `<aside>` (`L922–L1221`) están cubiertos hoy y definir una estrategia de compatibilidad/actualización coordinada sin debilitar ninguna aserción de comportamiento ni dejar regresiones entre Ola 3A y Ola 3B.

---

## 4. Alcance Exacto de Ola 3A

### 4.1. Primitiva `scroll-area.tsx` (solo si el diseño la requiere)
- Crear `resources/js/components/ui/scroll-area.tsx` sobre el barrel `radix-ui` ya instalado (`^1.9.1`), siguiendo el mismo patrón SSR-safe, tipado estricto y tokens semánticos de las 16 primitivas existentes (y añadir su caso en `primitives.test.tsx` si se agrega).

### 4.2. Nuevo `AppLayout.tsx` (App Shell Desktop `52px` + Mobile 1 fila)
Rediseñar `resources/js/layouts/AppLayout.tsx` siguiendo `01-desktop-list` y `05-mobile-list`:
- **Altura y estructura:**
  - Barra superior fija de **`52px`** (`h-[52px]`) en Desktop y **1 sola fila compacta** en Mobile (`<768px`, menú/navegación compacta o dropdown sin desbordar horizontalmente).
  - Prop opcional de layout (p. ej. `fullHeight?: boolean`) para que `/conversations` opere como workspace `h-dvh overflow-hidden` con scroll interno por región, mientras `Dashboard` e `Inboxes` conservan su flujo de scroll estándar.
- **Navegación y Branding:**
  - Preservar `TenantSwitcher`, los enlaces de navegación (`Dashboard`, `Inboxes`, `Conversations`), nombre de usuario, `Log out` y la inyección White-Label de `brand.ts`.
  - Traducir las etiquetas del App Shell usando `resources/js/i18n/` (`createTranslator(resolveLocale(locale))`).
- **Selector de Idioma (`POST /locale`):**
  - Leer `locale` y `supported_locales` desde `PageProps` (fallback determinístico `es` / `['es', 'en']`).
  - Al cambiar de idioma: invocar `updateUserLocale(nextLocale)` (`resources/js/i18n/`) y, al confirmar el servidor, recargar con `router.reload({ only: ['locale'] })` (o los props necesarios) con manejo seguro de estado en vuelo y error no destructivo si falla la red.
- **Selector Global de Disponibilidad (`POST /presence/availability`):**
  - Control con indicador visual (`online` / `away` / `offline`, usando `--emerald-dot` y tokens semánticos) que permite cambiar la disponibilidad llamando a `updatePresenceAvailability(next)` (`resources/js/lib/presence.ts`).
  - Aceptar sincronización controlada desde `/conversations` (donde `useConversationsRealtime` ya posee `liveAvailability` y recibe `.availability.updated` en vivo) sin crear conexiones Reverb duplicadas en `AppLayout`.
  - Mostrar el indicador de estado de conexión en tiempo real solo cuando se reciba estado o por excepción (sin ruido permanente).

### 4.3. `resources/js/components/conversations/InboxScopeRibbon.tsx`
Cinta de alcance de canales/inboxes sobre la bandeja, basada en `01-desktop-list`, `05-mobile-list` y el bloque `+N more ▾` de `04-desktop-popovers`:
- Muestra el alcance activo de inboxes (`filters.inbox_uuids`):
  - Si no hay filtro específico, indica alcance global ("Todos los inboxes" / "All inboxes") con el total real `filtered_total`.
  - Cuando hay inboxes seleccionados, renderiza **pills removibles (`×`)** con micro-ícono de canal (`--channel-whatsapp`, `--channel-instagram`, `--channel-mercadolibre`, `--channel-livechat`, `--channel-email`) y nombre del inbox: máximo **`3` pills visibles en Desktop** y **`1` pill visible en Mobile**, colapsando el resto en el trigger **`+N more ▾`**.
- **Popover `+N more ▾`** (usando `<Popover>` de `shadcn/ui`):
  - Lista los inboxes disponibles (con micro-ícono de canal, nombre y conteo `open_count` cuando esté presente), permitiendo seleccionar/deseleccionar inboxes individuales (actualizando `inbox_uuids` vía `useConversationFilters`) y acción rápida **`Show all inboxes` / `Ver todos los inboxes`** para limpiar `inbox_uuids`.
- Muestra el contador real `filtered_total` (respaldado por el total de paginación si `filtered_total` fuera indefinido en algún fixture).

### 4.4. `resources/js/components/conversations/ConversationsToolbar.tsx`
Barra compacta de operación inmediata sobre la lista (`01-desktop-list` y `05-mobile-list`):
- **Botón `[Filters (N)]`:** muestra badge numérico `N` con la cantidad de filtros avanzados activos (conteo consistente con `useConversationFilters`, listo para abrir el Sidebar/Bottom Sheet de Ola 3B; en Ola 3A expone callback `onToggleFilters` y, si hay filtros activos, acceso claro para limpiar filtros).
- **Tabs rápidos de 1 clic (`Open`, `Unassigned`, `Mine`, `Closed`):**
  - Construidos con primitivas `shadcn/ui`, mostrando contadores reales desde `tab_counts` (`open`, `unassigned`, `mine`, `closed`).
  - Al cambiar de tab actualizan `tab` vía `useConversationFilters` manteniendo intactos el resto de filtros compatibles.
- **Buscador reactivo (`q`):**
  - Input controlado con ícono de búsqueda, botón de limpiar (`×`), envío inmediato con `Enter`, y debounce limpio (cancelable en cleanup de `useEffect`, SSR-safe) conectado a `useConversationFilters` (`q`).
- **Banner de reconexión Reverb (solo por excepción):**
  - Se renderiza únicamente cuando `connectionStatus` no está conectado (`disconnected` / `reconnecting` / `failed`), usando los tokens semánticos de advertencia (`--warning-container`, `--on-warning-container`, `--warning-border`). En estado conectado normal **no ocupa espacio**.

### 4.5. `resources/js/components/conversations/ThreadList.tsx` y `ThreadRow.tsx`
Lista y filas de conversaciones reemplazando la lista legacy (`L1931–L2231` original / `L922–L1221` post-Ola 2), fiel a `01-desktop-list` y `05-mobile-list`:
- **`ThreadList.tsx`:**
  - Contenedor con CSS Container Queries (`@container`) para degradación progresiva cuando el ancho disponible se reduzca en Olas 3B y 4.
  - Preserva accesibilidad semántica (`aria-label="Conversation list"`, lista `<ul aria-label="Conversations">`, paginación `<nav aria-label="Conversation pagination">`) y estados vacíos claros traducidos (diferenciando "sin resultados para estos filtros" con botón limpiar vs. "sin conversaciones").
  - Paginación coherente con `conversations.meta` y `filtered_total`, delegando la navegación en `useConversationFilters`.
- **`ThreadRow.tsx`:**
  - **Desktop (`@container`):** fila densa y escaneable con micro-ícono de canal (`--channel-*`), contacto, preview/asunto, badge de modo IA (`Sofía IA` con `--ai-*`, `AI Paused` con `--warning-*`, `Human` neutro), badge de estado real de BD (`Open`, `Abandoned`, `Resolved` — **nunca `Pending`**), indicador de ventana WhatsApp 24 h (`<4h` con `--warning-*` y expirada con `--expired-*` usando `isWhatsAppWindowExpired`), badge de no leídos (`unread_count > 0` con `--unread-badge`/`--on-unread-badge`), indicador de agente asignado/typing activo y timestamp. Las columnas secundarias se ocultan progresivamente según `@container`.
  - **Mobile (`<768px`, `05-mobile-list`):** diseño compacto de **3 líneas** sin desbordamiento horizontal ni truncamientos rotos.
  - **Selección accesible y robusta:** cada fila navega/selecciona el hilo vía `useConversationFilters` (`buildHref` + `selectConversation`), reflejando `aria-current="true"` / estado seleccionado claramente con tokens semánticos.

### 4.6. Diccionario `resources/js/i18n/{es,en}.ts`
- Consumir las 88 llaves existentes en `AppLayout` y en los nuevos componentes de Ola 3A.
- Si faltan llaves exactas para etiquetas de `AppLayout`, `InboxScopeRibbon`, `ConversationsToolbar` o `ThreadList`/`ThreadRow` (p. ej. estados vacíos, `+N more`, `Show all inboxes`, etiquetas accesibles), agregarlas en **ambos** archivos `es.ts` y `en.ts` manteniendo paridad estricta en compilación (`satisfies Record<keyof typeof es, string>`).

### 4.7. Integración puente en `resources/js/pages/Conversations/Index.tsx`
- Conectar `AppLayout` (pasando `liveAvailability` y `connectionStatus` desde `useConversationsRealtime`), `InboxScopeRibbon`, `ConversationsToolbar` y `ThreadList` reemplazando la cabecera/lista legacy (`L497–L555`, `L922–L1221`).
- Conservar funcionales el visor de hilo puente (`L1223–L1726`, incluido `MessageComposer` y simulador) y la tarjeta legada `Create manual test conversation` (`L566–L918`, que puede mostrarse plegable/integrada sin obstruir el viewport de lista siempre que siga accesible y testeable hasta su retiro en Ola 4).

---

## 5. Cobertura de Pruebas Requerida (`npx vitest run` en `jsdom`)
1. **Nuevos tests unitarios/componentes dedicados:**
   - `AppLayout.test.tsx`: render Desktop/Mobile, preservación de tokens White-Label (`--primary`/`--accent`), cambio de idioma (`updateUserLocale` + `router.reload({ only: ['locale'] })`), cambio de disponibilidad (`updatePresenceAvailability`) y traducciones `es`/`en` determinísticas desde `PageProps.locale`.
   - `InboxScopeRibbon.test.tsx`: pills removibles (`×`), límite visual + popover `+N more ▾`, `open_count`, `Show all inboxes`, y `filtered_total`.
   - `ConversationsToolbar.test.tsx`: tabs rápidos con `tab_counts`, búsqueda `q` (debounce + Enter + limpiar), badge `[Filters (N)]`, y banner Reverb visible **solo** cuando está desconectado.
   - `ThreadList.test.tsx`: render Desktop/Mobile de `ThreadRow`, modos IA (`ai_active`/`ai_paused`/`human`), estados reales (`open`/`abandoned`/`resolved`, cero `Pending`), alerta ventana WhatsApp 24 h (`<4h`/expirada), `unread_count`, selección de hilo y estados vacíos.
2. **Suite de regresión existente:**
   - `Index.composer-remount.test.tsx` (3 casos) e `Inboxes/Index.*.test.tsx` (10 casos) **intactos y en verde**.
   - `Index.pagination-errors.test.tsx`, `Index.hardening-regression.test.tsx` e `Index.additive-props.test.tsx` en verde; cualquier ajuste de selectores derivado del reemplazo de `<aside>` debe documentarse explícitamente y mantener la misma fuerza de aserción.
   - `tokens.test.ts` en verde (cero colores hex crudos en los nuevos componentes/primitivas).

---

## 6. Criterios de Aceptación Binarios (DoD — Ola 3A)
- [ ] `AppLayout.tsx` implementa la navbar `52px` Desktop / 1 fila Mobile, conserva la inyección White-Label (`--primary`, `--primary-foreground`, `--accent`), usa `resources/js/i18n/` desde `PageProps.locale`, y cablea el selector de idioma (`POST /locale`) y el selector de disponibilidad (`POST /presence/availability`) sin romper `Dashboard` ni `Inboxes`.
- [ ] Existen y compilan en TS estricto (`0` `any`, `0` `@ts-ignore`, `0` `eslint-disable`): `InboxScopeRibbon.tsx`, `ConversationsToolbar.tsx`, `ThreadList.tsx` y `ThreadRow.tsx` (y `scroll-area.tsx` si aplica, sin nuevas deps en `package.json`).
- [ ] El diseño de Shell, Ribbon (`+N more ▾`), Toolbar y Lista sigue la geometría y densidad de `01-desktop-list`, `05-mobile-list` y bloque `+N more ▾` de `04-desktop-popovers` usando únicamente `shadcn/ui`, `lucide-react` y tokens semánticos Layer-1/Layer-2 (cero `code.html` copiado, cero hex crudos, cero estado `Pending`).
- [ ] `ThreadList`/`ThreadRow` soporta `@container` en Desktop y 3 líneas en Mobile, mostrando micro-íconos `--channel-*`, modo IA (`Sofía IA`/`AI Paused`/`Human`), estado real (`Open`/`Abandoned`/`Resolved`), ventana 24 h WhatsApp, `unread_count` y paginación sobre `filtered_total`.
- [ ] `Conversations/Index.tsx` integra los nuevos componentes de bandeja manteniendo operativos el visor de hilo puente (`L1223–L1726`), `MessageComposer` (sin remounts) y las tarjetas de prueba legadas hasta Ola 4.
- [ ] `resources/js/i18n/{es,en}.ts` mantiene paridad estricta en compilación y cero *hydration mismatch* (`npm run build:ssr` en `exit 0`).
- [ ] `git diff --name-only` confirma **0 cambios en `*.go`**, **0 cambios en `MessageComposer.tsx`** y **0 cambios en `docs/ui-specs/**`**.
- [ ] Existen y pasan los nuevos tests de `AppLayout`, `InboxScopeRibbon`, `ConversationsToolbar` y `ThreadList`, junto a toda la suite previa (`>= 164` tests).
- [ ] Todos los gates CLI pasan en **`exit 0`**: `npm run types:check`, `npm run check` (`0 errors / 0 warnings`), `npm run build`, `npm run build:ssr` (`0` chunks `*.test*`), `npx vitest run`.

---

## 7. Fuera de Alcance de Ola 3A
- `<FiltersContent/>` en Sidebar colapsable Desktop y Bottom Sheet `85dvh` Mobile → **Ola 3B (`2B-2B.3B`)**.
- `<ConversationDetail/>` (overlay no bloqueante + `Pin` `≥1440px` + `↗` + fullscreen Mobile), panel `(i)` de trazas IA (`item_title`), acciones `Take Control`/`Return to AI`/`Assign`/`Resolve`/`Read`, renderizado de `system_event` y retiro de tarjetas de prueba legadas → **Ola 4 (`2B-2B.4`)**.
- Migración visual de `Dashboard.tsx` e `Inboxes/Index.tsx` (más allá de heredar el nuevo `AppLayout`) → **Sprint 3 (`PR-8`)**.