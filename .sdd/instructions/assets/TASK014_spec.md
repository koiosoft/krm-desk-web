## Specification: TASK014
Remove the redundant if fallback != nil branch from sanitizedQueueError in jobs/process_ai_turn_job.go while retaining the existing sanitized error and fallback behavior.