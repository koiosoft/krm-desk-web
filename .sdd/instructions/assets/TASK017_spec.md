## Specification: TASK017
Add protected GET /attachments/{uuid} in routes/web.go with auth and TenantContextTx, and implement its lean handler in handlers/attachment/show.go.
Resolve attachments under RLS in handlers/attachment/show.go and return 404 for nonexistent UUIDs or attachments belonging to another tenant.
Stream private content through MediaStorage in handlers/attachment/show.go with X-Content-Type-Options: nosniff, Cache-Control: private, no-store, and safe Content-Disposition using a sanitized filename.