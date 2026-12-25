package jobs

var All = []any{
	CheckAgentOfflineJob{},
	DownloadWhatsAppMediaJob{},
	ProcessIncomingMessageJob{},
	ProcessWhatsAppStatusJob{},
	SendOutgoingMessageJob{},
}
