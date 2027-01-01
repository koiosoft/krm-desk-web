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
Implement shared, explicitly applied conversation filters in a collapsible desktop sidebar and mobile bottom sheet, replace legacy filters, and add isolated Playwright validation against production frontend builds without backend changes.

## Key Artifacts (to focus on)
- **Files**: package.json, playwright.config.ts, .gitignore, tsconfig.json, vitest.config.ts, vite.config.ts, resources/js/types/conversation.ts, resources/js/hooks/useConversationFilters.ts, resources/js/hooks/useConversationFilters.test.tsx, resources/js/components/conversations/FiltersContent.tsx, resources/js/components/conversations/FiltersSidebar.tsx, resources/js/components/conversations/FiltersSheet.tsx, resources/js/components/conversations/FiltersContent.test.tsx, resources/js/components/conversations/FiltersContainers.test.tsx, resources/js/pages/Conversations/Index.tsx, resources/js/pages/Conversations/Index.pagination-errors.test.tsx, resources/js/pages/Conversations/Index.hardening-regression.test.tsx, resources/js/pages/Conversations/Index.extraction-regression.test.tsx, resources/js/i18n/es.ts, resources/js/i18n/en.ts, resources/js/i18n/i18n.test.ts, e2e/support/inertia-fixtures.ts, e2e/conversations-filters.spec.ts
- **Classes/Interfaces**: ConversationStatusCounts, ConversationsPageProps, FiltersContentProps, FiltersSidebarProps, FiltersSheetProps, UseConversationFiltersResult
- **Configuration**: package.json.devDependencies, package.json.scripts.preview, package.json.scripts.test:e2e, tsconfig.json.include, lint.ignorePatterns, playwright.testDir, playwright.testMatch, playwright.projects, playwright.webServer, VITE_REVERB_APP_KEY, VITE_REVERB_HOST, VITE_REVERB_PORT, VITE_REVERB_SCHEME

## Task List

- TASK001 [ ] Add the permitted Playwright dependency and frontend preview scripts in package.json. [ASSET: ./assets/TASK001_spec.md]
- TASK002 [ ] Configure autonomous production-build Playwright browser projects and ignore their generated artifacts. [ASSET: ./assets/TASK002_spec.md]
- TASK003 [ ] Isolate browser specs from Vitest discovery and frontend production bundles. [ASSET: ./assets/TASK003_spec.md]
- TASK004 [ ] Include browser tooling in the existing TypeScript checking scope. [ASSET: ./assets/TASK004_spec.md]
- TASK005 [ ] Ensure the existing lint command checks browser tooling. [CONTEXT_REQUIRED: The file defining vp check and lint.ignorePatterns was not supplied; it is vite.config.ts, already in TASK003's scope; identify it before editing, and change at most that one file.] [ASSET: ./assets/TASK005_spec.md]
- TASK006 [ ] Add the optional status-count type in resources/js/types/conversation.ts. [ASSET: ./assets/TASK006_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK007 [ ] Add a panel-specific reset to resources/js/hooks/useConversationFilters.ts. [ASSET: ./assets/TASK007_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK008 [ ] Implement the controlled six-section filter content in resources/js/components/conversations/FiltersContent.tsx. [ASSET: ./assets/TASK008_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, ui-ast-to-react]
- TASK009 [ ] Implement the desktop filter sidebar and its single-owner draft in resources/js/components/conversations/FiltersSidebar.tsx. [ASSET: ./assets/TASK009_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, ui-ast-to-react]
- TASK010 [ ] Implement the mobile filter sheet and draft-aware confirmation in resources/js/components/conversations/FiltersSheet.tsx. [ASSET: ./assets/TASK010_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, ui-ast-to-react]
- TASK011 [ ] Replace legacy filters and integrate the responsive panel in resources/js/pages/Conversations/Index.tsx. [ASSET: ./assets/TASK011_spec.md]
## SKILLS_REQUIRED: [inertia-frontend, ui-ast-to-react]
- TASK012 [ ] Add missing filter translations with strict English/Spanish key parity. [ASSET: ./assets/TASK012_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]

## End Task List

## Unit Test List

- UNIT001 [ ] Extend resources/js/hooks/useConversationFilters.test.tsx to verify clearPanelFilters removes all seven panel fields, preserves tab and q, normalizes and serializes canonically, and makes exactly one injected navigation with preserveState, preserveScroll, and replace; retain the exact {} assertion for global clearFilters and unchanged advanced-filter counting.
- UNIT002 [ ] Add resources/js/components/conversations/FiltersContent.test.tsx covering all six sections, every controlled filter change, category trimming and suggestions, active-agent choices, fallback UUID agent-123, supported window/status values, inbox search and grouping, All inboxes, channel icons, and optional open_count styling.
- UNIT003 [ ] In resources/js/components/conversations/FiltersContent.test.tsx, test statusCounts present and absent, missing optional counts without NaN or fabricated zero, no Pending or active window value, English and Spanish labels, and controlled rerenders without an independent draft.
- UNIT004 [ ] Add resources/js/components/conversations/FiltersContainers.test.tsx covering closed/open rendering, accessible roles and names, desktop explicit Apply, Escape cleanup, mobile footer and closing behavior, and clear handlers resetting the local draft while preserving tab and q.
- UNIT005 [ ] In resources/js/components/conversations/FiltersContainers.test.tsx, verify draft synchronization on appliedFilters identity changes and reopening; test mobile CTA labels for unchanged drafts with and without matchingCount, pending drafts, and normalized-equivalent drafts.
- UNIT006 [ ] In resources/js/components/conversations/FiltersContainers.test.tsx, mount InboxScopeRibbon alongside the panel and assert document IDs remain unique, labels target the intended controls, and the panel never uses inbox-scope-* IDs.
- UNIT007 [ ] Use resources/js/i18n/i18n.test.ts to verify strict dictionary parity and dynamic interpolation for the new filter labels, count summaries, and CTA states.

## End Unit Test List

## Integration Test List

- INT001 [ ] Migrate resources/js/pages/Conversations/Index.pagination-errors.test.tsx, Index.hardening-regression.test.tsx, and Index.extraction-regression.test.tsx to open the initially closed panel and operate the shared controls; preserve all URL, pagination, error, reset, and unknown-agent assertions without weakening them.
- INT002 [ ] Extend page-level coverage in resources/js/pages/Conversations/Index.extraction-regression.test.tsx for an open sidebar receiving changes from ribbon toggles, the +N more popover, toolbar global reset, and server filters; assert draft resynchronization, canonical navigation, unchanged badge counting, and one visit per explicit application.
- INT003 [ ] Verify page integration under jsdom with no matchMedia and under SSR rendering, then simulate client breakpoint changes; assert no exception, hydration mismatch, duplicate active content, or loss of applied filter state.
- INT004 [ ] Implement e2e/support/inertia-fixtures.ts as browser-test support that reads public/build/manifest.json, resolves the resources/js/app.tsx entry and emitted CSS, and serves escaped Inertia bootstrap HTML without /@vite/client or React Refresh preambles. Respond to X-Inertia navigation with valid page JSON and headers, applying actual CSV inbox/channel filters, tab, q, ai_state, window, category, status, assigned_agent_uuid, and pagination in memory.
- INT005 [ ] In e2e/support/inertia-fixtures.ts, provide fixtures with status_counts present and absent, deterministic server totals and category/agent data, successful presence heartbeat/availability and locale responses, and a 204 disconnect response. Abort unexpected API or WebSocket traffic and install console.error/pageerror collection before loading the page; require no Go server, database, or external credentials.
- INT006 [ ] Validate tooling isolation and regression gates: install or cache Chromium with npx playwright install chromium, confirm the preview manifest readiness URL returns 200, and verify npm run types:check, npm run check, npm run build, npm run build:ssr, npx vitest run, and npm run test:e2e succeed with real CLI evidence. Require at least 220 Vitest tests, no E2E discovery by Vitest, and no test/spec chunks in public/build/ or bootstrap/ssr/.
- INT007 [ ] Keep Index.composer-remount.test.tsx, Inboxes/Index.*.test.tsx, and tokens.test.ts unchanged and passing; inspect the final diff for no Go, MessageComposer.tsx, docs/ui-specs/**, prohibited clean-room directories, or design-system source changes (.sdd/core/specs/DESIGN_SYSTEM.md is pending deletion: it must not be modified or used as a source of literals), and no new typing/lint suppressions.

## End Integration Test List

## UI Test List

- UIT001 [ ] Add e2e/conversations-filters.spec.ts desktop coverage at 1280×800: open filters below the ribbon and toolbar, measure the sidebar near 290px, assert ThreadList width decreases, verify internal vertical scrolling, and require document scrollWidth <= innerWidth before and after opening.
- UIT002 [ ] Run the desktop sidebar layout scenario at 900×800 to cover the 768–1023px range; verify the sidebar pushes rather than overlays or collapses ThreadList, container-query degradation remains usable, and the bridge detail column retains its existing visibility rules.
- UIT003 [ ] In e2e/conversations-filters.spec.ts, apply multi-section combinations and assert one canonical navigation, CSV query serialization, badge counts, filter preservation through pagination, panel Clear all preserving tab/q, global clear resetting everything, and open-panel synchronization after ribbon and popover changes.
- UIT004 [ ] Add mobile coverage at 390×844 for a compact single-row navbar, one ribbon pill plus overflow popover, three-line thread rows, and no horizontal overflow. Open the bottom sheet and measure its height against 85dvh; verify overlay, drag handle, internal scrolling, visible fixed safe-area footer, accessible closing, and exactly one active control surface.
- UIT005 [ ] Verify mobile CTA honesty in e2e/conversations-filters.spec.ts: unchanged drafts display the fixture's Show N threads total, absent totals display Show threads, and changing any filter replaces the label with Apply filters without a stale count; confirming closes the sheet and updates the canonical URL and badge.
- UIT006 [ ] Exercise English/Spanish switching, optional status counts present and absent, missing optional inbox counts, fallback agent UUID selection, desktop Escape, mobile Escape, close buttons, and responsive resizing; assert no duplicate IDs and preserve the existing thread scroll and composer behavior.
- UIT007 [ ] Require zero console.error events, zero pageerror events, and no WebSocket connections in every desktop, intermediate-width, and mobile browser scenario using the real compiled application bundle.

## End UI Test List

## Reviewer List

- TASK001:
    - ACK001 [ ] The only newly introduced direct dependency is @playwright/test in devDependencies.
    - ACK002 [ ] npm run preview invokes vp preview and npm run test:e2e invokes Playwright.
    - ACK003 [ ] Existing package scripts retain their behavior.
- TASK002:
    - ACK004 [ ] All three projects use the required viewports and discover only e2e/**/*.spec.ts.
    - ACK005 [ ] Readiness checks the manifest artifact rather than the nonexistent root document.
    - ACK006 [ ] An occupied preview port does not cause reuse of a potentially unrelated bundle.
    - ACK007 [ ] All four Reverb build-time variables are explicitly blank.
    - ACK008 [ ] Generated browser-test artifacts are ignored.
- TASK003:
    - ACK009 [ ] Vitest discovers no e2e/**/*.spec.ts files.
    - ACK010 [ ] Client and SSR builds contain no *.test* or *.spec* chunks.
    - ACK011 [ ] Existing application page discovery remains functional.
- TASK004:
    - ACK012 [ ] npm run types:check covers browser specs, their support modules, and playwright.config.ts.
    - ACK013 [ ] No separate E2E TypeScript configuration is introduced.
    - ACK014 [ ] Strict checking remains enabled without suppression directives.
- TASK005:
    - ACK015 [ ] npm run check covers both browser specs and playwright.config.ts.
    - ACK016 [ ] Lint configuration does not ignore e2e/ or playwright.config.ts.
    - ACK017 [ ] The command retains zero-error and zero-warning enforcement without suppressions.
- TASK006:
    - ACK018 [ ] ConversationStatusCounts requires exactly the supported status keys with numeric values, and the optional status_counts field is declared on ConversationsPageProps in resources/js/types/conversation.ts.
    - ACK019 [ ] Existing filter and channel unions retain their current meanings.
    - ACK020 [ ] No Go files, migrations, or backend contracts are modified.
- TASK007:
    - ACK021 [ ] Panel reset clears all seven managed filters and preserves tab and q.
    - ACK022 [ ] Panel reset performs one canonical navigation with the existing visit options.
    - ACK023 [ ] Global reset still sends exactly {}.
    - ACK024 [ ] Inbox scope, tab, and q do not increase the advanced-filter badge.
- TASK008:
    - ACK025 [ ] All six sections update the controlled draft without navigating or storing a second draft.
    - ACK026 [ ] Search and channel grouping expose the expected inbox controls and optional counts.
    - ACK027 [ ] Optional values never produce NaN or fabricated zero counts.
    - ACK028 [ ] Status never includes Pending and the window selector never includes active.
    - ACK029 [ ] An assigned UUID missing from agents remains selected and is not discarded.
    - ACK030 [ ] Panel IDs do not collide with a simultaneously mounted InboxScopeRibbon.
    - ACK031 [ ] Existing maps and UI primitives are reused without local replacements.
- TASK009:
    - ACK032 [ ] The open sidebar has the required fixed width, internal scrolling, header, and explicit apply footer.
    - ACK033 [ ] Typing or toggling filters changes only draft state until Apply is clicked.
    - ACK034 [ ] Applied-filter changes from external controls immediately resynchronize an open sidebar.
    - ACK035 [ ] Clear all resets visible controls and preserves toolbar scope.
    - ACK036 [ ] Escape and the close button close the sidebar without leaking listeners.
- TASK010:
    - ACK037 [ ] The sheet has a computed height of approximately 85dvh, a scrolling body, and a visible fixed footer.
    - ACK038 [ ] Pending changes immediately suppress the applied result count in the CTA.
    - ACK039 [ ] An unchanged draft without matchingCount displays Show threads rather than zero.
    - ACK040 [ ] Confirmation applies once and closes; Escape and close controls also work.
    - ACK041 [ ] External applied-filter changes and local clearing keep the draft synchronized.
- TASK011:
    - ACK042 [ ] The panel starts closed and the toolbar opens the correct responsive container.
    - ACK043 [ ] Only one FiltersContent instance is active, including after crossing the breakpoint.
    - ACK044 [ ] SSR, first hydration, and jsdom without matchMedia do not throw or mismatch.
    - ACK045 [ ] The open sidebar reduces ThreadList width without horizontal overflow at both 1280px and 900px.
    - ACK046 [ ] Index.tsx forwards the optional status_counts as statusCounts and server filtered_total as matchingCount without deriving counts from conversation rows.
    - ACK047 [ ] Panel applications preserve scroll and state through one canonical Inertia visit.
    - ACK048 [ ] Unknown assigned-agent UUIDs and discovered category suggestions remain available.
    - ACK049 [ ] The legacy controls and states are removed while protected bridge behavior remains intact.
- TASK012:
    - ACK050 [ ] Both dictionaries have identical keys and interpolation contracts.
    - ACK051 [ ] All new panel controls and dynamic footer labels are localized.
    - ACK052 [ ] Existing translations remain usable and i18n parity checks remain satisfied.
    - ACK053 [ ] Closure evidence for every task and test records real CLI output (exit codes and counts), including Playwright alongside Vitest for UI closures.

## End Reviewer List
