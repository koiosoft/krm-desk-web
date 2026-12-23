## Specification: TASK015
Add CheckAgentOfflineJob in jobs/check_agent_offline.go with tenant_id, tenant_uuid, user_id, and optional agent_uuid payload fields.
Purge expired entries from tenant:{tenant_id}:agent:{user_id}:sockets in jobs/check_agent_offline.go and update tenant_users.availability to offline through WithTenantTx only if no active sockets remain.
Broadcast the offline availability change in jobs/check_agent_offline.go after COMMIT, omitting agent_uuid or setting it to null when no agents row exists; support dispatch with the required 30s grace delay.