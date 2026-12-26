## Specification: TASK014
Add services/ai_supervisor.go to audit generated responses with decision_model_id when jev_enabled is true and bypass supervisor HTTP calls when it is false.
Parse the strict JSON contract in services/ai_supervisor.go with verdict restricted to APPROVE, CLARIFY, RETRY, or HANDOFF_HUMAN; require a short sanitized reason, fused_message for CLARIFY, and retry_feedback for RETRY.
Translate APPROVE to sending the generated response, CLARIFY to sending fused_message, RETRY to regeneration using retry_feedback, and HANDOFF_HUMAN to the handoff persistence action in services/ai_supervisor.go.
Enforce at most one regeneration in services/ai_supervisor.go and keep retry_count within 0 or 1.
Apply jev_fallback_action values 'handoff_human' or 'approve' on decision-model failures, timeouts, and invalid supervisor output in services/ai_supervisor.go; sanitize reasons and errors before persistence.
Execute supervisor HTTP calls outside database transactions in services/ai_supervisor.go and capture decision-model token usage, latency, and credit tier.