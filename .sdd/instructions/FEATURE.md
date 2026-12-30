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
Complete tenant-isolated inbox automation and recovery, unread tracking, human/AI control endpoints, and additive Inertia/Reverb contracts without production frontend changes.

## Key Artifacts (to focus on)
- **Files**: database/migrations/2024_01_01_000190_add_conversation_unread_count_and_automation_indexes.go, database/migrations/migrations.go, models/conversation.go, conversation/events.go, config/automation.go, .env.example, jobs/process_incoming_message.go, services/automation_inactivity.go, jobs/close_abandoned_conversations_job.go, services/outbound_recovery.go, jobs/recover_stuck_outbound_messages_job.go, services/ai_turn_reconciler.go, jobs/reconcile_missed_ai_turns_job.go, jobs/jobs.go, commands/schedule.go, handlers/conversations/control.go, handlers/conversations/read.go, handlers/conversations/index.go, handlers/conversations/filters.go, handlers/conversations/ai_turn_traces.go, routes/web.go, ws/recording_broadcaster_test.go, .sdd/inputs/FOLLOW_UP.md, tests/feature/inertia_hardening_regression_test.go, tests/feature/conversation_automation_test.go, tests/feature/conversation_controls_test.go, tests/feature/conversation_filters_test.go, tests/feature/ai_turn_traces_test.go, services/automation_inactivity_test.go, services/outbound_recovery_test.go, services/ai_turn_reconciler_test.go, config/automation_test.go, resources/js/pages/Conversations/Index.hardening-regression.test.tsx, resources/js/pages/Conversations/Index.pagination-errors.test.tsx, resources/js/pages/Inboxes/Index.additive-contracts.test.tsx
- **Classes/Interfaces**: LoadAutomation, ProcessIncomingMessageJob, CloseAbandonedConversationsJob, RecoverStuckOutboundMessagesJob, ReconcileMissedAITurnsJob, ConversationProp, conversationRow, safeConversation, AITurnTraceProp, ws.Broadcaster, ws.RecordingBroadcaster
- **Configuration**: AUTOMATION_ABANDONED_AFTER_HOURS, OUTBOUND_PROCESSING_TIMEOUT_MINUTES, OUTBOUND_MAX_RECOVERY_ATTEMPTS, AI_RECONCILE_WINDOW_MINUTES, AI_RECONCILE_GRACE_SECONDS

## Task List

- TASK001 [ ] Add and register the forward-only unread counter and operational indexes. [ASSET: ./assets/TASK001_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK002 [ ] Implement validated automation configuration and environment defaults. [CONTEXT_REQUIRED: Existing configuration bootstrap and LoadAutomation registration convention were not supplied; identify the supported loading mechanism without expanding this task beyond config/automation.go and .env.example.] [ASSET: ./assets/TASK002_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK003 [ ] Expose unread counters in safe model serialization and realtime event contracts. [CONTEXT_REQUIRED: The contents of conversation/events.go and current event constructors were not supplied; confirm the event types carrying conversation snapshots.] [ASSET: ./assets/TASK003_spec.md]
## SKILLS_REQUIRED: [database-and-models, queues-and-workflows, writing-laravel-go-apps]
- TASK004 [ ] Implement transactional inbound unread tracking and the coordinated terminal-conversation reopen bounce in jobs/process_incoming_message.go. [ASSET: ./assets/TASK004_spec.md]
## SKILLS_REQUIRED: [database-and-models, queues-and-workflows, writing-laravel-go-apps]
- TASK005 [ ] Apply unread tracking to simulated inbound messages. [CONTEXT_REQUIRED: The source file defining SimulateInbound and its current transaction/event implementation were not supplied.] [ASSET: ./assets/TASK005_spec.md]
## SKILLS_REQUIRED: [database-and-models, queues-and-workflows, writing-laravel-go-apps]
- TASK006 [ ] Implement smart-silence unread transitions during AI turn persistence. [CONTEXT_REQUIRED: The source file defining PersistAITurn and its existing post-commit event path were not supplied.] [ASSET: ./assets/TASK006_spec.md]
## SKILLS_REQUIRED: [database-and-models, queues-and-workflows, writing-laravel-go-apps]
- TASK007 [ ] Implement tenant-isolated inactivity closure and its periodic job. [CONTEXT_REQUIRED: Confirm the existing ListActiveWebhookTenants helper location and the project's bounded-batch convention; no batch-size constant was supplied.] [ASSET: ./assets/TASK007_spec.md]
## SKILLS_REQUIRED: [database-and-models, queues-and-workflows, writing-laravel-go-apps]
- TASK008 [ ] Implement stuck-outbound recovery and its periodic job. [CONTEXT_REQUIRED: Confirm existing outbound dispatch APIs, bounded-batch conventions, and the current total-claim cap implementation; the SendOutgoingMessageJob source was not supplied.] [ASSET: ./assets/TASK008_spec.md]
## SKILLS_REQUIRED: [database-and-models, queues-and-workflows, writing-laravel-go-apps]
- TASK009 [ ] Implement the missed-AI-turn reconciler and its periodic job. [CONTEXT_REQUIRED: Supply DispatchAITurn's existing uniqueness/claim semantics and ai_turn_logs insertion timing. An append-only witness alone does not establish exactly-once dispatch before a queued turn writes its log; resolve how repeated and concurrent scans are deduplicated without adding a table or premature witness.] [ASSET: ./assets/TASK009_spec.md]
## SKILLS_REQUIRED: [database-and-models, queues-and-workflows, writing-laravel-go-apps]
- TASK010 [ ] Register the periodic automation and resilience jobs with their required schedules. [ASSET: ./assets/TASK010_spec.md]
## SKILLS_REQUIRED: [queues-and-workflows, writing-laravel-go-apps]
- TASK011 [ ] Implement human takeover and return-to-AI handlers in the new handlers/conversations/control.go file. [CONTEXT_REQUIRED: Confirm the existing handler receiver, dependency injection, and system-note helpers before defining the new handlers.] [ASSET: ./assets/TASK011_spec.md]
## SKILLS_REQUIRED: [auth-and-authorization, database-and-models, queues-and-workflows, writing-laravel-go-apps]
- TASK012 [ ] Implement idempotent mark-read handling and register the three control routes. [CONTEXT_REQUIRED: Confirm the existing handler receiver and UpdateStatus response conventions.] [ASSET: ./assets/TASK012_spec.md]
## SKILLS_REQUIRED: [auth-and-authorization, database-and-models, inertia-frontend, queues-and-workflows, writing-laravel-go-apps]
- TASK013 [ ] Implement automatic human takeover when StoreMessage sends an outbound reply. [CONTEXT_REQUIRED: The source file defining StoreMessage and its current agent-resolution/event logic were not supplied.] [ASSET: ./assets/TASK013_spec.md]
## SKILLS_REQUIRED: [auth-and-authorization, database-and-models, queues-and-workflows, writing-laravel-go-apps]
- TASK014 [ ] Implement combined inbox filter parsing and shared query predicates in a new handlers/conversations/filters.go file. [CONTEXT_REQUIRED: Confirm current query-builder signatures and agent-join behavior, especially exclusion of inactive or deleted human agents.] [ASSET: ./assets/TASK014_spec.md]
## SKILLS_REQUIRED: [validation-and-input, database-and-models, writing-laravel-go-apps]
- TASK015 [ ] Wire additive conversation props, shared filters, and aggregate counts into handlers/conversations/index.go. [ASSET: ./assets/TASK015_spec.md]
## SKILLS_REQUIRED: [database-and-models, inertia-frontend, writing-laravel-go-apps]
- TASK016 [ ] Implement sanitized AI trace projection and attach it only to conversation detail responses. [ASSET: ./assets/TASK016_spec.md]
## SKILLS_REQUIRED: [database-and-models, inertia-frontend, writing-laravel-go-apps]

## End Task List

## Unit Test List

- UNIT001 [ ] Add config/automation_test.go coverage for all five defaults, valid overrides, malformed values, zero and negative values, and the minimum recovery-attempt cap.
- UNIT002 [ ] Add services/automation_inactivity_test.go coverage for deterministic cutoff calculation using date.Now(ctx), null last_message_at fallback, and immunity to unrelated recent updated_at changes.
- UNIT003 [ ] Add services/outbound_recovery_test.go coverage for below-cap recovery versus at-cap failure and the exact fixed error literal; verify original last_error content is never reused.
- UNIT004 [ ] Add services/ai_turn_reconciler_test.go coverage for reconciliation window/grace boundaries, all witnessed outcomes, attachment-policy exclusions, and any existing dispatch deduplication adapter identified during context resolution.
- UNIT005 [ ] Add handlers/conversations/filters_test.go coverage for list/CSV inbox parsing, supported-channel validation, combined predicates, AI-control precedence, literal percent/underscore escaping, and deterministic four-hour window boundaries.
- UNIT006 [ ] Add handlers/conversations/ai_turn_traces_test.go coverage for public-field projection and sanitization of reasons, retrieval sources, internal identifiers, private paths, vectors, and secret-bearing values.
- UNIT007 [ ] Extend the existing model and event serialization tests, locating their paths from the repository, to verify safeConversation unread_count, snake_case compatibility, persisted-count payload construction, and exclusion of prohibited identifiers and secrets.
- UNIT008 [ ] Update TestRecordingBroadcasterSnapshotIsolation in ws/recording_broadcaster_test.go to mutate nested updated_fields using []any after JSON round-trip and assert that recorded snapshots and subsequent snapshots remain deeply isolated.
- UNIT009 [ ] Add jobs/automation_registration_test.go coverage for registry membership and the ten-minute inactivity versus one-minute recovery/reconciliation schedules using the framework's established inspection facilities.

## End Unit Test List

## Integration Test List

- INT001 [ ] Verify migration application from the preceding schema and from a fresh database, including unread default/check constraints, all three index predicates, 19 tenant-scoped tables with ENABLE and FORCE RLS, unchanged composite tenant foreign keys, zero SECURITY DEFINER functions, and least-privilege krm_app behavior.
- INT002 [ ] Add tests/feature/conversation_automation_test.go coverage for real inbound ingestion and SimulateInbound increments, AI sent/ask_text resets, positive and zero-count handoffs, human action resets, transaction rollback, and committed unread_count values in .message.received and .conversation.updated.
- INT003 [ ] In tests/feature/conversation_automation_test.go, use client.TravelTo(t) to exercise inactivity closure, null last_message_at, recent updated_at, tenant isolation, active-tenant enumeration, atomic system notes, post-commit events with UpdatedFields ["status"], and continued processing after an independent tenant fails.
- INT004 [ ] In tests/feature/conversation_automation_test.go, cover abandoned and resolved reopen cases for both pause states plus all three protected open-state cases; assert same UUID, no new conversation, most-recent-match precedence, external-thread fallback, a window at least 24 hours ahead, default-AI eligibility, system notes, exact bounce UpdatedFields, and post-commit AI dispatch.
- INT005 [ ] Add services/outbound_recovery_concurrency_test.go using a real disposable migrated database following the existing pool_concurrency_test.go pattern, not RefreshDatabase or synchronous queue behavior; race recovery workers and verify SKIP LOCKED prevents duplicate claims and dispatches.
- INT006 [ ] Exercise E6 with recent processing messages, stale processing messages below/at/above the total claim cap, non-outbound messages, transaction rollback, post-commit dispatch failures, exact failed error text, safe .message.sent payloads, and isolation across active tenants. Record the verified E6 resolution in .sdd/inputs/FOLLOW_UP.md as a release follow-up, not a source implementation task.
- INT007 [ ] Add services/automation_inactivity_concurrency_test.go against a disposable migrated database to verify bounded SKIP LOCKED workers cannot duplicate closure notes or events and that all broadcasts observe committed state.
- INT008 [ ] Add services/ai_turn_reconciler_integration_test.go with real tenant RLS and controllable asynchronous dispatch: an eligible orphan dispatches once, repeated and concurrent scans do not redispatch even before worker completion, and successful execution appends the ai_turn_logs witness. Block acceptance until the existing dispatch uniqueness semantics support this contract without an added table.
- INT009 [ ] In services/ai_turn_reconciler_integration_test.go, verify no reconciliation before the 120-second grace, outside the 15-minute window, for any existing witness including error/skipped_preturn/discarded_race, or for pending analyze_with_ai attachments; verify rollback causes no dispatch and post-commit dispatch failures are observable.
- INT010 [ ] Add tests/feature/conversation_controls_test.go for authentication, tenant isolation, sanitized 403 without an active human agent, take-control persistence, return-to-AI sanitized 422 conditions, missing-conversation 404, atomic notes, exact UpdatedFields, and no events on rollback.
- INT011 [ ] In tests/feature/conversation_controls_test.go, verify mark-read JSON and Inertia redirect responses, positive-to-zero publication, already-zero timestamp/event idempotence, and StoreMessage automatic takeover for AI, unassigned, and paused non-human assignments without changing internal-note behavior or existing validation failures.
- INT012 [ ] Add tests/feature/conversation_filters_test.go for combined inbox/channel/tab/AI/window/category/search filters, inactive or deleted human-agent handoffs in unassigned, current-user mine scoping, no message-body search, tab-independent counts from one aggregate query, filtered_total = pagination.total, and Index/Show parity.
- INT013 [ ] Add tests/feature/ai_turn_traces_test.go with real trigger and response messages, missing joins, more than 50 turns, and malicious/private trace content; assert joined public UUIDs, bounded ordering, allowlisted sanitized fields, tenant isolation, and ai_turn_traces presence on Show only.
- INT014 [ ] Audit production Go code outside ws/ while excluding *_test.go and require zero direct ws.Publish calls; preserve excluded calls in tests/feature/inertia_hardening_regression_test.go. If a production violation exists, identify its exact source path before assigning a bounded implementation correction.
- INT015 [ ] Run the required backend gates: go build ./..., go vet ./..., make test, env -i PATH HOME DATABASE_URL=$DB_TEST_URL go test -count=1 ./..., and DATABASE_URL=$DB_TEST_URL go test -race ./ws/... ./services/... ./jobs/... ./handlers/...; require every command to exit successfully.

## End Integration Test List

## UI Test List

- UIT001 [ ] Extend resources/js/pages/Conversations/Index.hardening-regression.test.tsx under Vitest/jsdom to render legacy props and the new unread_count, pause/control state, tab_counts, filtered_total, and detail-only sanitized ai_turn_traces; assert clean rendering without production component changes.
- UIT002 [ ] Extend resources/js/pages/Conversations/Index.pagination-errors.test.tsx under Vitest/jsdom to verify existing pagination/error behavior remains compatible with combined-filter response props and filtered_total equal to pagination.total.
- UIT003 [ ] Add resources/js/pages/Inboxes/Index.additive-contracts.test.tsx using existing frontend test conventions to confirm Inboxes/Index.tsx remains compatible with the additive backend and realtime contracts without implementing the deferred inbox or realtime refactor.
- UIT004 [ ] Run npx vitest run using jsdom only; do not introduce or invoke Playwright, Cypress, or Puppeteer. Require all compatibility tests to pass.
- UIT005 [ ] Require npm run types:check, npm run check, npm run build, and npm run build:ssr to succeed, with zero check errors or warnings; verify the production resources/js/** diff is empty after excluding *.test.ts and *.test.tsx.

## End UI Test List

## Reviewer List

- TASK001:
    - ACK001 [ ] The migration applies to a database at the preceding migration and to a fresh database.
    - ACK002 [ ] Existing conversations receive unread_count = 0, and negative values are rejected.
    - ACK003 [ ] All three indexes have the specified columns and predicates.
    - ACK004 [ ] Tenant isolation and least-privilege krm_app access remain unchanged.
- TASK002:
    - ACK005 [ ] Unset variables produce all five specified defaults.
    - ACK006 [ ] Malformed and out-of-range values fail during configuration loading rather than silently falling back.
    - ACK007 [ ] Configuration is available to the periodic services through the project's established configuration mechanism.
- TASK003:
    - ACK008 [ ] Safe conversation JSON includes unread_count with its persisted integer value.
    - ACK009 [ ] Both relevant realtime contracts support the committed unread count.
    - ACK010 [ ] Existing public fields remain compatible and prohibited fields remain absent.
- TASK004:
    - ACK011 [ ] Each newly ingested inbound message increments unread_count once within its transaction.
    - ACK012 [ ] Abandoned and resolved conversations reopen with the same UUID, no additional conversation, and a window at least 24 hours beyond the deterministic current time.
    - ACK013 [ ] Both terminal pause states bounce, while all three open-state cases retain their protected behavior.
    - ACK014 [ ] No broadcast or AI dispatch occurs before commit or after a rolled-back ingestion.
    - ACK015 [ ] Most-recent matching conversation precedence remains unchanged.
- TASK005:
    - ACK016 [ ] A successful simulated inbound increments the counter once and emits the committed value.
    - ACK017 [ ] A rolled-back simulated ingestion changes neither unread_count nor realtime state.
- TASK006:
    - ACK018 [ ] Sent and ask_text outcomes clear unread messages.
    - ACK019 [ ] Both handoff outcomes retain positive counts and change zero to at least one.
    - ACK020 [ ] Concurrent ingestion and AI persistence cannot produce a negative counter or an event containing a stale pre-update count.
- TASK007:
    - ACK021 [ ] Idle open conversations close even when last_message_at is null or updated_at was recently changed.
    - ACK022 [ ] Recent and non-open conversations remain unchanged.
    - ACK023 [ ] Concurrent workers do not close or announce the same claimed conversation twice.
    - ACK024 [ ] A failed tenant does not prevent another active tenant from being processed.
    - ACK025 [ ] System notes and state changes commit together, and events occur only afterward.
- TASK008:
    - ACK026 [ ] Only stale processing outbound messages are selected.
    - ACK027 [ ] Messages below the cap become pending and receive one post-commit redispatch per successful recovery claim.
    - ACK028 [ ] Messages at or above the cap become failed with the exact fixed error and a post-commit .message.sent event.
    - ACK029 [ ] Concurrent recovery workers do not double-dispatch the same claim.
    - ACK030 [ ] No recovery event exposes an original delivery error or tenant data from another transaction.
- TASK009:
    - ACK031 [ ] An eligible unwitnessed inbound message produces exactly one AI-job dispatch, including repeated and concurrent scans under the confirmed dispatch contract.
    - ACK032 [ ] Messages younger than the grace period, outside the reconciliation window, or already witnessed produce no dispatch.
    - ACK033 [ ] Pending analyze_with_ai attachments produce no dispatch.
    - ACK034 [ ] Dispatch occurs after commit, never on rollback, and a dispatch failure remains observable.
    - ACK035 [ ] The implementation adds no table and preserves append-only ai_turn_logs semantics.
- TASK010:
    - ACK036 [ ] All three jobs are resolvable through the existing queue registry.
    - ACK037 [ ] Schedule inspection shows the exact required frequencies with no duplicate registrations.
    - ACK038 [ ] Existing scheduled work remains registered.
- TASK011:
    - ACK039 [ ] Take-control assigns only an active human agent belonging to the current user and tenant.
    - ACK040 [ ] Return-to-AI rejects terminal conversations and missing, inactive, or non-AI defaults.
    - ACK041 [ ] Each successful operation persists a system note atomically with the state change.
    - ACK042 [ ] Events have exactly the required UpdatedFields and never precede commit.
    - ACK043 [ ] Errors and payloads reveal no internal identifiers or secrets.
- TASK012:
    - ACK044 [ ] All routes require authentication and active tenant context.
    - ACK045 [ ] Read returns the specified JSON or redirect according to request expectations.
    - ACK046 [ ] Repeated reads do not change updated_at or produce duplicate events.
    - ACK047 [ ] Cross-tenant conversation UUIDs behave as not found.
- TASK013:
    - ACK048 [ ] Human outbound messages clear unread_count.
    - ACK049 [ ] AI-assigned, unassigned, and paused non-human conversations transfer to the sending human under the stated conditions.
    - ACK050 [ ] An existing human assignment is not unnecessarily reassigned.
    - ACK051 [ ] Internal notes do not trigger outbound takeover.
    - ACK052 [ ] Existing error responses remain compatible and takeover events are post-commit.
- TASK014:
    - ACK053 [ ] All supported filters compose on one tenant-scoped query.
    - ACK054 [ ] The unassigned tab includes paused handoffs with missing, inactive, deleted, or non-human effective assignments.
    - ACK055 [ ] Human classification takes precedence over the pause flag.
    - ACK056 [ ] Expiring and expired boundaries use deterministic time and the exact four-hour threshold.
    - ACK057 [ ] Search input cannot introduce wildcard expansion or SQL injection and never searches message bodies.
- TASK015:
    - ACK058 [ ] Index and Show return consistent filtered lists and additive conversation fields.
    - ACK059 [ ] Tab counts respect every base filter but remain independent of the selected tab.
    - ACK060 [ ] The four tab counts are calculated by one aggregate query.
    - ACK061 [ ] filtered_total always equals pagination.total.
    - ACK062 [ ] Existing frontend consumers remain compatible without production frontend changes.
- TASK016:
    - ACK063 [ ] Show returns no more than the latest 50 turns with real joined message UUIDs where available.
    - ACK064 [ ] Missing joined messages or agents do not remove the trace row.
    - ACK065 [ ] Index responses omit ai_turn_traces rather than returning an empty placeholder.
    - ACK066 [ ] Trace JSON contains only the allowlisted public fields and sanitized values.

## End Reviewer List
