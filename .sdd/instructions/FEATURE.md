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
Establish additive frontend foundations for the conversations redesign: semantic tokens, nine shared UI primitives, expanded TypeScript contracts, typed Spanish/English localization, and an availability client, without backend changes or protected-page regressions.

## Key Artifacts (to focus on)
- **Files**: resources/css/app.css, resources/js/components/ui/popover.tsx, resources/js/components/ui/sheet.tsx, resources/js/components/ui/select.tsx, resources/js/components/ui/tabs.tsx, resources/js/components/ui/tooltip.tsx, resources/js/components/ui/separator.tsx, resources/js/components/ui/textarea.tsx, resources/js/components/ui/dialog.tsx, resources/js/components/ui/checkbox.tsx, resources/js/types/conversation.ts, resources/js/types/agent.ts, resources/js/types/tenant.ts, resources/js/types/index.ts, resources/js/i18n/es.ts, resources/js/i18n/en.ts, resources/js/i18n/index.ts, resources/js/lib/presence.ts, resources/js/lib/realtime.ts, resources/js/lib/utils.ts, resources/js/i18n/i18n.test.ts, resources/js/lib/presence.availability.test.ts, resources/js/components/ui/primitives.test.tsx, resources/js/pages/Conversations/Index.additive-props.test.tsx, .sdd/core/specs/FRONTEND_UI.md, docs/ui-specs/krm_desk_design_system.md, handlers/conversations/ai_turn_traces.go, handlers/conversations/filters.go
- **Classes/Interfaces**: AIControlState, ConversationTab, ConversationWindowFilter, ConversationTabCounts, AITurnTrace, Conversation, ConversationFilters, ConversationsPageProps, PageProps, AgentAvailability, PresenceAvailabilityResponse, SupportedLocale, TranslationKey, Translator, LocaleUpdateError, Popover, Sheet, Select, Tabs, Tooltip, Separator, Textarea, Dialog, Checkbox
- **Configuration**: (none)

## Task List

- TASK001 [ ] Add the complete operational semantic token layer in resources/css/app.css without modifying existing declarations. [ASSET: ./assets/TASK001_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK002 [ ] Implement the shared Popover primitive in resources/js/components/ui/popover.tsx. [ASSET: ./assets/TASK002_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK003 [ ] Implement the shared Dialog primitive in resources/js/components/ui/dialog.tsx. [ASSET: ./assets/TASK003_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK004 [ ] Implement the directional Sheet primitive in resources/js/components/ui/sheet.tsx. [ASSET: ./assets/TASK004_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK005 [ ] Implement the shared Select primitive in resources/js/components/ui/select.tsx. [ASSET: ./assets/TASK005_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK006 [ ] Implement the shared Tabs primitive in resources/js/components/ui/tabs.tsx. [ASSET: ./assets/TASK006_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK007 [ ] Implement the shared Tooltip primitive in resources/js/components/ui/tooltip.tsx. [ASSET: ./assets/TASK007_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK008 [ ] Implement the shared Separator primitive in resources/js/components/ui/separator.tsx. [ASSET: ./assets/TASK008_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK009 [ ] Implement the shared Textarea primitive in resources/js/components/ui/textarea.tsx. [ASSET: ./assets/TASK009_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK010 [ ] Implement the shared Checkbox primitive in resources/js/components/ui/checkbox.tsx. [ASSET: ./assets/TASK010_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK011 [ ] Extend the conversation TypeScript contract in resources/js/types/conversation.ts with backward-compatible operational fields. [ASSET: ./assets/TASK011_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK012 [ ] Declare the canonical availability type and publish the new contract types through resources/js/types/agent.ts and resources/js/types/index.ts. [ASSET: ./assets/TASK012_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK013 [ ] Add shared optional locale props in resources/js/types/tenant.ts. [ASSET: ./assets/TASK013_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK014 [ ] Create parity-checked Spanish and English dictionaries in resources/js/i18n/es.ts and resources/js/i18n/en.ts. [CONTEXT_REQUIRED: resolved — the leaf-key inventory is enumerated in ./assets/TASK014_spec.md; English strings are the frozen screen literals and Spanish is their neutral Latin American translation.] [ASSET: ./assets/TASK014_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK015 [ ] Implement deterministic translation and system-event formatting in resources/js/i18n/index.ts. [ASSET: ./assets/TASK015_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK016 [ ] Implement the guarded JSON locale-preference client in resources/js/i18n/index.ts. [ASSET: ./assets/TASK016_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]
- TASK017 [ ] Append an independent availability-update client to resources/js/lib/presence.ts. [ASSET: ./assets/TASK017_spec.md]
## SKILLS_REQUIRED: [inertia-frontend]

## End Task List

## Unit Test List

- UNIT001 [ ] In resources/js/i18n/i18n.test.ts, verify Spanish/English runtime key parity alongside the compile-time constraint, translation lookup, createTranslator, repeated and missing placeholder interpolation, own-property substitution, and plain-text handling.
- UNIT002 [ ] In resources/js/i18n/i18n.test.ts, verify resolveLocale for es, en, uppercase and surrounding whitespace, null, undefined, empty strings, and unknown locales; stub navigator.language as en-US and prove unsupported or absent input still resolves to es without consulting browser storage or document.
- UNIT003 [ ] In resources/js/i18n/i18n.test.ts, exercise all eight system-event codes in both languages, agent_name and reason interpolation, ignored non-whitelisted parameters, trimmed non-empty values, and verbatim fallback bodies for null, empty, and unknown codes; assert no raw systemEvent.* key is returned.
- UNIT004 [ ] In resources/js/lib/presence.availability.test.ts, verify empty, whitespace-only, null, and absent socket IDs omit X-Socket-ID while non-empty IDs are trimmed; prove availability updates still execute without a socket and never include socket_id in the body.

## End Unit Test List

## Integration Test List

- INT001 [ ] In resources/js/i18n/i18n.test.ts under Vitest jsdom, mock the fetch boundary and verify exactly one POST /locale with JSON-only locale body, same-origin credentials, Accept and Content-Type headers, and CSRF headers from the existing helper. Verify the confirmed response locale is returned, including when it differs from the requested locale.
- INT002 [ ] In resources/js/i18n/i18n.test.ts under Vitest jsdom, verify LocaleUpdateError for non-ok responses including invalid-locale rejection, redirected status-200 HTML login responses, non-JSON content types, malformed JSON, and request failures; mock the SSR guard and assert zero fetch calls and a null resolution.
- INT003 [ ] In resources/js/lib/presence.availability.test.ts under Vitest jsdom, verify POST /presence/availability for online, away, and offline with exact availability-only JSON, same-origin credentials, CSRF and JSON headers, conditional X-Socket-ID, and successful response propagation. Cover unauthorized, forbidden, validation-error, redirected, non-JSON, malformed-JSON, and network-failure responses, asserting null resolution and onError reporting; verify SSR and missing fetch perform no request.
- INT004 [ ] Rewrite resources/js/pages/Conversations/Index.additive-props.test.tsx to import its contract types from '@/types' instead of local mirrored interfaces. Compile a full additive page payload containing locale, supported_locales, tab_counts, filtered_total, all 13 trace fields, unread_count, ai_control_state, open_count, system_event, system_params, and item_title. Permit only a legacy intersection for inboxes, agents, contacts, and can_simulate_inbound; avoid tautological field-value assertions and retain clean-render and legacy-body-fallback coverage.
- INT005 [ ] Verify type-level compatibility through npm run types:check, including dictionary missing/extra-key rejection, all barrel exports, complete trace projection, optional new fields, and untouched availability string fields. Verify npm run check reports zero errors and warnings and npm run build and npm run build:ssr exit successfully without creating resources/js/ssr.tsx.
- INT006 [ ] Verify the required normative update to .sdd/core/specs/FRONTEND_UI.md: retain the title and existing sections unchanged, append the supplied Two-Layer Token Doctrine, Native Typed Localization, and Design-Artifact Consumption Protocol sections, and preserve their requirements for tenant-owned branding, fixed operational tokens, --channel-* naming, light/dark mappings, exact dictionary parity, deterministic server-prop locale resolution, JSON-persisted confirmed preference, closed system-event catalogue, SSR guards, AST hierarchy translation, prohibited prototype markup/color transcription, primitive/icon mapping, and hierarchy/token verification. Confirm the document contains no Pending, prototype HTML reference, or literal code block.
- INT007 [ ] Run all automated tests exclusively with npx vitest run in jsdom using the existing alias and test discovery configuration. Preserve all 52 baseline cases across the existing eight test files and confirm the total does not decrease. Audit the change set for only the specified source, dictionary, test, and normative-spec files — including the new resources/js/components/ui/primitives.test.tsx — and require no Go, migration, database, package-manifest, lockfile, protected-page, excluded-directory, or deferred-feature changes.

## End Integration Test List

## UI Test List

- UIT001 [ ] In resources/js/pages/Conversations/Index.additive-props.test.tsx under Vitest jsdom, render the protected conversations page with the full typed additive payload and assert clean rendering, no console.error calls, and unchanged legacy message-body fallback. Keep the page implementation, DOM, and aria-labels untouched; do not assert future trace or filter rendering.
- UIT002 [ ] Add a new shared-primitive render suite in resources/js/components/ui/primitives.test.tsx using Vitest jsdom, without wiring primitives into any production page. Verify Sheet defaults to data-side='right', side='bottom' produces data-side='bottom', directional variants are distinguishable, and Dialog composition retains accessible title, description, trigger, and dismissal behavior.
- UIT003 [ ] Within resources/js/components/ui/primitives.test.tsx under Vitest jsdom, verify Select selection and keyboard behavior, Tabs trigger/content switching, Checkbox checked/indeterminate/disabled behavior, Textarea native input and disabled props, Separator orientation, and Popover/Tooltip trigger-content behavior. Check relevant rendered data-slot attributes and caller className merging without changing production consumers.
- UIT004 [ ] Verify that all 24 light/dark token pairs and Tailwind mappings match the frozen contract and that changing tenant primary values leaves fixed operational tokens unchanged. Because the Vitest configuration sets css: false, assert this by reading resources/css/app.css as source text rather than via computed styles or a render; confirm the fixed unread and presence-dot pairs are identical in both blocks. Audit new primitive sources for semantic color utilities only and confirm Conversations/Index.tsx, Inboxes/Index.tsx, and AppLayout.tsx remain byte-identical, providing the protected-surface zero-regression guarantee.

## End UI Test List

## Reviewer List

- TASK001:
    - ACK001 [ ] Each of :root, .dark, and @theme inline contains exactly 24 additive Layer-2 entries matching the specified names and values.
    - ACK002 [ ] The diff contains no modified, removed, or reordered existing CSS declarations.
    - ACK003 [ ] Unread and presence-dot colors remain identical in light and dark mode and independent of tenant primary colors.
    - ACK004 [ ] All mappings reference their corresponding semantic token and introduce no Layer-1 name collision.
- TASK002:
    - ACK005 [ ] Popover wrappers support the Radix trigger/content composition and preserve caller props and className.
    - ACK006 [ ] Exports follow house naming, data-slot, strict typing, and semantic styling conventions.
    - ACK007 [ ] The file imports safely without browser globals and requires no package manifest changes.
- TASK003:
    - ACK008 [ ] Dialog supports accessible trigger, content, title, description, and close composition.
    - ACK009 [ ] Caller props and className are preserved and merged through cn.
    - ACK010 [ ] The new file type-checks and lints without warnings and is safe to import during SSR.
- TASK004:
    - ACK011 [ ] All required Sheet exports are available with strict prop types.
    - ACK012 [ ] Omitting side selects right; each allowed side produces the corresponding data-side and positioning.
    - ACK013 [ ] The bottom variant supports the specified viewport-height cap and rounded top edge.
    - ACK014 [ ] Sheet uses Dialog from the umbrella barrel and introduces no raw or palette color classes.
- TASK005:
    - ACK015 [ ] Every required Select export is available through the new module.
    - ACK016 [ ] Select preserves value changes, keyboard navigation, disabled-item behavior, and accessible labeling.
    - ACK017 [ ] Caller props and styling are preserved without weakening types or changing dependencies.
- TASK006:
    - ACK018 [ ] Tabs supports accessible list, trigger, and content composition with controlled or default selection.
    - ACK019 [ ] Active and focus states use semantic styling and caller className is merged.
    - ACK020 [ ] The module type-checks, lints without warnings, and imports safely during SSR.
- TASK007:
    - ACK021 [ ] Tooltip supports provider-driven behavior and accessible trigger/content composition.
    - ACK022 [ ] Caller props, className, and Radix positioning options remain usable.
    - ACK023 [ ] The module follows house conventions and imports without browser-global access.
- TASK008:
    - ACK024 [ ] Horizontal and vertical orientation props reach the underlying Radix separator.
    - ACK025 [ ] Decorative and accessible separator behavior remain available.
    - ACK026 [ ] Semantic styles and caller className are merged through cn with strict types.
- TASK009:
    - ACK027 [ ] Native value, defaultValue, onChange, disabled, and accessibility props remain usable.
    - ACK028 [ ] Textarea exposes the expected data-slot and merges caller className.
    - ACK029 [ ] The implementation type-checks and lints without warnings.
- TASK010:
    - ACK030 [ ] Checked, unchecked, indeterminate, and disabled states preserve Radix behavior.
    - ACK031 [ ] Keyboard interaction and accessible labeling remain supported.
    - ACK032 [ ] The file follows the shared strict typing, data-slot, and semantic styling conventions.
- TASK011:
    - ACK033 [ ] All five new public conversation types are exported with the exact specified unions and field shapes.
    - ACK034 [ ] AITurnTrace includes all 13 fields with the specified optionality and nullability.
    - ACK035 [ ] Every addition to an existing interface is optional and existing hand-built fixtures continue compiling.
    - ACK036 [ ] Existing conversation, message, chunk, and pagination fields remain unchanged.
- TASK012:
    - ACK037 [ ] AgentAvailability has exactly one declaration and is importable from '@/types'.
    - ACK038 [ ] Every new conversation public type is importable from the public barrel.
    - ACK039 [ ] Existing availability string fields and existing barrel exports remain unchanged.
    - ACK040 [ ] Protected production surfaces compile without edits.
- TASK013:
    - ACK041 [ ] PageProps accepts locale and supported_locales while existing payloads may omit both.
    - ACK042 [ ] TenantSummary.default_locale and existing tenant contracts remain unchanged.
    - ACK043 [ ] Existing consumers and fixtures continue type-checking.
- TASK014:
    - ACK044 [ ] Spanish is the as-const master and English has exactly the same compile-time key set.
    - ACK045 [ ] All specified namespaces and all eight exact event codes have entries in both languages.
    - ACK046 [ ] Removing or adding an English key causes type checking to fail.
    - ACK047 [ ] Dictionaries introduce no localization dependency or production consumer.
- TASK015:
    - ACK048 [ ] Locale resolution is deterministic, case-insensitive for es/en, and independent of ambient browser preferences.
    - ACK049 [ ] Translation and translator factories perform plain-text interpolation without mutating dictionaries.
    - ACK050 [ ] All eight recognized events produce translations with only whitelisted parameters.
    - ACK051 [ ] Unknown or absent event codes preserve the fallback body exactly and never expose translation keys.
    - ACK052 [ ] No production UI imports the module and no useLocale hook is exported.
- TASK016:
    - ACK053 [ ] A browser call sends exactly one JSON POST with the required headers, credentials, and locale-only body.
    - ACK054 [ ] Successful calls return the server-confirmed locale rather than unconditionally echoing the requested value.
    - ACK055 [ ] HTTP rejection, redirects, non-JSON responses, and malformed JSON surface as LocaleUpdateError.
    - ACK056 [ ] SSR calls perform zero fetch calls and resolve to null, never echoing a fabricated confirmed locale.
    - ACK057 [ ] The client has no Inertia dependency or production-component consumer.
- TASK017:
    - ACK058 [ ] The endpoint constant, response interface, function, and canonical type re-export are available.
    - ACK059 [ ] The request body contains only availability, and requests work without a socket.
    - ACK060 [ ] A trimmed non-empty socket ID is sent only as X-Socket-ID; empty or absent IDs omit the header.
    - ACK061 [ ] SSR and unavailable-fetch calls resolve to null without requests.
    - ACK062 [ ] Request and parsing failures resolve to null and invoke the supplied error callback.
    - ACK063 [ ] Existing presence functions and postPresenceJson remain byte-identical.

## End Reviewer List
