## Specification: TASK013
In the identified reopening producer files, change new internal system notes from legacy-only metadata to additive system_event="reopen_human_to_bot" plus sanitized system_params, preserving the existing body, control_event, ai_pause_reason, and other metadata.

Use the shared closed-catalogue and parameter sanitizer in those producer files without changing historical notes or the existing transition behavior.

Ownership (verified) — this producer has TWO owning files, not one:

1. `jobs/process_incoming_message.go` — `createReopenBounceSystemNote` creates the note with `Body: "Conversation reopened by inbound message and returned to AI automation."` and `ChannelMetadata: db.NewJSON(map[string]any{"automation_event": "reopen_bounce", "previous_status": previousStatus})`.
2. `handlers/conversations/actions.go` — `createSimulatedReopenBounceSystemNote` creates the same note shape for the local/testing simulate-inbound path, with the same `automation_event`/`previous_status` keys.

Both call sites must receive the identical additive `system_event`/`system_params` merge so the two reopening paths cannot drift. Preserve the existing `automation_event` and `previous_status` keys in both. Do not touch the `ConversationUpdated`/`ws.Note` transition plumbing in either file.
