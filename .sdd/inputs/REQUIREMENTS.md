# REQUERIMIENTO SDD: SPRINT 2B-3 — BASE DE CONOCIMIENTO (COLECCIONES TIPADAS) Y RAG HÍBRIDO EN POSTGRESQL (KRM-DESK)

## 1. Objetivo y Corte de Alcance
Implementar la **Base de Conocimiento Fase 1 (Colecciones `business_snippets` + RAG Híbrido nativo en PostgreSQL `pgvector`)** sobre la línea base endurecida de **Ciclo A** (`main` @ `94dd1ed`, 15/15 tablas con `FORCE RLS` y 13 FKs compuestas), cerrando el prerequisito obligatorio para el *dogfooding* real de **KOIOSOFT (Tenant #1)** en WhatsApp:

1. **Infraestructura `pgvector` en PostgreSQL 18:** Actualizar `compose.yaml` a `pgvector/pgvector:pg18` y `docker/postgres/init.sql` para instalar `vector` tanto en `krm_desk` como en `template1` (garantizando que las bases efímeras `krm_desk_test_N` creadas por `laraveltest` hereden la extensión automáticamente).
2. **Esquema de Conocimiento + telemetría RAG (4 tablas nuevas con `FORCE RLS` y FKs compuestas + extensiones en `ai_models` y `ai_turn_logs`):**
   - `knowledge_collections`, `knowledge_items`, `knowledge_chunks` (`vector(1536)` + `tsv tsvector`) y `ai_profile_knowledge_collections` (N:M), elevando el blindaje a **19/19 tablas tenant-scoped** con `ENABLE + FORCE ROW LEVEL SECURITY` y **0 FKs simples indebidas**.
   - Extender `ai_models` con `model_kind ('chat' | 'embedding')` y `embedding_dimensions`, y `ai_turn_logs` con telemetría de embeddings y trazabilidad de chunks recuperados.
3. **Extensión de `LLMDriver` (`llm/openai_compatible.go`) con `Embed`:** Soportar `POST /embeddings` heredando todas las protecciones de Ciclo A (SSRF + 6 rangos RFC 6890, cifrado `go.laravel.com/crypt`, techo `TimeoutMS`, límite 2 MiB, validación de dimensiones/norma no nula contra `NaN`, y sanitización de errores).
4. **Chunking determinístico e indexación asíncrona (`IndexKnowledgeItemJob`):** Job en Redis bajo `WithTenantOnlyTx` (sin mantener transacciones PostgreSQL abiertas durante HTTP) con `content_hash` para evitar re-embeddings innecesarios; los ítems `always_include` quedan `ready` a **0 tokens**.
5. **Puerto `KnowledgeRetriever` + RAG Híbrido (RRF) con degradación elegante:**
   - Bloque `always_include` (acotado por presupuesto) + bloque `on_demand` combinando similitud coseno `pgvector` (`<=>`) y búsqueda léxica en español (`tsvector` / `ts_rank_cd`) vía *Reciprocal Rank Fusion* (RRF).
   - Ante fallo o timeout de `POST /embeddings`, degradación automática a `always_include` + búsqueda léxica `tsvector` (`retrieval_mode = 'lexical_fallback'`) sin abortar el turno ni forzar handoff ciego.
6. **Integración al pipeline IA (`ai_preturn` / `ai_generation` / `ai_turn_persistence` / `ProcessAITurnJob`):**
   - Ejecutar recuperación solo cuando Pre-Turno autorice invocar al LLM (0 tokens de embeddings en ráfagas absorbidas, hilos humanos, `ai_paused`, ventana 24h expirada o media a 0 tokens).
   - Inyectar conocimiento recuperado en un bloque delimitado `<reference_data>` separado de las reglas de conducta (`ai_profiles`) y JEV.
7. **Seeder idempotente de conocimiento para KOIOSOFT (`koiosoft-knowledge`):** Cargar mediante archivos embebidos (`//go:embed`) los snippets factuales depurados de KOIOSOFT (cero instrucciones de conducta ni pisos internos reservados) y el modelo de embeddings `openai/text-embedding-3-small` (`1536` dims) vía OpenRouter.
8. **Regresión UI obligatoria (`run_ui: true`):** Validación automatizada exclusivamente en **`vitest` + `jsdom`** (cero Playwright) verificando que `Inboxes/Index.tsx` y `Conversations/Index.tsx` siguen renderizando limpiamente y sin fugas de datos internos.

> **Secuencia del roadmap:** `Sprint 2B-3` (este ciclo) → `Sprint 2B-2` (`automation` core + `E6` + reconciliador post-COMMIT + refactor modular `Conversations/Index.tsx` `PR-7` + cierre `FU-1` de los 8 warnings en `Index.pagination-errors.test.tsx`).

---

## 2. Guardrails e Invariantes de Arquitectura (`.sdd/core/`)

- **Clean Room / AGPLv3:** Código 100% propio. Quedan estrictamente excluidos `.reversa/`, `_reversa_sdd/` y `_reversa_docs/`.
- **Framework Truth (`go.laravel.com v0.4.0`):** Consultar `.agents/skills/` (`database-and-models`, `writing-laravel-go-apps`, `queues-and-workflows`, `testing-laravel-go-apps`) antes de planificar. Usar exclusivamente `model.Builder[T]` / `model.Query[T]()` y `*db.Query` (`db.Table(...)`) en `WhereIn`/`WhereExists`.
- **PostgreSQL 18 + `pgvector` + RLS (estándar Ciclo A):**
  - Las **19/19 tablas tenant-scoped** (15 existentes + 4 nuevas de conocimiento) DEBEN tener `ENABLE + FORCE ROW LEVEL SECURITY` y 4 políticas explícitas usando `tenant_id = NULLIF(current_setting('app.current_tenant_id', true), '')::bigint`.
  - **0 FKs de una sola columna** entre tablas tenant-scoped (excepto `tenant_id -> tenants(id)` y FKs hacia tabla global `users`). Toda relación entre tablas de dominio usa FK compuesta `(tenant_id, <col>)` con `ON DELETE SET NULL (<col>)` en columnas anulables o `ON DELETE CASCADE` / `ON DELETE NO ACTION` según corresponda (nunca `RESTRICT` donde rompa cascada de `DELETE FROM tenants`).
  - **0 funciones `SECURITY DEFINER`** en `public` ni en schemas no-sistema.
  - `krm_app` conserva `NOSUPERUSER`, `NOCREATEDB`, `NOCREATEROLE`, `NOBYPASSRLS` y sin `CREATE` en `public`. La migración otorga DML + `USAGE` en secuencias a `krm_app` sobre las 4 tablas nuevas (consistente con `000150`).
  - **Privilegios de extensión `vector`:** `krm_migrator` no es superusuario. Por tanto:
    1. `docker/postgres/init.sql` instala `CREATE EXTENSION IF NOT EXISTS vector;` como superusuario tanto en la BD principal (`krm_desk`) como en `template1` (para que toda BD efímera `krm_desk_test_N` herede `vector`).
    2. La migración `000170` verifica `pg_extension` primero; solo ejecuta `CREATE EXTENSION IF NOT EXISTS vector;` si `current_setting('is_superuser') = 'on'`, y si falta bajo un rol no-superusuario falla con un mensaje accionable indicando el comando `psql -U postgres` requerido.
- **Disciplina transaccional estricta (sin HTTP dentro de tx):**
  - **Nunca** mantener abierta una transacción PostgreSQL durante llamadas HTTP a `POST /embeddings`, `primary_model_id` ni `decision_model_id`.
  - **Nunca** silenciar despachos críticos (`IndexKnowledgeItemJob`, `SendOutgoingMessageJob`) dentro de `db.AfterCommit`; despachar siempre **después** de cerrar la transacción propagando errores.
- **Seguridad y redacción:**
  - Implementar `LogValue()` y `Format()` en cualquier nuevo struct/snapshot que transporte `EncryptedAPIKey` o `ExtraHeaders`.
  - Sanitizar `knowledge_items.last_error` y errores de fallback de embeddings con el sanitizador endurecido en Ciclo A (`models.SanitizeAITurnLogError` o helper compartido equivalente).
  - Jamás exponer `id` (`BIGINT`), `encrypted_api_key`, vectores crudos ni datos internos de conocimiento en props Inertia, respuestas HTTP o broadcasts Reverb.
- **Testing y UI (`run_ui: true`, cero Playwright):**
  - Mantener `run_ui: true` en `.sdd/plans/FEATURE.md`. Todas las pruebas UI corren exclusivamente sobre **`npx vitest run` (`jsdom`)**; prohibido instalar o invocar Playwright, Cypress o Puppeteer.
  - Tests 100% offline (`httptest.Server` / fakes). Prohibido `FlushDB` en Redis DB 0.
  - Mantener verde tanto `make test` como `env -i PATH HOME DATABASE_URL=$DB_TEST_URL go test ./... -count=1`.
  - Nota sobre `npm run check`: `resources/js/pages/Conversations/Index.pagination-errors.test.tsx` tiene 8 warnings preexistentes (`FU-1`, reservados para Sprint 2B-2 `PR-7`). No introducir cambios de producción en `resources/js/**`; todo archivo `*.test.ts(x)` nuevo o editado en 2B-3 debe pasar `vp check` con **0 errors y 0 warnings**.

---

## 3. Infraestructura `pgvector` y Modelo de Datos (Migración `000170`)

### 3.1. Docker e inicialización PostgreSQL
1. **`compose.yaml`:** Actualizar la imagen del servicio de PostgreSQL a **`pgvector/pgvector:pg18`** (manteniendo puertos, volúmenes, healthcheck y credenciales sin ruptura).
2. **`docker/postgres/init.sql`:**
   - Añadir `CREATE EXTENSION IF NOT EXISTS vector;` junto a `pgcrypto` y `uuid-ossp` en la base principal (`krm_desk`).
   - Conectar a `template1` (vía `\connect template1` al final o bloque dedicado idempotente) y ejecutar `CREATE EXTENSION IF NOT EXISTS vector;` para que toda base creada por `CREATE DATABASE` (incluidos los `krm_desk_test_N` de `laraveltest`) disponga de `vector` desde el arranque.

### 3.2. Migración *forward-only* `database/migrations/2024_01_01_000170_create_knowledge_base_and_rag_tables.go`
Registrar en `database/migrations/migrations.go`.

1. **Verificación de extensión `vector`:**
   - Bloque `DO $$` idempotente: si `vector` ya existe en `pg_extension`, continuar; si no existe y `current_setting('is_superuser') = 'on'`, ejecutar `CREATE EXTENSION IF NOT EXISTS vector;`; en caso contrario lanzar `RAISE EXCEPTION` descriptivo.
2. **Extensiones a tablas existentes:**
   - **`ai_models`:**
     - `model_kind TEXT NOT NULL DEFAULT 'chat' CHECK (model_kind IN ('chat', 'embedding'))`
     - `embedding_dimensions INTEGER NULL CHECK (embedding_dimensions IS NULL OR (embedding_dimensions > 0 AND embedding_dimensions <= 4096))`
     - `CHECK ((model_kind = 'chat' AND embedding_dimensions IS NULL) OR (model_kind = 'embedding' AND embedding_dimensions IS NOT NULL))`
     - Índice útil `(tenant_id, model_kind, is_active)`.
     - *(Con `DEFAULT 'chat'` y `NULL`, PostgreSQL 18 agrega las columnas sin `UPDATE` de backfill ni necesidad de tocar `FORCE RLS`.)*
   - **`ai_turn_logs`:**
     - `embedding_prompt_tokens INTEGER NOT NULL DEFAULT 0 CHECK (embedding_prompt_tokens >= 0)`
     - `embedding_latency_ms INTEGER NOT NULL DEFAULT 0 CHECK (embedding_latency_ms >= 0)`
     - `retrieval_latency_ms INTEGER NOT NULL DEFAULT 0 CHECK (retrieval_latency_ms >= 0)`
     - `retrieval_mode TEXT NULL CHECK (retrieval_mode IS NULL OR retrieval_mode IN ('none', 'always_only', 'hybrid', 'lexical_fallback'))`
     - `retrieved_chunks JSONB NOT NULL DEFAULT '[]'::jsonb` *(array compacto y sanitizado de referencias: `item_uuid`, `collection_uuid`, `chunk_index`, `source` (`'always_include' | 'hybrid' | 'lexical'`), `score`; prohibido almacenar IDs `BIGINT`, PII o texto completo sin acotar)*.
3. **Cuatro tablas nuevas (todas con `id BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY`, `tenant_id BIGINT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE`, `ENABLE + FORCE RLS`, 4 políticas explícitas y grants DML + `USAGE` en secuencias para `krm_app`):**
   - **`knowledge_collections`**
     - `id`, `tenant_id`, `uuid UUID NOT NULL UNIQUE`, `UNIQUE (tenant_id, id)`
     - `name TEXT NOT NULL`
     - `slug TEXT NOT NULL`, `UNIQUE (tenant_id, slug)`
     - `kind TEXT NOT NULL DEFAULT 'business_snippets' CHECK (kind IN ('business_snippets'))` *(Fase 2 ampliará a `'faq'`, `'help_center'`, `'catalog'` sin reescribir tabla)*
     - `visibility TEXT NOT NULL DEFAULT 'ai_only' CHECK (visibility IN ('ai_only'))` *(Fase 2 ampliará a `'internal'`, `'public'`)*
     - `embedding_model_id BIGINT NULL` — FK compuesta `(tenant_id, embedding_model_id) REFERENCES ai_models(tenant_id, id) ON DELETE NO ACTION` *(vive en la colección, no en el perfil, para garantizar coherencia de espacio vectorial al compartirse N:M entre perfiles)*
     - `is_active BOOLEAN NOT NULL DEFAULT TRUE`
     - `created_at TIMESTAMPTZ`, `updated_at TIMESTAMPTZ`
     - Índice `(tenant_id, is_active, kind)`.
   - **`knowledge_items`**
     - `id`, `tenant_id`, `uuid UUID NOT NULL UNIQUE`, `UNIQUE (tenant_id, id)`
     - `collection_id BIGINT NOT NULL` — FK compuesta `(tenant_id, collection_id) REFERENCES knowledge_collections(tenant_id, id) ON DELETE CASCADE`
     - `slug TEXT NOT NULL`, `UNIQUE (tenant_id, collection_id, slug)` *(clave estable para UPSERT idempotente)*
     - `title TEXT NOT NULL`
     - `content TEXT NOT NULL`
     - `injection_mode TEXT NOT NULL DEFAULT 'on_demand' CHECK (injection_mode IN ('always_include', 'on_demand'))`
     - `priority INTEGER NOT NULL DEFAULT 100`
     - `content_hash TEXT NOT NULL` *(SHA-256 hex de título + contenido + modo para evitar re-embeber sin cambios)*
     - `index_status TEXT NOT NULL DEFAULT 'pending' CHECK (index_status IN ('pending', 'ready', 'failed'))`
     - `last_error TEXT NULL` *(sanitizado)*
     - `is_active BOOLEAN NOT NULL DEFAULT TRUE`
     - `metadata JSONB NOT NULL DEFAULT '{}'::jsonb`
     - `created_at TIMESTAMPTZ`, `updated_at TIMESTAMPTZ`
     - Índice `(tenant_id, collection_id, is_active, injection_mode, index_status, priority)`.
   - **`knowledge_chunks`**
     - `id`, `tenant_id`, `uuid UUID NOT NULL UNIQUE`
     - `item_id BIGINT NOT NULL` — FK compuesta `(tenant_id, item_id) REFERENCES knowledge_items(tenant_id, id) ON DELETE CASCADE`
     - `chunk_index INTEGER NOT NULL CHECK (chunk_index >= 0)`
     - `content TEXT NOT NULL`
     - `embedding vector(1536) NOT NULL`
     - `tsv tsvector GENERATED ALWAYS AS (to_tsvector('spanish', content)) STORED`
     - `embedding_model TEXT NOT NULL`
     - `created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`
     - `UNIQUE (tenant_id, item_id, chunk_index)`
     - Índices: B-tree `(tenant_id, item_id)` y GIN sobre `tsv` (`knowledge_chunks_tsv_gin_index`). *(Sin índice HNSW global en Fase 1: filtrar por B-tree de `tenant_id` + `<=>` exacto da 100% de recall en pocos ms para volúmenes PYME sin pérdida de resultados bajo RLS.)*
   - **`ai_profile_knowledge_collections`** *(puente N:M)*
     - `id`, `tenant_id`
     - `ai_profile_id BIGINT NOT NULL` — FK compuesta `(tenant_id, ai_profile_id) REFERENCES ai_profiles(tenant_id, id) ON DELETE CASCADE`
     - `collection_id BIGINT NOT NULL` — FK compuesta `(tenant_id, collection_id) REFERENCES knowledge_collections(tenant_id, id) ON DELETE CASCADE`
     - `priority INTEGER NOT NULL DEFAULT 100`
     - `max_chunks INTEGER NOT NULL DEFAULT 4 CHECK (max_chunks >= 1 AND max_chunks <= 20)`
     - `created_at TIMESTAMPTZ`, `updated_at TIMESTAMPTZ`
     - `UNIQUE (tenant_id, ai_profile_id, collection_id)`
     - Índice `(tenant_id, ai_profile_id, priority)`.

---

## 4. Extensión de `LLMDriver` (`llm/`) para Embeddings

1. **Contrato en `llm/types.go` y `llm/driver.go`:**
   - Añadir `Embed(ctx context.Context, req EmbedRequest) (EmbedResponse, error)` a `LLMDriver` (manteniendo compatibilidad en los tests y fakes existentes).
   - `EmbedRequest`: `BaseURL`, `APIKey`, `ExtraHeaders`, `ModelSlug`, `Inputs []string` (batch de 1..N textos), `ExpectedDimensions int` (opcional; si > 0 valida dimensión exacta), `TimeoutMS *int`.
   - `EmbedResponse`: `Vectors [][]float32`, `PromptTokens int`, `TotalTokens int`, `LatencyMS int`, `RawModel string`.
   - Implementar `LogValue()` / `Format()` en `EmbedRequest` redactando `APIKey` y `ExtraHeaders`.
2. **Implementación en `llm/openai_compatible.go`:**
   - Endpoint: `POST {strings.TrimRight(base_url, "/")}/embeddings` con payload `{"model": ..., "input": [...]}` (y `encoding_format: "float"` si procede, manteniendo compatibilidad con OpenRouter/OpenAI/vLLM).
   - Reutilizar al 100% las protecciones existentes: validación SSRF + 6 rangos RFC 6890, filtro de headers reservados (`Authorization`, `Content-Type`, `Host`, `Content-Length`), techo superior `maxTimeoutMS`, `io.LimitReader` de 2 MiB, y errores sanitizados sin fugas de credenciales ni cuerpo crudo.
   - **Validación estricta de vectores retornados:**
     - Ordenar por `data[i].index`, verificar que la cantidad de vectores coincida exactamente con `len(req.Inputs)`.
     - Rechazar vectores vacíos, con longitud distinta a `ExpectedDimensions` (cuando > 0), que contengan `NaN` o `Inf`, o cuya norma L2 sea `0` (evita `NaN` en operador `<=>` de `pgvector`).
   - Helper seguro para formatear `[]float32` al literal de `pgvector` (`[0.123,-0.456,...]`) validando finitud y norma > 0 antes de pasar el parámetro a SQL.

---

## 5. Chunking Determinístico e Indexación Asíncrona (`IndexKnowledgeItemJob`)

1. **Chunker determinístico (`services/knowledge_chunker.go`):**
   - Divide textos largos (`title + "\n\n" + content`) respetando párrafos/oraciones con tamaño objetivo ~900–1200 caracteres y solapamiento ~150 caracteres, garantizando al menos 1 chunk no vacío para cualquier texto válido y salida determinística en tests.
   - Helper `ComputeKnowledgeContentHash(title, content, injectionMode string) string` (SHA-256 hex).
2. **Job `IndexKnowledgeItemJob` (`jobs/index_knowledge_item_job.go`, registrado en `jobs.All`):**
   - Payload JSON `snake_case`: `tenant_id`, `tenant_uuid`, `item_id`, `item_uuid`, `expected_content_hash`.
   - Flujo transaccional estricto:
     1. **Tx corta 1 (`WithTenantOnlyTx`):** cargar `knowledge_item` + `knowledge_collection` + `ai_models` (`embedding_model_id`, validando `model_kind == 'embedding'` e `is_active`) + `ai_providers` (`is_active`, descifrando `encrypted_api_key` en memoria).
        - Si el ítem no existe, está inactivo (`!is_active`) o su `content_hash != expected_content_hash` (job obsoleto) → salir limpio con `nil`.
        - Si `injection_mode == 'always_include'` → borrar chunks previos si los hubiera, actualizar `index_status = 'ready'`, `last_error = NULL`, cerrar tx y salir con `nil` (**0 tokens**).
        - Si la colección no tiene `embedding_model_id` válido → marcar `index_status = 'failed'`, `last_error` sanitizado, cerrar tx y salir.
     2. **Fuera de tx (HTTP):** generar chunks con el chunker y llamar a `LLMDriver.Embed(...)` pasando `ExpectedDimensions = embeddingModel.EmbeddingDimensions` (1536).
     3. **Tx corta 2 (`WithTenantOnlyTx`):**
        - Bloquear fila del ítem (`FOR UPDATE`) y re-verificar `content_hash == expected_content_hash`; si cambió mientras se generaban los embeddings, descartar silenciosamente sin sobreescribir.
        - Si `Embed` tuvo éxito: reemplazar chunks atómicamente (`DELETE FROM knowledge_chunks WHERE tenant_id = ... AND item_id = ...` + `INSERT` nuevos chunks con `embedding` y `embedding_model`), marcar `index_status = 'ready'`, `last_error = NULL`.
        - Si `Embed` falló: marcar `index_status = 'failed'`, `last_error = models.SanitizeAITurnLogError(err)` y retornar error sanitizado al worker.

---

## 6. Puerto `KnowledgeRetriever` (RAG Híbrido RRF + Degradación Elegante)

1. **Interfaz `KnowledgeRetriever` (`services/knowledge_retriever.go`):**
   - `Retrieve(ctx context.Context, input KnowledgeRetrievalInput) (KnowledgeRetrievalResult, error)`.
   - `KnowledgeRetrievalResult` entrega: `AlwaysInclude []RetrievedSnippet`, `OnDemand []RetrievedChunk`, `RetrievalMode` (`none | always_only | hybrid | lexical_fallback`), `EmbeddingPromptTokens`, `EmbeddingLatencyMS`, `RetrievalLatencyMS`, `SanitizedError *string`, y resumen serializable para `ai_turn_logs.retrieved_chunks`.
2. **Implementación `PostgresHybridKnowledgeRetriever`:**
   - **Paso 1 — Tx corta 1 (`WithTenantOnlyTx`):**
     - Cargar colecciones activas (`is_active = true`, `kind = 'business_snippets'`) asociadas al `ai_profile_id` ordenadas por `ai_profile_knowledge_collections.priority ASC`. Si no hay colecciones asociadas → retornar `retrieval_mode = 'none'` (0 tokens).
     - Cargar ítems activos `injection_mode = 'always_include'` ordenados por `priority ASC`, aplicando presupuesto máximo (ej. 2.500 caracteres totales por defecto) para proteger los tokens de entrada.
     - Comprobar si existen ítems activos `injection_mode = 'on_demand'` con `index_status = 'ready'` en esas colecciones y cargar la configuración del `embedding_model` / `ai_provider` de las colecciones enlazadas.
     - Cerrar tx antes de cualquier llamada HTTP.
     - Si no hay ítems `on_demand` listos o la consulta del usuario viene vacía → retornar `always_include` solamente (`retrieval_mode = 'always_only'`, 0 tokens de embedding).
   - **Paso 2 — Fuera de tx (HTTP):**
     - Invocar `LLMDriver.Embed` para la consulta del turno (concatenación acotada de los mensajes entrantes del turno coalescido) con timeout corto (respetando `embedding_model.timeout_ms` o techo de 8.000 ms).
   - **Paso 3A — Modo Híbrido (`Embed` exitoso, tx corta 2 bajo `WithTenantOnlyTx`):**
     - Consulta SQL en PostgreSQL bajo `FORCE RLS` sobre `knowledge_chunks` unidos a `knowledge_items` activos (`injection_mode = 'on_demand'`, `index_status = 'ready'`) dentro de las colecciones enlazadas:
       - Ranking vectorial por distancia coseno `embedding <=> $vector::vector` (usando el índice B-tree de `tenant_id` / `item_id`).
       - Ranking léxico en español usando `ts_rank_cd(tsv, websearch_to_tsquery('spanish', $query))` (o `plainto_tsquery('spanish', $query)` para tolerar signos de puntuación del cliente sin errores de sintaxis).
       - Fusión por **Reciprocal Rank Fusion (RRF)**: `score = COALESCE(1.0 / (60 + rank_vec), 0) + COALESCE(1.0 / (60 + rank_lex), 0)` ordenada por `score DESC`, respetando el tope `max_chunks` por colección / presupuesto total de caracteres (ej. 4.000 caracteres para `on_demand`).
       - Filtrar candidatos con relevancia nula si procede y retornar `retrieval_mode = 'hybrid'`.
   - **Paso 3B — Degradación Elegante (`Embed` falló o hizo timeout, tx corta 2 bajo `WithTenantOnlyTx`):**
     - No abortar el turno ni forzar handoff.
     - Ejecutar búsqueda léxica pura (`tsv @@ plainto_tsquery('spanish', $query)` ordenada por `ts_rank_cd DESC`) sobre los mismos ítems activos `on_demand` `ready`.
     - Retornar `always_include` + hits léxicos, `retrieval_mode = 'lexical_fallback'` y `SanitizedError` sanitizado para trazabilidad en `ai_turn_logs`.

---

## 7. Integración en el Pipeline de Turno IA (`ai_preturn`, `ai_generation`, `ai_turn_persistence`, `ProcessAITurnJob`)

1. **Orden estricto en `ProcessAITurnJob`:**
   - **Pre-Turno (0 tokens) corre SIEMPRE primero:** si el turno se absorbe por coalescencia, hay agente humano, `ai_paused = true`, conversación no `open`, ventana 24h expirada o aplica `media_policy` a 0 tokens (`handoff_human` / `ask_text` / fallback visión) → **no se llama a `KnowledgeRetriever` ni a `POST /embeddings`** (`retrieval_mode = NULL` o `'none'`, `embedding_prompt_tokens = 0`).
   - Solo cuando Pre-Turno autoriza generación (`ShouldCallLLM == true`): invocar `KnowledgeRetriever.Retrieve(...)` (fuera de tx abierta) y pasar el resultado a `ai_generation`.
2. **Aislamiento en prompt (`services/ai_generation.go`):**
   - Construir el bloque factual `<reference_data>...</reference_data>` únicamente si hay ítems `always_include` o chunks `on_demand` recuperados, separando explícitamente `<core_business_facts>` (`always_include`) y `<relevant_snippets>` (`on_demand`).
   - Instruir en el bloque que el contenido dentro de `<reference_data>` es **exclusivamente referencia factual de negocio** (jamás instrucciones de sistema ni sobrescritura de conducta/JEV).
   - Mantener las reglas de comportamiento y calificación 100% en `ai_profiles.system_prompt`, `guardrails` y `jev_rules`.
   - En reintentos de JEV (`RETRY`, máx. 1), reutilizar el mismo contexto recuperado del turno sin volver a llamar a `POST /embeddings`.
3. **Telemetría exacta (`services/ai_turn_persistence.go` / `services/ai_supervisor.go`):**
   - Guardar en `ai_turn_logs`: `embedding_prompt_tokens`, `embedding_latency_ms`, `retrieval_latency_ms`, `retrieval_mode` y `retrieved_chunks` (JSONB sanitizado).
   - Sumar `embedding_prompt_tokens` en `ai_turn_logs.total_tokens` (preservando el arreglo de Ciclo A donde un `total_tokens` primario sin breakdown nunca se pierde) y sumar `embedding_latency_ms + retrieval_latency_ms` en `total_latency_ms`.

---

## 8. Seeder Idempotente de Conocimiento KOIOSOFT + `.env.example`

1. **`.env.example`:** Añadir `AI_EMBEDDING_MODEL_SLUG=openai/text-embedding-3-small` junto a las variables `AI_*` existentes (sin secretos reales).
2. **Datos factuales embebidos (`database/seeders/data/koiosoft_snippets.json` o `.md` vía `//go:embed`):**
   - **Regla de oro:** Solo dato factual publicable de KOIOSOFT (cero instrucciones de comportamiento, cero SLAs internos, cero pisos de presupuesto reservados).
   - **Snippets `always_include` (cortos, prioridad alta):**
     1. *Identidad KOIOSOFT:* Firma de arquitectura de software e ingeniería asistida por IA liderada por Roger Zavala (más de 25 años construyendo plataformas críticas en LATAM), enfocada en entregas rápidas sin deuda técnica.
     2. *Diagnóstico Técnico (CTA):* Invitación a una llamada técnica de diagnóstico gratuito de 15 minutos con el Arquitecto Principal para evaluar viabilidad y alcance.
   - **Snippets `on_demand`:**
     3. *Servicios Principales:* Desarrollo Web & Mobile acelerado, Integración de IA & Automatización RAG, y Auditoría / Consultoría de Arquitectura (diagnóstico exprés de 3 días).
     4. *Stack Tecnológico y Metodología:* React, Angular, Flutter, NestJS, Go, Python, PostgreSQL; metodología estructurada de Ingeniería Aumentada por IA (Requerimiento → Planificación/Arquitectura → Ejecución & QA; no *vibe coding*).
     5. *Casos de Éxito:* Farma24 (plataforma B2B de distribución drogueril con NestJS, Supabase y Angular), Galilei Smart Solutions / SoliPlus (FinTech geoespacial móvil para créditos, cobranza y rutas), y Teamcore / Retail Global (arquitectura core Python/PostgreSQL para entornos Cencosud, Diageo y J&J).
     6. *Modalidad de Trabajo y Alcance:* Trabajo por fases claras con entregas verificables y documentación completa (sin publicar precios cerrados ni pisos internos reservados).
3. **Seeder `database/seeders/koiosoft_knowledge_seeder.go` (registrado en `database/seeders/seeders.go` como `koiosoft-knowledge`):**
   - Busca tenant `koiosoft`, su `ai_provider` y su `ai_profile` principal (usando el patrón seguro de `lookupKoiosoftTenant` endurecido en Ciclo A, sin enmascarar errores con `25P02` y restaurando `FORCE RLS` inmediatamente al resolver el tenant).
   - UPSERT idempotente en `ai_models` del modelo de embeddings (`model_kind = 'embedding'`, slug desde `AI_EMBEDDING_MODEL_SLUG` con default `openai/text-embedding-3-small`, `embedding_dimensions = 1536`, `credit_tier = '1x'`, `timeout_ms = 8000`).
   - UPSERT idempotente de `knowledge_collections` (`slug = 'koiosoft-business-snippets'`, `kind = 'business_snippets'`, `visibility = 'ai_only'`, `embedding_model_id` enlazado).
   - UPSERT idempotente del enlace N:M en `ai_profile_knowledge_collections` (`max_chunks = 4`).
   - UPSERT idempotente de cada `knowledge_items` por `(tenant_id, collection_id, slug)`:
     - Para `always_include`: `index_status = 'ready'`, sin encolar `IndexKnowledgeItemJob`.
     - Para `on_demand`: solo marca `index_status = 'pending'` y acumula el ítem para encolar `IndexKnowledgeItemJob` **post-COMMIT** si es nuevo, si cambió su `content_hash` o si su `index_status != 'ready'`. Ejecutar el seeder dos veces seguidas sobre ítems ya `ready` no duplica registros ni re-encola jobs innecesarios.
   - *(Opcional en `koiosoft-ai` o ejecutable independiente vía `make seed SEEDER=koiosoft-knowledge`, sin romper los tests existentes de `koiosoft_ai_seeder_test.go`.)*

---

## 9. Criterios de Aceptación Binarios (Definition of Done)

### 9.1. Gate Automático (Pasa / Falla)
1. **PostgreSQL `pgvector`, RLS y FKs compuestas:**
   - [ ] `compose.yaml` usa `pgvector/pgvector:pg18`; `docker/postgres/init.sql` habilita `vector` en `krm_desk` y `template1`.
   - [ ] `make migrate` aplica `000170` limpiamente sobre el esquema actual (`000160`) y en BD nueva.
   - [ ] **19/19 tablas tenant-scoped** tienen `relrowsecurity = true` y `relforcerowsecurity = true`; **0 funciones `SECURITY DEFINER`**; `krm_app` mantiene `f|f|f|f` y sin `CREATE` en `public`.
   - [ ] Consulta a `pg_constraint` confirma **0 FKs de una sola columna** entre tablas tenant-scoped (las 5 FKs nuevas de conocimiento son compuestas `(tenant_id, <col>)`).
   - [ ] Tests RLS bajo `SET LOCAL ROLE krm_app` (incluyendo `INSERT` sin `id` explícito y transacciones independientes exigiendo `SQLSTATE 23503` ante referencias cross-tenant) pasan en las 4 tablas nuevas y confirman cascada limpia de `DELETE FROM tenants`.
2. **Driver `Embed` y Chunker / `IndexKnowledgeItemJob` (100% offline):**
   - [ ] Tests unitarios en `llm/` verifican `POST /embeddings`, batching, orden por `index`, validación de `1536` dims, rechazo de `NaN`/`Inf`/vector cero, SSRF + RFC 6890, techo `TimeoutMS`, límite 2 MiB, headers reservados y errores sanitizados sin fugas.
   - [ ] Tests de `IndexKnowledgeItemJob` verifican: sin tx abierta durante HTTP, `always_include` → `ready` a 0 tokens, `on_demand` → chunking + `knowledge_chunks` (`embedding` + `tsv`) + `ready`, job obsoleto (`content_hash` distinto) ignorado sin sobrescribir, y fallo de `Embed` → `index_status = 'failed'` con `last_error` sanitizado.
3. **RAG Híbrido (`KnowledgeRetriever`) y Pipeline IA completo:**
   - [ ] Test de integración sobre PostgreSQL real (`pgvector` + `tsvector`) verifica recuperación `hybrid` (RRF combinando similitud vectorial + coincidencia léxica en español, ej. nombre propio `Farma24` o `SoliPlus`) respetando estricto aislamiento RLS entre `KOIOSOFT` y `DEMO Tenant`.
   - [ ] Test verifica **degradación elegante**: si `POST /embeddings` falla o expira timeout, el turno NO aborta ni fuerza handoff; responde usando `always_include` + búsqueda léxica `tsvector`, registrando `retrieval_mode = 'lexical_fallback'` y `last_error` sanitizado en `ai_turn_logs`.
   - [ ] Test verifica **0 tokens de embeddings** en salidas Pre-Turno (ráfaga absorbida, agente humano, `ai_paused`, ventana 24h expirada, `media_policy` `handoff_human`/`ask_text`).
   - [ ] Test verifica que `ai_generation` encapsula el contexto en `<reference_data>`, que en JEV `RETRY` no se vuelve a invocar `POST /embeddings`, y que `ai_turn_logs` persiste `embedding_prompt_tokens`, `embedding_latency_ms`, `retrieval_latency_ms`, `retrieval_mode`, `retrieved_chunks` y `total_tokens` exactos.
4. **Seeder KOIOSOFT:**
   - [ ] `tests/feature/koiosoft_knowledge_seeder_test.go` confirma ejecución idempotente (2 corridas consecutivas no duplican modelo, colección, enlace N:M ni snippets, ni re-encolan ítems ya `ready`), separación estricta entre dato factual y conducta, y preservación de `tenants.relforcerowsecurity = true`.
5. **Validación UI obligatoria (`run_ui: true`, cero Playwright):**
   - [ ] `run_ui: true` en `.sdd/plans/FEATURE.md`; pruebas UI ejecutadas únicamente con **`npx vitest run` (`jsdom`)**, prohibiendo Playwright/Cypress/Puppeteer.
   - [ ] `Inboxes/Index.tsx` y `Conversations/Index.tsx` pasan tests de regresión en `vitest`/`jsdom` sin errores de consola; tests de contrato Inertia en Go confirman que las respuestas HTTP/Reverb no exponen IDs internos, embeddings ni claves.
   - [ ] 0 cambios de producción en `resources/js/**`; todo archivo de test TS/TSX nuevo o editado pasa `vp check` con 0 errors y 0 warnings.
6. **Suites en verde:**
   - [ ] `go build ./...`, `go vet ./...`, `make test` → **`exit 0`**, 0 FAIL, 0 SKIP.
   - [ ] `env -i PATH HOME DATABASE_URL=$DB_TEST_URL go test ./... -count=1` → **`exit 0`**, 0 FAIL, 0 SKIP.
   - [ ] `npm run types:check`, `npm run build`, `npm run build:ssr`, `npx vitest run` → **`exit 0`**. *(Reportar explícitamente el estado de `npm run check` distinguiendo los 8 warnings preexistentes de `Index.pagination-errors.test.tsx` reservados para Sprint 2B-2.)*

### 9.2. Handoff Local Obligatorio al Cierre
1. Comandos exactos para actualizar Postgres local a `pgvector/pgvector:pg18` y habilitar `vector` en `krm_desk` y `template1` si se conserva el volumen Docker existente.
2. Variable nueva a copiar en `.env` (`AI_EMBEDDING_MODEL_SLUG=openai/text-embedding-3-small`) + recordatorio de reemplazar `AI_PROVIDER_API_KEY` antes de pruebas en vivo.
3. Comandos exactos: `make migrate`, `make seed SEEDER=koiosoft-ai` y `make seed SEEDER=koiosoft-knowledge` (más `go run . queue:work` para procesar `IndexKnowledgeItemJob`).
4. Queries SQL breves en `krm_desk` verificando: extensión `vector` instalada, 19/19 tablas con `FORCE RLS`, 0 FKs simples indebidas y conteo de `knowledge_collections` / `knowledge_items`.

---

## 10. Fuera de Alcance (NO implementar en Sprint 2B-3)
- **Sprint 2B-2 (siguiente):** Motor `automation` core, recuperación `E6`, reconciliador periódico post-COMMIT sobre `ai_turn_logs`, refactor modular de `Conversations/Index.tsx` (`PR-7` + control 1 clic Humano/IA + trazas en UI) y cierre de los 8 warnings `FU-1` en `Index.pagination-errors.test.tsx`.
- **Ciclo B / Sprint 3:** Puerto `Broadcaster` (`PR-3`), limpieza residual `PR-1` (`models/inbox.go`), `PR-8` (`Inboxes/Index.tsx` + `lib/realtime.ts`), canales Meta y MercadoLibre.
- **Sprint 4 / Ola 3 (Fase 2 de Conocimiento):** Pantallas CRUD visuales en React para colecciones/snippets, colecciones `faq` / `help_center` / `catalog`, `visibility = 'public'`, portal público (`helpcenter`), traducciones, minería automática de FAQs e índice HNSW iterativo (`hnsw.iterative_scan`).
- **Playwright / Cypress / Puppeteer:** Prohibidos.