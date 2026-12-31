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
Modernize the authenticated application shell and conversations inbox with localized, responsive components, filter-preserving pagination, and synchronized availability while preserving the legacy conversation viewer and manual testing workflows.

## Key Artifacts (to focus on)
- **Files**: resources/js/layouts/AppLayout.tsx, resources/js/layouts/AppLayout.test.tsx, resources/js/lib/conversation-utils.ts, resources/js/lib/conversation-utils.test.ts, resources/js/hooks/useConversationFilters.ts, resources/js/hooks/useConversationsRealtime.ts, resources/js/i18n/es.ts, resources/js/i18n/en.ts, resources/js/components/conversations/InboxScopeRibbon.tsx, resources/js/components/conversations/InboxScopeRibbon.test.tsx, resources/js/components/conversations/ConversationsToolbar.tsx, resources/js/components/conversations/ConversationsToolbar.test.tsx, resources/js/components/conversations/ThreadList.tsx, resources/js/components/conversations/ThreadList.test.tsx, resources/js/components/conversations/ThreadRow.tsx, resources/js/components/conversations/ThreadRow.test.tsx, resources/js/pages/Conversations/Index.tsx, resources/js/pages/Conversations/Index.pagination-errors.test.tsx, resources/js/pages/Conversations/Index.hardening-regression.test.tsx, resources/js/pages/Conversations/Index.extraction-regression.test.tsx, resources/js/pages/Conversations/Index.additive-props.test.tsx, resources/js/pages/Conversations/Index.composer-remount.test.tsx, resources/js/types/conversation.ts, resources/js/types/tenant.ts, .agents/skills/ui-ast-to-react/SKILL.md, docs/ui-specs/conversations/01-desktop-list/ast.json, docs/ui-specs/conversations/05-mobile-list/ast.json, docs/ui-specs/conversations/04-desktop-popovers/ast.json
- **Classes/Interfaces**: AppLayoutProps, InboxScopeRibbonProps, ConversationsToolbarProps, ThreadListProps, Conversation, ConversationFilters, ConversationInbox, Inbox, InboxChannel, ConversationTabCounts, TypingIndicatorEntry (@/lib/conversation-utils), PageProps
- **Configuration**: (none)

## Task List

- TASK001 [ ] Implement pure conversation presentation helpers and filter-preserving pagination in resources/js/lib/conversation-utils.ts and resources/js/hooks/useConversationFilters.ts. [ASSET: ./assets/TASK001_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK002 [ ] Expose a stable confirmed-availability updater in resources/js/hooks/useConversationsRealtime.ts. [ASSET: ./assets/TASK002_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK003 [ ] Complete matching localized shell and inbox labels in resources/js/i18n/es.ts and resources/js/i18n/en.ts. [ASSET: ./assets/TASK003_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK004 [ ] Redesign resources/js/layouts/AppLayout.tsx with responsive chrome, optional workspace height, and confirmed locale and availability controls. [ASSET: ./assets/TASK004_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, ui-ast-to-react]
- TASK005 [ ] Implement resources/js/components/conversations/InboxScopeRibbon.tsx with responsive inbox pills and an accessible inbox popover. [ASSET: ./assets/TASK005_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, ui-ast-to-react]
- TASK006 [ ] Implement resources/js/components/conversations/ConversationsToolbar.tsx with tabs, cancellable search, filter controls, and exception-only realtime warnings. [ASSET: ./assets/TASK006_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, ui-ast-to-react]
- TASK007 [ ] Implement resources/js/components/conversations/ThreadRow.tsx as a typed, responsive conversation summary. [ASSET: ./assets/TASK007_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, ui-ast-to-react]
- TASK008 [ ] Implement resources/js/components/conversations/ThreadList.tsx with native scrolling, empty states, and URL pagination. [ASSET: ./assets/TASK008_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, ui-ast-to-react]
- TASK009 [ ] Integrate the modular inbox and full-height scroll bridge in resources/js/pages/Conversations/Index.tsx while preserving legacy controls and composer identity. [ASSET: ./assets/TASK009_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, ui-ast-to-react]

## End Task List

## Unit Test List

- UNIT001 [ ] Add resources/js/lib/conversation-utils.test.ts coverage for getWhatsAppWindowState: non-WhatsApp and absent-window inputs return none, elapsed windows return expired, positive durations below 4 hours return expiring, and exactly 4 hours or greater returns active using a fixed nowMs.
- UNIT002 [ ] Add resources/js/lib/conversation-utils.test.ts coverage for buildPageHref retaining tab, q, inbox_uuids, channels, status, category, assigned_agent_uuid, ai_state, and window while setting the requested page; verify all typed channel-map entries, including meta mapped to text-channel-instagram.
- UNIT003 [ ] Extend resources/js/pages/Conversations/Index.extraction-regression.test.tsx to verify the filter hook exposes filter-preserving buildPageHref and the realtime hook exposes a stable setAvailability callback that updates liveAvailability without a broadcast; retain every existing assertion.
- UNIT004 [ ] Add resources/js/layouts/AppLayout.test.tsx Vitest/jsdom coverage for missing shared props, default locale and availability fallbacks, controlled availability, fullHeight versus standard scrolling, confirmed locale reload, translated locale failure, and availability failure preserving confirmed state.
- UNIT005 [ ] Add resources/js/components/conversations/InboxScopeRibbon.test.tsx coverage for zero through four selected inboxes, clamped mobile/desktop overflow counts, responsive pill classes, accessible Popover with zero or one selection, chip removal, reset, open_count, and filteredTotal.
- UNIT006 [ ] Add resources/js/components/conversations/ConversationsToolbar.test.tsx coverage for tab callbacks and count fallbacks, supplied advanced-filter badge, fake-timer search debounce, Enter submission, clear, tab-switch cancellation, unmount cancellation, and warning visibility for each connection state.
- UNIT007 [ ] Add resources/js/components/conversations/ThreadList.test.tsx coverage for list-level behavior: rendered rows and their selection metadata, the Conversation list and Conversation pagination landmarks, the 'Page 5 of 12' indicator, Previous/Next links with valid filter-preserving page URLs, empty states with the clear-filters action, and container-query class presence; verify DOM structure, responsive classes, and @container classes rather than computed jsdom layout. Row content such as statuses, AI modes, channel icons, WhatsApp-window states, unread and typing metadata, and aria-current lives in ThreadRow.test.tsx (UNIT009) so the two suites do not duplicate each other.
- UNIT008 [ ] Extend resources/js/pages/Conversations/Index.hardening-regression.test.tsx to verify advanced-filter count boundaries, excluding tab, q, and inbox_uuids and treating whitespace-only category or assigned-agent values as inactive, while retaining Status, Apply filters, and New conversation assertions.
- UNIT009 [ ] Add resources/js/components/conversations/ThreadRow.test.tsx coverage for the three-line mobile structure, desktop @container variants, real status labels, AI mode labels, channel icon token classes, WhatsApp-window badge states, unread_count, assigned-agent and typing indicators, tabular-nums timestamps, and aria-current selection on the filter-preserving conversation URL.

## End Unit Test List

## Integration Test List

- INT001 [ ] Use resources/js/layouts/AppLayout.test.tsx with mocked existing HTTP helpers and Inertia router to verify POST /locale confirmation triggers router.reload({ only: ['locale'] }), failed requests do not change confirmed locale, and availability confirmation invokes the controlled updater only after success.
- INT002 [ ] Use resources/js/pages/Conversations/Index.extraction-regression.test.tsx to verify the composed AppLayout-to-realtime availability flow updates the live selector without an echoed Reverb event and does not add duplicate subscriptions; retain existing filter and realtime regressions.
- INT003 [ ] Verify resources/js/pages/Conversations/Index.pagination-errors.test.tsx retains Conversation pagination, 'Page 5 of 12', Previous/Next link roles and valid page parameters, filtered empty-state behavior, and Category/Status inputs. Set locale: 'en' in fixtures that assert English copy without weakening behavioral checks.
- INT004 [ ] Verify resources/js/pages/Conversations/Index.hardening-regression.test.tsx, resources/js/pages/Conversations/Index.extraction-regression.test.tsx, and resources/js/pages/Conversations/Index.additive-props.test.tsx preserve existing navigation, advanced filters, new-conversation behavior, and optional-prop resilience; update only locale fixtures where English assertions require it.
- INT005 [ ] Run resources/js/pages/Conversations/Index.composer-remount.test.tsx unchanged and verify shell/filter/list updates do not remount MessageComposer. Run existing Inboxes/Index test suites unchanged and verify the inherited AppLayout causes no regression.
- INT006 [ ] Verify npm run types:check, npm run check, npm run build, npm run build:ssr, and npx vitest run exit successfully; require zero lint errors or warnings, no test chunks in the SSR build, and at least 164 passing tests. Confirm existing primitives, token, realtime, and hook suites (resources/js/lib/realtime.test.ts, resources/js/hooks/useConversationFilters.test.tsx, resources/js/hooks/useConversationsRealtime.test.tsx) remain untouched and passing, and that adding buildPageHref and setAvailability to the hook return contracts breaks none of their existing assertions.
- INT007 [ ] Inspect the final changed-file set to confirm no Go files, MessageComposer.tsx, docs/ui-specs/**, package dependencies, scroll-area.tsx, or new SSR/E2E harness files were changed or added.

## End Integration Test List

## UI Test List

- UIT001 [ ] In resources/js/layouts/AppLayout.test.tsx verify responsive navbar classes, localized labels, accessible locale and availability controls, and fullHeight variants. Perform manual browser QA for the 52px desktop bar, compact single-row mobile bar, White-Label tokens, and unchanged Dashboard/Inboxes scrolling.
- UIT002 [ ] In resources/js/components/conversations/InboxScopeRibbon.test.tsx verify DOM and responsive classes for the three-desktop/one-mobile cap and accessible popover controls. Manually verify actual responsive visibility and overflow counts at mobile and desktop widths.
- UIT003 [ ] In resources/js/components/conversations/ConversationsToolbar.test.tsx verify tab selection, filter/search accessibility, warning variants, and mobile responsive classes; manually check the filter/search row and horizontal tab scrolling on narrow screens.
- UIT004 [ ] In resources/js/components/conversations/ThreadList.test.tsx and resources/js/components/conversations/ThreadRow.test.tsx verify the three-line mobile DOM, selection ARIA, semantic token classes, and container-query variants. Manually resize the desktop list container to verify progressive degradation, preview truncation, timestamp alignment, and mobile three-line layout because jsdom does not evaluate @container queries.
- UIT005 [ ] Manually verify /conversations at desktop and mobile viewport sizes has one navbar, fixed ribbon/toolbar bands, independently scrollable list and legacy content, visible pagination, and no clipped composer or manual testing controls; exercise New conversation, Open simulator, Customer message body, advanced filters, and the empty-selection state without adding a browser E2E harness.

## End UI Test List

## Reviewer List

- TASK001:
    - ACK001 [ ] The WhatsApp helper returns only the four specified states and does not show a WhatsApp window for other channels.
    - ACK002 [ ] A positive remaining duration below 4 hours is expiring; an unexpired duration at or above 4 hours is active; an elapsed window is expired.
    - ACK003 [ ] Pagination URLs contain the requested page and retain every normalized active filter.
    - ACK004 [ ] The hook exposes buildPageHref without adding a usePage dependency.
    - ACK005 [ ] The channel map covers every InboxChannel and retains the meta domain key.
- TASK002:
    - ACK006 [ ] Calling setAvailability updates liveAvailability through the existing reducer action.
    - ACK007 [ ] The callback identity remains stable across rerenders.
    - ACK008 [ ] Adding the callback does not add subscriptions or change existing message and typing behavior.
    - ACK009 [ ] Initial clock handling remains SSR-safe.
- TASK003:
    - ACK010 [ ] Both dictionaries expose exactly the same keys under the existing strict typing contract.
    - ACK011 [ ] Every new user-visible label can be resolved through the existing i18n API.
    - ACK012 [ ] English pagination interpolates to 'Page 5 of 12' for current page 5 and last page 12.
    - ACK013 [ ] No Pending conversation status is introduced.
- TASK004:
    - ACK014 [ ] The desktop top bar is 52px and mobile navigation stays in one compact row.
    - ACK015 [ ] fullHeight constrains the workspace to the viewport; default layout retains standard scrolling.
    - ACK016 [ ] Missing shared locale, supported locales, and membership props render safely.
    - ACK017 [ ] Locale confirmation triggers only a locale reload; locale failures retain confirmed state and show a translated error.
    - ACK018 [ ] Availability callbacks occur only after successful confirmation and controlled mode adds no Reverb subscription.
    - ACK019 [ ] Dashboard and Inboxes retain functional inherited navigation and content.
    - ACK020 [ ] The implementation uses strict TypeScript and existing dependencies only.
- TASK005:
    - ACK021 [ ] Responsive classes expose at most three selected pills on desktop and one on mobile.
    - ACK022 [ ] Overflow counts are clamped and never display zero or negative overflow.
    - ACK023 [ ] The inbox popover remains accessible with zero or one selected inbox.
    - ACK024 [ ] Removing a chip and resetting scope invoke the correct supplied callbacks.
    - ACK025 [ ] The displayed total comes from filteredTotal and popover counts come from open_count.
    - ACK026 [ ] No matchMedia-based state or DropdownMenu is introduced.
- TASK006:
    - ACK027 [ ] Each tab invokes onTabChange once and displays its provided count or zero.
    - ACK028 [ ] The filter badge displays only the supplied advanced-filter count.
    - ACK029 [ ] Search changes debounce, while Enter and clear act immediately without a later stale update.
    - ACK030 [ ] Tab changes and unmount cancel pending search callbacks.
    - ACK031 [ ] Only disconnected, reconnecting, and failed statuses render the warning banner.
    - ACK032 [ ] The mobile toolbar preserves its filter/search row and horizontally scrollable tabs.
- TASK007:
    - ACK033 [ ] Rows expose the required three-line mobile structure and desktop container-query variants.
    - ACK034 [ ] Selected navigation has aria-current="true" and a filter-preserving conversation URL.
    - ACK035 [ ] Rows show actual status, AI state, unread count, channel, timestamp, and available agent or typing data.
    - ACK036 [ ] Non-WhatsApp rows do not show a WhatsApp-window badge.
    - ACK037 [ ] No Pending label or hardcoded mock-list data is rendered.
    - ACK038 [ ] Counters and timestamps use tabular-nums and operational colors use semantic tokens.
- TASK008:
    - ACK039 [ ] Each supplied conversation renders one row with the correct selection and live metadata.
    - ACK040 [ ] The list retains the Conversation list landmark and native constrained scrolling.
    - ACK041 [ ] Pagination exposes the Conversation pagination navigation landmark and English 'Page 5 of 12' when applicable.
    - ACK042 [ ] Previous and Next are links with valid page parameters that preserve filters.
    - ACK043 [ ] Filtered empty state offers a working clear-filters action.
    - ACK044 [ ] The list contains container-query support without introducing scroll-area.tsx.
- TASK009:
    - ACK045 [ ] The page has one global navbar and renders the new ribbon, toolbar, and list.
    - ACK046 [ ] Confirmed availability changes update liveAvailability even without an originating-socket echo.
    - ACK047 [ ] Advanced-filter count excludes tab, search, and inbox scope, while hasActiveFilters retains them.
    - ACK048 [ ] The desktop advanced-filter panel starts open and its existing controls remain usable.
    - ACK049 [ ] The list, thread viewer, and manual testing card remain reachable and scrollable on desktop and mobile.
    - ACK050 [ ] Conversation navigation and pagination preserve active filters.
    - ACK051 [ ] MessageComposer does not remount because of the shell or list integration.
    - ACK052 [ ] Legacy New conversation, simulator, customer-message, and empty-selection interactions remain operational.
    - ACK053 [ ] No out-of-scope files, dependencies, backend contracts, or UI harnesses are changed.

## End Reviewer List
