package conversations

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/broadcast"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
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
			return resolveBroadcaster().PublishConversationUpdated(afterCtx, updatedEvent)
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

const whatsAppWindowDuration = 24 * time.Hour

type simulatedAITurnPlan struct {
	input services.AITurnDispatchInput
	cfg   services.EligibleAITurnConfig
}

// SimulateInbound handles POST /conversations/{uuid}/simulate-inbound in local
// and testing environments only, persisting the simulated contact message in a
// tenant-scoped transaction and explicitly dispatching MessageReceived and (when
// eligible) delayed ProcessAITurnJob after commit.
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
		created    bool
		received   conversation.MessageReceived
		aiTurnPlan *simulatedAITurnPlan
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

		contact, err := model.Query[models.Contact]().
			WhereEq("tenant_id", activeTenantID).
			WhereEq("id", conv.ContactID).
			First(txCtx)
		if err != nil {
			return err
		}

		targetConv = conv
		extMessageID := normalizeOptionalText(form.ExternalMessageID)
		if extMessageID != nil {
			exists, dedupErr := lockAndCheckSimulatedInboundExists(txCtx, activeTenantID, inb.ID, *extMessageID)
			if dedupErr != nil {
				return dedupErr
			}
			if exists {
				return nil
			}
		}

		metadata := form.ChannelMetadata
		if metadata == nil {
			metadata = map[string]any{}
		}

		now := date.Now(txCtx)
		msgID, msgUUID, createdAt, inserted, err := insertSimulatedInboundMessage(
			txCtx,
			activeTenantID,
			conv.ID,
			body,
			extMessageID,
			metadata,
			now,
		)
		if err != nil {
			return err
		}
		if !inserted {
			return nil
		}

		interactionType, messagingWindowExpiresAt, err := updateSimulatedConversationOnInbound(txCtx, activeTenantID, conv, inb, now)
		if err != nil {
			return err
		}

		received = conversation.MessageReceived{
			TenantUUID:               activeTenant.UUID,
			ConversationUUID:         conv.UUID,
			InboxUUID:                inb.UUID,
			ContactUUID:              contact.UUID,
			MessageUUID:              msgUUID,
			Channel:                  inb.Channel,
			Direction:                models.MessageDirectionInbound,
			SenderType:               models.MessageSenderTypeContact,
			Body:                     body,
			ExternalMessageID:        extMessageID,
			InteractionType:          interactionType,
			MessagingWindowExpiresAt: messagingWindowExpiresAt,
			CreatedAt:                createdAt,
		}

		aiCfg, eligible, aiErr := services.ResolveEligibleAITurnConfig(txCtx, activeTenantID, conv.ID)
		if aiErr != nil {
			return aiErr
		}
		if eligible {
			aiTurnPlan = &simulatedAITurnPlan{
				input: services.AITurnDispatchInput{
					TenantID:         activeTenantID,
					TenantUUID:       activeTenant.UUID,
					ConversationID:   conv.ID,
					ConversationUUID: conv.UUID,
					TriggerMessageID: msgID,
				},
				cfg: aiCfg,
			}
		}

		created = true
		return nil
	}); resp != nil {
		return resp
	}

	if len(invalid) > 0 {
		return web.InvalidErrors(invalid)
	}

	if created {
		if dispatchErr := event.Dispatch(r, received); dispatchErr != nil {
			return web.Fail(dispatchErr)
		}
		if pubErr := resolveBroadcaster().PublishMessageReceived(r, received); pubErr != nil {
			return web.Fail(pubErr)
		}
		if aiTurnPlan != nil {
			if _, dispatchErr := services.DispatchAITurn(r, aiTurnPlan.input, aiTurnPlan.cfg, buildProcessAITurnJob); dispatchErr != nil {
				return web.Fail(dispatchErr)
			}
		}
	}

	if r.ExpectsJSON() {
		return web.JSON(map[string]any{
			"queued":            true,
			"conversation_uuid": targetConv.UUID,
		}).WithStatus(http.StatusAccepted)
	}

	return redirectConversationShow(r, &targetConv)
}

func buildProcessAITurnJob(payload services.AITurnJobPayload) any {
	return jobs.ProcessAITurnJob{
		TenantID:         payload.TenantID,
		TenantUUID:       payload.TenantUUID,
		ConversationID:   payload.ConversationID,
		ConversationUUID: payload.ConversationUUID,
		TriggerMessageID: payload.TriggerMessageID,
		EnqueuedAt:       payload.EnqueuedAt,
	}
}

func lockAndCheckSimulatedInboundExists(ctx context.Context, tenantID, inboxID int64, extMessageID string) (bool, error) {
	lockKey := fmt.Sprintf("%d:%d:%s", tenantID, inboxID, extMessageID)
	if _, err := db.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext(CAST(? AS TEXT)))", lockKey); err != nil {
		return false, fmt.Errorf("simulate inbound: acquire dedup lock: %w", err)
	}

	exists, err := db.SelectOne[bool](ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM messages m
			INNER JOIN conversations c
			        ON c.id = m.conversation_id
			       AND c.tenant_id = m.tenant_id
			WHERE m.tenant_id = ?
			  AND c.inbox_id = ?
			  AND m.external_message_id = ?
		)
	`, tenantID, inboxID, extMessageID)
	if err != nil {
		return false, fmt.Errorf("simulate inbound: check existing external message: %w", err)
	}

	return exists, nil
}

func insertSimulatedInboundMessage(
	ctx context.Context,
	tenantID int64,
	conversationID int64,
	body string,
	extMessageID *string,
	metadata map[string]any,
	now time.Time,
) (int64, string, time.Time, bool, error) {
	msgUUID := str.UUID7()

	if extMessageID != nil {
		var inserted struct {
			ID        int64     `db:"id"`
			UUID      string    `db:"uuid"`
			CreatedAt time.Time `db:"created_at"`
		}
		err := db.SelectOneInto(ctx, &inserted, `
			INSERT INTO messages (
				tenant_id, uuid, conversation_id, direction, sender_type, sender_agent_id,
				body, delivery_status, external_message_id, channel_metadata, attempts, created_at, updated_at
			)
			VALUES (?, ?, ?, ?, ?, NULL, ?, ?, ?, ?, 0, ?, ?)
			ON CONFLICT (tenant_id, conversation_id, external_message_id)
			WHERE external_message_id IS NOT NULL
			DO NOTHING
			RETURNING id, uuid, created_at
		`,
			tenantID,
			msgUUID,
			conversationID,
			models.MessageDirectionInbound,
			models.MessageSenderTypeContact,
			body,
			models.MessageDeliveryStatusSent,
			*extMessageID,
			db.NewJSON(metadata),
			now,
			now,
		)
		if err != nil {
			if db.IsNotFound(err) {
				return 0, "", time.Time{}, false, nil
			}
			return 0, "", time.Time{}, false, fmt.Errorf("simulate inbound: insert message: %w", err)
		}

		return inserted.ID, inserted.UUID, inserted.CreatedAt, true, nil
	}

	msg := models.Message{
		TenantID:        tenantID,
		UUID:            msgUUID,
		ConversationID:  conversationID,
		Direction:       models.MessageDirectionInbound,
		SenderType:      models.MessageSenderTypeContact,
		SenderAgentID:   nil,
		Body:            body,
		DeliveryStatus:  models.MessageDeliveryStatusSent,
		ChannelMetadata: db.NewJSON(metadata),
	}
	if err := model.Create(ctx, &msg); err != nil {
		return 0, "", time.Time{}, false, fmt.Errorf("simulate inbound: create message: %w", err)
	}

	return msg.ID, msg.UUID, msg.CreatedAt, true, nil
}

func updateSimulatedConversationOnInbound(
	ctx context.Context,
	tenantID int64,
	conv models.Conversation,
	inbox models.Inbox,
	now time.Time,
) (string, *time.Time, error) {
	if inbox.Channel != models.InboxChannelWhatsApp {
		updates := db.Values{"last_message_at": &now}
		if conv.Status == models.ConversationStatusAbandoned {
			updates["status"] = models.ConversationStatusOpen
		}
		if err := model.Update(ctx, &conv, updates); err != nil {
			return "", nil, fmt.Errorf("simulate inbound: update conversation: %w", err)
		}
		return conv.InteractionType, conv.MessagingWindowExpiresAt, nil
	}

	var state struct {
		InteractionType          string     `db:"interaction_type"`
		MessagingWindowExpiresAt *time.Time `db:"messaging_window_expires_at"`
	}
	windowExpiresAt := now.UTC().Add(whatsAppWindowDuration)
	if err := db.SelectOneInto(ctx, &state, `
		UPDATE conversations
		SET last_message_at = ?,
		    updated_at = ?,
		    status = CASE WHEN status = ? THEN ? ELSE status END,
		    interaction_type = ?,
		    messaging_window_expires_at = GREATEST(COALESCE(messaging_window_expires_at, ?), ?)
		WHERE tenant_id = ?
		  AND id = ?
		RETURNING interaction_type, messaging_window_expires_at
	`,
		now,
		now,
		models.ConversationStatusAbandoned,
		models.ConversationStatusOpen,
		models.ConversationInteractionTypeDirectMessage,
		windowExpiresAt,
		windowExpiresAt,
		tenantID,
		conv.ID,
	); err != nil {
		return "", nil, fmt.Errorf("simulate inbound: update conversation: %w", err)
	}

	return state.InteractionType, state.MessagingWindowExpiresAt, nil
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

	if err := resolveBroadcaster().PublishTyping(broadcast.ToOthers(r), typingEvent); err != nil {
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
