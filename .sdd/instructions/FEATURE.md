---
protocol: FEATURE
mode_auto: true
run_unit: true
run_integration: true
run_ui: true
run_dod: true
code_context_lines: 200
---
## Current Objective
Implement tenant-isolated, seeded business knowledge with pgvector hybrid retrieval, asynchronous indexing, graceful lexical fallback, and additive AI pipeline telemetry without production frontend changes.

## Key Artifacts (to focus on)
- **Files**: compose.yaml, docker/postgres/init.sql, database/migrations/2024_01_01_000170_create_knowledge_base_and_rag_tables.go, database/migrations/migrations.go, models/knowledge_collection.go, models/knowledge_item.go, models/knowledge_chunk.go, models/ai_profile_knowledge_collection.go, models/ai_model.go, models/ai_turn_log.go, llm/driver.go, llm/types.go, llm/openai_compatible.go, services/knowledge_chunker.go, services/knowledge_retriever.go, services/ai_generation.go, services/ai_supervisor.go, services/ai_turn_persistence.go, jobs/index_knowledge_item_job.go, jobs/process_ai_turn_job.go, jobs/export_test.go, database/seeders/koiosoft_knowledge_seeder.go, database/seeders/data/koiosoft_snippets.json, database/seeders/seeders.go, .env.example, tests/feature/ai_migrations_test.go, tests/feature/ai_rls_test.go, tests/feature/composite_fk_rls_test.go, tests/feature/koiosoft_knowledge_seeder_test.go, resources/js/pages/Conversations/Index.pagination-errors.test.tsx
- **Classes/Interfaces**: KnowledgeCollection, KnowledgeItem, KnowledgeChunk, AIProfileKnowledgeCollection, LLMDriver, EmbedRequest, EmbedResponse, OpenAICompatibleDriver, KnowledgeRetrievalInput, RetrievedSnippet, RetrievedChunk, TurnLogRetrievedChunk, KnowledgeRetrievalResult, KnowledgeRetriever, PostgresHybridKnowledgeRetriever, IndexKnowledgeItemJob, PrimaryGenerationInput, JEVTurnInput, AITurnPersistenceInput, ProcessAITurnJob
- **Configuration**: AI_EMBEDDING_MODEL_SLUG, AI_PROVIDER_API_KEY, DATABASE_URL, DB_TEST_URL, app.current_tenant_id

## Task List

- TASK001 [ ] Enable pgvector in the PostgreSQL container image and database initialization. [ASSET: ./assets/TASK001_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK002 [ ] Implement and register the forward-only knowledge schema migration. [ASSET: ./assets/TASK002_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK003 [ ] Implement tenant-safe collection and knowledge-item models. [ASSET: ./assets/TASK003_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK004 [ ] Implement safe chunk and profile-to-collection bridge models. [ASSET: ./assets/TASK004_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK005 [ ] Extend existing AI model and immutable turn-log models additively. [ASSET: ./assets/TASK005_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK006 [ ] Add embedding request, response and driver contracts. [ASSET: ./assets/TASK006_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK007 [ ] Implement protected OpenAI-compatible embedding requests. [ASSET: ./assets/TASK007_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK008 [ ] Update any additional production LLMDriver implementations for the embedding contract. [CONTEXT_REQUIRED: Source inventory and paths for any LLMDriver implementations besides llm/openai_compatible.go were not supplied; identify whether any exist and name the affected files before execution, keeping this task within two files.] [ASSET: ./assets/TASK008_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK009 [ ] Implement deterministic knowledge chunking and content hashes. [ASSET: ./assets/TASK009_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK010 [ ] Implement retrieval contracts, redaction and a validated vector-literal helper in services/knowledge_retriever.go. [ASSET: ./assets/TASK010_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, database-and-models]
- TASK011 [ ] Implement tenant-scoped hybrid retrieval and lexical degradation in services/knowledge_retriever.go. [ASSET: ./assets/TASK011_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK012 [ ] Implement the stale-safe asynchronous knowledge indexing job. [ASSET: ./assets/TASK012_spec.md]
## SKILLS_REQUIRED: [queues-and-workflows, database-and-models, writing-laravel-go-apps]
- TASK013 [ ] Register the knowledge indexing job with the queue. [CONTEXT_REQUIRED: The source file containing jobs.All was not supplied; identify its exact path before implementation.] [ASSET: ./assets/TASK013_spec.md]
## SKILLS_REQUIRED: [queues-and-workflows, writing-laravel-go-apps]
- TASK014 [ ] Inject factual reference context into primary generation and reuse it during JEV retries. [ASSET: ./assets/TASK014_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK015 [ ] Persist retrieval telemetry while preserving token, latency and error invariants. [ASSET: ./assets/TASK015_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, database-and-models]
- TASK016 [ ] Invoke retrieval exactly once after Pre-Turn authorization in ProcessAITurnJob. [ASSET: ./assets/TASK016_spec.md]
## SKILLS_REQUIRED: [queues-and-workflows, writing-laravel-go-apps]
- TASK017 [ ] Implement embedded factual knowledge seeding with idempotent post-commit indexing. [CONTEXT_REQUIRED: The authoritative KOIOSOFT factual snippet contents and collection/item identifiers were not supplied; obtain approved source data rather than inventing business facts.] [ASSET: ./assets/TASK017_spec.md]
## SKILLS_REQUIRED: [database-and-models, queues-and-workflows, writing-laravel-go-apps]
- TASK018 [ ] Register the knowledge seeder and expose the non-secret embedding-model setting. [ASSET: ./assets/TASK018_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]

## End Task List

## Unit Test List

- UNIT001 [ ] In llm/types_test.go, verify EmbedRequest JSON excludes APIKey and ExtraHeaders and that fmt formatting and slog LogValue redact both fields.
- UNIT002 [ ] In llm/openai_compatible_test.go, use httptest.Server to verify POST /embeddings, batched inputs, model payload, response ordering by index, usage and latency mapping, count validation, and 1536-dimensional vectors. Update existing test-only LLMDriver fakes for the additive Embed method without network access.
- UNIT003 [ ] In llm/openai_compatible_test.go, reject empty vectors, wrong dimensions, count mismatch, NaN, Inf and zero norm; verify existing SSRF protections including all six reserved RFC 6890 ranges, reserved-header filtering, timeout ceiling, cancellation, non-success status handling, sanitized errors, and the 2 MiB response limit.
- UNIT004 [ ] In services/knowledge_chunker_test.go, verify deterministic chunk boundaries, approximate 900–1200-character sizes, approximately 150-character overlap, Unicode handling, short input, title-only input, and nonempty chunks for valid content. Verify stable hexadecimal hashes and changes for each hash input.
- UNIT005 [ ] In services/knowledge_retriever_test.go, verify nil-safe result formatting, credential and vector redaction, compact retrieved-chunk projections, validated vector literals, character-budget enforcement, per-collection limits and embedding token fallback from total_tokens.
- UNIT006 [ ] In services/ai_generation_test.go and services/ai_supervisor_test.go, verify nil and empty knowledge leave prompts unchanged, factual reference sections use the required tags and instruction, and JEV retry passes the exact same Knowledge pointer without retrieval.
- UNIT007 [ ] In services/ai_turn_persistence_test.go, verify exact telemetry projection, additive token and latency totals, preservation of primary total-only usage, fallback last_error on sent outcomes, fatal-error precedence, nil-safe inputs and the 500-rune sanitization cap.
- UNIT008 [ ] In model tests under models/, verify new model table names, UUID creation where applicable, safe JSON and LogValue behavior, absence of internal ids and vectors, additive AI model fields, and unchanged ErrAITurnLogImmutable update/delete rejection.
- UNIT009 [ ] In jobs/export_test.go, add WithKnowledgeRetriever(r services.KnowledgeRetriever) func() with save/restore semantics matching WithLLMRegistry, and use it in job tests to verify one retrieval call per authorized turn and no calls for every non-proceed Pre-Turn path.
- UNIT010 [ ] Run go build ./..., go vet ./..., make test, and env -i PATH="$PATH" HOME="$HOME" DATABASE_URL="$DB_TEST_URL" go test ./... -count=1 with offline fakes and httptest servers; require successful exits with no failures or skipped tests and never FlushDB on Redis DB 0.

## End Unit Test List

## Integration Test List

- INT001 [ ] Extend tests/feature/ai_migrations_test.go to apply the knowledge migration on a fresh PostgreSQL database and the existing head; verify all columns, defaults, checks, generated Spanish tsv, indexes, extension inheritance, and the privileged, preinstalled and unprivileged extension-guard paths.
- INT002 [ ] Extend tests/feature/ai_rls_test.go to assert 19 of 19 tenant tables have ENABLE and FORCE RLS, four explicit policies exist on every new table, krm_app retains all four false privilege flags and no CREATE in public, and public contains no SECURITY DEFINER functions.
- INT003 [ ] Extend tests/feature/composite_fk_rls_test.go under SET LOCAL ROLE krm_app to exercise all four tables, identity inserts without explicit ids, tenant visibility isolation, independent transactions producing SQLSTATE 23503 for each cross-tenant domain reference, all five composite knowledge foreign keys, no improper single-column domain foreign keys, and complete tenant deletion cascades.
- INT004 [ ] Add tests/feature/knowledge_indexing_test.go with real PostgreSQL and an offline embedding server to verify no open transaction during HTTP, always_include readiness at zero tokens, generated tsv and cast vector writes, atomic chunk replacement, invalid-model failure, retryable sanitized embedding failures, and stale hashes both before HTTP and after an in-flight content change.
- INT005 [ ] Add tests/feature/knowledge_retrieval_test.go using pgvector and Spanish tsvector fixtures for KOIOSOFT and DEMO Tenant. Verify cosine-plus-lexical RRF, pure lexical proper-noun hits such as Farma24 or SoliPlus, the 0.25 vector floor, deterministic ties, collection max_chunks, character budgets, ready/active filtering and strict tenant isolation.
- INT006 [ ] In tests/feature/knowledge_retrieval_test.go, verify one embedding request per distinct model, one request for collections sharing a model, no cross-model vector comparisons, safe NULL-model handling, an 8000 ms timeout ceiling, zero-token none/always_only paths, and lexical fallback on HTTP failure, timeout or invalid vectors without holding a transaction during HTTP.
- INT007 [ ] Add tests/feature/ai_knowledge_pipeline_test.go with offline driver and retriever injection to verify retrieval follows DecisionProceed, every specified Pre-Turn exit incurs zero embedding tokens, reference data reaches generation, JEV RETRY does not repeat embeddings, and exact sanitized retrieval telemetry reaches the immutable turn log.
- INT008 [ ] In tests/feature/ai_knowledge_pipeline_test.go, exercise embedding outage and timeout through the complete turn: preserve always_include plus lexical hits, send the response without forced handoff, persist lexical_fallback and sanitized last_error, and retain fatal primary/JEV diagnostics when generation also fails.
- INT009 [ ] Add tests/feature/koiosoft_knowledge_seeder_test.go following tests.New and laraveltest.Env conventions. Run the seeder twice to confirm no duplicates or re-queue of unchanged ready items, approved facts remain separate from behavior configuration, changed hashes queue work only after commit, and tenant FORCE RLS survives success and failure.
- INT010 [ ] Exercise registered queue resolution and processing for IndexKnowledgeItemJob using the actual jobs.All registry and offline embeddings; confirm serialized payloads resolve and retries preserve sanitized failure state.
- INT011 [ ] Extend the existing Go Inertia and Reverb contract tests to confirm inbox and conversation responses expose no internal ids, embeddings, provider keys or extra headers. The exact contract-test paths must be located in the repository because they were not supplied.

## End Integration Test List

## UI Test List

- UIT001 [ ] Use only npx vitest run with jsdom to exercise the existing Inboxes/Index.tsx regression tests, requiring clean rendering and zero console errors; locate the existing test file rather than changing production components.
- UIT002 [ ] Use only npx vitest run with jsdom to exercise Conversations/Index.tsx regression coverage, including existing pagination/error behavior, with zero console errors and no production changes under resources/js/**.
- UIT003 [ ] Run vp check on every new or edited TS/TSX test file and require zero errors and warnings. Do not expand scope to fix the eight pre-existing warnings in resources/js/pages/Conversations/Index.pagination-errors.test.tsx; report them separately if that unchanged file is included in npm run check.
- UIT004 [ ] Verify npm run types:check, npm run build, npm run build:ssr and npx vitest run exit successfully; report npm run check explicitly and distinguish the eight reserved pre-existing warnings. Do not use Playwright, Cypress or Puppeteer.

## End UI Test List

## Reviewer List

- TASK001:
    - ACK001 [ ] The configured image is pgvector/pgvector:pg18.
    - ACK002 [ ] Fresh initialization installs vector in krm_desk and template1.
    - ACK003 [ ] An ephemeral database created from template1 supports vector(1536).
    - ACK004 [ ] Existing PostgreSQL volumes are not silently destroyed or reused across incompatible major versions.
- TASK002:
    - ACK005 [ ] The migration applies on both a fresh database and the existing migration head without disabling FORCE RLS on existing tables.
    - ACK006 [ ] The schema has 19 tenant-scoped tables with ENABLE and FORCE RLS and 18 composite domain foreign keys.
    - ACK007 [ ] Each new table has four explicit tenant policies and working identity-sequence privileges for krm_app.
    - ACK008 [ ] The extension guard succeeds for a preinstalled extension and provides actionable failure for an unprivileged missing-extension case.
    - ACK009 [ ] Cross-tenant domain references fail and tenant deletion cascades cleanly.
- TASK003:
    - ACK010 [ ] Models map all required schema fields and use UUID public identities.
    - ACK011 [ ] Safe JSON and logging omit internal identifiers and secrets.
    - ACK012 [ ] Tenant scopes use supported Laravel for Go builder types.
- TASK004:
    - ACK013 [ ] Chunk and bridge fields match their tables without adding unsupported columns.
    - ACK014 [ ] Serialization and logging do not expose internal ids or embeddings.
    - ACK015 [ ] Tenant-scoped queries use model.Builder[T] or supported database query APIs.
- TASK005:
    - ACK016 [ ] Existing model callers remain compatible with additive fields.
    - ACK017 [ ] Turn logs remain append-only.
    - ACK018 [ ] Safe telemetry serialization contains only the permitted retrieved-chunk summary fields.
    - ACK019 [ ] Existing identifier and credential redaction remains intact.
- TASK006:
    - ACK020 [ ] The driver interface exposes the exact embedding method contract.
    - ACK021 [ ] Embedding request and response fields match the required types and JSON tags.
    - ACK022 [ ] Formatting and structured logging never expose API keys or extra headers.
- TASK007:
    - ACK023 [ ] Batch inputs produce correctly ordered embedding vectors.
    - ACK024 [ ] Malformed vector count, dimensions or numeric values produce sanitized errors.
    - ACK025 [ ] Timeout, destination, header and response-size protections match ChatCompletion.
    - ACK026 [ ] No provider key, reserved header value or raw error payload leaks.
- TASK008:
    - ACK027 [ ] Every production implementation still satisfies LLMDriver.
    - ACK028 [ ] Existing chat behavior is unchanged.
    - ACK029 [ ] The concrete implementation file scope is recorded and does not exceed two files.
- TASK009:
    - ACK030 [ ] Repeated calls with identical input return identical chunks and hashes.
    - ACK031 [ ] Chunking respects character boundaries and the requested approximate size and overlap.
    - ACK032 [ ] Changes to title, content or injection mode change the content hash.
    - ACK033 [ ] Valid input never produces an empty chunk list or empty chunks.
- TASK010:
    - ACK034 [ ] The retrieval interface and result types match the required additive contracts.
    - ACK035 [ ] Retrieved-chunk telemetry contains no full content or internal ids.
    - ACK036 [ ] Logging and formatting do not expose vectors, credentials or header values.
    - ACK037 [ ] The vector helper rejects invalid vectors before SQL execution.
- TASK011:
    - ACK038 [ ] No embedding HTTP request runs inside a database transaction.
    - ACK039 [ ] Shared embedding models produce one request per distinct model rather than one per collection.
    - ACK040 [ ] Exact cosine and lexical ranks are fused with the specified formula and deterministic final ordering.
    - ACK041 [ ] Collection limits, content budgets and tenant isolation apply in both retrieval paths.
    - ACK042 [ ] Embedding failures return useful lexical fallback without becoming fatal turn errors.
    - ACK043 [ ] No HNSW index or cross-model vector comparison is introduced.
- TASK012:
    - ACK044 [ ] Stale jobs do not invoke unnecessary embedding calls or overwrite newer content.
    - ACK045 [ ] always_include reaches ready without any embedding call.
    - ACK046 [ ] Successful on_demand indexing atomically replaces chunks and generates searchable Spanish tsv values.
    - ACK047 [ ] Embedding failures persist sanitized failure state and return retryable sanitized errors.
    - ACK048 [ ] HTTP executes with no open transaction.
- TASK013:
    - ACK049 [ ] A serialized IndexKnowledgeItemJob resolves through the normal worker registry.
    - ACK050 [ ] Existing job registrations remain unchanged.
- TASK014:
    - ACK051 [ ] Nil or empty knowledge leaves the existing prompt unchanged.
    - ACK052 [ ] Nonempty knowledge uses the required reference_data, core_business_facts and relevant_snippets tags.
    - ACK053 [ ] JEV retry receives the same Knowledge pointer and makes no additional retrieval call.
    - ACK054 [ ] Existing callers remain nil-safe and source-compatible.
- TASK015:
    - ACK055 [ ] Persisted telemetry exactly matches retrieval results and includes no raw vectors or full snippet content.
    - ACK056 [ ] Token totals retain provider-only totals and include embedding usage once.
    - ACK057 [ ] Latency totals include both requested retrieval contributions once.
    - ACK058 [ ] Successful lexical-fallback turns retain sanitized diagnostics.
    - ACK059 [ ] Fatal generation or supervision diagnostics are not lost.
- TASK016:
    - ACK060 [ ] Authorized turns invoke retrieval once outside transactions.
    - ACK061 [ ] Every non-proceed Pre-Turn path makes no retrieval or embedding call.
    - ACK062 [ ] Primary generation, supervision and persistence receive the identical Knowledge pointer.
    - ACK063 [ ] Lexical fallback does not force handoff or abort otherwise successful turns.
- TASK017:
    - ACK064 [ ] Two consecutive runs produce no duplicate model, collection, bridge link or knowledge item.
    - ACK065 [ ] Unchanged ready items are not re-queued.
    - ACK066 [ ] Changed items receive jobs carrying the expected content hash after commit.
    - ACK067 [ ] Tenant FORCE RLS is restored on success and failure.
    - ACK068 [ ] Only approved factual content is seeded; behavior and scoring configuration is unchanged.
- TASK018:
    - ACK069 [ ] make seed SEEDER=koiosoft-knowledge resolves the seeder.
    - ACK070 [ ] .env.example includes the exact embedding-model default.
    - ACK071 [ ] No API keys or other secrets are introduced.

## End Reviewer List
