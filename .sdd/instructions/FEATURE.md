---
protocol: FEATURE
mode_auto: true
run_unit: true
run_integration: true
run_ui: false
run_dod: true
code_context_lines: 200
---
## Current Objective
Implement secure multi-tenant WhatsApp webhooks, real Cloud API messaging, private attachments, delivery tracking, and messaging-window support with a minimal Inertia frontend.

## Key Artifacts (to focus on)
- **Files**: database/migrations/extend_conversations_for_external_messaging.go, database/migrations/create_attachments.go, database/migrations/create_webhook_routing_indexes.go, models/conversation.go, models/attachment.go, models/inbox.go, inbox/config.go, inbox/whatsapp.go, inbox/driver.go, services/media_storage.go, services/local_media_storage.go, services/attachment_validation.go, services/contact_resolver.go, config/media.go, .env.example, .gitignore, bootstrap/app.go, routes/webhooks.go, routes/web.go, handlers/webhook/handler.go, handlers/attachment/show.go, handlers/conversation/store_message.go, handlers/inbox/store.go, handlers/inbox/update.go, jobs/process_incoming_message.go, jobs/download_whatsapp_media.go, jobs/process_whatsapp_status.go, jobs/send_outgoing_message.go, conversation/events.go, resources/js/types/inbox.ts, resources/js/types/conversation.ts, resources/js/pages/Inboxes/Index.tsx, resources/js/pages/Conversations/Index.tsx, services/media_storage_test.go, services/attachment_validation_test.go, inbox/config_test.go, inbox/whatsapp_test.go, handlers/webhook/handler_test.go, jobs/process_incoming_message_test.go, jobs/download_whatsapp_media_test.go, jobs/process_whatsapp_status_test.go, jobs/send_outgoing_message_test.go, tests/feature/attachments_test.go, tests/feature/webhooks_test.go, tests/feature/whatsapp_messaging_test.go, tests/feature/inboxes_test.go
- **Classes/Interfaces**: Attachment, Conversation, Inbox, MediaStorage, LocalMediaStorage, WhatsAppDriver, ProcessIncomingMessageJob, DownloadWhatsAppMediaJob, ProcessWhatsAppStatusJob, SendOutgoingMessageJob, TenantContext
- **Configuration**: MEDIA_DISK, MAX_ATTACHMENT_BYTES, WHATSAPP_API_VERSION, APP_KEY, APP_PREVIOUS_KEYS

## Task List

- TASK001 [ ] Add the conversation messaging anchors and message lookup index in database/migrations/extend_conversations_for_external_messaging.go. [CONTEXT_REQUIRED: Existing migration registration, naming conventions, and conversation schema were not supplied; the path is proposed.] [ASSET: ./assets/TASK001_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK002 [ ] Create the tenant-isolated attachment schema in database/migrations/create_attachments.go. [CONTEXT_REQUIRED: Migration registration and runtime-role grant conventions were not supplied; the path is proposed.] [ASSET: ./assets/TASK002_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK003 [ ] Create secret-free webhook routing indexes and synchronization triggers in database/migrations/create_webhook_routing_indexes.go. [CONTEXT_REQUIRED: Existing tenant/inbox schema and migration conventions were not supplied; the path is proposed.] [ASSET: ./assets/TASK003_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK004 [ ] Add attachment and conversation model support in models/attachment.go and models/conversation.go. [CONTEXT_REQUIRED: Existing Conversation model contents and relationship/serialization conventions were not supplied.] [ASSET: ./assets/TASK004_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK005 [ ] Implement the private media storage abstraction and local disk in services/media_storage.go and services/local_media_storage.go. [ASSET: ./assets/TASK005_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK006 [ ] Implement reusable attachment content validation in services/attachment_validation.go. [ASSET: ./assets/TASK006_spec.md]
## SKILLS_REQUIRED: [validation-and-input, writing-laravel-go-apps]
- TASK007 [ ] Wire media and WhatsApp environment configuration in config/media.go and .env.example. [CONTEXT_REQUIRED: Configuration registration, attachment-size default, API-version default, and production media-host allowlist were not supplied.] [ASSET: ./assets/TASK007_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK008 [ ] Exclude private attachment data from version control in .gitignore. [ASSET: ./assets/TASK008_spec.md]
- TASK009 [ ] Implement encrypted WhatsApp configuration and safe inbox serialization in inbox/config.go and models/inbox.go. [CONTEXT_REQUIRED: Contents of the supplied files and existing configuration/response contracts were not supplied.] [ASSET: ./assets/TASK009_spec.md]
## SKILLS_REQUIRED: [database-and-models, validation-and-input, writing-laravel-go-apps]
- TASK010 [ ] Implement and register the real WhatsApp Cloud API driver in inbox/whatsapp.go and inbox/driver.go. [CONTEXT_REQUIRED: The existing driver interface and factory file path were not supplied; inbox/driver.go is proposed.] [ASSET: ./assets/TASK010_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, validation-and-input]
- TASK011 [ ] Mount exact public stateless webhook routes in routes/webhooks.go and bootstrap/app.go. [CONTEXT_REQUIRED: Existing bootstrap routing and middleware APIs were not supplied.] [ASSET: ./assets/TASK011_spec.md]
## SKILLS_REQUIRED: [auth-and-authorization, writing-laravel-go-apps]
- TASK012 [ ] Implement secure webhook verification and event dispatch in handlers/webhook/handler.go. [ASSET: ./assets/TASK012_spec.md]
## SKILLS_REQUIRED: [auth-and-authorization, validation-and-input, queues-and-workflows, writing-laravel-go-apps]
- TASK013 [ ] Extend incoming-message processing in jobs/process_incoming_message.go. [CONTEXT_REQUIRED: Existing job payload, transaction, idempotency, contact-resolution, and broadcast implementation were not supplied.] [ASSET: ./assets/TASK013_spec.md]
## SKILLS_REQUIRED: [database-and-models, queues-and-workflows, writing-laravel-go-apps]
- TASK014 [ ] Implement attachment download processing in jobs/download_whatsapp_media.go. [ASSET: ./assets/TASK014_spec.md]
## SKILLS_REQUIRED: [database-and-models, queues-and-workflows, validation-and-input, writing-laravel-go-apps]
- TASK015 [ ] Implement monotonic WhatsApp delivery-status processing in jobs/process_whatsapp_status.go. [CONTEXT_REQUIRED: Existing message metadata representation for wa_status was not supplied.] [ASSET: ./assets/TASK015_spec.md]
## SKILLS_REQUIRED: [database-and-models, queues-and-workflows, writing-laravel-go-apps]
- TASK016 [ ] Extend outgoing-message processing in jobs/send_outgoing_message.go. [CONTEXT_REQUIRED: Existing job and sanitizeDeliveryError implementations were not supplied.] [ASSET: ./assets/TASK016_spec.md]
## SKILLS_REQUIRED: [database-and-models, queues-and-workflows, writing-laravel-go-apps]
- TASK017 [ ] Implement private attachment retrieval in handlers/attachment/show.go and routes/web.go. [CONTEXT_REQUIRED: Existing protected-route file and handler conventions were not supplied; routes/web.go is proposed.] [ASSET: ./assets/TASK017_spec.md]
## SKILLS_REQUIRED: [auth-and-authorization, database-and-models, writing-laravel-go-apps]
- TASK018 [ ] Add atomic multipart message creation in handlers/conversation/store_message.go. [CONTEXT_REQUIRED: Existing message handler path, active-agent guard, request transaction, and response implementation were not supplied; the path is proposed.] [ASSET: ./assets/TASK018_spec.md]
## SKILLS_REQUIRED: [auth-and-authorization, database-and-models, validation-and-input, queues-and-workflows, writing-laravel-go-apps]
- TASK019 [ ] Wire WhatsApp inbox create/update validation in handlers/inbox/store.go and handlers/inbox/update.go. [CONTEXT_REQUIRED: Existing POST/PUT handler paths and implementations were not supplied; these paths are proposed.] [ASSET: ./assets/TASK019_spec.md]
## SKILLS_REQUIRED: [auth-and-authorization, validation-and-input, writing-laravel-go-apps]
- TASK020 [ ] Publish safe attachment and messaging-window broadcast data in conversation/events.go. [CONTEXT_REQUIRED: Existing event payload and broadcast implementations were not supplied.] [ASSET: ./assets/TASK020_spec.md]
## SKILLS_REQUIRED: [queues-and-workflows, writing-laravel-go-apps]
- TASK021 [ ] Extend frontend inbox and conversation contracts in resources/js/types/inbox.ts and resources/js/types/conversation.ts. [CONTEXT_REQUIRED: Existing TypeScript type contents were not supplied.] [ASSET: ./assets/TASK021_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK022 [ ] Add dedicated WhatsApp configuration and webhook URL UI in resources/js/pages/Inboxes/Index.tsx. [CONTEXT_REQUIRED: Existing page contents and tenant UUID props were not supplied.] [ASSET: ./assets/TASK022_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK023 [ ] Add attachment composition/rendering and the expired-window banner in resources/js/pages/Conversations/Index.tsx. [CONTEXT_REQUIRED: Existing page, message composition, and realtime update implementations were not supplied.] [ASSET: ./assets/TASK023_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]

## End Task List

## Unit Test List

- UNIT001 [ ] In services/media_storage_test.go, use t.TempDir() to verify Save/Open/Delete, private-root confinement for absolute and traversal paths, and explicit factory errors for s3 and unknown disks.
- UNIT002 [ ] In services/attachment_validation_test.go, verify magic-byte detection including application/ogg, rejection of executable/HTML content disguised by extension or Content-Type, attachment-size boundaries, bounded reads, and filename/header sanitization.
- UNIT003 [ ] In inbox/config_test.go, verify encrypted WhatsApp configuration, existing previous-key support, preservation of empty/omitted update secrets, and secret-free configuration projection.
- UNIT004 [ ] In inbox/whatsapp_test.go, use httptest.Server exclusively to verify text sends, POST /media followed by POST /messages, wamid extraction, authentication handling, sanitized API errors, injectable API version/base URL, and media retrieval host/scheme/redirect restrictions.
- UNIT005 [ ] In handlers/webhook/handler_test.go, verify constant-time challenge/signature comparison behavior, raw-byte HMAC verification, malformed or absent signatures, the 2 MB body limit, supported message/status normalization, and signed unsupported-event no-ops.
- UNIT006 [ ] In jobs/process_incoming_message_test.go, verify media-only input, direct_message normalization, monotonic event-time-plus-24-hour window calculation, repeated wamid handling, and explicit tenant fields in download payloads.
- UNIT007 [ ] In jobs/download_whatsapp_media_test.go, use httptest.Server to exercise two-step retrieval, forbidden initial/redirect targets, explicit timeout behavior, oversized input, MIME spoofing, Ogg acceptance, and sanitized failure transitions without external network access.
- UNIT008 [ ] In jobs/process_whatsapp_status_test.go, verify all out-of-order sent/delivered/read combinations, unknown wamid no-ops, tenant-scoped lookup, and sanitized failed events without adding invalid delivery_status values.
- UNIT009 [ ] In jobs/send_outgoing_message_test.go, verify expired outbound WhatsApp failure with the exact required error, internal-note exemption, non-WhatsApp exemption, text/single-media dispatch, wamid persistence, and credential redaction.

## End Unit Test List

## Integration Test List

- INT001 [ ] In tests/feature/attachments_test.go, run database operations under SET LOCAL ROLE krm_app and assert rolbypassrls = false; verify attachment SELECT, INSERT, UPDATE, and DELETE isolation, cross-tenant update rejection, and identity insertion without an explicit id.
- INT002 [ ] In tests/feature/webhooks_test.go, verify forward-only migration backfills, restored forced RLS, idempotent routing-index population, secret-free index contents, and trigger synchronization for tenant deactivation and inbox creation/deactivation/soft deletion, including inbox insertion without app.current_user_id.
- INT003 [ ] In tests/feature/webhooks_test.go, exercise exact root GET/POST routes without auth, CSRF, or sessions; assert no Redis session keys are created, valid challenge returns 200 text/plain, invalid token returns 403, invalid routes return 404, and invalid/absent signatures return 401/403 without queued jobs.
- INT004 [ ] In tests/feature/webhooks_test.go, verify signed reaction, sticker, location, and empty payloads return 200 without processing, while valid supported payloads enqueue tenant-explicit incoming and status jobs only after commit.
- INT005 [ ] In tests/feature/whatsapp_messaging_test.go, process signed inbound text and media through isolated Redis queues, tenant transactions, and httptest.Server; verify open/abandoned conversation reuse, wamid idempotency, direct_message interaction type, monotonic window updates, atomic pending attachments, and ready media after download.
- INT006 [ ] In tests/feature/attachments_test.go, exercise protected attachment GET for same-tenant and cross-tenant UUIDs, checking 404 isolation, authentication, nosniff, private/no-store caching, sanitized Content-Disposition, and absence of private storage paths.
- INT007 [ ] In tests/feature/attachments_test.go, verify JSON text and single-file multipart creation, media-only input, rejection of empty/no-file and multi-file messages, 403 for a non-agent attachment sender, disk cleanup after database failure, and no queue or broadcast effects before commit.
- INT008 [ ] In tests/feature/whatsapp_messaging_test.go, send text and media through the real driver against httptest.Server, persist wamid, apply out-of-order status updates, acknowledge unknown wamid, block expired outbound sends with the exact error, and allow internal notes.
- INT009 [ ] In tests/feature/inboxes_test.go, verify protected WhatsApp create/update validation, encrypted persistence, empty/omitted secret preservation, routing-index synchronization, and safe HTTP/Inertia response projections.
- INT010 [ ] Across feature tests, inspect responses, Inertia props, broadcasts, and last_error for forbidden internal identifiers and credentials; verify KOIOSOFT events, messages, attachments, and queue work remain isolated from DEMO Tenant.
- INT011 [ ] Keep every feature test offline using httptest.Server, temporary private storage, and isolated Redis keys or a dedicated test database; never FlushDB on Redis DB 0. Verify go build ./..., go vet ./..., make test, npm run types:check, npm run check, npm run build, and npm run build:ssr exit successfully.

## End Integration Test List

## UI Test List

- UIT001 [ ] Because execution_flags.run_ui is true despite the source document's UI-test exclusion, verify the affected pages manually or with existing UI infrastructure; do not install Playwright or vitest/jsdom. On Inboxes/Index, verify dedicated WhatsApp fields, secret-presence indicators, blank-secret edit preservation, and the exact UUID-based root webhook URL.
- UIT002 [ ] On Conversations/Index, verify one-file selection, media-only multipart submission, retained text-only sending, pending/ready/failed attachment rendering, protected download links, and realtime attachment updates.
- UIT003 [ ] On Conversations/Index, verify the expired WhatsApp window banner disables only outbound sending, leaves internal-note composition usable, and does not restrict non-WhatsApp conversations; inspect rendered content and page props for secret or internal-identifier leakage.

## End UI Test List

## Reviewer List

- TASK001:
    - ACK001 [ ] Existing email, livechat, and other conversations receive the required interaction types.
    - ACK002 [ ] Both tables retain forced RLS after migration, including rollback on migration failure.
    - ACK003 [ ] The new fields and partial index exist without changing the message delivery-status constraint.
- TASK002:
    - ACK004 [ ] All four operations enforce tenant isolation, including update checks that prevent changing a row to another tenant.
    - ACK005 [ ] krm_app can insert an attachment using the identity default.
    - ACK006 [ ] Foreign keys, checks, and indexes match the specified schema.
- TASK003:
    - ACK007 [ ] Tenant activation changes and inbox creation, deactivation, and soft deletion are reflected in the routing indexes.
    - ACK008 [ ] Inbox creation without app.current_user_id succeeds without a trigger reading an RLS-protected table.
    - ACK009 [ ] Routing indexes contain no configuration or secrets and their backfills are idempotent.
- TASK004:
    - ACK010 [ ] Models correctly read and write the new fields and attachment relationships.
    - ACK011 [ ] Public serialization uses UUIDs and safe metadata rather than internal identifiers or private storage paths.
    - ACK012 [ ] No model imports HTTP or Inertia dependencies.
- TASK005:
    - ACK013 [ ] Local Save, Open, and Delete operate on private files.
    - ACK014 [ ] Absolute paths and traversal attempts cannot escape rootDir.
    - ACK015 [ ] Empty/local disk values succeed; s3 and unknown values fail explicitly.
- TASK006:
    - ACK016 [ ] Ogg content is recognized and accepted.
    - ACK017 [ ] Disguised executable and HTML content is rejected regardless of extension or claimed MIME.
    - ACK018 [ ] Over-limit input is rejected, and sanitized filenames cannot inject response headers or paths.
- TASK007:
    - ACK019 [ ] Configured attachment limits and WhatsApp API version are consumed by the implementation.
    - ACK020 [ ] Unsupported storage selection causes an explicit initialization error.
    - ACK021 [ ] Every new environment setting used by the implementation is represented in .env.example.
- TASK008:
    - ACK022 [ ] Files created under storage/app/private/ are ignored by Git.
- TASK009:
    - ACK023 [ ] Secrets round-trip through the existing encryption facility and support previous keys.
    - ACK024 [ ] Empty or omitted update secrets preserve existing values.
    - ACK025 [ ] Serialized inbox data contains only safe configuration fields and secret-presence booleans.
- TASK010:
    - ACK026 [ ] Text sends return wamid and media sends upload before sending the media reference.
    - ACK027 [ ] httptest.Server can replace network endpoints without contacting Meta.
    - ACK028 [ ] Unapproved hosts or schemes, including redirected targets, are rejected.
    - ACK029 [ ] Timeouts and attachment limits are enforced and errors contain no secrets.
- TASK011:
    - ACK030 [ ] Both routes are reachable at the exact /webhooks paths without authentication or CSRF.
    - ACK031 [ ] Webhook requests do not create sessions or Redis session keys.
    - ACK032 [ ] Existing protected application routes retain their middleware.
- TASK012:
    - ACK033 [ ] Invalid routes return 404 and invalid challenges return 403.
    - ACK034 [ ] Absent or invalid signatures never enqueue jobs; signatures are checked over original bytes.
    - ACK035 [ ] Supported messages and statuses enqueue tenant-explicit jobs.
    - ACK036 [ ] Unsupported signed events are acknowledged without processing or leaking configuration.
- TASK013:
    - ACK037 [ ] Repeated wamid delivery does not duplicate messages or attachment rows.
    - ACK038 [ ] Media-only inbound messages are accepted and reuse eligible conversations.
    - ACK039 [ ] Delayed inbound events never reduce the messaging-window expiry.
    - ACK040 [ ] Download jobs are dispatched only after the message and pending attachment commit.
- TASK014:
    - ACK041 [ ] Successful downloads produce private ready attachments with verified MIME and size.
    - ACK042 [ ] Oversized, spoofed, forbidden-host, and forbidden-redirect downloads fail without exposing secrets.
    - ACK043 [ ] Attachment updates and broadcasts remain scoped to the payload tenant.
- TASK015:
    - ACK044 [ ] Read never regresses to delivered or sent after out-of-order events.
    - ACK045 [ ] Unknown wamid is a successful no-op.
    - ACK046 [ ] Failure details are sanitized and delivery_status retains its existing allowed values.
    - ACK047 [ ] A status event cannot update a different tenant's message.
- TASK016:
    - ACK048 [ ] Expired outbound WhatsApp messages fail with the exact required error before a network send.
    - ACK049 [ ] Internal notes and non-WhatsApp channels are not blocked by the WhatsApp window rule.
    - ACK050 [ ] Text and single-attachment sends persist wamid.
    - ACK051 [ ] Stored errors and broadcasts contain no credentials or internal identifiers.
- TASK017:
    - ACK052 [ ] Authenticated users can retrieve ready attachments from their tenant through the protected endpoint.
    - ACK053 [ ] Cross-tenant attachment UUIDs return 404 without disclosing metadata.
    - ACK054 [ ] Responses contain all required security headers and never expose the private storage path.
- TASK018:
    - ACK055 [ ] Existing JSON text requests remain supported and media-only multipart requests succeed.
    - ACK056 [ ] Empty messages without attachments and multiple attachments are rejected.
    - ACK057 [ ] Database failures leave no committed message, attachment row, or orphaned uploaded file.
    - ACK058 [ ] Non-agents receive 403 for attachment sends, and internal notes remain allowed after window expiry.
- TASK019:
    - ACK059 [ ] New WhatsApp inboxes require the specified configuration fields.
    - ACK060 [ ] Editing non-secret fields without re-entering secrets does not erase credentials.
    - ACK061 [ ] Create and update responses never disclose plaintext or encrypted secrets.
    - ACK062 [ ] Other channel configuration behavior remains unchanged.
- TASK020:
    - ACK063 [ ] Committed inbound, outgoing, and media-ready updates provide the frontend with safe current metadata.
    - ACK064 [ ] Broadcasts remain tenant-scoped and contain no internal identifiers or secrets.
    - ACK065 [ ] No broadcast is emitted for rolled-back database work.
- TASK021:
    - ACK066 [ ] Frontend contracts represent pending, ready, and failed attachments and nullable window expiry.
    - ACK067 [ ] Inbox response types expose presence flags rather than returned credentials.
    - ACK068 [ ] The updated contracts pass npm run types:check.
- TASK022:
    - ACK069 [ ] Users can create and edit WhatsApp inbox configuration using dedicated fields.
    - ACK070 [ ] The displayed webhook URL uses tenant and inbox UUIDs with no /api prefix.
    - ACK071 [ ] Existing credentials never appear in page props or rendered fields.
- TASK023:
    - ACK072 [ ] One-file and media-only messages can be composed and submitted.
    - ACK073 [ ] Pending, ready, and failed attachments render coherently and update from safe broadcasts.
    - ACK074 [ ] An expired WhatsApp window blocks outbound sending but not internal notes.
    - ACK075 [ ] Private attachment URLs, not public filesystem paths, are used for media.

## End Reviewer List
