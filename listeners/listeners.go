package listeners

import laravel "go.laravel.com"

var All = []laravel.Listener{
	laravel.Listen(HandleExample),
	laravel.Listen(HandleConversationCreated),
	laravel.Listen(HandleConversationAssigned),
	laravel.Listen(HandleMessageReceived),
	laravel.Listen(HandleMessageSent),
	laravel.Listen(HandleConversationUpdated),
	laravel.Listen(HandleAttachmentUpdated),
}
