## Specification: TASK018
Add PUT /inboxes/{uuid} handling in handlers/inboxes/update.go for metadata and configuration changes, validating email fields for email channels and preserving encrypted_config when config is omitted.
Add POST /inboxes/{uuid}/toggle and DELETE /inboxes/{uuid} handling in handlers/inboxes/actions.go to toggle is_active and set deleted_at respectively; do not physically remove inbox history.
Add POST /inboxes/{uuid}/rotate-secret handling in handlers/inboxes/actions.go to replace the encrypted webhook_secret and return a 303 redirect with one-time revealed_webhook_secret flash.
Resolve inbox UUIDs only inside the current tenant in both files, returning 404 for missing or foreign UUIDs and 422 for invalid channels or email inputs.