## Specification: TASK012
In the identified inactivity-abandonment producer file `services/automation_inactivity.go`, change new internal system notes from legacy-only metadata to additive system_event="inactivity_abandoned" plus sanitized system_params, preserving the existing body and metadata keys.

Apply the shared closed-catalogue and agent_name/reason sanitization in `services/automation_inactivity.go` without backfilling historical messages or changing its existing event-publication mechanism.

Ownership (verified): `services/automation_inactivity.go` is the single owning producer file. The note is created inline near `Body: InactivityAbandonedNoteBody` with `ChannelMetadata: db.NewJSON(map[string]any{"automation_event": "inactivity_abandoned", "previous_status": models.ConversationStatusOpen})`; those existing keys must remain and the new `system_event`/`system_params` are merged additively. `ConsecutiveUniqueID`/`model.Create` path, the batch `FOR UPDATE SKIP LOCKED` claim, and the post-COMMIT publishing must not change.
