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
Extract Conversations/Index.tsx into pure utilities, filter navigation, reducer-backed realtime state, and inline display components while preserving all existing DOM, visual presentation, navigation, and legacy workflows.

## Key Artifacts (to focus on)
- **Files**: resources/js/types/conversation.ts, resources/js/types/index.ts, resources/js/lib/conversation-utils.ts, resources/js/hooks/useConversationFilters.ts, resources/js/hooks/useConversationsRealtime.ts, resources/js/components/conversations/ConversationBadges.tsx, resources/js/pages/Conversations/Index.tsx, resources/js/lib/conversation-utils.test.ts, resources/js/hooks/useConversationFilters.test.tsx, resources/js/hooks/useConversationsRealtime.test.tsx, resources/js/components/conversations/ConversationBadges.test.tsx, resources/js/pages/Conversations/Index.extraction-regression.test.tsx, resources/js/pages/Conversations/Index.composer-remount.test.tsx, resources/js/pages/Conversations/Index.hardening-regression.test.tsx
- **Classes/Interfaces**: ConversationsPageProps, ConversationFilterInput, SelectableInbox, TypingIndicatorEntry, ConversationLiveState, ConversationLiveAction, UseConversationFiltersOptions, UseConversationFiltersResult, UseConversationsRealtimeOptions, UseConversationsRealtimeResult, AgentKindBadge, DeliveryStatusIndicator, InboxHistoryBadges, MessageAttachments
- **Configuration**: (none)

## Task List

- TASK001 [ ] Promote optional conversation domain props into the shared page interface. [ASSET: ./assets/TASK001_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK002 [ ] Extract pure conversation utilities and implement backward-compatible filter serialization in resources/js/lib/conversation-utils.ts. [CONTEXT_REQUIRED: Retrieve the referenced Index.tsx helper implementations and omitted current signatures, particularly buildAttachmentUrl, resolveAgentSummary, and getAvailabilityDotClass, before performing literal extraction.] [ASSET: ./assets/TASK002_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, jcodemunch]
- TASK003 [ ] Implement the pure typed conversation live-state reducer in resources/js/lib/conversation-utils.ts. [CONTEXT_REQUIRED: Retrieve the existing Reverb event types and Index.tsx event-update logic to preserve the unspecified update, assignment, and inbox action payload fields.] [ASSET: ./assets/TASK003_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, jcodemunch]
- TASK004 [ ] Implement isolated filter normalization and Inertia navigation in resources/js/hooks/useConversationFilters.ts. [ASSET: ./assets/TASK004_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK005 [ ] Implement reducer-backed realtime ownership and isolated subscription lifecycles in resources/js/hooks/useConversationsRealtime.ts. [CONTEXT_REQUIRED: Retrieve Index.tsx subscription handlers and presence callback signatures to reproduce existing event routing and all three reload triggers exactly.] [ASSET: ./assets/TASK005_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, jcodemunch]
- TASK006 [ ] Extract the inline conversation display components into resources/js/components/conversations/ConversationBadges.tsx. [CONTEXT_REQUIRED: Retrieve Index.tsx component definitions and exact prop signatures for AgentKindBadge, DeliveryStatusIndicator, InboxHistoryBadges, and MessageAttachments.] [ASSET: ./assets/TASK006_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, jcodemunch]
- TASK007 [ ] Convert resources/js/pages/Conversations/Index.tsx into an orchestration shell without changing its observable behavior. [ASSET: ./assets/TASK007_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, jcodemunch]

## End Task List

## Unit Test List

- UNIT001 [ ] Add resources/js/lib/conversation-utils.test.ts coverage for literal helper parity, timestamp ordering, UTC presentation, byte formatting, inbox selectability, agent resolution, simulator error fallback/sanitization, attachment upserts, and the non-WhatsApp window guard.
- UNIT002 [ ] In resources/js/lib/conversation-utils.test.ts, assert exact legacy query objects and URLs when additives are absent or empty; cover CSV arrays, populated scalar additives, whitespace-only category/assignment/q omission, null assignment, and URL encoding without weakening legacy byte-parity assertions.
- UNIT003 [ ] In resources/js/lib/conversation-utils.test.ts, exercise every reducer action with immutable fixtures; verify optimistic-message/Reverb-echo deduplication, attachment UUID deduplication using AttachmentUpdatedEvent, stale update rejection, and atomic outbound thread/list recency updates and sorting.
- UNIT004 [ ] In resources/js/lib/conversation-utils.test.ts, verify sync-conversations replaces list/detail props, preserves typing only for the same non-null thread and tenant, clears typing for thread removal or change, resets availability on tenant changes including null and on same-tenant initialAvailability changes (keeping the current value when unchanged), retains connection status, updates nowMs on set-clock, and confirm the reducer never reads a global agent catalog (agent payloads arrive already resolved).
- UNIT005 [ ] In resources/js/lib/conversation-utils.test.ts, verify expire-typing removes entries at expiresAt <= nowMs, returns the identical state reference when nothing expires, never mutates fixtures, and safely ignores unexpected reducer payloads.
- UNIT006 [ ] Add resources/js/hooks/useConversationFilters.test.tsx with an injected visit spy; verify normalization, active-filter derivation, prop resynchronization after rerender, exact apply/clear URL-data-options signatures, and buildHref returning a URL without navigation.
- UNIT007 [ ] Add resources/js/hooks/useConversationsRealtime.test.tsx with mocked subscriptions and injected reload; verify first reload immediacy, burst coalescing through the same options object's onFinish, synchronous exception recovery without recursion or rescue timers, no queued reload after unmount, and stable composer callback identity.
- UNIT008 [ ] In resources/js/hooks/useConversationsRealtime.test.tsx, use fake timers to verify no interval for empty typing, one-second expiration for active typing, unchanged reducer identity before expiration, cleanup after expiration/unmount, no browser or timer access when isBrowser() is false, and the one-shot WhatsApp window timer firing set-clock at the boundary (including the 2_147_483_647 cap and clearTimeout on unmount).

## End Unit Test List

## Integration Test List

- INT001 [ ] In resources/js/hooks/useConversationsRealtime.test.tsx, integrate mocked Reverb and presence callbacks with the actual reducer; verify tenant subscriptions survive thread changes, selected-thread subscriptions clean up and remount correctly, late callbacks are ignored, and refreshed agents/filters are used without unnecessary subscription remounts.
- INT002 [ ] In resources/js/hooks/useConversationsRealtime.test.tsx, simulate each existing reload-triggering event and a post-commit event burst; assert only ['conversations', 'tab_counts', 'filtered_total', 'inboxes'], finish the injected reload, rerender with refreshed Inertia props, and verify coordinated state resynchronization without typing or availability leakage.
- INT003 [ ] Add resources/js/pages/Conversations/Index.extraction-regression.test.tsx to exercise page-to-hook-to-Inertia contracts with existing fixtures: filter application/clearing retain exact router.get arguments, selection and pagination remain Links, status POST and simulator fetch retain existing behavior, and an optimistic composer message followed by its Reverb echo appears once.
- INT004 [ ] Verify the existing Vitest suite, including Index.hardening-regression.test.tsx and Index.composer-remount.test.tsx, remains green without weakening assertions or expanding realtime imports beyond existing mocks. Verify npm run types:check, npm run check with zero errors and warnings, npm run build, npm run build:ssr, and npx vitest run all exit successfully.

## End Integration Test List

## UI Test List

- UIT001 [ ] Add resources/js/components/conversations/ConversationBadges.test.tsx using Vitest and jsdom to compare the extracted components against existing rendered markup fixtures, including null branches, classes, title, aria-label, data-* attributes, roles, delivery states, inbox history, and attachment links.
- UIT002 [ ] In resources/js/pages/Conversations/Index.extraction-regression.test.tsx, compare representative pre-extraction DOM fixtures with the shell output and assert all three sections and the nine exact accessible labels remain present, with unchanged classes and both legacy test cards intact.
- UIT003 [ ] Use Vitest and jsdom to verify existing filter controls, thread Links, pagination Links, status controls, simulator form, and MessageComposer remain usable with preserved state/scroll behavior; assert live updates do not remount the composer or emit React console.error warnings. Do not use Playwright, Cypress, or Puppeteer.

## End UI Test List

## Reviewer List

- TASK001:
    - ACK001 [ ] ConversationsPageProps imported from @/types accepts each new domain prop and also accepts callers that omit all three.
    - ACK002 [ ] The additions reuse ConversationInbox, Inbox, Agent, and Contact rather than duplicating their fields.
    - ACK003 [ ] Legacy form data and the simulator flag are not promoted by this change.
- TASK002:
    - ACK004 [ ] All listed helpers, maps, and hoisted domain types are available from the new utility module with the required signatures.
    - ACK005 [ ] Absent or empty additive filters produce exactly the pre-refactor legacy query object and URL.
    - ACK006 [ ] Populated inbox and channel arrays serialize as CSV, and empty filter values are omitted according to the contract.
    - ACK007 [ ] Non-WhatsApp conversations never report an expired WhatsApp window.
    - ACK008 [ ] Private utility helpers remain private, legacy error-parsing helpers remain page-local, and utility execution requires no browser globals.
- TASK003:
    - ACK009 [ ] The reducer is pure, typed without any, and exposes only sync-conversations for prop resynchronization.
    - ACK010 [ ] Duplicate message and attachment events do not duplicate UUIDs, and stale conversation updates do not regress newer state.
    - ACK011 [ ] Thread and tenant changes clear typing; same-thread reloads preserve it; tenant changes and same-tenant availability changes reset availability while retaining connection status; the reducer remains agent-catalog-independent and distinguishes upsert from update semantics.
    - ACK012 [ ] Outbound composer messages update thread messages and list recency in one reducer result.
    - ACK013 [ ] Typing expiration uses an inclusive boundary and preserves state identity when no entries expire.
    - ACK014 [ ] Unexpected payloads do not throw or mutate prior state.
- TASK004:
    - ACK015 [ ] The hook operates in isolation without usePage and supports an injected visit function.
    - ACK016 [ ] Whitespace-only legacy values and empty additives do not activate filters; populated additive values do.
    - ACK017 [ ] Changed Inertia props replace obsolete normalized filters.
    - ACK018 [ ] Apply and clear navigation preserve the exact URL, data, and three navigation options required by existing behavior.
    - ACK019 [ ] buildHref returns a URL without initiating navigation, and the public API contains no thread-selection or pagination navigation methods.
- TASK005:
    - ACK020 [ ] All live state (including nowMs) is reducer-owned, and the hook returns availability, connection status, and the render clock rather than requiring page-owned callbacks.
    - ACK021 [ ] Changing only the selected thread remounts its subscription but leaves tenant subscription and presence lifetime intact.
    - ACK022 [ ] Late events and completion callbacks cannot affect an obsolete thread or schedule work after unmount.
    - ACK023 [ ] An empty typing map creates no interval; active typing expires on a guarded one-second interval with correct cleanup; the one-shot WhatsApp 24-hour window timer is preserved (cap 2_147_483_647, clearTimeout on cleanup) and dispatches set-clock so the composer disables at the boundary without an unrelated rerender; the hook derives its agent catalog from agents plus liveConversations assigned_agent plus the selected thread's assigned_agent/sender_agent (parity Index.tsx:738-763), not from the agents prop alone.
    - ACK024 [ ] All three reload paths request the exact four partial props, start immediately, and collapse concurrent events into one follow-up.
    - ACK025 [ ] A synchronous reload exception clears both scheduler flags without recursion or timeout and does not block the next event.
    - ACK026 [ ] The composer callback retains identity across rerenders, and no additional realtime exports are imported.
    - ACK027 [ ] With isBrowser() returning false, the hook performs no browser-global or timer operations and does not throw.
- TASK006:
    - ACK028 [ ] All four components are exported with their existing props and conditional rendering behavior.
    - ACK029 [ ] Equivalent inputs produce identical element structure, classes, accessibility attributes, and attachment presentation.
    - ACK030 [ ] The module uses shared types and utility imports without depending on pages/Conversations/Index.tsx.
- TASK007:
    - ACK031 [ ] Index.tsx delegates to all four extracted modules and is substantially smaller without duplicated live state or extracted definitions.
    - ACK032 [ ] All three sections, nine accessible labels, existing classes, and legacy cards remain unchanged.
    - ACK033 [ ] Status transitions, simulator submission, creation, thread selection, and pagination retain their existing request and navigation contracts.
    - ACK034 [ ] MessageComposer retains its instance during live updates.
    - ACK035 [ ] New modules obtain types from shared domain modules rather than the page, and excluded files remain untouched.

## End Reviewer List
