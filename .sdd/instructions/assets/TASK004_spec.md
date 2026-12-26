## Specification: TASK004
Add AIProfile in models/ai_profile.go with system prompt, guardrails, JEV rules and fallback, media policy and messages, handoff message, coalescing window, history limit, model references, and active state.
Represent the profile defaults of coalesce_window_ms = 4000 and history_limit = 20 in models/ai_profile.go consistently with the database schema.
Add AgentAIConfig in models/agent_ai_config.go with tenant identity, agent_id, ai_profile_id, and overrides JSONB, replacing the absence of agent-to-profile configuration.
Use model.Builder[T] and *db.Query rather than model.QueryBuilder in models/ai_profile.go and models/agent_ai_config.go, preserving tenant-scoped relationships.