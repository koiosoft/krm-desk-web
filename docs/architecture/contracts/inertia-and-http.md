# Contratos Inertia y HTTP — KRM-Desk

> **Última actualización:** 2026-12-30 (post-Sprint 2B-2A). Verificado contra `go run . route:list` y `handlers/conversations/`.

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
| `POST` | `/conversations/{uuid}/read` | `conversations.read` | `conversations.MarkRead` |
| `POST` | `/conversations/{uuid}/simulate-inbound` | `conversations.simulate_inbound` | `conversations.SimulateInbound` *(solo `local`/`testing`)* |

### Acciones de control y lectura
- `POST /conversations/{uuid}/take-control`: asigna el agente humano activo del usuario actual, pausa IA (`ai_paused = true`, `ai_pause_reason = 'human_takeover'`), limpia `unread_count`, inserta nota interna del sistema y emite eventos post-COMMIT.
- `POST /conversations/{uuid}/return-to-ai`: reactiva la automatización IA de la conversación, inserta nota interna del sistema y emite eventos post-COMMIT.
- `POST /conversations/{uuid}/read`: reinicia `unread_count` de la conversación.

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

## 3. Props aditivos en `Conversations/Index`
- En cada `ConversationProp`: `unread_count`, `ai_paused`, `ai_pause_reason`, `ai_control_state`.
- A nivel de página: `tab_counts` (`open`, `unassigned`, `mine`, `closed`), `filtered_total`.
- Cuando hay `selected_conversation`: `ai_turn_traces` (acotado a los últimos **50** turnos, proyectado y sanitizado sin IDs internos, rutas de disco ni vectores crudos).
  - Cada chunk en `retrieved_chunks`: `{ item_uuid, collection_uuid, chunk_index, source, score }`.
- En `MessageProp`: `attempts` representa el **total de claims** (**`F4`**).
