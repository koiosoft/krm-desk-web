## Specification: TASK027
Add resources/js/types/agent.ts with UUID-based public agent identity, kind human or ai, and the public agent fields required by the interface; use snake_case keys and omit internal id, agent_id, and user_id.
Add resources/js/types/inbox.ts for the safe inbox payload, five supported channels, has_secret, and read-only webhook_url; exclude encrypted_config and webhook_secret from ordinary inbox types.
Keep revealed_webhook_secret separate from the normal inbox type in resources/js/types/inbox.ts because it is a one-time session flash, not persisted Inertia inbox data.