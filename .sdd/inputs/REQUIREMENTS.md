# REQUERIMIENTO SDD: SPRINT 2B-2B — OLA 2 (`2B-2B.2`: EXTRACCIÓN *STRANGLER FIG* DE `Conversations/Index.tsx`)

## 1. Objetivo y Línea Base
Extraer la lógica no-visual (helpers puros, manejo de filtros/URL/paginación, suscripciones Reverb/presencia/timers) y los subcomponentes inline de `resources/js/pages/Conversations/Index.tsx` (2,739 líneas) hacia **4 módulos cohesivos y testeables**, dejando `Index.tsx` delegando en ellos **sin alterar el DOM, los estilos, los `aria-label` ni la experiencia visual actual**.

- **Línea base verificada (post-Ola 1 / `fcf60d6`, `9174a4c`):**
  - Ola 1 (`2B-2B.1`) cerrada: tokens semánticos en `resources/css/app.css`, `.sdd/core/specs/FRONTEND_UI.md` actualizado, 9 primitivas `shadcn/ui` en `resources/js/components/ui/`, contratos TS `000200` completos en `resources/js/types/`, módulo `resources/js/i18n/` (`es`/`en` + `POST /locale`) y `updatePresenceAvailability` en `resources/js/lib/presence.ts`.
  - Gates en verde: `npx vitest run` (`12/12` archivos, `112/112` tests), `npm run types:check` (`exit 0`), `npm run check` (`exit 0`, `0 errors / 0 warnings`), `npm run build` (`3146` módulos), `npm run build:ssr` (`3161` módulos).
  - Insumo técnico de referencia: `.sdd/inputs/FRONTEND_AUDIT_PRE_2B2B.md` (secciones 3, 4, 5 y 6).
  - **Insumos visuales (`docs/ui-specs/conversations/01-*` a `07-*`):** **NO se consumen en esta ola.** Ola 2 es refactorización estructural pura; los `ast.json` y `screen.png` entran a partir de Ola 3A.

---

## 2. Guardrails e Invariantes Obligatorios
- **Solo Frontend:** **0 cambios en Backend Go** (`*.go`, migraciones, rutas).
- **Cero cambio visual ni de DOM en `Index.tsx`, `Inboxes/Index.tsx` ni `AppLayout.tsx`:**
  - Conservar intactos todos los `aria-label` existentes en `Conversations/Index.tsx`:
    - `Create manual test conversation`
    - `Conversation list`
    - `Assigned agent UUID`
    - `Conversations`
    - `Conversation pagination`
    - `Conversation thread`
    - `Conversation status controls`
    - `Thread messages`
    - `Simulate inbound message`
  - Conservar intactas las cards de prueba legadas (`Create manual test conversation` y `Simulate inbound message`); su retiro corresponde a Olas 3A/4.
- **Estabilidad de `<MessageComposer>`:** No modificar `resources/js/components/conversations/MessageComposer.tsx` salvo imports/tipos estrictamente necesarios. Preservar la estabilidad referencial de los callbacks pasados a `<MessageComposer>` (`handleComposerMessageCreated` y props relacionadas) para impedir cualquier remount accidental (`Index.composer-remount.test.tsx`).
- **TypeScript estricto y lint limpio:** `strict: true`, cero `any`, `denyWarnings: true` en `vp check` (`0 errors`, `0 warnings`). Reutilizar los tipos de `@/types` añadidos en Ola 1 para eliminar duplicaciones locales en `Index.tsx`.
- **SSR-Safe sin `ssr.tsx`:** No crear `resources/js/ssr.tsx`. Todo acceso a `window`, `document` o timers (`setInterval`) en los nuevos hooks/helpers debe vivir dentro de `useEffect` o quedar protegido con `isBrowser()` (`resources/js/lib/realtime.ts`), manteniendo `npm run build:ssr` en `exit 0`.
- **Testing (`run_ui: true`, exclusivamente `npx vitest run` en `jsdom`):** Prohibido Playwright, Cypress o Puppeteer.
- **Gates CLI obligatorios (`exit 0`):** `npm run types:check`, `npm run check` (`0 errors`, `0 warnings`), `npm run build`, `npm run build:ssr`, `npx vitest run`.
- **Clean Room / AGPLv3:** Excluir estrictamente `.reversa/`, `_reversa_sdd/` y `_reversa_docs/`.

---

## 3. Verificación Previa en Planificación (antes de cortar tareas)
Al inspeccionar el código vigente para generar `.sdd/plans/FEATURE.md`:
1. Confirmar si algún test en `Index.hardening-regression.test.tsx`, `Index.pagination-errors.test.tsx` o `Index.composer-remount.test.tsx` aserta literalmente `router.reload({ only: ['conversations'] })`. Si existe tal aserción, documentar y aplicar su ajuste coordinado al arreglo ampliado `['conversations', 'tab_counts', 'filtered_total', 'inboxes']` sin debilitar ninguna otra aserción.
2. Identificar qué tipos locales de `Index.tsx` (L82–L168) duplican contratos ya presentes en `resources/js/types/conversation.ts` tras Ola 1 y consolidarlos usando `@/types`.

---

## 4. Alcance Exacto de Ola 2 (4 Módulos + Delegación en `Index.tsx`)

### 4.1. `resources/js/lib/conversation-utils.ts` (helpers puros y mapas base)
- Extraer desde `Conversations/Index.tsx` (auditoría L169–L443) los helpers puros:
  - `formatUtcTimestamp`
  - `isInboxSelectableForCreation`
  - `buildFilterQueryParams`
  - `buildConversationHref`
  - `compareIsoTimestampsAsc`
  - `upsertThreadMessage`
  - `formatAttachmentBytes`
  - `buildAttachmentUrl`
  - `isWhatsAppWindowExpired`
  - `upsertAttachmentOnMessage`
  - `sortConversationsByRecency`
  - `resolveAgentSummary`
  - `extractSimulateErrorMessage`
  - `getStatusBadgeVariant`
  - `getConnectionDotClass`
  - `getAvailabilityDotClass`
- Extraer las constantes, mapas y tipos puros asociados (auditoría L82–L168): `CHANNEL_LABELS`, `CHANNEL_ICONS`, `STATUS_LABELS`, `DELIVERY_STATUS_LABELS`, `TYPING_EXPIRY_MS`, `TypingIndicatorEntry`, `SelectableInbox`, reutilizando los tipos de `@/types`.
- Preparar `buildFilterQueryParams` (y `buildConversationHref`) para serializar de forma **100% retrocompatible** tanto los filtros actuales (`category`, `status`, `assigned_agent_uuid`) como los filtros aditivos del contrato `000200` (`inbox_uuids`, `channels`, `tab`, `ai_state`, `window`, `q`), omitiendo claves vacías o arreglos vacíos para no alterar ninguna URL actual mientras la UI aún no expone esos controles.

### 4.2. `resources/js/hooks/useConversationFilters.ts` (filtros, URL y paginación)
- Encapsular el estado de filtros, la derivación de `hasActiveFilters`, la construcción de URLs y la navegación vía `router.get` (selección de hilo, cambios/limpieza de filtros y paginación — hoy L1268, L1293 y derivaciones L1465–L1501).
- Preservar exactamente el comportamiento de navegación, preservación de estado y manejo de errores verificado por los 12 casos de `Index.pagination-errors.test.tsx`.

### 4.3. `resources/js/hooks/useConversationsRealtime.ts` (presencia, Reverb y timers)
- Encapsular:
  - `startPresenceHeartbeat` (L849)
  - `subscribeTenantInboxes` (L869)
  - `subscribeConversation` (L1027)
  - Refs estables para callbacks Reverb (L826–L829)
  - Timer `setInterval` para expiración de typing y ventana WhatsApp 24 h (L1211–L1227), estrictamente dentro de `useEffect` y protegido con `isBrowser()`.
- **Cierre del riesgo #5 de la auditoría (`FRONTEND_AUDIT_PRE_2B2B.md §6`):** ampliar los 3 puntos de recarga parcial ante eventos Reverb (hoy `router.reload({ only: ['conversations'] })` en L916, L925 y L966) a:
  - `router.reload({ only: ['conversations', 'tab_counts', 'filtered_total', 'inboxes'] })`
- Garantizar la estabilidad referencial de los callbacks de reconciliación y del compositor (`handleComposerMessageCreated` y props relacionadas) para que `<MessageComposer>` nunca se remonte ante actualizaciones en tiempo real.

### 4.4. `resources/js/components/conversations/ConversationBadges.tsx` (subcomponentes inline)
- Extraer desde `Conversations/Index.tsx` (auditoría L444–L638):
  - `AgentKindBadge`
  - `DeliveryStatusIndicator`
  - `InboxHistoryBadges`
  - `MessageAttachments`
- Preservar exactamente su markup, clases y atributos accesibles actuales.

### 4.5. Delegación limpia en `resources/js/pages/Conversations/Index.tsx`
- Reemplazar las definiciones inline extraídas por imports de los 4 nuevos módulos y tipos de `@/types`.
- Mantener idéntica la estructura JSX de las 3 secciones (L1502–L2739), los 9 `aria-label` y todos los flujos operativos actuales (`createForm`, cambio de estado `POST /status`, `simulate-inbound`, selección de hilo, paginación y `<MessageComposer>`).

---

## 5. Cobertura de Pruebas Requerida (`npx vitest run` en `jsdom`)
1. **Nuevos tests unitarios dedicados:**
   - `resources/js/lib/conversation-utils.test.ts`: helpers puros, serialización retrocompatible de filtros actuales y filtros `000200` (`inbox_uuids`, `channels`, `tab`, `ai_state`, `window`, `q`), cálculo de ventana WhatsApp 24 h, `upsertThreadMessage`, `upsertAttachmentOnMessage` y `sortConversationsByRecency`.
   - `resources/js/hooks/useConversationFilters.test.ts` (o `.tsx`): derivación de `hasActiveFilters`, llamadas `router.get` en selección de hilo, cambio/reset de filtros y paginación.
   - `resources/js/hooks/useConversationsRealtime.test.ts` (o `.tsx`): suscripciones tenant/conversación, recarga parcial exacta con `only: ['conversations', 'tab_counts', 'filtered_total', 'inboxes']`, expiración por timer de typing/ventana 24 h y comportamiento seguro cuando `isBrowser()` retorna `false` (SSR guard).
2. **Suite de regresión intacta:**
   - Los 12 archivos / 112 tests previos deben permanecer en verde sin debilitar aserciones (únicamente actualizando aserciones literales de `only: ['conversations']` si se detectaran en la verificación previa).

---

## 6. Criterios de Aceptación Binarios (DoD — Ola 2)
- [ ] Existen y compilan en estricto TS (sin `any`): `resources/js/lib/conversation-utils.ts`, `resources/js/hooks/useConversationFilters.ts`, `resources/js/hooks/useConversationsRealtime.ts` y `resources/js/components/conversations/ConversationBadges.tsx`.
- [ ] `resources/js/pages/Conversations/Index.tsx` delega en los 4 módulos y reutiliza `@/types`, reduciendo de forma sustancial su tamaño sin cambios visuales ni de DOM y preservando los 9 `aria-label` listados en §2.
- [ ] `buildFilterQueryParams` serializa de forma retrocompatible los filtros actuales y los filtros aditivos `000200` (`inbox_uuids`, `channels`, `tab`, `ai_state`, `window`, `q`).
- [ ] Las recargas parciales Reverb en `useConversationsRealtime.ts` solicitan `only: ['conversations', 'tab_counts', 'filtered_total', 'inboxes']` (cerrando el riesgo #5 de la auditoría).
- [ ] `useConversationsRealtime.ts` y los helpers extraídos son 100% SSR-safe (`isBrowser()` / `useEffect`) y preservan la estabilidad referencial hacia `<MessageComposer>` (`Index.composer-remount.test.tsx` en verde).
- [ ] `git diff --name-only` confirma **0 cambios en `*.go`**, **0 cambios en `AppLayout.tsx` ni `Inboxes/Index.tsx`**, y **0 cambios en `docs/ui-specs/**`**.
- [ ] Existen y pasan los nuevos tests dedicados para `conversation-utils`, `useConversationFilters` y `useConversationsRealtime`, junto a toda la suite previa.
- [ ] Todos los gates CLI pasan en **`exit 0`**: `npm run types:check`, `npm run check` (`0 errors`, `0 warnings`), `npm run build`, `npm run build:ssr`, `npx vitest run`.

---

## 7. Fuera de Alcance de Ola 2
- Nuevo `AppLayout` (navbar 52 px, móvil 1 fila, idioma y disponibilidad), `InboxScopeRibbon` (`+N more ▾`), `ConversationsToolbar` y `ThreadList`/`ThreadRow` → **Ola 3A (`2B-2B.3A`)**.
- `<FiltersContent/>` compartido en Sidebar colapsable Desktop y Bottom Sheet `85dvh` Mobile → **Ola 3B (`2B-2B.3B`)**.
- `<ConversationDetail/>`, panel `(i)` de trazas IA, endpoints `take-control`/`return-to-ai`/`assign`/`read`, renderizado de `system_event` y retiro de cards de prueba legadas → **Ola 4 (`2B-2B.4`)**.
- Actualización de `docs/architecture/frontend/` y `c3-frontend.md` → cierre post-Ola 4.