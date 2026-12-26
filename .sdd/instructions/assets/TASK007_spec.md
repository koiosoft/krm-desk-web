## Specification: TASK007
Add LLMDriver in llm/driver.go with ChatCompletion(ctx context.Context, req ChatRequest) (ChatResponse, error), replacing the absence of an LLM abstraction.
Implement Registry in llm/driver.go to resolve drivers by ai_providers.driver, initially 'openai_compatible'; follow the inbox/channel_driver.go registry/factory pattern and allow injectable *http.Client instances.
Add a typed unknown-driver error in llm/driver.go matching the inbox.ErrUnknownChannel pattern.
Define ChatRequest and ChatResponse in llm/types.go to carry the history, system prompt, media inputs, model settings, generated content, and usage needed by the primary-generation and supervisor pipeline.