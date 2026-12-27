package jobs

var All = []any{
	CheckAgentOfflineJob{},
	DownloadWhatsAppMediaJob{},
	ProcessAITurnJob{},
	ProcessIncomingMessageJob{},
	ProcessWhatsAppStatusJob{},
	SendOutgoingMessageJob{},
}
