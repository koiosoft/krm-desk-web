package conversations

import (
	"context"
	"net/http"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/web"

	"app/conversation"
	"app/models"
	"app/services"
)

// MarkRead handles POST /conversations/{uuid}/read idempotently inside
// WithTenantTx, clearing unread_count > 0 to 0 with updated_at = date.Now(ctx)
// and publishing conversation.updated after commit only when state changed.
func MarkRead(r *web.Request) *web.Response {
	if r.Method != http.MethodPost {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	var targetConv models.Conversation
	if resp := withTenantConversation(r, func(
		txCtx context.Context,
		activeTenantID int64,
		activeTenant TenantProp,
		_ *models.User,
		conv models.Conversation,
	) error {
		targetConv = conv
		now := date.Now(txCtx).UTC()
		updated, err := db.SelectOne[struct {
			UpdatedAt time.Time `db:"updated_at"`
		}](txCtx, `
			UPDATE conversations
			SET unread_count = 0,
			    updated_at = ?
			WHERE tenant_id = ?
			  AND id = ?
			  AND unread_count > 0
			RETURNING updated_at
		`, now, activeTenantID, conv.ID)
		if err != nil {
			if db.IsNotFound(err) {
				return nil
			}
			return err
		}

		inb, contact, assignedAgent, ctxErr := loadControlContext(txCtx, activeTenantID, conv)
		if ctxErr != nil {
			return ctxErr
		}

		conv.UnreadCount = 0
		conv.UpdatedAt = updated.UpdatedAt
		updatedAt := resolvedUpdatedAt(&conv, now)
		targetConv = conv

		updatedEvent := conversation.ConversationUpdated{
			TenantUUID:               activeTenant.UUID,
			ConversationUUID:         conv.UUID,
			InboxUUID:                inb.UUID,
			ContactUUID:              contact.UUID,
			Status:                   conv.Status,
			InteractionType:          conv.InteractionType,
			MessagingWindowExpiresAt: conv.MessagingWindowExpiresAt,
			Subject:                  conv.Subject,
			UnreadCount:              0,
			UpdatedFields:            []string{"unread_count"},
			UpdatedAt:                updatedAt,
		}
		if assignedAgent != nil {
			updatedEvent.AgentUUID = assignedAgent.UUID
			updatedEvent.AgentKind = assignedAgent.Kind
		}

		return services.AfterCommit(txCtx, func(afterCtx context.Context) error {
			if dispatchErr := event.Dispatch(afterCtx, updatedEvent); dispatchErr != nil {
				return dispatchErr
			}
			return resolveBroadcaster().PublishConversationUpdated(afterCtx, updatedEvent)
		})
	}); resp != nil {
		return resp
	}

	if r.ExpectsJSON() {
		return web.JSON(map[string]any{
			"uuid":         targetConv.UUID,
			"unread_count": 0,
		})
	}

	return redirectConversationShow(r, &targetConv)
}
