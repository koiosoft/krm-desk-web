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
Harden WhatsApp ingestion, messaging, media handling, tenant isolation, response contracts, and conversation UI behavior without schema changes or deferred Sprint 2B work.

## Key Artifacts (to focus on)
- **Files**: config/media.go, inbox/whatsapp.go, handlers/webhook/handler.go, handlers/conversations/store.go, handlers/conversations/messages.go, handlers/conversations/index.go, jobs/download_whatsapp_media.go, jobs/process_incoming_message.go, jobs/process_whatsapp_status.go, resources/js/pages/Conversations/Index.tsx, resources/js/types/conversation.ts, tests/feature/webhooks_test.go, tests/feature/whatsapp_messaging_test.go, config/media_test.go, inbox/whatsapp_test.go, handlers/webhook/handler_test.go, handlers/conversations/store_test.go, handlers/conversations/messages_test.go, handlers/conversations/index_test.go, jobs/download_whatsapp_media_test.go, jobs/process_incoming_message_test.go, jobs/process_whatsapp_status_test.go
- **Classes/Interfaces**: MediaHostAllowlist, WhatsAppDriver, SendOutgoingMessageJob, DownloadWhatsAppMediaJob, MessageProp, PaginationLink, MessageComposer
- **Configuration**: SESSION_DRIVER, phone_number_id, waba_id

## Task List

- TASK001 [ ] Enforce production-safe media URL and allowlist validation in config/media.go. [ASSET: ./assets/TASK001_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, validation-and-input]
- TASK002 [ ] Harden authenticated media downloads and redirect handling in inbox/whatsapp.go. [ASSET: ./assets/TASK002_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK003 [ ] Use detected file content as the sole outbound media MIME authority in inbox/whatsapp.go. [ASSET: ./assets/TASK003_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK004 [ ] Filter webhook entries and changes against the resolved inbox identity in handlers/webhook/handler.go. [ASSET: ./assets/TASK004_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, validation-and-input, queues-and-workflows]
- TASK005 [ ] Make webhook acknowledgments reflect successful Redis dispatch in handlers/webhook/handler.go. [ASSET: ./assets/TASK005_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, queues-and-workflows]
- TASK006 [ ] Remove reserved client metadata at both conversation and message creation boundaries. [ASSET: ./assets/TASK006_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, validation-and-input]
- TASK007 [ ] Remove client-metadata recipient trust from SendOutgoingMessageJob. [CONTEXT_REQUIRED: The source file defining SendOutgoingMessageJob and its existing authoritative recipient-resolution fields were not supplied; identify that single source file before editing.] [ASSET: ./assets/TASK007_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, queues-and-workflows, database-and-models]
- TASK008 [ ] Derive conversation interaction type from the resolved inbox channel in handlers/conversations/store.go. [ASSET: ./assets/TASK008_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, database-and-models]
- TASK009 [ ] Exclude inactive and deleted inboxes during message creation in handlers/conversations/messages.go. [ASSET: ./assets/TASK009_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, database-and-models]
- TASK010 [ ] Delete media files that lose the attachment update race in jobs/download_whatsapp_media.go. [ASSET: ./assets/TASK010_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, queues-and-workflows, database-and-models]
- TASK011 [ ] Handle duplicate inbound media inserts without aborting the message transaction in jobs/process_incoming_message.go. [ASSET: ./assets/TASK011_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, queues-and-workflows, database-and-models]
- TASK012 [ ] Clamp inbound event timestamps in jobs/process_incoming_message.go. [ASSET: ./assets/TASK012_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, queues-and-workflows]
- TASK013 [ ] Restrict status updates to the correct outbound message and suppress repeated failures in jobs/process_whatsapp_status.go. [ASSET: ./assets/TASK013_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, queues-and-workflows, database-and-models]
- TASK014 [ ] Sanitize MessageProp.last_error consistently in conversation list and message responses. [ASSET: ./assets/TASK014_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, inertia-frontend]
- TASK015 [ ] Add explicit tenant constraints to applicable conversation-list joins in handlers/conversations/index.go. [ASSET: ./assets/TASK015_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, database-and-models]
- TASK016 [ ] Preserve explicit clearing of the nonsecret phone_number_id field in MergeWhatsAppConfig. [CONTEXT_REQUIRED: The source file defining MergeWhatsAppConfig and its existing tests were not supplied; identify the defining source file before editing.] [ASSET: ./assets/TASK016_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, validation-and-input]
- TASK017 [ ] Make pagination gap links use an explicit null page. [CONTEXT_REQUIRED: Confirm the source file defining gapLink; the requirements associate pagination work with handlers/conversations/index.go but do not supply the actual definition.] [ASSET: ./assets/TASK017_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, inertia-frontend]
- TASK018 [ ] Reset MessageComposer identity when switching conversations in resources/js/pages/Conversations/Index.tsx. [ASSET: ./assets/TASK018_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]

## End Task List

## Unit Test List

- UNIT001 [ ] In config/media_test.go, cover implicit and explicit HTTPS port 443, rejected production nonstandard ports and schemes, private/link-local/loopback IPv4 and IPv6 destinations, allowlist normalization, and explicitly enabled loopback test ports.
- UNIT002 [ ] In inbox/whatsapp_test.go, verify the initial validated media request includes the bearer token, same-host equivalent effective ports are handled consistently, different hosts/subdomains/effective ports receive no Authorization, every redirect is revalidated, excessive redirects fail, and the shared client remains unchanged. Use offline transports or httptest.Server.
- UNIT003 [ ] In inbox/whatsapp_test.go, upload content whose magic-byte MIME disagrees with att.MimeType and assert the outbound request uses detectedMIME exclusively.
- UNIT004 [ ] In handlers/webhook/handler_test.go, normalize mixed matching and mismatching phone/account entries and changes; assert only resolved-inbox items survive and waba_id matching is conditional on inbox configuration.
- UNIT005 [ ] In handlers/webhook/handler_test.go, use a queue fake to cover complete dispatch success, zero eligible jobs, first-dispatch failure, and partial dispatch followed by failure; assert actual queued counts on success and HTTP 500 on any failure.
- UNIT006 [ ] In handlers/conversations/store_test.go and handlers/conversations/messages_test.go, submit whatsapp_* and wa_* keys plus exact to and wa_id keys alongside ordinary metadata; assert reserved values are stripped and ordinary values remain.
- UNIT007 [ ] In the test file adjacent to the confirmed SendOutgoingMessageJob source, cover conflicting legacy to and wa_id metadata and assert recipient resolution uses only authoritative application data. The implementation and test paths require source discovery.
- UNIT008 [ ] In handlers/conversations/store_test.go, verify email, livechat, and other channels map respectively to email, livechat, and direct_message despite conflicting request interaction types.
- UNIT009 [ ] In handlers/conversations/messages_test.go, cover active, inactive, and soft-deleted inbox lookups and assert unavailable inboxes cannot create or enqueue messages.
- UNIT010 [ ] In jobs/download_whatsapp_media_test.go, use t.TempDir() to verify affected == 0 removes only the newly written file, while successful updates and an existing winning attachment file remain intact.
- UNIT011 [ ] In jobs/process_incoming_message_test.go, cover newly inserted versus conflict-skipped attachment results and assert only a newly inserted nonzero attachment identifier causes download dispatch.
- UNIT012 [ ] In jobs/process_incoming_message_test.go, freeze the reference time and test timestamps below, at, within, and above the inclusive [now - 24h, now] interval.
- UNIT013 [ ] In jobs/process_whatsapp_status_test.go, verify an incoming failed status returns false for an already failed message, and retain coverage for out-of-order sent, delivered, read, and failed transitions.
- UNIT014 [ ] In handlers/conversations/index_test.go and handlers/conversations/messages_test.go, serialize last_error values containing stack traces, internal identifiers, and token/secret strings; assert none of the sensitive values appear in response props.
- UNIT015 [ ] In the test file adjacent to the confirmed MergeWhatsAppConfig source, distinguish omitted, explicitly empty, and nonempty phone_number_id inputs and verify secret preservation remains unchanged. The exact test path requires source discovery.
- UNIT016 [ ] In the test file adjacent to the confirmed gapLink implementation, assert gap links serialize an explicit null page and ordinary page links retain numeric values. The exact test path requires source discovery.

## End Unit Test List

## Integration Test List

- INT001 [ ] In tests/feature/webhooks_test.go, set SESSION_DRIVER=redis, snapshot namespaced session keys, exercise valid GET and signed POST webhook requests, and assert zero new Redis session keys. Use isolated Redis queue namespaces and never FlushDB on Redis DB 0.
- INT002 [ ] In tests/feature/webhooks_test.go, send correctly signed mixed-inbox and mixed-account payloads through real routing and assert only matching items reach the isolated Redis queue; verify dispatch failure returns HTTP 500 rather than HTTP 202.
- INT003 [ ] In tests/feature/whatsapp_messaging_test.go, exercise a signed inbound webhook through an isolated Redis queue and worker, serve media metadata and download responses through offline httptest.Server endpoints, and verify the attachment becomes ready with a real file under t.TempDir().
- INT004 [ ] In tests/feature/whatsapp_messaging_test.go, process concurrent or repeated tenant/media inserts against the existing partial unique index; verify the message transaction commits, only inserted attachments dispatch downloads, and no zero attachment identifier enters the queue.
- INT005 [ ] In tests/feature/whatsapp_messaging_test.go, exercise outbound text sending and the two-step media upload/send flow against httptest.Server; assert wamid persistence, content-derived upload MIME, authoritative recipient selection, and no reserved client metadata persistence.
- INT006 [ ] In tests/feature/whatsapp_messaging_test.go, deliver out-of-order sent, delivered, read, and failed callbacks, including repeated failed callbacks and an inbound message sharing an external identifier; assert only the correct tenant/inbox outbound message changes and existing status-order rules hold.
- INT007 [ ] In tests/feature/whatsapp_messaging_test.go, seed an expired twenty-four-hour messaging window and assert outbound messaging is blocked while internal_note creation remains allowed.
- INT008 [ ] In tests/feature/whatsapp_messaging_test.go, seed KOIOSOFT and DEMO Tenant and verify isolation of events, conversation-list joins, messages, attachments, status updates, media identifiers, and queued work while krm_app has rolbypassrls = false.
- INT009 [ ] In tests/feature/whatsapp_messaging_test.go, verify conversation channel-to-interaction mapping and rejection of message creation through inactive or deleted inboxes using real HTTP handlers and tenant-scoped persistence.
- INT010 [ ] In tests/feature/whatsapp_messaging_test.go, verify conversation list and message response contracts never expose internal error text, stack traces, identifiers, or credentials through last_error, and pagination gap responses contain an explicit null page.

## End Integration Test List

## UI Test List

- UIT001 [ ] Manually verify resources/js/pages/Conversations/Index.tsx by entering unsent composer state in one conversation and switching to another; assert the composer remounts without leaking the previous conversation's local state. The input execution_flags.run_ui is true despite the requirements' run_ui: false assumption; use a manual browser check without Playwright, vitest, or jsdom.
- UIT002 [ ] Manually verify conversation pagination renders gap links with null pages without selecting an invalid page, and client-safe message errors do not display internal details. Keep this check offline and do not introduce prohibited UI test tooling.

## End UI Test List

## Reviewer List

- TASK001:
    - ACK001 [ ] Production validation rejects non-HTTPS destinations, nonstandard ports, and private, link-local, or loopback IP destinations.
    - ACK002 [ ] Allowlist normalization cannot bypass the URL port and address restrictions.
    - ACK003 [ ] Explicit test-mode loopback destinations support arbitrary httptest.Server ports without relaxing production validation.
- TASK002:
    - ACK004 [ ] The initial validated media GET carries the bearer token.
    - ACK005 [ ] Different hosts, subdomains, or effective ports never receive Authorization through redirects.
    - ACK006 [ ] Every redirect is validated and excessive redirect chains fail.
    - ACK007 [ ] Creating or using the download client leaves the shared client's fields and redirect policy unchanged.
- TASK003:
    - ACK008 [ ] Upload content type and MIME-dependent behavior use detectedMIME even when att.MimeType disagrees.
    - ACK009 [ ] Client-provided attachment MIME metadata cannot override content detection.
- TASK004:
    - ACK010 [ ] A valid signature alone cannot cause another inbox's phone-number events to be queued.
    - ACK011 [ ] Configured account mismatches are discarded.
    - ACK012 [ ] Mixed payloads retain matching items and discard mismatched items without cross-tenant dispatch.
- TASK005:
    - ACK013 [ ] Dispatch occurs outside the completed tenant-only transaction.
    - ACK014 [ ] Failure of any dispatch produces an HTTP 500 response, including failure after an earlier successful dispatch.
    - ACK015 [ ] Successful responses report the real queued count, including zero when no eligible items remain.
- TASK006:
    - ACK016 [ ] Neither creation endpoint persists client-supplied reserved metadata.
    - ACK017 [ ] Nonreserved channel metadata remains available.
    - ACK018 [ ] Reserved prefixes cannot be used to tamper with WhatsApp delivery state or recipient routing.
- TASK007:
    - ACK019 [ ] Client metadata cannot redirect an outbound message to a different recipient.
    - ACK020 [ ] Persisted legacy metadata containing to or wa_id does not influence recipient selection.
    - ACK021 [ ] Legitimate outbound messages continue to use the existing authoritative recipient relationship.
- TASK008:
    - ACK022 [ ] Email conversations persist interaction_type email.
    - ACK023 [ ] Livechat conversations persist interaction_type livechat.
    - ACK024 [ ] Other channels persist interaction_type direct_message regardless of conflicting request input.
- TASK009:
    - ACK025 [ ] Active, nondeleted inboxes retain normal message creation behavior.
    - ACK026 [ ] Inactive or soft-deleted inboxes cannot create or enqueue new outgoing messages.
    - ACK027 [ ] The inbox lookup remains tenant-scoped.
- TASK010:
    - ACK028 [ ] An affected == 0 result leaves no newly created orphan file.
    - ACK029 [ ] A successful attachment update retains its file.
    - ACK030 [ ] A losing worker does not remove an existing winning attachment file.
- TASK011:
    - ACK031 [ ] A duplicate tenant/media pair does not abort the inbound message transaction.
    - ACK032 [ ] Only newly inserted attachments with valid identifiers cause download dispatch.
    - ACK033 [ ] The same external media identifier remains independently usable by different tenants.
    - ACK034 [ ] The source contract does not claim guaranteed idempotency for messages without external_message_id.
    - ACK035 [ ] No migration is introduced.
- TASK012:
    - ACK036 [ ] Future timestamps resolve to now.
    - ACK037 [ ] Timestamps older than twenty-four hours resolve to now minus twenty-four hours.
    - ACK038 [ ] Timestamps within the inclusive interval remain unchanged.
- TASK013:
    - ACK039 [ ] Inbound messages with a matching external identifier are never updated by delivery status jobs.
    - ACK040 [ ] Available inbox identity constrains status lookup in addition to tenant identity.
    - ACK041 [ ] A repeated failed status does not reapply an already failed state.
    - ACK042 [ ] Existing out-of-order status protections remain intact.
- TASK014:
    - ACK043 [ ] Both response surfaces use a consistent safe last_error policy.
    - ACK044 [ ] Internal error text, stack traces, identifiers, and credentials are absent from serialized last_error values.
    - ACK045 [ ] Sanitization does not introduce sensitive logging or broadcasts.
- TASK015:
    - ACK046 [ ] Applicable joins between tenant-owned rows include tenant identity in their ON clauses.
    - ACK047 [ ] Conversation list results cannot contain another tenant's related data.
    - ACK048 [ ] krm_app retains rolbypassrls = false and no schema changes are introduced.
- TASK016:
    - ACK049 [ ] An explicit empty phone_number_id clears the previous value.
    - ACK050 [ ] An omitted phone_number_id retains existing omission semantics.
    - ACK051 [ ] Secret-field preservation behavior is unchanged.
- TASK017:
    - ACK052 [ ] Every gap link contains page with the explicit value null.
    - ACK053 [ ] Normal pagination links retain numeric page values.
    - ACK054 [ ] Pagination output satisfies the existing number | null contract without weakening its type.
- TASK018:
    - ACK055 [ ] MessageComposer is keyed by the selected conversation UUID.
    - ACK056 [ ] Switching conversations remounts the composer instead of retaining another conversation's local state.
    - ACK057 [ ] Rendering the same conversation does not introduce unnecessary identity changes.

## End Reviewer List
