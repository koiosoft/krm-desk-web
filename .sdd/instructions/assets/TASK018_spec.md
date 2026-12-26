## Specification: TASK018
Wire the Layer 1 inbox media ingestion policy into the existing ProcessIncomingMessageJob/WhatsApp webhook ingestion source files before attachment storage or download.
Extend the existing WhatsApp inbound transaction owner to enqueue eligible ProcessAITurnJob work only after the inbound message commit succeeds, using the configured coalescing delay and date.Now(ctx).
Replace any proposed db.AfterCommit-based critical AI dispatch in those WhatsApp source files with explicit post-commit dispatch that returns Redis errors.
Preserve existing inbound processing behavior in those WhatsApp source files and keep access_token, app_secret, webhook_secret, internal identifiers, and raw provider errors out of HTTP, Reverb, and logs.