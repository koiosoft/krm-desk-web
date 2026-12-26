## Specification: TASK011
Add services/ai_media_ingestion.go to apply inboxes.media_ingestion before WhatsApp attachment ingestion, replacing unconditional media handling with the configured 'store', 'ignore', or 'reject' behavior.
Keep the inbox ingestion decision separate from ai_profiles.media_policy in services/ai_media_ingestion.go; Layer 1 governs ingestion and Layer 2 governs the subsequent AI turn.
Use tenant-scoped model.Builder[T] or *db.Query access and date.Now(ctx) where timestamps are needed in services/ai_media_ingestion.go; do not expose provider or channel secrets.