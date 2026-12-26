## Specification: TASK013
Add services/ai_generation.go to convert the immutable Pre-Turn snapshot into a ChatRequest using primary_model_id, system_prompt, guardrails, bounded history, generation defaults, and supported ready media.
Resolve the primary provider through llm.Registry in services/ai_generation.go and use go.laravel.com/crypt with configured APP_KEY and APP_PREVIOUS_KEYS to access encrypted_api_key without exposing plaintext credentials.
Run primary-model HTTP calls outside database transactions in services/ai_generation.go, capture usage and latency for ai_turn_logs, and use date.Now(ctx) for timing.
Accept supervisor retry_feedback in services/ai_generation.go for a single regeneration attempt; keep raw provider failures out of returned public errors and logs.