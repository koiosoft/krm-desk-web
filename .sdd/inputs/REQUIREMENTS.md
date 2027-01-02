# REQUERIMIENTO SDD: SPRINT 2B-2B — OLA 4 (`2B-2B.4`: VISOR DE CHAT + PANEL `(i)` + RETIRO DEL MONOLITO)

## 1. Objetivo y Línea Base
Completar el rediseño modular de `/conversations` (`PR-7`) implementando `<ConversationDetail/>` (visor de hilo en overlay no bloqueante Desktop, modo fijado `Pin` en `≥1440px`, apertura en vista completa `↗` y pantalla completa Mobile), el panel de detalles `(i)` `<ThreadDetailsContent/>` con asignación de agentes (`POST /assign`) y trazas RAG (`item_title`), el renderizado localizado de los 8 eventos de sistema (`system_event`), la botonera operativa real (`Take Control`, `Return to AI`, `Resolve`, `POST /read`) y el compositor final con estado de ventana WhatsApp 24 h — retirando definitivamente el visor puente y las tarjetas de prueba legadas de `Conversations/Index.tsx`.

- **Línea base verificada (`origin/main`, `HEAD 2225118` — post-Ola 3B `6250497` + Sesión XP `status_counts`):**
  - Normativa vigente: `.sdd/core/specs/FRONTEND_UI.md` (regla dual Vitest + Playwright, tokens 2 capas, `i18n` nativo, protocolo AST y Realtime), `.sdd/core/CONVENTIONS.md` y `.agents/skills/ui-ast-to-react/SKILL.md`.
  - Contratos backend cerrados y verificados en disco (pre-vuelo Go sin faltantes):
    - `docs/architecture/contracts/inertia-and-http.md` y `docs/architecture/contracts/realtime-events.md`
    - Endpoints activos en `routes/web.go`: `POST /conversations/{uuid}/assign`, `POST /conversations/{uuid}/read`, `POST /conversations/{uuid}/take-control`, `POST /conversations/{uuid}/return-to-ai`, `POST /conversations/{uuid}/status`, envío de mensajes existente.
    - Props activos en `handlers/conversations/index.go` y `ai_turn_traces.go`: `MessageProp.system_event` / `system_params`, `ConversationProp.messaging_window_expires_at`, `AITurnTraceChunkProp.item_title`, `status_counts` (`open`, `abandoned`, `resolved`) y `RELOAD_ONLY_PROPS` ya sincronizado.
  - **Insumos visuales obligatorios para Ola 4 (leer en disco antes de planificar):**
    - `docs/ui-specs/conversations/02-desktop-chat-panel/ast.json` y `screen.png`
    - `docs/ui-specs/conversations/04-desktop-popovers/ast.json` y `screen.png` *(bloque del panel `(i)` / detalles del hilo)*
    - `docs/ui-specs/conversations/07-mobile-chat-fullscreen/ast.json` y `screen.png`
  - Gates en verde actuales: `npx vitest run` (`25/25` archivos, `235/235` tests), `npm run test:e2e` (`21/21` tests en `1280×800`, `900×800`, `390×844`), `npm run types:check`, `npm run check` (`0 errors / 0 warnings`), `npm run build`, `npm run build:ssr` (`0` chunks `*.test*`/`*.spec*`).

---

## 2. Guardrails e Invariantes Obligatorios
- **Solo Frontend + Tests/E2E:** **0 cambios en Backend Go** (`*.go`, migraciones, rutas). Todos los endpoints y props de Ola 4 ya están expuestos y verificados en Go.
- **0 nuevas dependencias npm:** Ni en `dependencies` ni en `devDependencies`. Usar exclusivamente las **16 primitivas ya instaladas** en `resources/js/components/ui/` (sin `scroll-area.tsx`), `lucide-react` (`16px`, `strokeWidth={1.75}`), Tailwind CSS v4 (tokens Layer-1/Layer-2 de `app.css`), `i18n` nativo y `@playwright/test` ya instalado.
- **Protocolo estricto de consumo de AST (`.agents/skills/ui-ast-to-react/SKILL.md`):**
  - Leer `02-desktop-chat-panel`, `04-desktop-popovers` (bloque `(i)`) y `07-mobile-chat-fullscreen` (`ast.json` + `screen.png`) como plano estructural y proporcional.
  - **Prohibido** consumir o copiar `code.html`, usar `ColorARGB`/hex crudos, emitir `<svg>` inline de `svgMarkup`, o renderizar el estado inventado **`Pending`** en estados de conversación (solo `open`, `abandoned`, `resolved`; `pending` existe únicamente en estados de entrega de mensaje `DELIVERY_STATUS_LABELS`).
  - TS estricto (`0 any`, `0 @ts-ignore`, `0 eslint-disable`).
  - Preservar las 5 llaves reales de `INBOX_CHANNELS` (`email`, `livechat`, `whatsapp`, `meta`, `mercadolibre`) reutilizando `CHANNEL_ICONS`, `CHANNEL_COLOR_CLASSES` y `CHANNEL_LABELS` de `resources/js/lib/conversation-utils.ts`.
- **Invariante de no-remount del compositor:** `MessageComposer.tsx` se integra/actualiza a su presentación final de ventana 24 h, pero **debe preservar estrictamente la invariante de cero remounts** al llegar mensajes en vivo, cambiar trazas o recargar props del mismo hilo (protegida por `Index.composer-remount.test.tsx`).
- **Retiro definitivo del monolito/puente en `Conversations/Index.tsx`:**
  - **Se RETIRAN en Ola 4:** el visor de hilo puente (`Conversation thread`, `Conversation status controls`, `Thread messages`), el simulador de mensajes entrantes (`Simulate inbound message`, `Open simulator`, `Customer message body`) y la tarjeta legada `Create manual test conversation` (`New conversation`) junto con sus estados y handlers huérfanos en `Index.tsx`.
  - Mantener intacta la interacción con `AppLayout`, `InboxScopeRibbon`, `ConversationsToolbar`, `ThreadList`, `FiltersSidebar` y `FiltersSheet`.
- **SSR-Safe sin `ssr.tsx`:** No crear `resources/js/ssr.tsx`. Cero lectura directa de `window.matchMedia` en el estado inicial de React (reutilizar patrón tri-estado SSR-safe); `npm run build:ssr` en `exit 0` con `0` chunks `*.test*`/`*.spec*`.
- **Clean Room / AGPLv3:** Excluir estrictamente `.reversa/`, `_reversa_sdd/` y `_reversa_docs/`.

---

## 3. Verificación Previa Obligatoria en Planificación (antes de cortar tareas)
Al leer el código real para redactar `.sdd/plans/FEATURE.md`:
1. Inspeccionar en disco `02-desktop-chat-panel/{ast.json,screen.png}`, `04-desktop-popovers/{ast.json,screen.png}` y `07-mobile-chat-fullscreen/{ast.json,screen.png}` documentando la anatomía exacta del header de chat, burbujas (cliente, agente humano, Sofía IA, `system_event`), compositor 24 h y panel `(i)` (metadatos, asignación, trazas IA).
2. Inspeccionar `resources/js/pages/Conversations/Index.tsx`, `resources/js/components/conversations/MessageComposer.tsx`, `resources/js/types/conversation.ts`, `resources/js/lib/conversation-utils.ts` y `resources/js/hooks/useConversationsRealtime.ts` para verificar los campos exactos de `selected_conversation`, `messages`, `ai_turn_traces`, los 8 códigos de `system_event` y sus `system_params`, y cómo las acciones POST interactúan con `preserveState`/`preserveScroll` y el estado en vivo (`conversationLiveReducer`).
3. Inspeccionar las suites existentes (`Index.composer-remount.test.tsx`, `Index.pagination-errors.test.tsx`, `Index.hardening-regression.test.tsx`, `Index.extraction-regression.test.tsx`, `Index.ssr-responsive.test.tsx`) para mapear qué pruebas ejercitaban el puente/simulador retirado y definir claramente qué aserciones migran a `<ConversationDetail/>` y cuáles se retiran por corresponder exclusivamente a tarjetas de prueba eliminadas — sin debilitar ninguna aserción de paginación, filtros, errores o remount del compositor.
4. Inspeccionar `playwright.config.ts`, `e2e/support/inertia-fixtures.ts` y `e2e/conversations-filters.spec.ts` para planear la extensión del harness (mensajes, `system_event`, `ai_turn_traces` con `item_title`, ventana 24 h, endpoints POST de chat) y un viewport Desktop ancho (`1440×900`) para validar `Pin ≥1440px`.

---

## 4. Alcance Exacto de Ola 4

### 4.1. Visor `<ConversationDetail/>` (`resources/js/components/conversations/ConversationDetail.tsx` y subcomponentes)
Construir el visor modular y desacoplado de `usePage()` (props tipadas) con los **3 modos responsivos** definidos en `02-desktop-chat-panel` y `07-mobile-chat-fullscreen`:
1. **Desktop overlay no bloqueante (`768px–1439px`, y default en `≥1440px`):**
   - Panel derecho elevado sobre la bandeja sin bloquear el contexto de la lista, con cabecera fija, timeline de mensajes con scroll vertical propio (`min-h-0 flex-1 overflow-y-auto`) y compositor fijo inferior.
   - Botón cerrar (`Esc` y clic) que limpia la selección preservando filtros/paginación actuales.
2. **Desktop fijado `Pin` (`≥1440px`):**
   - Toggle `Pin` visible únicamente en `≥1440px` que fija el panel lado a lado con `ThreadList` (empujando la lista con degradación `@container`, sin overflow horizontal) y permite volver a modo overlay.
   - Acción `↗` (vista expandida / enlace directo a la conversación preservando contexto).
3. **Mobile pantalla completa (`<768px`, `07-mobile-chat-fullscreen`):**
   - Al seleccionar un hilo en móvil, ocupa el viewport completo con botón `←` para volver a `ThreadList`, barra compacta de cabecera (contacto, canal, estado IA, botón `(i)`), timeline scrolleable y compositor inferior con `pb-[max(0.75rem,env(safe-area-inset-bottom))]`.
4. **Estado vacío / sin hilo seleccionado:** presentación limpia coherente con el layout (sin tarjetas de prueba legadas).

### 4.2. Cabecera, Acciones Operativas y Lectura (`POST /read`)
- Conectar las acciones reales existentes en Go con feedback de carga (disabled mientras envía), manejo explícito de errores y conservación de estado/scroll:
  - **`Take Control`** (`POST /conversations/{uuid}/take-control`) cuando el hilo está en `ai_active` o `ai_paused`.
  - **`Return to AI`** (`POST /conversations/{uuid}/return-to-ai`) cuando el hilo está bajo control humano (`human` / `ai_paused`).
  - **`Resolve`** / cambio de estado real (`POST /conversations/{uuid}/status`: `open`, `abandoned`, `resolved` — nunca `Pending`).
  - **`Mark as read`** (`POST /conversations/{uuid}/read`) al abrir/activar un hilo con `unread_count > 0` (sin bucles ni disparos duplicados ante re-renders del mismo hilo).
- Badges de estado IA (`Sofía IA` `--ai-*`, `AI Paused` `--warning-*`, `Human`), canal (`--channel-*`) y ventana WhatsApp 24 h (`expiring` / `expired`).

### 4.3. Timeline de Mensajes y Catálogo de 8 `system_event`
- Renderizar diferenciadamente:
  - Mensajes entrantes del cliente.
  - Mensajes salientes de agente humano (con estado de entrega `DELIVERY_STATUS_LABELS` y timestamp `tabular-nums`).
  - Mensajes salientes de **Sofía IA** con identidad visual `--ai-*` (tokens Layer-2).
  - **Eventos de sistema (`system_event` + `system_params`):** píldora/separador centrado con traducción localizada `es`/`en` cubriendo los **8 eventos del catálogo `000200`**, con interpolación segura de `system_params` y fallback controlado si llegara un parámetro ausente o un código no reconocido.

### 4.4. Panel de Detalles `(i)` (`<ThreadDetailsContent/>`)
Siguiendo el bloque `(i)` de `04-desktop-popovers` (montado en Popover/Sheet lateral accesible en Desktop y Sheet en Mobile, sin IDs duplicados):
1. **Metadatos del contacto y del hilo:** nombre/identificador, canal + inbox, estado actual, modo IA, ventana WhatsApp 24 h (`messaging_window_expires_at` formateada) y categoría.
2. **Asignación de agente (`POST /conversations/{uuid}/assign`):** selector accesible (`Select`) alimentado con `agents` activos + opción sin asignar, disparando `POST /conversations/{uuid}/assign` y manteniendo compatibilidad si el agente asignado no figura en la lista activa.
3. **Trazas de supervisión IA / RAG (`ai_turn_traces`):** lista de turnos IA mostrando el veredicto/acción, latencia/modelo si existen en el tipo real, y los fragmentos RAG citados mostrando **`item_title`** (con fallback limpio cuando `item_title` sea nulo/vacío).

### 4.5. Compositor Final 24 h (`MessageComposer.tsx`)
- Evolucionar `MessageComposer.tsx` a su diseño final (`02-desktop-chat-panel` / `07-mobile-chat-fullscreen`) integrado en `<ConversationDetail/>`:
  - Indicador visual claro cuando la ventana WhatsApp 24 h está por vencer (`<4h`, `--warning-*`) o expirada (bloqueo o aviso según el contrato backend vigente de `messaging_window_expires_at`, sin inventar lógica de plantillas no implementadas en Go).
  - Preservación estricta del borrador al recibir mensajes entrantes o partial reloads en el mismo hilo (**0 remounts**).

### 4.6. Retiro del Monolito en `Conversations/Index.tsx` e `i18n`
- Retirar el visor de hilo puente, el simulador de mensajes entrantes y la tarjeta `Create manual test conversation` de `Conversations/Index.tsx`, dejando la página como orquestador limpio de `AppLayout`, `InboxScopeRibbon`, `ConversationsToolbar`, `FiltersSidebar`/`FiltersSheet`, `ThreadList` y `<ConversationDetail/>`.
- Completar `resources/js/i18n/{es,en}.ts` con paridad estricta en compilación para todas las cadenas de Ola 4 (acciones del chat, los 8 `system_event`, panel `(i)`, asignación, trazas IA y avisos de ventana 24 h).

---

## 5. Cobertura de Pruebas Requerida (Vitest `jsdom` + Playwright + H-1/H-2)

### 5.1. Vitest (`npx vitest run` en `jsdom`)
1. **Nuevas suites dedicadas:**
   - `ConversationDetail.test.tsx`: modos overlay / `Pin` (`≥1440px`) / Mobile fullscreen (`←`), render de mensajes (cliente, humano, Sofía IA), los **8 `system_event`** con `system_params` en `es`/`en`, acciones `Take Control` / `Return to AI` / `Resolve`, disparo único de `POST /read` en hilos con `unread_count > 0` y compositor con ventana 24 h activa / por vencer / expirada.
   - `ThreadDetailsContent.test.tsx`: metadatos del hilo, cambio de agente vía `POST /conversations/{uuid}/assign`, render de `ai_turn_traces` con `item_title` presente y ausente, y ausencia de IDs/labels duplicados.
2. **Cierre de observación `H-2` (auditoría `status_counts`):**
   - Añadir caso explícito en `FiltersContent.test.tsx` con `statusCounts={{ open: 0, abandoned: 0, resolved: 0 }}` aseverando que el dígito `'0'` sí se renderiza en los tres botones de estado (protegiendo contra regresiones a condiciones truthy).
3. **Regresión existente:**
   - `Index.composer-remount.test.tsx` en verde (cero remounts del compositor tras mensajes en vivo / recargas del mismo hilo).
   - `Inboxes/Index.*.test.tsx`, `tokens.test.ts`, `i18n.test.ts`, `FiltersContent.test.tsx`, `FiltersContainers.test.tsx`, `useConversationsRealtime.test.tsx` y `useConversationFilters.test.tsx` en verde.
   - `Index.pagination-errors.test.tsx`, `Index.hardening-regression.test.tsx`, `Index.extraction-regression.test.tsx` e `Index.ssr-responsive.test.tsx` actualizados solo donde apuntaban al visor puente o tarjetas legadas eliminadas, sin debilitar aserciones de filtros, URL, paginación ni SSR.

### 5.2. Playwright (`@playwright/test` — navegador real)
1. **Cierre de observación `H-1` y extensión de `e2e/support/inertia-fixtures.ts`:**
   - Alinear el cálculo de `status_counts` en `inertia-fixtures.ts` para derivarlo de las conversaciones filtradas por los filtros base (excluyendo `tab`), igualando exactamente el contrato real de `ApplyBaseConversationFilters` en Go.
   - Extender el harness determinístico con fixtures de mensajes (cliente, humano, Sofía IA, `system_event`), `ai_turn_traces` con `item_title`, `messaging_window_expires_at` y stubs `200 OK` para `POST /conversations/{uuid}/{assign,read,take-control,return-to-ai,status}` y envío de mensaje.
2. **Nueva suite `e2e/conversations-detail.spec.ts`** con `0 console.error`, `0 pageerror` y `0` WebSockets:
   - **Desktop estándar (`1280×800`) e intermedio (`900×800`):** abrir un hilo en overlay no bloqueante sin overflow horizontal (`scrollWidth <= innerWidth`), verificar scroll independiente del timeline, ejecutar `Take Control` / `Return to AI` / `Resolve`, abrir panel `(i)` verificando `item_title` y `POST /assign`, y cerrar con `Esc`.
   - **Desktop ancho (`1440×900`):** activar `Pin`, verificar layout lado a lado con reducción del `boundingBox().width` de `ThreadList` y `0` overflow horizontal, y desactivar `Pin`.
   - **Mobile (`390×844`):** abrir un hilo en fullscreen (`07-mobile-chat-fullscreen`), verificar ausencia de overflow horizontal, visibilidad del compositor con `safe-area`, abrir panel `(i)`, volver a la bandeja con `←` y confirmar que el listado sigue intacto.

---

## 6. Criterios de Aceptación Binarios (DoD — Ola 4)
- [ ] Existen y compilan en TS estricto (`0 any`, `0 @ts-ignore`, `0 eslint-disable`): `<ConversationDetail/>` (overlay + `Pin ≥1440px` + `↗` + fullscreen Mobile), `<ThreadDetailsContent/>` `(i)` y el compositor 24 h actualizado, usando exclusivamente las 16 primitivas existentes, `lucide-react` y tokens Layer-1/Layer-2 (cero `code.html`, cero hex crudos, cero `Pending`, cero `scroll-area.tsx`, cero nuevas dependencias npm).
- [ ] Las acciones reales (`Take Control`, `Return to AI`, `Resolve`, `POST /assign`, `POST /read`) operan contra los endpoints existentes en Go, los 8 `system_event` se renderizan traducidos en `es`/`en` y el panel `(i)` muestra `item_title` de las trazas RAG.
- [ ] El visor puente, el simulador de mensajes entrantes y la tarjeta `Create manual test conversation` se retiran completamente de `Conversations/Index.tsx`; la invariante de cero remounts de `MessageComposer` sigue verificada en verde.
- [ ] Quedan cerrados `H-1` (paridad de `status_counts` filtrado en `e2e/support/inertia-fixtures.ts`) y `H-2` (test explícito de `{ open: 0, abandoned: 0, resolved: 0 }` en `FiltersContent.test.tsx`).
- [ ] `git diff --name-only` confirma **0 cambios en `*.go`** y **0 cambios en `docs/ui-specs/**`**.
- [ ] Todos los gates CLI pasan en **`exit 0`**: `npm run types:check`, `npm run check` (`0 errors / 0 warnings`), `npm run build`, `npm run build:ssr` (`0` chunks `*.test*`/`*.spec*`), `npx vitest run` (`>= 235` tests) y `npm run test:e2e` (incluyendo los nuevos escenarios de chat y `1440×900`).

---

## 7. Fuera de Alcance de Ola 4
- Sincronización documental de arquitectura final (`docs/architecture/c4/c3-frontend.md`, `frontend-map.md`, `frontend-and-comms.md`, `.sdd/core/SPEC.md`, `ARCHITECTURE.md`) y QA visual manual contra las 7 capturas → **Cierre de `PR-7` (post-Ola 4)**.
- Plantillas HSM de WhatsApp fuera de ventana 24 h (no implementadas en Go) → **Fase posterior**.
- Migración visual e `i18n` de `Dashboard.tsx` e `Inboxes/Index.tsx` (`PR-8`), Meta Graph API y MercadoLibre → **Sprint 3**.
