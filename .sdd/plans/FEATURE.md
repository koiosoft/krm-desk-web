---
description: Feature plan — Ola 2 (`2B-2B.2`) Strangler Fig extraction of Conversations/Index.tsx into 4 cohesive, testable modules (pure utils, filters/URL hook, realtime reducer-backed hook, inline badge components) with zero visual/DOM change. Produced by sdd-plan-feature from .sdd/inputs/REQUIREMENTS.md.
category: SDD
run_ui: true
---

# Feature Plan — Ola 2 (`2B-2B.2`): Extracción *Strangler Fig* de `Conversations/Index.tsx`

## 0. Summary

Refactor puramente estructural de `resources/js/pages/Conversations/Index.tsx` (2,739 líneas) para extraer su lógica no-visual y sus subcomponentes inline a **4 módulos cohesivos y testeables**, dejando `Index.tsx` como un shell de orquestación que delega en ellos. El valor es de **plataforma**: las Olas 3A, 3B y 4 (nuevo `AppLayout`, `FiltersContent` compartido, `ConversationDetail`, panel de trazas IA) se construirán directamente sobre estos 4 módulos, por lo que esta ola prioriza **robustez arquitectónica** sobre el mínimo diff — frontera limpia dominio/legado, estado en vivo respaldado por un reducer puro y ciclos de vida de efectos estrictamente separados con guardas de cancelación.

El contrato externo observable (DOM, clases, `aria-label`, experiencia visual) **no cambia en absoluto**.

## 1. Scope

### In scope

1. **`resources/js/lib/conversation-utils.ts`** — helpers puros, mapas base, tipos de dominio extraídos (`SelectableInbox`, `TypingIndicatorEntry`) y el **reducer puro y tipado** del estado en vivo.
2. **`resources/js/hooks/useConversationFilters.ts`** — estado de filtros normalizado, `hasActiveFilters`, construcción de URLs y navegación `router.get` (selección de hilo, cambio/limpieza de filtros, paginación), con resincronización ante cambios de props `filters` desde Inertia.
3. **`resources/js/hooks/useConversationsRealtime.ts`** — dueño del estado en vivo (`liveConversations`, `liveSelectedConversation`, agentes/presencia, `typingIndicators`, `connectionStatus`, reloj de ventana 24 h), suscripciones Reverb, timer de expiración y recargas parciales ampliadas; transiciones vía reducer; 3 `useEffect` separados; guardas de cancelación; *single-flight* de `router.reload`.
4. **`resources/js/components/conversations/ConversationBadges.tsx`** — `AgentKindBadge`, `DeliveryStatusIndicator`, `InboxHistoryBadges`, `MessageAttachments`, preservando markup/clases/atributos accesibles exactos.
5. **`resources/js/pages/Conversations/Index.tsx`** — delegación limpia: reemplazar definiciones inline extraídas por imports; conservar JSX de las 3 secciones, los 9 `aria-label`, y los flujos operativos (`createForm`, `POST /status`, `simulate-inbound`, selección de hilo, paginación, `<MessageComposer>`).
6. **Promoción de props de dominio a `ConversationsPageProps`** en `resources/js/types/conversation.ts` (re-exportado en `@/types`): `inboxes`, `agents`, `contacts` como props **opcionales**, para que ningún componente futuro importe tipos desde `pages/Conversations/Index.tsx`.
7. **Tests nuevos dedicados** para `conversation-utils`, `useConversationFilters`, `useConversationsRealtime` (incluyendo casos borde del reducer).

### Out of scope (con racional)

- **Nuevo `AppLayout` (navbar 52 px, móvil 1 fila, idioma y disponibilidad), `InboxScopeRibbon` (`+N more ▾`), `ConversationsToolbar` y `ThreadList`/`ThreadRow`** → Ola 3A (`2B-2B.3A`). Racional: requieren los insumos visuales `docs/ui-specs/conversations/01-*` a `07-*` que esta ola **no consume** (refactor estructural puro).
- **`<FiltersContent/>` compartido en Sidebar colapsable Desktop y Bottom Sheet `85dvh` Mobile** → Ola 3B (`2B-2B.3B`).
- **`<ConversationDetail/>`, panel `(i)` de trazas IA, endpoints `take-control`/`return-to-ai`/`assign`/`read`, renderizado de `system_event` y retiro de cards de prueba legadas** → Ola 4 (`2B-2B.4`). Racional: las cards legadas (`Create manual test conversation`, `Simulate inbound message`) se conservan intactas en esta ola.
- **Backend Go (`*.go`, migraciones, rutas)** — 0 cambios. Racional: los props y filtros aditivos ya existen (verificado: `handlers/conversations/index.go:386-392` y `filters.go`).
- **Actualización de `docs/architecture/frontend/` y `c3-frontend.md`** → cierre post-Ola 4.
- **Exponer nuevos controles de UI para los filtros `000200`** (`inbox_uuids`, `channels`, `tab`, `ai_state`, `window`, `q`) → Ola 3B. En Ola 2 sólo se prepara la **serialización retrocompatible**.

### Assumptions and dependencies

- **Línea base verde** post-Ola 1 (`fcf60d6`, `9174a4c`): `npx vitest run` 12 archivos / 112 tests, `npm run types:check`, `npm run check` (`0 errors / 0 warnings`), `npm run build`, `npm run build:ssr` — todos `exit 0`.
- **Prerrequisito verificado:** `handlers/conversations/index.go:386-392` ya emite `filters`, `tab_counts`, `filtered_total`, `inboxes`, `agents`, `contacts`, `can_simulate_inbound`. Las props de dominio existen y se cargan **incondicionalmente** en la rama autorizada (`loadInboxes`/`loadAgents`/`loadContacts`, index.go L340-351).
- **Prerrequisito verificado:** los tipos TS `ConversationInbox`, `Contact` y `Agent` ya coinciden 1:1 con `ConversationInboxProp`, `ContactProp` y `AgentProp` del handler (index.go L50-75) — la promoción a `ConversationsPageProps` no requiere reconciliación de campos.
- **Directorio `resources/js/hooks/` no existe** (verificado): esta ola lo crea. Se convierte en convención nueva.
- **`@/*` resuelve a `resources/js/*`** (verificado: `tsconfig.json` L15 y `vitest.config.ts` alias `@` → `resources/js`).
- **Vitest incluido**: `resources/js/**/*.test.{ts,tsx}` en `jsdom` (verificado: `vitest.config.ts`).

## 2. Data model

Esta feature **no introduce entidades persistidas, migraciones ni cambios de esquema**. El "modelo de datos" relevante es el de tipos TypeScript y el estado en vivo en memoria.

| Entidad (tipo) | Fields | Relationships | Migration |
|---|---|---|---|
| `ConversationFilters` (existente en `@/types`) | `category: string`, `status: ConversationStatus \| ''`, `assigned_agent_uuid: string \| null`, `inbox_uuids?: string[]`, `channels?: string[]`, `tab?: ConversationTab \| ''`, `ai_state?: AIControlState \| ''`, `window?: ConversationWindowFilter \| ''`, `q?: string` | Entrada de `buildFilterQueryParams` y de `useConversationFilters` | Ninguna (ya existe post-Ola 1) |
| `ConversationsPageProps` (existente, **modificada**) | Actuales + `inboxes?: Array<ConversationInbox \| Inbox>`, `agents?: Agent[]`, `contacts?: Contact[]` | Consumida por `Index.tsx` y futuras Olas 3A/3B/4 | Ninguna: sólo se añaden 3 props opcionales, retrocompatibles |
| `SelectableInbox` (nuevo en `conversation-utils.ts`, movido desde `Index.tsx:89`) | Unión `ConversationInbox \| Inbox` | Tipo de `availableInboxesForCreation` y de `isInboxSelectableForCreation` | Ninguna (hoist de tipo local) |
| `TypingIndicatorEntry` (nuevo en `conversation-utils.ts`, movido desde `Index.tsx:102`) | `agentUuid: string`, `agentKind: AgentKind`, `displayName: string`, `expiresAt: number` | Valor del mapa `typingIndicators: Record<string, TypingIndicatorEntry>` gestionado por el reducer | Ninguna (hoist de tipo local) |
| `ConversationLiveState` (**nuevo**, estado del reducer) | `liveConversations: Conversation[]`, `liveSelectedConversation: ConversationDetail \| null`, `knownAgents: Agent[]`/presencia, `typingIndicators: Record<string, TypingIndicatorEntry>`, `connectionStatus: ConnectionStatus`, `nowMs: number` | Gobernado por el reducer puro; expuesto por `useConversationsRealtime` | Ninguna (estado React en memoria) |
| `ConversationLiveAction` (**nuevo**, unión discriminada) | P.ej. `sync-conversations`, `upsert-conversation`, `apply-inbox-update`, `apply-conversation-update`, `apply-conversation-assign`, `merge-thread-message`, `upsert-attachment`, `set-typing`, `expire-typing`, `set-connection-status`, `set-clock`, `resync-props` | Acción `dispatch`ada por suscripciones Reverb y `sync-props` | Ninguna |
| `CreateConversationFormData` (**permanece local en `Index.tsx`**) | `inbox_uuid`, `contact_mode`, `contact_uuid`, `contact_name`, `contact_email`, `contact_phone`, `assigned_agent_uuid`, `subject` | Estado del formulario manual legado | Ninguna — tipo estrictamente legado, retirado en Ola 4 |
| `can_simulate_inbound` (**permanece local en `Index.tsx`**) | `boolean?` | Flag legado del simulador | Ninguna — retirado en Ola 4 |

**Nota de migración de tipos (frontera dominio/legado):**

- `useForm`/`createForm`, `can_simulate_inbound`, `CreateConversationFormData` y las cards de prueba son **legado** → permanecen en `Index.tsx` hasta Ola 4.
- `inboxes`, `agents`, `contacts` son **dominio real** (los consumirán 3A/3B/4) → se promueven a `ConversationsPageProps` en `resources/js/types/conversation.ts` como **opcionales**, y se re-exportan desde `@/types`. `Index.tsx` deja de declarar `ConversationsIndexPageProps` y consume el tipo extendido de `@/types`.

## 3. Contracts

### 3.1 Librería `resources/js/lib/conversation-utils.ts`

Helpers puros (extraídos de `Index.tsx` L169-L443, firmas preservadas salvo lo indicado):

```ts
// Fecha / presentación
export function formatUtcTimestamp(isoValue: string | null | undefined): string;
export function formatAttachmentBytes(bytes: number): string;
export function buildAttachmentUrl(// sin cambios de firma respecto a Index.tsx
  attachmentUuid: string,
  // ... resto de la firma actual
): string;

// Inboxes
export function isInboxSelectableForCreation(inbox: SelectableInbox): boolean;

// Filtros / URL  → CONTRATO AMPLIADO (ver 3.2)
export function buildFilterQueryParams(filters: {
  category: string;
  status: ConversationStatus | '';
  assigned_agent_uuid: string;
  inbox_uuids?: string[];
  channels?: string[];
  tab?: ConversationTab | '';
  ai_state?: AIControlState | '';
  window?: ConversationWindowFilter | '';
  q?: string;
}): Record<string, string>;
export function buildConversationHref(
  conversationUuid: string | null,
  filters: { category: string; status: ConversationStatus | ''; assigned_agent_uuid: string | null },
): string;

// Mensajes / adjuntos (puros)
export function compareIsoTimestampsAsc(left: string, right: string): number;
export function upsertThreadMessage(messages: Message[], incoming: Message): Message[];
export function upsertAttachmentOnMessage(messages: Message[], messageUuid: string, attachment: Attachment): Message[];
export function sortConversationsByRecency(conversations: Conversation[]): Conversation[];

// Ventana WhatsApp 24 h
export function isWhatsAppWindowExpired(
  conversation: Pick<ConversationDetail, 'messaging_window_expires_at'> | null,
  nowMs: number,
): boolean;

// Agentes / errores / estilos derivados
export function resolveAgentSummary(...): /* firma actual */;
export function extractSimulateErrorMessage(...): /* firma actual */;
export function getStatusBadgeVariant(status: ConversationStatus): /* variante */;
export function getConnectionDotClass(status: ConnectionStatus): string;
export function getAvailabilityDotClass(availability: /* actual */): string;

// Mapas base + constantes hoisted
export const CHANNEL_LABELS: Record<InboxChannel, string>;
export const CHANNEL_ICONS: Record<InboxChannel, LucideIcon>;
export const STATUS_LABELS: Record<ConversationStatus, string>;
export const DELIVERY_STATUS_LABELS: Record<MessageDeliveryStatus, string>;
export const TYPING_EXPIRY_MS: number;

// Tipos hoisted
export type SelectableInbox = ConversationInbox | Inbox;
export interface TypingIndicatorEntry { /* ver §2 */ }
```

**Reducer puro (contrato nuevo):**

```ts
export const initialConversationLiveState: ConversationLiveState;

export type ConversationLiveAction =
  | { type: 'sync-conversations'; conversations: Conversation[]; selected: ConversationDetail | null }
  | { type: 'upsert-conversation'; conversation: Conversation }
  | { type: 'apply-conversation-update'; /* payload del evento Reverb */ }
  | { type: 'apply-conversation-assign'; /* payload del evento Reverb */ }
  | { type: 'apply-inbox-update'; /* payload del evento Reverb */ }
  | { type: 'merge-thread-message'; message: Message }
  | { type: 'upsert-attachment'; messageUuid: string; attachment: Attachment }
  | { type: 'set-typing'; entry: TypingIndicatorEntry }
  | { type: 'expire-typing'; nowMs: number }
  | { type: 'set-connection-status'; status: ConnectionStatus }
  | { type: 'set-clock'; nowMs: number }
  | { type: 'resync-props'; conversations: Conversation[]; selected: ConversationDetail | null };

export function conversationLiveReducer(
  state: ConversationLiveState,
  action: ConversationLiveAction,
): ConversationLiveState;
```

Reglas invariantes del reducer (cubiertas por tests deterministas):

1. **Idempotencia ante duplicados** entre compositor optimista y eco Reverb: `merge-thread-message` y `upsert-attachment` no duplican por `uuid` (reutilizan `upsertThreadMessage`/`upsertAttachmentOnMessage`).
2. **Timestamps fuera de orden**: las actualizaciones de conversación respetan el orden por `updated_at` (reutilizando `compareIsoTimestampsAsc`); nunca retrocede un estado más nuevo.
3. **Resync de props tras `router.reload`**: `resync-props` reemplaza la lista y la selección vigentes sin perder `typingIndicators` ni `connectionStatus`.
4. **Expiración de typing**: `expire-typing` elimina entradas con `expiresAt <= nowMs`; si no hay cambios devuelve la **misma referencia** de estado (evita renders/latidos innecesarios).
5. **Atomicidad**: cada acción produce una sola nueva referencia de estado; lista, hilo y typing cambian coordinados.

### 3.2 Contrato de serialización de filtros (retrocompatible + additives `000200`)

**Decisión acordada:** CSV y firma estrecha con additives opcionales.

`buildFilterQueryParams` debe **emitir exactamente** el mismo formato que el inverso canónico del backend `ConversationFilters.QueryValues()` (`handlers/conversations/filters.go:139`):

| Clave | Formato | Regla de omisión |
|---|---|---|
| `inbox_uuids` | CSV `a,b` (`strings.Join(list, ",")`) | Omitir si el arreglo está vacío o ausente |
| `channels` | CSV `a,b` | Omitir si vacío/ausente |
| `tab` | escalar | Omitir si `''` |
| `ai_state` | escalar | Omitir si `''` |
| `window` | escalar | Omitir si `''` |
| `category` | escalar (trim) | Omitir si vacío tras trim |
| `q` | escalar | Omitir si vacío tras trim |
| `status` | escalar | Omitir si `''` |
| `assigned_agent_uuid` | escalar (trim) | Omitir si vacío tras trim |

**Retrocompatibilidad (invariante crítico):** con los additives ausentes o vacíos, la salida debe ser **byte-idéntica** a la actual (`{category?, status?, assigned_agent_uuid?}`), de modo que ninguna URL vigente cambia. Se logra porque los additives se omiten por completo cuando no están.

Notas verificadas del parser backend (`ParseConversationFilterValues`, filters.go:87): acepta lista repetida, CSV, bracket e indexada, por lo que CSV es legítimo y además coincide con el round-trip de paginación (`QueryValues`).

### 3.3 Hook `resources/js/hooks/useConversationFilters.ts`

```ts
export interface UseConversationFiltersOptions {
  filters: ConversationFilters;                    // props de Inertia (fuente de verdad normalizable)
  selectedConversationUuid: string | null;
  /** Inyección opcional para test; default: router.get de @inertiajs/react */
  visit?: (url: string) => void;
}

export interface UseConversationFiltersResult {
  normalizedFilters: ConversationFilters;          // entradas normalizadas (trim, colapso de vacíos)
  hasActiveFilters: boolean;                       // derivado de normalizedFilters
  applyFilters: (next: ConversationFilters) => void;
  clearFilters: () => void;
  selectConversation: (conversationUuid: string) => void;
  goToPage: (pageUrl: string) => void;
  buildHref: (conversationUuid: string | null) => string;
}

export function useConversationFilters(
  options: UseConversationFiltersOptions,
): UseConversationFiltersResult;
```

Requisitos:

- **No** invoca `usePage()` internamente (recibe `filters` por opciones) → SSR-safe y testeable en aislamiento.
- **Normaliza** las entradas antes de derivar `hasActiveFilters`: `trim` de `category` y `assigned_agent_uuid`, colapso de `''` en escalares, y omisión de arreglos vacíos. Con additives ausentes, `hasActiveFilters` se calcula **idénticamente** a hoy (`Boolean(category.trim() || status || (assigned_agent_uuid ?? '').trim())`) .
- **Resincronización limpia**: un `useEffect` sincroniza el estado derivado cuando cambian las props `filters` desde Inertia (navegación Back/Forward), sin perder estado ni reintroducir valores obsoletos.
- Navegación vía `visit` inyectable (default `router.get`); preserva exactamente el comportamiento de los 12 casos de `Index.pagination-errors.test.tsx`.

### 3.4 Hook `resources/js/hooks/useConversationsRealtime.ts`

```ts
export interface UseConversationsRealtimeOptions {
  activeTenantUuid: string | null;
  selectedConversationUuid: string | null;
  /** Props iniciales/normalizadas desde Inertia para resync. */
  conversations: Conversation[];
  selectedConversation: ConversationDetail | null;
  filters: ConversationFilters;
  /** Inyección opcional para test; default: router.reload */
  reload?: (options: { only: string[] }) => void;
  /** Inyección opcional para test; default: router.reload (ver single-flight) */
  onReloadFinish?: (callback: () => void) => void;  // default: router.reload({...}, { onFinish })
}

export interface UseConversationsRealtimeResult {
  liveConversations: Conversation[];
  liveSelectedConversation: ConversationDetail | null;
  knownAgents: Agent[];
  typingIndicators: Record<string, TypingIndicatorEntry>;
  connectionStatus: ConnectionStatus;
  nowMs: number;
  /** Callback referencialmente estable para <MessageComposer onMessageCreated> */
  handleComposerMessageCreated: (createdMessage: Message) => void;
}

export function useConversationsRealtime(
  options: UseConversationsRealtimeOptions,
): UseConversationsRealtimeResult;
```

Requisitos obligatorios:

- **Dueño del estado en vivo** vía `useReducer(conversationLiveReducer, ...)`. Todas las transiciones pasan por `dispatch`, garantizando estabilidad referencial del `dispatch` y actualizaciones atómicas entre lista, hilo y typing.
- **Tres `useEffect` estrictamente separados**:
  1. **Tenant + presencia**: `subscribeTenantInboxes`, `startPresenceHeartbeat`, `onRealtimeConnectionChange`. Depende **sólo** de `activeTenantUuid` → sobrevive al cambio de hilo.
  2. **Conversación activa**: `subscribeConversation`. Depende de `[activeTenantUuid, selectedConversationUuid]` → sólo se remonta al cambiar la selección.
  3. **Timer**: `setInterval` para expiración de typing/ventana 24 h, **protegido con `isBrowser()`** y dentro de `useEffect`.
- **Guardas de cancelación** (`let active = true` + cleanup) en cada efecto: descartan callbacks tardíos al cambiar rápido de conversación (`if (!active) return;`), y todos los cleanups liberan suscripciones/timers correctamente.
- **Recargas parciales ampliadas** (cierre del riesgo #5): `reload({ only: ['conversations', 'tab_counts', 'filtered_total', 'inboxes'] })` en los 3 puntos Reverb (hoy `Index.tsx` L916, L925, L966).
- ***Single-flight* de `router.reload`**: la **primera** recarga se dispara **de inmediato** (sin retardo artificial, preserva el comportamiento síncrono observable). Si llegan múltiples eventos Reverb mientras una recarga está en vuelo (p. ej. los 3 eventos post-COMMIT de `Assign`/`TakeControl`), se **colapsan en una sola recarga adicional** al finalizar (`onFinish`). Un `reloadInFlight`+`reloadQueued` en refs controla esto.
- **Callbacks referencialmente estables** (`useCallback`), **incluyendo `handleComposerMessageCreated`**, con deps correctas para no crear nuevos objetos en cada render — protege `Index.composer-remount.test.tsx`.
- **SSR-safe sin `ssr.tsx`**: ningún acceso a `window`/`document`/timers fuera de `useEffect` o sin `isBrowser()`.

### 3.5 Componente `resources/js/components/conversations/ConversationBadges.tsx`

```tsx
export function AgentKindBadge(props: /* igual a Index.tsx L444 */): JSX.Element;
export function DeliveryStatusIndicator(props: /* igual a Index.tsx L459 */): JSX.Element | null;
export function InboxHistoryBadges(props: /* igual a Index.tsx L488 */): JSX.Element | null;
export function MessageAttachments(props: /* igual a Index.tsx L509 */): JSX.Element | null;
```

Preservan **exactamente** markup, clases y atributos accesibles (`aria-label`, `title`, `data-*`, `role`).

### 3.6 Errores

- No se introducen códigos de error nuevos.
- `extractSimulateErrorMessage` conserva su comportamiento de `Index.tsx` L382 (sanitización del mensaje en el simulador). El contrato de sanitización en el **servidor** (`handlers/conversations/index.go:838-847`, `sanitizeLastError`, `clientSafeDeliveryErrorMsg`) no cambia y no se toca.
- Las transiciones del reducer son totales: ante payloads inesperados devuelven el estado previo sin lanzar (defensa interna), evitando romper el render.

## 4. Solution architecture

```mermaid
flowchart LR
  subgraph Inertia
    P[Inertia page props\nconversations · selected · filters · tab_counts · filtered_total · inboxes · agents · contacts]
  end

  subgraph IndexPage["pages/Conversations/Index.tsx (shell)"]
    JSX[JSX: 3 secciones + 9 aria-label]
    LEG[Legado: createForm · can_simulate_inbound · POST /status · simulate-inbound]
  end

  subgraph Utils["lib/conversation-utils.ts"]
    H[helpers puros]
    C[constantes / mapas]
    R[conversationLiveReducer]
  end

  subgraph Hooks["hooks/"]
    F[useConversationFilters]
    RT[useConversationsRealtime]
  end

  subgraph UI["components/conversations/"]
    MC[MessageComposer]
    B[ConversationBadges.tsx]
  end

  subgraph RT_LIB["lib/realtime.ts + presence.ts"]
    E[Echo/Reverb · isBrowser]
  end

  P --> JSX
  P --> F
  P --> RT
  RT --> R
  RT --> E
  F --> H
  RT --> H
  JSX --> B
  JSX --> MC
  JSX --> LEG
  RT -->|handleComposerMessageCreated| MC
  F -->|router.get| Inertia
  RT -->|router.reload only[4]| Inertia
```

### Decisions

| # | Decisión | Racional |
|---|---|---|
| D1 | Los hooks reciben **opciones tipadas**; **no** llaman `usePage()`. | SSR-safe, testeables en aislamiento; `Index.tsx` sigue siendo el único que liga Inertia. |
| D2 | `useConversationFilters` encapsula `router.get` y `useConversationsRealtime` encapsula `router.reload`, ambos **inyectables** (`visit`/`reload` opcionales). | Default = comportamiento real; en tests se inyecta mock sin monkey-patch global. |
| D3 | `useConversationFilters` **normaliza** entradas antes de `hasActiveFilters` y **resincroniza** con props `filters`. | Evita `hasActiveFilters` incorrecto por espacios/vacíos y cubre Back/Forward. |
| D4 | `buildFilterQueryParams` **CSV** + firma estrecha + additives opcionales; omite vacíos. | Coincide con `QueryValues()`; byte-idéntico a hoy cuando no hay additives → 0 cambios de URL. |
| D5 | `useConversationsRealtime` **posee** el estado en vivo con un **reducer puro y tipado**. | Atomicidad lista/hilo/typing, `dispatch` estable, casos borde deterministas, y reduce `Index.tsx` sustancialmente. |
| D6 | **Tres `useEffect` separados** (tenant · conversación · timer). | Preserva el comportamiento actual: tenant sobrevive al cambio de hilo; conversación se remonta al cambiar `selectedUuid`. |
| D7 | **Guardas de cancelación** en cada efecto. | Descarta callbacks Reverb tardíos en cambios rápidos de hilo. |
| D8 | ***Single-flight* de `router.reload`**: 1ª recarga inmediata; colapso de las que lleguen en vuelo en 1 recarga al `onFinish`. | Evita tormenta de recargas ante eventos post-COMMIT (Assign/TakeControl) sin romper expectativas síncronas. |
| D9 | `inboxes`/`agents`/`contacts` → props **opcionales** de `ConversationsPageProps` en `@/types`. | Dominio real para Olas 3A/3B/4; opcionales para retrocompatibilidad; ningún componente futuro importa de `pages/`. |
| D10 | `CreateConversationFormData` y `can_simulate_inbound` permanecen **legales** en `Index.tsx`. | Retiro en Ola 4; no contaminar el dominio con legado. |
| D11 | `SelectableInbox` y `TypingIndicatorEntry` se **hoistean** a `conversation-utils.ts`. | Son del dominio de los módulos nuevos; reutilizables por Olas futuras. |

### Code patterns to follow

- **Convención de nombres** (`.sdd/core/CONVENTIONS.md §3`): componentes `PascalCase`; hooks y utilidades `camelCase`; payloads/JSON `snake_case`; locales TS `camelCase`.
- **TypeScript estricto sin `any`** (`CONVENTIONS.md §8`); reutilizar `@/types`.
- **SSR guards**: `isBrowser()` de `resources/js/lib/realtime.ts` para cualquier acceso a `window`/`document`/timers.
- **Composición UI** con primitivas shadcn/ui y tokens semánticos; no introducir colores hardcodeados (`CONVENTIONS.md §8`, `FRONTEND_UI.md §3-4`).
- **Tests** sólo con `npx vitest run` (`jsdom`); prohibido Playwright/Cypress/Puppeteer (`FRONTEND_UI.md §1`).
- **Diffs mínimos y acotados** a los archivos de la ola; sin refactorizar adyacencias (`CONVENTIONS.md §9`).

## 5. Code example

Ilustrativo del reducer puro + single-flight + efectos separados (no exhaustivo):

```ts
// resources/js/lib/conversation-utils.ts (extracto)
export type SelectableInbox = ConversationInbox | Inbox;

export interface TypingIndicatorEntry {
    agentUuid: string;
    agentKind: AgentKind;
    displayName: string;
    expiresAt: number;
}

export interface ConversationLiveState {
    liveConversations: Conversation[];
    liveSelectedConversation: ConversationDetail | null;
    typingIndicators: Record<string, TypingIndicatorEntry>;
    connectionStatus: ConnectionStatus;
    nowMs: number;
}

export function conversationLiveReducer(
    state: ConversationLiveState,
    action: ConversationLiveAction,
): ConversationLiveState {
    switch (action.type) {
        case 'merge-thread-message': {
            const current = state.liveSelectedConversation;
            if (!current) return state;
            const messages = upsertThreadMessage(current.messages, action.message);
            if (messages === current.messages) return state; // idempotente: sin cambio → misma ref
            return { ...state, liveSelectedConversation: { ...current, messages } };
        }
        case 'expire-typing': {
            const next: Record<string, TypingIndicatorEntry> = {};
            let changed = false;
            for (const [uuid, entry] of Object.entries(state.typingIndicators)) {
                if (entry.expiresAt <= action.nowMs) { changed = true; continue; }
                next[uuid] = entry;
            }
            return changed ? { ...state, typingIndicators: next } : state;
        }
        case 'resync-props':
            return {
                ...state,
                liveConversations: action.conversations,
                liveSelectedConversation: action.selected,
                // typingIndicators y connectionStatus se conservan
            };
        // ... resto de casos
        default:
            return state;
    }
}
```

```ts
// resources/js/hooks/useConversationsRealtime.ts (extracto del single-flight y guardas)
const reloadInFlight = useRef(false);
const reloadQueued = useRef(false);

const scheduleReload = useCallback(() => {
    if (reloadInFlight.current) {
        reloadQueued.current = true; // colapso: se ejecuta 1 sola al finalizar
        return;
    }
    reloadInFlight.current = true;
    reload({ only: ['conversations', 'tab_counts', 'filtered_total', 'inboxes'] });
    // onFinish (inyectable / router.reload callback):
    finishReload(() => {
        reloadInFlight.current = false;
        if (reloadQueued.current) {
            reloadQueued.current = false;
            scheduleReload();
        }
    });
}, [reload, finishReload]);

useEffect(() => {
    if (!activeTenantUuid) return;                 // vida 1: tenant + presencia (sobrevive al hilo)
    let active = true;
    const stopPresence = startPresenceHeartbeat({ /* ... */ });
    const unsubscribe = subscribeTenantInboxes(activeTenantUuid, {
        onConversationCreated: (ev) => { if (active && !exists(ev)) scheduleReload(); },
        // ...
    });
    return () => { active = false; stopPresence(); unsubscribe(); };
}, [activeTenantUuid, scheduleReload]);

useEffect(() => {
    if (!activeTenantUuid || !selectedConversationUuid) return;
    let active = true;                              // vida 2: conversación activa
    const unsubscribe = subscribeConversation(activeTenantUuid, selectedConversationUuid, { /* dispatch */ });
    return () => { active = false; unsubscribe(); };
}, [activeTenantUuid, selectedConversationUuid]);

useEffect(() => {                                   // vida 3: timer SSR-safe
    if (!isBrowser()) return;
    const id = window.setInterval(() => dispatch({ type: 'set-clock', nowMs: Date.now() }), 1000);
    return () => window.clearInterval(id);
}, []);
```

## 6. Impact on existing specs

| Spec | Impact | Action |
|---|---|---|
| `.sdd/core/SPEC.md` | Ninguno. No cambia arquitectura de subsistemas ni vocabulario de estado. | Ninguna |
| `.sdd/core/CONVENTIONS.md` | Ninguno funcional; la ola sigue `§3` (naming), `§8` (TS estricto/shadcn), `§9` (vitest/`vp check`). | Ninguna |
| `.sdd/core/specs/FRONTEND_UI.md` | **Positivo, sin violación**: los nuevos módulos viven bajo `resources/js/**` con alias `@/*`, usan tokens semánticos en los badges (sin cambios de estilo), y cumplen `vitest`/`vp check`. La promoción de `inboxes`/`agents`/`contacts` a `ConversationsPageProps` refuerza la convención de tipos compartidos. | Sin edición requerida; la ola **no** modifica el archivo de spec (esa actualización ya ocurrió en Ola 1). Verificar en revisión que no se introduzca HTML/Tailwind de prototipo. |
| `.sdd/core/specs/DATABASE_RLS.md` | Ninguno — 0 cambios de DB/migraciones/RLS. | Ninguna |
| `.sdd/core/specs/ENVIRONMENT.md` | Ninguno — sin nuevas env vars. | Ninguna |
| `.sdd/core/specs/INFRA_DOCKER.md` | Ninguno. | Ninguna |
| `resources/js/types/conversation.ts` (+ re-export en `@/types`) | **Modificado**: se añaden `inboxes?`, `agents?`, `contacts?` a `ConversationsPageProps`. | Añadir las 3 props opcionales; re-export ya presente (verificado en `resources/js/types/index.ts`). |
| `resources/js/pages/Conversations/Index.tsx` | **Reescrito como shell**: delega en 4 módulos; retira definiciones inline extraídas; usa tipos de `@/types`. | Escribir en la ejecución de Ola 2 (fuera de este rol). |
| `docs/architecture/frontend/`, `c3-frontend.md` | Actualización diferida al cierre post-Ola 4. | Fuera de alcance de Ola 2. |

## 7. Acceptance criteria

- [ ] Existen y compilan en TS estricto (**cero `any`**): `resources/js/lib/conversation-utils.ts`, `resources/js/hooks/useConversationFilters.ts`, `resources/js/hooks/useConversationsRealtime.ts`, `resources/js/components/conversations/ConversationBadges.tsx`.
- [ ] `resources/js/pages/Conversations/Index.tsx` delega en los 4 módulos y reutiliza `@/types`, reduce su tamaño de forma sustancial, y **no cambia DOM, clases ni experiencia visual**; preserva los 9 `aria-label` (`Create manual test conversation`, `Conversation list`, `Assigned agent UUID`, `Conversations`, `Conversation pagination`, `Conversation thread`, `Conversation status controls`, `Thread messages`, `Simulate inbound message`).
- [ ] Las cards de prueba legadas (`Create manual test conversation`, `Simulate inbound message`) permanecen intactas.
- [ ] `buildFilterQueryParams` serializa **CSV** `inbox_uuids`/`channels` y escalares `tab`/`ai_state`/`window`/`q` de forma retrocompatible; con additives ausentes, la salida es byte-idéntica a la actual (omite vacíos). Verificado con test unitario.
- [ ] Las recargas parciales Reverb en `useConversationsRealtime.ts` solicitan `only: ['conversations', 'tab_counts', 'filtered_total', 'inboxes']` (cierre del riesgo #5 de la auditoría).
- [ ] Single-flight de `router.reload`: primera recarga inmediata; recargas concurrentes colapsadas en una al `onFinish`. Verificado con test.
- [ ] El reducer puro `conversationLiveReducer` cubre deterministamente: duplicados entre compositor optimista y eco Reverb, timestamps fuera de orden, resync de props tras `router.reload`, y expiración de typing. Verificado con tests unitarios.
- [ ] `useConversationsRealtime.ts` y los helpers extraídos son 100% SSR-safe (`isBrowser()` / `useEffect`): con `isBrowser() === false`, no lanzan y no tocan `window`/timers.
- [ ] `<MessageComposer>` no se remonta ante actualizaciones en vivo (`Index.composer-remount.test.tsx` en verde); `handleComposerMessageCreated` referencialmente estable.
- [ ] `inboxes`, `agents`, `contacts` son props opcionales de `ConversationsPageProps` en `@/types`; ningún módulo nuevo importa tipos desde `pages/Conversations/Index.tsx`.
- [ ] `SelectableInbox` y `TypingIndicatorEntry` viven en `conversation-utils.ts`; sólo `CreateConversationFormData` y `can_simulate_inbound` permanecen locales en `Index.tsx`.
- [ ] `git diff --name-only` confirma **0 cambios en `*.go`**, **0 cambios en `AppLayout.tsx` ni `Inboxes/Index.tsx`**, y **0 cambios en `docs/ui-specs/**`**.
- [ ] Existen y pasan los nuevos tests dedicados (`conversation-utils.test.ts`, `useConversationFilters.test.ts(x)`, `useConversationsRealtime.test.ts(x)`) y toda la suite previa (12 archivos / 112 tests) en verde, sin debilitar aserciones.
- [ ] Todos los gates CLI `exit 0`: `npm run types:check`, `npm run check` (`0 errors / 0 warnings`), `npm run build`, `npm run build:ssr`, `npx vitest run`.
- [ ] Clean Room/AGPLv3: no se referencia `.reversa/`, `_reversa_sdd/`, `_reversa_docs/`.

## 8. Implementation notes

> Propuesta de secuencia para quien convierta este plan en tareas; no es checklist fijo.

1. **Tipos primero**: añadir `inboxes?`, `agents?`, `contacts?` a `ConversationsPageProps` (conversation.ts) y verificar re-export en `@/types`.
2. **`conversation-utils.ts`**: hoistar mapas/constantes y helpers puros (extracción literal, sin lógica nueva), hoistear `SelectableInbox`/`TypingIndicatorEntry`, y **añadir el reducer puro** con sus tests deterministas — antes de tocar hooks, para que los tests de reducer aíslen la lógica.
3. **`buildFilterQueryParams`**: ampliar firma con additives opcionales + CSV; escribir el test de retrocompatibilidad (additives ausentes → salida igual a la actual) antes de conectar nada.
4. **`useConversationFilters.ts`**: extraer de `Index.tsx` L1268/L1293 y derivaciones L1465-L1501; añadir normalización y resync; test con `visit` mock.
5. **`ConversationBadges.tsx`**: extracción literal de L444-L638; comparar markup/casillas del DOM contra el original.
6. **`useConversationsRealtime.ts`**: extraer L826-L1229 al reducer + 3 efectos separados + guardas + single-flight; test de cada ciclo y del SSR guard.
7. **`Index.tsx`**: sustituir definiciones inline por imports; conservar JSX de las 3 secciones, los 9 `aria-label`, `createForm`, `POST /status`, `simulate-inbound`, paginación y `<MessageComposer>`; verificar `Index.composer-remount.test.tsx` en verde.
8. **Verificación final**: correr todos los gates CLI y documentar evidencia (exit codes y conteos) según `CONVENTIONS.md §9` (SDD Closure Discipline).

**Riesgos de ejecución a vigilar:**
- **Identidad de `handleComposerMessageCreated`**: cualquier callback creado en cada render que se pase a `<MessageComposer>` puede forzar remount — vigilar todas las deps de `useCallback`.
- **Recargas en tormenta**: sin single-flight, los 3 eventos post-COMMIT de `Assign`/`TakeControl` disparan 3 recargas; el patrón acordado lo colapsa.
- **`hasActiveFilters` con additives**: al normalizar, asegurarse de que la rama de filtros vigentes sigue derivando exactamente igual que hoy (tests de paginación cubren la navegación).
- **Boundary de `router.reload` inyectable**: el default debe ser `router.reload` real; el `onFinish` debe llegar al callback real para que el single-flight funcione en producción, no sólo en tests.
