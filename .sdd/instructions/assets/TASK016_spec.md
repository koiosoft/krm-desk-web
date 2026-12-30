## Specification: TASK016
In the identified AI fallback producer files, change new internal system notes from legacy-only metadata to additive system_event="ai_fallback_handoff" plus sanitized system_params, preserving body and all existing control and pause-reason metadata.

Use the shared reason sanitization in those producer files so structured fallback diagnostics contain no secrets, disk paths, internal identifiers, or other sensitive content.

Ownership (verified) — the note body is decided in one file but the note is CREATED in another, so this task spans two files:

1. `services/ai_supervisor.go` — `defaultJEVFallbackHandoffSystemNote` supplies the fallback body; `AITurnLogOutcomeFallbackHandoff` is the outcome constant that selects it.
2. `services/ai_turn_persistence.go` — `resolveSystemNoteBody` falls back to `defaultFallbackHandoffNote` when `outcome == AITurnLogOutcomeFallbackHandoff`, and `createHandoffSystemNote` (around line 1083) persists the note with `ChannelMetadata: db.NewJSON(map[string]any{"ai_handoff": true, "reason": reason})`.

The additive `system_event`/`system_params` merge belongs in the single place that creates the note (`createHandoffSystemNote`). The fallback path is distinguished by the `AITurnLogOutcomeFallbackHandoff` outcome, which must map to catalogue code `ai_fallback_handoff` — do not reuse `jev_handoff`. Preserve existing `ai_handoff` and `reason` keys. The fallback `reason` can carry sanitized provider diagnostics: apply the shared 200-rune whitelist and sensitive-text filtering so no secret, disk path, or internal identifier crosses into `system_params`.
