# KRM-Desk — Roadmap y Tablero de Ejecución

> **Regla de separación:** Este archivo es el único lugar destinado a hitos completados, secuencia de olas, cola de sesiones XP y trabajo futuro. Toda la documentación técnica (`.sdd/core/`, `ARCHITECTURE.md`, `docs/architecture/`) describe únicamente el estado vigente del sistema en tiempo presente.

- **Última actualización:** 2027-01-01
- **Último hito cerrado:** Sprint 2B-2B — Ola 3B (`2B-2B.3B`, commit `6250497`)
- **Foco activo:** Sprint 2B-2B (`PR-7`) → **Ola 4 (`2B-2B.4`: Visor de Chat + Panel `(i)` + Retiro del Monolito)**
- **Hito objetivo actual:** Dogfooding de KOIOSOFT (Tenant #1) en producción real

---

## Fase 1 — MVP y Dogfooding de KOIOSOFT (Tenant #1)

### 1.1. Backend Core, Multi-Tenant e i18n
- [x] **Sprint 1:** Cimientos Multi-Tenant en Laravel Go + PostgreSQL 18 RLS (`19/19` tablas tenant-scoped con `ENABLE + FORCE RLS`, autenticación, workspaces y Tenant Switcher).
- [x] **Sprint 2A / 2B-1 / 2B-2A:** WhatsApp, Supervisor IA nativo (JEV vía OpenRouter), RAG híbrido, motor base de `automation`, presencia en tiempo real (Reverb) y flujo conversacional completo.
- [x] **Pre-2B-2B (Migración `000200`):** Localización SSR-safe (`APP_LOCALE`, `POST /locale`, override de 3 niveles), catálogo de 8 `system_event`, `item_title` en trazas RAG, `open_count` en inboxes, `POST /conversations/{uuid}/assign`, `POST /presence/availability` y preservación de `away` en `Heartbeat`.

### 1.2. Sprint 2B-2B (`PR-7`) — Rediseño Modular de `/conversations` (*Strangler Fig*)
*Insumos congelados en `docs/ui-specs/conversations/` (`01`–`07`: `ast.json` + `screen.png`) y `docs/ui-specs/krm_desk_design_system*.md`. Estándar de verificación UI dual: Vitest (`jsdom`) + Playwright (`@playwright/test`).*

- [x] **Ola 1 (`2B-2B.1`) — Cimientos Frontend** (`fcf60d6`, `9174a4c`): 24 tokens semánticos Layer-2 (`app.css` + `tokens.test.ts`), 9 primitivas `shadcn/ui` nuevas (16 totales), contratos TS `000200`, módulo nativo `resources/js/i18n/` (`es`/`en`, 88 llaves) y `updatePresenceAvailability`.
- [x] **Ola 2 (`2B-2B.2`) — Extracción *Strangler Fig*** (`3554f75`): extracción de `conversation-utils.ts` (helpers puros + `conversationLiveReducer` + serialización CSV), `useConversationFilters.ts`, `useConversationsRealtime.ts` (*single-flight* `only: ['conversations', 'tab_counts', 'filtered_total', 'inboxes']`), `ConversationBadges.tsx` y exclusión de tests en bundle cliente/SSR.
- [x] **Ola 3A (`2B-2B.3A`) — App Shell + Bandeja Base** (`94b6553`): nuevo `AppLayout` (navbar `52px`, 1 fila móvil, idioma vía `POST /locale` y disponibilidad global vía `POST /presence/availability`), `InboxScopeRibbon` (`+N more ▾`), `ConversationsToolbar`, `ThreadList`/`ThreadRow` (`@container` Desktop + 3 líneas Mobile) y puente operativo del visor de hilo (`22/22` archivos, `220/220` tests Vitest).
- [x] **Ola 3B (`2B-2B.3B`) — Filtros Reactivos + Setup Playwright** (`6250497`):
  - Configuración base de Playwright (`@playwright/test` + `playwright.config.ts` Desktop `1280×800` / Mobile `390×844` con Vite + `page.route()` determinístico, `e2e/` bajo `types:check` y excluido de Vitest/bundles).
  - `<FiltersContent/>` compartido (6 secciones: `Channels & Inboxes` con `open_count`, `Handling Mode`, `Status` real sin `Pending` + contrato opcional `status_counts?`, `WhatsApp 24h Window`, `Category`, `Assigned Agent`) en Sidebar colapsable Desktop (`≥768px`, cerrado por defecto) y Bottom Sheet `85dvh` Mobile (`<768px`), con `Clear all` preservando `tab`/`q` y retiro definitivo del puente legacy `<aside>`. *(Specs: `03-desktop-filters-sidebar`, `06-mobile-filters-sheet`.)*
- [→] **Ola 4 (`2B-2B.4`) — Visor de Chat + Panel `(i)` + Retiro del Monolito:** `<ConversationDetail/>` (overlay no bloqueante + `Pin` `≥1440px` + `↗` + fullscreen Mobile), `<ThreadDetailsContent/>` `(i)` con `POST /assign` y `item_title`, acciones `Take Control` / `Return to AI` / `Resolve` / `POST /read`, renderizado traducido de los 8 `system_event`, compositor 24 h, retiro de tarjetas de prueba legadas y escenarios Playwright de chat/detalles. *(Specs: `02-desktop-chat-panel`, bloque `(i)` de `04-desktop-popovers`, `07-mobile-chat-fullscreen`.)*

### 1.3. Cierre `PR-7` y Arranque de Dogfooding
- [ ] **Sesión XP Backend (Cierre de contratos opcionales `PR-7`):**
  *Sin ciclo SDD completo — barrido corto TDD antes de QA en vivo para cerrar cualquier prop opcional adelantado durante las olas de UI:*
  - [x] Exponer `status_counts` (`{ open, abandoned, resolved }`) en `GET /conversations` (`handlers/conversations/filters.go` `LoadConversationStatusCounts` + emisión en `index.go`, misma base filtrada y RLS que `tab_counts`), incluir `'status_counts'` en `only` de `useConversationsRealtime.ts`, añadir test de handler Go y documentar en `docs/architecture/contracts/inertia-and-http.md`. *Evidencia CLI: `gofmt -l` sin salida, `go vet ./...` exit 0, `go test -race ./handlers/conversations/...` exit 0, `npm run types:check` exit 0, `npm run check` 0 errores/0 warnings, `npm run build` + `build:ssr` exit 0 con 0 chunks de test, `npx vitest run` 25 archivos/235 tests, `npm run test:e2e` 21/21.*
  - [ ] *(Reservar aquí cualquier otro contrato opcional de solo lectura que surja en Ola 4; ninguno puede quedar abierto al iniciar Dogfooding.)*
- [ ] **QA visual manual + verificación Playwright completa:** contraste en navegador Desktop (`1280px` / `≥1440px`) y Mobile (`390px`) contra las 7 capturas `screen.png`.
- [ ] **Sincronización documental de presente:** actualizar `docs/architecture/c4/c3-frontend.md`, `docs/architecture/frontend/frontend-map.md`, `docs/architecture/frontend-and-comms.md`, `.sdd/core/SPEC.md` y `ARCHITECTURE.md` reflejando la arquitectura final de `/conversations` en estricto tiempo presente.
- [ ] **Validación E2E en vivo + medición real de costos:** pruebas en navegador + Postman + OpenRouter real (WhatsApp, JEV, RAG, `automation`, presencia) y medición del consumo real de tokens (Qwen + JEV) para calibrar el simulador financiero.
- [ ] **Despliegue de Dogfooding:** selección de VPS definitivo y puesta en operación de KOIOSOFT como Tenant #1 en WhatsApp.

---

## Fase 2 — Salida Comercial SaaS (Enero 2027)

### 2.1. Sprint 3 — Canales Diferenciadores + `PR-8`
- [ ] **Meta Graph API:** integración nativa de Instagram DM y Facebook Messenger supervisada por JEV.
- [ ] **MercadoLibre:** preguntas pre-venta + mensajería post-venta (`pack_id`) + worker de refresco OAuth cada 6 h, protegido por JEV.
- [ ] **`PR-8` (Paridad Frontend):** modernización de `Inboxes/Index.tsx`, migración de `Dashboard` e `Inboxes` a `resources/js/i18n/` y limpieza final de `lib/realtime.ts`.

### 2.2. Sprint 4 — Blindaje AGPLv3, Autoservicio y Monetización
- [ ] **`KRM-Desk/Widget` propio:** reemplazo completo y eliminación del adaptador temporal `libre-adapter` (cierre de blindaje Clean Room / AGPLv3).
- [ ] **RBAC (`role`/`authz`) y White-Label (`setting`):** gestión de roles/permisos y personalización de marca por tenant desde UI.
- [ ] **Paneles de autoservicio en React:** configuración de reglas de `automation`, Knowledge Base (RAG) y criterios de supervisión JEV.
- [ ] **Monetización y Pagos:** sistema de créditos (`1x`/`5x`, recargas, tope en planes anuales) y pantalla de Reporte de Pagos (Bs. + Binance KYB).

---

## Frente Paralelo — Fiscal, Operativo y Comercial
- [ ] **Validación contable y fiscal (Venezuela):** confirmar con contador el plan de cuentas BA VEN-NIF 12, tratamiento de IVA (16%) por importación de servicios digitales, retenciones de ISLR al exterior y respaldo documental de reembolsos.
- [ ] **Operación financiera:** activar alertas de saldo mínimo y colchón operativo (VPS + OpenRouter) y actualizar el Excel financiero con el consumo real medido en Dogfooding.
- [ ] **Go-to-Market (primeros 10 clientes):** cerrar oferta de lanzamiento, guion de prospección (tiendas activas en MercadoLibre/WhatsApp), video demo corto y landing comercial con agente en vivo.

---

## Fase 3 — Expansión Post-Ventas (Planes Pro / Enterprise, Feb 2027+)
- [ ] Módulos avanzados de operación: Help Center, CSAT, Reportes, SLA, Horarios laborales, Macros, Equipos, Auto-asignador, OIDC/SSO, Auditoría avanzada y Rate Limiting granular.
