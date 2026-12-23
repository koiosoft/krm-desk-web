## Specification: TASK019
Add GET /conversations handling in handlers/conversations/index.go to render Conversations/Index with selected_conversation = null and filters category, status, and optional assigned_agent_uuid.
Add GET /conversations/{uuid} handling in handlers/conversations/index.go to render the same Conversations/Index page with selected_conversation and its messages loaded.
Include historical conversations whose inboxes are soft-deleted in handlers/conversations/index.go; do not apply the live inbox picker exclusion to history queries.
Serialize only safe UUID-based references and snake_case payloads in handlers/conversations/index.go, returning 404 for foreign or nonexistent conversation UUIDs and excluding internal id, agent_id, user_id, and inbox secrets.