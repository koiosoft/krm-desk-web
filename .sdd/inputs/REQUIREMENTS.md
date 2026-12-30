# REQUERIMIENTO SDD: SPRINT 2B-2B — OLA 1 (`2B-2B.1`: CIMIENTOS FRONTEND PARA `PR-7` / `/conversations`)

## 1. Objetivo y Línea Base
Construir la capa fundacional de tokens semánticos CSS, primitivas `shadcn/ui`, tipos TypeScript pendientes del contrato `000200`, módulo i18n nativo tipado (`es`/`en` + `POST /locale`) y cliente de disponibilidad (`POST /presence/availability`) para el rediseño modular de `/conversations` (`PR-7`), **sin modificar todavía el renderizado visual ni el DOM de `Conversations/Index.tsx`, `Inboxes/Index.tsx` ni `AppLayout.tsx`**.

- **Línea base verificada (post-`FEATURE-2026-12-30-120419` / migración `000200`):**
  - Auditoría técnica: `.sdd/inputs/FRONTEND_AUDIT_PRE_2B2B.md`
  - Contratos backend cerrados: `docs/architecture/contracts/inertia-and-http.md` y `docs/architecture/contracts/realtime-events.md`
  - Sistema de diseño congelado: `docs/ui-specs/krm_desk_design_system.md` y `docs/ui-specs/krm_desk_design_system.flat.design.md`
  - Vistas congeladas (referencia de primitivas requeridas; NO se implementan en Ola 1): `docs/ui-specs/conversations/01-*` a `07-*` (`ast.json`, `screen.png`)

---

## 2. Guardrails e Invariantes Obligatorios
- **Solo Frontend + Normativa UI:** **0 cambios en Go** (`*.go`, migraciones, rutas backend). Todos los endpoints (`POST /locale`, `POST /presence/availability`, etc.) ya existen y están verificados.
- **Cero regresión visual/DOM en Ola 1:** No modificar el JSX ni los `aria-label` de `Conversations/Index.tsx`, `Inboxes/Index.tsx` ni `AppLayout.tsx`. Mantener intactas las cards de prueba legadas y todos los tests Vitest existentes en verde.
- **Stack estricto:** React + TypeScript estricto (sin `any`) + Tailwind CSS v4 + `shadcn/ui` + `lucide-react` + Inertia v3. Prohibido Vue, Pinia, `react-i18next` (u otra librería externa de i18n) y HTML/CSS copiado de `code.html`.
- **White-Label preservado:** No sobrescribir ni interferir con `--primary`, `--primary-foreground` y `--accent` inyectados en runtime por `AppLayout.tsx` (L71–L83) + `resources/js/lib/brand.ts`.
- **SSR-Safe sin `ssr.tsx`:** No crear `resources/js/ssr.tsx`. Todo helper o primitiva nueva debe proteger accesos a `window`, `document` o `localStorage` con `isBrowser()` (`resources/js/lib/realtime.ts`) o dentro de `useEffect`, manteniendo `npm run build:ssr` en `exit 0`.
- **Testing (`run_ui: true`, exclusivamente `npx vitest run` en `jsdom`):** Prohibido Playwright, Cypress o Puppeteer.
- **Gates CLI obligatorios (`exit 0`):** `npm run types:check`, `npm run check` (`vp check`: **0 errors, 0 warnings**), `npm run build`, `npm run build:ssr`, `npx vitest run`.
- **Clean Room / AGPLv3:** Excluir estrictamente `.reversa/`, `_reversa_sdd/` y `_reversa_docs/`.

---

## 3. Alcance Exacto de Ola 1

### 3.1. Tokens Semánticos (`resources/css/app.css` + `.sdd/core/specs/FRONTEND_UI.md`)
1. En `resources/css/app.css`: conservar intactos los tokens base `shadcn/ui` (`:root`, `.dark`, `@theme inline`) y la capa White-Label (`--primary`, `--primary-foreground`, `--accent`), y añadir la **Capa 2 de tokens semánticos operativos** desde `docs/ui-specs/krm_desk_design_system.md` (con variante legible en `.dark` y mapeo `--color-*` en `@theme inline` para Tailwind v4):
   - Superficies/bordes/texto extra: `--surface` (`#FFFFFF`), `--border-strong` (`#CBD5E1`), `--on-surface-variant` (`#475569`), `--on-surface-subtle` (`#64748B`).
   - Agente IA (`Sofía IA`): `--ai-container` (`#EEF2FF`), `--on-ai-container` (`#4338CA`), `--ai-border` (`#C7D2FE`).
   - Advertencia (`AI Paused`, `<4h`, banner Reverb): `--warning-container` (`#FEF3C7`), `--on-warning-container` (`#B45309`), `--warning-border` (`#FDE68A`).
   - Expirado (`24h expired`): `--expired-container` (`#FEF2F2`), `--on-expired-container` (`#B91C1C`), `--expired-border` (`#FECACA`).
   - Nota interna / Handoff JEV: `--note-container` (`#FEFCE8`), `--on-note-container` (`#854D0E`), `--note-border` (`#FEF08A`).
   - No leídos y online: `--unread-badge` (`#2563EB`), `--on-unread-badge` (`#FFFFFF`), `--emerald-dot` (`#10B981`).
   - Micro-íconos de canales: `--channel-whatsapp` (`#16A34A`), `--channel-instagram` (`#DB2777`), `--channel-mercadolibre` (`#D97706`), `--channel-livechat` (`#475569`), `--channel-email` (`#475569`).
2. Actualizar `.sdd/core/specs/FRONTEND_UI.md` siguiendo `.sdd/templates/core/SPEC.md` (normativo breve, sin código literal ni estado `Pending` ni `@components/*.html`):
   - Documentar las **2 capas de tokens CSS** (Capa 1 White-Label por tenant vs. Capa 2 tokens semánticos operativos fijos).
   - Documentar la convención de **i18n nativo tipado** en `resources/js/i18n/` (`es` por defecto, `en` soportado, determinístico desde `PageProps.locale` para SSR).
   - Documentar el protocolo de consumo de `docs/ui-specs/conversations/<vista>/{ast.json,screen.png}` (AST como plano geométrico agnóstico traducido a `shadcn/ui` + `lucide-react` + Tailwind v4, prohibiendo copiar `code.html` o `ColorARGB` literal).

### 3.2. Primitivas `shadcn/ui` Faltantes (`resources/js/components/ui/`)
Inspeccionar `package.json` y `components.json` para instalar únicamente las dependencias Radix faltantes compatibles con el esquema actual, y crear estas **9 primitivas** (sumándose a las 7 ya existentes: `avatar`, `badge`, `button`, `card`, `dropdown-menu`, `input`, `label`) usando `cn()` (`resources/js/lib/utils.ts`), estrictamente tipadas (sin `any`), SSR-safe y limpias ante `npm run check` (`0 errors`, `0 warnings`):
- `popover.tsx`
- `sheet.tsx` (con soporte `side="bottom"` para Bottom Sheets móviles)
- `select.tsx`
- `tabs.tsx`
- `tooltip.tsx`
- `separator.tsx`
- `textarea.tsx`
- `dialog.tsx`
- `checkbox.tsx`

### 3.3. Delta de Contratos TypeScript `000200` (`resources/js/types/`)
Mantener intactos los campos ya presentes en disco (`TenantSummary.default_locale`, `Inbox.open_count`, `ConversationInbox.open_count`, `Message.system_event`, `Message.system_params`, `AITurnTraceChunk.item_title`) y completar de forma aditiva, **re-exportando todos los nuevos tipos públicos en `resources/js/types/index.ts`**:
1. `resources/js/types/tenant.ts`: añadir `locale?: string;` y `supported_locales?: string[];` a `PageProps`.
2. `resources/js/types/conversation.ts`:
   - Añadir `AIControlState = 'ai_active' | 'ai_paused' | 'human'`, `ConversationTab = 'open' | 'unassigned' | 'mine' | 'closed'`, `ConversationWindowFilter = 'expiring' | 'expired'`, `ConversationTabCounts` (`open`, `unassigned`, `mine`, `closed`), y `AITurnTrace` alineado 1 a 1 con `docs/architecture/contracts/inertia-and-http.md`.
   - Añadir a `Conversation`: `unread_count?: number`, `ai_paused?: boolean`, `ai_pause_reason?: string | null`, `ai_control_state?: AIControlState`.
   - Añadir a `ConversationsPageProps`: `tab_counts?: ConversationTabCounts`, `filtered_total?: number`, `ai_turn_traces?: AITurnTrace[]`.
   - Añadir a `ConversationFilters`: `inbox_uuids?: string[]`, `channels?: string[]`, `tab?: ConversationTab | ''`, `ai_state?: AIControlState | ''`, `window?: ConversationWindowFilter | ''`, `q?: string`.
3. Verificar `AgentAvailability = 'online' | 'away' | 'offline'` en `resources/js/types/` (definir/re-exportar en una sola fuente de verdad sin duplicación).

### 3.4. Módulo i18n Nativo Tipado (`resources/js/i18n/`)
- `resources/js/i18n/es.ts`: diccionario maestro (`as const`) en español neutro LATAM.
- `resources/js/i18n/en.ts`: diccionario inglés tipado estrictamente contra `TranslationKey = keyof typeof es` (paridad verificada por `tsc --noEmit`).
- `resources/js/i18n/index.ts`:
  - `SUPPORTED_LOCALES = ['es', 'en'] as const`, `SupportedLocale`, `DEFAULT_LOCALE = 'es'`.
  - `resolveLocale(locale?: string | null): SupportedLocale` (determinístico, fallback `'es'`, sin `navigator.language`).
  - `t(locale, key, params?)` y `createTranslator(locale)` con interpolación segura `{param}` (texto plano).
  - `formatSystemEvent(locale, systemEvent, systemParams, fallbackBody)` cubriendo los **8 códigos ASCII exactos** del backend (`inactivity_abandoned`, `reopen_human_to_bot`, `human_takeover`, `return_to_ai`, `agent_assigned`, `jev_handoff`, `media_policy_handoff`, `ai_fallback_handoff`) con parámetros de whitelist (`agent_name`, `reason`) y fallback limpio a `fallbackBody` si el código es nulo o desconocido.
  - `updateUserLocale(locale: SupportedLocale)` contra `POST /locale` enviando `Accept: 'application/json'`, `Content-Type: 'application/json'`, `credentials: 'same-origin'`, `readCsrfHeaders()` (`resources/js/lib/realtime.ts`) y guard `isBrowser()`, retornando el locale confirmado o propagando error tipado si `!response.ok`.
- **Cobertura inicial de claves (`es.ts` y `en.ts`):** navegación/AppLayout, disponibilidad (`online`/`away`/`offline`), selector de idioma, los 8 `system_event`, estados reales (`open`, `abandoned`, `resolved` — sin `Pending`), modos IA (`ai_active`, `ai_paused`, `human`) y etiquetas núcleo congeladas de `/conversations` (cinta, tabs, secciones de filtros, acciones de control IA/resolver, ventana 24h, compositor `reply`/`internal_note`, encabezados del panel `(i)` y banner de reconexión Reverb).

### 3.5. Cliente de Disponibilidad (`resources/js/lib/presence.ts`)
- Mantener intactos `startPresenceHeartbeat`, `stopPresenceHeartbeat`, `sendPresenceHeartbeat` y `sendPresenceDisconnect`.
- Re-exportar `AgentAvailability` (desde `@/types`) y exportar `updatePresenceAvailability(availability: AgentAvailability)` enviando `POST /presence/availability` con JSON `{ availability }`, `Accept: 'application/json'`, `Content-Type: 'application/json'`, `credentials: 'same-origin'`, `readCsrfHeaders()`, `X-Socket-ID` (vía `getRealtimeSocketId()` si está disponible) y guard SSR `isBrowser()`.

---

## 4. Criterios de Aceptación Binarios (DoD — Ola 1)
- [ ] `resources/css/app.css` define y expone en `@theme inline` todos los tokens semánticos de Capa 2 (con variante `.dark`) sin alterar `--primary`, `--primary-foreground` ni `--accent` de `brand.ts`.
- [ ] `.sdd/core/specs/FRONTEND_UI.md` documenta las 2 capas de tokens, `resources/js/i18n/` y el protocolo de consumo de `docs/ui-specs/conversations/*/ast.json` siguiendo `.sdd/templates/core/SPEC.md`.
- [ ] Existen y compilan en `resources/js/components/ui/`: `popover.tsx`, `sheet.tsx`, `select.tsx`, `tabs.tsx`, `tooltip.tsx`, `separator.tsx`, `textarea.tsx`, `dialog.tsx` y `checkbox.tsx`.
- [ ] `resources/js/types/tenant.ts`, `resources/js/types/conversation.ts` y `resources/js/types/index.ts` completan y re-exportan el contrato `000200` sin romper campos existentes ni `npm run types:check`.
- [ ] `resources/js/i18n/{es,en,index}.ts` garantiza paridad de claves en compilación, cubre los 8 `system_event` exactos (`agent_name`, `reason`), resuelve `locale` de forma SSR-safe y soporta `updateUserLocale` (`POST /locale` con `Accept: application/json`).
- [ ] `resources/js/lib/presence.ts` exporta `updatePresenceAvailability` (`POST /presence/availability`) con guard SSR `isBrowser()`.
- [ ] `git diff --name-only` confirma **0 cambios en `*.go`** y **0 cambios visuales** en `Conversations/Index.tsx`, `Inboxes/Index.tsx` y `AppLayout.tsx`.
- [ ] Nuevos tests en Vitest (`jsdom`) cubren: `i18n` (paridad `es`/`en`, interpolación, los 8 `system_event` + fallback, `POST /locale` + guard SSR), `updatePresenceAvailability` (`POST /presence/availability` + headers CSRF/Socket + guard SSR) y `Index.additive-props.test.tsx` ampliado con los tipos reales de `@/types` (`locale`, `supported_locales`, `tab_counts`, `filtered_total`, `ai_turn_traces`, `unread_count`, `ai_control_state`, sin aserciones tautológicas ni interfaces locales duplicadas).
- [ ] Todos los gates CLI pasan en **`exit 0`**: `npm run types:check`, `npm run check` (`0 errors`, `0 warnings`), `npm run build`, `npm run build:ssr`, `npx vitest run`.

---

## 5. Fuera de Alcance de Ola 1
- Extracción *Strangler Fig* de hooks y `router.reload` ampliado → **Ola 2 (`2B-2B.2`)**.
- Nuevo `AppLayout`, cinta de inboxes, toolbar y `ThreadList`/`ThreadRow` → **Ola 3A (`2B-2B.3A`)**.
- Sidebar/Bottom Sheet de filtros → **Ola 3B (`2B-2B.3B`)**.
- Nuevo `<ConversationDetail/>`, panel `(i)` y retiro del monolito/cards de prueba → **Ola 4 (`2B-2B.4`)**.
- Actualización de `docs/architecture/frontend/` → cierre post-Ola 4.