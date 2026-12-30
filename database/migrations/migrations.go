package migrations

import "go.laravel.com/db"

var All = []db.Migration{
	{Name: "0001_01_01_000000_create_users_table", Run: createUsersTable},
	{Name: "0001_01_01_000001_create_sessions_table", Run: createSessionsTable},
	{Name: "0001_01_01_000002_create_cache_table", Run: createCacheTable},
	{Name: "0001_01_01_000003_create_jobs_table", Run: createJobsTable},
	{Name: "2024_01_01_000010_create_tenants_table", Run: createTenantsTable},
	{Name: "2024_01_01_000020_create_tenant_users_table", Run: createTenantUsersTable},
	{Name: "2024_01_01_000030_create_contacts_table", Run: createContactsTable},
	{Name: "2024_01_01_000040_create_visitors_table", Run: createVisitorsTable},
	{Name: "2024_01_01_000050_create_contact_notes_table", Run: createContactNotesTable},
	{Name: "2024_01_01_000060_enable_tenant_rls_policies", Run: enableTenantRLSPolicies},
	{Name: "2024_01_01_000070_create_agents_table", Run: createAgentsTable},
	{Name: "2024_01_01_000080_create_inboxes_table", Run: createInboxesTable},
	{Name: "2024_01_01_000090_create_conversations_table", Run: createConversationsTable},
	{Name: "2024_01_01_000100_create_messages_table", Run: createMessagesTable},
	{Name: "2024_01_01_000110_extend_conversations_for_external_messaging", Run: extendConversationsForExternalMessaging},
	{Name: "2024_01_01_000120_create_attachments_table", Run: createAttachmentsTable},
	{Name: "2024_01_01_000130_create_webhook_routing_indexes", Run: createWebhookRoutingIndexes},
	{Name: "2024_01_01_000140_extend_agents_inboxes_conversations_for_ai", Run: extendAgentsInboxesConversationsForAI},
	{Name: "2024_01_01_000150_create_ai_tables", Run: createAITables},
	{Name: "2024_01_01_000160_enforce_composite_tenant_foreign_keys", Run: enforceCompositeTenantForeignKeys},
	{Name: "2024_01_01_000170_create_knowledge_base_and_rag_tables", Run: createKnowledgeBaseAndRAGTables},
	{Name: "2024_01_01_000180_add_ai_models_timeout_ms_check", Run: addAIModelsTimeoutMSCheck},
	{Name: "2024_01_01_000190_add_conversation_unread_count_and_automation_indexes", Run: addConversationUnreadCountAndAutomationIndexes},
	{Name: "2024_01_01_000200_add_locale_preferences", Run: addLocalePreferences},
}
