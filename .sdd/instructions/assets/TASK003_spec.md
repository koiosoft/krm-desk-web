## Specification: TASK003
Add AIProvider in models/ai_provider.go for the ai_providers fields and relationships, replacing the absence of an AI provider model; keep encrypted_api_key out of HTTP, Inertia, Reverb, and logging serialization.
Add AIModel in models/ai_model.go for ai_models, including supports_vision default false, credit tiers '1x' and '5x', generation defaults, timeout_ms, active state, and its tenant-scoped provider relationship.
Use model.Builder[T] and *db.Query through db.Table(...) in models/ai_provider.go and models/ai_model.go; do not introduce model.QueryBuilder.