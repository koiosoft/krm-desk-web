package conversations

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/conversation"
	"app/models"
	"app/services"
	"app/ws"
)

const (
	humanTakeoverPauseReason  = "human_takeover"
	takeControlSystemNoteBody = "Human agent took control of the conversation."
	returnToAISystemNoteBody  = "Conversation returned to AI automation."
)

type controlTransitionPlan struct {
	assignedEvent conversation.ConversationAssigned
	updatedEvent  conversation.ConversationUpdated
	noteEvent     conversation.MessageSent
	wsNote        ws.InternalNote
}

// TakeControl handles POST /conversations/{uuid}/take-control by assigning the
// current user's active human agent, pausing AI automation, clearing unread_count,
// inserting a system internal note inside WithTenantTx, and publishing events
// after commit.
func TakeControl(r *web.Request) *web.Response {
	if r.Method != http.MethodPost {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	var (
		updatedConv       models.Conversation
		assignedAgentUUID string
		forbidden         bool
	)
	if resp := withTenantConversation(r, func(
		txCtx context.Context,
		activeTenantID int64,
		activeTenant TenantProp,
		user *models.User,
		conv models.Conversation,
	) error {
		humanAgent, allowed, agentErr := loadActiveHumanAgent(txCtx, activeTenantID, user.ID)
		if agentErr != nil {
			return agentErr
		}
		if !allowed {
			forbidden = true
			return nil
		}

		inb, contact, previousAgent, ctxErr := loadControlContext(txCtx, activeTenantID, conv)
		if ctxErr != nil {
			return ctxErr
		}

		now := date.Now(txCtx).UTC()
		updates := db.Values{
			"assigned_agent_id": humanAgent.ID,
			"ai_paused":         true,
			"unread_count":      0,
			"updated_at":        now,
		}
		if !conv.AIPaused || conv.AIPausedAt == nil {
			updates["ai_paused_at"] = &now
		}
		if conv.AIPauseReason == nil || strings.TrimSpace(*conv.AIPauseReason) == "" {
			pauseReason := humanTakeoverPauseReason
			updates["ai_pause_reason"] = &pauseReason
		}
		if err := model.Update(txCtx, &conv, updates); err != nil {
			return err
		}

		updatedAt := resolvedUpdatedAt(&conv, now)
		systemNote, noteErr := createControlSystemNote(
			txCtx,
			activeTenantID,
			conv.ID,
			takeControlSystemNoteBody,
			models.MergeSystemEventMetadata(
				map[string]any{
					"control_event":   "human_takeover",
					"ai_pause_reason": humanTakeoverPauseReason,
				},
				models.SystemEventHumanTakeover,
				map[string]any{
					models.SystemParamAgentName: humanAgent.DisplayName,
				},
			),
			now,
		)
		if noteErr != nil {
			return noteErr
		}

		updatedConv = conv
		assignedAgentUUID = humanAgent.UUID
		plan := buildControlTransitionPlan(
			activeTenant.UUID,
			conv,
			inb,
			contact,
			previousAgent,
			humanAgent,
			systemNote,
			[]string{"ai_paused", "ai_paused_at", "ai_pause_reason", "assigned_agent_id", "unread_count"},
			updatedAt,
		)

		return services.AfterCommit(txCtx, func(afterCtx context.Context) error {
			return publishControlTransition(afterCtx, plan)
		})
	}); resp != nil {
		return resp
	}

	if forbidden {
		return web.JSON(map[string]any{
			"message": "An active human agent profile is required to take control of a conversation.",
		}).WithStatus(http.StatusForbidden)
	}

	return controlResponse(r, updatedConv, assignedAgentUUID)
}

// ReturnToAI handles POST /conversations/{uuid}/return-to-ai for open
// conversations whose inbox has an active AI default agent, clearing all AI
// pause fields, inserting a system internal note inside WithTenantTx, and
// publishing events after commit.
func ReturnToAI(r *web.Request) *web.Response {
	if r.Method != http.MethodPost {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	var (
		updatedConv       models.Conversation
		assignedAgentUUID string
		unprocessableMsg  string
	)
	if resp := withTenantConversation(r, func(
		txCtx context.Context,
		activeTenantID int64,
		activeTenant TenantProp,
		_ *models.User,
		conv models.Conversation,
	) error {
		if conv.Status != models.ConversationStatusOpen {
			unprocessableMsg = "Only open conversations can be returned to AI."
			return nil
		}

		inb, err := model.Query[models.Inbox]().
			WhereEq("tenant_id", activeTenantID).
			WhereEq("id", conv.InboxID).
			First(txCtx)
		if err != nil {
			return err
		}
		if inb.DefaultAIAgentID == nil {
			unprocessableMsg = "The conversation inbox does not have an active AI agent configured."
			return nil
		}

		aiAgent, agentErr := inb.DefaultAIAgentQuery().
			WhereEq("kind", models.AgentKindAI).
			WhereEq("is_active", true).
			First(txCtx)
		if agentErr != nil {
			if db.IsNotFound(agentErr) {
				unprocessableMsg = "The conversation inbox does not have an active AI agent configured."
				return nil
			}
			return agentErr
		}

		contact, err := model.Query[models.Contact]().
			WhereEq("tenant_id", activeTenantID).
			WhereEq("id", conv.ContactID).
			First(txCtx)
		if err != nil {
			return err
		}

		previousAgent, err := loadOptionalAgent(txCtx, activeTenantID, conv.AssignedAgentID)
		if err != nil {
			return err
		}

		now := date.Now(txCtx).UTC()
		if err := model.Update(txCtx, &conv, db.Values{
			"assigned_agent_id": aiAgent.ID,
			"ai_paused":         false,
			"ai_paused_at":      nil,
			"ai_pause_reason":   nil,
			"updated_at":        now,
		}); err != nil {
			return err
		}

		updatedAt := resolvedUpdatedAt(&conv, now)
		systemNote, noteErr := createControlSystemNote(
			txCtx,
			activeTenantID,
			conv.ID,
			returnToAISystemNoteBody,
			models.MergeSystemEventMetadata(
				map[string]any{
					"control_event": "return_to_ai",
				},
				models.SystemEventReturnToAI,
				map[string]any{
					models.SystemParamAgentName: aiAgent.DisplayName,
				},
			),
			now,
		)
		if noteErr != nil {
			return noteErr
		}

		updatedConv = conv
		assignedAgentUUID = aiAgent.UUID
		plan := buildControlTransitionPlan(
			activeTenant.UUID,
			conv,
			inb,
			contact,
			previousAgent,
			aiAgent,
			systemNote,
			[]string{"ai_paused", "ai_paused_at", "ai_pause_reason", "assigned_agent_id"},
			updatedAt,
		)

		return services.AfterCommit(txCtx, func(afterCtx context.Context) error {
			return publishControlTransition(afterCtx, plan)
		})
	}); resp != nil {
		return resp
	}

	if unprocessableMsg != "" {
		if r.Header.Get("X-Inertia") != "" && !r.ExpectsJSON() {
			var invalid validation.Errors
			invalid.Add("conversation", unprocessableMsg)
			return web.InvalidErrors(invalid)
		}

		return web.JSON(map[string]any{
			"message": unprocessableMsg,
			"errors": map[string][]string{
				"conversation": {unprocessableMsg},
			},
		}).WithStatus(http.StatusUnprocessableEntity)
	}

	return controlResponse(r, updatedConv, assignedAgentUUID)
}

func loadControlContext(
	ctx context.Context,
	tenantID int64,
	conv models.Conversation,
) (models.Inbox, models.Contact, *models.Agent, error) {
	inb, err := model.Query[models.Inbox]().
		WhereEq("tenant_id", tenantID).
		WhereEq("id", conv.InboxID).
		First(ctx)
	if err != nil {
		return models.Inbox{}, models.Contact{}, nil, err
	}

	contact, err := model.Query[models.Contact]().
		WhereEq("tenant_id", tenantID).
		WhereEq("id", conv.ContactID).
		First(ctx)
	if err != nil {
		return models.Inbox{}, models.Contact{}, nil, err
	}

	previousAgent, err := loadOptionalAgent(ctx, tenantID, conv.AssignedAgentID)
	if err != nil {
		return models.Inbox{}, models.Contact{}, nil, err
	}

	return inb, contact, previousAgent, nil
}

func loadOptionalAgent(ctx context.Context, tenantID int64, agentID *int64) (*models.Agent, error) {
	if agentID == nil {
		return nil, nil
	}

	agent, err := model.Query[models.Agent]().
		WhereEq("tenant_id", tenantID).
		WhereEq("id", *agentID).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}

	return &agent, nil
}

func createControlSystemNote(
	ctx context.Context,
	tenantID int64,
	conversationID int64,
	body string,
	metadata map[string]any,
	now time.Time,
) (models.Message, error) {
	msg := models.Message{
		TenantID:        tenantID,
		UUID:            str.UUID7(),
		ConversationID:  conversationID,
		Direction:       models.MessageDirectionInternalNote,
		SenderType:      models.MessageSenderTypeSystem,
		SenderAgentID:   nil,
		Body:            body,
		DeliveryStatus:  models.MessageDeliveryStatusSent,
		ChannelMetadata: db.NewJSON(metadata),
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := model.Create(ctx, &msg); err != nil {
		return models.Message{}, fmt.Errorf("conversation control: create system note: %w", err)
	}

	return msg, nil
}

func buildControlTransitionPlan(
	tenantUUID string,
	conv models.Conversation,
	inb models.Inbox,
	contact models.Contact,
	previousAgent *models.Agent,
	nextAgent models.Agent,
	systemNote models.Message,
	updatedFields []string,
	updatedAt time.Time,
) controlTransitionPlan {
	assignedEvent := conversation.ConversationAssigned{
		TenantUUID:       tenantUUID,
		InboxUUID:        inb.UUID,
		ConversationUUID: conv.UUID,
		AgentUUID:        nextAgent.UUID,
		AgentKind:        nextAgent.Kind,
		AssignedAt:       updatedAt,
	}
	if previousAgent != nil {
		assignedEvent.PreviousAgentUUID = previousAgent.UUID
		assignedEvent.PreviousAgentKind = previousAgent.Kind
	}

	updatedEvent := conversation.ConversationUpdated{
		TenantUUID:               tenantUUID,
		ConversationUUID:         conv.UUID,
		InboxUUID:                inb.UUID,
		ContactUUID:              contact.UUID,
		Status:                   conv.Status,
		InteractionType:          conv.InteractionType,
		MessagingWindowExpiresAt: conv.MessagingWindowExpiresAt,
		Subject:                  conv.Subject,
		AgentUUID:                nextAgent.UUID,
		AgentKind:                nextAgent.Kind,
		UnreadCount:              conv.UnreadCount,
		UpdatedFields:            updatedFields,
		UpdatedAt:                updatedAt,
	}

	noteEvent := conversation.MessageSent{
		TenantUUID:               tenantUUID,
		ConversationUUID:         conv.UUID,
		InboxUUID:                inb.UUID,
		ContactUUID:              contact.UUID,
		MessageUUID:              systemNote.UUID,
		Channel:                  inb.Channel,
		Direction:                systemNote.Direction,
		SenderType:               systemNote.SenderType,
		DeliveryStatus:           systemNote.DeliveryStatus,
		Body:                     systemNote.Body,
		InteractionType:          conv.InteractionType,
		MessagingWindowExpiresAt: conv.MessagingWindowExpiresAt,
		CreatedAt:                systemNote.CreatedAt,
	}

	return controlTransitionPlan{
		assignedEvent: assignedEvent,
		updatedEvent:  updatedEvent,
		noteEvent:     noteEvent,
		wsNote:        ws.NewInternalNote(tenantUUID, conv.UUID, inb.UUID, systemNote, nil),
	}
}

func publishControlTransition(ctx context.Context, plan controlTransitionPlan) error {
	broadcaster := resolveBroadcaster()

	if err := event.Dispatch(ctx, plan.assignedEvent); err != nil {
		return err
	}
	if err := broadcaster.PublishConversationAssigned(ctx, plan.assignedEvent); err != nil {
		return err
	}

	if err := event.Dispatch(ctx, plan.updatedEvent); err != nil {
		return err
	}
	if err := broadcaster.PublishConversationUpdated(ctx, plan.updatedEvent); err != nil {
		return err
	}

	if err := event.Dispatch(ctx, plan.noteEvent); err != nil {
		return err
	}
	if err := broadcaster.PublishInternalNote(ctx, plan.wsNote); err != nil {
		return err
	}

	return nil
}

func resolvedUpdatedAt(conv *models.Conversation, fallback time.Time) time.Time {
	if conv.UpdatedAt.IsZero() {
		conv.UpdatedAt = fallback
	}

	return conv.UpdatedAt
}

func controlResponse(r *web.Request, conv models.Conversation, assignedAgentUUID string) *web.Response {
	if r.ExpectsJSON() {
		return web.JSON(map[string]any{
			"uuid":                conv.UUID,
			"ai_paused":           conv.AIPaused,
			"ai_pause_reason":     conv.AIPauseReason,
			"assigned_agent_uuid": assignedAgentUUID,
			"unread_count":        conv.UnreadCount,
			"updated_at":          conv.UpdatedAt,
		})
	}

	return redirectConversationShow(r, &conv)
}
