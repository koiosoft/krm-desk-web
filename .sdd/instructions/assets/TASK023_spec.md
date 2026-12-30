## Specification: TASK023
Add POST /locale named locale.update in routes/web.go to the existing auth.Authenticate-only group used by logout and tenant/switch; do not attach TenantContextTx.
Add POST /conversations/{uuid}/assign named conversations.assign in routes/web.go to the existing auth.Authenticate plus middleware.TenantContextTx group and apply .Where("uuid", routing.UUID).
Add POST /presence/availability named presence.availability in routes/web.go to the existing auth.Authenticate plus middleware.TenantContextTx group.