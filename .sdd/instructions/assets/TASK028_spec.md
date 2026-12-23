## Specification: TASK028
Add resources/js/types/conversation.ts with snake_case conversation and message payloads, open/abandoned/resolved status, inbound/outbound/internal_note direction, contact/agent/system sender_type, and pending/processing/sent/failed delivery_status.
Represent selected_conversation as nullable and related public references as UUIDs in resources/js/types/conversation.ts; include agent_kind where the UI needs its human or ai badge.
Re-export agent, inbox, and conversation types from resources/js/types/index.ts without removing existing exports.