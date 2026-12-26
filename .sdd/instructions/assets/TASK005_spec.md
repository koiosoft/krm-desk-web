## Specification: TASK005
Add AITurnLog in models/ai_turn_log.go for turn relationships, outcome, verdict, retry_count, token/latency measurements, both credit tiers, reason, last_error, and created_at.
Implement append-only creation semantics in models/ai_turn_log.go without updated_at; use date.Now(ctx) for timestamps and model.Builder[T] or *db.Query for database access.
Restrict persisted outcomes in models/ai_turn_log.go to sent, handoff_human, ask_text, skipped_preturn, discarded_race, fallback_handoff, and error, and represent retry_count as only 0 or 1.
Keep raw provider errors, credentials, and forbidden internal identifiers out of public serialization and logs in models/ai_turn_log.go; retain sanitized last_error for internal telemetry.


## Updated Exact `ai_turn_logs` Columns
Must match `TASK002` migration: `primary_prompt_tokens`, `primary_completion_tokens`, `decision_prompt_tokens`, `decision_completion_tokens`, `total_tokens`, `primary_latency_ms`, `decision_latency_ms`, `total_latency_ms`, `primary_credit_tier`, `decision_credit_tier`, `retry_count`, `outcome`, `jev_verdict`, `reason`, `last_error`.
