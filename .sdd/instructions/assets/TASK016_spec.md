## Specification: TASK016
Add ProcessAITurnJob in jobs/process_ai_turn_job.go with TenantID, TenantUUID, ConversationID, ConversationUUID, TriggerMessageID, and EnqueuedAt time.Time; follow the existing struct plus Handle(ctx context.Context) error job pattern.
Orchestrate Tx1/coalescing/Pre-Turn, primary generation, optional JEV supervision with at most one retry, and Tx2 race-safe persistence in jobs/process_ai_turn_job.go.
Return nil for absorbed coalescing jobs in jobs/process_ai_turn_job.go and avoid model calls for deterministic Pre-Turn short-circuits.
Dispatch SendOutgoingMessageJob and perform the established Reverb broadcasts explicitly after persistence commits in jobs/process_ai_turn_job.go; propagate critical dispatch errors instead of using db.AfterCommit.
Keep database transactions closed during every primary and decision-model HTTP call in jobs/process_ai_turn_job.go, and use date.Now(ctx) for timestamps and latency calculations.
Keep automation scheduling, abandoned-conversation closure, Human-to-Bot bounce, and stuck-processing recovery out of jobs/process_ai_turn_job.go.