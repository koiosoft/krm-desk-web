## Specification: TASK014
In the identified JEV handoff producer files, change new internal system notes from legacy-only metadata to additive system_event="jev_handoff" plus sanitized system_params, preserving body and all existing control and pause-reason metadata.

Sanitize any reason parameter in those producer files using the shared whitelist, sensitive-text filtering, trimming, and 200-rune limit; do not expose internal identifiers or secrets.

Ownership (verified) — the note body is decided in one file but the note is CREATED in another, so this task spans two files:

1. `services/ai_supervisor.go` — decides the note body constants (`defaultJEVHandoffSystemNote`, `defaultJEVRetryLimitHandoffSystemNote`, `defaultJEVFallbackHandoffSystemNote`) and carries `SystemNoteBody` on the supervision result.
2. `services/ai_turn_persistence.go` — `resolveSystemNoteBody` picks the body and `createHandoffSystemNote` (around line 1083) persists the note with `ChannelMetadata: db.NewJSON(map[string]any{"ai_handoff": true, "reason": reason})`.

The additive `system_event`/`system_params` merge belongs in the single place that creates the note (`createHandoffSystemNote`), so JEV, media-policy, and AI-fallback handoffs cannot drift. Preserve the existing `ai_handoff` and `reason` keys. The `reason` already passes through `sanitizeTurnReason` before reaching the creator — do not double-sanitize, but do apply the shared 200-rune whitelist for `system_params.reason` and drop it entirely when sanitization yields empty.
