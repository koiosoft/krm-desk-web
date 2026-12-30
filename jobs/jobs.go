package jobs

var All = []any{
	CheckAgentOfflineJob{},
	CloseAbandonedConversationsJob{},
	DownloadWhatsAppMediaJob{},
	IndexKnowledgeItemJob{},
	ProcessAITurnJob{},
	ProcessIncomingMessageJob{},
	ProcessWhatsAppStatusJob{},
	ReconcileMissedAITurnsJob{},
	RecoverStuckOutboundMessagesJob{},
	SendOutgoingMessageJob{},
}
