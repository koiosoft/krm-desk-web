package conversations

import (
	"context"
	"net/http"
	"strings"

	"go.laravel.com/broadcast"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/routing"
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

// StatusInput carries the validated request payload for
// POST /conversations/{uuid}/status.
type StatusInput struct {
	Status string `json:"status"`
}

// Rules validates that the target conversation status is one of the allowed
// lifecycle states.
func (f *StatusInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Status, rule.Required, rule.In(
			models.ConversationStatusOpen,
			models.ConversationStatusResolved,
			models.ConversationStatusAbandoned,
		)),
	)
}

// SimulateInboundInput carries the validated request payload for
// POST /conversations/{uuid}/simulate-inbound.
type SimulateInboundInput struct {
	Body              string         `json:"body"`
	ExternalMessageID *string        `json:"external_message_id"`
	ChannelMetadata   map[string]any `json:"channel_metadata"`
}

// Rules validates the simulated inbound message body and optional external ID.
func (f *SimulateInboundInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Body, rule.Required),
		rule.Field(&f.ExternalMessageID, rule.Max(255)),
	)
}

// TypingInput carries the optional typing indicator state for
// POST /conversations/{uuid}/typing.
type TypingInput struct {
	IsTyping *bool `json:"is_typing"`
}

// UpdateStatus handles POST /conversations/{uuid}/status to transition a
// tenant-scoped conversation between open, resolved, and abandoned states and
// broadcasts ConversationUpdated after COMMIT.
func UpdateStatus(r *web.Request) *web.Response {
	if r.Method != http.MethodPost {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	var updatedConv models.Conversation
	if resp := withTenantConversation(r, func(
		txCtx context.Context,
		activeTenantID int64,
		activeTenant TenantProp,
		_ *models.User,
		conv models.Conversation,
	) error {
		form, err := r.Validate[StatusInput]()
		if err != nil {
			return err
		}

		if conv.Status == form.Status {
			updatedConv = conv
			return nil
		}

		previousStatus := conv.Status
		if err := model.Update(txCtx, &conv, db.Values{
			"status": form.Status,
		}); err != nil {
			return err
		}

		inb, err := model.Query[models.Inbox]().
			WhereEq("tenant_id", activeTenantID).
			WhereEq("id", conv.InboxID).
			First(txCtx)
		if err != nil {
			return err
		}

		contact, err := model.Query[models.Contact]().
			WhereEq("tenant_id", activeTenantID).
			WhereEq("id", conv.ContactID).
			First(txCtx)
		if err != nil {
			return err
		}

		var assignedAgent *models.Agent
		if conv.AssignedAgentID != nil {
			agent, agentErr := model.Query[models.Agent]().
				WhereEq("tenant_id", activeTenantID).
				WhereEq("id", *conv.AssignedAgentID).
				First(txCtx)
			if agentErr != nil && !db.IsNotFound(agentErr) {
				return agentErr
			}
			if agentErr == nil {
				assignedAgent = &agent
			}
		}

		updatedAt := conv.UpdatedAt
		if updatedAt.IsZero() {
			updatedAt = date.Now(txCtx).UTC()
			conv.UpdatedAt = updatedAt
		}
		updatedConv = conv

		updatedEvent := conversation.ConversationUpdated{
			TenantUUID:               activeTenant.UUID,
			ConversationUUID:         conv.UUID,
			InboxUUID:                inb.UUID,
			ContactUUID:              contact.UUID,
			Status:                   conv.Status,
			PreviousStatus:           previousStatus,
			InteractionType:          conv.InteractionType,
			MessagingWindowExpiresAt: conv.MessagingWindowExpiresAt,
			Subject:                  conv.Subject,
			UpdatedFields:            []string{"status"},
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
			return ws.PublishConversationUpdated(afterCtx, updatedEvent)
		})
	}); resp != nil {
		return resp
	}

	if r.ExpectsJSON() {
		return web.JSON(map[string]any{
			"uuid":       updatedConv.UUID,
			"status":     updatedConv.Status,
			"updated_at": updatedConv.UpdatedAt,
		})
	}

	return redirectConversationShow(r, &updatedConv)
}

// SimulateInbound handles POST /conversations/{uuid}/simulate-inbound in local
// and testing environments only, dispatching ProcessIncomingMessageJob after
// COMMIT with explicit tenant context and contact sender attributes.
func SimulateInbound(r *web.Request) *web.Response {
	if r.Method != http.MethodPost {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	env := config.From(r).App.Env
	if env != config.Local && env != config.Testing {
		return web.Abort(http.StatusNotFound)
	}

	var (
		targetConv models.Conversation
		invalid    validation.Errors
	)
	if resp := withTenantConversation(r, func(
		txCtx context.Context,
		activeTenantID int64,
		activeTenant TenantProp,
		_ *models.User,
		conv models.Conversation,
	) error {
		form, err := r.Validate[SimulateInboundInput]()
		if err != nil {
			return err
		}

		body := strings.TrimSpace(form.Body)
		if body == "" {
			invalid.Add("body", "The body field is required.")
			return nil
		}

		inb, err := model.Query[models.Inbox]().
			WhereEq("tenant_id", activeTenantID).
			WhereEq("id", conv.InboxID).
			First(txCtx)
		if err != nil {
			return err
		}
		if inb.DeletedAt != nil {
			invalid.Add("conversation", "Cannot simulate inbound messages on a deleted inbox.")
			return nil
		}

		metadata := form.ChannelMetadata
		if metadata == nil {
			metadata = map[string]any{}
		}

		targetConv = conv
		job := jobs.ProcessIncomingMessageJob{
			TenantID:          activeTenantID,
			TenantUUID:        activeTenant.UUID,
			InboxID:           inb.ID,
			InboxUUID:         inb.UUID,
			ConversationID:    conv.ID,
			ConversationUUID:  conv.UUID,
			ContactID:         conv.ContactID,
			ExternalMessageID: normalizeOptionalText(form.ExternalMessageID),
			Body:              body,
			ChannelMetadata:   metadata,
		}

		return services.AfterCommit(txCtx, func(afterCtx context.Context) error {
			_, dispatchErr := queue.Dispatch(afterCtx, job)
			return dispatchErr
		})
	}); resp != nil {
		return resp
	}

	if len(invalid) > 0 {
		return web.InvalidErrors(invalid)
	}

	if r.ExpectsJSON() {
		return web.JSON(map[string]any{
			"queued":            true,
			"conversation_uuid": targetConv.UUID,
		}).WithStatus(http.StatusAccepted)
	}

	return redirectConversationShow(r, &targetConv)
}

// Typing handles POST /conversations/{uuid}/typing as a JSON 204 endpoint,
// requiring an active human agents row before emitting an ephemeral typing
// indicator carrying agent_uuid and agent_kind.
func Typing(r *web.Request) *web.Response {
	if r.Method != http.MethodPost {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	var (
		typingEvent ws.Typing
		forbidden   bool
	)
	if resp := withTenantConversation(r, func(
		txCtx context.Context,
		activeTenantID int64,
		activeTenant TenantProp,
		user *models.User,
		conv models.Conversation,
	) error {
		agent, agentAllowed, agentErr := loadActiveHumanAgent(txCtx, activeTenantID, user.ID)
		if agentErr != nil {
			return agentErr
		}
		if !agentAllowed {
			forbidden = true
			return nil
		}

		form, bindErr := r.Bind[TypingInput]()
		if bindErr != nil {
			return bindErr
		}

		inb, err := model.Query[models.Inbox]().
			WhereEq("tenant_id", activeTenantID).
			WhereEq("id", conv.InboxID).
			First(txCtx)
		if err != nil {
			return err
		}

		isTyping := true
		if form.IsTyping != nil {
			isTyping = *form.IsTyping
		}

		typingEvent = ws.Typing{
			TenantUUID:       activeTenant.UUID,
			InboxUUID:        inb.UUID,
			ConversationUUID: conv.UUID,
			AgentUUID:        agent.UUID,
			AgentKind:        agent.Kind,
			IsTyping:         isTyping,
			SentAt:           date.Now(txCtx).UTC(),
		}

		return nil
	}); resp != nil {
		return resp
	}

	if forbidden {
		return web.JSON(map[string]any{
			"message": "An active human agent profile is required to broadcast typing status.",
		}).WithStatus(http.StatusForbidden)
	}

	if err := ws.PublishTyping(broadcast.ToOthers(r), typingEvent); err != nil {
		return web.Fail(err)
	}

	return web.NoContent()
}

func withTenantConversation(
	r *web.Request,
	fn func(
		txCtx context.Context,
		activeTenantID int64,
		activeTenant TenantProp,
		user *models.User,
		conv models.Conversation,
	) error,
) *web.Response {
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
		unauthorized bool
		notFound     bool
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

		conv, convErr := model.Query[models.Conversation]().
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

		return fn(txCtx, activeTenantID, activeTenant, user, conv)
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

	return nil
}
