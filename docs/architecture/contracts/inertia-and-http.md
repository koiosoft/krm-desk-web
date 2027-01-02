# Contratos Inertia y HTTP — KRM-Desk

> **Última actualización:** 2026-12-30 (cierre `FEATURE-2026-12-30-120419` / migración `000200`). Verificado contra `go run . route:list`, `handlers/conversations/`, `handlers/locale/` y `handlers/presence/`.

## 1. Rutas principales (`conversations`)
| Método | URI | Nombre | Handler |
| --- | --- | --- | --- |
| `GET\|HEAD` | `/conversations` | `conversations.index` | `conversations.Index` |
| `POST` | `/conversations` | `conversations.store` | `conversations.Store` |
| `GET\|HEAD` | `/conversations/{uuid}` | `conversations.show` | `conversations.Show` |
| `POST` | `/conversations/{uuid}/messages` | `conversations.messages.store` | `conversations.StoreMessage` |
| `POST` | `/conversations/{uuid}/status` | `conversations.status` | `conversations.UpdateStatus` |
| `POST` | `/conversations/{uuid}/typing` | `conversations.typing` | `conversations.Typing` |
| `POST` | `/conversations/{uuid}/take-control` | `conversations.take_control` | `conversations.TakeControl` |
| `POST` | `/conversations/{uuid}/return-to-ai` | `conversations.return_to_ai` | `conversations.ReturnToAI` |
| `POST` | `/conversations/{uuid}/assign` | `conversations.assign` | `conversations.Assign` |
| `POST` | `/conversations/{uuid}/read` | `conversations.read` | `conversations.MarkRead` |
| `POST` | `/conversations/{uuid}/simulate-inbound` | `conversations.simulate_inbound` | `conversations.SimulateInbound` *(solo `local`/`testing`)* |

### Rutas de localización y presencia
| Método | URI | Nombre | Handler |
| --- | --- | --- | --- |
| `POST` | `/locale` | `locale.update` | `locale.Update` (`auth.Authenticate`) |
| `POST` | `/presence/heartbeat` | `presence.heartbeat` | `presence.Heartbeat` |
| `POST` | `/presence/disconnect` | `presence.disconnect` | `presence.Disconnect` |
| `POST` | `/presence/availability` | `presence.availability` | `presence.Availability` |

### Acciones de control, asignación, lectura, locale y presencia
- `POST /conversations/{uuid}/take-control`: asigna el agente humano activo del usuario actual, pausa IA preservando `ai_paused_at` / `ai_pause_reason` si ya existían (solo inicializa `human_takeover` cuando estaban vacíos), limpia `unread_count`, inserta nota interna del sistema y emite eventos post-COMMIT.
- `POST /conversations/{uuid}/assign`: reasigna manualmente la conversación a un agente humano activo (`kind = 'human'`) del mismo tenant; reinicia `unread_count = 0`, preserva `ai_paused_at` / `ai_pause_reason` existentes (misma semántica unificada que `TakeControl` y `StoreMessage`), inserta una única nota `agent_assigned` y emite 3 eventos post-COMMIT (`conversation.assigned`, `conversation.updated`, `internal_note.created`). Targets inválidos/inactivos/IA/otro tenant retornan `422` sanitizado; conversaciones inexistentes o de otro tenant retornan `404` sanitizado.
- `POST /conversations/{uuid}/return-to-ai`: reactiva la automatización IA de la conversación, limpia los campos de auditoría de pausa, inserta nota interna del sistema y emite eventos post-COMMIT.
- `POST /conversations/{uuid}/read`: reinicia `unread_count` de la conversación.
- `POST /locale`: protegido por `auth.Authenticate` (funciona incluso sin tenant activo). Normaliza y valida `es`/`en` (`422` en entrada inválida/vacía sin mutar BD). Responde `200 {"locale":"..."}` para JSON/XHR o `303 SeeOther` + `inertia.ClearHistory` para requests Inertia; no publica eventos de tenant.
- `POST /presence/availability`: actualiza estado explícito (`online` / `away` / `offline`) en BD y sincroniza `AgentCache` en Redis post-COMMIT con `last_active_at` coincidente; emite `.availability.updated` solo ante cambio real. `Heartbeat` preserva `away` en todas sus ramas (incluyendo cache-miss `!touched` en Redis), promoviendo únicamente desde `offline`.

## 2. Filtros combinados de `GET /conversations`
Definidos en `handlers/conversations/filters.go` (`ConversationFilters`):
- `inbox_uuids`: lista o CSV de UUIDs válidos.
- `channels`: lista o CSV de canales soportados (`models.IsSupportedInboxChannel`).
- `tab`: `open` | `unassigned` | `mine` | `closed`.
  - `unassigned` incluye conversaciones `open` con `assigned_agent_id IS NULL` o `(ai_paused = TRUE AND effectiveAgentKind <> 'human')` (si el agente asignado está inactivo, se evalúa como cadena vacía `''` — regla **`F2`**).
- `ai_state`: `human` | `ai_paused` | `ai_active`.
- `window`: `expiring` (<= 4h) | `expired`.
- `category`: string recortado (<= 100 chars).
- `q`: búsqueda textual incluyendo `messages.body` (**`F3`**).
- `status`: filtro de estado (`open` / `abandoned` / `resolved`).
- `assigned_agent_uuid`: filtro por UUID de agente asignado.

## 3. Props aditivos y resolución SSR-safe de `locale`
- **Shared Inertia props (`bootstrap/app.go`):** `supported_locales: ["es", "en"]` y `locale` con resolución SSR-safe de **2 niveles** (`user.locale` → `APP_LOCALE`, fallback seguro a `es`).
- **Override tenant-aware (3 niveles: `user.locale` → `tenant.default_locale` → `APP_LOCALE`):** aplicado en `/dashboard`, `/inboxes`, `/conversations` y `/conversations/{uuid}`, exponiendo además `TenantProp.default_locale`.
- En cada `ConversationProp`: `unread_count`, `ai_paused`, `ai_pause_reason`, `ai_control_state`.
- En cada `ConversationInboxProp`: `open_count` (siempre presente, incluyendo `0`).
- A nivel de página: `tab_counts` (`open`, `unassigned`, `mine`, `closed`), `status_counts` (`open`, `abandoned`, `resolved`), `filtered_total`. Ambos conteos derivan de la misma base filtrada (`ApplyBaseConversationFilters`) y excluyen el filtro `tab`; `status_counts.open` reutiliza el predicado de `tab_counts.open`, por lo que coinciden. `status_counts` siempre está presente, con `0` cuando no hay filas; cuando `status` está activo en la query, ambos conteos `open` colapsan a `0` porque `status` forma parte de la base compartida.
- Cuando hay `selected_conversation`: `ai_turn_traces` (acotado a los últimos **50** turnos, proyectado y sanitizado sin IDs internos, rutas de disco ni vectores crudos).
  - Cada chunk en `retrieved_chunks`: `{ item_uuid, collection_uuid, chunk_index, source, score, item_title }` (lookup agrupado bajo RLS, tope defensivo de **500** UUIDs, sanitizado a 160 runas y fallback determinista `Snippet #<n>` / `Snippet`).
- En `MessageProp`:
  - `attempts` representa el **total de claims** (**`F4`**).
  - `system_event` y `system_params` (catálogo cerrado de **8 códigos**, whitelist `agent_name`/`reason` ≤ 200 runas, omitidos en notas históricas) coexistiendo con `body` y `control_event`.
