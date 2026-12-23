## Specification: TASK020
Add POST /conversations handling in handlers/conversations/store.go to create a manual test conversation using services.ContactResolver and a current-tenant inbox.
Reject soft-deleted or inactive inboxes in handlers/conversations/store.go and resolve public inputs through UUIDs rather than exposing internal relation identifiers.
Dispatch or enqueue ConversationCreated and its Reverb broadcast from handlers/conversations/store.go only after COMMIT using the supported AfterCommit contract.