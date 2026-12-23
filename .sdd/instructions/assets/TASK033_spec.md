## Specification: TASK033
Add resources/js/components/conversations/MessageComposer.tsx with outbound and internal_note modes calling POST /conversations/{uuid}/messages through JSON fetch with CSRF.
Handle 403 Forbidden explicitly in resources/js/components/conversations/MessageComposer.tsx with an inline authorization message rather than triggering Inertia's raw error overlay.
Send typing notifications from resources/js/components/conversations/MessageComposer.tsx through POST /conversations/{uuid}/typing using JSON fetch with CSRF, never Inertia.
Use shadcn/ui primitives and semantic styling in resources/js/components/conversations/MessageComposer.tsx and keep failed submissions visible without discarding the user's draft.