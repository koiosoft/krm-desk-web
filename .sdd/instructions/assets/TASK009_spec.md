## Specification: TASK009
Add the 'openai_compatible' implementation in llm/openai_compatible.go using LLMDriver and an injectable *http.Client, supporting configured OpenRouter, OpenAI, DeepSeek, Groq, and vLLM/Ollama-compatible endpoints subject to the production URL policy.
Apply model_slug, default_temperature, default_max_tokens, timeout_ms, and vision request content in llm/openai_compatible.go using the supplied model/request configuration.
Filter or reject Authorization, Content-Type, Host, and Content-Length from provider extra_headers in llm/openai_compatible.go so configured headers cannot override reserved request headers.
Cap provider response reads with io.LimitReader at 2 MiB in llm/openai_compatible.go and reject oversized or invalid responses.
Classify errors in llm/openai_compatible.go into sanitized fixed strings for timeout, authentication 401/403, rate limit 429, upstream 5xx, and invalid JSON; do not propagate raw provider bodies into logs, HTTP responses, or telemetry.
Wire the anti-SSRF validation into llm/openai_compatible.go before outbound requests and preserve caller cancellation and model timeout_ms.