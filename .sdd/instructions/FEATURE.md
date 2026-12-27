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
Complete backend hardening for Ciclo A: enforce tenant-composite foreign keys, prevent secret leaks and SSRF, correct AI supervision and attachment handling, repair seeder error handling, and verify backend and bounded UI regressions without frontend production changes.

## Key Artifacts (to focus on)
- **Files**: database/migrations/2024_01_01_000160_enforce_composite_tenant_foreign_keys.go, database/migrations/migrations.go, models/ai_turn_log.go, models/ai_turn_log_test.go, llm/ssrf.go, llm/ssrf_test.go, llm/openai_compatible.go, llm/openai_compatible_test.go, llm/driver.go, llm/driver_test.go, services/ai_preturn.go, services/ai_preturn_test.go, services/ai_supervisor.go, services/ai_supervisor_test.go, services/ai_turn_persistence.go, database/seeders/koiosoft_ai_seeder.go, jobs/process_ai_turn_job.go, jobs/process_ai_turn_job_test.go, config/media_test.go, inbox/whatsapp_test.go, jobs/download_whatsapp_media_test.go, jobs/process_incoming_message_test.go, tests/feature/ai_profile_agent_config_persistence_test.go, tests/feature/composite_fk_rls_test.go, tests/feature/koiosoft_ai_seeder_test.go, tests/feature/ai_preturn_attachment_regression_test.go, tests/feature/inertia_hardening_regression_test.go, resources/js/pages/Inboxes/Index.hardening-regression.test.tsx, resources/js/pages/Conversations/Index.hardening-regression.test.tsx
- **Classes/Interfaces**: models.AITurnLog, services.AIProviderSnapshot, services.AIModelSnapshot, services.AIPreTurnSnapshot, services.AIPreTurnResult, services.JEVSupervisionResult, services.ParsedJEVVerdict, services.AITurnPersistenceInput
- **Configuration**: APP_ENV, DATABASE_URL, DB_TEST_URL, WHATSAPP_MEDIA_ALLOWED_HOSTS, AI_* environment variables documented in .env.example, app.current_tenant_id, history_limit, media_policy, jev_fallback_action

## Task List

- TASK001 [ ] Implement and register the forward-only tenant-composite foreign-key migration. [ASSET: ./assets/TASK001_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK002 [ ] Harden persisted AI error sanitization in models/ai_turn_log.go. [ASSET: ./assets/TASK002_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK003 [ ] Implement secret-safe snapshot formatting in services/ai_preturn.go. [ASSET: ./assets/TASK003_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK004 [ ] Close the audited special-use address gaps in llm/ssrf.go. [ASSET: ./assets/TASK004_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK005 [ ] Bound request timeout conversion in llm/openai_compatible.go. [ASSET: ./assets/TASK005_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, validation-and-input]
- TASK006 [ ] Enforce driver identity and remove the obsolete driver sentinel in llm/driver.go. [ASSET: ./assets/TASK006_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK007 [ ] Preserve aggregate primary token usage in services/ai_supervisor.go. [ASSET: ./assets/TASK007_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK008 [ ] Reject ambiguous JEV verdict JSON in services/ai_supervisor.go. [ASSET: ./assets/TASK008_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, validation-and-input]
- TASK009 [ ] Fetch complete current-turn attachments independently of prompt history in services/ai_preturn.go. [ASSET: ./assets/TASK009_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK010 [ ] Remove the unused preturn pause field in services/ai_preturn.go. [ASSET: ./assets/TASK010_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK011 [ ] Remove the unused supervision and persistence pause fields. [ASSET: ./assets/TASK011_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK012 [ ] Repair tenant lookup error propagation in database/seeders/koiosoft_ai_seeder.go. [ASSET: ./assets/TASK012_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK013 [ ] Make WhatsApp inbox linking optional in database/seeders/koiosoft_ai_seeder.go. [ASSET: ./assets/TASK013_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK014 [ ] Simplify redundant queue error handling in jobs/process_ai_turn_job.go. [ASSET: ./assets/TASK014_spec.md]
## SKILLS_REQUIRED: [queues-and-workflows, writing-laravel-go-apps]

## End Task List

## Unit Test List

- UNIT001 [ ] Extend models/ai_turn_log_test.go with case-insensitive Cookie, Set-Cookie, cookie=, bearer authorization, nested HTML, and truncated HTML cases. Assert complete secret removal, one marker for a nested fragment, no closing-tag residue, and no [REDACTED]] output.
- UNIT002 [ ] Extend services/ai_preturn_test.go to format provider, model, and preturn snapshots using %v, %+v, and %#v and log them with slog.Any through text and JSON handlers. Seed distinctive EncryptedAPIKey and ExtraHeaders secrets and assert none appear, including through nested snapshots.
- UNIT003 [ ] Extend llm/ssrf_test.go with table-driven literal and fake-DNS resolution cases for all six blocked RFC 6890 ranges, their boundaries, and the permitted public address 8.8.8.8. Keep tests offline.
- UNIT004 [ ] Extend llm/openai_compatible_test.go to cover timeout values at and above 600_000 and the overflow value 4611686018427387903. Assert oversized values return sanitized invalidRequestErr errors before an instrumented HTTP transport receives a call.
- UNIT005 [ ] Extend llm/openai_compatible_test.go with a full ResponseFormatJSONSchema round trip through httptest.Server. Decode the received request body and assert response_format.type equals json_schema and json_schema.name, json_schema.strict, and json_schema.schema match the submitted values; do not merely inspect the local request struct.
- UNIT006 [ ] Update llm/driver_test.go by renaming TestDefaultDriverContextAndNotConfiguredGuard to a name describing retained context behavior, removing obsolete sentinel assertions, and exercising matching and mismatched constructed driver identities. Verify the mismatch error is typed and descriptive.
- UNIT007 [ ] Extend services/ai_supervisor_test.go to assert aggregate token preservation: primary 0/0 with total 900 plus decision total 100 yields 1000, and primary 400+200 plus decision 80+20 yields 700. Also exercise the case where the primary component sum exceeds its reported aggregate.
- UNIT008 [ ] Extend services/ai_supervisor_test.go with exact duplicate verdict keys, uppercase keys, case-colliding keys, and valid canonical JSON. Assert invalid inputs fail parsing and the supervision path applies jev_fallback_action rather than an overwritten verdict.
- UNIT009 [ ] Update affected assertions in services/ai_preturn_test.go and services/ai_supervisor_test.go to remove the dead pause-field contract while retaining active outcome assertions. Verify repository search has zero occurrences of RequestAIPause and ErrDriverNotConfigured after implementation and test updates.
- UNIT010 [ ] Extend jobs/process_ai_turn_job_test.go to unmarshal the raw enqueued jobs.payload and assert the exact JSON key set tenant_uuid, conversation_uuid, and enqueued_at with expected values, rather than checking only an already-decoded job struct.
- UNIT011 [ ] Extend jobs/process_ai_turn_job_test.go to cover sanitizedQueueError with nil inputs, primary errors, and fallback errors, verifying unchanged sanitized results after redundant-branch removal.
- UNIT012 [ ] Add t.Setenv("APP_ENV", "testing") to each individual loopback allowlist test that uses WHATSAPP_MEDIA_ALLOWED_HOSTS with 127.0.0.1 in config/media_test.go, inbox/whatsapp_test.go, jobs/download_whatsapp_media_test.go, jobs/process_incoming_message_test.go, and matching tests/feature files. Locate the approximately eleven affected functions rather than relying on the approximate count; do not use TestMain or ambient .env.
- UNIT013 [ ] Run DATABASE_URL=$DB_TEST_URL go test ./... without sourcing .env, plus go build ./... and go vet ./.... Require successful exits, no failures, and no unexpected skips; use offline fakes and never FlushDB on Redis database zero.

## End Unit Test List

## Integration Test List

- INT001 [ ] In tests/feature/composite_fk_rls_test.go, verify migration application on a fresh database and on top of the AI-table migration, then directly re-execute its guarded implementation to prove idempotence. Check all thirteen replacement constraint definitions and the single new messages covering index without duplicate indexes for the other audited query shapes.
- INT002 [ ] Repair tests/feature/ai_profile_agent_config_persistence_test.go so each negative insert has an independent transaction and requires exactly SQLSTATE 23503. Explicitly demonstrate that 25P02 cannot satisfy the foreign-key assertion.
- INT003 [ ] In tests/feature/composite_fk_rls_test.go, create valid tenant-separated fixtures and attempt cross-tenant references for all thirteen relations: AI turn conversation, trigger message, response message; inbox default agent; attachment conversation and message; conversation assigned agent, contact, and inbox; message conversation and sender agent; contact-note contact; visitor contact. Execute every attempt in its own transaction under SET LOCAL ROLE krm_app with the child tenant context, and require SQLSTATE 23503.
- INT004 [ ] In tests/feature/composite_fk_rls_test.go, grant only required DML privileges to krm_app inside the ephemeral test database, following existing inbox and pool-concurrency patterns. Do not grant DDL or BYPASSRLS, and do not rely on docker/postgres/init.sql having run.
- INT005 [ ] In tests/feature/composite_fk_rls_test.go, delete the parent for each of the five nullable composite relations and assert only trigger_message_id, response_message_id, default_ai_agent_id, assigned_agent_id, or visitor contact_id becomes NULL. Preserve each child row and its tenant_id.
- INT006 [ ] In tests/feature/composite_fk_rls_test.go, delete a populated tenant containing conversations, messages, attachments, and AI turn logs. Assert complete cascading cleanup and no NO ACTION failure from conversation inbox/contact or message sender-agent references.
- INT007 [ ] In tests/feature/composite_fk_rls_test.go, query catalogs for zero single-column foreign keys between tenant-scoped tables except tenant_id references to tenants and contact_notes.author_user_id references to global users; verify agents_tenant_user_foreign is unchanged, all fifteen scoped tables enable and force RLS, and non-system schemas have zero SECURITY DEFINER functions.
- INT008 [ ] In tests/feature/composite_fk_rls_test.go, verify krm_app remains NOSUPERUSER, NOCREATEDB, NOCREATEROLE, and NOBYPASSRLS with no CREATE privilege in public.
- INT009 [ ] In tests/feature/composite_fk_rls_test.go, populate representative rows across at least two to three tenants and ANALYZE before running EXPLAIN (ANALYZE, BUFFERS) under SET LOCAL ROLE krm_app and a tenant context. Cover conversations filtered by tenant/status ordered by last_message_at DESC; messages filtered by tenant/conversation ordered by created_at DESC, id DESC; attachments filtered by tenant/message and tenant/conversation; and active inboxes filtered by tenant/channel. Accept Index Scan, Index Only Scan, or Bitmap Index Scan and fail on Seq Scan for the hot target relations.
- INT010 [ ] Add tests/feature/ai_preturn_attachment_regression_test.go for a three-message inbound burst with media first, text last, and history_limit = 1. Exercise handoff_human and ask_text, require zero token usage and no driver call, and verify the prompt-history limit does not truncate media-policy inputs.
- INT011 [ ] In tests/feature/ai_preturn_attachment_regression_test.go, cover no preceding outbound message, a preceding outbound boundary, timestamp ties resolved by ID, messages after the trigger, and another tenant's messages. Assert only attachments from the trigger's current inbound turn are selected.
- INT012 [ ] Extend tests/feature/koiosoft_ai_seeder_test.go to inject a genuine tenant lookup SQL failure and assert the real wrapped cause rather than 25P02. Cover sql.ErrNoRows and successful lookup, and verify tenants.relforcerowsecurity remains true after each outcome.
- INT013 [ ] Extend tests/feature/koiosoft_ai_seeder_test.go with repeated seeding for zero active WhatsApp inboxes and one active inbox. Assert a warning without failure in the zero-inbox case, complete provider/model/profile/Sofía/configuration UPSERTs, and idempotent linking without duplicates in the one-inbox case.
- INT014 [ ] Add tests/feature/inertia_hardening_regression_test.go for GET /inboxes and GET /conversations/{uuid} after the migration, including an agent deletion that nulls assignment and AI/system messages. Assert intact Inertia props, correct nullable relationships, and no exposed internal BIGINT IDs or secrets.
- INT015 [ ] Perform the required local handoff against krm_desk: run make migrate and confirm the new migration is applied; populate the existing AI_* variables using .env.example without exposing values; run make seed SEEDER=koiosoft-ai successfully even with zero WhatsApp inboxes; and inspect pg_constraint, pg_class, and has_table_privilege('krm_app', ...) for the required integrity, RLS, and DML invariants.
- INT016 [ ] During local handoff, run EXPLAIN (ANALYZE, BUFFERS) under SET LOCAL ROLE krm_app for the hot queries, recognizing that a nearly empty local database may legitimately choose Seq Scan and that the populated automated R4 test is authoritative. Run go build ./..., go vet ./..., and make test with successful exits and no unexpected skips.

## End Integration Test List

## UI Test List

- UIT001 [ ] Add or extend resources/js/pages/Inboxes/Index.hardening-regression.test.tsx using vitest, jsdom, and @testing-library/react to render the existing inbox page with backend-compatible nullable agent data. Assert expected content and no console.error or runtime errors.
- UIT002 [ ] Add or extend resources/js/pages/Conversations/Index.hardening-regression.test.tsx using vitest, jsdom, and @testing-library/react to render conversations with assigned_agent: null after agent deletion and with AI/system messages. Assert existing flows render without console.error or runtime errors.
- UIT003 [ ] Run npm run types:check, npm run check, npm run build, npm run build:ssr, and npx vitest run with successful exits and zero lint errors. Use existing frontend tooling only; do not install or run Playwright, Cypress, Puppeteer, or headless browsers, and do not invoke TAIHTO_FLAST.
- UIT004 [ ] Verify git diff --name-only contains no resources/js production changes; only regression test files may change there. Keep Ciclo B, Sprint 2B-2, new screens, and documentation edits outside this feature, and use only .sdd/inputs/REQUIREMENTS.md and .sdd/core/* as normative sources rather than FOLLOW_UP.md.

## End UI Test List

## Reviewer List

- TASK001:
    - ACK001 [ ] The migration applies on a fresh database and on top of the existing AI-table migration; direct re-execution is idempotent.
    - ACK002 [ ] All thirteen named composite foreign keys exist with the specified delete actions and MATCH SIMPLE semantics.
    - ACK003 [ ] No single-column foreign keys remain between tenant-scoped tables except the explicitly excluded tenant and global-user references.
    - ACK004 [ ] Only the specified messages index is newly added for the audited hot queries.
    - ACK005 [ ] Existing RLS, role privileges, and agents_tenant_user_foreign remain unchanged.
- TASK002:
    - ACK006 [ ] Cookie values, bearer credentials, nested HTML payloads, and unclosed HTML payloads do not survive sanitization.
    - ACK007 [ ] Nested HTML produces one redaction marker without dangling closing tags.
    - ACK008 [ ] Existing sanitizer behavior and signature remain compatible, and malformed double-closing redaction markers are absent.
- TASK003:
    - ACK009 [ ] Each snapshot implements both logging and formatting interfaces.
    - ACK010 [ ] All specified fmt verbs and slog handlers omit encrypted API keys and secret header values, including nested snapshots.
    - ACK011 [ ] Safe diagnostic information remains usable without changing snapshot consumers.
- TASK004:
    - ACK012 [ ] Literal and resolved addresses in all six ranges are rejected.
    - ACK013 [ ] Legitimate public destinations remain accepted.
    - ACK014 [ ] Existing redirect and allowlist behavior is otherwise unchanged.
- TASK005:
    - ACK015 [ ] Values above 600_000 produce sanitized validation errors with no HTTP call.
    - ACK016 [ ] The specified overflow value cannot create a negative deadline.
    - ACK017 [ ] The ceiling value is accepted subject to existing request validation.
- TASK006:
    - ACK018 [ ] DriverWithClient rejects mismatched constructed drivers with an inspectable typed error.
    - ACK019 [ ] Matching drivers continue to be returned normally.
    - ACK020 [ ] Production code no longer declares or references the obsolete sentinel.
- TASK007:
    - ACK021 [ ] Primary aggregate usage is not lost when the provider omits component counts.
    - ACK022 [ ] The aggregate-only example yields 1000 and the component-count example yields 700.
    - ACK023 [ ] Other supervision metadata remains unchanged.
- TASK008:
    - ACK024 [ ] Duplicate, uppercase, and case-colliding verdict keys cannot select an attacker-controlled final verdict.
    - ACK025 [ ] Malformed verdicts produce parse errors and invoke the configured safe fallback.
    - ACK026 [ ] Valid canonical verdict JSON retains existing behavior.
- TASK009:
    - ACK027 [ ] Current-turn media remains visible when its message falls outside the prompt history window.
    - ACK028 [ ] The query excludes earlier turns and messages later than the trigger.
    - ACK029 [ ] Timestamp ties are resolved by message ID.
    - ACK030 [ ] Media-policy short circuits do not call the model or consume tokens.
- TASK010:
    - ACK031 [ ] AIPreTurnResult no longer exposes the unused pause field.
    - ACK032 [ ] Preturn decisions retain their existing active behavior without a replacement flag.
- TASK011:
    - ACK033 [ ] Neither supervision results nor persistence inputs expose the dead field.
    - ACK034 [ ] Production code in both files compiles without the removed field.
    - ACK035 [ ] Active supervision and persistence outcomes remain unchanged.
- TASK012:
    - ACK036 [ ] A failed lookup returns the original wrapped database error rather than an aborted-transaction error.
    - ACK037 [ ] Missing tenants retain the established not-found error.
    - ACK038 [ ] tenants.relforcerowsecurity remains true after success and error paths.
- TASK013:
    - ACK039 [ ] Zero active WhatsApp inboxes produce a warning and a successful seed.
    - ACK040 [ ] One active inbox receives the intended link without duplicate records on repeated runs.
    - ACK041 [ ] Provider, model, profile, agent, and agent configuration remain idempotent in both cases.
- TASK014:
    - ACK042 [ ] sanitizedQueueError has no duplicated fallback branch.
    - ACK043 [ ] Nil, fallback, and primary-error inputs retain the intended sanitized results.
    - ACK044 [ ] Queue error output does not expose secrets.

## End Reviewer List
