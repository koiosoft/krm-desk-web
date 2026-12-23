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
Implement tenant-isolated agents, encrypted inbox management, queued conversations and messages, Reverb authorization and presence, and an Inertia React messaging interface.

## Key Artifacts (to focus on)
- **Files**: database/migrations/create_agents_table.go, database/migrations/create_inboxes_table.go, database/migrations/create_conversations_table.go, database/migrations/create_messages_table.go, database/seeders/koiosoft_tenant_seeder.go, database/seeders/demo_tenant_seeder.go, models/agent.go, models/inbox.go, models/conversation.go, models/message.go, services/tenant_context.go, services/contact_resolver.go, inbox/channel_driver.go, inbox/config.go, inbox/email.go, conversation/events.go, listeners/conversation.go, listeners/listeners.go, jobs/process_incoming_message.go, jobs/send_outgoing_message.go, jobs/check_agent_offline.go, jobs/jobs.go, ws/presence.go, ws/authorization.go, ws/broadcast.go, handlers/inboxes/index.go, handlers/inboxes/store.go, handlers/inboxes/update.go, handlers/inboxes/actions.go, handlers/conversations/index.go, handlers/conversations/store.go, handlers/conversations/messages.go, handlers/conversations/actions.go, handlers/presence/presence.go, routes/web.go, routes/channels.go, .env.example, resources/js/types/agent.ts, resources/js/types/inbox.ts, resources/js/types/conversation.ts, resources/js/types/index.ts, resources/js/layouts/AppLayout.tsx, resources/js/pages/Inboxes/Index.tsx, resources/js/pages/Conversations/Index.tsx, resources/js/components/conversations/MessageComposer.tsx, resources/js/lib/realtime.ts, resources/js/lib/presence.ts
- **Classes/Interfaces**: Agent, Inbox, Conversation, Message, TenantContext, ContactResolver, ChannelDriver, ProcessIncomingMessageJob, SendOutgoingMessageJob, CheckAgentOfflineJob, ConversationCreated, ConversationAssigned, MessageReceived, MessageSent, ConversationUpdated
- **Configuration**: APP_KEY, APP_PREVIOUS_KEYS, DB_MIGRATE_URL, DB_TEST_URL, BROADCAST_CONNECTION, REVERB_APP_ID, REVERB_APP_KEY, REVERB_APP_SECRET, REVERB_HOST, REVERB_PORT, REVERB_SCHEME, VITE_REVERB_*

## Task List

- TASK001 [ ] Implement agent persistence in a new migration and model. [CONTEXT_REQUIRED: Existing migration registration, model conventions, and tenant_users column definitions were not supplied; confirm the proposed migration filename against repository conventions.] [ASSET: .sdd/instructions/assets/TASK001_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK002 [ ] Implement inbox persistence in a new migration and model. [CONTEXT_REQUIRED: Confirm migration registration and model conventions against existing repository source.] [ASSET: .sdd/instructions/assets/TASK002_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK003 [ ] Implement conversation persistence in a new migration and model. [CONTEXT_REQUIRED: Confirm migration registration and existing contact relationship conventions.] [ASSET: .sdd/instructions/assets/TASK003_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK004 [ ] Implement message persistence in a new migration and model. [CONTEXT_REQUIRED: Confirm migration registration and model conventions against existing source.] [ASSET: .sdd/instructions/assets/TASK004_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK005 [ ] Add idempotent admin agent seeding to the existing tenant seeders. [CONTEXT_REQUIRED: Seeder source bodies and current admin identity resolution were not supplied.] [ASSET: .sdd/instructions/assets/TASK005_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK006 [ ] Implement tenant-only transactions and a commit-safe side-effect contract in services/tenant_context.go. [CONTEXT_REQUIRED: Existing TenantContext, middleware.TenantContextTx, and framework transaction callback APIs must be inspected to select framework AfterCommit or a compatible helper.] [ASSET: .sdd/instructions/assets/TASK006_spec.md]
## SKILLS_REQUIRED: [database-and-models, writing-laravel-go-apps]
- TASK007 [ ] Implement the new inbox channel driver interface and safe registry in inbox/channel_driver.go. [CONTEXT_REQUIRED: Confirm framework-facing driver conventions and the send result contract from installed framework documentation.] [ASSET: .sdd/instructions/assets/TASK007_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, validation-and-input]
- TASK008 [ ] Implement established-library encryption for inbox configuration and webhook secrets in inbox/config.go. [ASSET: .sdd/instructions/assets/TASK008_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK009 [ ] Implement email field normalization and validation in inbox/email.go. [CONTEXT_REQUIRED: The requirements do not define exact normalization rules or from_name_template syntax; confirm the existing project validation convention rather than introducing an arbitrary transformation policy.] [ASSET: .sdd/instructions/assets/TASK009_spec.md]
## SKILLS_REQUIRED: [validation-and-input, writing-laravel-go-apps]
- TASK010 [ ] Define conversation domain events and empty listeners in new conversation/events.go and listeners/conversation.go. [ASSET: .sdd/instructions/assets/TASK010_spec.md]
## SKILLS_REQUIRED: [queues-and-workflows, writing-laravel-go-apps]
- TASK011 [ ] Implement safe Reverb broadcast adapters in ws/broadcast.go. [CONTEXT_REQUIRED: Inspect the installed Reverb broadcast and ephemeral-event APIs and confirm how the internal agent channel maps to the specified private channels.] [ASSET: .sdd/instructions/assets/TASK011_spec.md]
## SKILLS_REQUIRED: [queues-and-workflows, auth-and-authorization, writing-laravel-go-apps]
- TASK012 [ ] Implement ProcessIncomingMessageJob in jobs/process_incoming_message.go. [CONTEXT_REQUIRED: ContactResolver and queue serialization source must be inspected to use their actual signatures.] [ASSET: .sdd/instructions/assets/TASK012_spec.md]
## SKILLS_REQUIRED: [queues-and-workflows, database-and-models, writing-laravel-go-apps]
- TASK013 [ ] Implement SendOutgoingMessageJob in jobs/send_outgoing_message.go. [ASSET: .sdd/instructions/assets/TASK013_spec.md]
## SKILLS_REQUIRED: [queues-and-workflows, database-and-models, writing-laravel-go-apps]
- TASK014 [ ] Implement Redis socket presence storage in ws/presence.go. [CONTEXT_REQUIRED: Inspect the configured Redis client and clock conventions.] [ASSET: .sdd/instructions/assets/TASK014_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK015 [ ] Implement CheckAgentOfflineJob in jobs/check_agent_offline.go. [CONTEXT_REQUIRED: Confirm the existing WithTenantTx signature and tenant_users update APIs without altering that schema.] [ASSET: .sdd/instructions/assets/TASK015_spec.md]
## SKILLS_REQUIRED: [queues-and-workflows, database-and-models, writing-laravel-go-apps]
- TASK016 [ ] Register jobs and event listeners in their existing registries. [CONTEXT_REQUIRED: Exact files containing jobs.All and listeners.All were not supplied; jobs/jobs.go and listeners/listeners.go are proposed locations to confirm.] [ASSET: .sdd/instructions/assets/TASK016_spec.md]
## SKILLS_REQUIRED: [queues-and-workflows, writing-laravel-go-apps]
- TASK017 [ ] Implement inbox listing and creation handlers in handlers/inboxes/index.go and handlers/inboxes/store.go. [CONTEXT_REQUIRED: Inspect existing Inertia response, flash, validation, and handler conventions.] [ASSET: .sdd/instructions/assets/TASK017_spec.md]
## SKILLS_REQUIRED: [auth-and-authorization, writing-laravel-go-apps, database-and-models, validation-and-input, inertia-frontend]
- TASK018 [ ] Implement inbox updates and lifecycle actions in handlers/inboxes/update.go and handlers/inboxes/actions.go. [ASSET: .sdd/instructions/assets/TASK018_spec.md]
## SKILLS_REQUIRED: [auth-and-authorization, writing-laravel-go-apps, database-and-models, validation-and-input]
- TASK019 [ ] Implement the unified conversation listing and detail handler in handlers/conversations/index.go. [CONTEXT_REQUIRED: Confirm existing pagination, Inertia, and public contact serialization conventions.] [ASSET: .sdd/instructions/assets/TASK019_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, database-and-models, inertia-frontend, validation-and-input]
- TASK020 [ ] Implement manual conversation creation in handlers/conversations/store.go. [CONTEXT_REQUIRED: Inspect services/contact_resolver.go for the resolver input and transaction contract.] [ASSET: .sdd/instructions/assets/TASK020_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, database-and-models, queues-and-workflows, validation-and-input]
- TASK021 [ ] Implement outbound message and internal-note creation in handlers/conversations/messages.go. [ASSET: .sdd/instructions/assets/TASK021_spec.md]
## SKILLS_REQUIRED: [auth-and-authorization, writing-laravel-go-apps, database-and-models, queues-and-workflows, validation-and-input]
- TASK022 [ ] Implement conversation status, simulated inbound, and typing actions in handlers/conversations/actions.go. [CONTEXT_REQUIRED: The requirements specify valid status values but no narrower transition matrix; inspect existing policy before adding transition restrictions.] [ASSET: .sdd/instructions/assets/TASK022_spec.md]
## SKILLS_REQUIRED: [auth-and-authorization, writing-laravel-go-apps, validation-and-input, queues-and-workflows]
- TASK023 [ ] Implement heartbeat and disconnect JSON handlers in handlers/presence/presence.go. [CONTEXT_REQUIRED: Confirm the existing availability update convention and last_active_at debounce policy, which the requirements do not quantify.] [ASSET: .sdd/instructions/assets/TASK023_spec.md]
## SKILLS_REQUIRED: [auth-and-authorization, writing-laravel-go-apps, database-and-models, queues-and-workflows, validation-and-input]
- TASK024 [ ] Implement private channel registration and authorization in routes/channels.go and ws/authorization.go. [CONTEXT_REQUIRED: Inspect existing channel registration and authentication APIs and the active membership representation.] [ASSET: .sdd/instructions/assets/TASK024_spec.md]
## SKILLS_REQUIRED: [auth-and-authorization, database-and-models, writing-laravel-go-apps]
- TASK025 [ ] Wire protected messaging and presence routes in routes/web.go. [CONTEXT_REQUIRED: Existing route groups, middleware registration, environment detection, and CSRF conventions were not supplied.] [ASSET: .sdd/instructions/assets/TASK025_spec.md]
## SKILLS_REQUIRED: [auth-and-authorization, writing-laravel-go-apps]
- TASK026 [ ] Add missing safe Reverb and queue environment configuration to .env.example. [CONTEXT_REQUIRED: Existing .env.example and installed Redis queue and browser Reverb configuration keys were not supplied; confirm exact keys rather than inventing them.] [ASSET: .sdd/instructions/assets/TASK026_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK027 [ ] Add canonical agent and inbox frontend types in resources/js/types/agent.ts and resources/js/types/inbox.ts. [ASSET: .sdd/instructions/assets/TASK027_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK028 [ ] Add conversation frontend types and barrel exports in resources/js/types/conversation.ts and resources/js/types/index.ts. [CONTEXT_REQUIRED: Inspect existing barrel exports and shared page-prop conventions before merging.] [ASSET: .sdd/instructions/assets/TASK028_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK029 [ ] Add application navigation links in resources/js/layouts/AppLayout.tsx. [CONTEXT_REQUIRED: The exact existing AppLayout.tsx path and navigation implementation were not supplied; confirm this proposed location.] [ASSET: .sdd/instructions/assets/TASK029_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK030 [ ] Implement inbox management in resources/js/pages/Inboxes/Index.tsx. [CONTEXT_REQUIRED: Inspect existing page forms, shadcn/ui imports, CSRF helpers, and one-time flash consumption conventions.] [ASSET: .sdd/instructions/assets/TASK030_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, validation-and-input]
- TASK031 [ ] Implement browser Reverb connection and subscription management in resources/js/lib/realtime.ts. [CONTEXT_REQUIRED: Confirm the installed browser Reverb client, authorization endpoint, SSR conventions, and dependency availability; package manifest changes require a separate task if a client is missing.] [ASSET: .sdd/instructions/assets/TASK031_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK032 [ ] Implement browser socket heartbeat and disconnect behavior in resources/js/lib/presence.ts. [CONTEXT_REQUIRED: Confirm the existing CSRF helper and Reverb socket lifecycle API; heartbeat interval must fit the specified expiration window.] [ASSET: .sdd/instructions/assets/TASK032_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK033 [ ] Implement the message composer in resources/js/components/conversations/MessageComposer.tsx. [CONTEXT_REQUIRED: Confirm existing frontend JSON fetch, CSRF, and form-error conventions.] [ASSET: .sdd/instructions/assets/TASK033_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK034 [ ] Implement the unified responsive conversation page in resources/js/pages/Conversations/Index.tsx. [CONTEXT_REQUIRED: Inspect existing Inertia state-preservation patterns and available contact creation controls.] [ASSET: .sdd/instructions/assets/TASK034_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]

## End Task List

## Unit Test List

- UNIT001 [ ] In services/tenant_context_test.go, verify WithTenantOnlyTx rejects a nil callback, propagates callback errors, sets only the tenant-local setting, and executes commit callbacks once only after the outermost commit while suppressing them on rollback.
- UNIT002 [ ] In inbox/channel_driver_test.go, verify email, livechat, whatsapp, meta, and mercadolibre are registered, unknown channels are rejected, and safe stubs perform no external delivery.
- UNIT003 [ ] In inbox/config_test.go, verify framework encryption round trips, configured APP_PREVIOUS_KEYS compatibility, encrypted secret generation, omission-preserves-config behavior, and secret-free error handling using established crypt APIs.
- UNIT004 [ ] In inbox/email_test.go, verify valid, invalid, optional, and normalized email inputs under the confirmed project normalization rules, including email-only application of those rules.
- UNIT005 [ ] In conversation/events_test.go and ws/broadcast_test.go, verify public event serialization excludes internal numeric identifiers and inbox secrets, includes agent_kind where required, and confines internal notes to the internal channel without driver dispatch.
- UNIT006 [ ] In jobs/process_incoming_message_test.go, use transaction and event fakes to verify explicit tenant payload handling, ContactResolver use, duplicate suppression, abandoned-to-open updates, and post-commit MessageReceived publication.
- UNIT007 [ ] In jobs/send_outgoing_message_test.go, verify unsuccessful claims never invoke the driver, attempts increment only on a claim, success becomes sent, failure becomes failed with sanitized last_error, and events wait for commit.
- UNIT008 [ ] In ws/presence_test.go, use a controllable clock and Redis abstraction to verify per-socket refresh, expiration purge, tenant/user key isolation, and multi-tab active counts.
- UNIT009 [ ] In jobs/check_agent_offline_test.go, verify active sockets prevent offline updates, expired sockets do not, optional agent_uuid remains absent or null, and availability broadcasts occur only after commit.
- UNIT010 [ ] In handlers/conversations/actions_test.go, verify accepted status values, rejection of invalid values, environment gating for simulated inbound, and suppression of typing events without an active human agent.
- UNIT011 [ ] In handlers/presence/presence_test.go, verify authenticated identity selection, last_active_at debounce behavior, no offline job with remaining sockets, and a 30-second delayed job after the final socket disconnect.

## End Unit Test List

## Integration Test List

- INT001 [ ] In tests/feature/messaging_rls_test.go, migrate through DB_MIGRATE_URL and test through DB_TEST_URL with SET LOCAL ROLE krm_app. For agents, inboxes, conversations, and messages, prove a second tenant cannot select, insert, update, or delete the first tenant's rows, including INSERT without explicit id and attempts to change tenant_id through UPDATE.
- INT002 [ ] In tests/feature/messaging_integrity_test.go, verify the agents composite membership foreign key, human/AI user pairing checks, partial tenant/user uniqueness, message sender checks including rejection of sender_type ai, and message external identifier uniqueness.
- INT003 [ ] In tests/feature/messaging_deletion_test.go, verify message history blocks direct agent deletion through ON DELETE NO ACTION, assigned-agent deletion nulls eligible assignments, and DELETE FROM tenants cascades successfully through all messaging relationships without RESTRICT failures.
- INT004 [ ] In tests/feature/agent_backfill_test.go, verify migration backfill and repeated KOIOSOFT and DEMO seeding produce one human agent per required membership, restore forced RLS, and leave users, tenant_users schemas, and tenants_select_membership unchanged.
- INT005 [ ] In tests/feature/inboxes_http_test.go, exercise authenticated and CSRF-protected inbox listing, creation, update, toggle, rotation, and soft deletion. Verify channel/email 422 responses, foreign UUID 404 responses, omitted-config preservation, safe webhook URL generation, encrypted storage, and one-time 303 secret flash consumption.
- INT006 [ ] In tests/feature/conversations_http_test.go, verify both conversation routes render Conversations/Index with the specified selected state, category/status/agent UUID filters remain tenant-scoped, historical threads survive inbox soft deletion, and manual creation rejects inactive or deleted inboxes.
- INT007 [ ] In tests/feature/conversation_messages_test.go, verify non-agent and inactive-agent members receive JSON-compatible 403 responses without creating messages, active human agents create pending outbound messages, internal notes are sent internally without driver jobs, and foreign conversation UUIDs return 404.
- INT008 [ ] In tests/feature/incoming_message_queue_test.go, process serialized Redis jobs with explicit tenant_id and tenant_uuid under WithTenantOnlyTx. Verify contact resolution, inbound external-message idempotency under concurrent delivery, last_message_at updates, abandoned conversation reopening, and no side effects after rollback.
- INT009 [ ] In tests/feature/outgoing_message_queue_test.go, execute duplicate and concurrent outgoing jobs against PostgreSQL and a fake driver. Verify one pending-to-processing claimant, one driver invocation, correct attempts, sent or failed persistence, sanitized errors, and post-commit delivery broadcasts.
- INT010 [ ] In tests/feature/reverb_authorization_test.go, authorize both registered channels for active members including non-agents, reject inactive tenants or memberships and foreign tenant/conversation combinations, and verify wire names contain exactly one private- prefix.
- INT011 [ ] In tests/feature/presence_test.go, use Redis and PostgreSQL to verify heartbeat scores at now plus 90 seconds, socket expiry purge, multiple-tab behavior, debounced activity writes, 30-second offline grace, reconnect protection, and availability publication for members with and without agents.
- INT012 [ ] In tests/feature/messaging_payloads_test.go, recursively inspect Inertia and broadcast payloads for internal id, agent_id, user_id, decrypted configuration, and stored webhook secrets; allow plaintext revealed_webhook_secret only in its one-time flash response.
- INT013 [ ] In tests/feature/messaging_routes_test.go, verify auth and CSRF protection for all mutations, JSON 200/204 semantics for typing and presence, simulated inbound availability only in local/testing, and suppression of queued jobs and broadcasts when handler transactions roll back.
- INT014 [ ] Run the required quality gates: go build ./..., go vet ./..., make test, npm run types:check, npm run check, npm run build, and npm run build:ssr; require every command to exit successfully.
- INT015 [ ] Perform the required local handoff verification without adding automated browser tests: copy missing BROADCAST_CONNECTION, REVERB_*, and browser-safe VITE_REVERB_* settings; run make migrate, make seed, and make seed SEEDER=demo as needed; confirm the repository-supported queue worker command such as go run . queue:work and Reverb command such as go run . reverb:start. Manually create an encrypted inbox and conversation in KOIOSOFT, switch to DEMO Tenant through TenantSwitcher to confirm isolation, process an outbound message, and verify agent kind badges and live updates. Include the confirmed variables and exact supported commands in the implementation closing summary.

## End Integration Test List

## UI Test List

(empty)

## End UI Test List

## Reviewer List

- TASK001:
    - ACK001 [ ] Human agents require a matching membership and non-null user_id; AI agents require null user_id.
    - ACK002 [ ] Repeated backfill creates no duplicate human agents and leaves FORCE ROW LEVEL SECURITY enabled.
    - ACK003 [ ] Identity-generated inserts work for krm_app, and agents expose no AI configuration columns.
- TASK002:
    - ACK004 [ ] All specified fields, defaults, channel restrictions, indexes, and tenant cascade behavior exist.
    - ACK005 [ ] Inbox records support soft deletion and all four RLS operation policies.
    - ACK006 [ ] Both encrypted fields remain internal storage fields rather than public model serialization.
- TASK003:
    - ACK007 [ ] Conversation relationships, defaults, status restrictions, and indexes match the specified schema.
    - ACK008 [ ] Deleting a tenant can cascade through conversations without RESTRICT failures.
    - ACK009 [ ] Conversation history remains queryable when an associated inbox is soft-deleted.
- TASK004:
    - ACK010 [ ] Invalid sender combinations and duplicate non-null external message identifiers within a conversation are rejected.
    - ACK011 [ ] Deleting an agent with message history is blocked while deleting its tenant can cascade successfully.
    - ACK012 [ ] All message operations are protected by forced tenant RLS.
- TASK005:
    - ACK013 [ ] Both seeders create an active human agent for their admin membership.
    - ACK014 [ ] Repeated seeding preserves a single agent per tenant and user.
    - ACK015 [ ] Successful or failed seeding does not leave forced RLS disabled.
- TASK006:
    - ACK016 [ ] Tenant-only transactions set app.current_tenant_id locally without requiring a user setting.
    - ACK017 [ ] Callbacks do not run on rollback or before the outermost commit.
    - ACK018 [ ] Tenant settings do not leak into subsequent transactions.
- TASK007:
    - ACK019 [ ] Every required channel resolves to a registered safe driver.
    - ACK020 [ ] Unknown channels fail deterministically.
    - ACK021 [ ] No driver performs external network delivery or starts polling.
- TASK008:
    - ACK022 [ ] Stored configuration and webhook secrets are encrypted through the framework library.
    - ACK023 [ ] Previously encrypted values remain readable through configured previous keys.
    - ACK024 [ ] Omitted configuration does not overwrite stored ciphertext, and errors do not disclose plaintext secrets.
- TASK009:
    - ACK025 [ ] Email inbox inputs use the agreed normalization rules consistently on create and update.
    - ACK026 [ ] Malformed email addresses produce field validation errors.
    - ACK027 [ ] Non-email channels are not subjected to email-channel-only requirements.
- TASK010:
    - ACK028 [ ] All five named domain events and corresponding no-op listeners exist.
    - ACK029 [ ] Serialized public event references contain UUIDs rather than numeric database identifiers.
    - ACK030 [ ] Defining assignment events does not add an unspecified assignment endpoint.
- TASK011:
    - ACK031 [ ] Broadcast adapters use the specified tenant-scoped private wire channel names.
    - ACK032 [ ] Internal notes cannot reach external channel drivers.
    - ACK033 [ ] Typing and availability payloads contain no internal numeric identifiers or credentials.
- TASK012:
    - ACK034 [ ] The job operates without a user_id and does not query tenants to recover tenant_uuid.
    - ACK035 [ ] Repeated delivery of the same external message creates one message and no duplicate received event.
    - ACK036 [ ] Abandoned conversations reopen and committed inbound messages update the conversation timestamp.
    - ACK037 [ ] Rollback produces no message broadcast.
- TASK013:
    - ACK038 [ ] Concurrent or repeated job execution does not call the driver twice for an already claimed message.
    - ACK039 [ ] Attempts reflect successful claims rather than duplicate job deliveries.
    - ACK040 [ ] Successful sends reach sent; failures reach failed with a secret-free error.
    - ACK041 [ ] No delivery-status broadcast precedes persistence commit.
- TASK014:
    - ACK042 [ ] Heartbeat refreshes only the specified socket's expiration.
    - ACK043 [ ] Expired entries do not count toward online presence.
    - ACK044 [ ] Socket keys are isolated by tenant and user, and multiple tabs are handled independently.
- TASK015:
    - ACK045 [ ] A new heartbeat during the grace period prevents the offline update.
    - ACK046 [ ] Zero active sockets permits a committed offline update.
    - ACK047 [ ] Non-agent members can become offline without fabricated agent identifiers.
    - ACK048 [ ] The job does not modify tenants RLS policies.
- TASK016:
    - ACK049 [ ] Queue workers can deserialize and execute all three named jobs.
    - ACK050 [ ] All five events resolve their registered stub listeners.
    - ACK051 [ ] Registration does not introduce duplicate event handling.
- TASK017:
    - ACK052 [ ] Listing excludes soft-deleted inboxes and exposes only safe public fields.
    - ACK053 [ ] Creating an inbox persists encrypted sensitive values and returns a 303 redirect.
    - ACK054 [ ] The plaintext secret appears once through flash and not in subsequent normal page responses.
- TASK018:
    - ACK055 [ ] An update without config preserves the existing encrypted configuration.
    - ACK056 [ ] Toggle changes activation, rotation changes the secret, and deletion is soft.
    - ACK057 [ ] Cross-tenant mutations return 404 without modifying data.
    - ACK058 [ ] Rotation reveals plaintext once and never through ordinary inbox props.
- TASK019:
    - ACK059 [ ] Both routes render the same page component with the specified selected state.
    - ACK060 [ ] Filters are tenant-scoped and assigned-agent filtering accepts a UUID rather than a database identifier.
    - ACK061 [ ] Historical threads remain accessible after inbox soft deletion.
    - ACK062 [ ] Messages and associated records expose no internal identifiers.
- TASK020:
    - ACK063 [ ] An eligible inbox and resolved contact produce a tenant-scoped conversation.
    - ACK064 [ ] Inactive, deleted, or foreign inboxes cannot be used for creation.
    - ACK065 [ ] Rollback produces neither a creation event nor a broadcast.
- TASK021:
    - ACK066 [ ] A tenant member without an active human agent receives 403 and creates no message.
    - ACK067 [ ] Outbound messages enqueue one job only after persistence commits.
    - ACK068 [ ] Internal notes are immediately sent internally and never invoke a driver.
    - ACK069 [ ] Public responses contain no internal sender identifiers.
- TASK022:
    - ACK070 [ ] Invalid status inputs return 422 without changing a conversation.
    - ACK071 [ ] Simulated inbound cannot dispatch in production.
    - ACK072 [ ] Typing emits no event for a member without an active human agent.
    - ACK073 [ ] Typing responses are JSON-compatible and never Inertia responses.
- TASK023:
    - ACK074 [ ] Heartbeats register authenticated membership presence and update existing tenant_users fields without schema changes.
    - ACK075 [ ] Disconnecting one of several live sockets does not enqueue an offline transition.
    - ACK076 [ ] The final disconnect schedules a 30-second check.
    - ACK077 [ ] Both endpoints return JSON-compatible responses rather than Inertia redirects.
- TASK024:
    - ACK078 [ ] Authorized members, including non-agents, can subscribe to their tenant's inbox and conversation channels.
    - ACK079 [ ] Inactive tenants or memberships and foreign conversation subscriptions are rejected.
    - ACK080 [ ] Wire names contain exactly one private- prefix.
    - ACK081 [ ] Authorization does not bypass or modify tenants RLS.
- TASK025:
    - ACK082 [ ] All specified routes resolve to their resource-oriented handlers.
    - ACK083 [ ] Unauthenticated access and mutations without valid CSRF credentials are rejected.
    - ACK084 [ ] The simulated inbound route is unavailable outside local/testing.
    - ACK085 [ ] No route accepts numeric database identifiers as its public resource locator.
- TASK026:
    - ACK086 [ ] The example environment contains all required server and browser Reverb settings.
    - ACK087 [ ] Only browser-safe Reverb configuration is VITE-prefixed.
    - ACK088 [ ] Existing database role separation and unrelated configuration remain unchanged.
- TASK027:
    - ACK089 [ ] Agent and inbox types reflect server payload names without numeric identity fields.
    - ACK090 [ ] Channel and agent-kind values are represented by their specified unions.
    - ACK091 [ ] Normal inbox types cannot carry stored or decrypted secrets.
- TASK028:
    - ACK092 [ ] The unified page can type both unselected and selected thread states.
    - ACK093 [ ] All specified status and direction variants are supported.
    - ACK094 [ ] Types are available through the existing barrel without breaking prior consumers.
- TASK029:
    - ACK095 [ ] Navigation exposes the three required destinations and indicates the current section consistently.
    - ACK096 [ ] Tenant switching remains available.
    - ACK097 [ ] The layout uses existing shadcn/ui and semantic styling conventions.
- TASK030:
    - ACK098 [ ] Users can perform each specified inbox lifecycle action.
    - ACK099 [ ] An unchanged configuration is not accidentally cleared.
    - ACK100 [ ] One-time secrets are not retained in normal inbox state or shown after later visits.
    - ACK101 [ ] Forms display channel and email validation feedback.
- TASK031:
    - ACK102 [ ] No browser-only connection is created during SSR.
    - ACK103 [ ] Tenant changes remove old tenant subscriptions.
    - ACK104 [ ] Thread changes do not recreate the persistent tenant inbox subscription.
    - ACK105 [ ] Client configuration contains no server secrets.
- TASK032:
    - ACK106 [ ] Connected sockets refresh presence before their expiration.
    - ACK107 [ ] Cleanup stops obsolete heartbeat loops and attempts socket-specific disconnect.
    - ACK108 [ ] Presence requests do not change page navigation or invoke Inertia.
- TASK033:
    - ACK109 [ ] Authorized users can submit outbound messages and internal notes.
    - ACK110 [ ] A non-agent member sees a clean inline 403 error with no Inertia error overlay.
    - ACK111 [ ] Typing requests use the dedicated JSON endpoint.
    - ACK112 [ ] Failed submission does not erase the draft.
- TASK034:
    - ACK113 [ ] The same page supports list-only and selected-thread routes.
    - ACK114 [ ] Desktop navigation preserves the list and tenant subscription; mobile provides full-screen thread navigation with a back link.
    - ACK115 [ ] Realtime incoming messages and delivery changes update the relevant thread and list.
    - ACK116 [ ] Historical inbox deletion does not hide existing conversations.
    - ACK117 [ ] Agent kind badges, filters, manual creation, and status controls use safe UUID-based payloads.

## End Reviewer List
