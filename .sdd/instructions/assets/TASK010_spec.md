## Specification: TASK010
Replace the non-real WhatsApp driver selection in inbox/driver.go with a WhatsAppDriver implemented in inbox/whatsapp.go, returned by inbox.Driver("whatsapp"); support injectable http.Client, base URL, and media-host allowlist for offline tests.
Implement WhatsApp text sending in inbox/whatsapp.go and return the external wamid for persistence.
Implement one-attachment sending in inbox/whatsapp.go as POST /media followed by POST /messages; do not implement multiple outgoing attachments.
Implement two-step media retrieval in inbox/whatsapp.go with Meta/WhatsApp host and scheme validation for the initial request and every redirect through CheckRedirect, explicit HTTP timeouts, bounded reads using io.LimitReader, and MAX_ATTACHMENT_BYTES enforcement.
Prevent credential leakage in inbox/whatsapp.go errors and pass only sanitized failure details to jobs; never include access_token, app_secret, or webhook_secret in last_error.