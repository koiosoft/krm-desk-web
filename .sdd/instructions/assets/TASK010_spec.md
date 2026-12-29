## Specification: TASK010
Replace direct ws publisher calls in handlers/conversations/store.go with matching methods on the injectable conversation-handler broadcaster.
Preserve the existing conversation creation transaction, post-COMMIT publication, HTTP/Inertia contract, and broadcast failure handling in handlers/conversations/store.go.