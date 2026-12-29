## Specification: TASK009
Replace direct ws publisher calls in handlers/conversations/actions.go and handlers/conversations/messages.go with matching methods on the injectable conversation-handler broadcaster.
Preserve existing HTTP/Inertia responses, event channels, event names, snake_case payloads, and explicit broadcast error handling in handlers/conversations/actions.go and handlers/conversations/messages.go.
Keep transactional emissions strictly post-COMMIT in handlers/conversations/actions.go and handlers/conversations/messages.go; retain ephemeral typing behavior wherever used.