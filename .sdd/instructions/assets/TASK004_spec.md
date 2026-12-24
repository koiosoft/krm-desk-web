## Specification: TASK004
Add Attachment in models/attachment.go with the specified attachment fields and tenant, conversation, and message relationships; keep the model independent of HTTP and Inertia.
Extend Conversation in models/conversation.go with interaction_type and nullable messaging_window_expires_at instead of leaving these database fields unmapped.
Expose safe snake_case attachment and conversation data from models/attachment.go and models/conversation.go without disclosing id, agent_id, user_id, private storage paths, or unsanitized last_error.