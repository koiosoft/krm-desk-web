---
description: Feature plan — Micro-ciclo PRE-2B-2B: cierre de las 3 micro-brechas del Paso 0 (/conversations) y base backend de localización (i18n) SSR-safe: migración 000200 (locale preferences), códigos system_event en notas internas del sistema, item_title en ai_turn_traces, open_count en inboxes, POST /conversations/{uuid}/assign y POST /presence/availability. run_ui: true (cero Playwright).
category: SDD
---

# Feature Plan

## 0. Summary

Habilitar la base backend que Sprint 2B-2B (`PR-7`) consume sin tocar Go: preferencia de idioma SSR-safe (`es` LATAM por defecto, `en` opcional) resuelta por el servidor en shared `PageProps`, metadatos estructurados independientes del idioma (`system_event` + `system_params`) en las notas internas del sistema, y el cierre de las 3 micro-brechas detectadas en el Paso 0 del diseño congelado de `/conversations` (`item_title` en `ai_turn_traces`, `open_count` en `inboxes`, asignación manual + cambio explícito de disponibilidad).

Ejecuta como inventario **con `run_ui: true`**.

Beneficia a: agentes humanos del tenant (timeline de `/conversations` traducible, reasignación manual, disponibilidad explícita), y al equipo (cierre de contrato antes del refactor de React).

---

## 1. Scope

### In scope

1. **Migración `000200`** (`tenants.default_locale`, `users.locale`) + variable `APP_LOCALE=es` + resolución determinística `locale`/`supported_locales` en `PageProps` + endpoint autenticado `POST /locale`.
2. **Códigos `system_event`** en `messages.channel_metadata` (`system_event` + `system_params` sanitizados) para las 8 notas internas del sistema, preservando `body` intacto; proyección aditiva y segura en `MessageProp`.
3. **`item_title`** en `ai_turn_traces[].retrieved_chunks` (1 consulta agrupada bajo RLS + fallback determinístico).
4. **`open_count`** en `inboxes` de `GET /conversations` (1 consulta agrupada bajo RLS).
5. **`POST /conversations/{uuid}/assign`** (reasignación manual a agente humano activo del mismo tenant).
6. **`POST /presence/availability`** (cambio explícito `online`/`away`/`offline`) + **invariante de `POST /presence/heartbeat`** que no sobrescribe `away`.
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
| Whitenlist de `MessageProp.ChannelMetadata` | **Decisión cerrada**: no tocar el contrato existente para no romper `messages_test.go`, `whatsapp_messaging_test.go` ni `assertNoSensitiveMessageOrAttachmentKeys`. |

### Assumptions and dependencies

- **Baseline verificado (recon del 30 Dic 2026):**
  - Última migración: `database/migrations/2024_01_01_000190_add_conversation_unread_count_and_automation_indexes.go` → `000200` es el siguiente slot libre.
  - 19/19 tablas tenant-scoped con `ENABLE + FORCE ROW LEVEL SECURITY`, 0 FKs simples indebidas, 0 funciones `SECURITY DEFINER`.
  - `tenant_users.availability` **ya** tiene `CHECK availability IN ('online','away','offline')` (migración `2024_01_01_000020`); **no** requiere cambio de esquema.
  - El puerto `ws.Broadcaster` ya expone `PublishConversationAssigned`, `PublishConversationUpdated`, `PublishInternalNote`, `PublishAvailabilityUpdated` → **0 cambios en `ws/`**.
  - `handlers/presence/presence.go::Heartbeat` hoy hace `availabilityChanged := member.Availability != availabilityOnline` y escribe `availability = 'online'` **tanto en BD como en `services.AgentCache{}.SetPresence(..., Availability: availabilityOnline)`** → es exactamente la línea que pisaría `away`.
  - El patrón Inertia del repo es `r.Header.Get("X-Inertia") != "" && !r.ExpectsJSON()` → `303 SeeOther` + `inertia.ClearHistory` (visto en `handlers/conversations/control.go:241`, `messages.go:379`, `read_test.go:211`).
- **Riesgo abierto #2 (verificación obligatoria en implementación):** `models/user.go` hoy **no** tiene `Locale`; queda por confirmar si `auth.Session[models.User]` hace `SELECT *` o columnas explícitas. El plan incluye test E2E que lo pinna (ver §7.4 y §8).
- **Dependencias externas:** ninguna. Tests 100% offline; prohibido `FlushDB` en Redis DB 0.
- **`FOLLOW_UP.md`:** confirmado vacío (0 ítems abiertos). Nada que incorporar.

---

## 2. Data model

| Entity | Fields | Relationships | Migration |
|---|---|---|---|
| `tenants` | **`default_locale TEXT NOT NULL DEFAULT 'es' CHECK (default_locale IN ('es','en'))`** (nuevo, `db:"default_locale"`) | — (tabla root, 1 política `SELECT` existente, sin cambio) | `ALTER TABLE tenants ADD COLUMN` en `000200` |
| `users` | **`locale TEXT NULL CHECK (locale IS NULL OR locale IN ('es','en'))`** (nuevo, `Locale *string`) | — (no tenant-scoped; sin RLS) | `ALTER TABLE users ADD COLUMN` en `000200` |
| `messages` | **sin cambios de esquema.** `channel_metadata` (JSONB) aloja `{"system_event": "<code>", "system_params": { ... }}` en notas `direction='internal_note' AND sender_type='system'` | `(tenant_id, conversation_id) -> conversations` (compuesta, existente) | **none** |
| `tenant_users` | **sin cambios de esquema.** Reutiliza `availability` + `last_active_at` existentes | `(tenant_id, user_id)` compuesta, existente | **none** |
| `ai_turn_logs` | **sin cambios.** `retrieved_chunks` JSONB se enriquece en proyección (no en persistencia) | — | **none** |
| `inboxes` | **sin cambios.** `open_count` es agregado de proyección desde `conversations` | — | **none** |
| `knowledge_items` | **sin cambios.** Solo lectura agrupada para `item_title` | — | **none** |

**Módulo nuevo de locales (`models/`):**

```
LocaleES = "es"; LocaleEN = "en"
SupportedLocales() []string        // ["es", "en"]
IsSupportedLocale(string) bool
NormalizeLocale(string) (string, bool)   // trim + lower; "" -> ("es", true)? NO: ver §3.3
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
| `POST` | `/conversations/{uuid}/assign` | `auth.Authenticate` + `middleware.TenantContextTx` — `.Where("uuid", routing.UUID)` | `{"agent_uuid": "<uuid>"}` | `200`/`303` según patrón Inertia existente; eventos post-COMMIT | `404` si la conversación no existe o es de otro tenant; `422` si `agent_uuid` inválido, no existe, es de otro tenant, `kind='ai'` o `is_active=false` |
| `POST` | `/presence/availability` | `auth.Authenticate` + `middleware.TenantContextTx` | `{"availability": "online"\|"away"\|"offline"}` | `200 {"availability":"...","last_active_at":...}` | `422` sanitizado si valor fuera del set canónico (los 3 valores ya los enforza el `CHECK` de `tenant_users`) |

Registradas en `routes/web.go`, en el grupo `route.Middleware(auth.Authenticate{}, middleware.TenantContextTx{})` existente (para `/assign` y `/presence/availability`) y en el grupo `auth.Authenticate` (para `/locale`), nombres `locale.update`, `conversations.assign`, `presence.availability`.

### 3.2. Events / signatures (post-COMMIT, vía `ws.Broadcaster`)

| Acción | Eventos emitidos (orden) | Builder existente |
|---|---|---|
| `POST /conversations/{uuid}/assign` | `.conversation.assigned` → `.conversation.updated` → `.internal_note.created` | `ws.PublishConversationAssigned` / `PublishConversationUpdated` / `PublishInternalNote` (todos ya existen) |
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
func ResolveLocale(userLocale *string, tenantDefault *string, appDefault string) string

// handlers/conversations/assign.go  (nuevo, o actions.go si el equipo prefiere)
func Assign(r *web.Request) *web.Response

// handlers/presence/availability.go (nuevo) o presence.go
func Availability(r *web.Request) *web.Response

// handlers/locale/update.go (o handlers/auth/locale.go)
func Update(r *web.Request) *web.Response
```

**Proyecciones aditivas (sin cambiar campos existentes):**

```go
// handlers/conversations/index.go — MessageProp (solo 2 campos nuevos, ambos omitempty)
SystemEvent  *string           `json:"system_event,omitempty"`
SystemParams map[string]string `json:"system_params,omitempty"`

// handlers/conversations/index.go — ConversationInboxProp
OpenCount int `json:"open_count"`   // SIN omitempty (decisión cerrada #6)

// handlers/conversations/ai_turn_traces.go — AITurnTraceChunkProp
ItemTitle string `json:"item_title"`
```

**Shared `PageProps` aditivos (`bootstrap/app.go share(r)`):**

```
locale: string                 // 2 niveles: user.locale → APP_LOCALE
supported_locales: ["es","en"]
```

**Props por-página (handlers con `activeTenant`, dentro de `WithTenantTx`):**

```
locale: string                 // 3 niveles: user.locale → activeTenant.DefaultLocale → APP_LOCALE
                               // (clave `locale` de página → sobrescribe la de share() por merge standard de Inertia)
```

**Catálogo `system_event` (cerrado, ASCII):** `inactivity_abandoned`, `reopen_human_to_bot`, `human_takeover`, `return_to_ai`, `agent_assigned`, `jev_handoff`, `media_policy_handoff`, `ai_fallback_handoff`.

**`system_params` — whitelist explícita (decisión cerrada #3):** solo `agent_name` y `reason`. Cada valor: trim + tope de runas (mismo `maxAITurnTraceReasonRunes`-like, ≤ 160–200 runas) + reutilizar `SanitizeAITurnLogError`-esque sanitizado para `reason`. **Nunca** `BIGINT`, `agent_id`, `user_id`, `ai_profile_id`, `encrypted_*`, `webhook_secret`, rutas de disco ni PII.

### 3.3. Errors

| Caso | Código | Mensaje |
|---|---|---|
| `POST /locale` con locale vacío o no soportado | `422` | sanitizado (no leak, no muta BD) |
| `POST /locale` método ≠ POST | `405` | `web.Abort(http.StatusMethodNotAllowed)` |
| `POST /assign` conversación inexistente / de otro tenant | `404` | sanitizado |
| `POST /assign` `agent_uuid` inválido / no existe / `kind='ai'` / `is_active=false` | `422` | sanitizado |
| `POST /availability` valor fuera de `{online,away,offline}` | `422` | sanitizado |
| `POST /availability` sin tenant activo / membership | reutiliza `withTenantMember` existente (`401`/redirect) | — |

> `NormalizeLocale("")` → `("", false)` (no acepta vacío como "es"). El fallback `APP_LOCALE` vive en la resolución, no en el validador.

---

## 4. Solution architecture

```mermaid
flowchart LR
  U[Agente humano] -->|POST /locale| L[handlers/locale.Update]
  U -->|POST /conversations/uuid/assign| A[handlers/conversations.Assign]
  U -->|POST /presence/availability| P[handlers/presence.Availability]
  U -->|POST /presence/heartbeat| H[handlers/presence.Heartbeat]

  L --> M1[(models.User.locale)]
  L -.->|traducción 2 niveles| S[bootstrap.app.share]
  A -->|WithTenantTx| T1[(conversations)]
  A -->|nota sistema| T2[(messages.channel_metadata)]
  A -->|post-COMMIT| B[ws.Broadcaster]
  P -->|WithTenantTx| T3[(tenant_users.availability)]
  P -->|sync| C[(services.AgentCache Redis)]
  P -->|post-COMMIT si cambió| B
  H -->|invariante: nunca away→online| T3
  H --> C

  S -->|PageProps| UI[Inertia · React SSR]
  H2[handlers con activeTenant] -->|PageProps.locale 3 niveles| UI

  IDX[handlers/conversations.Index] -->|1 query agrupada open_count| O[inboxes props]
  IDX -->|1 query agrupada item_title| IT[ai_turn_traces props]
  IDX -->|whitelist projection| MP[messages props]
```

### Decisions

| # | Decisión | Estado |
|---|---|---|
| D1 | `share(r)` resuelve **2 niveles** (`user.locale → APP_LOCALE`) y expone `supported_locales`. Las páginas con tenant sobreescriben `locale` con la **precedencia de 3 niveles** ya dentro de `WithTenantTx` (0 queries extra, 0 lectura de `tenants` fuera de RLS). | **Cerrada** |
| D2 | `models.User` gana `Locale *string`; verificación explícita en implementación de si el guard hidrata la columna (test E2E `POST /locale → siguiente request`). | **Riesgo abierto, con test pinna** |
| D3 | `MessageProp.ChannelMetadata` **no se toca**; `system_event`/`system_params` son campos nuevos con whitelist explícita. | Cerrada |
| D4 | `TakeControl` emite **solo** `human_takeover`; `POST /assign` emite **solo** `agent_assigned`. Una acción = una nota = un código. | Cerrada |
| D5 | `POST /assign` **preserva** `ai_pause_reason` previo si existe; solo escribe `human_takeover` si estaba nulo/vacío. | Cerrada |
| D6 | `open_count` **siempre presente** (sin `omitempty`), `0` por defecto, contado sobre inboxes activos (`deleted_at IS NULL`) ya proyectados. | Cerrada |
| D7 | `item_title`: dedupe de `item_uuid` únicos + tope defensivo (500–1000) + 1 query agrupada `WHERE uuid IN (...)`; fallback `fmt.Sprintf("Snippet #%d", chunk.ChunkIndex+1)` (`"Snippet"` si `ChunkIndex < 0`). | Cerrada |
| D8 | Respuesta de `POST /locale`: `200 {"locale":"..."}` JSON/`303 SeeOther` + `inertia.ClearHistory` Inertia (patrón del repo). | Cerrada |
| D9 | `Heartbeat` **conserva `away`** en BD **y** en `services.AgentCache.SetPresence` (solo promueve `offline → online`, mantiene `online`/`away`); `POST /availability` sincroniza BD **y** caché para los 3 estados. | Cerrada |
| D10 | 0 cambios en `resources/js/**` de producción (incluido `resources/js/types/`); solo `*.test.ts(x)` con tipos locales de prueba / cast estrecho **sin `any`**. | Cerrada |
| D11 | 0 cambios en `ws/` (todos los builders de evento ya existen). | Cerrada (recon) |

### Code patterns to follow

- **Layer discipline** (`CONVENTIONS.md §2`): handlers lean, lógica de dominio a `services/`, persistencia vía `model.*` / `db.Table(*db.Query)`.
- **Model Builder**: exclusivamente `model.Builder[T]` / `model.Query[T]()` y `*db.Query` en `WhereIn` / `WhereExists` (`Framework Truth go.laravel.com v0.4.0`).
- **`ws.Broadcaster`** ya tipado con `resolveBroadcaster()` / `services.AfterCommit(txCtx, func(afterCtx)…)` (patrón idéntico al de `control.go`, `index.go`, `presence.go`).
- **`date.Now(ctx)`** para todos los timestamps (`ai_paused_at`, `last_active_at`, `updated_at`, `updated_at` en `POST /locale`).
- **Nullable columns**: `ON DELETE SET NULL (<col>)` no aplica (no FKs nuevas).
- **Errores explícitos**, sanitizados (`invalidateAndRedirect`, `web.Abort`, `web.Fail`)
- **Minimal, scoped diffs** (`CONVENTIONS.md §9`): replicar el estilo de `handlers/conversations/control.go` (que ya hace exactamente la transición pause + nota + 3 eventos post-COMMIT) en lugar de inventar un patrón nuevo; `Assign` debe ser un gemelo de `TakeControl` que tome `agent_uuid` del payload y valide `targetAgent`.

---

## 5. Code example

Esbozo ilustrativo (no normativo) del patrón que debe seguir el implementador. Reutiliza las helpers ya existentes en `handlers/conversations` (`withTenantConversation`, `loadActiveHumanAgent`, `createControlSystemNote`, `ws.NewInternalNote`…).

```go
// handlers/conversations/assign.go  (nuevo)
package conversations

import (
	"context"
	"net/http"

	"app/conversation"
	"app/models"
	"app/services"
	"app/ws"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"
)

// Assign es el gemelo de TakeControl: reasigna a un agente humano activo del
// mismo tenant, pausa IA (preservando ai_pause_reason previo), resetea
// unread_count, crea nota system_event="agent_assigned" y publica post-COMMIT.
func Assign(r *web.Request) *web.Response {
	if r.Method != http.MethodPost {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	var (
		payload struct{ AgentUUID string `json:"agent_uuid" validate:"required"` }
		updatedConv models.Conversation
		targetAgent models.Agent
		agentUUIDStr string
		forbidden    bool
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
		agent, allowed, agentErr := loadAssignableHumanAgent(txCtx, activeTenantID, form.AgentUUID)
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
			"assigned_agent_id": agent.ID,
			"ai_paused":         true,
			"ai_paused_at":      &now, // preserva el previo si ya estaba pausada
			"unread_count":      0,
			"updated_at":        now,
		}
		// D5: no pisar la razón original de la pausa (jev_handoff, media_policy_handoff, ...)
		if conv.AIPauseReason == nil || *conv.AIPauseReason == "" {
			reason := humanTakeoverPauseReason
			values["ai_pause_reason"] = &reason
		}
		if err := model.Update(txCtx, &conv, values); err != nil {
			return err
		}
		updatedConv = conv

		systemNote, noteErr := createControlSystemNote(
			txCtx, activeTenantID, conv.ID,
			agentAssignedSystemNoteBody, // body conservado para retrocompatibilidad
			map[string]any{
				"system_event":  models.SystemEventAgentAssigned,
				"system_params": map[string]string{"agent_name": agent.DisplayName},
			},
			now,
		)
		if noteErr != nil {
			return noteErr
		}
		targetAgent = agent
		agentUUIDStr = activeTenant.UUID

		// Plan de transición idéntico al de control.go: 3 eventos post-COMMIT
		return services.AfterCommit(txCtx, func(afterCtx context.Context) error {
			_ = activeTenant
			return publishAssignTransition(
				afterCtx, agentUUIDStr, conv, inb, contact, previousAgent, agent,
				systemNote, updatedConv, now,
			)
		})
	}); resp != nil {
		return resp
	}
	if forbidden {
		return web.Abort(http.StatusUnprocessableEntity)
	}

	return respondInertiaOrJSON(r, map[string]any{"conversation_uuid": updatedConv.UUID})
}
```

**Helper de proyección de `system_event`/`system_params` (whitelist, D3) — en `handlers/conversations/index.go`:**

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
		Select("inbox_id", db.Raw("COUNT(*) AS count")).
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
			if c.ItemUUID == "" {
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
| `.sdd/core/SPEC.md` | §3 lista "Core Subsystems Implemented (through migration `000190`)" → pasa a `000200`. §3 menciona `presence tracking (handlers/presence, ws/presence.go, jobs/check_agent_offline.go)` — se le suma la nueva disponibilidad explícita. §4 Sub-Spec Registry sin cambios. | Actualizar referencia de migración y mención de presence. Additive, no normativo-nuevo. |
| `.sdd/core/CONVENTIONS.md` | Sin cambios de norma. El plan respeta §4 (Broadcaster post-COMMIT, RecordingBroadcaster), §5 (`date.Now`), §8 (`any` prohibido, props Inertia), §9 (vitest/jsdom). Posible línea nueva en §8: "Server-derived data SHOULD flow through Inertia props" ya cubre `locale`/`system_event`/`open_count`. | Sin acción obligatoria. Opcional: añadir nota de que las proyecciones aditivas usan whitelist + sanitización. |
| `.sdd/core/specs/DATABASE_RLS.md` | §1 dice "as implemented through migration `2024_01_01_000190_...`" → pasa a `000200`. §3 sigue siendo 19/19 tablas; **`000200` no crea tablas ni toca RLS**. §7 sin cambios. | Actualizar la versión de referencia de migración. Confirmar que 19/19 y 28 FKs compuestas se mantienen (0 FKs nuevas). |
| `.sdd/core/specs/ENVIRONMENT.md` | §5 lista variables de `AUTOMATION_*`/`OUTBOUND_*`/`AI_RECONCILE_*`; añadir `APP_LOCALE=es` (default `'es'`, validación segura, fallback `'es'`). | Añadir `APP_LOCALE` a §5 (o sección §1/§3 de variables de app). |
| `.sdd/core/specs/FRONTEND_UI.md` | Sin cambios de norma. Se cumple §1 (vitest/jsdom exclusivo, 0 Playwright), §3 (tokens semánticos no tocados). | Sin acción. |
| `.sdd/core/specs/INFRA_DOCKER.md` | Sin impacto (sin nuevas variables de infra, sin cambios de imagen). | Sin acción. |
| `.sdd/inputs/FOLLOW_UP.md` | Vacío (0 ítems). | Sin acción. |

---

## 7. Acceptance criteria

### 7.1. Migración `000200` y localización backend

- [ ] `make migrate` aplica `000200` limpiamente sobre `000190` **y** en BD nueva.
- [ ] Tras `000200`: **19/19 tablas tenant-scoped** mantienen `ENABLE + FORCE ROW LEVEL SECURITY`, **0 FKs simples indebidas** (siguen 28 compuestas), **0 `SECURITY DEFINER`**.
- [ ] `APP_LOCALE=es` documentado en `.env.example`; default `'es'`; valor vacío o no soportado → fallback `'es'`.
- [ ] `share()` expone `locale` y `supported_locales = ["es","en"]` en respuestas autenticadas **y** en SSR (`npm run build:ssr`).
- [ ] Precedencia respetada en vistas con tenant: `user.locale → activeTenant.default_locale → APP_LOCALE`.
- [ ] `POST /locale` persiste `'es'`/`'en'` en `users.locale` y rechaza valores inválidos con `422` (sin mutar BD).
- [ ] `POST /locale` responde `200 {"locale":"..."}` para JSON/XHR y `303 SeeOther` + `inertia.ClearHistory` para `X-Inertia`.

### 7.2. Códigos `system_event` en notas de sistema

- [ ] Las 8 notas internas del sistema (`inactivity_abandoned`, `reopen_human_to_bot`, `human_takeover`, `return_to_ai`, `agent_assigned`, `jev_handoff`, `media_policy_handoff`, `ai_fallback_handoff`) persisten `system_event` y `system_params` sanitizados en `messages.channel_metadata` **preservando `body`**.
- [ ] `GET /conversations/{uuid}` (`Show`) proyecta `system_event` y `system_params` de forma segura en `MessageProp` sin exponer `BIGINT`, secretos ni `channel_metadata` crudo (whitelist `agent_name`/`reason`, tope de runas).
- [ ] Test: nota histórica **sin** `system_event` no rompe la proyección (`system_event` nil/omitido → React cae a `body`).
- [ ] `TakeControl` emite **solo** `human_takeover`; `POST /assign` emite **solo** `agent_assigned` (una acción = una nota = un código).

### 7.3. Cierre de las 3 micro-brechas del Paso 0

- [ ] `ai_turn_traces[].retrieved_chunks[]` incluye `item_title` resuelto en **1 consulta agrupada** bajo RLS, con fallback determinístico `Snippet #<n>` / `Snippet` si el ítem fue eliminado; verificado contra aislamiento `KOIOSOFT` ↔ `DEMO Tenant`.
- [ ] `inboxes` en `GET /conversations` incluye `open_count` exacto por inbox bajo RLS (`0` cuando no hay abiertas), siempre presente en el JSON (sin `omitempty`).
- [ ] `POST /conversations/{uuid}/assign` reasigna a un agente `kind='human'` activo del mismo tenant, **pausa IA preservando `ai_pause_reason` previo**, resetea `unread_count = 0`, crea nota con `system_event="agent_assigned"`, emite post-COMMIT vía `ws.Broadcaster`, y rechaza agente de otro tenant / inactivo / `kind='ai'` con `422`/`404`.
- [ ] `POST /presence/availability` actualiza `online`/`away`/`offline`, emite `.availability.updated` **solo si cambió** vía `ws.Broadcaster` post-COMMIT, rechaza valores inválidos con `422`, y mantiene **BD (`tenant_users`) y `services.AgentCache` sincronizados** para los 3 estados.
- [ ] `POST /presence/heartbeat` **no** sobrescribe `away` a `online` ni en BD ni en `AgentCache` (solo promueve `offline → online`, mantiene `online`/`away`); cubierto con test dedicado.

### 7.4. Invariantes y UI (`run_ui: true`, cero Playwright)

- [ ] `git grep -n 'ws.Publish' -- '*.go' ':!ws/*' ':!*_test.go'` → **0 resultados**.
- [ ] `git diff --name-only -- resources/js/` confirma **0 cambios en archivos de producción** bajo `resources/js/**` (solo `*.test.ts(x)`).
- [ ] `run_ui: true` en `.sdd/plans/FEATURE.md`; pruebas UI ejecutadas **únicamente** en `npx vitest run` (`jsdom`).
- [ ] Test vitest: `Conversations/Index.tsx` e `Inboxes/Index.tsx` renderizan limpiamente con los props aditivos (`locale`, `supported_locales`, `inboxes[].open_count`, `ai_turn_traces[].retrieved_chunks[].item_title`, `messages[].system_event`, `messages[].system_params`), sin errores de consola, **sin `any`**.
- [ ] Test E2E `POST /locale → siguiente request autenticado` confirma que `models.CurrentUser(r)` hidrata `Locale` (riesgo abierto #2).

### 7.5. Suites completas

- [ ] `go build ./...`, `go vet ./...`, `make test` → `exit 0`, 0 FAIL, 0 SKIP.
- [ ] `env -i PATH="$PATH" HOME="$HOME" DATABASE_URL="$DB_TEST_URL" go test -count=1 ./...` → `exit 0`.
- [ ] `DATABASE_URL="$DB_TEST_URL" go test -race ./ws/... ./services/... ./jobs/... ./handlers/...` → `exit 0`.
- [ ] `npm run types:check`, `npm run check` (`0 errors`, `0 warnings`), `npm run build`, `npm run build:ssr`, `npx vitest run` → `exit 0`.

### 7.6. Handoff Local al Cierre

- [ ] `APP_LOCALE=es` añadido a `.env.example` y migración `000200` aplicada en `krm_desk` vía `make migrate`.
- [ ] Resumen exacto de contratos listos para `PR-7`: shared PageProps (`locale`, `supported_locales`, `membership.availability`), endpoints (`POST /locale`, `POST /presence/availability`, `POST /conversations/{uuid}/assign`), props aditivos (`inboxes[].open_count`, `ai_turn_traces[].retrieved_chunks[].item_title`, `messages[].system_event`, `messages[].system_params`).

---

## 8. Implementation notes

Propuesta de slicing (no checklist fija):

1. **Bloque 0 — Riesgo abierto #2 (first).** Verificar si `auth.Session[models.User]` hidrata `Locale` (`SELECT *` vs columnas explícitas). Si selecciona columnas explícitas, ajustar `models.User` / guard antes de todo lo demás. Escribir el test E2E `POST /locale → siguiente request` que lo pinna. **Bloquea el resto de localization.**
2. **Bloque 1 — Migración `000200` + `models/locale.go` + `APP_LOCALE`.** Independiente de lo demás. Registro en `database/migrations/migrations.go`.
3. **Bloque 2 — `POST /locale` + shared `PageProps`.** Depende de Bloque 0 y 1. Aquí entra `share()` 2 niveles y el 3 niveles por-página. Añadir `APP_LOCALE` a `.env.example`.
4. **Bloque 3 — `system_event` en notas internas.** Independiente del bloque de locales. Orden sugerido: (a) `models` catálogo cerrado + whitelist, (b) threading por `createControlSystemNote` y sus 3 hermanas, (c) proyección `MessageProp` + whitelist, (d) todos los tests de notas existentes deben seguir verdes (body intacto).
5. **Bloque 4 — Micro-brechas**: (a) `item_title` + su query agrupada, (b) `open_count` + su query agrupada. Independientes entre sí; ambos tocan `handlers/conversations/index.go` y merecen diff acotado.
6. **Bloque 5 — `POST /conversations/{uuid}/assign`** (gemelo de `TakeControl`; reutiliza `withTenantConversation`, `loadControlContext`, `createControlSystemNote`, `publishAssignTransition`). Depende de Bloque 3 (necesita `system_event = agent_assigned`).
7. **Bloque 6 — `POST /presence/availability` + invariante de `Heartbeat`.** Depende de nada del resto; toca `handlers/presence/presence.go` (y `services/AgentCache`) — **única área delicada** por la consistencia BD↔Redis.
8. **Bloque 7 — Validación UI aditiva.** Después de los anteriores, para que las props ya existan. Solo `*.test.ts(x)`.

**Notas de implementación críticas:**

- **`Heartbeat` invariant (D9) — el sitio exacto:** en `handlers/presence/presence.go`, `availabilityChanged := member.Availability != availabilityOnline` **y** el `SetPresence(..., Availability: availabilityOnline)` del bloque post-COMMIT. Ambos deben leer el estado efectivo: `availability = 'online'` solo si el miembro estaba `offline`; si era `away`, conservar `away`. La caché debe escribir **el mismo valor** (`away` o `online`).
- **`loadActiveHumanAgent` (`handlers/conversations/messages.go:460`) es la plantilla correcta para `assign`** pero filtra por `user_id`; `assign` requiere un loader análogo por `agent_uuid` (parse UUID + query `agents` bajo RLS exigiendo `kind='human' AND is_active=true`), y **rechazar** con `422` los `kind='ai'` (para IA ya existe `POST /return-to-ai`).
- **`createControlSystemNote` ya acepta `metadata map[string]any`** — threading de `system_event`/`system_params` **no requiere firma nueva**, solo pasar el mapa correcto en cada call site. Es el mínimo diff.
- **`ai_turn_traces`:** `retrieved_chunks` se persiste como `db.JSON[[]AITurnTraceChunkProp]`; **no** enriquecer la persistencia — enriquecer **solo la proyección** (relectura agrupada). El `item_title` es una propiedad derivada.
- **`open_count`:** mapear sobre los `inbox_id` **ya cargados** (`loadInboxes` trae solo activos `deleted_at IS NULL`). No hace falta filtrar por `deleted_at` en la segunda query si se usa `WhereIn` sobre los IDs cargados.
- **Cero cambios en `ws/`:** los 4 builders ya existen. Cualquier necesidad de evento nuevo debe justificarse; por diseño **no hay**.
- **`models/locale.go` normalization:** `NormalizeLocale("")` → `("", false)`; el fallback `'es'` cae en `ResolveLocale` (precedencia), no en el validador de `POST /locale`.
- **Orden de merge Inertia:** el `locale` de página (3 niveles) debe sobreescribir el de `share()` (2 niveles) — confirmar el comportamiento de merge de `inertia.Props` en `go.laravel.com v0.4.0` antes de asumir el override.
