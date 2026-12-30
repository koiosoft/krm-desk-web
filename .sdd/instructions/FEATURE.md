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
Provide SSR-safe backend locale preferences, structured system-note metadata, conversation projection enhancements, manual human-agent assignment, and explicit availability with consistent database and Redis state.

## Key Artifacts (to focus on)
- **Files**: database/migrations/2024_01_01_000200_add_locale_preferences.go, database/migrations/migrations.go, models/user.go, models/tenant.go, models/locale.go, models/system_event.go, config/locale.go, .env.example, bootstrap/app.go, handlers/locale/update.go, handlers/dashboard/dashboard.go, handlers/inboxes/index.go, handlers/conversations/index.go, handlers/conversations/control.go, handlers/conversations/assign.go, handlers/conversations/ai_turn_traces.go, handlers/presence/presence.go, handlers/presence/availability.go, routes/web.go, models/locale_test.go, models/system_event_test.go, config/locale_test.go, handlers/locale/update_test.go, handlers/conversations/control_test.go, handlers/conversations/assign_test.go, handlers/conversations/index_test.go, handlers/conversations/ai_turn_traces_test.go, handlers/presence/presence_test.go, handlers/presence/availability_test.go, resources/js/pages/Conversations/Index.additive-props.test.tsx, resources/js/pages/Inboxes/Index.additive-props.test.tsx
- **Classes/Interfaces**: models.User, models.Tenant, config.Locale, MessageProp, ConversationInboxProp, AITurnTraceChunkProp, services.AgentCache, services.AgentPresence, ws.Broadcaster, ws.RecordingBroadcaster
- **Configuration**: APP_LOCALE=es

## Task List

- TASK001 [ ] Add locale preference fields to the user and tenant models. [ASSET: ./assets/TASK001_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, database-and-models, auth-and-authorization]
- TASK002 [ ] Ensure authenticated sessions hydrate the persisted user locale. [CONTEXT_REQUIRED: Verified against go.laravel.com v0.4.0 — guard.load calls ModelUsers.Find then model.Find then db.Query.First, and db/read.go:223-224 emits select * when no columns are set, so the new locale field hydrates with no guard change; add the db:"locale" tag in TASK001 and pin it with the INT002 end-to-end test.] [ASSET: ./assets/TASK002_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, auth-and-authorization, database-and-models]
- TASK003 [ ] Add and register the additive locale-preferences migration. [ASSET: ./assets/TASK003_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, database-and-models]
- TASK004 [ ] Implement deterministic locale validation and resolution in models/locale.go. [ASSET: ./assets/TASK004_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK005 [ ] Introduce registered application locale configuration and its environment default. [ASSET: ./assets/TASK005_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK006 [ ] Register locale configuration and expose SSR-safe shared Inertia locale props. [ASSET: ./assets/TASK006_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, inertia-frontend, auth-and-authorization]
- TASK007 [ ] Implement the authenticated locale preference update handler. [ASSET: ./assets/TASK007_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, validation-and-input, auth-and-authorization, database-and-models, inertia-frontend]
- TASK008 [ ] Add tenant-aware locale overrides to Dashboard and Inboxes page responses, creating TenantProp.DefaultLocale and extending each handler's loadActiveTenants SELECT and tenantRow. [ASSET: ./assets/TASK008_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, inertia-frontend, database-and-models]
- TASK009 [ ] Add tenant-aware locale resolution to conversation list and detail responses, creating TenantProp.DefaultLocale and extending its loadActiveTenants SELECT and tenantRow identically to TASK008. [ASSET: ./assets/TASK009_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, inertia-frontend, database-and-models]
- TASK010 [ ] Implement the closed system-event catalogue and safe metadata construction. [ASSET: ./assets/TASK010_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps]
- TASK011 [ ] Update human takeover and return-to-AI notes while preserving pause audit history. [ASSET: ./assets/TASK011_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, database-and-models, queues-and-workflows]
- TASK012 [ ] Add structured metadata to inactivity-abandonment notes. [CONTEXT_REQUIRED: The single owning producer is services/automation_inactivity.go; confirm the notes there are created inline with existing automation_event and previous_status keys before merging system_event/system_params.] [ASSET: ./assets/TASK012_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, database-and-models, queues-and-workflows]
- TASK013 [ ] Add structured metadata to human-to-bot reopening notes. [CONTEXT_REQUIRED: This producer has TWO owning files, jobs/process_incoming_message.go (createReopenBounceSystemNote) and handlers/conversations/actions.go (createSimulatedReopenBounceSystemNote); both must receive the identical additive merge so the two reopening paths cannot drift.] [ASSET: ./assets/TASK013_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, database-and-models, queues-and-workflows]
- TASK014 [ ] Add structured metadata to JEV handoff notes. [CONTEXT_REQUIRED: The body is decided in services/ai_supervisor.go but the note is created in services/ai_turn_persistence.go (createHandoffSystemNote); the additive merge belongs in the single creator so JEV, media-policy, and AI-fallback handoffs cannot drift.] [ASSET: ./assets/TASK014_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, database-and-models, queues-and-workflows]
- TASK015 [ ] Add structured metadata to media-policy handoff notes. [CONTEXT_REQUIRED: The reason is decided in services/ai_preturn.go (PreTurnReasonMediaHandoffHuman) but the note is created in services/ai_turn_persistence.go (createHandoffSystemNote); the additive merge belongs in the single creator and this producer's catalogue code must stay media_policy_handoff.] [ASSET: ./assets/TASK015_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, database-and-models, queues-and-workflows]
- TASK016 [ ] Add structured metadata to AI fallback handoff notes. [CONTEXT_REQUIRED: The body is decided in services/ai_supervisor.go (defaultJEVFallbackHandoffSystemNote) but the note is created in services/ai_turn_persistence.go (createHandoffSystemNote); AITurnLogOutcomeFallbackHandoff must map to catalogue code ai_fallback_handoff rather than reusing jev_handoff.] [ASSET: ./assets/TASK016_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, database-and-models, queues-and-workflows]
- TASK017 [ ] Project safe structured system-note fields without changing the existing metadata contract. [ASSET: ./assets/TASK017_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, inertia-frontend]
- TASK018 [ ] Enrich retrieved trace chunks with tenant-isolated knowledge-item titles. [ASSET: ./assets/TASK018_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, database-and-models]
- TASK019 [ ] Add always-present open conversation counts to projected inboxes. [ASSET: ./assets/TASK019_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, database-and-models]
- TASK020 [ ] Implement manual assignment to an active human agent using existing control-transition helpers. [ASSET: ./assets/TASK020_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, auth-and-authorization, validation-and-input, database-and-models, queues-and-workflows, inertia-frontend]
- TASK021 [ ] Implement explicit availability updates with post-commit cache synchronization. [ASSET: ./assets/TASK021_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, auth-and-authorization, validation-and-input, database-and-models, queues-and-workflows]
- TASK022 [ ] Preserve away status in every heartbeat database and cache update path. [ASSET: ./assets/TASK022_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, database-and-models, queues-and-workflows]
- TASK023 [ ] Register the new locale, assignment, and availability routes with their required middleware. [ASSET: ./assets/TASK023_spec.md]
## SKILLS_REQUIRED: [writing-laravel-go-apps, auth-and-authorization]

## End Task List

## Unit Test List

- UNIT001 [ ] In models/locale_test.go, verify supported locale ordering, trim/lowercase normalization, rejection of empty and unsupported inputs, nil preferences, and every user-to-tenant-to-application fallback combination.
- UNIT002 [ ] In config/locale_test.go, verify registrar/context configuration resolution and safe es fallback for absent, empty, and unsupported APP_LOCALE values without direct environment reads.
- UNIT003 [ ] In models/system_event_test.go, verify the exact eight-code catalogue, rejection of unknown codes, additive metadata merging, agent_name/reason whitelisting, Unicode-aware 200-rune limits, and removal of sensitive reason content.
- UNIT004 [ ] In handlers/conversations/index_test.go, verify system-note projection for valid, missing, unknown, and malformed metadata; reject nonstring or forbidden parameters, preserve the existing ChannelMetadata contract, and omit new fields for historical notes.
- UNIT005 [ ] In handlers/conversations/index_test.go, verify inbox projection serializes open_count even when zero and maps grouped results to the correct existing inboxes.
- UNIT006 [ ] In handlers/conversations/ai_turn_traces_test.go, verify UUID deduplication, the defensive cap across multiple traces, empty-input query avoidance, 160-rune title sanitization, and exact Snippet #<n> or Snippet fallbacks.
- UNIT007 [ ] In handlers/conversations/control_test.go, replace the previous overwrite expectations around the existing frozen timestamp, human_takeover reason, updated fields, and preseeded audit fixture with conditional preservation expectations; retain ReturnToAI clearing assertions.
- UNIT008 [ ] In handlers/conversations/assign_test.go, verify agent UUID validation, conditional pause-audit initialization, preservation of existing root causes, unread reset, the single agent_assigned note, and the exact control-transition updatedFields contract.
- UNIT009 [ ] In handlers/presence/presence_test.go, verify effective availability preserves online and away and promotes offline to online in both database update planning and cache-write branches.
- UNIT010 [ ] In handlers/presence/availability_test.go and handlers/locale/update_test.go, verify canonical input validation, sanitized errors, handler method handling where specified, and absence of mutation for invalid input.

## End Unit Test List

## Integration Test List

- INT001 [ ] Apply migration 000200 using make migrate against both a fresh database and a database at 000190; verify locale defaults and CHECK constraints, 19 tenant-scoped tables with ENABLE and FORCE RLS, 28 existing composite foreign keys, no improper simple foreign keys, and no SECURITY DEFINER functions.
- INT002 [ ] In handlers/locale/update_test.go, use a real authenticated session to POST /locale and make a fresh authenticated request; assert models.CurrentUser(r).Locale and returned PageProps reflect the persisted preference, covering the unresolved session hydration risk.
- INT003 [ ] In handlers/locale/update_test.go, cover JSON and form requests, valid normalized es/en values, invalid or empty input without mutation, non-POST handler rejection, authentication enforcement, and successful updates without active tenant membership.
- INT004 [ ] In handlers/locale/update_test.go, verify JSON/XHR returns 200 with locale while X-Inertia without ExpectsJSON returns a back redirect with 303 SeeOther and inertia.ClearHistory; assert no tenant event publication.
- INT005 [ ] Exercise Dashboard, Inboxes/Index, and both conversation routes with conflicting user, tenant, and application preferences, including the user-null plus tenant-default case that proves tenants.default_locale is actually read from the extended loadActiveTenants SELECT; verify three-level precedence overrides shared props without extra locale queries. Exercise Login and Welcome to verify two-level shared resolution.
- INT006 [ ] Exercise every system-note producer and assert all eight event codes are persisted with sanitized parameters while existing bodies, control_event, and ai_pause_reason metadata remain intact. Include historical notes without structured metadata and retain existing messaging sensitive-key regression coverage.
- INT007 [ ] In handlers/conversations/ai_turn_traces_test.go, use isolated KOIOSOFT and DEMO Tenant data to verify one grouped title lookup under RLS, deterministic fallback for deleted or inaccessible items and for a non-UUID item_uuid without a cast error, the global lookup cap, and unchanged persisted retrieved_chunks JSON.
- INT008 [ ] In handlers/conversations/index_test.go, verify open_count across active inboxes with open and non-open conversations, explicit zero counts, deleted inbox exclusion, tenant isolation, and one grouped count query.
- INT009 [ ] In handlers/conversations/assign_test.go, verify successful reassignment to an active same-tenant human, unread reset, conditional audit preservation, single agent_assigned note, and JSON/Inertia response parity with existing control endpoints.
- INT010 [ ] In handlers/conversations/assign_test.go, verify malformed, missing, inactive, AI, and other-tenant agent targets return sanitized 422 responses without mutation; missing and other-tenant conversations return sanitized 404 responses.
- INT011 [ ] In handlers/conversations/assign_test.go, use ws.RecordingBroadcaster and event recording to assert conversation.assigned, conversation.updated, and internal_note.created occur in order after commit and never on rollback.
- INT012 [ ] In handlers/conversations/control_test.go, exercise existing JEV or media-policy audit values through TakeControl and Assign and compare their preservation behavior with unchanged StoreMessage semantics; verify ReturnToAI still clears audit fields.
- INT013 [ ] In handlers/presence/availability_test.go, exercise online, away, and offline transitions against database and isolated Redis state; verify matching last_active_at, post-commit synchronization, change-only broadcaster publication, invalid-input nonmutation, and existing membership rejection behavior.
- INT014 [ ] In handlers/presence/presence_test.go, verify away remains away in both database and Redis for the primary cache-write branch and the !touched cache-miss branch with a throttled last_active_at update; also verify offline promotion and online continuity.
- INT015 [ ] Run all integration coverage offline using isolated database and Redis fixtures; never FlushDB on Redis DB 0. Verify route names, middleware boundaries, rollback behavior, and sanitized errors across the new endpoints.
- INT016 [ ] Validate the complete backend with go build ./..., go vet ./..., make test, env -i PATH="$PATH" HOME="$HOME" DATABASE_URL="$DB_TEST_URL" go test -count=1 ./..., and DATABASE_URL="$DB_TEST_URL" go test -race ./ws/... ./services/... ./jobs/... ./handlers/...; require exit zero with no failures or skips.
- INT017 [ ] Check the source diff and publication boundary: no ws/ changes, no direct ws.Publish calls outside ws/ in production Go code, no production resources/js/** changes, and no changes to conversation category or historical-note backfills.

## End Integration Test List

## UI Test List

- UIT001 [ ] In resources/js/pages/Conversations/Index.additive-props.test.tsx, use Vitest with jsdom to render the existing conversation page with locale, supported_locales, inbox open_count including zero, retrieved chunk item_title, and system_event/system_params. Assert clean rendering without console errors, including historical notes that retain body fallback. Use local test types or narrow casts without any.
- UIT002 [ ] In resources/js/pages/Inboxes/Index.additive-props.test.tsx, use Vitest with jsdom to render the existing inbox page with additive locale and inbox-count props; assert clean rendering without console errors using local test types or narrow casts without any.
- UIT003 [ ] Execute UI tests exclusively with npx vitest run in jsdom; do not use Playwright, Cypress, or Puppeteer. Require npm run types:check, npm run check with zero errors and warnings, npm run build, and npm run build:ssr to exit zero, confirming shared locale props remain SSR-safe without production frontend or type-file changes.

## End UI Test List

## Reviewer List

- TASK001:
    - ACK001 [ ] User records represent null, es, and en locale preferences without changing existing fields.
    - ACK002 [ ] Tenant records hydrate default_locale through the explicit database field mapping.
- TASK002:
    - ACK003 [ ] A persisted users.locale value is available through models.CurrentUser(r) on a fresh authenticated request.
    - ACK004 [ ] Existing authentication and session behavior remains unchanged.
    - ACK005 [ ] No guard or session change is made, because the verified select * path already hydrates the new locale field.
- TASK003:
    - ACK006 [ ] The migration applies to a database at 000190 and to a fresh database.
    - ACK007 [ ] Invalid locale values fail database constraints, existing tenants default to es, and users may retain null preferences.
    - ACK008 [ ] The existing tenant-scoped table count, RLS enforcement, and foreign-key inventory remain unchanged.
- TASK004:
    - ACK009 [ ] Normalization accepts supported locale codes after trimming and lowercasing and rejects empty or unsupported values.
    - ACK010 [ ] Resolution deterministically follows user, tenant, application, and safe-default precedence.
    - ACK011 [ ] SupportedLocales returns es followed by en.
- TASK005:
    - ACK012 [ ] Locale configuration is resolved through the established registrar and context mechanism.
    - ACK013 [ ] Unset, empty, and unsupported APP_LOCALE values resolve safely to es.
    - ACK014 [ ] The example environment contains APP_LOCALE=es.
- TASK006:
    - ACK015 [ ] Authenticated and unauthenticated Inertia responses expose a supported locale and the stable supported_locales list.
    - ACK016 [ ] Shared props require no tenant query and remain safe during SSR.
    - ACK017 [ ] Tenant-page locale values take precedence over the shared value.
- TASK007:
    - ACK018 [ ] Valid JSON and form submissions persist the authenticated user's preference.
    - ACK019 [ ] Invalid input leaves the database unchanged and exposes no sensitive error details.
    - ACK020 [ ] JSON/XHR and Inertia requests receive their specified response formats.
    - ACK021 [ ] The handler emits no tenant events.
- TASK008:
    - ACK022 [ ] Dashboard and Inboxes responses honor user preference before tenant default before application default, with a seeded tenants.default_locale=null-user case proving the middle tier is actually read.
    - ACK023 [ ] Neither handler adds database queries solely to resolve locale; both handlers' TenantProp, tenantRow and loadActiveTenants column list carry default_locale.
    - ACK024 [ ] Existing page props remain unchanged.
- TASK009:
    - ACK025 [ ] Conversation list and detail responses use the specified three-level precedence, with a seeded tenant-default case proving the middle tier is actually read.
    - ACK026 [ ] The page locale overrides the shared locale without extra database queries, and TenantProp, tenantRow and loadActiveTenants carry default_locale exactly as in TASK008.
- TASK010:
    - ACK027 [ ] Only the eight catalogue codes are accepted.
    - ACK028 [ ] Constructed parameters contain only sanitized string values for agent_name and reason.
    - ACK029 [ ] Merging system metadata preserves all pre-existing metadata keys.
- TASK011:
    - ACK030 [ ] TakeControl preserves an existing pause timestamp and nonempty root-cause reason when already paused.
    - ACK031 [ ] Missing audit values are initialized using date.Now(ctx) and human_takeover as specified.
    - ACK032 [ ] Existing note bodies and control_event values remain unchanged.
    - ACK033 [ ] ReturnToAI continues to clear pause fields.
- TASK012:
    - ACK034 [ ] New inactivity-abandonment notes contain the matching system_event and safe parameters.
    - ACK035 [ ] Existing note text, control metadata, and publication behavior remain unchanged.
    - ACK036 [ ] The implementation modifies only services/automation_inactivity.go, the single identified producer file.
- TASK013:
    - ACK037 [ ] New human-to-bot reopening notes contain the correct structured event.
    - ACK038 [ ] Existing note text and control-transition semantics remain unchanged.
    - ACK039 [ ] The implementation modifies only the two identified reopening producer files, jobs/process_incoming_message.go and handlers/conversations/actions.go.
- TASK014:
    - ACK040 [ ] New JEV handoff notes expose the correct language-independent event code.
    - ACK041 [ ] Reasons are sanitized and existing note content and metadata remain intact.
    - ACK042 [ ] The implementation modifies only the identified handoff producer files, services/ai_supervisor.go and services/ai_turn_persistence.go.
- TASK015:
    - ACK043 [ ] New media-policy handoff notes contain the correct system_event.
    - ACK044 [ ] Structured parameters contain no disk paths, secrets, or internal identifiers.
    - ACK045 [ ] Existing note content is preserved and only the identified handoff producer files, services/ai_preturn.go and services/ai_turn_persistence.go, are modified.
- TASK016:
    - ACK046 [ ] New AI fallback notes contain the matching structured event.
    - ACK047 [ ] Sensitive diagnostic content does not cross into the new parameters.
    - ACK048 [ ] Existing transition behavior remains unchanged and only the identified handoff producer files, services/ai_supervisor.go and services/ai_turn_persistence.go, are modified.
- TASK017:
    - ACK049 [ ] Valid system notes expose the new additive fields with only permitted sanitized parameters.
    - ACK050 [ ] Missing, malformed, or unknown event metadata does not break message projection.
    - ACK051 [ ] Historical body rendering and existing sensitive-key assertions remain valid.
    - ACK052 [ ] The existing ChannelMetadata contract is unchanged.
- TASK018:
    - ACK053 [ ] Every projected retrieved chunk has a deterministic item_title.
    - ACK054 [ ] Nonempty title lookups use at most one grouped tenant-isolated query and respect the global defensive cap.
    - ACK055 [ ] Deleted, unavailable, out-of-tenant, and non-UUID item_uuid values use the fallback without failing the trace load.
    - ACK056 [ ] Persisted trace JSON is not enriched with resolved item titles.
- TASK019:
    - ACK057 [ ] Each projected active inbox includes an exact open_count, including explicit zero.
    - ACK058 [ ] Counts exclude other tenants and non-open conversations.
    - ACK059 [ ] Count loading uses one grouped query via SelectRaw rather than per-inbox queries or an unbuildable Select with db.Raw.
- TASK020:
    - ACK060 [ ] Valid assignment updates the target human agent, pauses AI, clears unread_count, and preserves existing root-cause audit data.
    - ACK061 [ ] Invalid targets cannot change the conversation or create notes.
    - ACK062 [ ] Exactly one agent_assigned note is persisted.
    - ACK063 [ ] The three events are published in the required order only after commit.
    - ACK064 [ ] Responses match TakeControl and ReturnToAI through controlResponse.
- TASK021:
    - ACK065 [ ] Each canonical state is persisted and reflected in Redis after a successful committed update.
    - ACK066 [ ] Repeated submission of the same state does not emit an availability change event.
    - ACK067 [ ] Invalid input produces no database or cache mutation.
    - ACK068 [ ] No new tenant_users schema or ws/ implementation changes are introduced.
- TASK022:
    - ACK069 [ ] An away member remains away in the database and Redis after heartbeat.
    - ACK070 [ ] An away member with a Redis cache miss is recreated as away even when the database timestamp update is throttled.
    - ACK071 [ ] Offline heartbeat promotion and existing online heartbeat behavior remain intact.
- TASK023:
    - ACK072 [ ] All three named POST routes resolve to the intended handlers.
    - ACK073 [ ] Locale updates require authentication but do not require an active tenant transaction.
    - ACK074 [ ] Assignment and availability updates run within the existing tenant middleware boundary.
    - ACK075 [ ] The conversation route enforces the UUID constraint.

## End Reviewer List
