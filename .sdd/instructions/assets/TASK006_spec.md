## Specification: TASK006
Change PersistAITurn in its existing defining Go file, whose path must be identified, to reset unread_count to 0 for outcome = 'sent' or 'ask_text' within the AI-turn persistence transaction.
Change PersistAITurn in that same file to preserve unread_count for 'handoff_human' and 'fallback_handoff', raising a zero value to at least 1 so a human operator is alerted.
Change PersistAITurn's applicable conversation event construction in that same file to publish the persisted post-COMMIT unread_count through ws.Broadcaster without emitting on rollback.