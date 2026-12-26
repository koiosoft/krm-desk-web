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
Implement tenant-isolated supervised AI turns for KRM-Desk WhatsApp dogfooding, including extensible LLM drivers, media safeguards, delayed coalescing, JEV supervision, telemetry, and an idempotent KOIOSOFT seeder.

## Key Artifacts (to focus on)
- **Files**: database/migrations/2024_01_01_000140_extend_agents_inboxes_conversations_for_ai.go, database/migrations/2024_01_01_000150_create_ai_tables.go, database/migrations/migrations.go, models/ai_provider.go, models/ai_model.go, models/ai_profile.go, models/agent_ai_config.go, models/ai_turn_log.go, models/inbox.go, models/conversation.go, llm/driver.go, llm/types.go, llm/ssrf.go, llm/openai_compatible.go, services/ai_turn_dispatcher.go, services/ai_media_ingestion.go, services/ai_preturn.go, services/ai_generation.go, services/ai_supervisor.go, services/ai_turn_persistence.go, jobs/process_ai_turn_job.go, database/seeders/koiosoft_ai_seeder.go, .env.example, llm/driver_test.go, llm/ssrf_test.go, llm/openai_compatible_test.go, services/ai_preturn_test.go, services/ai_supervisor_test.go, services/ai_media_ingestion_test.go, services/ai_turn_dispatcher_test.go, services/ai_generation_test.go, tests/feature/ai_rls_test.go, tests/feature/ai_migrations_test.go, tests/feature/ai_turn_pipeline_test.go, tests/feature/ai_coalescing_test.go, tests/feature/ai_ingestion_test.go, tests/feature/koiosoft_ai_seeder_test.go
- **Classes/Interfaces**: AIProvider, AIModel, AIProfile, AgentAIConfig, AITurnLog, LLMDriver, Registry, ChatRequest, ChatResponse, ProcessAITurnJob, ProcessIncomingMessageJob, DownloadWhatsAppMediaJob, SendOutgoingMessageJob
- **Configuration**: APP_KEY, APP_PREVIOUS_KEYS, AI_PROVIDER_NAME, AI_PROVIDER_BASE_URL, AI_PROVIDER_API_KEY, AI_PRIMARY_MODEL_SLUG, AI_DECISION_MODEL_SLUG, AI_HTTP_REFERER, AI_APP_TITLE, app.current_tenant_id, ai_providers.driver, ai_providers.base_url, ai_providers.extra_headers, ai_models.supports_vision, ai_models.timeout_ms, ai_profiles.media_policy, ai_profiles.coalesce_window_ms, ai_profiles.history_limit, ai_profiles.jev_enabled, ai_profiles.jev_fallback_action, inboxes.media_ingestion, inboxes.default_ai_agent_id

## Task List

- TASK001 [ ] Extend the existing tenant schema for AI anchors in database/migrations/2024_01_01_000140_extend_agents_inboxes_conversations_for_ai.go. [ASSET: ./assets/TASK001_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK002 [ ] Create and register the tenant-isolated AI schema in database/migrations/2024_01_01_000150_create_ai_tables.go and database/migrations/migrations.go. [CONTEXT_REQUIRED: Exact token and latency column names/types and unspecified field defaults/nullability were not supplied.] [ASSET: ./assets/TASK002_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK003 [ ] Implement provider and model persistence types in models/ai_provider.go and models/ai_model.go. [ASSET: ./assets/TASK003_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK004 [ ] Implement profile and agent configuration persistence types in models/ai_profile.go and models/agent_ai_config.go. [ASSET: ./assets/TASK004_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK005 [ ] Implement append-only turn telemetry in models/ai_turn_log.go. [CONTEXT_REQUIRED: Exact token and latency column names and types must match the finalized schema.] [ASSET: ./assets/TASK005_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK006 [ ] Expose AI anchors internally in models/inbox.go and models/conversation.go without changing public contracts. [ASSET: ./assets/TASK006_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK007 [ ] Define the extensible LLM contract and registry in llm/driver.go and llm/types.go. [ASSET: ./assets/TASK007_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK008 [ ] Implement production URL and destination safeguards in llm/ssrf.go. [CONTEXT_REQUIRED: Existing production-environment detection and test-only override conventions were not supplied.] [ASSET: ./assets/TASK008_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK009 [ ] Implement the OpenAI-compatible HTTP driver in llm/openai_compatible.go. [ASSET: ./assets/TASK009_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK010 [ ] Implement reusable delayed turn dispatch in services/ai_turn_dispatcher.go. [CONTEXT_REQUIRED: Effective agent/profile eligibility and overrides merge rules beyond the supplied schema were not specified.] [ASSET: ./assets/TASK010_spec.md]
## SKILLS_REQUIRED: [queues-and-workflows, database-and-models, writing-laravel-go-apps]
- TASK011 [ ] Implement Layer 1 WhatsApp media ingestion policy in services/ai_media_ingestion.go. [CONTEXT_REQUIRED: Existing attachment lifecycle APIs and exact store/ignore/reject side effects, including rejection messaging, were not supplied.] [ASSET: ./assets/TASK011_spec.md]
## SKILLS_REQUIRED: [database-and-models, queues-and-workflows, writing-laravel-go-apps]
- TASK012 [ ] Implement deterministic coalescing and Pre-Turn evaluation in services/ai_preturn.go (eligible only when status='open' and ai_paused=false; expired messaging_window_expires_at logs skipped_preturn at 0 tokens). [ASSET: ./assets/TASK012_spec.md]
## SKILLS_REQUIRED: [database-and-models, queues-and-workflows, writing-laravel-go-apps]
- TASK013 [ ] Implement primary-model generation in services/ai_generation.go. [ASSET: ./assets/TASK013_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK014 [ ] Implement strict JEV supervision and bounded retry decisions in services/ai_supervisor.go (max 1 regeneration, retry_count<=1; repeated RETRY, error, or timeout falls back to HANDOFF_HUMAN). [ASSET: ./assets/TASK014_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK015 [ ] Implement race-safe turn persistence in services/ai_turn_persistence.go (eligible only when status='open' and ai_paused=false). [ASSET: ./assets/TASK015_spec.md]
## SKILLS_REQUIRED: [database-and-models, queues-and-workflows, writing-laravel-go-apps]
- TASK016 [ ] Implement the AI turn orchestration job in jobs/process_ai_turn_job.go. [CONTEXT_REQUIRED: Existing tenant-context initialization, job dependency resolution, and outgoing broadcast conventions were not supplied.] [ASSET: ./assets/TASK016_spec.md]
## SKILLS_REQUIRED: [queues-and-workflows, database-and-models, writing-laravel-go-apps]
- TASK017 [ ] Register ProcessAITurnJob in jobs/jobs.go (jobs.All registry). [ASSET: ./assets/TASK017_spec.md]
## SKILLS_REQUIRED: [queues-and-workflows, writing-laravel-go-apps]
- TASK018 [ ] Wire WhatsApp inbound ingestion in jobs/process_incoming_message.go to media policy and post-commit AI dispatch. [CONTEXT_REQUIRED: Verify transaction ownership inside jobs/process_incoming_message.go and confirm handlers/webhook does not duplicate dispatch.] [ASSET: ./assets/TASK018_spec.md]
## SKILLS_REQUIRED: [queues-and-workflows, database-and-models, writing-laravel-go-apps]
- TASK019 [ ] Extend conversations.SimulateInbound under handlers/conversations/ with post-commit delayed AI dispatch. [ASSET: ./assets/TASK019_spec.md]
## SKILLS_REQUIRED: [queues-and-workflows, database-and-models, writing-laravel-go-apps]
- TASK020 [ ] Add attachment-ready and attachment-failed AI re-enqueueing (post-COMMIT) to jobs/download_whatsapp_media.go (DownloadWhatsAppMediaJob) when media_policy='analyze_with_ai' and supports_vision=true; failed downloads trigger 0-token attachment_failed_fallback in Pre-Turn. [ASSET: ./assets/TASK020_spec.md]
## SKILLS_REQUIRED: [queues-and-workflows, database-and-models, writing-laravel-go-apps]
- TASK021 [ ] Implement the idempotent KOIOSOFT AI seeder in database/seeders/koiosoft_ai_seeder.go (lookup tenants.slug='koiosoft', AI agent display_name='Sofía' kind='ai', active WhatsApp inbox; set app.current_tenant_id inside tx for FORCE RLS; use AI_PROVIDER_* env vars). [ASSET: ./assets/TASK021_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK022 [ ] Wire the optional AI seeder configuration into database/seeders/seeders.go and .env.example using AI_PROVIDER_NAME, AI_PROVIDER_BASE_URL, AI_PROVIDER_API_KEY, AI_PRIMARY_MODEL_SLUG, AI_DECISION_MODEL_SLUG, AI_HTTP_REFERER, and AI_APP_TITLE. [ASSET: ./assets/TASK022_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]

## End Task List

## Unit Test List

- UNIT001 [ ] In llm/driver_test.go, verify registry resolution, injectable clients, typed unknown-driver errors, and independent primary/decision driver use.
- UNIT002 [ ] In llm/ssrf_test.go, verify production rejection of non-HTTPS URLs and private, loopback, and link-local literal/resolved destinations, including redirect bypass attempts; verify httptest.Server access requires the explicit test-only override.
- UNIT003 [ ] In llm/openai_compatible_test.go, use httptest.Server and an injected client to verify completion payloads, vision content, model settings, usage parsing, allowed extra headers, and filtering or rejection of Authorization, Content-Type, Host, and Content-Length.
- UNIT004 [ ] In llm/openai_compatible_test.go, verify timeout_ms, caller cancellation, the 2 MiB response limit, invalid JSON, 401/403, 429, and upstream 5xx classifications; assert errors contain no echoed response body or credential.
- UNIT005 [ ] In services/ai_media_ingestion_test.go, verify the agreed store/ignore/reject attachment actions independently of profile media policy and confirm ignored/rejected media cannot enter the normal download branch.
- UNIT006 [ ] In services/ai_turn_dispatcher_test.go, fake the queue and clock to verify effective delay, all payload fields, date.Now(ctx)-based EnqueuedAt, ineligible configuration handling, and propagation of queue failures.
- UNIT007 [ ] In services/ai_preturn_test.go, use a fake driver and client.TravelTo-compatible clock to verify zero-token handoff_human, zero-token ask_text, vision-disabled analysis fallback, and readiness waiting only for supported analyze_with_ai.
- UNIT008 [ ] In services/ai_preturn_test.go, verify coalescing comparisons against trigger ID/timestamp, history_limit handling, paused/ineligible decisions, and that snapshot evaluation never invokes an LLM.
- UNIT009 [ ] In services/ai_generation_test.go, use fake drivers to verify primary-model selection, prompt/history/media mapping, retry-feedback propagation, usage/latency collection, and sanitized failures without real HTTP.
- UNIT010 [ ] In services/ai_supervisor_test.go, verify APPROVE, CLARIFY with fused_message, RETRY with retry_feedback, HANDOFF_HUMAN, required-field failures, unknown verdicts, malformed JSON, and the one-regeneration ceiling.
- UNIT011 [ ] In services/ai_supervisor_test.go, verify JEV-disabled bypass and both configured fallback actions on timeout/provider/JSON failures; assert sanitized reasons and decision usage.

## End Unit Test List

## Integration Test List

- INT001 [ ] In tests/feature/ai_migrations_test.go, apply both registered migrations forward-only to a disposable database containing preexisting channel records; verify meta→ignore, livechat→reject, other→store, restored FORCE RLS, unchanged agents_tenant_user_foreign, defaults, checks, indexes, and foreign-key actions.
- INT002 [ ] In tests/feature/ai_rls_test.go, execute SET LOCAL ROLE krm_app with per-transaction tenant settings and verify SELECT, INSERT without explicit id, UPDATE, and DELETE isolation across all five new tables, including absent/empty tenant context and cross-tenant composite references.
- INT003 [ ] In tests/feature/ai_ingestion_test.go, exercise WhatsApp ingestion and POST /conversations/{uuid}/simulate-inbound with fake queues; verify dispatch occurs only after commit, rollback dispatches nothing, coalescing delay and tenant fields are correct, and queue errors propagate without leaking sensitive data.
- INT004 [ ] In tests/feature/ai_ingestion_test.go, exercise store/ignore/reject ingestion and successful/failed attachment download; verify DownloadWhatsAppMediaJob re-enqueues ProcessAITurnJob post-COMMIT on both ready and failed when analyze_with_ai plus supports_vision true, and failed executes 0-token attachment_failed_fallback.
- INT005 [ ] In tests/feature/ai_coalescing_test.go, use a disposable database rather than RefreshDatabase, isolated queue resources, a controllable clock, and a fake LLM to submit rapid inbound bursts; verify earlier jobs return nil and only the latest eligible trigger invokes generation.
- INT006 [ ] In tests/feature/ai_turn_pipeline_test.go, execute handoff_human, ask_text, and vision-disabled fallback turns; verify zero driver calls, zero tokens, pause state, system notes, optional outgoing messages, and matching append-only ai_turn_logs.
- INT007 [ ] In tests/feature/ai_turn_pipeline_test.go, execute all JEV verdicts and configured failure fallbacks using offline HTTP fixtures; verify at most one regeneration, persisted response selection, retry_count, verdict, credit tiers, token/latency measurements, and sanitized last_error.
- INT008 [ ] In tests/feature/ai_turn_pipeline_test.go, pause a conversation or insert a newer inbound message while an offline generation server is blocked; verify discarded_race telemetry and no persisted or dispatched generated response.
- INT009 [ ] In tests/feature/ai_turn_pipeline_test.go, verify no database transaction remains open during primary or supervisor HTTP calls, outgoing messages and telemetry commit atomically, and SendOutgoingMessageJob/Reverb work occurs only after commit with observable dispatch failures.
- INT010 [ ] In tests/feature/koiosoft_ai_seeder_test.go, invoke the registered seeder repeatedly with controlled environment configuration; verify stable record counts, correct tenant anchors, model selection, encrypted credential storage, configured-library decryption, and no external HTTP.
- INT011 [ ] Run go build ./..., go vet ./..., make test, npm run types:check, npm run check, npm run build, npm run build:ssr, and npx vitest run as closing quality gate (plus local handoff summary); keep all provider traffic offline, isolate any Redis test resources, and never call FlushDB on Redis DB 0.

## End Integration Test List

## UI Test List

- UI001 [ ] Using npx vitest run with jsdom only (no Playwright, Cypress, or headless browsers), verify Inboxes/Index.tsx and Conversations/Index.tsx render without runtime or console.error after AI schema extensions; complement with Go test (make test) on login + GET /inboxes and GET /conversations/{uuid} confirming Inertia props omit default_ai_agent_id, encrypted_api_key, and internal BIGINT IDs.
- UI002 [ ] Using npx vitest run with jsdom only (no Playwright, Cypress, or headless browsers), open an existing conversation in Conversations/Index.tsx containing kind='ai' agent messages and a sender_type='system' internal_note, verifying message list rendering and MessageComposer behavior without console errors.

## End UI Test List

## Reviewer List

- TASK001:
    - ACK001 [ ] The migration applies forward-only to the existing hardened schema.
    - ACK002 [ ] Channel-specific backfills produce the required values and FORCE RLS is restored.
    - ACK003 [ ] Existing agent-to-user constraints remain unchanged.
    - ACK004 [ ] Invalid media_ingestion values are rejected by the database.
- TASK002:
    - ACK005 [ ] All five tables have ENABLE RLS, FORCE RLS, and four explicit tenant policies.
    - ACK006 [ ] Tenant-scoped provider, model, profile, and agent configuration relationships reject cross-tenant references.
    - ACK007 [ ] Identity-generated inserts work under the application database role.
    - ACK008 [ ] JEV-enabled profiles cannot omit the decision model.
    - ACK009 [ ] Both migrations are registered without introducing rollback behavior.
- TASK003:
    - ACK010 [ ] Provider and model rows can be read and written using the project's model conventions.
    - ACK011 [ ] Provider credentials are not exposed by model serialization.
    - ACK012 [ ] Model configuration preserves vision support, credit tier, and timeout values.
- TASK004:
    - ACK013 [ ] Profiles round-trip all policy, supervisor, and generation configuration.
    - ACK014 [ ] Agent configuration resolves its tenant-scoped profile.
    - ACK015 [ ] JSON configuration fields preserve their values without creating new HTTP exposure.
- TASK005:
    - ACK016 [ ] Turn telemetry can be appended without an updated_at field.
    - ACK017 [ ] Token counts, latency, verdict, retry count, and credit tiers survive persistence.
    - ACK018 [ ] No raw provider response or credential is serialized into last_error.
- TASK006:
    - ACK019 [ ] Inbox and conversation models round-trip the new columns.
    - ACK020 [ ] Existing HTTP, Inertia, and Reverb representations do not gain forbidden identifiers or secrets.
    - ACK021 [ ] No frontend changes or CRUD endpoints are introduced.
- TASK007:
    - ACK022 [ ] Registered drivers resolve by provider driver name.
    - ACK023 [ ] Unknown drivers return a typed error rather than a panic.
    - ACK024 [ ] Callers can inject an HTTP client without using real provider services.
    - ACK025 [ ] The same driver interface supports primary generation and decision-model calls.
- TASK008:
    - ACK026 [ ] Production rejects non-HTTPS URLs and blocked literal or resolved IP destinations.
    - ACK027 [ ] Redirects cannot send requests to a blocked destination.
    - ACK028 [ ] Offline tests can reach httptest.Server only through an explicit test-only configuration.
- TASK009:
    - ACK029 [ ] Compatible completion and usage responses decode using an injected client.
    - ACK030 [ ] Reserved headers cannot be overridden by extra_headers.
    - ACK031 [ ] Timeouts and cancellation terminate calls.
    - ACK032 [ ] Oversized bodies and invalid JSON are safely rejected.
    - ACK033 [ ] Provider errors are represented only by sanitized categories.
- TASK010:
    - ACK034 [ ] Eligible dispatches contain the required tenant, conversation, trigger, and enqueue-time fields.
    - ACK035 [ ] The configured coalescing interval reaches the queue delay API.
    - ACK036 [ ] Queue failures are returned to the caller.
    - ACK037 [ ] The helper does not open a transaction or hide dispatch in db.AfterCommit.
- TASK011:
    - ACK038 [ ] Each allowed ingestion mode takes its explicitly defined attachment lifecycle branch.
    - ACK039 [ ] Ignored or rejected attachments do not accidentally enter the normal download path.
    - ACK040 [ ] Ingestion policy can be exercised independently of an LLM call.
- TASK012:
    - ACK041 [ ] Earlier jobs in an inbound burst are absorbed without model calls.
    - ACK042 [ ] Media handoff and ask-text decisions are independent of download completion and consume zero tokens.
    - ACK043 [ ] Vision-disabled analysis requests become handoffs.
    - ACK044 [ ] Only the supported vision-analysis branch waits for attachments.
    - ACK045 [ ] The returned generation snapshot does not retain an open database transaction.
- TASK013:
    - ACK046 [ ] Primary requests use the configured model and bounded snapshot history.
    - ACK047 [ ] Provider credentials are decrypted only for driver use and are never logged.
    - ACK048 [ ] Generation performs no HTTP request while holding a database transaction.
    - ACK049 [ ] Usage and latency are available to the turn persistence layer.
- TASK014:
    - ACK050 [ ] Every supported verdict yields its specified action.
    - ACK051 [ ] Missing required verdict fields and malformed JSON cannot reach the send path unchecked.
    - ACK052 [ ] A turn never regenerates more than once.
    - ACK053 [ ] Supervisor failures follow the configured fallback.
    - ACK054 [ ] Decision usage and sanitized audit details are returned for telemetry.
- TASK015:
    - ACK055 [ ] Pause or newer-message races suppress the generated response and record discarded_race.
    - ACK056 [ ] Outgoing content and its telemetry commit atomically.
    - ACK057 [ ] Handoffs create the required pause state and system note.
    - ACK058 [ ] Ask-text does not pause the conversation.
    - ACK059 [ ] No critical queue dispatch occurs before commit or through db.AfterCommit.
- TASK016:
    - ACK060 [ ] The job executes the specified supervised turn pipeline in tenant context.
    - ACK061 [ ] Zero-token and absorbed branches do not invoke the driver.
    - ACK062 [ ] At most one regeneration occurs.
    - ACK063 [ ] Queue dispatch failures are observable to the worker.
    - ACK064 [ ] The implementation introduces no scheduler or recovery behavior.
- TASK017:
    - ACK065 [ ] Queued ProcessAITurnJob payloads resolve to the correct Handle implementation.
    - ACK066 [ ] Tenant, conversation, trigger, and enqueue-time fields survive queue serialization.
    - ACK067 [ ] Existing job registrations remain intact.
- TASK018:
    - ACK068 [ ] Committed eligible inbound messages enqueue delayed AI turns.
    - ACK069 [ ] Rolled-back inbound messages enqueue no AI work.
    - ACK070 [ ] Media ingestion follows the inbox policy before download.
    - ACK071 [ ] The transaction owner reports dispatch failures rather than swallowing them.
    - ACK072 [ ] Job and webhook paths do not independently enqueue duplicate work for the same ingestion ownership path.
- TASK019:
    - ACK073 [ ] Eligible simulated inbound messages enqueue delayed turns after commit.
    - ACK074 [ ] Ineligible or rolled-back requests enqueue no AI turn.
    - ACK075 [ ] Dispatch errors reach the existing error-handling boundary safely.
    - ACK076 [ ] The endpoint does not expose additional internal AI configuration.
- TASK020:
    - ACK077 [ ] Ready vision-analysis attachments resume AI processing.
    - ACK078 [ ] Handoff, ask-text, and unsupported-vision paths do not enqueue attachment analysis; failed downloads under analyze_with_ai plus supports_vision=true re-enqueue ProcessAITurnJob post-COMMIT to execute 0-token attachment_failed_fallback.
    - ACK079 [ ] Re-enqueueing occurs after readiness is committed.
    - ACK080 [ ] Dispatch failures remain visible to the worker.
- TASK021:
    - ACK081 [ ] Repeated execution preserves a single intended set of KOIOSOFT AI records.
    - ACK082 [ ] Stored API credentials are encrypted and decryptable through the configured library.
    - ACK083 [ ] Model selection comes from the agreed environment settings.
    - ACK084 [ ] No other tenant is modified and no external HTTP request is made.
- TASK022:
    - ACK085 [ ] The established seeding mechanism can invoke the KOIOSOFT AI seeder.
    - ACK086 [ ] Optional seeder configuration does not make ordinary application startup require provider credentials.
    - ACK087 [ ] .env.example contains safe placeholders matching the runtime environment lookups.
    - ACK088 [ ] The task modifies no more than the seeder entry point and .env.example.

## End Reviewer List
