## Specification: TASK015
In the identified media-policy handoff producer files, change new internal system notes from legacy-only metadata to additive system_event="media_policy_handoff" plus sanitized system_params while preserving body and existing metadata.

Apply the shared agent_name/reason whitelist and 200-rune limit in those producer files, removing sensitive reason content such as disk paths rather than projecting it into system_params.

Ownership (verified) — the reason is decided in one file but the note is CREATED in another, so this task spans two files:

1. `services/ai_preturn.go` — `PreTurnReasonMediaHandoffHuman = "media_policy_handoff_human"` is the pause reason, and `handoffHumanMediaResult` sets `SystemNoteBody`.
2. `services/ai_turn_persistence.go` — `createHandoffSystemNote` (around line 1083) persists the note with `ChannelMetadata: db.NewJSON(map[string]any{"ai_handoff": true, "reason": reason})`.

The additive `system_event`/`system_params` merge belongs in the single place that creates the note (`createHandoffSystemNote`). The media-policy path is distinguished from JEV handoff by the reason value; the catalogue code chosen must be `media_policy_handoff` for this producer and `ai_fallback_handoff` / `jev_handoff` for the others — do not collapse them into one code. Preserve existing `ai_handoff` and `reason` keys, and ensure no disk path, secret, or internal identifier reaches `system_params`.
