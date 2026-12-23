## Specification: TASK024
Register channel.Private("tenant.{tenant_uuid}.inboxes", ...) and channel.Private("tenant.{tenant_uuid}.conversation.{conversation_uuid}", ...) in routes/channels.go without a private- prefix; Reverb supplies private- on the wire.
Validate active tenant_users membership and tenants.is_active = TRUE inside WithUserTx in ws/authorization.go; allow non-agent tenant members to subscribe for read access.
Additionally verify the requested conversation exists inside WithTenantTx in ws/authorization.go, rejecting foreign tenants, nonexistent conversations, and conversations from another tenant.
Keep tenants_select_membership and all other tenants RLS policies unchanged while implementing authorization in ws/authorization.go.