package conversations

import (
	"context"
	"net/http"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/models"
	"app/services"
)

const (
	assignSystemNoteBody          = "Conversation assigned to a human agent."
	invalidAssignableAgentMessage = "The selected agent is invalid or unavailable."
)

// AssignInput carries the validated target human agent UUID for
// POST /conversations/{uuid}/assign.
type AssignInput struct {
	AgentUUID string `json:"agent_uuid"`
}

// Rules validates that agent_uuid is present and formatted as a canonical UUID.
func (f *AssignInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.AgentUUID, rule.Required, rule.UUID),
	)
}

// Assign handles POST /conversations/{uuid}/assign by validating agent_uuid,
// resolving an active human agent in the active tenant, assigning the
// conversation with AI paused and unread_count cleared, recording one internal
// system note inside WithTenantTx, and publishing events after commit.
func Assign(r *web.Request) *web.Response {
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
		form, err := r.Validate[AssignInput]()
		if err != nil {
			return err
		}

		targetAgent, allowed, agentErr := loadAssignableHumanAgent(txCtx, activeTenantID, form.AgentUUID)
		if agentErr != nil {
			return agentErr
		}
		if !allowed {
			unprocessableMsg = invalidAssignableAgentMessage
			return nil
		}

		inb, contact, previousAgent, ctxErr := loadControlContext(txCtx, activeTenantID, conv)
		if ctxErr != nil {
			return ctxErr
		}

		now := date.Now(txCtx).UTC()
		updates := db.Values{
			"assigned_agent_id": targetAgent.ID,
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
			assignSystemNoteBody,
			models.MergeSystemEventMetadata(
				nil,
				models.SystemEventAgentAssigned,
				map[string]any{
					models.SystemParamAgentName: targetAgent.DisplayName,
				},
			),
			now,
		)
		if noteErr != nil {
			return noteErr
		}

		updatedConv = conv
		assignedAgentUUID = targetAgent.UUID
		plan := buildControlTransitionPlan(
			activeTenant.UUID,
			conv,
			inb,
			contact,
			previousAgent,
			targetAgent,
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

	if unprocessableMsg != "" {
		if r.Header.Get("X-Inertia") != "" && !r.ExpectsJSON() {
			var invalid validation.Errors
			invalid.Add("agent_uuid", unprocessableMsg)
			return web.InvalidErrors(invalid)
		}

		return web.JSON(map[string]any{
			"message": unprocessableMsg,
			"errors": map[string][]string{
				"agent_uuid": {unprocessableMsg},
			},
		}).WithStatus(http.StatusUnprocessableEntity)
	}

	return controlResponse(r, updatedConv, assignedAgentUUID)
}

func loadAssignableHumanAgent(ctx context.Context, tenantID int64, rawAgentUUID string) (models.Agent, bool, error) {
	agentUUID := strings.TrimSpace(rawAgentUUID)
	if !routing.UUID(agentUUID) {
		return models.Agent{}, false, nil
	}

	agent, err := model.Query[models.Agent]().
		WhereEq("tenant_id", tenantID).
		WhereEq("uuid", strings.ToLower(agentUUID)).
		WhereEq("kind", models.AgentKindHuman).
		WhereEq("is_active", true).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return models.Agent{}, false, nil
		}
		return models.Agent{}, false, err
	}

	return agent, true, nil
}
