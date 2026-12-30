---
description: Feature plan — Micro-ciclo PRE-2B-2B: cierre de las 3 micro-brechas del Paso 0 (/conversations) y base backend de localización (i18n) SSR-safe: migración 000200 (locale preferences), códigos system_event en notas internas del sistema, item_title en ai_turn_traces, open_count en inboxes, POST /conversations/{uuid}/assign y POST /presence/availability.
category: SDD
run_ui: true
---

# Feature Plan

## 0. Summary

Habilitar la base backend que Sprint 2B-2B (`PR-7`) consume sin tocar Go: preferencia de idioma SSR-safe (`es` LATAM por defecto, `en` opcional) resuelta por el servidor en shared `PageProps`, metadatos estructurados independientes del idioma (`system_event` + `system_params`) en las notas internas del sistema, y el cierre de las 3 micro-brechas detectadas en el Paso 0 del diseño congelado de `/conversations` (`item_title` en `ai_turn_traces`, `open_count` en `inboxes`, asignación manual + cambio explícito de disponibilidad).

Beneficia a: agentes humanos del tenant (timeline de `/conversations` traducible, reasignación manual, disponibilidad explícita), y al equipo (cierre de contrato antes del refactor de React).

**`run_ui: true`** (frontmatter) — validación UI **exclusivamente** en `npx vitest run` (`jsdom`). Cero Playwright/Cypress/Puppeteer.

---

## 1. Scope

### In scope

1. **Migración `000200`** (`tenants.default_locale`, `users.locale`) + variable `APP_LOCALE=es` + resolución determinística `locale`/`supported_locales` en `PageProps` + endpoint autenticado `POST /locale`.
2. **Códigos `system_event`** en `messages.channel_metadata` (`system_event` + `system_params` sanitizados) para las 8 notas internas del sistema, preservando `body` **y `control_event`** intactos; proyección aditiva y segura en `MessageProp`.
3. **`item_title`** en `ai_turn_traces[].retrieved_chunks` (1 consulta agrupada bajo RLS + fallback determinístico).
4. **`open_count`** en `inboxes` de `GET /conversations` (1 consulta agrupada bajo RLS).
5. **`POST /conversations/{uuid}/assign`** (reasignación manual a agente humano activo del mismo tenant).
6. **`POST /presence/availability`** (cambio explícito `online`/`away`/`offline`) + **invariante de `POST /presence/heartbeat`** que no sobrescribe `away` (BD **y** Redis).
7. **Validación UI aditiva** exclusivamente en `npx vitest run` (`jsdom`) + `npm run check` en `exit 0`.

### Out of scope (con rationale)

| Item | Rationale |
|---|---|
| `resources/js/i18n/` (`es.ts`, `en.ts`, `t()`) | Pertenece a Sprint 2B-2B (`PR-7`); este micro-ciclo no adelanta diccionarios. |
| Selector visual de idioma / disponibilidad en `AppLayout` | `PR-7` (solo sistema de diseño Stitch); aquí solo endpoints + props. |
| Refactor modular de `Conversations/Index.tsx` (7 capturas Stitch) | `PR-7`. |
| `category` editable por conversación | Descartada explícitamente: permanece en solo lectura heredada de `inboxes.category`; no hay columna ni endpoint. |
| Traductor backend de validadores del framework | Fuera de alcance v1. |
| Playwright / Cypress / Puppeteer | Prohibido por `FRONTEND_UI.md §1` y `CONVENTIONS.md §9`. |
| Backfill masivo de `system_event` en notas históricas | `000200` es solo `ADD COLUMN`; las notas sin `system_event` deben seguir renderizando (`system_event` nil → React cae a `body`). |
| Whitelist de `MessageProp.ChannelMetadata` | **Decisión cerrada**: no tocar el contrato existente para no romper `messages_test.go`, `whatsapp_messaging_test.go` ni `assertNoSensitiveMessageOrAttachmentKeys`. |

### Assumptions and dependencies

- **Baseline verificado (recon del 30 Dic 2026):**
  - Última migración: `database/migrations/2024_01_01_000190_add_conversation_unread_count_and_automation_indexes.go` → `000200` es el siguiente slot libre.
  - 19/19 tablas tenant-scoped con `ENABLE + FORCE ROW LEVEL SECURITY`, 0 FKs simples indebidas, 0 funciones `SECURITY DEFINER`.
  - `tenant_users.availability` **ya** tiene `CHECK availability IN ('online','away','offline')` (migración `2024_01_01_000020`); **no** requiere cambio de esquema.
  - El puerto `ws.Broadcaster` ya expone `PublishConversationAssigned`, `PublishConversationUpdated`, `PublishInternalNote`, `PublishAvailabilityUpdated` → **0 cambios en `ws/`**.
  - `handlers/presence/presence.go::Heartbeat` escribe `availability = 'online'` **en BD** y en **dos** llamadas a `services.AgentCache{}.SetPresence(..., Availability: availabilityOnline)`: (a) rama `availabilityChanged || shouldUpdateLastActive`, (b) rama `else if !touched` (cache miss de Redis). Ambas son puntos de fuga `away → online`.
  - El patrón Inertia del repo es `r.Header.Get("X-Inertia") != "" && !r.ExpectsJSON()` → `303 SeeOther` + `inertia.ClearHistory` (visto en `handlers/conversations/control.go:241`, `messages.go:379`, `read_test.go:211`).
  - `config/` registra configuración propia vía `appconfig.RegisterAutomation(app)` + `AutomationFrom(ctx)` (`config/automation.go:172,187`) y `RegisterMedia` + `MediaFrom` (`config/media.go:292,308`). `APP_LOCALE` **debe** seguir ese mismo patrón.
  - Precedente de auditoría unificada: `handlers/conversations/messages.go:518-525` (`StoreMessage`) ya condiciona `ai_paused_at` y `ai_pause_reason`.
- **Guard hydration — VERIFICADO (go.laravel.com v0.4.0):** `auth.Session[models.User]` (registrado en `bootstrap/app.go:35`, sin `ModelUsers` custom en el repo) carga el usuario vía `guard.load` → `users.Find` → `auth.ModelUsers.Find` → `model.Find[U]` → `Builder.Find` → `Builder.one` → `db.Query.First[T]`. Ese camino **no fija `Select`**: en `db/read.go:223-224`, `if len(q.columns) == 0 { sb.WriteByte('*') }` emite `select *`. Como `users` no tiene columnas generadas/ocultas y `models.User` no declara tags `db:`, el nuevo `Locale *string` con tag `db:"locale"` se hidrata por nombre en el siguiente request autenticado. **No se requiere cambio en el guard.** El test E2E (§7.4) queda como pinna de regresión, no como bloqueo.
- **Merge de `inertia.Props` — VERIFICADO (go.laravel.com v0.4.0):** `inertia/resolve.go:136-137` hace `all := maps.Clone(shared); maps.Copy(all, props)` → `maps.Copy` sobrescribe ante colisión de clave. La doc del propio `Middleware.Share` (`inertia/inertia.go:52-55`) y `docs/inertia.md:426,484` lo confirman: "A page's own prop replaces a shared prop of the same name". Por tanto el `locale` de página (3 niveles) **sobrescribe** el de `share()` (2 niveles) sin necesidad de merge especial ni de `inertia.DeepMerge`.
- **Dependencias externas:** ninguna. Tests 100% offline; prohibido `FlushDB` en Redis DB 0.
- **`FOLLOW_UP.md`:** confirmado vacío (0 ítems abiertos). Nada que incorporar.

---

## 2. Data model

| Entity | Fields | Relationships | Migration |
|---|---|---|---|
| `tenants` | **`default_locale TEXT NOT NULL DEFAULT 'es' CHECK (default_locale IN ('es','en'))`** (nuevo, `db:"default_locale"`) | — (tabla root, 1 política `SELECT` existente, sin cambio) | `ALTER TABLE tenants ADD COLUMN` en `000200` |
| `users` | **`locale TEXT NULL CHECK (locale IS NULL OR locale IN ('es','en'))`** (nuevo, `Locale *string`) | — (no tenant-scoped; sin RLS) | `ALTER TABLE users ADD COLUMN` en `000200` |
| `messages` | **sin cambios de esquema.** `channel_metadata` (JSONB) aloja `{"system_event": "<code>", "system_params": { ... }}` en notas `direction='internal_note' AND sender_type='system'`, **agregados** sobre las claves existentes (`control_event`, `ai_pause_reason`) | `(tenant_id, conversation_id) -> conversations` (compuesta, existente) | **none** |
| `tenant_users` | **sin cambios de esquema.** Reutiliza `availability` + `last_active_at` existentes | `(tenant_id, user_id)` compuesta, existente | **none** |
| `conversations` | **sin cambios de esquema.** `ai_paused_at`, `ai_pause_reason`, `assigned_agent_id`, `unread_count` existentes | — | **none** |
| `ai_turn_logs` | **sin cambios.** `retrieved_chunks` JSONB se enriquece en proyección (no en persistencia) | — | **none** |
| `inboxes` | **sin cambios.** `open_count` es agregado de proyección desde `conversations` | — | **none** |
| `knowledge_items` | **sin cambios.** Solo lectura agrupada para `item_title` | — | **none** |

**Módulo nuevo de locales (`models/locale.go`):**

```
LocaleES = "es"; LocaleEN = "en"
SupportedLocales() []string        // ["es", "en"]
IsSupportedLocale(string) bool
NormalizeLocale(string) (string, bool)   // trim + lower; "" -> ("", false)
ResolveLocale(userLocale, tenantDefault *string, appDefault string) string
```

**Invariantes de la migración `000200`** (per `DATABASE_RLS.md`):
- **0 tablas nuevas**, **0 relajaciones de RLS**, **0 `UPDATE` masivos de backfill**, **0 `SECURITY DEFINER`**, **0 FKs nuevas**.
- `tenants` conserva 1 política `SELECT`; `users` no es tenant-scoped (no gana RLS).
- `000200` se registra en `database/migrations/migrations.go`.

---

## 3. Contracts

### 3.1. API — endpoints

| Método | Ruta | Middleware | Payload | Respuesta | Errores |
|---|---|---|---|---|---|
| `POST` | `/locale` | `auth.Authenticate` (mismo grupo que `logout` / `tenant/switch` — **sin** `TenantContextTx`) | `{"locale": "es"\|"en"}` (JSON o form) | `200 {"locale":"..."}` JSON/XHR **o** `303 SeeOther` redirect back + `inertia.ClearHistory` | `422` sanitizado si inválido/vacío (sin mutar BD); `405` si no POST |
| `POST` | `/conversations/{uuid}/assign` | `auth.Authenticate` + `middleware.TenantContextTx` — `.Where("uuid", routing.UUID)` | `{"agent_uuid": "<uuid>"}` | `controlResponse(r, updatedConv, targetAgent.UUID)` (paridad exacta con `TakeControl`/`ReturnToAI`); eventos post-COMMIT | `404` si la conversación no existe o es de otro tenant; `422` si `agent_uuid` inválido, no existe, es de otro tenant, `kind='ai'` o `is_active=false` |
| `POST` | `/presence/availability` | `auth.Authenticate` + `middleware.TenantContextTx` | `{"availability": "online"\|"away"\|"offline"}` | `200 {"availability":"...","last_active_at":...}` | `422` sanitizado si valor fuera del set canónico (los 3 valores ya los enforza el `CHECK` de `tenant_users`) |

Registradas en `routes/web.go`: `/assign` y `/presence/availability` en el grupo `route.Middleware(auth.Authenticate{}, middleware.TenantContextTx{})` existente; `/locale` en el grupo `route.Middleware(auth.Authenticate{})`. Nombres: `locale.update`, `conversations.assign`, `presence.availability`.

### 3.2. Events / signatures (post-COMMIT, vía `ws.Broadcaster`)

| Acción | Eventos emitidos (orden) | Builder existente |
|---|---|---|
| `POST /conversations/{uuid}/assign` | `.conversation.assigned` → `.conversation.updated` → `.internal_note.created` | `buildControlTransitionPlan` + `publishControlTransition` (`handlers/conversations/control.go:332,398`) — despachan `event.Dispatch` **y** `broadcaster.Publish*` para los 3 eventos |
| `POST /presence/availability` | `.availability.updated` **solo si el estado cambió** | `ws.PublishAvailabilityUpdated` (ya existe) |
| `POST /locale` | ninguno (no es tenant-scoped, no hay canal) | — |

**Prohibido:** `ws.Publish*` fuera de `ws/`. Todo a través del puerto tipado. Tests con `ws.RecordingBroadcaster`.

**Firmas Go nuevas propuestas:**

```go
// models/locale.go
const (
    LocaleES = "es"
    LocaleEN = "en"
)
func SupportedLocales() []string
func IsSupportedLocale(string) bool
func NormalizeLocale(string) (string, bool)
func ResolveLocale(userLocale *string, tenantDefault *string, appDefault string) string

// config/locale.go  (mismo patrón que config/automation.go)
func RegisterLocale(app *laravel.Registrar) error
func LocaleFrom(ctx context.Context) *Locale

// handlers/conversations/assign.go
func Assign(r *web.Request) *web.Response

// handlers/presence/availability.go
func Availability(r *web.Request) *web.Response

// handlers/locale/update.go
func Update(r *web.Request) *web.Response
```

**`APP_LOCALE` — patrón de registro (obligatorio, M1):** `appconfig.RegisterLocale(app)` en `bootstrap/app.go` junto a `RegisterMedia`/`RegisterAutomation`; lectura vía `appconfig.LocaleFrom(ctx)`. Carga desde `app.Env()`, validación con fallback seguro a `"es"` si vacío o no soportado. **No** leer `os.Getenv` directo ni duplicar el patrón.

**Proyecciones aditivas (sin cambiar campos existentes):**

```go
// handlers/conversations/index.go — MessageProp (2 campos nuevos, ambos omitempty)
SystemEvent  *string           `json:"system_event,omitempty"`
SystemParams map[string]string `json:"system_params,omitempty"`

// handlers/conversations/index.go — ConversationInboxProp
OpenCount int `json:"open_count"`   // SIN omitempty (decisión cerrada)

// handlers/conversations/ai_turn_traces.go — AITurnTraceChunkProp
ItemTitle string `json:"item_title"`
```

**Shared `PageProps` aditivos (`bootstrap/app.go share(r)`):**

```
locale: string                 // 2 niveles: user.locale → APP_LOCALE
supported_locales: ["es","en"]
```

**Props por-página con tenant (override de 3 niveles — lista explícita, M2):**

| Handler | Página Inertia | ¿Override 3 niveles? |
|---|---|---|
| `handlers/dashboard/dashboard.go:86` | `Dashboard` | **Sí** |
| `handlers/inboxes/index.go:152` | `Inboxes/Index` | **Sí** |
| `handlers/conversations/index.go:380` | `Conversations/Index` (`GET /conversations` y `GET /conversations/{uuid}`) | **Sí** |
| `handlers/auth/login.go:57` | `Auth/Login` | No — hereda 2 niveles de `share()` |
| `handlers/welcome/welcome.go:10` | `Welcome` | No — hereda 2 niveles de `share()` |

```
locale: string   // 3 niveles: user.locale → activeTenant.DefaultLocale → APP_LOCALE
                 // (clave `locale` de página → sobrescribe la de share() por merge standard de Inertia)
```

**Catálogo `system_event` (cerrado, ASCII):** `inactivity_abandoned`, `reopen_human_to_bot`, `human_takeover`, `return_to_ai`, `agent_assigned`, `jev_handoff`, `media_policy_handoff`, `ai_fallback_handoff`.

**`system_params` — whitelist explícita:** solo `agent_name` y `reason`. Cada valor: trim + tope de runas (≤ 200) + sanitizado tipo `sanitizeTraceText` / `SanitizeAITurnLogError`-esque para `reason`. **Nunca** `BIGINT`, `agent_id`, `user_id`, `ai_profile_id`, `encrypted_*`, `webhook_secret`, rutas de disco ni PII.

**Coexistencia de claves en `channel_metadata` (obligatorio, C3):** `system_event` y `system_params` **se agregan** al mapa; **`control_event` y `ai_pause_reason` se preservan**. `control.go:91` ya persiste `{"control_event":"human_takeover","ai_pause_reason":"human_takeover"}` y `control.go:211` `{"control_event":"return_to_ai"}`. Ningún implementador debe reemplazar `control_event` por `system_event`.

**Regla unificada de auditoría de pausa IA (`ai_paused_at` / `ai_pause_reason`) — las 3 vías humanas:**

| Vía | `ai_paused_at` | `ai_pause_reason` |
|---|---|---|
| `StoreMessage` (`messages.go:518-525`) | escribe `&now` solo si `!conv.AIPaused \|\| conv.AIPausedAt == nil` | escribe `human_takeover` solo si `nil` o vacío |
| `TakeControl` (`control.go:76-77`) | **cambia** a la misma regla condicional | **cambia** a la misma regla condicional |
| `Assign` (nuevo) | misma regla condicional | misma regla condicional |

Semántica: preservar la causa raíz de auditoría (`jev_handoff`, `media_policy_handoff`, …) para el panel `(i)` de Sprint 2B-2B. Escribir `&now` / `'human_takeover'` **únicamente** cuando estén vacíos/nulos.

> **Impacto en tests existentes:** `handlers/conversations/control_test.go` hoy espera sobrescritura en `TakeControl`. Aserciones a actualizar: `control_test.go:141` (`AIPausedAt.Equal(frozen)`), `:172-177` (`ai_pause_reason == "human_takeover"` + `wantFields`), y el fixture `:304` que siembra `ai_paused_at`/`ai_pause_reason` previos. El test de `ReturnToAI` (que limpia los campos a `nil`) **no** cambia.

### 3.3. Errors

| Caso | Código | Mensaje |
|---|---|---|
| `POST /locale` con locale vacío o no soportado | `422` | sanitizado (no leak, no muta BD) |
| `POST /locale` método ≠ POST | `405` | `web.Abort(http.StatusMethodNotAllowed)` |
| `POST /assign` conversación inexistente / de otro tenant | `404` | sanitizado |
| `POST /assign` `agent_uuid` inválido / no existe / `kind='ai'` / `is_active=false` | `422` | sanitizado |
| `POST /availability` valor fuera de `{online,away,offline}` | `422` | sanitizado |
| `POST /availability` sin tenant activo / membership | reutiliza `withTenantMember` existente (`401`/redirect) | — |

> `NormalizeLocale("")` → `("", false)` (no acepta vacío como "es"). El fallback `APP_LOCALE` vive en `ResolveLocale`, no en el validador.

---

## 4. Solution architecture

```mermaid
flowchart LR
  U[Agente humano] -->|POST /locale| L[handlers/locale.Update]
  U -->|POST /conversations/uuid/assign| A[handlers/conversations.Assign]
  U -->|POST /presence/availability| P[handlers/presence.Availability]
  U -->|POST /presence/heartbeat| H[handlers/presence.Heartbeat]

  L --> M1[(models.User.locale)]
  CFG[config.RegisterLocale / LocaleFrom] -.-> S
  L -.->|2 niveles| S[bootstrap.app.share]
  A -->|WithTenantTx| T1[(conversations)]
  A -->|nota sistema| T2[(messages.channel_metadata)]
  A -->|buildControlTransitionPlan+publishControlTransition post-COMMIT| B[ws.Broadcaster + event.Dispatch]
  P -->|WithTenantTx| T3[(tenant_users.availability)]
  P -->|sync 3 estados| C[(services.AgentCache Redis)]
  P -->|post-COMMIT si cambió| B
  H -->|effectiveAvailability: nunca away→online| T3
  H -->|2 llamadas SetPresence con effectiveAvailability| C

  S -->|PageProps 2 niveles| UI[Inertia · React SSR]
  H2[dashboard / inboxes / conversations] -->|PageProps.locale 3 niveles| UI

  IDX[handlers/conversations.Index] -->|1 query agrupada open_count| O[inboxes props]
  IDX -->|1 query agrupada item_title| IT[ai_turn_traces props]
  IDX -->|whitelist projection| MP[messages props]
```

### Decisions

| # | Decisión | Estado |
|---|---|---|
| D1 | `share(r)` resuelve **2 niveles** (`user.locale → APP_LOCALE`) y expone `supported_locales`. Las páginas con tenant sobreescriben `locale` con la **precedencia de 3 niveles** ya dentro de `WithTenantTx` (0 queries extra, 0 lectura de `tenants` fuera de RLS). Handlers obligados: `/dashboard`, `/inboxes`, `/conversations`, `/conversations/{uuid}`. | **Cerrada** |
| D2 | `models.User` gana `Locale *string` con tag `db:"locale"`. El guard `auth.Session[models.User]` emite `select *` (verificado en `db/read.go:223-224`), por lo que **no requiere cambio**; el test E2E actúa como pinna de regresión. | **Cerrada (verificada)** |
| D3 | `MessageProp.ChannelMetadata` **no se toca**; `system_event`/`system_params` son campos nuevos con whitelist explícita (`agent_name`, `reason`). | Cerrada |
| D4 | `TakeControl` emite **solo** `human_takeover`; `POST /assign` emite **solo** `agent_assigned`. Una acción = una nota = un código. | Cerrada |
| D5 | **Regla unificada de auditoría de pausa IA**: `ai_paused_at` y `ai_pause_reason` son condicionales en `TakeControl` y `Assign` (idéntico a `StoreMessage`). Escribir `&now` / `'human_takeover'` solo si vacíos/nulos. | Cerrada |
| D6 | `open_count` **siempre presente** (sin `omitempty`), `0` por defecto, contado sobre inboxes activos (`deleted_at IS NULL`) ya proyectados. | Cerrada |
| D7 | `item_title`: dedupe de `item_uuid` únicos + tope defensivo (500–1000) + 1 query agrupada `WHERE uuid IN (...)`; fallback `fmt.Sprintf("Snippet #%d", chunk.ChunkIndex+1)` (`"Snippet"` si `ChunkIndex < 0`). | Cerrada |
| D8 | Respuesta de `POST /locale`: `200 {"locale":"..."}` JSON/`303 SeeOther` + `inertia.ClearHistory` Inertia (patrón del repo). | Cerrada |
| D9 | `Heartbeat`: `effectiveAvailability` único (solo promueve `offline → online`, mantiene `online`/`away`) usado en `updates["availability"]` **y en ambas** llamadas `SetPresence` (rama principal **y** rama `!touched`). `POST /availability` sincroniza BD y caché para los 3 estados. | Cerrada |
| D10 | 0 cambios en `resources/js/**` de producción (incluido `resources/js/types/`); solo `*.test.ts(x)` con tipos locales de prueba / cast estrecho **sin `any`**. | Cerrada |
| D11 | 0 cambios en `ws/` (todos los builders/eventos ya existen). `Assign` reutiliza `control.go` tal cual. | Cerrada |
| D12 | `system_event` y `system_params` **se agregan** a `channel_metadata`; `control_event` y `ai_pause_reason` se **preservan**. | Cerrada (C3) |
| D13 | `APP_LOCALE` se registra con el patrón `config.RegisterLocale(app)` / `config.LocaleFrom(ctx)`, nunca `os.Getenv` directo. | Cerrada (M1) |

### Code patterns to follow

- **Layer discipline** (`CONVENTIONS.md §2`): handlers lean, lógica de dominio a `services/`, persistencia vía `model.*` / `db.Table(*db.Query)`.
- **Model Builder**: exclusivamente `model.Builder[T]` / `model.Query[T]()` y `*db.Query` en `WhereIn` / `WhereExists` (`Framework Truth go.laravel.com v0.4.0`).
- **`ws.Broadcaster`** tipado con `resolveBroadcaster()` / `services.AfterCommit(txCtx, func(afterCtx)…)`.
- **`date.Now(ctx)`** para todos los timestamps (`ai_paused_at`, `last_active_at`, `updated_at`).
- **Reutilizar `control.go`** (`buildControlTransitionPlan`, `publishControlTransition`, `controlResponse`, `resolvedUpdatedAt`, `loadControlContext`) — `Assign` es gemelo de `TakeControl`, no un patrón nuevo.
- **Errores explícitos** y sanitizados (`invalidateAndRedirect`, `web.Abort`, `web.Fail`).
- **Minimal, scoped diffs** (`CONVENTIONS.md §9`).

---

## 5. Code example

Esbozo ilustrativo (no normativo). Reutiliza **exactamente** las helpers existentes de `handlers/conversations/control.go`.

```go
// handlers/conversations/assign.go  (nuevo)
package conversations

import (
	"context"
	"net/http"

	"app/models"
	"app/services"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"
)

const agentAssignedSystemNoteBody = "Conversation assigned to a human agent."

type assignInput struct {
	AgentUUID string `json:"agent_uuid" validate:"required"`
}

// Assign es el gemelo de TakeControl: reasigna a un agente humano activo del
// mismo tenant, pausa IA (preservando ai_paused_at/ai_pause_reason previos),
// resetea unread_count, crea nota system_event="agent_assigned" y publica
// post-COMMIT reutilizando buildControlTransitionPlan/publishControlTransition.
func Assign(r *web.Request) *web.Response {
	if r.Method != http.MethodPost {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	var (
		updatedConv       models.Conversation
		assignedAgentUUID string
		forbidden         bool
	)

	if resp := withTenantConversation(r, func(
		txCtx context.Context,
		activeTenantID int64,
		activeTenant TenantProp,
		user *models.User,
		conv models.Conversation,
	) error {
		form, err := r.Validate[assignInput]()
		if err != nil {
			return err
		}
		targetAgent, allowed, agentErr := loadAssignableHumanAgent(txCtx, activeTenantID, form.AgentUUID)
		if agentErr != nil {
			return agentErr
		}
		if !allowed {
			forbidden = true
			return nil
		}

		inb, contact, previousAgent, ctxErr := loadControlContext(txCtx, activeTenantID, conv)
		if ctxErr != nil {
			return ctxErr
		}

		now := date.Now(txCtx).UTC()
		values := db.Values{
			"assigned_agent_id": targetAgent.ID,
			"ai_paused":         true,
			"unread_count":      0,
			"updated_at":        now,
		}
		// D5: regla unificada con StoreMessage/TakeControl — no pisar la causa raíz.
		if !conv.AIPaused || conv.AIPausedAt == nil {
			values["ai_paused_at"] = &now
		}
		if conv.AIPauseReason == nil || strings.TrimSpace(*conv.AIPauseReason) == "" {
			reason := humanTakeoverPauseReason
			values["ai_pause_reason"] = &reason
		}
		if err := model.Update(txCtx, &conv, values); err != nil {
			return err
		}
		updatedConv = conv
		assignedAgentUUID = targetAgent.UUID

		updatedAt := resolvedUpdatedAt(&conv, now)
		systemNote, noteErr := createControlSystemNote(
			txCtx,
			activeTenantID,
			conv.ID,
			agentAssignedSystemNoteBody,
			map[string]any{
				"system_event":  models.SystemEventAgentAssigned,
				"system_params": map[string]string{"agent_name": targetAgent.DisplayName},
			},
			now,
		)
		if noteErr != nil {
			return noteErr
		}

		// D4: 'control_event' NO se escribe aquí; 'agent_assigned' es el código único.
		plan := buildControlTransitionPlan(
			activeTenant.UUID,
			conv,
			inb,
			contact,
			previousAgent,
			targetAgent,
			systemNote,
			[]string{"ai_paused", "ai_paused_at", "ai_pause_reason", "assigned_agent_id", "unread_count"},
			updatedAt,
		)

		return services.AfterCommit(txCtx, func(afterCtx context.Context) error {
			return publishControlTransition(afterCtx, plan)
		})
	}); resp != nil {
		return resp
	}

	if forbidden {
		return web.JSON(map[string]any{
			"message": "An active human agent profile is required to assign a conversation.",
		}).WithStatus(http.StatusUnprocessableEntity)
	}

	return controlResponse(r, updatedConv, assignedAgentUUID)
}
```

**`loadAssignableHumanAgent` — helper de `assign.go` (especificado, no pendiente):**

```go
// loadAssignableHumanAgent resuelve un agente humano activo del tenant actual a
// partir del agent_uuid del payload. Devuelve allowed=false cuando el uuid es
// inválido, no existe, pertenece a otro tenant, es de tipo IA o está inactivo;
// el handler responde 422 sanitizado sin mutar estado.
func loadAssignableHumanAgent(ctx context.Context, tenantID int64, agentUUID string) (models.Agent, bool, error) {
	if !routing.UUID(agentUUID) {
		return models.Agent{}, false, nil
	}

	agent, err := model.Query[models.Agent]().
		WhereEq("tenant_id", tenantID).
		WhereEq("uuid", agentUUID).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return models.Agent{}, false, nil
		}
		return models.Agent{}, false, err
	}

	if !agent.IsActive || agent.Kind != models.AgentKindHuman {
		return models.Agent{}, false, nil
	}

	return agent, true, nil
}
```

Es el gemelo exacto de `loadActiveHumanAgent` (`messages.go:460`, que filtra por `user_id`) y de `loadOptionalAgent` (`control.go:287`, que filtra por `id`), cambiando solo la columna de búsqueda a `uuid`. `routing.UUID` es el guard estándar del repo (`attachment/show.go:45`, `conversations/index.go:241`, `messages.go:75`). Campos verificados en `models/agent.go:18-23`: `TenantID`, `UUID`, `Kind`, `DisplayName`, `IsActive`; `AgentKindHuman="human"` / `AgentKindAI="ai"` en `:10-11`. Para pasar a IA ya existe `POST /conversations/{uuid}/return-to-ai`, así que `kind='ai'` se rechaza aquí. El esbozo de `Assign` necesita el import `strings`.

**Regla condicional unificada aplicada a `TakeControl` (D5) — diff esperado en `control.go:75-78`:**

```go
		// antes: "ai_paused_at": &now, "ai_pause_reason": &pauseReason (incondicional)
		values := db.Values{
			"assigned_agent_id": humanAgent.ID,
			"ai_paused":         true,
			"unread_count":      0,
			"updated_at":        now,
		}
		if !conv.AIPaused || conv.AIPausedAt == nil {
			values["ai_paused_at"] = &now
		}
		if conv.AIPauseReason == nil || strings.TrimSpace(*conv.AIPauseReason) == "" {
			pauseReason := humanTakeoverPauseReason
			values["ai_pause_reason"] = &pauseReason
		}
```

**`Heartbeat` invariant (D9) — el sitio exacto:**

```go
		// Una sola variable efectiva; solo promueve offline -> online.
		effectiveAvailability := member.Availability
		if effectiveAvailability != availabilityOnline && effectiveAvailability != availabilityAway {
			effectiveAvailability = availabilityOnline
		}
		availabilityChanged := member.Availability != effectiveAvailability
		updates := db.Values{}
		if availabilityChanged {
			updates["availability"] = effectiveAvailability
		}
		if shouldUpdateLastActive {
			updates["last_active_at"] = &now
		}
		// ...
		return services.AfterCommit(txCtx, func(afterCtx context.Context) error {
			if availabilityChanged || shouldUpdateLastActive {
				cacheErr = (services.AgentCache{}).SetPresence(afterCtx, tenant.ID, member.UserID, services.AgentPresence{
					TenantID:     tenant.ID,
					UserID:       member.UserID,
					Availability: effectiveAvailability, // rama principal
					LastActiveAt: effectiveLastActive,
				})
			} else {
				touched, touchErr := (services.AgentCache{}).TouchPresence(afterCtx, tenant.ID, member.UserID)
				if touchErr != nil {
					cacheErr = touchErr
				} else if !touched {
					cacheErr = (services.AgentCache{}).SetPresence(afterCtx, tenant.ID, member.UserID, services.AgentPresence{
						TenantID:     tenant.ID,
						UserID:       member.UserID,
						Availability: effectiveAvailability, // RAMA !touched (cache miss) — C1
						LastActiveAt: effectiveLastActive,
					})
				}
			}
			// ...
		})
```

**Proyección de `system_event`/`system_params` (whitelist, D3) — `handlers/conversations/index.go`:**

```go
// systemParamsWhitelist acota las únicas claves que cruzan la frontera HTTP.
var systemParamsWhitelist = map[string]struct{}{
	"agent_name": {},
	"reason":     {},
}

const maxSystemParamRunes = 200

func projectSystemEvent(meta map[string]any) (*string, map[string]string) {
	raw, ok := meta["system_event"].(string)
	if !ok || raw == "" {
		return nil, nil
	}
	event := models.SanitizeSystemEventCode(raw) // valida contra el catálogo cerrado
	if event == "" {
		return nil, nil
	}
	params := map[string]string{}
	if rawParams, ok := meta["system_params"].(map[string]any); ok {
		for k, v := range rawParams {
			if _, allowed := systemParamsWhitelist[k]; !allowed {
				continue
			}
			s, ok := v.(string)
			if !ok {
				continue
			}
			if s := sanitizeTraceText(s, maxSystemParamRunes); s != "" {
				params[k] = s
			}
		}
	}
	if len(params) == 0 {
		params = nil
	}
	return &event, params
}
```

**`open_count` (D6) — 1 query agrupada, mapeada sobre la lista ya cargada:**

```go
func loadInboxOpenCounts(ctx context.Context, tenantID int64, inboxIDs []int64) (map[int64]int, error) {
	if len(inboxIDs) == 0 {
		return map[int64]int{}, nil
	}
	type row struct {
		InboxID int64 `db:"inbox_id"`
		Count   int   `db:"count"`
	}
	rows, err := db.Table("conversations").
		Select("inbox_id").
		SelectRaw("COUNT(*) AS count").
		WhereEq("tenant_id", tenantID).
		WhereEq("status", "open").
		WhereIn("inbox_id", inboxIDs).
		GroupBy("inbox_id").
		Get[row](ctx)
	if err != nil {
		return nil, err
	}
	counts := make(map[int64]int, len(rows))
	for _, r := range rows {
		counts[r.InboxID] = r.Count
	}
	return counts, nil
}
```

**`item_title` (D7) — 1 query agrupada + fallback determinístico:**

```go
type knowledgeItemTitleRow struct {
	UUID  string `db:"uuid"`
	Title string `db:"title"`
}

func resolveChunkTitles(ctx context.Context, tenantID int64, traces []AITurnTraceProp) (map[string]string, error) {
	seen := make(map[string]struct{}, 128)
	uuids := make([]string, 0, 128)
	for _, t := range traces {
		for _, c := range t.RetrievedChunks {
			if c.ItemUUID == "" || !routing.UUID(c.ItemUUID) { // knowledge_items.uuid es UUID: un valor no-UUID haría fallar el cast
				continue
			}
			if _, ok := seen[c.ItemUUID]; ok {
				continue
			}
			seen[c.ItemUUID] = struct{}{}
			uuids = append(uuids, c.ItemUUID)
			if len(uuids) >= maxChunkTitlesLookup { // tope defensivo (D7)
				break
			}
		}
	}
	if len(uuids) == 0 {
		return map[string]string{}, nil
	}
	rows, err := db.Table("knowledge_items").
		Select("uuid", "title").
		WhereEq("tenant_id", tenantID).
		WhereIn("uuid", uuids).
		Get[knowledgeItemTitleRow](ctx)
	if err != nil {
		return nil, err
	}
	titles := make(map[string]string, len(rows))
	for _, r := range rows {
		titles[r.UUID] = sanitizeTraceText(r.Title, 160)
	}
	return titles, nil
}

// fallback determinístico si el ítem ya no existe (ítem borrado / histórico)
func chunkTitleFallback(chunkIndex int) string {
	if chunkIndex < 0 {
		return "Snippet"
	}
	return fmt.Sprintf("Snippet #%d", chunkIndex+1)
}
```

---

## 6. Impact on existing specs

| Spec | Impact | Action |
|---|---|---|
| `.sdd/core/SPEC.md` | §3 lista "Core Subsystems Implemented (through migration `000190`)" → pasa a `000200`. §3 menciona `presence tracking (handlers/presence, ws/presence.go, jobs/check_agent_offline.go)` — se le suma la nueva disponibilidad explícita. §4 Sub-Spec Registry sin cambios. | Actualizar referencia de migración y mención de presence. Additive. |
| `.sdd/core/CONVENTIONS.md` | Sin cambios de norma. El plan respeta §4 (Broadcaster post-COMMIT, RecordingBroadcaster), §5 (`date.Now`), §8 (`any` prohibido, props Inertia), §9 (vitest/jsdom). | Sin acción obligatoria. |
| `.sdd/core/specs/DATABASE_RLS.md` | §1 dice "as implemented through migration `2024_01_01_000190_...`" → pasa a `000200`. §3 sigue siendo 19/19 tablas; **`000200` no crea tablas ni toca RLS**. | Actualizar la versión de referencia de migración. Confirmar 19/19 y 28 FKs compuestas (0 FKs nuevas). |
| `.sdd/core/specs/ENVIRONMENT.md` | §5 lista variables de `AUTOMATION_*`/`OUTBOUND_*`/`AI_RECONCILE_*`; añadir `APP_LOCALE=es` (default `'es'`, validación segura, fallback `'es'`). Mención del registro vía `config.RegisterLocale`. | Añadir `APP_LOCALE`. |
| `.sdd/core/specs/FRONTEND_UI.md` | Sin cambios de norma. Se cumple §1 (vitest/jsdom exclusivo, 0 Playwright), §3 (tokens semánticos no tocados). | Sin acción. |
| `.sdd/core/specs/INFRA_DOCKER.md` | Sin impacto. | Sin acción. |
| `.sdd/inputs/FOLLOW_UP.md` | Vacío (0 ítems). | Sin acción. |

---

## 7. Acceptance criteria

### 7.1. Migración `000200` y localización backend

- [ ] `make migrate` aplica `000200` limpiamente sobre `000190` **y** en BD nueva.
- [ ] Tras `000200`: **19/19 tablas tenant-scoped** mantienen `ENABLE + FORCE ROW LEVEL SECURITY`, **0 FKs simples indebidas** (siguen 28 compuestas), **0 `SECURITY DEFINER`**.
- [ ] `APP_LOCALE=es` documentado en `.env.example`; registrado con `config.RegisterLocale(app)` / `config.LocaleFrom(ctx)`; default `'es'`; valor vacío o no soportado → fallback `'es'`.
- [ ] `share()` expone `locale` y `supported_locales = ["es","en"]` en respuestas autenticadas **y** en SSR (`npm run build:ssr`).
- [ ] Precedencia respetada en **las 4 páginas con tenant** (`/dashboard`, `/inboxes`, `/conversations`, `/conversations/{uuid}`): `user.locale → activeTenant.default_locale → APP_LOCALE`. Login y Welcome heredan 2 niveles. **Debe existir un test que siembre `tenants.default_locale='en'` con `users.locale=NULL` y observe `locale='en'`** — es el guard contra el fallo silencioso de `loadActiveTenants` (que usa SQL crudo con columnas explícitas y no leería `default_locale` sin extender el SELECT + `tenantRow` + `TenantProp` en los 3 handlers).
- [ ] `POST /locale` persiste `'es'`/`'en'` en `users.locale` y rechaza valores inválidos con `422` (sin mutar BD).
- [ ] `POST /locale` responde `200 {"locale":"..."}` para JSON/XHR y `303 SeeOther` + `inertia.ClearHistory` para `X-Inertia`.

### 7.2. Códigos `system_event` en notas de sistema

- [ ] Las 8 notas internas del sistema (`inactivity_abandoned`, `reopen_human_to_bot`, `human_takeover`, `return_to_ai`, `agent_assigned`, `jev_handoff`, `media_policy_handoff`, `ai_fallback_handoff`) persisten `system_event` y `system_params` sanitizados en `messages.channel_metadata` **preservando `body` y `control_event`**.
- [ ] `GET /conversations/{uuid}` (`Show`) proyecta `system_event` y `system_params` de forma segura en `MessageProp` sin exponer `BIGINT`, secretos ni `channel_metadata` crudo (whitelist `agent_name`/`reason`, tope de runas).
- [ ] Test: nota histórica **sin** `system_event` no rompe la proyección (`system_event` nil/omitido → React cae a `body`).
- [ ] `TakeControl` emite **solo** `human_takeover` (y conserva su `control_event`); `POST /assign` emite **solo** `agent_assigned`.

### 7.3. Cierre de las 3 micro-brechas del Paso 0

- [ ] `ai_turn_traces[].retrieved_chunks[]` incluye `item_title` resuelto en **1 consulta agrupada** bajo RLS, con fallback determinístico `Snippet #<n>` / `Snippet` si el ítem fue eliminado; verificado contra aislamiento `KOIOSOFT` ↔ `DEMO Tenant`.
- [ ] `inboxes` en `GET /conversations` incluye `open_count` exacto por inbox bajo RLS (`0` cuando no hay abiertas), siempre presente en el JSON (sin `omitempty`).
- [ ] `POST /conversations/{uuid}/assign` reasigna a un agente `kind='human'` activo del mismo tenant, **preserva `ai_paused_at` y `ai_pause_reason` previos** (D5), resetea `unread_count = 0`, crea nota con `system_event="agent_assigned"`, emite post-COMMIT vía `ws.Broadcaster` + `event.Dispatch` (3 eventos en orden), y rechaza agente de otro tenant / inactivo / `kind='ai'` con `422`/`404`.
- [ ] Regla unificada D5 verificada: `TakeControl` ya **no** sobrescribe `ai_paused_at`/`ai_pause_reason` si existían; `StoreMessage` sin cambios; las 3 vías tienen la misma semántica.
- [ ] `POST /presence/availability` actualiza `online`/`away`/`offline`, emite `.availability.updated` **solo si cambió** vía `ws.Broadcaster` post-COMMIT, rechaza valores inválidos con `422`, y mantiene **BD (`tenant_users`) y `services.AgentCache` sincronizados** para los 3 estados.
- [ ] `POST /presence/heartbeat` **no** sobrescribe `away` a `online` ni en BD ni en `AgentCache` — con test dedicado que cubre **la rama `!touched` (cache miss de Redis)** con `member.Availability == "away"`.

### 7.4. Invariantes y UI (`run_ui: true`, cero Playwright)

- [ ] `git grep -n 'ws.Publish' -- '*.go' ':!ws/*' ':!*_test.go'` → **0 resultados**.
- [ ] `git diff --name-only -- resources/js/` confirma **0 cambios en archivos de producción** bajo `resources/js/**` (solo `*.test.ts(x)`).
- [ ] `run_ui: true` en el frontmatter de `.sdd/plans/FEATURE.md`; pruebas UI ejecutadas **únicamente** en `npx vitest run` (`jsdom`).
- [ ] Test vitest: `Conversations/Index.tsx` e `Inboxes/Index.tsx` renderizan limpiamente con los props aditivos (`locale`, `supported_locales`, `inboxes[].open_count`, `ai_turn_traces[].retrieved_chunks[].item_title`, `messages[].system_event`, `messages[].system_params`), sin errores de consola, **sin `any`**.
- [ ] Test E2E `POST /locale → siguiente request autenticado` confirma que `models.CurrentUser(r)` hidrata `Locale` (pinna de regresión de D2, ya verificado en `db/read.go:223-224`).

### 7.5. Suites completas

- [ ] `go build ./...`, `go vet ./...`, `make test` → `exit 0`, 0 FAIL, 0 SKIP.
- [ ] `env -i PATH="$PATH" HOME="$HOME" DATABASE_URL="$DB_TEST_URL" go test -count=1 ./...` → `exit 0`.
- [ ] `DATABASE_URL="$DB_TEST_URL" go test -race ./ws/... ./services/... ./jobs/... ./handlers/...` → `exit 0`.
- [ ] `npm run types:check`, `npm run check` (`0 errors`, `0 warnings`), `npm run build`, `npm run build:ssr`, `npx vitest run` → `exit 0`.
- [ ] Tests de `handlers/conversations/control_test.go` actualizados para D5 (`:141`, `:172-177`, fixture `:304`) y verdes.

### 7.6. Handoff Local al Cierre

- [ ] `APP_LOCALE=es` añadido a `.env.example` y migración `000200` aplicada en `krm_desk` vía `make migrate`.
- [ ] Resumen exacto de contratos listos para `PR-7`: shared PageProps (`locale`, `supported_locales`, `membership.availability`), endpoints (`POST /locale`, `POST /presence/availability`, `POST /conversations/{uuid}/assign`), props aditivos (`inboxes[].open_count`, `ai_turn_traces[].retrieved_chunks[].item_title`, `messages[].system_event`, `messages[].system_params`).

---

## 8. Implementation notes

Propuesta de slicing (no checklist fija):

1. **Bloque 0 — D2 ya verificado, sin bloqueo.** `auth.Session[models.User]` no fija `Select` y `db/read.go:223-224` emite `select *`: el `Locale` nuevo se hidrata sin tocar el guard. Solo queda añadir el tag `db:"locale"` en TASK001 y el test E2E `POST /locale → siguiente request` como pinna de regresión.
2. **Bloque 1 — Migración `000200` + `models/locale.go` + `config/locale.go` (`RegisterLocale`/`LocaleFrom`) + `APP_LOCALE` en `.env.example` y `bootstrap/app.go`.** Independiente de lo demás. Registro en `database/migrations/migrations.go`.
3. **Bloque 2 — `POST /locale` + shared `PageProps` (2 niveles) + override 3 niveles en los 4 handlers con tenant.** Depende de Bloque 0 y 1. Handlers obligatorios: `/dashboard`, `/inboxes`, `/conversations`, `/conversations/{uuid}`. Login/Welcome heredan.
4. **Bloque 3 — `system_event` en notas internas.** Independiente de locales. Orden: (a) `models` catálogo cerrado + whitelist, (b) threading por `createControlSystemNote` y sus 3 hermanas **agregando** `system_event`/`system_params` sin tocar `control_event`, (c) proyección `MessageProp` + whitelist, (d) todos los tests de notas existentes deben seguir verdes (`body` + `control_event` intactos).
5. **Bloque 4 — Micro-brechas**: (a) `item_title` + su query agrupada, (b) `open_count` + su query agrupada. Independientes entre sí; ambos tocan `handlers/conversations/index.go`.
6. **Bloque 5 — `POST /conversations/{uuid}/assign`** (gemelo de `TakeControl`; reutiliza `withTenantConversation`, `loadControlContext`, `createControlSystemNote`, `buildControlTransitionPlan`, `publishControlTransition`, `controlResponse`, `resolvedUpdatedAt`). Depende de Bloque 3. Nuevo helper `loadAssignableHumanAgent`. Aplicar D5.
7. **Bloque 6 — `POST /presence/availability` + invariante de `Heartbeat` (D9).** Toca `handlers/presence/presence.go` (y `services/AgentCache` si hace falta) — **única área delicada** por la consistencia BD↔Redis. Incluye la rama `!touched`.
8. **Bloque 7 — Validación UI aditiva** en `vitest`/`jsdom` + suite completa de gates.

**Notas de implementación críticas:**

- **`Heartbeat` invariant (D9) — los 3 sitios exactos:** `handlers/presence/presence.go` — (a) `availabilityChanged := member.Availability != availabilityOnline` → reescribir con `effectiveAvailability`; (b) `SetPresence(..., Availability: availabilityOnline)` en la rama principal; (c) `SetPresence(..., Availability: availabilityOnline)` en la rama `else if !touched` (cache miss de Redis). `effectiveAvailability` = `member.Availability` excepto si `offline` → `online`. Test obligatorio: `away` + cache miss.
- **`loadActiveHumanAgent` (`handlers/conversations/messages.go:460`) es la plantilla para `Assign`** pero filtra por `user_id`; `assign` requiere `loadAssignableHumanAgent` por `agent_uuid` (parse UUID + query `agents` bajo RLS exigiendo `kind='human' AND is_active=true`), y **rechaza** `kind='ai'` con `422`.
- **`loadActiveTenants` usa SQL crudo con lista EXPLÍCITA de columnas — hay que extenderlo en los 3 handlers (hallazgo de verificación):** `db.Select[tenantRow](ctx, "SELECT t.id, t.uuid, t.name, t.slug, t.brand_primary, t.brand_accent, t.logo_url FROM tenants t ...")` existe **duplicado** en `handlers/conversations/index.go:385`, `handlers/dashboard/dashboard.go:99` y `handlers/inboxes/index.go:166`, cada uno con su propio `tenantRow` (`index.go:134`, `dashboard.go:42`, `inboxes/index.go:66`) y su propio `TenantProp` (**ninguno tiene `DefaultLocale` hoy**). Para el override de 3 niveles, cada uno de los 3 debe: (a) añadir `t.default_locale` al SELECT, (b) añadir `DefaultLocale string \`db:"default_locale"\`` al `tenantRow`, (c) añadir `DefaultLocale string \`json:"default_locale"\`` al `TenantProp`, (d) mapear en la construcción del `prop`. Sin (a)-(d) el override compila pero siempre cae al siguiente nivel (0 queries extra, sí, pero sin leer el tenant).
- **`item_uuid` puede no ser UUID — guard obligatorio antes del `WhereIn`:** `ai_turn_logs.retrieved_chunks` guarda `item_uuid` como string JSON y `sanitizeChunkUUID` (`ai_turn_traces.go:169`) **devuelve el texto tal cual** cuando falla `routing.UUID`. `knowledge_items.uuid` es columna `UUID` (`migrations:000170`), así que un valor no-UUID en un `WhereIn` provocaría un error de cast de PostgreSQL y rompería la carga de trazas. Filtrar con `routing.UUID(c.ItemUUID)` (mismo patrón que `handlers/attachment/show.go:45`, `conversations/index.go:241`, `messages.go:75`) antes de añadirlo a la lista.
- **`Select` recibe `...string`, no `Expr`:** el ejemplo de `open_count` debe usar `Select("inbox_id").SelectRaw("COUNT(*) AS count")`; `db.Raw(...)` devuelve `db.Expr` (`db/query.go:175`) y **no compila** dentro de `Select(...string)` (`db/query.go:230`). `SelectRaw` está en `db/query.go:251`; `GroupBy` en `db/query.go:1129`; `WhereIn` en `db/query.go:657`; `db.Select`/`db.SelectOne` en `db/context.go:163,182`.
- **`createControlSystemNote` ya acepta `metadata map[string]any`** — threading de `system_event`/`system_params` **no requiere firma nueva**. Mínimo diff.
- **`control_event` se preserva (C3).** `control.go:91` y `:211` ya persisten `control_event`; `Assign` **no** lo escribe (`agent_assigned` es el código único de esa acción).
- **`updatedFields` de `Assign`:** `[]string{"ai_paused", "ai_paused_at", "ai_pause_reason", "assigned_agent_id", "unread_count"}` — idéntico a `TakeControl` (`control.go:110`).
- **`ai_turn_traces`:** `retrieved_chunks` se persiste como `db.JSON[[]AITurnTraceChunkProp]`; **no** enriquecer la persistencia — enriquecer **solo la proyección** (relectura agrupada).
- **`open_count`:** mapear sobre los `inbox_id` **ya cargados** (`loadInboxes` trae solo activos `deleted_at IS NULL`). `WhereIn` sobre esos IDs basta.
- **Cero cambios en `ws/`:** los 4 builders ya existen.
- **`models/locale.go` normalization:** `NormalizeLocale("")` → `("", false)`; el fallback `'es'` cae en `ResolveLocale`, no en el validador de `POST /locale`.
- **Merge Inertia — VERIFICADO:** `inertia/resolve.go:136-137` (`maps.Clone(shared)` + `maps.Copy(all, props)`) sobrescribe la clave compartida con la de página; `inertia/inertia.go:52-55` y `docs/inertia.md:426,484` lo documentan ("A page's own prop replaces a shared prop of the same name"). El `locale` de página (3 niveles) sobreescribe el de `share()` (2 niveles) sin merge especial.
