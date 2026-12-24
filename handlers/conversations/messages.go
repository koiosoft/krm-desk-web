package conversations

import (
	"context"
	"net/http"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/routing"
	"go.laravel.com/str"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/conversation"
	"app/jobs"
	"app/middleware"
	"app/models"
	"app/services"
	"app/ws"
)

// StoreMessageInput carries the validated request payload for
// POST /conversations/{uuid}/messages.
type StoreMessageInput struct {
	Direction       string         `json:"direction"`
	Body            string         `json:"body"`
	ChannelMetadata map[string]any `json:"channel_metadata"`
}

// Rules validates the message direction and non-empty body.
func (f *StoreMessageInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Direction, rule.Required, rule.In(
			models.MessageDirectionOutbound,
			models.MessageDirectionInternalNote,
		)),
		rule.Field(&f.Body, rule.Required),
	)
}

// StoreMessage handles POST /conversations/{uuid}/messages to create either an
// outbound agent reply (queued via SendOutgoingMessageJob after COMMIT) or an
// internal note (broadcast after COMMIT only to the internal agent-facing
// conversation channel).
func StoreMessage(r *web.Request) *web.Response {
	if r.Method != http.MethodPost {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	user := models.CurrentUser(r)
	if user == nil || user.ID <= 0 || !r.HasSession() {
		return web.Redirect("/login")
	}

	activeTenantID, ok := r.Session().Value[int64](middleware.ActiveTenantSessionKey)
	if !ok || activeTenantID <= 0 {
		return web.Redirect("/login")
	}

	convUUID := r.PathValue("uuid")
	if !routing.UUID(convUUID) {
		return web.Abort(http.StatusNotFound)
	}

	var (
		conv         models.Conversation
		createdProp  MessageProp
		invalid      validation.Errors
		unauthorized bool
		notFound     bool
		forbidden    bool
	)

	err := (services.TenantContext{}).WithTenantTx(r, activeTenantID, user.ID, func(txCtx context.Context) error {
		_, activeTenant, found, loadErr := loadActiveTenants(txCtx, user.ID, activeTenantID)
		if loadErr != nil {
			return loadErr
		}
		if !found {
			unauthorized = true
			return nil
		}

		if _, membershipErr := loadMembership(txCtx, activeTenantID, user.ID); membershipErr != nil {
			if db.IsNotFound(membershipErr) {
				unauthorized = true
				return nil
			}
			return membershipErr
		}

		var convErr error
		conv, convErr = model.Query[models.Conversation]().
			WhereEq("tenant_id", activeTenantID).
			WhereEq("uuid", convUUID).
			First(txCtx)
		if convErr != nil {
			if db.IsNotFound(convErr) {
				notFound = true
				return nil
			}
			return convErr
		}

		agent, agentAllowed, agentErr := loadActiveHumanAgent(txCtx, activeTenantID, user.ID)
		if agentErr != nil {
			return agentErr
		}
		if !agentAllowed {
			forbidden = true
			return nil
		}

		form, validateErr := r.Validate[StoreMessageInput]()
		if validateErr != nil {
			return validateErr
		}

		body := strings.TrimSpace(form.Body)
		if body == "" {
			invalid.Add("body", "The body field is required.")
			return nil
		}

		inb, inboxErr := model.Query[models.Inbox]().
			WhereEq("tenant_id", activeTenantID).
			WhereEq("id", conv.InboxID).
			First(txCtx)
		if inboxErr != nil {
			return inboxErr
		}

		contact, contactErr := model.Query[models.Contact]().
			WhereEq("tenant_id", activeTenantID).
			WhereEq("id", conv.ContactID).
			First(txCtx)
		if contactErr != nil {
			return contactErr
		}

		deliveryStatus := models.MessageDeliveryStatusPending
		if form.Direction == models.MessageDirectionInternalNote {
			deliveryStatus = models.MessageDeliveryStatusSent
		}

		metadata := form.ChannelMetadata
		if metadata == nil {
			metadata = map[string]any{}
		}

		msg := models.Message{
			TenantID:        activeTenantID,
			UUID:            str.UUID7(),
			ConversationID:  conv.ID,
			Direction:       form.Direction,
			SenderType:      models.MessageSenderTypeAgent,
			SenderAgentID:   &agent.ID,
			Body:            body,
			DeliveryStatus:  deliveryStatus,
			ChannelMetadata: db.NewJSON(metadata),
		}
		if createErr := model.Create(txCtx, &msg); createErr != nil {
			return createErr
		}

		if form.Direction == models.MessageDirectionOutbound {
			if updateErr := model.Update(txCtx, &conv, db.Values{
				"last_message_at": &msg.CreatedAt,
			}); updateErr != nil {
				return updateErr
			}
		}

		createdProp = buildCreatedMessageProp(msg, agent)

		if form.Direction == models.MessageDirectionOutbound {
			job := jobs.SendOutgoingMessageJob{
				TenantID:   activeTenantID,
				TenantUUID: activeTenant.UUID,
				MessageID:  msg.ID,
			}
			return services.AfterCommit(txCtx, func(afterCtx context.Context) error {
				_, dispatchErr := queue.Dispatch(afterCtx, job)
				return dispatchErr
			})
		}

		note := ws.NewInternalNote(activeTenant.UUID, conv.UUID, inb.UUID, msg, &agent)
		sentEvent := conversation.MessageSent{
			TenantUUID:       activeTenant.UUID,
			ConversationUUID: conv.UUID,
			InboxUUID:        inb.UUID,
			ContactUUID:      contact.UUID,
			MessageUUID:      msg.UUID,
			Channel:          inb.Channel,
			Direction:        msg.Direction,
			SenderType:       msg.SenderType,
			AgentUUID:        agent.UUID,
			AgentKind:        agent.Kind,
			DeliveryStatus:   msg.DeliveryStatus,
			Body:             msg.Body,
			CreatedAt:        msg.CreatedAt,
		}
		return services.AfterCommit(txCtx, func(afterCtx context.Context) error {
			if dispatchErr := event.Dispatch(afterCtx, sentEvent); dispatchErr != nil {
				return dispatchErr
			}
			return ws.PublishInternalNote(afterCtx, note)
		})
	})
	if err != nil {
		return web.Fail(err)
	}
	if unauthorized {
		return invalidateAndRedirect(r, user.ID)
	}
	if notFound {
		return web.Abort(http.StatusNotFound)
	}
	if forbidden {
		return web.JSON(map[string]any{
			"message": "An active human agent profile is required to send messages.",
		}).WithStatus(http.StatusForbidden)
	}
	if len(invalid) > 0 {
		return web.InvalidErrors(invalid)
	}

	if r.Header.Get("X-Inertia") != "" && !r.ExpectsJSON() {
		return redirectConversationShow(r, &conv)
	}

	return web.Created(createdProp)
}

func loadActiveHumanAgent(ctx context.Context, tenantID, userID int64) (models.Agent, bool, error) {
	agent, err := model.Query[models.Agent]().
		WhereEq("tenant_id", tenantID).
		WhereEq("user_id", userID).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return models.Agent{}, false, nil
		}
		return models.Agent{}, false, err
	}

	if !agent.IsActive || agent.Kind != models.AgentKindHuman {
		return models.Agent{}, false, nil
	}

	return agent, true, nil
}

func buildCreatedMessageProp(msg models.Message, agent models.Agent) MessageProp {
	return MessageProp{
		UUID:       msg.UUID,
		Direction:  msg.Direction,
		SenderType: msg.SenderType,
		SenderAgent: &AgentProp{
			UUID:        agent.UUID,
			Kind:        agent.Kind,
			DisplayName: agent.DisplayName,
			IsActive:    agent.IsActive,
		},
		Body:              msg.Body,
		DeliveryStatus:    msg.DeliveryStatus,
		ExternalMessageID: msg.ExternalMessageID,
		ChannelMetadata:   normalizeMetadata(msg.ChannelMetadata.V),
		Attempts:          msg.Attempts,
		LastError:         msg.LastError,
		CreatedAt:         msg.CreatedAt,
		UpdatedAt:         msg.UpdatedAt,
	}
}
