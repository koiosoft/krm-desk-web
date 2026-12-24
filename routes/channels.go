package routes

import (
	"go.laravel.com/routing"

	"app/ws"
)

func Channels(channel *routing.Channels) {
	channel.Private("tenant.{tenant_uuid}.inboxes", ws.AuthorizeTenantInboxes)
	channel.Private("tenant.{tenant_uuid}.conversation.{conversation_uuid}", ws.AuthorizeConversation)
}
