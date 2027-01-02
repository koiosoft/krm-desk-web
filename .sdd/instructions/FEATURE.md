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
Complete the modular conversations viewer with responsive layouts, thread details, localized messages, operational actions, and the final messaging-window composer while retiring legacy UI without backend changes or composer remounts.

## Key Artifacts (to focus on)
- **Files**: resources/js/components/conversations/ConversationDetail.tsx, resources/js/components/conversations/ChatHeader.tsx, resources/js/components/conversations/MessageTimeline.tsx, resources/js/components/conversations/ThreadDetailsContent.tsx, resources/js/pages/Conversations/Index.tsx, resources/js/i18n/es.ts, resources/js/i18n/en.ts, resources/js/components/conversations/ConversationDetail.test.tsx, resources/js/components/conversations/ThreadDetailsContent.test.tsx, resources/js/pages/Conversations/Index.composer-remount.test.tsx, resources/js/pages/Conversations/Index.pagination-errors.test.tsx, resources/js/pages/Conversations/Index.hardening-regression.test.tsx, resources/js/pages/Conversations/Index.extraction-regression.test.tsx, resources/js/pages/Conversations/Index.ssr-responsive.test.tsx, resources/js/pages/Conversations/Index.additive-props.test.tsx, e2e/support/inertia-fixtures.ts, e2e/conversations-detail.spec.ts, playwright.config.ts
- **Classes/Interfaces**: ConversationDetail, ConversationDetailProps, DetailMode, ChatHeader, MessageTimeline, SystemEventRow, ThreadDetailsContent, ThreadDetailsContentProps, MessageComposer
- **Configuration**: playwright.config.ts: projects
- **Design references**: docs/ui-specs/conversations/02-desktop-chat-panel/ast.json, docs/ui-specs/conversations/02-desktop-chat-panel/screen.png, docs/ui-specs/conversations/04-desktop-popovers/ast.json, docs/ui-specs/conversations/04-desktop-popovers/screen.png, docs/ui-specs/conversations/07-mobile-chat-fullscreen/ast.json, docs/ui-specs/conversations/07-mobile-chat-fullscreen/screen.png

## Task List

- TASK001 [ ] Add matching English and Spanish translations for the modular viewer, details panel, and composer in resources/js/i18n/es.ts and resources/js/i18n/en.ts. [ASSET: ./assets/TASK001_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK002 [ ] Implement the props-driven message timeline in the new resources/js/components/conversations/MessageTimeline.tsx. [ASSET: ./assets/TASK002_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, ui-ast-to-react]
- TASK003 [ ] Implement the presentational conversation header in the new resources/js/components/conversations/ChatHeader.tsx. [ASSET: ./assets/TASK003_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, ui-ast-to-react]
- TASK004 [ ] Implement the typed details-panel body in resources/js/components/conversations/ThreadDetailsContent.tsx. [ASSET: ./assets/TASK004_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, ui-ast-to-react]
- TASK005 [ ] Assemble the responsive viewer and its single details container in resources/js/components/conversations/ConversationDetail.tsx (implement after TASK006 so MessageComposerProps already exposes messaging_window_expires_at, channel, and nowMs). [ASSET: ./assets/TASK005_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, ui-ast-to-react]
- TASK006 [ ] Finalize messaging-window presentation in the existing resources/js/components/conversations/MessageComposer.tsx, extending its props with the window fields it derives its own state from. [ASSET: ./assets/TASK006_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, ui-ast-to-react]
- TASK007 [ ] Implement operational action orchestration in resources/js/pages/Conversations/Index.tsx. [ASSET: ./assets/TASK007_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK008 [ ] Implement unread acknowledgement deduplication in resources/js/pages/Conversations/Index.tsx. [ASSET: ./assets/TASK008_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK009 [ ] Replace the legacy page viewer with responsive modular composition in resources/js/pages/Conversations/Index.tsx. [ASSET: ./assets/TASK009_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, ui-ast-to-react]

## End Task List

## Unit Test List

- UNIT001 [ ] Add resources/js/components/conversations/ConversationDetail.test.tsx coverage for overlay, pinned eligibility, Mobile fullscreen and back, unselected state, header action availability, callback invocation, Desktop deep-link attributes, Escape close, and a single details body across breakpoint changes.
- UNIT002 [ ] In resources/js/components/conversations/ConversationDetail.test.tsx, cover customer, human, AI, note, attachment, and delivery rendering; exercise every existing system-event code in both locales, unknown codes, missing parameters, whitelisted interpolation, and linked versus unlinked trace footers.
- UNIT003 [ ] Add resources/js/components/conversations/ThreadDetailsContent.test.tsx coverage for metadata, read-only Category, active-human assignment options, unassigned selection, preservation of an existing out-of-list assignment, callback payloads, trimmed and missing item_title values, finite metrics, verdicts, reasons, and unique labels and IDs.
- UNIT004 [ ] Exercise the existing MessageComposer.tsx through resources/js/components/conversations/ConversationDetail.test.tsx for active, expiring, exact threshold, and expired windows; verify outbound blocking, the functional Reply/Internal Note toggle, and preservation of draft and mode during window changes.
- UNIT005 [ ] Extend resources/js/pages/Conversations/Index.composer-remount.test.tsx to assert stable composer identity for live message appends, trace changes, same-thread reloads, control reconciliation, details toggles, and responsive layout changes.
- UNIT006 [ ] Update resources/js/pages/Conversations/Index.hardening-regression.test.tsx to verify read acknowledgement deduplication across rerenders, failed posts without retries, thread changes, late callbacks, confirmed zero unread, and subsequent new unread.
- UNIT007 [ ] Update resources/js/pages/Conversations/Index.extraction-regression.test.tsx and resources/js/pages/Conversations/Index.pagination-errors.test.tsx to target modular viewer actions and explicit Inertia errors, asserting agent_uuid payloads, preserved state and scroll, busy-state cleanup, and absence of retired controls without weakening URL, pagination, or filter assertions.
- UNIT008 [ ] Update resources/js/pages/Conversations/Index.ssr-responsive.test.tsx and resources/js/pages/Conversations/Index.additive-props.test.tsx for SSR-safe breakpoint initialization, existing additive props, one details instance, and supported responsive modes without browser access during initial rendering.
- UNIT009 [ ] Add the explicit all-zero status-count scenario to the existing resources/js/components/conversations/FiltersContent.test.tsx and assert that open, abandoned, and resolved buttons each visibly render the digit 0.
- UNIT010 [ ] Preserve existing resources/js/i18n/i18n.test.ts and resources/css/tokens.test.ts coverage and verify matching locale keys and semantic-token usage for all new viewer strings and window states.

## End Unit Test List

## Integration Test List

- INT001 [ ] Extend e2e/support/inertia-fixtures.ts so status_counts derives from conversations after all base filters—status, category, inbox_uuids, channels, assigned_agent_uuid, ai_state, window, and q—but before tab filtering; verify that changing tabs alone does not change those counts.
- INT002 [ ] Extend e2e/support/inertia-fixtures.ts with messages, all existing system-event codes, linked and unlinked AI traces, item_title fallbacks, messaging_window_expires_at, assignment states, and unchanged message-send support.
- INT003 [ ] Implement state-mutating fixture stubs in e2e/support/inertia-fixtures.ts for take-control, return-to-ai, assign, status, and read: mutate the dataset before returning 303 and Location for Inertia requests, then return updated props on the redirected GET while retaining active filter context.
- INT004 [ ] Verify in e2e/conversations-detail.spec.ts that assignment requests use agent_uuid; fixture JSON-Accept branches return the established controlResponse or read shape, invalid JSON assignment returns 422 with errors.agent_uuid, and Inertia validation reaches the page error bag rather than an incompatible JSON response.
- INT005 [ ] Verify in e2e/conversations-detail.spec.ts that successful control actions and unread acknowledgement update list and selected-thread props after redirect without losing the composer draft, mode, active filters, or scroll position.
- INT006 [ ] Validate the completed frontend with types:check, check, build, build:ssr, and the full Vitest suite; require zero lint warnings, no test/spec SSR chunks, at least the existing test baseline, no unsafe TypeScript suppressions in touched files, and no changes to Go files, docs/ui-specs, dependencies, or deferred documentation.

## End Integration Test List

## UI Test List

- UIT001 [ ] Add a 1440×900 Desktop project to playwright.config.ts and implement e2e/conversations-detail.spec.ts using the extended Inertia fixtures without connecting WebSockets.
- UIT002 [ ] At 1280×800 and 900×800 in e2e/conversations-detail.spec.ts, verify non-blocking overlay behavior, no horizontal overflow, independently scrolling timeline, real operational actions, Desktop filter-preserving separate-tab anchor, details Popover with item_title, assignment, and Escape close, comparing the rendered Desktop panel against docs/ui-specs/conversations/02-desktop-chat-panel/screen.png and 04-desktop-popovers/screen.png.
- UIT003 [ ] At 1440×900 in e2e/conversations-detail.spec.ts, toggle Pin with FiltersSidebar open and closed; assert side-by-side layout, reduced ThreadList width, unchanged filter visibility, a detail column no wider than 480px, and document scrollWidth no greater than innerWidth, using docs/ui-specs/conversations/02-desktop-chat-panel/screen.png as the visual proportion reference for the pinned composition.
- UIT004 [ ] At 390×844 in e2e/conversations-detail.spec.ts, verify fullscreen chat, absent Desktop-only Pin and separate-tab controls, functional Mobile actions, nonempty overflow menus only, one details Sheet, safe-area composer layout, no horizontal overflow, and back navigation preserving the list, comparing the rendered Mobile fullscreen view against docs/ui-specs/conversations/07-mobile-chat-fullscreen/screen.png.
- UIT005 [ ] In e2e/conversations-detail.spec.ts, verify active, expiring, and expired composer presentation, functional Reply/Internal Note selection, linked-only RAG footers, localized system events, and draft persistence through control redirects and live updates, comparing the composer and system-event rendering against docs/ui-specs/conversations/02-desktop-chat-panel/screen.png and 07-mobile-chat-fullscreen/screen.png.
- UIT006 [ ] Run the existing and new Playwright scenarios with zero console.error events, zero pageerror events, and zero WebSockets; preserve existing filter, URL, pagination, error, and responsive assertions when replacing retired bridge selectors.

## End UI Test List

## Reviewer List

- TASK001:
    - ACK001 [ ] Both locale dictionaries expose identical new keys and remain compatible with typed translation lookup.
    - ACK002 [ ] All new viewer labels can render in either locale without hard-coded interface strings.
    - ACK003 [ ] The existing system-event catalogue remains unchanged.
- TASK002:
    - ACK004 [ ] Customer, human, AI, note, and system messages remain distinguishable when compared against docs/ui-specs/conversations/02-desktop-chat-panel/screen.png and 07-mobile-chat-fullscreen/screen.png, and preserve attachments and delivery indicators.
    - ACK005 [ ] Every existing system-event code renders correctly in both locales, with safe fallback text for unsupported inputs.
    - ACK006 [ ] Unlinked traces never generate fabricated source counts or verdicts.
    - ACK007 [ ] Long message histories scroll without moving the fixed header or composer.
- TASK003:
    - ACK008 [ ] Action availability follows AI control state and request-in-flight state, and the rendered header matches docs/ui-specs/conversations/02-desktop-chat-panel/screen.png and 07-mobile-chat-fullscreen/screen.png in element order, sizes, and hierarchy.
    - ACK009 [ ] The separate-tab anchor is Desktop-only and never changes the panel into a full-width view.
    - ACK010 [ ] Pin is absent below the wide-desktop breakpoint.
    - ACK011 [ ] Every rendered menu item and button invokes a real callback, and errors are accessible.
- TASK004:
    - ACK012 [ ] Metadata and Category are readable without unsupported edit controls, and the panel matches docs/ui-specs/conversations/04-desktop-popovers/screen.png in section order, labels, and hierarchy.
    - ACK013 [ ] Only eligible agents are newly selectable, while an existing inactive or missing-list assignment remains visible.
    - ACK014 [ ] Agent selection invokes the typed callback without performing transport inside the component.
    - ACK015 [ ] Missing titles and nonfinite metrics produce clean, localized output.
- TASK005:
    - ACK016 [ ] Overlay, pinned, fullscreen, and unselected presentations render without hydration mismatches and match docs/ui-specs/conversations/02-desktop-chat-panel/screen.png and 07-mobile-chat-fullscreen/screen.png as the visual reference.
    - ACK017 [ ] Only one details body exists at any breakpoint, and its Popover scrolls internally.
    - ACK018 [ ] Desktop overlay does not block interaction with the thread list.
    - ACK019 [ ] Same-thread layout and data changes preserve the composer instance and draft.
- TASK006:
    - ACK020 [ ] Active, expiring, and expired states are derived inside MessageComposer from its own window props via getWhatsAppWindowState(conversation, nowMs) and the established four-hour boundary, and the composer chrome matches docs/ui-specs/conversations/02-desktop-chat-panel/screen.png and 07-mobile-chat-fullscreen/screen.png.
    - ACK021 [ ] Outbound blocking remains correct, while Internal Note retains its established behavior.
    - ACK022 [ ] Window changes and same-thread refreshes preserve draft, mode, and composer mount.
    - ACK023 [ ] Mobile composer controls remain accessible above the safe area.
- TASK007:
    - ACK024 [ ] All operational posts use Inertia with preserved state and scroll.
    - ACK025 [ ] Assignment requests contain agent_uuid and never the response-only assigned_agent_uuid key.
    - ACK026 [ ] Busy controls prevent duplicate user submissions and failures produce explicit messages.
    - ACK027 [ ] Reloaded props and realtime broadcasts reconcile the current conversation without resetting its composer.
- TASK008:
    - ACK028 [ ] Repeated renders and realtime updates produce only one acknowledgement for the current positive-unread cycle.
    - ACK029 [ ] Failure does not trigger a retry loop.
    - ACK030 [ ] Changing threads prevents stale callbacks from changing the new thread's UI.
    - ACK031 [ ] Confirmed zero unread and later new unread allow another acknowledgement.
- TASK009:
    - ACK032 [ ] Retired bridge, simulator, and manual-conversation controls and orphaned logic are absent.
    - ACK033 [ ] Pin and filters coexist at wide Desktop without horizontal overflow or runtime layout measurement, and the page composition matches docs/ui-specs/conversations/02-desktop-chat-panel/screen.png and 07-mobile-chat-fullscreen/screen.png as the visual reference.
    - ACK034 [ ] Filter, URL, pagination, error, and realtime behavior remains intact.
    - ACK035 [ ] The separate-tab href preserves all active filters, and Mobile back leaves the list intact.
    - ACK036 [ ] SSR rendering succeeds without creating a new SSR entry point.

## End Reviewer List
