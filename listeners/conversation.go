package listeners

import (
	"context"

	"app/conversation"
)

func HandleConversationCreated(context.Context, conversation.ConversationCreated) error {
	return nil
}

func HandleConversationAssigned(context.Context, conversation.ConversationAssigned) error {
	return nil
}

func HandleMessageReceived(context.Context, conversation.MessageReceived) error {
	return nil
}

func HandleMessageSent(context.Context, conversation.MessageSent) error {
	return nil
}

func HandleConversationUpdated(context.Context, conversation.ConversationUpdated) error {
	return nil
}

func HandleAttachmentUpdated(context.Context, conversation.AttachmentUpdated) error {
	return nil
}
