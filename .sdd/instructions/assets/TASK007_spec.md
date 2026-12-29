## Specification: TASK007
Replace direct ws publisher calls in jobs/check_agent_offline.go with corresponding methods on the injectable job broadcaster, completing broadcaster coverage across all six emitter jobs.
Preserve the current event types, payloads, post-COMMIT placement where applicable, and explicit error handling in jobs/check_agent_offline.go.