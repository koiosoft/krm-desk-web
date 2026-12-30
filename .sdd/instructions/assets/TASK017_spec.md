## Specification: TASK017
Add SystemEvent *string with json:"system_event,omitempty" and SystemParams map[string]string with json:"system_params,omitempty" to MessageProp in handlers/conversations/index.go.
Add safe system-note projection in handlers/conversations/index.go that validates the closed event catalogue and emits only string agent_name/reason parameters after trimming, sensitive-text sanitization, and a 200-rune cap.
Leave MessageProp.ChannelMetadata and its existing contract unchanged in handlers/conversations/index.go; do not add a new raw channel_metadata exposure or replace its existing filtering.
Omit the new projected fields for historical notes without a valid system_event in handlers/conversations/index.go, preserving body as the existing rendering fallback.