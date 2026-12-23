## Specification: TASK010
Add ConversationCreated, ConversationAssigned, MessageReceived, MessageSent, and ConversationUpdated in conversation/events.go.
Add empty stub listeners for all five events in listeners/conversation.go; do not introduce real external integrations or additional workflow behavior.
Define public event data in conversation/events.go using UUID-based references and agent_kind human or ai; keep tenant_id, id, agent_id, and user_id internal.