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
2. **`resources/js/hooks/useConversationFilters.ts`** — estado de filtros normalizado, `hasActiveFilters`, construcción de URLs y navegación `router.get` (cambio/limpieza de filtros y construcción de URLs), con resincronización ante cambios de props `filters` desde Inertia.
3. **`resources/js/hooks/useConversationsRealtime.ts`** — dueño del estado en vivo (`liveConversations`, `liveSelectedConversation`, `typingIndicators`, `connectionStatus`, `liveAvailability`, `nowMs`), suscripciones Reverb, timer condicional de expiración de typing, timer *one-shot* de expiración de la ventana WhatsApp 24 h y recargas parciales ampliadas; transiciones vía reducer; 3 `useEffect` separados; guardas de cancelación; *single-flight* de `router.reload`.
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
| `ConversationLiveState` (**nuevo**, estado del reducer) | `liveConversations: Conversation[]`, `liveSelectedConversation: ConversationDetail \| null`, `typingIndicators: Record<string, TypingIndicatorEntry>`, `connectionStatus: ConnectionStatus`, `liveAvailability: string`, `tenantUuid: string \| null`, `nowMs: number` | Gobernado por el reducer puro; expuesto por `useConversationsRealtime`. `knownAgents` es **entrada** (opción), no estado del reducer | Ninguna (estado React en memoria) |
| `ConversationLiveAction` (**nuevo**, unión discriminada) | `sync-conversations` (acción única que reemplaza `resync-props`, con `tenantUuid?`/`initialAvailability?`), `upsert-conversation`, `apply-inbox-update`, `apply-conversation-update`, `apply-conversation-assign`, `merge-thread-message`, `upsert-attachment` (lleva `event: AttachmentUpdatedEvent`), `set-typing`, `expire-typing`, `set-connection-status`, `set-availability`, `set-clock` | Acción `dispatch`ada por suscripciones Reverb, temporizadores, resync de props | Ninguna |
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
/** Tipo único compartido por buildFilterQueryParams y buildConversationHref.
 *  `assigned_agent_uuid?: string | null` es compatible con ConversationFilters. */
export type ConversationFilterInput = {
  category: string;
  status: ConversationStatus | '';
  assigned_agent_uuid?: string | null;
  inbox_uuids?: string[];
  channels?: string[];
  tab?: ConversationTab | '';
  ai_state?: AIControlState | '';
  window?: ConversationWindowFilter | '';
  q?: string;
};

export function buildFilterQueryParams(filters: ConversationFilterInput): Record<string, string>;
/** Comparte ConversationFilterInput (tipo único) con buildFilterQueryParams. */
export function buildConversationHref(
  conversationUuid: string | null,
  filters: ConversationFilterInput,
): string;

// Mensajes / adjuntos (puros) — firmas REALES de Index.tsx, extracción literal
export function compareIsoTimestampsAsc(left: string, right: string): number;
export function upsertThreadMessage(messages: Message[], incoming: Message): Message[];
/** REAL (Index.tsx:301): opera sobre la lista de adjuntos, no sobre Message[]. */
export function upsertAttachmentOnMessage(
  attachments: Attachment[] | undefined,
  event: AttachmentUpdatedEvent,
): Attachment[];
export function sortConversationsByRecency(conversations: Conversation[]): Conversation[];

// Ventana WhatsApp 24 h — REAL (Index.tsx:283): incluye el guard solo-WhatsApp
export function isWhatsAppWindowExpired(conversation: Conversation | null, nowMs: number): boolean;
// IMPORTANTE: el guard `conversation.inbox.channel !== 'whatsapp' => false` es parte del contrato.
// No reducir el tipo a Pick<..., 'messaging_window_expires_at'>: rompería el guard.
// Agentes / errores / estilos derivados
export function resolveAgentSummary(...): /* firma actual */;
/** REAL: usa `isRecord` internamente (helper interno no exportado). */
export function extractSimulateErrorMessage(payload: unknown, fallback: string): string;
export function getStatusBadgeVariant(status: ConversationStatus): 'default' | 'secondary' | 'outline';
export function getConnectionDotClass(status: ConnectionStatus): string;
export function getAvailabilityDotClass(availability: /* actual */): string;

// Auxiliares internos (NO exportados, afinidad — ver §8)
function isRecord(value: unknown): value is Record<string, unknown>;
// Usados por extractSimulateErrorMessage (Index.tsx:382-403).

// Mapas base + constantes hoisted
export const CHANNEL_LABELS: Record<InboxChannel, string>;
export const CHANNEL_ICONS: Record<InboxChannel, LucideIcon>;
export const STATUS_LABELS: Record<ConversationStatus, string>;
export const DELIVERY_STATUS_LABELS: Record<MessageDeliveryStatus, string>;
export const TYPING_EXPIRY_MS: number;
/** Módulo-privado de conversation-utils.ts: viaja junto a formatUtcTimestamp. */
const UTC_TIMESTAMP_FORMATTER: Intl.DateTimeFormat;

// Tipos hoisted
export type SelectableInbox = ConversationInbox | Inbox;
export interface TypingIndicatorEntry { /* ver §2 */ }
```

**Reducer puro (contrato nuevo):**

```ts
export const initialConversationLiveState: ConversationLiveState;

export type ConversationLiveAction =
  | { type: 'sync-conversations'; conversations: Conversation[]; selected: ConversationDetail | null; tenantUuid?: string | null; initialAvailability?: string }
  | { type: 'upsert-conversation'; conversation: Conversation }
  | { type: 'apply-conversation-update'; /* payload del evento Reverb */ }
  | { type: 'apply-conversation-assign'; /* payload del evento Reverb */ }
  | { type: 'apply-inbox-update'; /* payload del evento Reverb */ }
  | { type: 'merge-thread-message'; message: Message }
  | { type: 'upsert-attachment'; messageUuid: string; event: AttachmentUpdatedEvent }
  | { type: 'set-typing'; entry: TypingIndicatorEntry }
  | { type: 'expire-typing'; nowMs: number }
  | { type: 'set-connection-status'; status: ConnectionStatus }
  | { type: 'set-availability'; availability: string }
  | { type: 'set-clock'; nowMs: number };

export function conversationLiveReducer(
  state: ConversationLiveState,
  action: ConversationLiveAction,
): ConversationLiveState;
```

Reglas invariantes del reducer (cubiertas por tests deterministas):

1. **Idempotencia ante duplicados** entre compositor optimista y eco Reverb: `merge-thread-message` y `upsert-attachment` no duplican por `uuid` (reutilizan `upsertThreadMessage`/`upsertAttachmentOnMessage`).
2. **Timestamps fuera de orden**: las actualizaciones de conversación respetan el orden por `updated_at` (reutilizando `compareIsoTimestampsAsc`); nunca retrocede un estado más nuevo.
3. **`sync-conversations` (acción única — reemplaza `resync-props`)** reemplaza lista y selección vigentes. Bloquea fugas de estado: conserva `typingIndicators` **solo si `state.liveSelectedConversation?.uuid === action.selected?.uuid`** (reload del mismo hilo); si el hilo cambió (o `selected === null`), `typingIndicators = {}`. `liveAvailability` se actualiza a `action.initialAvailability` cuando **cambia `action.tenantUuid` respecto al tenant anterior** *o* cuando **cambia `initialAvailability`** (paridad con `Index.tsx:728-730`, que resincroniza `liveAvailability` ante cambios de `membership?.availability` sin cambio de tenant); si ni tenant ni `initialAvailability` cambian, conserva el valor actual. Si cambia el tenant, además `typingIndicators = {}`. `connectionStatus` se conserva.
4. **Expiración de typing**: `expire-typing` elimina entradas con `expiresAt <= nowMs`; si no hay cambios devuelve la **misma referencia** de estado (evita renders/latidos innecesarios).
5. **Atomicidad**: cada acción produce una sola nueva referencia de estado; lista, hilo y typing cambian coordinados. `merge-thread-message` replica la actualización atómica de `Index.tsx:1230`: actualiza `liveSelectedConversation.messages` **y**, si `message.direction === 'outbound'`, actualiza `last_message_at`/`updated_at` de la entrada correspondiente en `liveConversations` y reordena con `sortConversationsByRecency`.
6. **Agentes como input, no estado**: el catálogo de agentes **no** vive en `ConversationLiveState`. El hook lo deriva de la opción `agents` **más** los `assigned_agent` de `liveConversations` y los `assigned_agent`/`sender_agent` del hilo seleccionado (paridad `Index.tsx:738-763`), y resuelve con ese catálogo antes de `dispatch`. Las acciones que hoy llaman `resolveAgentSummary` (`Index.tsx:950, 1047, 1092, 1126, 1189`) reciben el `Agent | null` **ya resuelto** en su payload (`apply-conversation-assign`, `merge-thread-message`, `set-typing`), o equivalentemente los campos crudos del evento junto a los agentes necesarios; el reducer **nunca** consulta un catálogo global.
7. **`upsert-conversation` vs `apply-conversation-update`**: `upsert-conversation` **inserta o reemplaza** un elemento de `liveConversations` por `uuid` (creación no observada por reload); `apply-conversation-update` **fusiona campos** de un evento `ConversationUpdatedEvent` sobre el elemento existente y respeta el orden por `updated_at`. `apply-conversation-assign` fusiona sólo el agente/estado de asignación.
8. **Reloj (`nowMs`) y expiración de ventana 24 h**: `nowMs: number` es estado del reducer y se actualiza con `set-clock` (`{ type: 'set-clock'; nowMs: number }`), que devuelve `{ ...state, nowMs }`. Se despacha (a) al cambiar la conversación seleccionada (paridad `Index.tsx:700`) y (b) desde el timer *one-shot* que dispara al cruzar `messaging_window_expires_at + 50`. `isWhatsAppWindowExpired(conversation, nowMs)` se evalúa **en render** con el `nowMs` vigente (paridad `Index.tsx:1496`), de modo que el cruce del umbral re-renderiza y deshabilita el composer. `set-clock` **no** es un tick periódico: no hay `setInterval` de 1 Hz incondicional.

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
  /** Inyección opcional para test; default: router.get de @inertiajs/react.
   *  Firma alineada con router.get(url, data, options) — ver §8 (hardening-regression). */
  visit?: (
    url: string,
    data?: Record<string, string>,
    options?: { preserveState?: boolean; preserveScroll?: boolean; replace?: boolean },
  ) => void;
}

export interface UseConversationFiltersResult {
  normalizedFilters: ConversationFilters;          // entradas normalizadas (trim, colapso de vacíos)
  hasActiveFilters: boolean;                       // derivado de normalizedFilters
  applyFilters: (next: ConversationFilters) => void;   // router.get(url, buildFilterQueryParams(...), {preserveState,preserveScroll,replace})
  clearFilters: () => void;                            // router.get(url, {}, {preserveState,preserveScroll,replace})
  buildHref: (conversationUuid: string | null) => string;  // para <Link href>, NO navega
}

export function useConversationFilters(
  options: UseConversationFiltersOptions,
): UseConversationFiltersResult;
```

Requisitos:

- **No** invoca `usePage()` internamente (recibe `filters` por opciones) → SSR-safe y testeable en aislamiento.
- **Normaliza** las entradas antes de derivar `hasActiveFilters`: `trim` de `category` y `assigned_agent_uuid`, colapso de `''` en escalares, y omisión de arreglos vacíos. Con additives ausentes, `hasActiveFilters` se calcula **idénticamente** a hoy (`Boolean(category.trim() || status || (assigned_agent_uuid ?? '').trim())`) .
- **Resincronización limpia**: un `useEffect` sincroniza el estado derivado cuando cambian las props `filters` desde Inertia (navegación Back/Forward), sin perder estado ni reintroducir valores obsoletos.
- Navegación vía `visit` inyectable (default `router.get`) con la firma completa `(url, data, options)`; el hook emite exactamente `{ preserveState: true, preserveScroll: true, replace: true }`, como hoy en `Index.tsx:1268` y `:1293`.
- **Corrección de alcance (verificado):** la **selección de hilo** y la **paginación** NO usan `router.get` — son `<Link href={...} preserveState preserveScroll>` (L2099, L2195, L2211, L2266). Por tanto el hook solo expone `applyFilters`/`clearFilters`/`buildHref`; los `<Link>` siguen en el JSX de `Index.tsx`. No se introducen `selectConversation` ni `goToPage`.

### 3.4 Hook `resources/js/hooks/useConversationsRealtime.ts`

```ts
export interface UseConversationsRealtimeOptions {
  activeTenantUuid: string | null;
  selectedConversationUuid: string | null;
  /** Props iniciales/normalizadas desde Inertia para resync. */
  conversations: Conversation[];
  selectedConversation: ConversationDetail | null;
  filters: ConversationFilters;
  /** Base del catálogo de agentes; el hook lo COMBINA con los assigned_agent/sender_agent observados. */
  agents: Agent[];
  /** Disponibilidad inicial (membership?.availability ?? 'offline'); el hook la posee. */
  initialAvailability: string;
  /** Inyección opcional para test; default: router.reload de @inertiajs/react. */
  reload?: (options: { only: string[]; onFinish?: () => void }) => void;
}

export interface UseConversationsRealtimeResult {
  liveConversations: Conversation[];
  liveSelectedConversation: ConversationDetail | null;
  typingIndicators: Record<string, TypingIndicatorEntry>;
  connectionStatus: ConnectionStatus;
  /** Poseído por el hook: heartbeat + onAvailabilityUpdated. Index.tsx sólo lo renderiza. */
  liveAvailability: string;
  /** Reloj de render: cambia en cambio de conversación y al expirar la ventana WhatsApp 24 h. */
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
  3. **Timers (dos mecanismos, ambos en `useEffect` y SSR-guarded con `isBrowser()`)**:
     - **Typing (condicional)**: `setInterval` de 1 s que **sólo se crea si `typingIndicators` tiene entradas** (`entries.length === 0 → return`), con dependencia `[typingIndicators]`. Despacha `expire-typing`; `expire-typing` devuelve la misma referencia si no hay cambios. **No** hay tick incondicional 1 Hz.
     - **Ventana WhatsApp 24 h (*one-shot*)**: paridad literal con `Index.tsx:704-727`. Si `liveSelectedConversation?.inbox.channel === 'whatsapp'` y `messaging_window_expires_at` está en el futuro, programa `window.setTimeout(..., Math.min(expiresMs - Date.now() + 50, 2_147_483_647))` que despacha `set-clock` con `Date.now()`; cleanup con `clearTimeout`. Dependencia `[liveSelectedConversation]`. Al cruzar el umbral, `isWhatsAppWindowExpired(liveSelectedConversation, nowMs)` pasa a `true` en render y `<MessageComposer outboundDisabled>` se deshabilita **sin** necesidad de otro render externo.
     - Al cambiar de conversación se despacha `set-clock` (paridad `Index.tsx:700`).
- **Guardas de cancelación** (`let active = true` + cleanup) en cada efecto: descartan callbacks tardíos al cambiar rápido de conversación (`if (!active) return;`), y todos los cleanups liberan suscripciones/timers correctamente.
- **Recargas parciales ampliadas** (cierre del riesgo #5): `reload({ only: ['conversations', 'tab_counts', 'filtered_total', 'inboxes'], onFinish })` en los 3 puntos Reverb (hoy `Index.tsx` L916, L925, L966).
- ***Single-flight* de `router.reload`**: la **primera** recarga se dispara **de inmediato** (sin retardo artificial, preserva el comportamiento síncrono observable). Si llegan múltiples eventos Reverb mientras una recarga está en vuelo (p. ej. los 3 eventos post-COMMIT de `Assign`/`TakeControl`), se **colapsan en una sola recarga adicional** al finalizar (`onFinish`). Un `reloadInFlight`+`reloadQueued` en refs controla esto.
- **Guarda anti-trabazón sin timeout**: `reload(...)` se invoca dentro de `try/catch` síncrono; si lanza (excepción síncrona, único caso en que Inertia no invoca `onFinish`), se libera `reloadInFlight = false` y se **descarta `reloadQueued` sin recursión** (se registra en el próximo evento Reverb, nunca bucle infinito). **No** se usa `setTimeout` de rescate (evita timers en jsdom y recargas duplicadas si la respuesta real tarda).
- **Callbacks referencialmente estables** (`useCallback`), **incluyendo `handleComposerMessageCreated`**, con deps correctas para no crear nuevos objetos en cada render — protege `Index.composer-remount.test.tsx`.
- **SSR-safe sin `ssr.tsx`**: ningún acceso a `window`/`document`/timers fuera de `useEffect` o sin `isBrowser()`.
- **CONSTRAINT de imports de `@/lib/realtime`**: los 4 `Index.*.test.tsx` mockean exactamente **7 exports** (`getRealtimeConnectionStatus`, `getRealtimeSocketId`, `isBrowser`, `onRealtimeConnectionChange`, `readCsrfHeaders`, `subscribeConversation`, `subscribeTenantInboxes`). `useConversationsRealtime.ts` **no puede importar ningún otro export** de `@/lib/realtime` (fallarían los 4 test files por export faltante), salvo que en la misma tarea se amplíen los 4 mocks. `startPresenceHeartbeat` viene de `@/lib/presence` (mockeado aparte).
- **Flujos legados verificados (`Index.tsx:1363-1464`) — NO necesitan callbacks del hook:** `handleStatusTransition` usa `router.post(.../status, { status }, { preserveState, preserveScroll, onStart, onError, onFinish })` y no toca estado en vivo (la transición llega por Reverb); `handleSimulateInboundSubmit` usa `fetch(.../simulate-inbound)` + estados locales (`setSimulateError`, `setSimulateNotice`) y tampoco dispara `reload` ni muta estado en vivo. Ninguno requiere un `requestReload` expuesto: sus estados locales (`statusActionError`, `isSimulating`, `simulateBody`, etc.) permanecen en `Index.tsx` como legado. **No** se añade `requestReload` al resultado del hook (evita superficie innecesaria).

### 3.5 Componente `resources/js/components/conversations/ConversationBadges.tsx`

```tsx
export function AgentKindBadge(props: /* igual a Index.tsx L444 */): JSX.Element;
export function DeliveryStatusIndicator(props: /* igual a Index.tsx L459 */): JSX.Element | null;
export function InboxHistoryBadges(props: /* igual a Index.tsx L488 */): JSX.Element | null;
export function MessageAttachments(props: /* igual a Index.tsx L509 */): JSX.Element | null;
```

Preservan **exactamente** markup, clases y atributos accesibles (`aria-label`, `title`, `data-*`, `role`).

### 3.6 Errores

- `extractSimulateErrorMessage` conserva su comportamiento de `Index.tsx` L382 (sanitización del mensaje en el simulador). El contrato de sanitización en el **servidor** (`handlers/conversations/index.go:894`, `sanitizeLastError`, con `clientSafeDeliveryErrorMsg` en :892) no cambia y no se toca.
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
| D8 | ***Single-flight* de `router.reload`** vía `reload?: ({ only, onFinish }) => void` unificado (Inertia real: `onFinish` va en el mismo objeto). `try/catch` síncrono anti-trabazón, sin timeout. | Evita tormenta de recargas ante eventos post-COMMIT; `onFinish` es por-llamada, no registro global; excepción síncrona es el único caso sin `onFinish`. |
| D9 | `inboxes`/`agents`/`contacts` → props **opcionales** de `ConversationsPageProps` en `@/types`. | Dominio real para Olas 3A/3B/4; opcionales para retrocompatibilidad; ningún componente futuro importa de `pages/`. |
| D10 | `CreateConversationFormData` y `can_simulate_inbound` permanecen **legales** en `Index.tsx`. | Retiro en Ola 4; no contaminar el dominio con legado. |
| D11 | `SelectableInbox` y `TypingIndicatorEntry` se **hoistean** a `conversation-utils.ts`. | Son del dominio de los módulos nuevos; reutilizables por Olas futuras. |
| D12 | `useConversationsRealtime` **posee y devuelve** `liveAvailability` y `connectionStatus` (heartbeat + `onAvailabilityUpdated` + `onRealtimeConnectionChange`); `Index.tsx` sólo los renderiza. | Evita duplicar callbacks/suscripciones; `liveAvailability` sigue en `Index.tsx` obligaría a re-suscribir. |
| D13 | **Dos timers distintos, ambos preservados**: (a) typing condicional (`setInterval` 1 s sólo con `typingIndicators` no vacío, dep `[typingIndicators]`) y (b) **ventana WhatsApp 24 h *one-shot*** (`setTimeout` a `expiresMs - now + 50`, cap `2_147_483_647`, dep `[liveSelectedConversation]`) que despacha `set-clock`; `nowMs` es estado del reducer y `isWhatsAppWindowExpired` se evalúa en render. **Sin** tick 1 Hz incondicional. | Paridad literal con `Index.tsx:661-662, 700, 704-727, 1496`. Sin el *one-shot*, el composer no se deshabilitaría al cruzar el umbral sin otro render (regresión conductual). El tick 1 Hz sigue siendo mejora candidata de Ola 3A. |
| D14 | `isWhatsAppWindowExpired(conversation: Conversation \| null, nowMs)` y `upsertAttachmentOnMessage(attachments, event)` se extraen con su **firma real** (extracción literal). | Firmas reales de `Index.tsx:283` y `:301`; el guard `inbox.channel !== 'whatsapp'` y el retorno `Attachment[]` son contrato, no detalle. |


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
    liveAvailability: string;
    tenantUuid: string | null;
    nowMs: number;                       // reloj de render (window.setTimeout one-shot 24h + cambio de hilo)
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

            const isOutbound = action.message.direction === 'outbound';
            // Atomicidad (paridad con Index.tsx:1230): el outbound del compositor también
            // actualiza recencia en la lista y reordena.
            const liveConversations = isOutbound
                ? sortConversationsByRecency(
                      state.liveConversations.map((conv) =>
                          conv.uuid === current.uuid
                              ? {
                                    ...conv,
                                    last_message_at: action.message.created_at,
                                    updated_at: action.message.created_at,
                                }
                              : conv,
                      ),
                  )
                : state.liveConversations;

            return {
                ...state,
                liveConversations,
                liveSelectedConversation: {
                    ...current,
                    last_message_at: isOutbound ? action.message.created_at : current.last_message_at,
                    messages,
                },
            };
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
        case 'sync-conversations': {
            const sameThread = state.liveSelectedConversation?.uuid === action.selected?.uuid;
            const tenantChanged =
                action.tenantUuid !== undefined && action.tenantUuid !== state.tenantUuid;
            // Paridad Index.tsx:728-730: la disponibilidad se resincroniza también cuando cambia
            // membership?.availability SIN cambio de tenant (Back/Forward tras POST /presence/availability).
            const availabilityChanged =
                action.initialAvailability !== undefined &&
                action.initialAvailability !== state.liveAvailability;
            return {
                ...state,
                liveConversations: action.conversations,
                liveSelectedConversation: action.selected,
                tenantUuid: action.tenantUuid ?? state.tenantUuid,
                // Fuga bloqueada: sólo se conserva typing del MISMO hilo y MISMO tenant.
                typingIndicators: sameThread && !tenantChanged ? state.typingIndicators : {},
                connectionStatus: state.connectionStatus,
                liveAvailability:
                    tenantChanged || availabilityChanged
                        ? (action.initialAvailability ?? state.liveAvailability)
                        : state.liveAvailability,
            };
        }
        case 'set-clock':
            return { ...state, nowMs: action.nowMs };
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
const mountedRef = useRef(true);
useEffect(() => {
    mountedRef.current = true;
    return () => { mountedRef.current = false; };   // onFinish tardío no invoca una recarga encolada
}, []);

const scheduleReload = useCallback(() => {
    if (!mountedRef.current) return;                // desmontado: nada que encolar
    if (reloadInFlight.current) {
        reloadQueued.current = true;                // colapso: se ejecuta 1 sola al finalizar
        return;
    }
    reloadInFlight.current = true;
    try {
        reload({
            only: ['conversations', 'tab_counts', 'filtered_total', 'inboxes'],
            onFinish: () => {                       // onFinish vive en el MISMO objeto (Inertia real)
                reloadInFlight.current = false;
                if (reloadQueued.current && mountedRef.current) {
                    reloadQueued.current = false;
                    scheduleReload();
                }
            },
        });
    } catch {
        // Único caso sin onFinish: excepción síncrona. Libera y descarta la cola SIN recursión
        // (si `reload` lanza de nuevo, se registra en el próximo evento — nunca bucle infinito).
        reloadInFlight.current = false;
        reloadQueued.current = false;
    }
}, [reload]);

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

useEffect(() => {                                   // vida 3a: typing condicional (SSR-safe)
    if (!isBrowser()) return;
    if (Object.values(typingIndicators).length === 0) return;   // igual que hoy: early-return si vacío
    const id = window.setInterval(() => {
        dispatch({ type: 'expire-typing', nowMs: Date.now() });
    }, 1000);
    return () => window.clearInterval(id);
}, [typingIndicators]);                             // dep [typingIndicators], como Index.tsx:1228

useEffect(() => {                                   // vida 3b: ventana WhatsApp 24h, one-shot (Index.tsx:704-727)
    if (!isBrowser()) return;
    const conv = liveSelectedConversation;
    if (!conv || conv.inbox.channel !== 'whatsapp') return;
    const expiresAt = conv.messaging_window_expires_at;
    if (!expiresAt) return;
    const expiresMs = Date.parse(expiresAt);
    const currentNow = Date.now();
    if (Number.isNaN(expiresMs) || expiresMs <= currentNow) return;
    const delayMs = Math.min(expiresMs - currentNow + 50, 2_147_483_647);
    const timer = window.setTimeout(() => dispatch({ type: 'set-clock', nowMs: Date.now() }), delayMs);
    return () => window.clearTimeout(timer);
}, [liveSelectedConversation]);                     // dep [liveSelectedConversation], como Index.tsx:727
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
- [ ] Single-flight de `router.reload` vía `reload?: ({ only, onFinish }) => void` unificado (onFinish en el mismo objeto): primera recarga inmediata; concurrentes colapsadas en una al `onFinish`; `try/catch` síncrono libera `reloadInFlight` y descarta la cola **sin recursión**; `mountedRef` impide recargas encoladas tras desmontaje. Verificado con test.
- [ ] `sync-conversations` es la **única** acción de resync (sin `resync-props`); conserva `typingIndicators` sólo si el hilo seleccionado es el mismo, lo limpia a `{}` al cambiar de hilo/tenant, y actualiza `liveAvailability` a `initialAvailability` cuando cambia `activeTenantUuid` **o** cuando cambia `initialAvailability` (mismo tenant, paridad con `Index.tsx:728-730`).
- [ ] El reducer no consulta catálogo de agentes: las acciones de asignación/typing/mensaje reciben el `Agent \| null` ya resuelto (el hook resuelve con su catálogo combinado antes de `dispatch`).
- [ ] `upsert-conversation` y `apply-conversation-update` tienen semántica distinta: upsert inserta/reemplaza por `uuid`; update fusiona campos respetando `updated_at`.
- [ ] `merge-thread-message` actualiza atómicamente `liveSelectedConversation.messages` **y** la recencia (`last_message_at`/`updated_at` + `sortConversationsByRecency`) en `liveConversations` cuando el mensaje es `outbound` (paridad con `Index.tsx:1230`).
- [ ] `buildFilterQueryParams` y `buildConversationHref` comparten un único `ConversationFilterInput` (con `assigned_agent_uuid?: string | null`, compatible con `ConversationFilters`).
- [ ] `upsert-attachment` del reducer recibe `event: AttachmentUpdatedEvent` y reutiliza `upsertAttachmentOnMessage` (paridad con D14).
- [ ] `useConversationFilters` expone `applyFilters`/`clearFilters`/`buildHref` con `visit?: (url, data?, options?) => void` inyectable (default `router.get`), emitiendo `{ preserveState: true, preserveScroll: true, replace: true }`; la selección de hilo y la paginación siguen siendo `<Link>` en el JSX (no se introducen `selectConversation`/`goToPage`).
- [ ] `useConversationsRealtime` **posee y devuelve** `liveAvailability`, `connectionStatus` y `nowMs`; `Index.tsx` sólo los renderiza. `agents` entra como opción para `resolveAgentSummary`, y el catálogo de resolución **combina** `agents` + `assigned_agent` de `liveConversations` + `assigned_agent`/`sender_agent` del hilo seleccionado (paridad `Index.tsx:738-763`), para no degradar los resúmenes de eventos Reverb.
- [ ] El timer de typing es **condicional** (early-return si `typingIndicators` vacío, dep `[typingIndicators]`, tick 1 s), preservando el comportamiento actual; no hay tick incondicional 1 Hz.
- [ ] Se preserva el timer *one-shot* de la ventana WhatsApp 24 h (`setTimeout` a `expiresMs - now + 50` con cap `2_147_483_647`, dep `[liveSelectedConversation]`, cleanup `clearTimeout`), y existe el estado `nowMs` con la acción `set-clock`; al cruzar el umbral, `isWhatsAppWindowExpired(..., nowMs)` pasa a `true` en render y `<MessageComposer outboundDisabled>` se deshabilita sin otro render externo.
- [ ] Al cambiar la conversación seleccionada se despacha `set-clock` (paridad `Index.tsx:700`).
- [ ] `buildConversationHref` comparte el tipo de filtros `000200` (additives opcionales) con `buildFilterQueryParams`.
- [ ] `UTC_TIMESTAMP_FORMATTER` vive en `conversation-utils.ts` junto a `formatUtcTimestamp`; `isRecord` viaja a `conversation-utils.ts` (interno); `trimToUndefined`, `readErrorFromRecord`, `parseJsonSafe` permanecen locales en `Index.tsx`.
- [ ] `useConversationsRealtime.ts` **no** importa exports de `@/lib/realtime` fuera de los 7 ya mockeados (o se amplían los 4 mocks en la misma tarea).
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
4. **`useConversationFilters.ts`**: extraer de `Index.tsx` L1268/L1293 (las **dos** llamadas `router.get`: `applyFilters` y `clearFilters`) y de las **derivaciones** L1465-L1501 (`hasActiveFilters`, `activeTypers`, `pageTitle`, `isWhatsappExpired`, etc.). La selección de hilo y la paginación son `<Link>` (L2099, L2195, L2211, L2266) y **permanecen en el JSX**. Añadir normalización y resync; test con `visit` mock respetando `(url, data, options)`.
5. **`ConversationBadges.tsx`**: extracción literal de L444-L638; comparar markup/casillas del DOM contra el original.
6. **`useConversationsRealtime.ts`**: extraer L826-L1229 al reducer + 3 efectos separados + guardas + single-flight; test de cada ciclo y del SSR guard.
7. **`Index.tsx`**: sustituir definiciones inline por imports; conservar JSX de las 3 secciones, los 9 `aria-label`, `createForm`, `POST /status`, `simulate-inbound`, paginación y `<MessageComposer>`; verificar `Index.composer-remount.test.tsx` en verde. **Al retirar `ConversationsIndexPageProps`**, la prop legada `can_simulate_inbound?: boolean` debe seguir tipada en la página: usar `ConversationsPageProps & { can_simulate_inbound?: boolean }` como tipo de props del componente (o un alias local con ese nombre si se prefiere), sin reintroducir el tipo local completo.
8. **Verificación final**: correr todos los gates CLI y documentar evidencia (exit codes y conteos) según `CONVENTIONS.md §9` (SDD Closure Discipline).

**Riesgos de ejecución a vigilar:**

- **Identidad de `handleComposerMessageCreated`**: cualquier callback creado en cada render que se pase a `<MessageComposer>` puede forzar remount — vigilar todas las deps de `useCallback` (hoy `useCallback(..., [])`; mantener deps vacías).
- **Exports mockeados de `@/lib/realtime`**: los 4 `Index.*.test.tsx` mockean 7 exports exactos. Un import extra de `@/lib/realtime` en `useConversationsRealtime.ts` rompe los 4 test files. `startPresenceHeartbeat` viene de `@/lib/presence` (mockeado aparte).
- **Contratos estrictos de `router.get`/`router.post`**: `Index.hardening-regression.test.tsx` aserta URLs, payloads y opciones exactas (`{ preserveState: true, preserveScroll: true, replace: true }`) — la refactorización de `useConversationFilters` debe producirlas idénticas.
- **Spy estricto de `console.error`**: `Index.hardening-regression.test.tsx` falla si React emite cualquier warning (deps de hooks, actualización tras unmount, `key` faltante). Los dos timers y las guardas de cancelación deben evitar warnings.
- **Auxiliares legados (`trimToUndefined`, `readErrorFromRecord`, `parseJsonSafe`)**: se quedan en `Index.tsx` porque solo los usa el flujo legado (verificado: `trimToUndefined` sólo en `handleCreateSubmit` L1326-1347; `readErrorFromRecord` en `createForm.errors` L1384/1472-1478; `parseJsonSafe` en `simulate-inbound` L1447). `buildFilterQueryParams` usa `.trim()` directo, no `trimToUndefined` → no hay acoplamiento real con `conversation-utils.ts`.
- **Timer *one-shot* 24 h**: sin él, el composer no se deshabilita al cruzar el umbral sin otro render (regresión conductual). Su `useEffect` depende de `[liveSelectedConversation]` y debe estar dentro de `isBrowser()`; el `clearTimeout` es obligatorio para no dejar timers vivos tras desmontaje.
- **Mocks de `router.reload` y `onFinish`**: el objeto recibido por el spy ahora incluye `onFinish` en su forma (`{ only, onFinish }`), lo que cambia la shape asertada. Cualquier test que emita **2+ eventos de recarga** debe invocar `onFinish` en su mock para liberar `reloadInFlight` (si no, la 2ª recarga queda encolada y nunca se ejecuta). Los mocks existentes (`reload: vi.fn()`) no asertan `only`, así que no requieren cambios; los nuevos tests de single-flight sí deben llamar `onFinish`.
- **Recargas en tormenta**: sin single-flight, los 3 eventos post-COMMIT de `Assign`/`TakeControl` disparan 3 recargas; el patrón acordado lo colapsa.
- **`hasActiveFilters` con additives**: al normalizar, asegurarse de que la rama de filtros vigentes sigue derivando exactamente igual que hoy (tests de paginación cubren la navegación).
- **Boundary de `router.reload` inyectable**: el default debe ser `router.reload` real; `onFinish` debe llegar al callback real para que el single-flight funcione en producción, no sólo en tests.
- **Firmas reales al extraer**: `isWhatsAppWindowExpired` (guard solo-WhatsApp) y `upsertAttachmentOnMessage` (`Attachment[]`, no `Message[]`) deben copiarse literalmente; reducir el tipo del primero rompe el guard.
