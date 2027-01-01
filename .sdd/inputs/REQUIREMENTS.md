# REQUERIMIENTO SDD: SPRINT 2B-2B — OLA 3B (`2B-2B.3B`: FILTROS REACTIVOS + SETUP PLAYWRIGHT)

## 1. Objetivo y Línea Base
Implementar el sistema modular de **Filtros Reactivos** de `/conversations` —un `<FiltersContent/>` compartido montado en **Sidebar colapsable Desktop (`≥768px`, debajo del toolbar)** y **Bottom Sheet Mobile (`<768px`, `85dvh`)**—, retirando el puente de filtros legacy de `<aside>` dejado en Ola 3A, e incorporar la **infraestructura oficial de validación en navegador con Playwright (`@playwright/test`)** sobre Desktop y Mobile para cumplir el estándar dual de `.sdd/core/specs/FRONTEND_UI.md`.

- **Línea base verificada (`origin/main`, post-Ola 3A `94b6553` + ajuste normativo Playwright):**
  - Normativa vigente: `.sdd/core/specs/FRONTEND_UI.md` (regla dual Vitest + Playwright, tokens 2 capas, `i18n` nativo, protocolo AST y arquitectura Realtime), `.sdd/core/CONVENTIONS.md` y `.agents/skills/ui-ast-to-react/SKILL.md`.
  - Contratos backend cerrados: `docs/architecture/contracts/inertia-and-http.md` y `docs/architecture/contracts/realtime-events.md`.
  - **Insumos visuales obligatorios para Ola 3B (leer en disco antes de planificar):**
    - `docs/ui-specs/conversations/03-desktop-filters-sidebar/ast.json` y `screen.png`
    - `docs/ui-specs/conversations/06-mobile-filters-sheet/ast.json` y `screen.png`
  - Gates en verde actuales: `npx vitest run` (`22/22` archivos, `220/220` tests), `npm run types:check`, `npm run check` (`0 errors / 0 warnings`, `71` archivos limpios), `npm run build`, `npm run build:ssr` (`0` chunks `*.test*`).

---

## 2. Guardrails e Invariantes Obligatorios
- **Solo Frontend + Tooling E2E:** **0 cambios en Backend Go** (`*.go`, migraciones, rutas). Todos los filtros `000200` (`inbox_uuids`, `channels`, `tab`, `ai_state`, `window`, `category`, `q`, `status`, `assigned_agent_uuid`) ya existen en `GET /conversations` y se serializan en CSV canónico vía `buildFilterQueryParams`.
- **Protocolo estricto de consumo de AST (`.agents/skills/ui-ast-to-react/SKILL.md`):**
  - Leer `03-desktop-filters-sidebar` y `06-mobile-filters-sheet` (`ast.json` + `screen.png`) como plano estructural y proporcional.
  - **Prohibido** consumir o copiar `code.html`, usar `ColorARGB`/hex crudos, emitir `<svg>` inline de `svgMarkup`, o renderizar el estado inventado **`Pending`** (solo existen `open`, `abandoned`, `resolved`).
  - Usar estrictamente TS estricto (`0` `any`, `0` `@ts-ignore`, `0` `eslint-disable`), Tailwind CSS v4 (tokens Layer-1/Layer-2 de `app.css`), las **16 primitivas ya instaladas** en `resources/js/components/ui/` (sin `scroll-area.tsx`) y `lucide-react` (`16px`, `strokeWidth={1.75}`).
  - **Mapeo real de canales (`INBOX_CHANNELS`):** preservar las 5 llaves reales (`email`, `livechat`, `whatsapp`, `meta`, `mercadolibre`) usando el mapa de tokens existente (`meta → text-channel-instagram`) sin renombrar `'meta'` ni alterar `CHANNEL_ICONS`.
- **Frontera de puente hacia Ola 4 (Precedencia `REQUIREMENTS.md §2` > `SKILL.md §5`):**
  - **Se RETIRA en Ola 3B:** el panel puente de filtros legacy de `<aside>` (`Category`, `Status`, `Assigned agent UUID`, `Apply filters`, `Reset`), ya que `<FiltersContent/>` asume esos controles y los filtros `000200` completos.
  - **Se CONSERVAN intactos hasta Ola 4:** `resources/js/components/conversations/MessageComposer.tsx` (**0 cambios**, `Index.composer-remount.test.tsx` intacto), el visor de hilo puente (`Conversation thread`, `Conversation status controls`, `Thread messages`, `Simulate inbound message`, `Open simulator`, `Customer message body`, estado vacío `Select a conversation`) y la tarjeta legada `Create manual test conversation` (`New conversation`).
- **Dependencias npm:** **única** incorporación permitida en `package.json`: `@playwright/test` en `devDependencies` (cero dependencias de runtime nuevas; prohibidos Cypress y Puppeteer).
- **Aislamiento total de specs Playwright en builds y Vitest:**
  - Los archivos Playwright (`e2e/**`, `*.spec.ts`) **deben excluirse** de `vitest.config.ts`, del glob de páginas Inertia en `vite.config.ts` (confirmando `0` chunks `*.test*` ni `*.spec*` en `public/build/` y `bootstrap/ssr/`), y cumplir `npm run check` (`0 errors / 0 warnings`) y `npm run types:check`.
- **SSR-Safe sin `ssr.tsx`:** No crear `resources/js/ssr.tsx`. Cero `window.matchMedia` en estado inicial de React; sin *hydration mismatch* (`npm run build:ssr` en `exit 0`).
- **Clean Room / AGPLv3:** Excluir estrictamente `.reversa/`, `_reversa_sdd/` y `_reversa_docs/`.

---

## 3. Verificación Previa Obligatoria en Planificación (antes de cortar tareas)
Al leer el código real para redactar `.sdd/plans/FEATURE.md`:
1. Inspeccionar `docs/ui-specs/conversations/03-desktop-filters-sidebar/{ast.json,screen.png}` y `06-mobile-filters-sheet/{ast.json,screen.png}` y documentar en el plan las secciones exactas, controles, spacing y comportamiento de footer/encabezado de cada vista.
2. Inspeccionar en disco `resources/js/types/conversation.ts` (`ConversationWindowFilter`, `AIControlState`, `ConversationStatus`, `ConversationFilters`), `resources/js/hooks/useConversationFilters.ts`, `resources/js/lib/conversation-utils.ts`, `resources/js/components/conversations/{InboxScopeRibbon,ConversationsToolbar,ThreadList}.tsx` y `resources/js/pages/Conversations/Index.tsx` para verificar los literales exactos de cada enum y cómo interactúa `activeFilterCount` con el nuevo panel.
3. Inspeccionar `Index.pagination-errors.test.tsx`, `Index.hardening-regression.test.tsx`, `Index.extraction-regression.test.tsx` e `Index.composer-remount.test.tsx` para mapear qué selectores pertenecían al `<aside>` puente y definir su migración limpia hacia `<FiltersContent/>` sin debilitar aserciones de comportamiento.
4. Inspeccionar `package.json`, `vite.config.ts`, `vitest.config.ts`, `tsconfig.json` y los comandos de arranque local del proyecto para definir una arquitectura de ejecución Playwright **determinística, aislada y reproducible** (sin depender de credenciales externas de OpenRouter ni WhatsApp Cloud API).

---

## 4. Alcance Exacto de Ola 3B

### 4.1. Infraestructura Base de Playwright (`@playwright/test`)
- Instalar `@playwright/test` en `devDependencies` y crear `playwright.config.ts` con:
  - Directorio de specs `e2e/` (`*.spec.ts`).
  - Proyectos/perfiles explícitos para **Desktop (`1280×800`)** y **Mobile (`390×844`)**.
  - Script claro en `package.json` (p. ej. `test:e2e`) y configuración de artefactos (`test-results/`, `playwright-report/`) ignorados en `.gitignore`.
- Actualizar `vitest.config.ts` y `vite.config.ts` (y `tsconfig.json` si corresponde) para garantizar que:
  - `npx vitest run` **no** ejecute archivos `e2e/**/*.spec.ts`.
  - `npm run build` y `npm run build:ssr` produzcan **`0` chunks `*.test*` y `0` chunks `*.spec*`**.
  - `npm run check` y `npm run types:check` pasen en `exit 0` con `0 errors / 0 warnings`.

### 4.2. Componente Compartido `<FiltersContent/>` (`resources/js/components/conversations/FiltersContent.tsx`)
Construir un componente único, reutilizable y desacoplado de `usePage()` (siguiendo `03-desktop-filters-sidebar` y `06-mobile-filters-sheet`) que renderice las **6 secciones de filtrado** sobre los tipos reales de `@/types`:
1. **Channels & Inboxes (`channels`, `inbox_uuids`):**
   - Checkboxes por canal soportado (`whatsapp`, `meta`, `mercadolibre`, `livechat`, `email`) con micro-íconos `--channel-*`.
   - Lista de inboxes disponibles con checkbox, micro-ícono de canal, nombre y contador real `open_count` (`tabular-nums`) cuando esté disponible.
2. **Handling Mode (`ai_state`):**
   - Opciones reales de `AIControlState` (`All` + `Sofía IA` con `--ai-*`, `AI Paused` con `--warning-*`, `Human` neutro).
3. **Status (`status`):**
   - Opciones reales de `ConversationStatus` (`All`, `Open`, `Abandoned`, `Resolved` — **nunca `Pending`**).
4. **WhatsApp 24h Window (`window`):**
   - Opciones exactas del tipo `ConversationWindowFilter` en `resources/js/types/conversation.ts` (p. ej. `All`, activa, por vencer `<4h`, expirada).
5. **Category (`category`):**
   - Campo controlado con etiqueta accesible (`Category` / traducción `es`/`en`), normalizado con `trim`.
6. **Assigned Agent (`assigned_agent_uuid`):**
   - Selector accesible (`Select` o control tipado de `shadcn/ui`) alimentado con `agents` disponibles + opción "Todos" (preservando compatibilidad con filtrado por UUID).

- **Comportamiento de aplicación y limpieza:**
  - Soportar acciones claras de aplicación (`Apply filters` / `Show N threads`) y limpieza (`Clear all` / `Reset`) conectadas a `useConversationFilters` (`applyFilters` / `clearFilters`) preservando `tab` y `q` según el contrato definido en el plan.
  - Mostrar solo una instancia activa de controles de formulario en el DOM a la vez (sin duplicar labels/IDs simultáneos entre Desktop y Mobile).

### 4.3. Contenedores Responsivos: Sidebar Desktop y Bottom Sheet Mobile
- **`FiltersSidebar` (Desktop `≥768px`, `03-desktop-filters-sidebar`):**
  - Sidebar izquierdo colapsable (`~290px`, `shrink-0 border-r border-border bg-surface`) ubicado **debajo de `InboxScopeRibbon` + `ConversationsToolbar`**.
  - Al abrirse mediante `[Filters (N)]`, **empuja horizontalmente** a `ThreadList` (que activa su degradación progresiva `@container` sin recortar controles ni crear scroll horizontal) y cuenta con su propio scroll vertical interno (`min-h-0 overflow-y-auto`).
- **`FiltersSheet` (Mobile `<768px`, `06-mobile-filters-sheet`):**
  - Implementado con la primitiva existente `Sheet` (`side="bottom"`), altura **`85dvh`** (`h-[85dvh] max-h-[85dvh]`), velo oscuro, cuerpo scrolleable (`flex-1 min-h-0 overflow-y-auto`) y footer fijo inferior con `pb-[env(safe-area-inset-bottom)]` conteniendo **`Clear all`** y el botón primario **`Show N threads`** (o equivalente traducido) que aplica el borrador y cierra el sheet.
- **Estado de apertura:** controlado desde `Conversations/Index.tsx` vía `[Filters (N)]` en `ConversationsToolbar`, con cierre accesible (`Esc`, botón cerrar, y al confirmar en Mobile).

### 4.4. Integración en `Conversations/Index.tsx` y Retiro del Puente Legacy de Filtros
- Retirar el bloque puente de filtros legacy de `<aside>` y reemplazarlo por `FiltersSidebar` (Desktop) + `FiltersSheet` (Mobile) renderizando `<FiltersContent/>`.
- Verificar que `[Filters (N)]`, `InboxScopeRibbon` (`inbox_uuids`), `ConversationsToolbar` (`tab`, `q`) y `<FiltersContent/>` se mantengan 100% sincronizados a través de `useConversationFilters` y `buildPageHref`.
- Mantener completamente operativos el visor de hilo puente, `MessageComposer` y `Create manual test conversation` hasta Ola 4.

### 4.5. Diccionario `resources/js/i18n/{es,en}.ts`
- Reutilizar llaves existentes y agregar las llaves faltantes para las 6 secciones de filtros, etiquetas de opciones (`window`, `ai_state`, `status`, `agents`), encabezados y acciones del Sidebar/Bottom Sheet (`Clear all`, `Show N threads`, `Filters`), manteniendo paridad estricta en compilación.

---

## 5. Cobertura de Pruebas Requerida (Vitest `jsdom` + Playwright)

### 5.1. Vitest (`npx vitest run` en `jsdom`)
1. **Nuevas suites dedicadas:**
   - `FiltersContent.test.tsx`: render de las 6 secciones, `open_count`, micro-íconos `--channel-*`, cero `Pending`, cambios de cada filtro, `Clear all`/`Reset`, y traducciones `es`/`en`.
   - `FiltersContainers.test.tsx` (o `FiltersSidebar.test.tsx` + `FiltersSheet.test.tsx`): toggle apertura/cierre, roles ARIA, footer del Bottom Sheet (`Clear all` + CTA), y garantía de ausencia de labels/IDs duplicados en el DOM.
2. **Suites de regresión existentes:**
   - `Index.composer-remount.test.tsx`, `Inboxes/Index.*.test.tsx` y `tokens.test.ts` **intactos y en verde**.
   - `Index.pagination-errors.test.tsx`, `Index.hardening-regression.test.tsx` e `Index.extraction-regression.test.tsx` actualizados solo donde apunten al antiguo `<aside>` puente para interactuar con `<FiltersContent/>`, sin debilitar ninguna aserción de comportamiento ni de URL/paginación.

### 5.2. Playwright (`@playwright/test` — navegador real)
Crear suite E2E/UI en `e2e/conversations-filters.spec.ts` cubriendo ambos viewports con aserciones de cero `console.error` y cero `pageerror`:
- **Desktop (`1280×800`):**
  1. Render de `AppLayout` (`52px`), `InboxScopeRibbon`, `ConversationsToolbar` y `ThreadList` con `document.documentElement.scrollWidth <= window.innerWidth` (cero overflow horizontal).
  2. Abrir el Sidebar con `[Filters (N)]`: verificar que se posiciona debajo del toolbar, empuja `ThreadList` reduciendo su ancho computado (`boundingBox().width`), mantiene `0` overflow horizontal y permite scroll vertical interno.
  3. Aplicar combinaciones de filtros (`channels`/`inbox_uuids`, `ai_state`, `status`, `window`, `category`, `assigned_agent_uuid`): verificar actualización de URL con serialización CSV canónica, badge `[Filters (N)]`, preservación de filtros al paginar y limpieza total con `Clear all`.
  4. Abrir el popover `+N more ▾` de `InboxScopeRibbon`, alternar un inbox y validar sincronización con el Sidebar.
  5. Cambiar idioma (`es` ↔ `en`) y disponibilidad en `AppLayout` verificando respuesta real sin errores de consola.
- **Mobile (`390×844`):**
  1. Render de navbar de 1 fila compacta, ribbon con 1 pill + `+N more ▾`, toolbar y filas de 3 líneas sin overflow horizontal (`scrollWidth <= innerWidth`).
  2. Abrir el Bottom Sheet con `[Filters (N)]`: verificar altura `~85dvh`, visibilidad del velo, scroll interno del cuerpo y visibilidad del footer fijo (`Clear all` + CTA) dentro del viewport.
  3. Seleccionar filtros en el Bottom Sheet y confirmar CTA: verificar cierre del sheet, actualización de URL y actualización del badge `[Filters (N)]`.

---

## 6. Criterios de Aceptación Binarios (DoD — Ola 3B)
- [ ] Playwright (`@playwright/test`) está configurado en `playwright.config.ts` con proyectos Desktop (`1280×800`) y Mobile (`390×844`), excluido de `vitest.config.ts` y de los bundles cliente/SSR (`0` chunks `*.test*` ni `*.spec*`), y ejecutable vía script de `package.json`.
- [ ] Existen y compilan en TS estricto (`0` `any`, `0` `@ts-ignore`, `0` `eslint-disable`): `FiltersContent.tsx` y los contenedores responsivos Sidebar Desktop + Bottom Sheet Mobile `85dvh` usando únicamente las 16 primitivas existentes en `resources/js/components/ui/`, `lucide-react` y tokens Layer-1/Layer-2 (cero `code.html`, cero hex crudos, cero `Pending`, cero `scroll-area.tsx`).
- [ ] `<FiltersContent/>` implementa las 6 secciones (`Channels & Inboxes` con `open_count`, `Handling Mode`, `Status` real, `WhatsApp 24h Window`, `Category`, `Assigned Agent`) con paridad estricta `es`/`en` en `resources/js/i18n/`.
- [ ] El puente legacy de filtros `<aside>` se retira de `Conversations/Index.tsx`, mientras el visor de hilo puente, `MessageComposer` (cero remounts) y `Create manual test conversation` permanecen operativos hasta Ola 4.
- [ ] `git diff --name-only` confirma **0 cambios en `*.go`**, **0 cambios en `MessageComposer.tsx`** y **0 cambios en `docs/ui-specs/**`**.
- [ ] Todos los gates CLI pasan en **`exit 0`**: `npm run types:check`, `npm run check` (`0 errors / 0 warnings`), `npm run build`, `npm run build:ssr` (`0` chunks `*.test*`/`*.spec*`), `npx vitest run` (`>= 220` tests), y suite **Playwright** Desktop + Mobile con evidencia real de ejecución.

---

## 7. Fuera de Alcance de Ola 3B
- `<ConversationDetail/>` (overlay no bloqueante + `Pin` `≥1440px` + `↗` + fullscreen Mobile), panel `(i)` de trazas IA (`item_title`), acciones `Take Control`/`Return to AI`/`Assign`/`Resolve`/`Read`, renderizado de `system_event`, compositor 24 h final y retiro de tarjetas de prueba legadas → **Ola 4 (`2B-2B.4`)**.
- Migración visual de `Dashboard.tsx` e `Inboxes/Index.tsx` → **Sprint 3 (`PR-8`)**.
