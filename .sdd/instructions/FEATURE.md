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
Introduce an injectable realtime broadcaster port, centralize inbox channel capabilities, and restore warning-free frontend checks while preserving event contracts, post-commit behavior, and existing UI behavior.

## Key Artifacts (to focus on)
- **Files**: ws/broadcast.go, ws/broadcaster.go, ws/recording_broadcaster.go, ws/broadcast_test.go, ws/recording_broadcaster_test.go, jobs/broadcaster.go, jobs/export_test.go, jobs/check_agent_offline.go, jobs/download_whatsapp_media.go, jobs/process_ai_turn_job.go, jobs/process_incoming_message.go, jobs/process_whatsapp_status.go, jobs/send_outgoing_message.go, jobs/broadcaster_test.go, handlers/conversations/broadcaster.go, handlers/conversations/actions.go, handlers/conversations/messages.go, handlers/conversations/store.go, handlers/conversations/broadcaster_test.go, handlers/presence/broadcaster.go, handlers/presence/presence.go, handlers/presence/broadcaster_test.go, models/inbox.go, models/inbox_channel_capabilities_test.go, inbox/channel_driver.go, inbox/channel_driver_test.go, handlers/inboxes/index.go, handlers/inboxes/store.go, handlers/inboxes/update.go, tests/feature/inboxes_test.go, tests/feature/ai_rls_test.go, resources/js/pages/Conversations/Index.pagination-errors.test.tsx, resources/js/pages/Conversations/Index.hardening-regression.test.tsx, resources/js/pages/Inboxes/Index.hardening-regression.test.tsx, resources/js/lib/realtime.test.ts
- **Classes/Interfaces**: ws.Broadcaster, ws.ReverbBroadcaster, ws.RecordingBroadcaster, services.AITurnPostCommitDispatchers
- **Configuration**: (none)

## Task List

- TASK001 [ ] Implement the broadcaster interface, default provider, and Reverb delegation in ws/broadcaster.go and ws/broadcast.go. [CONTEXT_REQUIRED: Existing publisher bodies and validation rules were not supplied; inspect them before moving their implementation.] [ASSET: ./assets/TASK001_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, queues-and-workflows]
- TASK002 [ ] Implement the thread-safe recording adapter in ws/recording_broadcaster.go. [ASSET: ./assets/TASK002_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, queues-and-workflows]
- TASK003 [ ] Add race-free job broadcaster resolution in jobs/broadcaster.go. [ASSET: ./assets/TASK003_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, queues-and-workflows]
- TASK004 [ ] Route message-sent job emission through the broadcaster in jobs/send_outgoing_message.go and jobs/process_whatsapp_status.go. [CONTEXT_REQUIRED: Current wrapper implementation, status emitter call sites, and error handling were not supplied.] [ASSET: ./assets/TASK004_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, queues-and-workflows]
- TASK005 [ ] Route received-message and attachment job wrappers through the broadcaster in jobs/process_incoming_message.go and jobs/download_whatsapp_media.go. [CONTEXT_REQUIRED: Current wrapper implementations and their error-handling behavior were not supplied.] [ASSET: ./assets/TASK005_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, queues-and-workflows]
- TASK006 [ ] Inject broadcaster calls into AI-turn post-commit dispatchers in jobs/process_ai_turn_job.go. [CONTEXT_REQUIRED: The callback bodies and surrounding retry behavior were not supplied.] [ASSET: ./assets/TASK006_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, queues-and-workflows]
- TASK007 [ ] Route offline-agent job events through the broadcaster in jobs/check_agent_offline.go. [CONTEXT_REQUIRED: Existing publisher call sites and transaction boundaries were not supplied.] [ASSET: ./assets/TASK007_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, queues-and-workflows]
- TASK008 [ ] Add synchronized broadcaster resolvers for conversation and presence handlers in handlers/conversations/broadcaster.go and handlers/presence/broadcaster.go. [ASSET: ./assets/TASK008_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK009 [ ] Route conversation action and message events through handler broadcaster resolution in handlers/conversations/actions.go and handlers/conversations/messages.go. [CONTEXT_REQUIRED: Existing emitter implementations, validation, and error-handling paths were not supplied.] [ASSET: ./assets/TASK009_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK010 [ ] Route conversation creation events through the broadcaster in handlers/conversations/store.go. [CONTEXT_REQUIRED: Existing creation publisher calls and transaction boundaries were not supplied.] [ASSET: ./assets/TASK010_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK011 [ ] Route presence events through the broadcaster in handlers/presence/presence.go. [CONTEXT_REQUIRED: Existing presence publisher calls and error-handling paths were not supplied.] [ASSET: ./assets/TASK011_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK012 [ ] Centralize supported channels and declarative capabilities in models/inbox.go. [CONTEXT_REQUIRED: Existing channel constants, configuration projection logic, and external-configuration capability values were not supplied.] [ASSET: ./assets/TASK012_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK013 [ ] Consume model-owned channel definitions in inbox/channel_driver.go. [CONTEXT_REQUIRED: Existing driver registry, capability declarations, and unknown-channel handling were not supplied.] [ASSET: ./assets/TASK013_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK014 [ ] Use canonical channel capabilities in inbox listing and creation handlers in handlers/inboxes/index.go and handlers/inboxes/store.go. [CONTEXT_REQUIRED: Existing validation and safe configuration projection implementations were not supplied.] [ASSET: ./assets/TASK014_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, inertia-frontend, validation-and-input]
- TASK015 [ ] Use canonical channel capabilities in handlers/inboxes/update.go. [CONTEXT_REQUIRED: Existing update validation and configuration projection implementations were not supplied.] [ASSET: ./assets/TASK015_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, inertia-frontend, validation-and-input]
- TASK016 [ ] Refactor warning-producing expressions in resources/js/pages/Conversations/Index.pagination-errors.test.tsx without changing test coverage. [CONTEXT_REQUIRED: The eight warning locations and current assertions were not supplied.] [ASSET: ./assets/TASK016_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]

## End Task List

## Unit Test List

- UNIT001 [ ] Expand ws/broadcast_test.go to cover unit-level assertions for all ten methods through ReverbBroadcaster and the compatibility package functions, preserving existing tests and checking exact event names, channel templates, snake_case payloads, and absence of internal identifiers, secrets, raw embeddings, and private disk paths.
- UNIT002 [ ] In ws/broadcast_test.go, verify transactional publishers retain ws.ErrUncommittedTransaction when db.InTransaction(ctx) is true and PublishTyping retains BroadcastNow() == true.
- UNIT003 [ ] Add ws/recording_broadcaster_test.go for all ten recorded event types, Events() snapshot isolation, global error injection, individual-call error injection, and concurrent recording, inspection, and error configuration without external transport.
- UNIT004 [ ] Extend jobs/export_test.go with the synchronized WithBroadcaster override returning func() and add jobs/broadcaster_test.go to verify default fallback, override restoration, and concurrent resolver access without unsynchronized global writes.
- UNIT005 [ ] Add offline cases in jobs/broadcaster_test.go using RecordingBroadcaster for the message-sent, message-received, and attachment-updated wrappers, WhatsApp status reuse, offline-agent emission, and AI-turn dispatcher callbacks; assert exact channels, event names, payloads, and existing handling of injected broadcast errors.
- UNIT006 [ ] Add handlers/conversations/broadcaster_test.go and handlers/presence/broadcaster_test.go with synchronized restore-closure helpers; verify resolver fallback, override restoration, offline recording of each handler emitter, controlled broadcast errors, and unchanged typing behavior in handlers/conversations/ (presence has no Typing emitter). Do not add package-level tests under handlers/inboxes/.
- UNIT007 [ ] Add models/inbox_channel_capabilities_test.go to assert the exact ordered supported-channel list, positive and unsupported-channel membership cases, webhook support only for WhatsApp, and coherence between canonical external-configuration metadata and existing safe projection behavior.
- UNIT008 [ ] Extend or add inbox/channel_driver_test.go to compare model and driver support and capability flags one-to-one across email, livechat, whatsapp, meta, and mercadolibre, and verify unsupported values retain inbox.ErrUnknownChannel.
- UNIT009 [ ] Run go test -race ./ws/... ./inbox/... ./models/... ./jobs/... ./handlers/... to validate recorder synchronization, resolver access, test override restoration, and existing package behavior under the race detector.

## End Unit Test List

## Integration Test List

- INT001 [ ] Preserve and extend only the framework-backed integration cases in ws/broadcast_test.go requiring broadcasttest.Fake and tests.New(t) (outside UNIT001's unit assertions); confirm the Reverb adapter and compatibility wrappers dispatch the existing transport contracts without a live Reverb service.
- INT002 [ ] Exercise actual transaction boundaries for job and conversation-handler emission using focused cases in jobs/broadcaster_test.go and handlers/conversations/broadcaster_test.go: verify successful commit precedes publication and rollback or failed persistence does not emit transactional events.
- INT003 [ ] Exercise AI-turn post-commit dispatch through jobs/broadcaster_test.go and existing persistence integration coverage; verify injected internal-note and conversation-update publication while retaining retry pointer reuse, KnowledgeRetriever behavior, RAG telemetry, and the absence of open transactions during external HTTP calls, without modifying services/.
- INT004 [ ] Use tests/feature/inboxes_test.go as the database-backed regression safety net for listing, creation, and update across the five channel definitions; verify backend webhook_url is exposed only for WhatsApp, has_secret remains boolean, deleted_at behavior is preserved, unsupported channels retain HTTP 422 semantics, and secrets remain absent.
- INT005 [ ] Run tests/feature/ai_rls_test.go to confirm all nineteen tenant-scoped tables retain ENABLE and FORCE ROW LEVEL SECURITY; verify no migrations, RLS changes, or seeders were added and the latest migration remains 2024_01_01_000180_add_ai_models_timeout_ms_check.go.
- INT006 [ ] Execute the backend CLI handoff gates and require zero exit status: go build ./..., go vet ./..., make test, and env -i PATH HOME DATABASE_URL=$DB_TEST_URL go test -count=1 ./....
- INT007 [ ] Execute npm run types:check, npm run check, npm run build, and npm run build:ssr with zero exit status; require npm run check to report zero errors and zero warnings. Inspect git diff --name-only -- resources/js/ and require every changed frontend path to end in .test.ts or .test.tsx, with no production frontend or linter configuration changes.

## End Integration Test List

## UI Test List

- UIT001 [ ] Verify or extend resources/js/pages/Inboxes/Index.hardening-regression.test.tsx under Vitest with jsdom. Render backend-shaped inbox props for all five channels and assert webhook_url is supplied only for WhatsApp rather than validating only the client-side getInboxWebhookUrl fallback.
- UIT002 [ ] Run and, where coverage is missing, extend resources/js/pages/Conversations/Index.pagination-errors.test.tsx and resources/js/pages/Conversations/Index.hardening-regression.test.tsx under Vitest with jsdom; verify pagination-error and existing hardening behavior remains unchanged after the typed-spy and string-narrowing remediation.
- UIT003 [ ] Add resources/js/lib/realtime.test.ts (new file) under Vitest with jsdom; assert unchanged realtime channel subscriptions, event names, and snake_case payload handling for the preserved backend contracts without editing resources/js/lib/realtime.ts.
- UIT004 [ ] Execute all UI regression validation exclusively with npx vitest run using jsdom and require zero exit status; do not introduce Playwright, Cypress, Puppeteer, or other headless browser tooling, and limit frontend edits to test files.

## End UI Test List

## Reviewer List

- TASK001:
    - ACK001 [ ] Both existing package functions and ReverbBroadcaster expose all ten publishers with identical typed inputs and error behavior.
    - ACK002 [ ] ReverbBroadcaster satisfies Broadcaster at compile time and owns publisher validation and transport dispatch.
    - ACK003 [ ] Default resolution is race-free and always supplies a usable ReverbBroadcaster fallback.
    - ACK004 [ ] Existing event names, channels, payloads, transaction guards, and typing behavior remain unchanged.
- TASK002:
    - ACK005 [ ] RecordingBroadcaster satisfies the complete interface at compile time and operates without external transport or a framework test client.
    - ACK006 [ ] Concurrent recording, event inspection, and error configuration produce no data races.
    - ACK007 [ ] Tests can inspect channel, event name, and payload and can inject global or individual-call failures.
    - ACK008 [ ] Modifying an event snapshot cannot mutate recorder-owned state.
- TASK003:
    - ACK009 [ ] Job code can resolve a usable broadcaster without configuring a test override.
    - ACK010 [ ] Override installation, resolution, and restoration access shared state through synchronization.
    - ACK011 [ ] Publisher calls occur outside resolver synchronization locks.
- TASK004:
    - ACK012 [ ] Both outgoing-message and WhatsApp-status paths publish message-sent events through the injected broadcaster.
    - ACK013 [ ] The existing internal wrapper remains compatible with its callers.
    - ACK014 [ ] Transaction boundaries and existing failure-handling behavior are unchanged.
- TASK005:
    - ACK015 [ ] An injected RecordingBroadcaster observes received-message and attachment-updated events through the existing wrappers.
    - ACK016 [ ] Neither wrapper publishes before its transaction commits.
    - ACK017 [ ] Inbound processing and media download behavior remain unchanged apart from broadcaster resolution.
- TASK006:
    - ACK018 [ ] Both AI-turn callbacks use the injected broadcaster and retain their existing error propagation.
    - ACK019 [ ] AI-turn persistence, retry pointer reuse, retrieval, and telemetry behavior remain unchanged.
    - ACK020 [ ] No services/ files are modified and no broadcast is moved before commit.
- TASK007:
    - ACK021 [ ] Every domain publish in the offline-agent job resolves the injectable broadcaster.
    - ACK022 [ ] Offline-agent behavior, event contents, and transaction discipline remain unchanged.
- TASK008:
    - ACK023 [ ] Each handler package resolves a production broadcaster without an override.
    - ACK024 [ ] Concurrent override access and resolution are race-free.
    - ACK025 [ ] Resolver locks are not held while executing broadcaster methods.
- TASK009:
    - ACK026 [ ] All domain emissions in both files are observable through an injected RecordingBroadcaster.
    - ACK027 [ ] Response contracts and event payloads are unchanged.
    - ACK028 [ ] Transactional events occur only after commit and typing remains ephemeral.
- TASK010:
    - ACK029 [ ] Conversation creation emits through the configured broadcaster after commit.
    - ACK030 [ ] Existing response and failure behavior are unchanged.
    - ACK031 [ ] Published payloads retain the existing public identifiers and exclude internal data.
- TASK011:
    - ACK032 [ ] Presence events use the injected broadcaster with a safe production fallback.
    - ACK033 [ ] Presence responses and event contents remain unchanged.
    - ACK034 [ ] Availability updates remain strictly post-COMMIT (PublishTyping does not exist in handlers/presence/presence.go and is covered by TASK009/ACK028).
- TASK012:
    - ACK035 [ ] The canonical supported list contains exactly the five specified channels in the specified order.
    - ACK036 [ ] Channel support, webhook capability, and external-configuration projection use one model-owned definition.
    - ACK037 [ ] Only WhatsApp supports webhook_url and existing safe configuration behavior remains unchanged.
    - ACK038 [ ] No import cycle or database change is introduced.
- TASK013:
    - ACK039 [ ] Driver support and capability reporting agree with model definitions for all five channels.
    - ACK040 [ ] Unsupported channels retain the existing error identity and HTTP semantics.
    - ACK041 [ ] No import cycle, new channel driver, or WhatsApp protocol change is introduced.
- TASK014:
    - ACK042 [ ] Listing and creation consume canonical model-owned channel support and capabilities.
    - ACK043 [ ] WhatsApp alone receives webhook_url in backend props.
    - ACK044 [ ] Existing validation, safe configuration projection, and response shapes remain unchanged.
- TASK015:
    - ACK045 [ ] Update validation and projection use the canonical channel definitions.
    - ACK046 [ ] Webhook visibility, secret indicators, and soft-delete behavior remain unchanged.
    - ACK047 [ ] The handler continues to reject unsupported channels using existing semantics.
- TASK016:
    - ACK048 [ ] All eight pre-existing warnings are eliminated and npm run check reports zero errors and zero warnings.
    - ACK049 [ ] The same pagination-error scenarios and assertion strength are retained.
    - ACK050 [ ] No lint suppression, removed test, production frontend edit, or linter configuration change is introduced.

## End Reviewer List
