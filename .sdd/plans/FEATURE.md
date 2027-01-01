---
description: Feature plan — Ola 3B (2B-2B.3B): sistema modular de Filtros Reactivos (/conversations) con <FiltersContent/> compartido en Sidebar colapsable Desktop y Bottom Sheet Mobile 85dvh, retiro del puente legacy de filtros en <aside>, e infraestructura de validación real en navegador con Playwright (@playwright/test) Desktop + Mobile.
category: SDD
run_ui: true
---

# Feature Plan

## 0. Summary

Ola 3B entrega el **sistema modular de Filtros Reactivos** de `/conversations`: un único `<FiltersContent/>` compartido, montado en un **Sidebar colapsable en Desktop (`≥768px`)** y en un **Bottom Sheet `85dvh` en Mobile (`<768px`)**, que expone las seis secciones de filtrado sobre los tipos reales de `@/types` y reemplaza el puente legacy de filtros que hoy vive en `<aside>`. En paralelo se incorpora la **infraestructura oficial de validación en navegador con Playwright (`@playwright/test`)** exigida por `FRONTEND_UI.md`, con proyectos Desktop `1280×800` y Mobile `390×844`.

El valor es de usuario final y de proceso: el agente de soporte obtiene filtrado completo (canales, inboxes, modo de atención IA, estado, ventana 24h, categoría, agente) sin cambiar de contexto ni perder el scroll del hilo, y el proyecto pasa a tener verificación real de layout computado (`@container`, `85dvh`, overflow horizontal) además de la base Vitest `jsdom` existente.

**Guardrail rector:** solo frontend + tooling E2E. **0 cambios en Backend Go** (`*.go`, migraciones, rutas). Todos los filtros `000200` (`inbox_uuids`, `channels`, `tab`, `ai_state`, `window`, `category`, `q`, `status`, `assigned_agent_uuid`) ya existen en `GET /conversations` y se serializan en CSV canónico vía `buildFilterQueryParams`.

---

## 1. Scope

### In scope

1. **Infraestructura Playwright**
   - Instalar `@playwright/test` en `devDependencies` (única dependencia nueva permitida).
   - `playwright.config.ts` con specs en `e2e/` (`*.spec.ts`), proyectos/perfiles explícitos **Desktop `1280×800`** y **Mobile `390×844`**, `webServer` que sirve el **build compilado** (`npm run build && npm run preview`, puerto `4173`, leyendo `public/build/manifest.json`) de forma autónoma — **no** dev server, para no depender del preamble de `@react-refresh`/`/@vite/client`; artefactos `test-results/` y `playwright-report/` (ignorados en `.gitignore`).
   - Scripts `test:e2e` **y `preview`** (`vp preview`) en `package.json` — `preview` no existe hoy y el `webServer` lo necesita.
   - Aislamiento total: `e2e/**` y `*.spec.ts` fuera de `vitest.config.ts` y del glob de páginas Inertia en `vite.config.ts`; **0 chunks `*.test*` / `*.spec*`** en `public/build/` y `bootstrap/ssr/`.
   - `types:check` y `npm run check` ampliados para cubrir `e2e/` **y** `playwright.config.ts`: se añaden `"e2e/**/*.ts"` y `"playwright.config.ts"` directamente al `include` de `tsconfig.json` (que hoy solo lista `resources/js/**/*.ts`, `resources/js/**/*.tsx` y `vite.config.ts`) — **no** crear un `tsconfig.e2e.json` aparte. `tsconfig.json` ya tiene `"types": ["vite/client", "node"]`, suficiente para `@playwright/test`. No aflojar `strict` (`0 any`, `0 @ts-ignore`, `0 eslint-disable`, `0 errors / 0 warnings`), y `lint.ignorePatterns` no debe excluir `e2e/` ni `playwright.config.ts`.

2. **Componente compartido `<FiltersContent/>`** (`resources/js/components/conversations/FiltersContent.tsx`)
   Componente único, reutilizable y **desacoplado de `usePage()`** (recibe todo por props tipadas), que renderiza las seis secciones derivadas de los ASTs `03-desktop-filters-sidebar` y `06-mobile-filters-sheet`:

   | # | Sección | Filtro(s) | Controles (AST) |
   |---|---|---|---|
   | 1 | **Channels & Inboxes** | `channels`, `inbox_uuids` | `All inboxes` toggle (`toggle-all-inboxes-btn`), búsqueda `Filter inboxes` (`inbox-filter-search`), checklist agrupada por canal (`inbox-checklist`) con micro-ícono `--channel-*`, nombre de inbox y `open_count` (`tabular-nums`); hint `N inboxes selected · Showing 3 in ribbon (+N more)` |
   | 2 | **Handling Mode** | `ai_state` | `All` + `ai_active` (etiqueta `Sofía IA`, `--ai-*`) + `ai_paused` (`AI Paused`, `--warning-*`) + `human` (neutro) |
   | 3 | **Status** | `status` | `open` / `abandoned` / `resolved` (**nunca `Pending`**), con contador opcional `tabular-nums` |
   | 4 | **WhatsApp 24h Window** | `window` | `Any` (sin valor) / `Expiring (<4h)` → `expiring` / `24h Expired` → `expired`. **Nota de trazabilidad:** `REQUIREMENTS.md §4.2` menciona "(p. ej. `All`, activa, por vencer `<4h`, expirada)"; el tipo real `ConversationWindowFilter` es `'expiring' \| 'expired'`, así que **no se inventa `'active'`** — `Any` es la ausencia de valor |
   | 5 | **Category** | `category` | Campo controlado con etiqueta accesible (`Category` / `Categoría`), normalizado con `trim`, con sugerencias/`<datalist>` alimentadas por el prop `categories?: readonly string[]` (que `Index.tsx` deriva de `discoveredCategories`, conservado) |
   | 6 | **Assigned Agent** | `assigned_agent_uuid` | Selector accesible (`Select` shadcn/ui) con `All agents` + agentes activos disponibles (preservando compatibilidad por UUID). **Destino de `CUSTOM_AGENT_FILTER_SENTINEL`:** la constante de `Index.tsx` solo se usaba en el `<aside>` legacy, así que se elimina junto con él; el selector **debe** seguir aceptando un UUID que no esté en `agents` (p. ej. `assigned_agent_uuid: 'agent-123'` en `Index.hardening-regression.test.tsx`) sin descartarlo ni romper el badge de conteo: si `draft.assigned_agent_uuid` no existe en `agents`, renderizar un `<SelectItem>` **fallback** con ese UUID como `value` (evita que Radix muestre el select vacío o pierda el valor) |

   - **Contrato de aplicación/limpieza:**
     - `Apply` / CTA del Sheet → `applyFilters(next)` (normaliza y serializa vía `buildFilterQueryParams`).
     - `Clear all` del panel (`clear-all-filters-btn` / `sheet-clear-all`) → limpia **solo** los filtros gestionados por el panel (`inbox_uuids`, `channels`, `ai_state`, `status`, `window`, `category`, `assigned_agent_uuid`) y **preserva `tab` y `q`** (contrato `clearPanelFilters`). El contenedor **también limpia su `draft` local** (dejando `tab` y `q` intactos) en el mismo handler, para que la UI no muestre controles marcados tras el reset.
   - Solo **una instancia activa** de controles de formulario en el DOM a la vez (sin labels/IDs duplicados entre Desktop y Mobile). Además, `<FiltersContent/>` **debe** usar un prefijo de IDs distinto al del ribbon — `InboxScopeRibbon` genera `id="inbox-scope-${inbox.uuid}"`, así que el panel usa p. ej. `filters-inbox-${inbox.uuid}` o `useId()` (D18).
   - **Reutilización de constantes existentes:** importar `CHANNEL_ICONS`, `CHANNEL_COLOR_CLASSES`, `CHANNEL_LABELS`, `STATUS_LABELS` y el tipo `SelectableInbox` desde `resources/js/lib/conversation-utils.ts` **sin redefinir mapas locales** de canales o estados.

3. **Contenedores responsivos**
   - `FiltersSidebar` (Desktop `≥768px`, `03-desktop-filters-sidebar`): sidebar izquierdo de `~290px`, `shrink-0 border-r border-border bg-surface`, ubicado **debajo de `InboxScopeRibbon` + `ConversationsToolbar`**; al abrirse **empuja horizontalmente** a `ThreadList` (que activa su degradación `@container` sin recortar controles ni generar scroll horizontal) y tiene scroll vertical interno (`min-h-0 overflow-y-auto`). Pie con `Showing N matching conversations` (`drawer-footer-count`) y botón primario **`Apply filters`** que aplica el borrador (D11).
   - `FiltersSheet` (Mobile `<768px`, `06-mobile-filters-sheet`): primitiva `Sheet` (`side="bottom"`, ya define `max-h-[85dvh] rounded-t-xl`), altura **`85dvh`**, velo oscuro, drag handle, cuerpo scrolleable (`flex-1 min-h-0 overflow-y-auto`), footer fijo con `pb-[env(safe-area-inset-bottom)]` conteniendo **`Clear all`** y el CTA primario, cuyo texto es **consciente del borrador**: `Show {filtered_total} threads` cuando el borrador coincide con lo aplicado, y `Apply filters` / `Aplicar filtros` (sin `N`) cuando hay cambios pendientes (D12).
   - Estado de apertura controlado desde `Conversations/Index.tsx` vía `[Filters (N)]` en `ConversationsToolbar`; cierre por `Esc`, botón cerrar y al confirmar en Mobile.

4. **Integración en `Conversations/Index.tsx` + retiro del puente legacy**
   - Eliminar el bloque `<aside aria-label="Advanced filters">` y sus estados: `isLegacyFiltersOpen`, `filterCategory`, `filterStatus`, `filterAgentUuid`, `isCustomAgentFilter`. **`discoveredCategories` NO se elimina:** se conserva en `Index.tsx` y se pasa a `<FiltersContent/>` como `categories?: readonly string[]` para alimentar las sugerencias de `Category` (ver §3).
   - El panel arranca **cerrado por defecto**; al abrirse en cliente se monta **una sola instancia** de `<FiltersContent/>` (Sidebar si `≥768px`, Sheet si `<768px`), con el breakpoint evaluado de forma **SSR-safe** (sin `window.matchMedia` en el estado inicial).
   - El contenedor de la lista pasa de `grid lg:grid-cols-12` a **flex** (`flex min-h-0 flex-1 overflow-hidden`) con Sidebar `shrink-0` y columna de lista `min-w-0 flex-1`, para que en el rango `768–1023px` (donde las utilidades `lg:` aún no aplican) el Sidebar empuje sin romper el visor de hilo puente ni generar overflow horizontal (D13).

5. **Diccionario `resources/js/i18n/{es,en}.ts`**
   - Reutilizar las llaves existentes (`conversations.filters.*`, `conversations.window.*`, `ai.*`, `status.*`, `conversations.row.unassigned`) y agregar las faltantes: opciones de `window`, etiquetas de secciones, `Clear all`, `Show {count} threads` / `Show threads`, `Apply filters` / `Aplicar filtros`, resumen de inboxes y `Showing N matching conversations`, con **paridad estricta** `es`/`en`.

### Out of scope (con racional)

| Excluido | Racional |
|---|---|
| Cualquier cambio en `*.go`, migraciones o rutas | Guardrail de Ola 3B: los 9 filtros `000200` ya existen y se serializan vía `buildFilterQueryParams` |
| Cableado Go de `status_counts` | Decisión cerrada: se define el contrato **opcional** en TS y se cubre con fixture; el handler Go queda registrado para una sesión XP corta de cierre de `PR-7` |
| `<ConversationDetail/>` (overlay no bloqueante, `Pin ≥1440px`, `↗`, fullscreen Mobile) | Ola 4 (`2B-2B.4`) |
| Panel `(i)` de trazas IA (`item_title`), acciones `Take Control`/`Return to AI`/`Assign`/`Resolve`/`Read`, renderizado de `system_event`, compositor 24 h final, retiro de tarjetas de prueba legadas | Ola 4 (`2B-2B.4`) |
| `MessageComposer.tsx` | Frontera de puente: **0 cambios**; `Index.composer-remount.test.tsx` intacto hasta Ola 4 |
| Visor de hilo puente (`Conversation thread`, `Conversation status controls`, `Thread messages`, `Simulate inbound message`, `Open simulator`, `Customer message body`, `Select a conversation`) y tarjeta `Create manual test conversation` | Se conservan **intactos** hasta Ola 4 |
| Migración visual de `Dashboard.tsx` e `Inboxes/Index.tsx` | Sprint 3 (`PR-8`) |
| Dependencias de runtime nuevas; Cypress / Puppeteer | Prohibidos por `FRONTEND_UI.md §1` |
| `resources/js/ssr.tsx` | Prohibido: SSR-safe sin crear entry SSR |
| Consumo de `code.html`, hex crudos, `ColorARGB`, `<svg>` inline de `svgMarkup`, estado inventado `Pending`, `scroll-area.tsx` | Prohibido por `FRONTEND_UI.md §6` y `ui-ast-to-react/SKILL.md` |
| `.reversa/`, `_reversa_sdd/`, `_reversa_docs/` | Clean Room / AGPLv3 |

### Assumptions and dependencies

- **Dependencias internas ya implementadas:** `useConversationFilters` (con `normalizeFilters`, `applyFilters`, `clearFilters`, `buildHref`, `buildPageHref`), `buildFilterQueryParams`, `buildConversationHref`, `buildPageHref` en `lib/conversation-utils.ts`; `InboxScopeRibbon`, `ConversationsToolbar` (ya expone `onToggleFilters`, `onClearFilters`, `activeFilterCount` y el badge), `ThreadList` (raíz con `@container`), 16 primitivas shadcn/ui (`button`, `checkbox`, `input`, `label`, `select`, `badge`, `sheet`, `popover`, `separator`, `tooltip`, …), `lucide-react`, `i18n` nativo.
- **Contratos backend cerrados:** `docs/architecture/contracts/inertia-and-http.md`, `docs/architecture/contracts/realtime-events.md`.
- **Gates de línea base en verde** (deben seguir en verde): `npx vitest run` (22 archivos / 220 tests), `npm run types:check`, `npm run check` (0/0, 71 archivos), `npm run build`, `npm run build:ssr` (0 chunks `*.test*`).
- **Supuesto de entorno Playwright:** el harness sirve el **build compilado** vía `vite preview` (`public/build/manifest.json`) sin backend Go levantado; `webServer.url` apunta a `/build/manifest.json` porque `public/build/` no tiene `index.html`; intercepta el documento inicial y las navegaciones Inertia en memoria, y stubea `POST /presence/heartbeat`, `POST /presence/disconnect`, `POST /presence/availability` y `POST /locale`. Sin credenciales de OpenRouter ni WhatsApp Cloud API. El `.env` del repo define `VITE_REVERB_APP_KEY` (y `HOST/PORT/SCHEME`), así que `webServer.env` las **anula explícitamente** ⇒ `readReverbConfig()` devuelve `null` ⇒ `getRealtimeClient()` devuelve `null` ⇒ no hay conexión WebSocket (0 ruido de consola). El binario de Chromium se instala/cachea antes de la suite (`npx playwright install chromium`).
- **Supuesto de props:** `inboxes?: Array<ConversationInbox | Inbox>` ya expone `open_count?` (siempre presente en `inboxes` por `SPEC.md §3`); `agents?: Agent[]` está disponible para el selector de agente.

---

## 2. Data model

No hay cambios de esquema de base de datos. El "data model" de esta ola es el **modelo de tipos TS** y su contrato de props.

| Entity | Fields | Relationships | Migration |
|---|---|---|---|
| `ConversationStatusCounts` *(nuevo, tipo)* | `open: number; abandoned: number; resolved: number` | Derivado de `ConversationStatus` (`CONVERSATION_STATUSES`) | Aditivo en `resources/js/types/conversation.ts`; sin migración de BD |
| `ConversationsPageProps.status_counts?` *(aditivo, opcional)* | `status_counts?: ConversationStatusCounts` | **Declarado en `resources/js/types/conversation.ts`** (interfaz `ConversationsPageProps`, líneas ~215-225; **no** en `Index.tsx`, que solo la extiende vía `ConversationsIndexProps`). `Index.tsx` lo **consume** y lo pasa a `<FiltersContent statusCounts>` | Aditivo y **opcional**: `undefined` es un estado válido y esperado con la respuesta actual de Go |
| `ConversationFilters` *(existente, sin cambios)* | `category: string; status: ConversationStatus \| ''; assigned_agent_uuid: string \| null; inbox_uuids?: string[]; channels?: string[]; tab?: ConversationTab \| ''; ai_state?: AIControlState \| ''; window?: ConversationWindowFilter \| ''; q?: string` | Fuente única del estado de filtros; serializada por `buildFilterQueryParams` | — |
| `ConversationWindowFilter` *(existente, sin cambios)* | `'expiring' \| 'expired'` | Opción `Any` del UI = ausencia de valor | — |
| `AIControlState` *(existente, sin cambios)* | `'ai_active' \| 'ai_paused' \| 'human'` | Opción `All` del UI = ausencia de valor | — |
| `ConversationStatus` *(existente, sin cambios)* | `'open' \| 'abandoned' \| 'resolved'` | **Nunca `Pending`** | — |
| `InboxChannel` *(existente, sin cambios)* | `'email' \| 'livechat' \| 'whatsapp' \| 'meta' \| 'mercadolibre'` | Mapa de tokens `CHANNEL_COLOR_CLASSES` (`meta → text-channel-instagram`); **no renombrar `'meta'` ni alterar `CHANNEL_ICONS`** | — |
| `Agent` *(existente, sin cambios)* | `uuid; kind: 'human'\|'ai'; display_name; is_active` | Fuente del selector `Assigned Agent` | — |

**Notas de modelo relevantes**

- `activeFilterCount` **no cambia**: sigue contando exactamente `channels`, `status`, `category`, `assigned_agent_uuid`, `ai_state` y `window`. `inbox_uuids` sigue siendo scope del ribbon (resumen aparte en el panel) y `tab`/`q` son scope de toolbar. Continuidad con Ola 3A y con el AST (`2 active`).
- `status_counts` es **opcional por diseño**: si llega `undefined`, la sección `Status` renderiza solo la etiqueta limpia. Prohibido derivar conteos parciales de `conversations.data`.

---

## 3. Contracts

### API / endpoints

**No se agregan ni modifican endpoints.** La ola consume el contrato existente de `GET /conversations`:

- Query params soportados (`000200`): `category`, `status`, `assigned_agent_uuid`, `inbox_uuids` (CSV), `channels` (CSV), `tab`, `ai_state`, `window`, `q`, `page`.
- Serialización **canónica única**: `buildFilterQueryParams(filters)` en `resources/js/lib/conversation-utils.ts`. Todo href/query del cliente debe pasar por ese builder (`FRONTEND_UI.md §7`).

### Events / signatures

**Componente compartido — `FiltersContent.tsx`**

```ts
export interface FiltersContentProps {
    /** Borrador vigente. `<FiltersContent/>` es 100 % controlado: no guarda estado propio. */
    draft: ConversationFilters;
    /** Cambio del borrador (único dueño del estado = el contenedor). */
    onDraftChange: (next: ConversationFilters) => void;
    /** Filtros realmente aplicados (para decidir la etiqueta del CTA, D12). */
    appliedFilters: ConversationFilters;
    inboxes: SelectableInbox[];            // ConversationInbox | Inbox (open_count? disponible)
    agents: Agent[];                       // agentes disponibles para el selector
    statusCounts?: ConversationStatusCounts; // opcional: sin valor ⇒ sin contador
    locale: SupportedLocale;
    /** Limpia solo los filtros del panel; PRESERVA tab y q. */
    onClearPanelFilters: () => void;
    /** Total de hilos que quedarían con el borrador (para "Show N threads"). */
    matchingCount?: number;
    /** Número de inboxes visibles en el ribbon (para el hint del AST). */
    ribbonVisibleCount?: number;
    /** Categorías conocidas (derivadas en `Index.tsx` de inboxes + conversaciones + filtro actual)
     *  para las sugerencias/`<datalist>` de la sección `Category`. */
    categories?: readonly string[];
}
```

**Contenedores**

```ts
/** Los contenedores son el ÚNICO dueño del `draft` (D17): `Omit` saca `draft`/`onDraftChange`
 *  del contrato público, de modo que `Index.tsx` NO tiene que pasarlos. */
export interface FiltersSidebarProps extends Omit<FiltersContentProps, 'draft' | 'onDraftChange'> {
    open: boolean;
    onClose: () => void;
    /** Aplica el borrador (botón `Apply filters`). */
    onApply: (next: ConversationFilters) => void;
}

export interface FiltersSheetProps extends Omit<FiltersContentProps, 'draft' | 'onDraftChange'> {
    open: boolean;
    onOpenChange: (open: boolean) => void;
    /** Aplica el borrador y cierra el Sheet (CTA). */
    onConfirm: (next: ConversationFilters) => void;
}
```

**Semántica de aplicación (contrato de comportamiento)**

- **Ambos contenedores usan estado borrador + submit explícito** (D11). No hay aplicación reactiva por tecleo: cada aplicación produce **una** visita Inertia (`preserveState/preserveScroll/replace`) vía `buildFilterQueryParams`.
- **Dueño único del borrador (D17).** El `draft` vive en el contenedor (`FiltersSidebar` / `FiltersSheet`), no en `<FiltersContent/>`, que es **100 % controlado** (`draft` + `onDraftChange`). Se evita el doble dueño que tendría guardar estado también dentro del contenido.
- **Sidebar Desktop:** el botón primario del pie es `Apply filters` (`aria-label` localizado, **`type="button"`** — no hay `<form>` que enviar) y dispara `onApply(draft)`. El borrador se resincroniza desde los filtros aplicados (prop del servidor) en cada cambio de `normalizedFilters`, igual que hacía el `<aside>` con sus `useEffect`.
- **IDs únicos entre superficies (D18).** `<FiltersContent/>` **debe** usar un prefijo distinto al del ribbon: `InboxScopeRibbon` genera `id="inbox-scope-${inbox.uuid}"`, así que el panel usa p. ej. `filters-inbox-${inbox.uuid}` (o `useId()`). Ambos pueden estar montados a la vez y un ID duplicado rompería `htmlFor`/`aria-labelledby`.
- **Sheet Mobile:** el footer fijo contiene `Clear all` + CTA primario. El CTA es **consciente del borrador** (D12):

| Estado del borrador | Etiqueta del CTA | Acción |
|---|---|---|
| coincide con lo aplicado (`draft` ≡ `applied` normalizado) y `filtered_total` disponible | `Show {filtered_total} threads` | aplicar (no-op) y **cerrar** el Sheet |
| coincide y `filtered_total` ausente | `Show threads` (sin `N`) | aplicar y cerrar |
| **difiere** de lo aplicado (cambios pendientes) | `Apply filters` / `Aplicar filtros` (**sin `N`**) | `onApply(draft)` y **cerrar** |

  El `N` nunca se muestra desactualizado: se suprime en cuanto el borrador diverge de la combinación aplicada. Prohibido estimar `N` en cliente.

**Hook — extensión aditiva en `useConversationFilters`**

```ts
export interface UseConversationFiltersResult {
    normalizedFilters: ConversationFilters;
    hasActiveFilters: boolean;
    applyFilters: (next: ConversationFilters) => void;
    clearFilters: () => void;              // existente: reset completo a `{}` (toolbar, estado vacío)
    clearPanelFilters: () => void;         // NUEVO: limpia los 7 filtros del panel, PRESERVA tab y q
    buildHref: (conversationUuid: string | null, overrideFilters?: ConversationFilters) => string;
    buildPageHref: (page: number) => string;
}
```

`clearPanelFilters` es **aditivo**. `clearFilters()` conserva su semántica actual (reset completo a `{}`) para no romper `Index.extraction-regression.test.tsx` ni impedir salir de búsquedas `q` sin resultados.

**Estado de apertura en `Index.tsx`**

```ts
const [isFiltersOpen, setIsFiltersOpen] = useState(false); // cerrado por defecto
```

Montaje de **una sola instancia** de `<FiltersContent/>`: el breakpoint se evalúa en un efecto de cliente con guard SSR (`isBrowser()`), nunca en el estado inicial ni con `window.matchMedia` durante el primer render, de modo que SSR y primera hidratación coinciden (sin hydration mismatch) y no existen IDs/labels duplicados en el DOM.

### Errors

- **Sin errores nuevos de dominio.** `GET /conversations` sigue devolviendo su contrato actual; `404/422` de paginación/filtros son cubiertos por `Index.pagination-errors.test.tsx`, que debe permanecer en verde.
- **Fallos de render prohibidos** (aseverados en Playwright): **0 `console.error`** y **0 `pageerror`** en Desktop y Mobile.
- **Estados "sin valor"** (`undefined`) son válidos: `statusCounts`, `open_count`, `matchingCount` y `ribbonVisibleCount` ausentes ⇒ se omite su presentación, nunca se renderiza `NaN` ni `0` engañoso.

---

## 4. Solution architecture

```mermaid
flowchart LR
  subgraph Page["Conversations/Index.tsx"]
    ST["useState: isFiltersOpen (closed)"]
    BP["breakpoint resolver (SSR-safe, effect)"]
    HF["useConversationFilters()<br/>applyFilters · clearFilters · clearPanelFilters<br/>normalizedFilters · activeFilterCount"]
  end

  subgraph Chrome["Chrome (sin cambios)"]
    RIB["InboxScopeRibbon<br/>inbox_uuids · open_count"]
    TB["ConversationsToolbar<br/>tab · q · [Filters (N)] · clearFilters"]
  end

  subgraph Panel["Contenedores responsivos (1 instancia activa)"]
    SB["FiltersSidebar (Desktop ≥768px)<br/>290px · border-r · empuja ThreadList · scroll interno"]
    SH["FiltersSheet (Mobile <768px)<br/>Sheet side=bottom · 85dvh · footer fijo"]
  end

  FC["<FiltersContent/> (compartido, sin usePage)<br/>1 Channels&Inboxes · 2 Handling Mode · 3 Status<br/>4 WhatsApp 24h Window · 5 Category · 6 Assigned Agent"]

  TL["ThreadList (@container · degradación progresiva)"]
  NAV["router.get / buildFilterQueryParams<br/>(CSV canónico)"]
  I18N["resources/js/i18n/{es,en}.ts"]

  TB -->|onToggleFilters| ST
  ST --> BP
  BP -->|≥768| SB
  BP -->|&lt;768| SH
  SB --> FC
  SH --> FC
  FC --> I18N
  HF --> FC
  SB -->|onApply(draft)| HF
  SH -->|onConfirm(draft)| HF
  SB -->|onClearPanelFilters| HF
  SH -->|onClearPanelFilters| HF
  HF --> NAV
  SB -->|push horizontal| TL
  RIB -->|inbox_uuids| HF
  TB -->|tab / q| HF
  HF --> TL
```

**Flujo de estado (resumen):**
`filters` del servidor → `normalizeFilters` → borrador en el contenedor (`draft`, dueño único D17) → `onApply(draft)` / `onConfirm(draft)` → `normalizeFilters` + `buildFilterQueryParams` → visita Inertia (`preserveState/preserveScroll/replace`). El ribbon (`inbox_uuids`), el toolbar (`tab`, `q`) y el panel (`ai_state`, `status`, `window`, `category`, `assigned_agent_uuid`, `channels`) convergen en `normalizedFilters`.

### Decisions

| # | Decisión | Justificación |
|---|---|---|
| D1 | `status_counts?` **opcional** en `ConversationsPageProps` (**declarado en `resources/js/types/conversation.ts`**, no en `Index.tsx`) + `statusCounts?` en `<FiltersContent/>`; sin Go en 3B | Precedencia `FRONTEND_UI.md §6` (props/invariantes del backend > AST). El contador se renderiza solo si el prop llega definido; con la respuesta actual de Go se renderiza la etiqueta limpia. Cero números falsos derivados de `conversations.data`. Cableado Go registrado para sesión XP de `PR-7` |
| D2 | `Clear all` del panel = `clearPanelFilters()` (preserva `tab` y `q`); `clearFilters()` global sigue limpiando todo (`{}`) | El panel solo es dueño de sus 7 filtros. Preservar `tab`/`q` evita expulsar al usuario de su cola y su búsqueda; mantener el reset global protege `Index.extraction-regression.test.tsx` (assert exacto de `{}`) y permite vaciar `q` sin resultados |
| D3 | `activeFilterCount` **sin cambios** (6 filtros avanzados) | Continuidad con Ola 3A y con el AST (`2 active`). `inbox_uuids` se presenta aparte (`N inboxes selected · Showing 3 in ribbon (+N more)`); `tab`/`q` pertenecen al toolbar |
| D4 | Playwright contra el **build compilado** (`vite preview` sobre `public/build/` + su `manifest.json`) con harness de fixtures Inertia vía `page.route()` | Valida Chromium real (Tailwind v4, `@container`, `85dvh`, overflow/scroll, cero `console.error`/`pageerror`) con **0 cambios en Go**, **0 BD**, **0 credenciales** externas. **Estrategia única elegida: bundle real, no dev server** — el HTML interceptado no depende del preamble de `@react-refresh` ni de `/@vite/client` (si faltan, `@vitejs/plugin-react` falla en runtime) y se prueba exactamente el artefacto de producción. El harness stubea además las escrituras de bootstrap (`POST /presence/heartbeat`, `POST /presence/disconnect`, `POST /locale`, `POST /presence/availability`) y los tests corren con `VITE_REVERB_APP_KEY` anulada en `webServer.env` (el `.env` del repo la define) ⇒ `readReverbConfig()` devuelve `null` ⇒ `getRealtimeClient()` devuelve `null`: no se instancia Echo/WebSocket y no hay ruido de conexión que ensucie las aserciones de consola |
| D5 | `e2e/` incluido en `types:check` y en `npm run check`; `e2e/**` y `*.spec.ts` excluidos de `vitest.config.ts` y de `vite.config.ts` (los `*.spec.ts` además de los `*.test.*` ya excluidos) | Type-safety y lint estrictos también para specs E2E y para `playwright.config.ts` (`0 errors / 0 warnings`, `0 any`, `0 @ts-ignore`, `0 eslint-disable`), sin contaminar `npx vitest run` ni los bundles cliente/SSR (`0` chunks `*.test*`/`*.spec*` en `public/build/` y `bootstrap/ssr/`) |
| D6 | Retiro **completo** del `<aside>` legacy y sus 5 estados; panel **cerrado por defecto** | Fiel a `01-desktop-list`/`05-mobile-list`; elimina duplicación de fuente de verdad de filtros; `<FiltersContent/>` asume los controles que el `<aside>` proveía |
| D7 | **Una sola instancia** de `<FiltersContent/>`, breakpoint resuelto en efecto de cliente con guard SSR | Cumple "sin labels/IDs duplicados" y `FRONTEND_UI.md §2` (SSR safety, sin `ssr.tsx`, sin `window.matchMedia` en estado inicial) |
| D8 | Primitivas: solo las **16 instaladas** (`sheet`, `checkbox`, `select`, `input`, `label`, `badge`, `button`, `popover`, …) + `lucide-react` (`16px`, `strokeWidth={1.75}`) | Guardrail de stack; sin `scroll-area.tsx` |
| D9 | Canales: preservar las 5 llaves reales de `INBOX_CHANNELS` con `CHANNEL_COLOR_CLASSES` (`meta → text-channel-instagram`) | No renombrar `'meta'` ni alterar `CHANNEL_ICONS` |
| D10 | Diccionario: reutilizar llaves `conversations.filters.*`/`conversations.window.*`/`ai.*`/`status.*` y añadir solo las faltantes | Paridad estricta validada por `i18n.test.ts` (runtime) y el constraint de compilación |
| D11 | **Semántica de aplicación: Sidebar Desktop aplica por botón `Apply filters`** (estado borrador + submit); el Sheet Mobile confirma por CTA | Alinea con el contrato de formulario ya usado por la suite (`getByLabelText('Status')` + `fireEvent.click(getByRole('button', { name: 'Apply filters' }))`), por lo que la migración de `Index.hardening-regression.test.tsx` y `Index.extraction-regression.test.tsx` es un cambio de **selector**, no de comportamiento. Mantiene además una sola visita Inertia por aplicación (no una por tecleo en `Category`) y deja `Apply` disponible en ambos contenedores |
| D12 | **Honestidad del CTA Mobile:** `Show {filtered_total} threads` solo cuando el borrador **coincide** con los filtros aplicados; si hay cambios pendientes, el CTA pasa a `Apply filters` / `Aplicar filtros` (sin `N`) | Misma doctrina que D1: nunca mostrar un `N` desactualizado respecto de la combinación nueva. Etiqueta derivada de `draft` ≠ `applied` (deep-compare normalizado), no de heurísticas de conteo |
| D13 | **Contención del rango `768–1023px`:** el grid `lg:grid-cols-12` de `Index.tsx` pasa a layout flex en el contenedor de la lista (`flex min-h-0 flex-1 overflow-hidden`) con Sidebar `shrink-0` y columna de lista `min-w-0 flex-1`, y la columna de detalle conserva `min-w-0 [contain:paint]` | Entre `768px` y `1023px` las utilidades `lg:` (1024px) aún no aplican, así que un Sidebar de ~290px insertado en un `grid` de 1 columna empujaría fuera del viewport. Con `flex` + `shrink-0` + `min-w-0 flex-1`, el Sidebar **empuja** dentro del ancho disponible y `ThreadList` degrada por `@container`; el visor de hilo puente mantiene sus reglas de visibilidad (`hidden lg:flex`) intactas, de modo que en ese rango la lista ocupa el ancho y el puente no se rompe ni aparece scroll horizontal |
| D14 | **Readiness real del `webServer`:** añadir el script `preview` a `package.json` (no existe hoy) y apuntar `webServer.url` a un artefacto estático del build (`http://localhost:4173/build/manifest.json`), no a `/` | `public/build/` contiene solo `assets/` y `manifest.json` (**no** `index.html`), así que `/` devolvería `404` y Playwright agotaría el timeout de readiness sin ejecutar un solo test. Apuntar al manifest da un `200 OK` real contra `vite preview`. **Verificado en disco:** el manifest se emite en `public/build/manifest.json` (**sin** prefijo `.vite/`), así que la URL `/build/manifest.json` es la correcta y el harness debe leer `public/build/manifest.json` (no `public/build/.vite/manifest.json`) |
| D15 | **Anulación explícita de Reverb en el build de test:** `webServer.env` fija `VITE_REVERB_APP_KEY=''`, `VITE_REVERB_HOST=''`, `VITE_REVERB_PORT=''`, `VITE_REVERB_SCHEME=''` | El `.env` del repo **define** `VITE_REVERB_APP_KEY="${REVERB_APP_KEY}"` y Vite lo inyecta en el bundle en tiempo de **build**. "No definirla" no es suficiente: sin la anulación, un `.env` local con Reverb activo metería credenciales WebSocket en el bundle servido y ensuciaría las aserciones de `0 console.error` |
| D16 | **Resincronización del borrador ante cambios externos:** el efecto de sincronización del `draft` dispara con cualquier cambio de identidad de `filters`, no solo al abrir el panel | Si el Sidebar está abierto y `normalizedFilters` cambia por un control externo (`InboxScopeRibbon` toggle o popover `+N more ▾`, `Clear filters` del toolbar, visita Inertia), el borrador debe reflejar el estado real aplicado; de lo contrario el panel mostraría controles desincronizados y el siguiente `Apply` pisaría el cambio externo |
| D17 | **Dueño único del `draft`:** el contenedor (`FiltersSidebar` / `FiltersSheet`) guarda el estado; `<FiltersContent/>` es **100 % controlado** (`draft`, `onDraftChange`, `appliedFilters`). Los props de contenedor usan `Omit<FiltersContentProps, 'draft' \| 'onDraftChange'>` para no exigírselos a `Index.tsx` | Evita el doble dueño del borrador (estado en el contenido *y* en el contenedor, con el riesgo de que se pisen). `appliedFilters` entra como prop para que el CTA decida `Show N threads` vs `Apply filters` (D12) sin volver a leer el servidor |
| D18 | **Prefijo de IDs propio en `<FiltersContent/>`:** `filters-inbox-${uuid}` (o `useId()`), nunca `inbox-scope-*` | `InboxScopeRibbon.tsx` ya usa `id="inbox-scope-${inbox.uuid}"` y ambos pueden estar montados a la vez; un ID duplicado rompe `htmlFor`/`aria-labelledby` y la selección por accesible name en los tests |

**Secciones exactas, controles y comportamiento de encabezado/footer derivados de los ASTs (requisito §3.1)**

*Desktop — `03-desktop-filters-sidebar`*
- Nodo `filters-drawer`: header con icono `Filter` + `Filters`, pill `drawer-active-pill` (`2 active`), acción `Clear all` (`clear-all-filters-btn`) y cierre (`close-filters-drawer`).
- Secciones en orden: `Channels & Inboxes` (con `toggle-all-inboxes-btn` = `All inboxes`, `inbox-filter-search` = `Filter inboxes`, `inbox-checklist` con grupos por canal: `WhatsApp` → `WhatsApp / Ventas (9)`, `WhatsApp / Soporte (2)`; `Instagram / Meta` → `Instagram / Tienda (4)`; `MercadoLibre` → `MercadoLibre / Repuestos (3)`; `Live Chat` → `Live Chat / Web (2)`; `Email` → `Email / Soporte (0)`), `Handling Mode` (`All`, `Sofía IA`, `AI Paused`, `Human`), `Status` (`Open`, `Abandoned`, `Resolved`), `WhatsApp 24h Window` (`Any`, `Expiring (<4h)`, `24h Expired`), `Category` (`filter-category`, con `All categories`), `Assigned Agent` (`filter-agent`, con `All agents`).
- Footer: `Showing 18 matching conversations` (`drawer-footer-count`); hint de scope `5 inboxes selected · Showing 3 in ribbon (+2 more)`.
- Ritmo: `4px` base; radios `rounded-md`/`rounded-lg` en controles y pills `rounded-full`; contadores con `tabular-nums`; hairlines `border-border`.

*Mobile — `06-mobile-filters-sheet`*
- Raíz `mobile-filters-sheet` anclado `bottom: 0`; drag handle (`36×4`, `rounded-full`); header con `Filter` + `Filters`, pill `2 active`, cierre `close-filters-sheet`.
- Cuerpo scrolleable con las mismas 6 secciones; `Status` aquí con etiqueta+contador en una línea (`Open (18)`, `Abandoned (6)`, `Resolved (24)`).
- Footer fijo: `sheet-clear-all` (`Clear all`) y CTA primario `sheet-apply-btn` (`Show 18 threads`).
- Hint de scope con variante móvil (`5 inboxes selected · Showing 1 in ribbon (+4 more)`).

### Code patterns to follow

- **Hooks desacoplados de props Inertia** (`FRONTEND_UI.md §2`, `CONVENTIONS.md §8`): opciones tipadas explícitas, colaboradores de navegación inyectables (`visit?`), testables sin router vivo — patrón ya presente en `useConversationFilters`.
- **Guard SSR** con el helper `isBrowser()` de `resources/js/lib/realtime.ts` (`typeof window !== 'undefined'`), como en `resources/js/lib/presence.ts`.
- **Presentacionales puros** bajo `resources/js/components/conversations/` (`ConversationBadges.tsx`, `ThreadRow.tsx`): funciones puras de sus props, sin acceso a datos ni suscripciones.
- **Composición con `cn()`** (`@/lib/utils`) y variantes `cva` (patrón de `components/ui/*`).
- **Traducción** vía `createTranslator(locale)` + `t('clave', { ... })`, como en `ConversationsToolbar.tsx`.
- **Serialización canónica** siempre por `buildFilterQueryParams` (nunca construir querystrings a mano).
- **Tests Vitest** con `@testing-library/react` (`render`, `fireEvent`, `screen`, `within`) y `vi` mocks de `router`, al estilo de las suites existentes.
- **Lints/formato**: `vp check` con `denyWarnings: true`, `typeAware: true`, `typeCheck: true`; `printWidth: 120`, `4` espacios, comillas simples.

---

## 5. Code example

Ilustrativo (no normativo) — piezas que ancla el patrón: guard SSR del breakpoint, montaje de una sola instancia y `clearPanelFilters` preservando `tab` y `q`.

```tsx
// resources/js/components/conversations/FiltersSidebar.tsx
import { useEffect, useMemo, useState } from 'react';
import { createTranslator, type SupportedLocale } from '@/i18n';
import { Button } from '@/components/ui/button';
import { X } from 'lucide-react';
import type { ConversationFilters } from '@/types';
import { isBrowser } from '@/lib/realtime';
import { FiltersContent, type FiltersContentProps } from './FiltersContent';

/** `FiltersSidebar` es el ÚNICO dueño del borrador (D17); el contenido es 100 % controlado.
 *  `Omit` saca `draft`/`onDraftChange` del contrato público: `Index.tsx` no los pasa. */
export interface FiltersSidebarProps extends Omit<FiltersContentProps, 'draft' | 'onDraftChange'> {
    open: boolean;
    onClose: () => void;
    onApply: (next: ConversationFilters) => void;
}

export function FiltersSidebar({ open, onClose, onApply, locale, ...contentProps }: FiltersSidebarProps) {
    const t = useMemo(() => createTranslator(locale), [locale]);
    // Borrador local (dueño único, D17) + resincronización desde los filtros aplicados (D11/D16).
    // El efecto dispara con CUALQUIER cambio de `appliedFilters` (identidad), no solo al abrir el panel:
    // si el Sidebar está abierto y un control externo muta `normalizedFilters` (toggle de un inbox
    // en `InboxScopeRibbon`, popover `+N more ▾`, `Clear filters` del toolbar, o una visita Inertia),
    // el borrador se re-sincroniza para mantener coherencia visual con el estado real aplicado.
    const [draft, setDraft] = useState<ConversationFilters>(contentProps.appliedFilters);
    useEffect(() => {
        setDraft(contentProps.appliedFilters);
    }, [contentProps.appliedFilters, open]); // `open` en las deps: al abrir se re-sincroniza
    // Cierre con Escape (solo Desktop; el Sheet ya lo aporta la primitiva Dialog de Radix).
    useEffect(() => {
        if (!open || !isBrowser()) {
            return;
        }
        const onKeyDown = (event: KeyboardEvent) => {
            if (event.key === 'Escape') {
                onClose();
            }
        };
        window.addEventListener('keydown', onKeyDown);
        return () => window.removeEventListener('keydown', onKeyDown);
    }, [open, onClose]);
    if (!open) {
        return null;
    }

    return (
        <aside
            aria-label={t('conversations.filters.title')}
            className="flex w-[290px] shrink-0 flex-col border-r border-border bg-surface"
        >
            <div className="flex shrink-0 items-center justify-between gap-2 border-b border-border px-3 py-2">
                <span className="text-sm font-semibold text-foreground">{t('conversations.filters.title')}</span>
                <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    onClick={onClose}
                    aria-label={t('conversations.filters.close')}
                >
                    <X className="size-4" strokeWidth={1.75} aria-hidden="true" />
                </Button>
            </div>

            <div className="min-h-0 flex-1 overflow-y-auto">
                <FiltersContent {...contentProps} draft={draft} onDraftChange={setDraft} locale={locale} />
            </div>

            {/* Pie fijo: conteo del servidor + aplicación explícita del borrador.
                No hay <form> envolvente, así que el botón va con type="button". */}
            <div className="flex shrink-0 items-center justify-between gap-2 border-t border-border px-3 py-2">
                {/* `drawer-footer-count`: solo cuando el servidor envió el total.
                    Nunca `?? 0`: un 0 sería un conteo fabricado (ver §3, estados sin valor). */}
                {typeof contentProps.matchingCount === 'number' ? (
                    <span className="text-xs tabular-nums text-on-surface-variant">
                        {t('conversations.filters.showingCount', {
                            count: String(contentProps.matchingCount),
                        })}
                    </span>
                ) : null}
                <Button type="button" size="sm" variant="secondary" onClick={() => onApply(draft)}>
                    {t('conversations.filters.apply')}
                </Button>
            </div>
        </aside>
    );
}
```

```tsx
// resources/js/hooks/useConversationFilters.ts (adición)
/** Limpia SOLO los filtros del panel preservando tab y q (scope de toolbar). */
const clearPanelFilters = useCallback(() => {
    const next: ConversationFilters = {
        category: '',
        status: '',
        assigned_agent_uuid: null,
        tab: normalizedFilters.tab,
        q: normalizedFilters.q,
    };
    setNormalizedFilters(normalizeFilters(next));
    navigate(targetUrl, buildFilterQueryParams(next), DEFAULT_VISIT_OPTIONS);
}, [navigate, targetUrl, normalizedFilters.tab, normalizedFilters.q]);
```

```tsx
// resources/js/pages/Conversations/Index.tsx (patrón de una sola instancia, SSR-safe)
const [isFiltersOpen, setIsFiltersOpen] = useState(false);
const [isDesktop, setIsDesktop] = useState(true); // primer render idéntico en SSR e hidratación

useEffect(() => {
    // Guard doble: SSR (sin `window`) Y jsdom (sin `matchMedia`: vitest.config.ts no tiene setupFiles).
    if (!isBrowser() || typeof window.matchMedia !== 'function') {
        return;
    }
    const query = window.matchMedia('(min-width: 768px)');
    setIsDesktop(query.matches);
    const onChange = (event: MediaQueryListEvent) => setIsDesktop(event.matches);
    query.addEventListener('change', onChange);
    return () => query.removeEventListener('change', onChange);
}, []);

// ... dentro del layout, debajo de InboxScopeRibbon + ConversationsToolbar:
{isFiltersOpen && isDesktop ? (
    <FiltersSidebar open onClose={() => setIsFiltersOpen(false)} {...filterContentProps} />
) : null}
{isFiltersOpen && !isDesktop ? (
    <FiltersSheet open onOpenChange={setIsFiltersOpen} {...filterContentProps} />
) : null}
```

```ts
// playwright.config.ts (esquema) — estrategia: build compilado + `vite preview` (D4)
import { defineConfig, devices } from '@playwright/test';

export default defineConfig({
    testDir: './e2e',
    testMatch: '**/*.spec.ts',
    fullyParallel: true,
    reporter: [['list'], ['html', { outputFolder: 'playwright-report', open: 'never' }]],
    outputDir: 'test-results',
    projects: [
        { name: 'desktop-chromium', use: { ...devices['Desktop Chrome'], viewport: { width: 1280, height: 800 } } },
        { name: 'mobile-chromium', use: { ...devices['Pixel 7'], viewport: { width: 390, height: 844 } } },
        // Proyecto extra para el rango 768–1023px (D13): Desktop con viewport intermedio.
        { name: 'desktop-md-chromium', use: { ...devices['Desktop Chrome'], viewport: { width: 900, height: 800 } } },
    ],
    use: { baseURL: 'http://localhost:4173' },
    // Sirve el bundle real desde public/build/ (manifest.json). Sin HMR ni preamble de React Refresh.
    webServer: {
        // `preview` NO existe hoy en package.json: hay que añadirlo (`"preview": "vp preview"`).
        command: 'npm run build && npm run preview',
        // public/build/ NO contiene index.html: `/` devolvería 404 y el readiness de Playwright nunca
        // se cumpliría. Se apunta a un artefacto estático real del build.
        url: 'http://localhost:4173/build/manifest.json',
        // NUNCA reutilizar un server preexistente: garantiza que el bundle servido proviene
        // del build con VITE_REVERB_* anuladas (D15). Si el puerto está ocupado, fallar en vez
        // de servir un bundle ajeno. Alternativa: fijar un puerto dedicado solo para E2E.
        reuseExistingServer: false,
        // .env define VITE_REVERB_APP_KEY (y HOST/PORT/SCHEME) y Vite lo inyecta en el bundle
        // en tiempo de BUILD. Se anula explícitamente para que el bundle de test no lleve
        // credenciales WebSocket y no se intente abrir Echo/Pusher.
        env: {
            VITE_REVERB_APP_KEY: '',
            VITE_REVERB_HOST: '',
            VITE_REVERB_PORT: '',
            VITE_REVERB_SCHEME: '',
        },
    },
});
```

```ts
// e2e/support/inertia-fixtures.ts (harness determinístico, esquema)
// Bootstrap del documento (estrategia de bundle compilado, D4): se lee public/build/manifest.json
// y se construye un HTML mínimo con <link rel=stylesheet> al CSS del manifest y
// <script type=module src> al entry `resources/js/app.tsx` del manifest, más
// <div id="app" data-page="{...props}">. NO se inyecta /@vite/client ni el preamble de
// @react-refresh (no hacen falta con el build; con dev server el plugin fallaría si faltan).
//
// 1) page.route('**/conversations*') → sirve ese HTML.
// 2) Navegaciones Inertia (header `X-Inertia: true`) → responde JSON Inertia {component, props,
//    url, version} aplicando los query params REALES en memoria sobre el fixture base:
//    inbox_uuids/channels (CSV), tab, q, ai_state, window, category, status, assigned_agent_uuid.
// 3) Escrituras de bootstrap stubbeadas con 200 OK y cuerpo determinista:
//    POST /presence/heartbeat → { availability, last_active_at }
//    POST /presence/disconnect → 204
//    POST /presence/availability → { availability, last_active_at }
//    POST /locale → { locale }
//    Cualquier otra ruta /api o WS queda abortada explícitamente (nunca un fetch colgado).
// 4) Reverb: el .env del repo DEFINE VITE_REVERB_APP_KEY (y HOST/PORT/SCHEME) y Vite los inyecta
//    en el bundle en tiempo de BUILD — no basta con "no definirla". Por eso playwright.config.ts
//    anula explícitamente esas 4 variables en `webServer.env`; así el bundle servido no lleva
//    credenciales y readReverbConfig() === null ⇒ getRealtimeClient() === null ⇒ 0 ruido de consola.
// 5) Fixtures con status_counts PRESENTE y AUSENTE (cubre ambos estados de D1).
// 6) Cada spec instala un colector que falla la prueba si aparece console.error o pageerror.
```

---

## 6. Impact on existing specs

| Spec | Impact | Action |
|---|---|---|
| `.sdd/core/specs/FRONTEND_UI.md` | **Sin cambios normativos.** La ola *ejecuta* lo ya exigido: §1 (Playwright obligatorio, `*.test.*`/`*.spec.ts` fuera de bundles), §2 (hook desacoplado, SSR safety), §3/§4 (tokens de dos capas, `--channel-*`, `tabular-nums`, `lucide-react`), §5 (paridad `es`/`en`), §6 (protocolo de consumo de AST y precedencia), §7 (serialización canónica de filtros) | Ninguna. Solo verificación de cumplimiento en review |
| `.sdd/core/CONVENTIONS.md` | **Sin cambios.** Refuerza §8 (TS estricto, primitivas, hooks sin props Inertia, presentacionales puros) y §9 (`run_ui` exige Vitest **y** Playwright con evidencia CLI) | Ninguna |
| `.sdd/core/SPEC.md` | **Impacto menor y aditivo.** §3 describe la "Frontend Foundations" y el estado del bridge shell; la ola avanza la renovación visual de `/conversations` (filtros) sin retirar el puente de hilo | Considerar (en otra sesión) matizar §3 para registrar que el panel de filtros ya consume las foundations mientras el visor de hilo permanece en puente hasta Ola 4 |
| `.sdd/core/specs/DESIGN_SYSTEM.md` | **Sin impacto — NO TOCAR.** El archivo está **en proceso de eliminación** (consolidado en `FRONTEND_UI.md §4`, donde vive la doctrina normativa de tokens de dos capas; `SPEC.md §4` ya no lo lista en el registro de sub-specs). Ninguna tarea de esta ola debe modificarlo, referenciarlo como fuente de literales ni "arreglar" su contenido: la ola consume los tokens semánticos ya definidos en `resources/css/app.css` | Ninguna. Si una tarea lo encuentra en el diff, es un error de alcance |
| `.sdd/core/specs/ENVIRONMENT.md` | **Impacto potencial.** Playwright introduce variables de entorno de E2E (`CI`, URL base del `webServer`) | Registrar en la sesión correspondiente solo si se formalizan `E2E_*`; por ahora el harness es autónomo y sin credenciales |
| `docs/architecture/contracts/inertia-and-http.md` | **Sin ruptura.** No cambia ningún endpoint; `status_counts` se documenta como **opcional** y pendiente de cableado Go (cierre `PR-7`) | Anotar el contrato opcional cuando exista la sesión XP de Go |
| `docs/ui-specs/conversations/03-desktop-filters-sidebar/*` y `06-mobile-filters-sheet/*` | **Sin cambios** (prohibido modificarlos; guardrail) | Ninguna. Solo lectura estructural |
| `.sdd/inputs/REQUIREMENTS.md` | **Normativo para esta ola.** El plan implementa §4–§6 sin desviaciones; las 5 decisiones cerradas refinan §4.2 y §4.4 | Ninguna |
| `tsconfig.json` / `vitest.config.ts` / `vite.config.ts` / `package.json` / `.gitignore` | **Impacto directo** (tooling): `e2e/**` y `playwright.config.ts` dentro de `types:check` y `npm run check`; `e2e/**` y `*.spec.ts` excluidos de `vitest.config.ts` y del plugin `exclude-inertia-test-pages` de `vite.config.ts` (que hoy solo excluye `pages/**/*.test.*`), garantizando `0` chunks `*.test*`/`*.spec*`; `@playwright/test` en `devDependencies`; `test:e2e` + `preview` en scripts; `test-results/`, `playwright-report/` ignorados | Modificar en las tareas de la sección 1 (Infraestructura Playwright) |

---

## 7. Acceptance criteria

**Infraestructura y aislamiento**

- [ ] `playwright.config.ts` define proyectos **Desktop `1280×800`** y **Mobile `390×844`** sobre `e2e/**/*.spec.ts`, con `webServer` que sirve el **build compilado** (`npm run build && npm run preview`, puerto `4173`) y `test-results/` + `playwright-report/` en `.gitignore`.
- [ ] El harness sirve el HTML inicial leyendo `public/build/manifest.json` (CSS + entry `resources/js/app.tsx` del manifest) y **no** inyecta `/@vite/client` ni el preamble de `@react-refresh`.
- [ ] El harness stubea con éxito determinista `POST /presence/heartbeat`, `POST /presence/disconnect`, `POST /presence/availability` y `POST /locale`; con `VITE_REVERB_APP_KEY` anulada en `webServer.env`, `getRealtimeClient() === null` y ningún WebSocket se abre en los specs.
- [ ] `package.json` añade **solo** `@playwright/test` a `devDependencies` (0 dependencias de runtime nuevas; sin Cypress/Puppeteer) y los scripts `test:e2e` **y `preview`** (este último no existe hoy).
- [ ] `playwright.config.ts` apunta `webServer.url` a un artefacto estático real del build (`/build/manifest.json`), no a `/`; `webServer.url` responde `200 OK` contra `vite preview` y la suite arranca sin agotar el timeout de readiness.
- [ ] `webServer.env` anula explícitamente `VITE_REVERB_APP_KEY`, `VITE_REVERB_HOST`, `VITE_REVERB_PORT` y `VITE_REVERB_SCHEME` (el `.env` del repo las define); el bundle servido en los E2E no contiene credenciales Reverb y `getRealtimeClient()` devuelve `null`.
- [ ] El binario de Chromium está instalado/cacheado (`npx playwright install chromium`) y `npm run test:e2e` arranca sin fallar por binario ausente.
- [ ] `npx vitest run` **no** ejecuta `e2e/**/*.spec.ts` y sigue en `exit 0` con `>= 220` tests.
- [ ] `npm run build` y `npm run build:ssr` terminan en `exit 0` con **0 chunks `*.test*` y 0 chunks `*.spec*`** en `public/build/` y `bootstrap/ssr/`.
- [ ] `tsconfig.json` incluye `"e2e/**/*.ts"` y `"playwright.config.ts"` en su `include` (sin `tsconfig.e2e.json` aparte), y `lint.ignorePatterns` no los excluye.
- [ ] `npm run types:check` y `npm run check` cubren `e2e/**/*.spec.ts` **y** `playwright.config.ts`, y pasan en `exit 0` (`0 errors / 0 warnings`, `0 any`, `0 @ts-ignore`, `0 eslint-disable`).
- [ ] `0` ocurrencias de `any`, `@ts-ignore` y `eslint-disable` en el código tocado.

**`<FiltersContent/>` y contenedores**

- [ ] Existen `FiltersContent.tsx`, `FiltersSidebar.tsx` y `FiltersSheet.tsx`; `<FiltersContent/>` **no** importa `usePage()` ni lee props Inertia.
- [ ] Las **6 secciones** están presentes y operativas sobre los tipos reales (`ai_state`, `status`, `window`, `category`, `assigned_agent_uuid`, `channels`/`inbox_uuids`).
- [ ] La sección `Status` nunca renderiza `Pending`; el contador aparece **solo** cuando `statusCounts` está definido (cubierto con fixture presente y ausente).
- [ ] `Channels & Inboxes` muestra `open_count` (`tabular-nums`) cuando está disponible y micro-íconos `--channel-*`, preservando las 5 llaves de `INBOX_CHANNELS` y `meta → text-channel-instagram`.
- [ ] `FiltersSheet` usa la primitiva `Sheet` con `side="bottom"`, altura `85dvh`, cuerpo scrolleable y footer fijo con `Clear all` + CTA primario y `pb-[env(safe-area-inset-bottom)]`.
- [ ] El CTA del Sheet es honesto con el borrador: muestra `Show {filtered_total} threads` solo cuando el borrador coincide con lo aplicado, y `Apply filters` / `Aplicar filtros` (sin `N`) cuando hay cambios pendientes (cubierto en Vitest con ambos estados).
- [ ] El pie del Sidebar Desktop ofrece `Apply filters` y aplica el borrador en una sola visita Inertia.
- [ ] `FiltersSidebar` se ubica debajo de `InboxScopeRibbon` + `ConversationsToolbar`, mide `~290px`, tiene scroll interno (`min-h-0 overflow-y-auto`) y **empuja** `ThreadList`.
- [ ] `Clear all` del panel limpia los 7 filtros del panel y **preserva `tab` y `q`**; `clearFilters()` global sigue enviando `{}`.
- [ ] `activeFilterCount` sigue contando solo los 6 filtros avanzados.
- [ ] Solo hay **una instancia activa** de `<FiltersContent/>` en el DOM; no existen IDs ni labels duplicados. Ningún ID del panel colisiona con `inbox-scope-*` del ribbon (cubierto en Vitest con ribbon + panel montados a la vez).
- [ ] `<FiltersContent/>` es **100 % controlado** (sin `useState` propio del borrador); el `draft` vive en el contenedor (D17).
- [ ] `<FiltersContent/>` importa `CHANNEL_ICONS`, `CHANNEL_COLOR_CLASSES`, `CHANNEL_LABELS`, `STATUS_LABELS` y `SelectableInbox` desde `lib/conversation-utils.ts`, sin mapas locales duplicados.
- [ ] El selector `Assigned Agent` no descarta un `assigned_agent_uuid` cuyo UUID no esté en `agents`; `CUSTOM_AGENT_FILTER_SENTINEL` se elimina junto con el `<aside>`.
- [ ] Solo se usan las 16 primitivas existentes en `resources/js/components/ui/` (sin `scroll-area.tsx`), `lucide-react` (`16px`, `strokeWidth={1.75}`) y tokens Layer-1/Layer-2 (sin hex crudos, sin `code.html`, sin `<svg>` inline de `svgMarkup`).

**Integración y retiro del legacy**

- [ ] `Index.tsx` ya no contiene `<aside aria-label="Advanced filters">`, ni `isLegacyFiltersOpen`, `filterCategory`, `filterStatus`, `filterAgentUuid`, `isCustomAgentFilter`.
- [ ] El panel arranca **cerrado**; `[Filters (N)]` lo abre; `Esc`, el botón cerrar y la confirmación en Mobile lo cierran. En Desktop el `Esc` lo aporta un listener `keydown` en `FiltersSidebar` (con guard `isBrowser()`, activo solo con `open === true`); en Mobile lo aporta la primitiva `Sheet`.
- [ ] El breakpoint se resuelve de forma SSR-safe: sin `window.matchMedia` en el estado inicial y sin hydration mismatch (`npm run build:ssr` en `exit 0`); no se crea `resources/js/ssr.tsx`.
- [ ] El `useEffect` del breakpoint usa guard doble `if (!isBrowser() || typeof window.matchMedia !== 'function') return;`: las suites Vitest (`jsdom`, sin `setupFiles`) no lanzan `TypeError: window.matchMedia is not a function`.
- [ ] `discoveredCategories` se conserva en `Index.tsx` y se pasa como `categories?: readonly string[]` a `<FiltersContent/>` (sugerencias de `Category`); no se elimina junto con el `<aside>`.
- [ ] El `useEffect` que resincroniza el `draft` incluye `open` en sus dependencias; `Clear all` limpia el `draft` local **y** llama a `onClearPanelFilters()` (preservando `tab`/`q`).
- [ ] Con `draft.assigned_agent_uuid` fuera de `agents` (p. ej. `agent-123`), el `Select` renderiza un `<SelectItem>` fallback con ese UUID y no pierde el valor.
- [ ] En el rango `768–1023px` (proyecto Desktop con viewport intermedio) el Sidebar abierto empuja la lista sin `scrollWidth > innerWidth`, sin colapsar `ThreadList` y sin alterar la visibilidad del visor de hilo puente.
- [ ] `[Filters (N)]`, `InboxScopeRibbon` (`inbox_uuids`), `ConversationsToolbar` (`tab`, `q`) y `<FiltersContent/>` permanecen 100 % sincronizados vía `useConversationFilters` y `buildPageHref`.
- [ ] Con el Sidebar abierto, un cambio externo de `normalizedFilters` (toggle de inbox en `InboxScopeRibbon`, popover `+N more ▾`, `Clear filters` del toolbar) **resincroniza el borrador** del panel (cubierto en Vitest y en Playwright).
- [ ] El visor de hilo puente, `MessageComposer` (cero remounts) y `Create manual test conversation` siguen operativos.

**i18n**

- [ ] Paridad `es`/`en` estricta: `i18n.test.ts` en verde; llaves nuevas para secciones, opciones de `window`, `Clear all`, `Show N threads`, resumen de inboxes y `Showing N matching conversations`.

**Tests**

- [ ] Nuevas suites Vitest: `FiltersContent.test.tsx` (6 secciones, `open_count`, micro-íconos, cero `Pending`, cambio de cada filtro, `Clear all`, `statusCounts` presente/ausente, traducciones `es`/`en`) y `FiltersContainers.test.tsx` (toggle apertura/cierre, roles ARIA, footer del Sheet, ausencia de IDs/labels duplicados).
- [ ] `Index.composer-remount.test.tsx`, `Inboxes/Index.*.test.tsx` y `tokens.test.ts` **intactos y en verde**.
- [ ] `Index.pagination-errors.test.tsx`, `Index.hardening-regression.test.tsx` e `Index.extraction-regression.test.tsx` migrados para abrir el panel y operar `<FiltersContent/>`, **sin debilitar** ninguna aserción de URL, paginación o comportamiento.
- [ ] `e2e/conversations-filters.spec.ts` cubre ambos viewports con **0 `console.error`** y **0 `pageerror`**:
  - Desktop: `scrollWidth <= innerWidth`; abrir Sidebar con `[Filters (N)]` y verificar que se posiciona bajo el toolbar, reduce el `boundingBox().width` de `ThreadList`, sin overflow horizontal y con scroll interno; aplicar combinaciones de filtros verificando URL CSV canónica, badge y preservación al paginar; `Clear all`; popover `+N more ▾` del ribbon sincronizado con el Sidebar; cambio `es` ↔ `en`; y repetir la apertura del Sidebar en un viewport intermedio `900×800` (rango `768–1023px`) verificando empuje sin overflow ni rotura del puente.
  - CTA del Sheet: con el borrador sin cambios muestra `Show {N} threads`; tras cambiar un filtro pasa a `Apply filters` (sin `N`).
  - Mobile: 1 fila compacta de navbar, ribbon con 1 pill + `+N more ▾`, filas de 3 líneas sin overflow; abrir Sheet y verificar `~85dvh`, velo, scroll interno y footer visible; seleccionar filtros y confirmar CTA verificando cierre, URL y badge.

**DoD global**

- [ ] `git diff --name-only` confirma **0 cambios en `*.go`**, **0 cambios en `MessageComposer.tsx`**, **0 cambios en `docs/ui-specs/**`**.
- [ ] Todos los gates en `exit 0` con evidencia CLI real: `npm run types:check`, `npm run check`, `npm run build`, `npm run build:ssr`, `npx vitest run` (`>= 220` tests) y la suite **Playwright** Desktop + Mobile ejecutada.
- [ ] Cada cierre de tarea y de test registra evidencia CLI (exit codes y conteos), y los cierres de UI incluyen **Playwright además de Vitest** (`CONVENTIONS.md §9`).

---

## 8. Implementation notes

Propuesta de secuencia (no es un checklist fijo):

1. **Aislar antes de construir.** Primero el tooling (`@playwright/test`, `playwright.config.ts` con `webServer` de `vite preview` sobre el build, exclusiones de `vitest.config.ts`/`vite.config.ts` incluyendo `*.spec.ts`, `e2e/` + `playwright.config.ts` en `types:check` y `npm run check`, scripts `test:e2e` **y `preview`**, `.gitignore`) con un spec mínimo que solo cargue `/conversations`. En este mismo paso: **añadir el script `preview`** (no existe), **apuntar `webServer.url` a `/build/manifest.json`** (no a `/`, porque `public/build/` no tiene `index.html` y daría 404 → timeout de readiness) y **anular las 4 `VITE_REVERB_*` en `webServer.env`** (el `.env` del repo las define y Vite las hornea en el bundle). **Instalar/cachear el binario de Chromium primero** (`npx playwright install chromium`, y `--with-deps` en CI si faltan librerías del sistema): sin el binario la suite falla antes de ejecutar cualquier aserción. **Confirmar en disco** (ya verificado: el manifest va en `public/build/manifest.json`, sin `.vite/`) que `npm run build` lo emite ahí y que `vp preview` lo sirve con `200 OK` bajo el `base` configurado, alineando `webServer.url` y la lectura del manifest en `e2e/support/inertia-fixtures.ts`; fijar `reuseExistingServer: false` para que el bundle servido siempre salga del build con `VITE_REVERB_*` anuladas (D15). Verificar de inmediato `0` chunks `*.test*`/`*.spec*`, la respuesta `200 OK` de `webServer.url` y los gates previos. Esto detecta temprano cualquier fuga de bundle o de credenciales.
2. **Contrato de tipos y hook.** Añadir `ConversationStatusCounts` + `status_counts?` (aditivo) y `clearPanelFilters` al hook, con sus unit tests dedicados. Sin UI todavía.
3. **`<FiltersContent/>` presentacional puro.** Construir las 6 secciones **100 % controladas** (`draft` / `onDraftChange` / `appliedFilters`, D17) contra props tipadas y `statusCounts?` opcional, con `FiltersContent.test.tsx` en verde antes de montar contenedores. Mantener el orden y agrupación del AST de Desktop (grupos por canal con `open_count`) como fuente estructural. Usar prefijo de IDs propio (`filters-inbox-*` o `useId()`, D18) e importar los mapas de `lib/conversation-utils.ts`.
4. **Contenedores.** `FiltersSidebar` (empuje + scroll interno, pie con `Apply filters`) y `FiltersSheet` (`85dvh` + footer fijo con CTA consciente del borrador). Ambos son **dueños del `draft`** (D17) y lo resincronizan ante cambios externos (D16). Tests de contenedor, incluyendo el assert de no-duplicación de IDs/labels y la no colisión con `inbox-scope-*`.
5. **Integración y retiro.** Reemplazar el `<aside>` y eliminar los 5 estados legacy en `Index.tsx` **más `CUSTOM_AGENT_FILTER_SENTINEL`** (huérfano tras el retiro) — pero **conservando `discoveredCategories`**, que se re-cablea a `<FiltersContent categories={...}>`; resolver el breakpoint SSR-safe; migrar los 3 tests de regresión en el mismo commit lógico para no dejar el gate rojo.
5b. **Sincronización del borrador.** Verificar en Vitest que, con el Sidebar abierto, un cambio externo de filtros (toggle de inbox en el ribbon, `+N more ▾`, `Clear filters` del toolbar) re-sincroniza el `draft` del panel (D16); añadir la aserción equivalente en Playwright.
6. **i18n.** Añadir llaves faltantes en `es` y `en` en paralelo (paridad verificada por `i18n.test.ts` y por `tsc`).
7. **Harness Playwright y specs.** Construir `e2e/support/inertia-fixtures.ts`: HTML inicial desde `public/build/manifest.json` (sin `/@vite/client` ni preamble de `@react-refresh`), navegaciones `X-Inertia` aplicando query params reales, stubs `200 OK` de `POST /presence/heartbeat`, `POST /presence/disconnect`, `POST /presence/availability` y `POST /locale`, fixtures con y sin `status_counts`, y colector que falle el test ante `console.error`/`pageerror`. Luego los specs de Desktop y Mobile. Recordar `npx playwright install chromium` antes de la primera corrida.
8. **Cierre.** Correr los cinco gates y registrar evidencia CLI (exit codes y conteos) por la disciplina de cierre SDD (`CONVENTIONS.md §9`).

**Hints de riesgo**

- **Empuje del Sidebar:** el contenedor actual de la lista usa `grid ... lg:grid-cols-12` con `lg:col-span-5 xl:col-span-4`. Pasar ese contenedor a **flex** (`flex min-h-0 flex-1 overflow-hidden`), con el Sidebar `shrink-0` y la columna de lista `min-w-0 flex-1`, es lo que hace que `ThreadList` se estreche y active su degradación `@container` **en todo el rango**, incluido `768–1023px`. Cuidar `min-w-0` (y `min-w-0` en la columna de detalle, que ya tiene `[contain:paint]`) para no provocar overflow horizontal.
- **`lg:` vs `768px`:** las utilidades `lg:` de Tailwind aplican a `1024px`, mientras el requisito habla de `≥768px`. El breakpoint del panel es un **media query propio** (`(min-width: 768px)`), independiente de `lg:`; entre `768` y `1023px` un `grid` de 1 columna no absorbería un Sidebar de ~290px, por eso el contenedor pasa a flex (D13). Validar con Playwright en `1280×800`, `390×844` y un viewport intermedio (`900×800`) verificando `scrollWidth <= innerWidth` y la integridad del visor de hilo puente.
- **Preamble de React Refresh:** si en algún momento se volviera a `vite dev` como `webServer`, el HTML interceptado debe incluir el preamble de `@react-refresh` y `/@vite/client` o `@vitejs/plugin-react` falla en runtime. La estrategia elegida (build compilado + `vite preview`) elimina esa dependencia por completo.
- **Ruido de consola de Reverb/Presence:** el `.env` del repo **define** `VITE_REVERB_APP_KEY` (y `HOST/PORT/SCHEME`), así que "no definirla" no basta: hay que **anularla en `webServer.env`**. Si en el futuro el bundle de test llevara credenciales, el harness debería stubear además `POST /broadcasting/auth` y cualquier `/app/*` de Pusher, o las aserciones de `0 console.error` dejan de ser deterministas.
- **Readiness del `webServer`:** `public/build/` no tiene `index.html`; apuntar `webServer.url` a `/` da `404` y Playwright agota el timeout sin ejecutar tests. Apuntar a `/build/manifest.json` (artefacto estático real, servido por `vite preview` bajo el `base` configurado) y comprobar el `200 OK` antes de correr la suite.
- **Deriva del borrador:** con el Sidebar abierto y un cambio externo de filtros, un `draft` que solo se inicializa al abrir el panel queda desincronizado y el siguiente `Apply` pisa el cambio externo. El efecto de sincronización debe depender de `appliedFilters` **y de `open`** (`[contentProps.appliedFilters, open]`): así se re-sincroniza tanto al abrir el panel como cuando un control externo cambia los filtros aplicados. Además, `Clear all` debe limpiar el `draft` local en el mismo handler que llama a `onClearPanelFilters()`.
- **`window.matchMedia` en jsdom:** `vitest.config.ts` no define `setupFiles`, así que `window.matchMedia` **no existe** en las suites. Un `useEffect` que solo compruebe `isBrowser()` lanza `TypeError: window.matchMedia is not a function` (jsdom sí define `window`). Usar siempre `if (!isBrowser() || typeof window.matchMedia !== 'function') return;` en el breakpoint y en cualquier listener de media query.
- **`activeFilterCount` intacto:** no tocar su fórmula; el resumen de inboxes es presentación aparte y no debe incrementar el badge.
- **No derivar conteos:** resistir la tentación de calcular `status_counts` desde `conversations.data`; si `status_counts` no llega, se omite el número.
