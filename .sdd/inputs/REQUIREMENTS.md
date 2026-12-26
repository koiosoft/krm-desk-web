# REQUERIMIENTO SDD: SPRINT 2B-1 — MOTOR LLM, SUPERVISOR JEV, POLÍTICA DE MEDIA Y COALESCENCIA (KRM-DESK)

## 1. Objetivo y Corte de Alcance
Implementar el núcleo backend de Agentes IA supervisados de **KRM-Desk** sobre la base cerrada de Sprint 2A-Hardening, preparando el motor de conversación que operará el *dogfooding* de **KOIOSOFT (Tenant #1)** en WhatsApp:

1. **Esquema IA multi-tenant (5 tablas con `FORCE RLS`):** `ai_providers`, `ai_models`, `ai_profiles` (N:1 con `primary_model_id` y `decision_model_id`), `agent_ai_configs` (1:1 con `agents.kind = 'ai'`) y `ai_turn_logs`.
2. **Anclajes ligeros en tablas existentes:** `inboxes.media_ingestion`, `inboxes.default_ai_agent_id` y `conversations.ai_paused`.
3. **Fábrica agnóstica `LLMDriver`:** interfaz extensible con primer driver `openai_compatible` (compatible con OpenRouter, OpenAI, DeepSeek, Groq y vLLM/Ollama).
4. **Política de media en 2 capas + guard `supports_vision`:** regulación a nivel de ingesta de canal (`inboxes.media_ingestion`) y a nivel de perfil IA (`ai_profiles.media_policy`), ejecutando `handoff_human` y `ask_text` a **0 tokens**.
5. **Coalescencia ligera (*debounce*) y Pipeline de Turno IA + Supervisor JEV:** agrupación de ráfagas cortas de WhatsApp, Pre-Turno determinístico (0 tokens), generación (`primary_model_id`), auditoría pre-envío JEV (`decision_model_id` / System 1: `APPROVE`, `CLARIFY`, `RETRY` máx. 1, `HANDOFF_HUMAN`), persistencia de telemetría en `ai_turn_logs` y despacho vía `SendOutgoingMessageJob`.
6. **Configuración inicial de KOIOSOFT por Seeder + `.env`:** carga idempotente del proveedor OpenRouter, modelos, perfil comercial y agente IA `kind = 'ai'` sin construir pantallas CRUD en React.

> **Partición acordada:** `automation` core (scheduler, cierre `abandoned`, rebote Human-to-Bot), recuperación `E6` de mensajes atascados en `processing` (`.sdd/inputs/FOLLOW_UP.md`) y el refactor modular de `Conversations/Index.tsx` (botón 1 clic Humano/IA y trazas) se ejecutan en **Sprint 2B-2**. Este ciclo (`2B-1`) es estrictamente **backend Go + migraciones + seeders + tests** (`run_ui: false`).

---

## 2. Guardrails y Verificación Previa Obligatoria

- **Clean Room / AGPLv3:** Reimplementación 100% propia y limpia. Quedan estrictamente excluidos `.reversa/`, `_reversa_sdd/` y `_reversa_docs/`.
- **Framework Truth (`go.laravel.com v0.4.0`):** Antes de redactar `.sdd/plans/FEATURE.md`, consultar los skills en `.agents/skills/` (`writing-laravel-go-apps`, `database-and-models`, `validation-and-input`, `queues-and-workflows`, `testing-laravel-go-apps`). Verificar específicamente:
  1. Cómo despachar jobs con retraso (*delayed dispatch*) en Redis para la ventana de coalescencia (`coalesce_window_ms`) y cómo probarlos determinísticamente con `go.laravel.com/date` (`date.Now(ctx)`) y `client.TravelTo(t)`.
  2. Uso exclusivo de `model.Builder[T]` (no `model.QueryBuilder`) y `*db.Query` (`db.Table(...)`) en `WhereIn`/`WhereExists`.
- **Trampas conocidas del framework (reglas duras):**
  - **`db.AfterCommit` traga errores (`db/tx.go`):** Todo despacho crítico a Redis (`ProcessAITurnJob`, `SendOutgoingMessageJob`) DEBE ejecutarse **después** de cerrar la transacción (o propagar explícitamente el fallo), nunca silenciado en un hook que retorna `nil`.
  - **Nunca mantener transacciones PostgreSQL abiertas durante llamadas HTTP al LLM:** Leer estado/contexto en una tx corta, cerrarla, ejecutar HTTP hacia `primary_model_id` / `decision_model_id`, y abrir una nueva tx corta para re-verificar estado y persistir resultados.
  - **Backfills bajo `FORCE RLS`:** Toda migración que haga `UPDATE` sobre tablas existentes con `FORCE RLS` (`inboxes`, `conversations`) debe desactivar temporalmente `NO FORCE ROW LEVEL SECURITY` y restaurar `FORCE ROW LEVEL SECURITY` dentro de la misma transacción.
  - **Reloj determinístico:** Usar `go.laravel.com/date` (`date.Now(ctx)`) para timestamps, ventanas y cálculos de latencia/coalescencia.
  - **Concurrencia en tests:** Para tests de concurrencia/coalescencia real usar BD desechable migrada (patrón `pool_concurrency_test.go`), no `RefreshDatabase`.
- **Seguridad y Secretos:**
  - Cifrar `ai_providers.encrypted_api_key` con `go.laravel.com/crypt` (`APP_KEY` + `APP_PREVIOUS_KEYS`).
  - Nunca exponer `id` (`BIGINT`), `agent_id`, `user_id`, `encrypted_api_key`, `access_token`, `app_secret`, `webhook_secret` ni claves/headers sensibles en respuestas HTTP, props de Inertia, broadcasts de Reverb, logs o `ai_turn_logs.last_error` (usar mensajes sanitizados fijos en `last_error`).
- **Aislamiento y Testing:**
  - 100% offline (`httptest.Server` inyectable para `LLMDriver` y WhatsApp).
  - Prohibido `FlushDB` en Redis DB 0.
  - Tests RLS bajo `SET LOCAL ROLE krm_app`, incluyendo `INSERT` sin `id` explícito (secuencias `USAGE`).
  - `run_ui: false` (sin Playwright; sin cambios frontend en 2B-1 salvo mantener `npm run types:check` / `npm run check` / `npx vitest run` en verde).
- **Planificación SDD:** Agrupar ediciones por archivo/paquete para evitar micro-tareas excesivas.

---

## 3. Modelo de Datos y Políticas RLS (PostgreSQL 16)

Todas las tablas nuevas usan `id BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY` (o el helper autoincremental nativo equivalente), `tenant_id BIGINT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE`, `uuid UUID NOT NULL UNIQUE`, `created_at TIMESTAMPTZ`, `updated_at TIMESTAMPTZ`, **ENABLE + FORCE ROW LEVEL SECURITY** y 4 políticas explícitas (`FOR SELECT`, `FOR INSERT WITH CHECK`, `FOR UPDATE USING + WITH CHECK`, `FOR DELETE USING`) basadas en:
`tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::bigint`.

En tablas con relaciones entre entidades de dominio, incluir `UNIQUE (tenant_id, id)` y claves foráneas compuestas `(tenant_id, <fk_id>)` donde aplique para garantizar integridad multi-tenant a nivel de motor incluso durante seeders o migraciones.

### 3.1. Extensiones ligeras a tablas existentes (migraciones *forward-only*)

1. **`inboxes`:**
   - `media_ingestion TEXT NOT NULL DEFAULT 'store' CHECK (media_ingestion IN ('store', 'ignore', 'reject'))`
     - Backfill seguro en migración (envolviendo `UPDATE` con `NO FORCE` / `FORCE RLS`): `channel = 'meta'` → `'ignore'`, `channel = 'livechat'` → `'reject'`, resto (`whatsapp`, `email`, `mercadolibre`) → `'store'`.
   - `default_ai_agent_id BIGINT NULL REFERENCES agents(id) ON DELETE SET NULL`
     - Índice parcial `(tenant_id, default_ai_agent_id) WHERE default_ai_agent_id IS NOT NULL`.
     - Validación en servicio/handler: si se asigna, el agente debe pertenecer al mismo `tenant_id`, tener `kind = 'ai'` y `is_active = true`.
2. **`conversations`:**
   - `ai_paused BOOLEAN NOT NULL DEFAULT FALSE`
     - Indica si la atención automática por IA está pausada en el hilo (activada por `HANDOFF_HUMAN`, `media_policy = 'handoff_human'`, fallback de error o futura intervención humana).
   - `ai_paused_at TIMESTAMPTZ NULL`
   - `ai_pause_reason TEXT NULL` (razón corta sanitizada, ej. `jev_handoff`, `media_policy_handoff`, `llm_fallback`, `human_takeover`).
3. **`agents`:**
   - Agregar restricción `UNIQUE (tenant_id, id)` (si no existe) para habilitar FK compuesta desde `agent_ai_configs` (sin modificar `agents_tenant_user_foreign` en este ciclo).

### 3.2. Cinco tablas nuevas del dominio IA

1. **`ai_providers`**
   - `id`, `tenant_id`, `uuid`, `UNIQUE (tenant_id, id)`
   - `name TEXT NOT NULL`
   - `driver TEXT NOT NULL DEFAULT 'openai_compatible' CHECK (driver IN ('openai_compatible'))`
   - `base_url TEXT NOT NULL` (HTTPS en producción; validada sin SSRF)
   - `encrypted_api_key TEXT NOT NULL` (cifrada con `go.laravel.com/crypt`)
   - `extra_headers JSONB NOT NULL DEFAULT '{}'::jsonb` (ej. `HTTP-Referer`, `X-Title` para OpenRouter; prohibido sobrescribir `Authorization`, `Content-Type`, `Host`)
   - `is_active BOOLEAN NOT NULL DEFAULT TRUE`
   - `created_at`, `updated_at`
   - `UNIQUE (tenant_id, name)`

2. **`ai_models`**
   - `id`, `tenant_id`, `uuid`, `UNIQUE (tenant_id, id)`
   - `ai_provider_id BIGINT NOT NULL` — FK compuesta `(tenant_id, ai_provider_id) REFERENCES ai_providers(tenant_id, id) ON DELETE NO ACTION`
   - `name TEXT NOT NULL`
   - `model_slug TEXT NOT NULL` (ej. `openai/gpt-4o-mini`, `google/gemini-2.0-flash-lite`)
   - `supports_vision BOOLEAN NOT NULL DEFAULT FALSE`
   - `credit_tier TEXT NOT NULL DEFAULT '1x' CHECK (credit_tier IN ('1x', '5x'))` (preparado para futura contabilidad de créditos en Sprint 4)
   - `default_temperature DOUBLE PRECISION NOT NULL DEFAULT 0.3 CHECK (default_temperature >= 0 AND default_temperature <= 2)`
   - `default_max_tokens INTEGER NOT NULL DEFAULT 512 CHECK (default_max_tokens > 0 AND default_max_tokens <= 16384)`
   - `timeout_ms INTEGER NOT NULL DEFAULT 15000 CHECK (timeout_ms >= 1000 AND timeout_ms <= 60000)`
   - `is_active BOOLEAN NOT NULL DEFAULT TRUE`
   - `created_at`, `updated_at`
   - `UNIQUE (tenant_id, ai_provider_id, model_slug)`

3. **`ai_profiles`** *(compartible N:1 entre múltiples agentes IA)*
   - `id`, `tenant_id`, `uuid`, `UNIQUE (tenant_id, id)`
   - `name TEXT NOT NULL`
   - `system_prompt TEXT NOT NULL` (soporta variables interpolables, mínimo `{{agent_name}}`, `{{tenant_name}}`, `{{contact_name}}`)
   - `guardrails JSONB NOT NULL DEFAULT '{}'::jsonb` (reglas determinísticas y límites, p. ej. longitud máxima de respuesta, palabras/temas prohibidos)
   - `jev_enabled BOOLEAN NOT NULL DEFAULT TRUE`
   - `jev_rules TEXT NOT NULL DEFAULT ''` (instrucciones/criterios de auditoría para el Supervisor JEV)
   - `jev_fallback_action TEXT NOT NULL DEFAULT 'handoff_human' CHECK (jev_fallback_action IN ('handoff_human', 'approve'))`
   - `media_policy TEXT NOT NULL DEFAULT 'handoff_human' CHECK (media_policy IN ('handoff_human', 'ask_text', 'analyze_with_ai'))`
   - `media_handoff_message TEXT NULL` (mensaje opcional de cortesía a 0 tokens cuando `media_policy = 'handoff_human'`)
   - `media_ask_text_message TEXT NULL` (mensaje a 0 tokens cuando `media_policy = 'ask_text'`)
   - `handoff_message TEXT NULL` (mensaje opcional de cortesía cuando JEV/fallback deriva a humano)
   - `coalesce_window_ms INTEGER NOT NULL DEFAULT 4000 CHECK (coalesce_window_ms >= 0 AND coalesce_window_ms <= 30000)`
   - `history_limit INTEGER NOT NULL DEFAULT 20 CHECK (history_limit >= 1 AND history_limit <= 50)`
   - `primary_model_id BIGINT NOT NULL` — FK compuesta `(tenant_id, primary_model_id) REFERENCES ai_models(tenant_id, id) ON DELETE NO ACTION`
   - `decision_model_id BIGINT NULL` — FK compuesta `(tenant_id, decision_model_id) REFERENCES ai_models(tenant_id, id) ON DELETE NO ACTION` *(NO nombrar `jev_model_id`: es el modelo rápido / System 1 de evaluación y clasificación; obligatorio si `jev_enabled = true`)*
   - `is_active BOOLEAN NOT NULL DEFAULT TRUE`
   - `created_at`, `updated_at`
   - `UNIQUE (tenant_id, name)`

4. **`agent_ai_configs`** *(relación 1:1 con `agents` donde `kind = 'ai'`)*
   - `id`, `tenant_id`, `uuid`
   - `agent_id BIGINT NOT NULL` — FK compuesta `(tenant_id, agent_id) REFERENCES agents(tenant_id, id) ON DELETE CASCADE`
   - `ai_profile_id BIGINT NOT NULL` — FK compuesta `(tenant_id, ai_profile_id) REFERENCES ai_profiles(tenant_id, id) ON DELETE NO ACTION`
   - `overrides JSONB NOT NULL DEFAULT '{}'::jsonb` (permite sobreescribir variables de prompt, `temperature`, `max_tokens`, `media_policy` o `coalesce_window_ms` por agente sin duplicar perfil)
   - `created_at`, `updated_at`
   - `UNIQUE (agent_id)` y `UNIQUE (tenant_id, agent_id)`

5. **`ai_turn_logs`** *(telemetría y auditoría de consumo real para dogfooding)*
   - `id`, `tenant_id`, `uuid`
   - `conversation_id BIGINT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE`
   - `trigger_message_id BIGINT NULL REFERENCES messages(id) ON DELETE SET NULL`
   - `response_message_id BIGINT NULL REFERENCES messages(id) ON DELETE SET NULL`
   - `agent_id BIGINT NULL REFERENCES agents(id) ON DELETE SET NULL`
   - `ai_profile_id BIGINT NULL REFERENCES ai_profiles(id) ON DELETE SET NULL`
   - `primary_model_id BIGINT NULL REFERENCES ai_models(id) ON DELETE SET NULL`
   - `decision_model_id BIGINT NULL REFERENCES ai_models(id) ON DELETE SET NULL`
   - `outcome TEXT NOT NULL CHECK (outcome IN ('sent', 'handoff_human', 'ask_text', 'skipped_preturn', 'discarded_race', 'fallback_handoff', 'error'))`
   - `jev_verdict TEXT NULL CHECK (jev_verdict IS NULL OR jev_verdict IN ('APPROVE', 'CLARIFY', 'RETRY', 'HANDOFF_HUMAN', 'FALLBACK', 'SKIPPED'))`
   - `retry_count SMALLINT NOT NULL DEFAULT 0 CHECK (retry_count >= 0 AND retry_count <= 1)`
   - `primary_prompt_tokens INTEGER NOT NULL DEFAULT 0 CHECK (primary_prompt_tokens >= 0)`
   - `primary_completion_tokens INTEGER NOT NULL DEFAULT 0 CHECK (primary_completion_tokens >= 0)`
   - `decision_prompt_tokens INTEGER NOT NULL DEFAULT 0 CHECK (decision_prompt_tokens >= 0)`
   - `decision_completion_tokens INTEGER NOT NULL DEFAULT 0 CHECK (decision_completion_tokens >= 0)`
   - `total_tokens INTEGER NOT NULL DEFAULT 0 CHECK (total_tokens >= 0)`
   - `primary_latency_ms INTEGER NOT NULL DEFAULT 0 CHECK (primary_latency_ms >= 0)`
   - `decision_latency_ms INTEGER NOT NULL DEFAULT 0 CHECK (decision_latency_ms >= 0)`
   - `total_latency_ms INTEGER NOT NULL DEFAULT 0 CHECK (total_latency_ms >= 0)`
   - `primary_credit_tier TEXT NULL CHECK (primary_credit_tier IS NULL OR primary_credit_tier IN ('1x', '5x'))`
   - `decision_credit_tier TEXT NULL CHECK (decision_credit_tier IS NULL OR decision_credit_tier IN ('1x', '5x'))`
   - `reason TEXT NULL` (código/motivo sanitizado, ej. `media_policy_handoff`, `jev_clarify`, `human_takeover_during_generation`, `vision_unsupported_fallback`)
   - `last_error TEXT NULL` (mensaje sanitizado fijo ante fallo de proveedor/timeout; jamás volcar API keys ni payload sensible)
   - `created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`
   - Índices: `(tenant_id, conversation_id, created_at DESC)` y `(tenant_id, created_at DESC)`.

---

## 4. Fábrica Agnóstica `LLMDriver` (`ai/` o `llm/`)

Seguir el mismo patrón extensible de fábrica usado en `inbox/`:

1. **Interfaz `LLMDriver`:**
   - Método `ChatCompletion(ctx context.Context, req ChatRequest) (ChatResponse, error)`.
   - `ChatRequest`: `ModelSlug`, `Messages` (`system`, `user`, `assistant`; soporte estructural de partes de contenido para futura visión), `Temperature`, `MaxTokens`, `Timeout`, `ResponseFormat` (ej. `json_object` para JEV).
   - `ChatResponse`: `Content`, `PromptTokens`, `CompletionTokens`, `TotalTokens`, `FinishReason`, `LatencyMs`, `RawModel`.
2. **Registro / Fábrica:**
   - Resuelve drivers por `ai_providers.driver` (inicialmente `openai_compatible`), retornando error tipado si el driver no existe.
   - Permite inyectar `http.Client` personalizado (y URL mock en tests) para ejecución 100% offline.
3. **Driver `openai_compatible`:**
   - Llama a `POST {strings.TrimRight(base_url, "/")}/chat/completions`.
   - Autenticación vía `Authorization: Bearer <decrypted_api_key>`.
   - Aplica `extra_headers` filtrando/rechazando headers reservados (`Authorization`, `Content-Type`, `Host`, `Content-Length`).
   - Reutiliza validación de URL anti-SSRF (bloqueo de IPs privadas/loopback/link-local y puertos no-HTTPS en producción, con *override* explícito solo para tests locales `httptest.Server`).
   - Respeta `timeout_ms` por llamada con `context.WithTimeout` y limita el tamaño de respuesta leída (`io.LimitReader`, p. ej. 2 MiB) para evitar agotamiento de memoria.
   - Clasifica errores de forma sanitizada (timeout, 401/403 auth, 429 rate-limit, 5xx upstream, invalid JSON) sin filtrar secretos en logs ni `ai_turn_logs.last_error`.

---

## 5. Política de Media en 2 Capas + Guard `supports_vision`

Implementar de forma configurable y determinística las 3 capas acordadas:

| Capa | Ubicación | Comportamiento requerido en Sprint 2B-1 |
| --- | --- | --- |
| **1. Canal** | `inboxes.media_ingestion` (`'store' \| 'ignore' \| 'reject'`) | Aplicar en ingesta entrante (webhook WhatsApp y cualquier flujo entrante con adjuntos):<br>• `'store'`: comportamiento actual (crea `attachments` + encola `DownloadWhatsAppMediaJob`).<br>• `'ignore'`: no persiste `attachments` ni descarga bytes; registra marca limpia en `messages.channel_metadata` (ej. `media_ignored: true`, `media_count: N`) para que Pre-Turno pueda detectar que el usuario envió media aun con `body` vacío.<br>• `'reject'`: rechaza adjuntos entrantes sin almacenarlos (respuesta controlada en canales interactivos o registro sin descarga en webhook). |
| **2. Perfil IA** | `ai_profiles.media_policy` (`'handoff_human' \| 'ask_text' \| 'analyze_with_ai'`) | Evaluada en **Pre-Turno (0 tokens)** si alguno de los mensajes entrantes del turno coalescido tiene adjuntos o `media_ignored: true`:<br>• `'handoff_human'`: **0 tokens**, NO espera a que `attachments.status` pase de `pending` a `ready`. Marca `conversations.ai_paused = true` (`ai_pause_reason = 'media_policy_handoff'`), crea `internal_note` (`sender_type = 'system'`) indicando derivación por envío de archivo multimedia, envía `media_handoff_message` si está configurado (vía `SendOutgoingMessageJob`) y registra `ai_turn_logs` (`outcome = 'handoff_human'`, `total_tokens = 0`).<br>• `'ask_text'`: **0 tokens**, NO espera descarga, NO pausa la IA (`ai_paused` permanece `false`). Envía `media_ask_text_message` (o fallback de cortesía por defecto pidiendo describir la consulta en texto) y registra `ai_turn_logs` (`outcome = 'ask_text'`, `total_tokens = 0`).<br>• `'analyze_with_ai'`: delega al Guard de Capa 3. |
| **3. Guard de Modelo** | `ai_models.supports_vision` (`false` por defecto) | Si `media_policy == 'analyze_with_ai'`:<br>• Si `primary_model.supports_vision == false` O el adjunto no es imagen soportada (`image/jpeg`, `image/png`, `image/webp`) O está en `status = 'failed'` O fue ignorado por Capa 1 → **fallback seguro a `handoff_human` a 0 tokens**, dejando `reason = 'vision_unsupported_fallback'` (o `'attachment_failed_fallback'`) en `ai_turn_logs`.<br>• Si `primary_model.supports_vision == true` y existe adjunto imagen en `status = 'pending'` → NO invoca al LLM todavía; `DownloadWhatsAppMediaJob` al completar transición a `ready` (o `failed`) dispara/re-encola `ProcessAITurnJob` (`AttachmentReady` hook) para evaluar o caer a fallback de forma determinística. |

---

## 6. Pipeline de Turno IA, Coalescencia Ligera y Supervisor JEV

### 6.1. Disparo y Coalescencia Ligera (*Debounce*)
- **Puntos de disparo:** Al persistir un mensaje entrante (`direction = 'inbound'`, `sender_type = 'contact'`) en el webhook de WhatsApp (`handlers/webhook` / servicio de ingesta) **y** en `POST /conversations/{uuid}/simulate-inbound` (para pruebas y dogfooding local).
- **Encolado post-transacción:** Cerrada la transacción de ingesta (fuera de `db.AfterCommit`), si la conversación está `open` y `!ai_paused` y tiene agente IA asignado o `inbox.default_ai_agent_id != NULL`, encolar `ProcessAITurnJob`:
  - Payload obligatorio: `TenantID`, `TenantUUID`, `ConversationID`, `ConversationUUID`, `TriggerMessageID`, `EnqueuedAt`.
  - Retraso: `coalesce_window_ms` del perfil IA efectivo (respetando `overrides` de `agent_ai_configs`; default `4000` ms; `0` = inmediato).
  - Registrar `ProcessAITurnJob` en `jobs.All`.
- **Verificación de coalescencia al ejecutar el Job:**
  1. Abrir transacción corta `TenantContext.WithTenantOnlyTx(...)`.
  2. Consultar si existe en la misma conversación un mensaje `direction = 'inbound'` posterior al `TriggerMessageID` (`id > trigger_message_id` o `created_at > trigger.created_at`).
  3. Si existe uno posterior, este job ha sido **absorbido por la ráfaga**: terminar limpiamente devolviendo `nil` sin invocar LLMs ni duplicar respuestas (el último job procesará todos los mensajes acumulados desde la última respuesta del agente).

### 6.2. Fase 1 — Pre-Turno Determinístico (0 tokens)
Dentro de la misma transacción corta inicial:
1. Verificar estado de conversación: si `status != 'open'` o `ai_paused == true` → salir en silencio (0 tokens).
2. Resolver agente efectivo:
   - Si `assigned_agent_id` apunta a un agente `kind = 'human'` → **silencio total (0 tokens)**.
   - Si `assigned_agent_id` apunta a un agente `kind = 'ai'` activo → usar ese agente.
   - Si `assigned_agent_id IS NULL` y `inbox.default_ai_agent_id` apunta a un agente `kind = 'ai'` activo → asignar `conversations.assigned_agent_id = inbox.default_ai_agent_id` (marcar para emitir `.conversation.assigned` post-COMMIT).
   - En cualquier otro caso (sin agente IA activo o sin `agent_ai_configs` / `ai_profiles` activo) → salir en silencio (0 tokens).
3. Verificar ventana de mensajería (WhatsApp / canales con `messaging_window_expires_at`): si `messaging_window_expires_at != NULL` y `date.Now(ctx).After(messaging_window_expires_at)` → no quemar tokens; salir registrando `skipped_preturn` (`reason = 'messaging_window_expired'`).
4. Evaluar **Política de Media (Sección 5)** sobre los mensajes entrantes acumulados en este turno. Si aplica `handoff_human` o `ask_text` o fallback de visión, ejecutar la acción a 0 tokens, persistir `ai_turn_logs`, cerrar tx, despachar `SendOutgoingMessageJob` (si hubo mensaje) + broadcasts Reverb y terminar.
5. Cargar snapshot inmutable para inferencia: prompt del perfil (interpolando `{{agent_name}}`, `{{tenant_name}}`, `{{contact_name}}`), guardrails, historial reciente acotado (`history_limit`), configuración de `primary_model` y `decision_model` (con claves descifradas en memoria) y `last_inbound_message_id`.
6. **Cerrar la transacción PostgreSQL antes de iniciar llamadas HTTP.**

### 6.3. Fase 2 — Generación (`primary_model_id`)
- Invocar `LLMDriver.ChatCompletion` con el historial de la conversación (mensajes `contact` como `user`, mensajes `agent` como `assistant`, ignorando `internal_note` y `system`) y el `system_prompt` interpolado.
- Registrar tokens (`primary_prompt_tokens`, `primary_completion_tokens`) y latencia (`primary_latency_ms`).
- Si falla o excede `timeout_ms` → aplicar fallback seguro (`HANDOFF_HUMAN`: `ai_paused = true`, `internal_note` sanitizada, `handoff_message` opcional, `ai_turn_logs.outcome = 'fallback_handoff'`).

### 6.4. Fase 3 — Supervisor JEV (`decision_model_id` / System 1)
Si `ai_profiles.jev_enabled == true`:
- Invocar `LLMDriver.ChatCompletion` usando `decision_model_id` con prompt de auditoría (`jev_rules` + historial reciente + borrador generado) exigiendo respuesta JSON estricta:
  ```json
  {
    "verdict": "APPROVE | CLARIFY | RETRY | HANDOFF_HUMAN",
    "reason": "motivo corto",
    "fused_message": "obligatorio solo en CLARIFY",
    "retry_feedback": "obligatorio solo en RETRY"
  }