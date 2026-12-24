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
Make session-revocation tests deterministic, supply tenant-scoped conversation props, consolidate realtime event types, and verify local handoff configuration without adding messaging functionality or changing schemas.

## Key Artifacts (to focus on)
- **Files**: tests/feature/tenant_switch_test.go, tests/tests.go, handlers/conversations/index.go, resources/js/pages/Conversations/Index.tsx, resources/js/types/inbox.ts, resources/js/types/agent.ts, resources/js/types/index.ts, resources/js/lib/realtime.ts, .env.example
- **Classes/Interfaces**: ConversationProp, ConversationInboxProp, ContactProp, AgentProp, InboxUpdatedEvent, AvailabilityUpdatedEvent
- **Configuration**: DB_TEST_URL, config.From(r).App.Env, BROADCAST_CONNECTION, REVERB_*, VITE_REVERB_*, REVERB_APP_ID, REVERB_APP_KEY, REVERB_APP_SECRET, QUEUE_CONNECTION, REDIS_QUEUE_CONNECTION, REDIS_QUEUE

## Task List

- TASK001 [ ] Implement tenant-scoped conversation page props in handlers/conversations/index.go. [ASSET: ./assets/TASK001_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, database-and-models, inertia-frontend]
- TASK002 [ ] Update conversation page prop consumption and realtime type imports in resources/js/pages/Conversations/Index.tsx. [ASSET: ./assets/TASK002_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK003 [ ] Place realtime event interfaces in their domain type modules. [ASSET: ./assets/TASK003_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK004 [ ] Expose domain event types through the barrel and remove realtime-local definitions. [ASSET: ./assets/TASK004_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]

## End Task List

## Unit Test List

- UNIT001 [ ] [CONTEXT_REQUIRED: Existing frontend unit-test location and runner were not supplied.] Add focused tests for resources/js/pages/Conversations/Index.tsx verifying that an omitted or false can_simulate_inbound prop disables simulation even in a development build, and that a true prop enables the existing affordance.

## End Unit Test List

## Integration Test List

- INT001 [ ] Update tests/feature/tenant_switch_test.go so TestTenantSwitchBulkSessionRevocationRedirectsAllSessionsToLogin deletes user_sessions:<user.ID> and user_sessions:<otherUser.ID> before loginBrowser, while retaining the existing t.Cleanup. Seed stale colliding session entries to demonstrate that two logins yield exactly two tracked sessions before RevokeAll and that revoked browser sessions redirect to login. Do not modify services/session_index.go, its key format, or its revocation logic.
- INT002 [ ] Update the test harness in tests/tests.go to clean Redis DB 10 once in TestMain before test execution, rather than clearing shared entries inside parallel tests. Verify that stale data from an aborted run is removed and that repeated isolated and full-suite runs remain deterministic. [CONTEXT_REQUIRED: The existing Redis client configuration and TestMain wiring were not supplied.]
- INT003 [ ] Verify that the database role configured by DB_TEST_URL can prepare and drop the test tables without 'must be owner' errors; align ownership of public.* in the test environment if needed, without adding application migrations. [CONTEXT_REQUIRED: Local test database ownership and provisioning details were not supplied.]
- INT004 [ ] [CONTEXT_REQUIRED: The existing conversations feature-test filename was not supplied.] Add feature coverage under tests/feature/ for the Conversations/Index response using records from two tenants. Assert that inboxes, agents, and contacts belong only to the active tenant; exclude soft-deleted inboxes; verify the public payloads omit config and revealed_webhook_secret; and verify app_env is omitted unless the page consumes it.
- INT005 [ ] [CONTEXT_REQUIRED: The existing conversations feature-test filename was not supplied.] Exercise the Conversations/Index handler under local, testing, and production configurations and assert can_simulate_inbound is respectively true, true, and false.
- INT006 [ ] Run make test repeatedly, including from a Redis DB 10 containing stale session-index entries, and run the session-revocation test in isolation repeatedly. Require zero failures; the supplied baseline is 163 passing tests before additional coverage. Record actual results rather than assuming the baseline count remains unchanged.
- INT007 [ ] Run npm run types:check, npm run check, npm run build, and npm run build:ssr to verify the event-type relocation, barrel exports, page imports, and client/server build compatibility.
- INT008 [ ] Inspect .env.example for BROADCAST_CONNECTION=reverb, the REVERB_* and VITE_REVERB_* keys, QUEUE_CONNECTION=redis, REDIS_QUEUE_CONNECTION=default, and REDIS_QUEUE=default. Do not edit the user's local .env. [CONTEXT_REQUIRED: The contents of .env.example and the required individual wildcard key names were not supplied; confirm them against the existing application configuration.]
- INT009 [ ] Include an English local handoff in the closing summary, without automatically executing the user's manual scenario: instruct the user to copy BROADCAST_CONNECTION=reverb, REVERB_APP_ID=<krm-desk>, REVERB_APP_KEY=<krm-desk-local-key>, and REVERB_APP_SECRET=<krm-desk-local-secret> into their local .env; provide make migrate, make seed, make seed SEEDER=demo, go run . queue:work, and go run . reverb:start. Ask the user to create an encrypted inbox and conversation in KOIOSOFT, switch to DEMO Tenant through TenantSwitcher to confirm isolation, process an outbound message through queue:work, and verify human/ai badges and live messages, delivery, internal notes, typing, and availability. Do not modify historical development-cycle logs or reconcile historical test labels.

## End Integration Test List

## UI Test List

(empty)

## End UI Test List

## Reviewer List

- TASK001:
    - ACK001 [ ] The response includes inboxes, agents, contacts, and a boolean can_simulate_inbound.
    - ACK002 [ ] All three collections contain only records belonging to the active tenant, and inboxes exclude soft-deleted records.
    - ACK003 [ ] can_simulate_inbound is true in local and testing environments and false in production.
    - ACK004 [ ] The added props contain neither configuration payloads nor revealed webhook secrets.
    - ACK005 [ ] app_env is present only when the page consumes it.
- TASK002:
    - ACK006 [ ] The page consumes the supplied tenant-scoped collections.
    - ACK007 [ ] An absent or false can_simulate_inbound prop disables inbound simulation regardless of the frontend build mode.
    - ACK008 [ ] A true can_simulate_inbound prop enables the existing simulation affordance.
    - ACK009 [ ] Both event types are imported from @/types.
    - ACK010 [ ] The page does not declare an unused app_env prop.
- TASK003:
    - ACK011 [ ] resources/js/types/inbox.ts exports InboxUpdatedEvent with the existing payload contract.
    - ACK012 [ ] resources/js/types/agent.ts exports AvailabilityUpdatedEvent with the existing payload contract.
    - ACK013 [ ] Existing inbox and agent domain types remain unchanged.
- TASK004:
    - ACK014 [ ] Both event types can be imported from @/types.
    - ACK015 [ ] resources/js/lib/realtime.ts no longer defines either event type.
    - ACK016 [ ] Realtime subscription and event handling behavior is unchanged.

## End Reviewer List
