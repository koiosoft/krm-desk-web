## Specification: TASK006
Extend models/inbox.go from its existing fields to include media_ingestion and nullable default_ai_agent_id, preserving the 'store', 'ignore', and 'reject' values.
Extend models/conversation.go from its existing fields to include ai_paused, nullable ai_paused_at, and nullable ai_pause_reason.
Keep the additions in models/inbox.go and models/conversation.go internal for this cycle; do not add Inertia props or expose id, agent_id, user_id, encrypted_api_key, access_token, app_secret, or webhook_secret.