package jobs

var All = []any{
	CheckAgentOfflineJob{},
	DownloadWhatsAppMediaJob{},
	IndexKnowledgeItemJob{},
	ProcessAITurnJob{},
	ProcessIncomingMessageJob{},
	ProcessWhatsAppStatusJob{},
	SendOutgoingMessageJob{},
}
