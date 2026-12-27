package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/models"
)

const (
	minAITurnCoalesceWindowMS = 0
	maxAITurnCoalesceWindowMS = 30000
)

// AITurnDispatchInput carries the identifiers required to enqueue a delayed AI
// turn after an inbound trigger message has committed.
type AITurnDispatchInput struct {
	TenantID         int64
	TenantUUID       string
	ConversationID   int64
	ConversationUUID string
	TriggerMessageID int64
}

// AITurnJobPayload carries the fields needed to construct a delayed AI turn
// job without introducing a package import cycle between services and jobs.
type AITurnJobPayload struct {
	TenantID         int64
	TenantUUID       string
	ConversationID   int64
	ConversationUUID string
	TriggerMessageID int64
	EnqueuedAt       time.Time
}

// AITurnJobBuilder builds the concrete queue job value from a validated turn payload.
type AITurnJobBuilder func(AITurnJobPayload) any

// EligibleAITurnConfig holds the resolved, tenant-scoped AI runtime
// configuration and normalized overrides for an eligible conversation.
type EligibleAITurnConfig struct {
	Agent                     models.Agent
	AgentAIConfig             models.AgentAIConfig
	Profile                   models.AIProfile
	PrimaryModel              models.AIModel
	PrimaryProvider           models.AIProvider
	DecisionModel             *models.AIModel
	DecisionProvider          *models.AIProvider
	EffectiveCoalesceWindowMS int
	EffectiveMediaPolicy      string
}

// ResolveEligibleAITurnConfig resolves the active, tenant-scoped AI agent,
// profile, models, providers, and merged overrides for conversationID inside an
// active tenant-scoped transaction without mutating any state.
//
// Ineligible conversations return (EligibleAITurnConfig{}, false, nil); only
// guard violations or unexpected database failures return a non-nil error.
func ResolveEligibleAITurnConfig(ctx context.Context, tenantID, conversationID int64) (EligibleAITurnConfig, bool, error) {
	if ctx == nil {
		return EligibleAITurnConfig{}, false, errors.New("ai turn dispatcher: context is required")
	}
	if tenantID <= 0 {
		return EligibleAITurnConfig{}, false, errors.New("ai turn dispatcher: tenantID must be positive")
	}
	if conversationID <= 0 {
		return EligibleAITurnConfig{}, false, errors.New("ai turn dispatcher: conversationID must be positive")
	}
	if !db.InTransaction(ctx) {
		return EligibleAITurnConfig{}, false, errors.New("ai turn dispatcher: active transaction is required")
	}

	currentTenantID, err := db.SelectOne[string](ctx, "SELECT COALESCE(current_setting('app.current_tenant_id', true), '')")
	if err != nil {
		return EligibleAITurnConfig{}, false, fmt.Errorf("ai turn dispatcher: read app.current_tenant_id: %w", err)
	}
	if currentTenantID == "" {
		return EligibleAITurnConfig{}, false, errors.New("ai turn dispatcher: app.current_tenant_id is not set")
	}
	if currentTenantID != strconv.FormatInt(tenantID, 10) {
		return EligibleAITurnConfig{}, false, fmt.Errorf("ai turn dispatcher: app.current_tenant_id %q does not match tenantID %d", currentTenantID, tenantID)
	}

	conv, err := model.Query[models.Conversation]().
		WhereEq("tenant_id", tenantID).
		WhereEq("id", conversationID).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return EligibleAITurnConfig{}, false, nil
		}
		return EligibleAITurnConfig{}, false, fmt.Errorf("ai turn dispatcher: load conversation: %w", err)
	}
	if conv.Status != models.ConversationStatusOpen || conv.AIPaused {
		return EligibleAITurnConfig{}, false, nil
	}

	inbox, err := model.Query[models.Inbox]().
		WhereEq("tenant_id", tenantID).
		WhereEq("id", conv.InboxID).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return EligibleAITurnConfig{}, false, nil
		}
		return EligibleAITurnConfig{}, false, fmt.Errorf("ai turn dispatcher: load inbox: %w", err)
	}
	if inbox.DeletedAt != nil || !inbox.IsActive {
		return EligibleAITurnConfig{}, false, nil
	}

	var agentID int64
	if conv.AssignedAgentID != nil {
		agentID = *conv.AssignedAgentID
	} else if inbox.DefaultAIAgentID != nil {
		agentID = *inbox.DefaultAIAgentID
	} else {
		return EligibleAITurnConfig{}, false, nil
	}

	agent, err := model.Query[models.Agent]().
		WhereEq("tenant_id", tenantID).
		WhereEq("id", agentID).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return EligibleAITurnConfig{}, false, nil
		}
		return EligibleAITurnConfig{}, false, fmt.Errorf("ai turn dispatcher: load agent: %w", err)
	}
	if agent.Kind != models.AgentKindAI || !agent.IsActive {
		return EligibleAITurnConfig{}, false, nil
	}

	agentCfg, err := model.Query[models.AgentAIConfig]().
		WhereEq("tenant_id", tenantID).
		WhereEq("agent_id", agent.ID).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return EligibleAITurnConfig{}, false, nil
		}
		return EligibleAITurnConfig{}, false, fmt.Errorf("ai turn dispatcher: load agent ai config: %w", err)
	}

	profile, err := model.Query[models.AIProfile]().
		WhereEq("tenant_id", tenantID).
		WhereEq("id", agentCfg.AIProfileID).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return EligibleAITurnConfig{}, false, nil
		}
		return EligibleAITurnConfig{}, false, fmt.Errorf("ai turn dispatcher: load ai profile: %w", err)
	}
	if !profile.IsActive {
		return EligibleAITurnConfig{}, false, nil
	}

	primaryModel, primaryProvider, ok, err := loadActiveAIModelAndProvider(ctx, tenantID, profile.PrimaryModelID)
	if err != nil || !ok {
		return EligibleAITurnConfig{}, false, err
	}

	var (
		decisionModel    *models.AIModel
		decisionProvider *models.AIProvider
	)
	if profile.JEVEnabled {
		if profile.DecisionModelID == nil {
			return EligibleAITurnConfig{}, false, nil
		}
		dm, dp, ok, err := loadActiveAIModelAndProvider(ctx, tenantID, *profile.DecisionModelID)
		if err != nil || !ok {
			return EligibleAITurnConfig{}, false, err
		}
		decisionModel = &dm
		decisionProvider = &dp
	}

	return EligibleAITurnConfig{
		Agent:                     agent,
		AgentAIConfig:             agentCfg,
		Profile:                   profile,
		PrimaryModel:              primaryModel,
		PrimaryProvider:           primaryProvider,
		DecisionModel:             decisionModel,
		DecisionProvider:          decisionProvider,
		EffectiveCoalesceWindowMS: resolveEffectiveCoalesceWindowMS(profile.CoalesceWindowMS, agentCfg.Overrides.V),
		EffectiveMediaPolicy:      resolveEffectiveMediaPolicy(profile.MediaPolicy, agentCfg.Overrides.V),
	}, true, nil
}

// DispatchAITurn validates the dispatch input and builder, stamps EnqueuedAt
// from date.Now(ctx), and schedules the AI turn job with the effective coalesce
// delay using queue.Delay.
//
// Callers must invoke DispatchAITurn explicitly after the triggering database
// transaction commits and must never call it inside db.AfterCommit so dispatch
// errors are surfaced directly to the caller. Note that Laravel's sync queue
// connection ignores delays and runs dispatched jobs immediately.
func DispatchAITurn(ctx context.Context, input AITurnDispatchInput, cfg EligibleAITurnConfig, buildJob AITurnJobBuilder) (queue.JobID, error) {
	if ctx == nil {
		return "", errors.New("ai turn dispatcher: context is required")
	}
	if input.TenantID <= 0 {
		return "", errors.New("ai turn dispatcher: tenant_id must be positive")
	}

	tenantUUID := strings.TrimSpace(input.TenantUUID)
	if tenantUUID == "" {
		return "", errors.New("ai turn dispatcher: tenant_uuid is required")
	}
	if input.ConversationID <= 0 {
		return "", errors.New("ai turn dispatcher: conversation_id must be positive")
	}

	conversationUUID := strings.TrimSpace(input.ConversationUUID)
	if conversationUUID == "" {
		return "", errors.New("ai turn dispatcher: conversation_uuid is required")
	}
	if input.TriggerMessageID <= 0 {
		return "", errors.New("ai turn dispatcher: trigger_message_id must be positive")
	}
	if buildJob == nil {
		return "", errors.New("ai turn dispatcher: buildJob is required")
	}

	payload := AITurnJobPayload{
		TenantID:         input.TenantID,
		TenantUUID:       tenantUUID,
		ConversationID:   input.ConversationID,
		ConversationUUID: conversationUUID,
		TriggerMessageID: input.TriggerMessageID,
		EnqueuedAt:       date.Now(ctx),
	}

	job := buildJob(payload)
	if isNilJob(job) {
		return "", errors.New("ai turn dispatcher: buildJob returned nil job")
	}

	delay := time.Duration(normalizeCoalesceWindowMS(cfg.EffectiveCoalesceWindowMS)) * time.Millisecond

	return queue.Delay(delay).Dispatch(ctx, job)
}

func loadActiveAIModelAndProvider(ctx context.Context, tenantID, modelID int64) (models.AIModel, models.AIProvider, bool, error) {
	aiModel, err := model.Query[models.AIModel]().
		WhereEq("tenant_id", tenantID).
		WhereEq("id", modelID).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return models.AIModel{}, models.AIProvider{}, false, nil
		}
		return models.AIModel{}, models.AIProvider{}, false, fmt.Errorf("ai turn dispatcher: load ai model: %w", err)
	}
	if !aiModel.IsActive {
		return models.AIModel{}, models.AIProvider{}, false, nil
	}

	provider, err := model.Query[models.AIProvider]().
		WhereEq("tenant_id", tenantID).
		WhereEq("id", aiModel.AIProviderID).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return models.AIModel{}, models.AIProvider{}, false, nil
		}
		return models.AIModel{}, models.AIProvider{}, false, fmt.Errorf("ai turn dispatcher: load ai provider: %w", err)
	}
	if !provider.IsActive {
		return models.AIModel{}, models.AIProvider{}, false, nil
	}

	return aiModel, provider, true, nil
}

func normalizeCoalesceWindowMS(ms int) int {
	if ms < minAITurnCoalesceWindowMS || ms > maxAITurnCoalesceWindowMS {
		return models.AIProfileDefaultCoalesceWindowMS
	}

	return ms
}

func resolveEffectiveCoalesceWindowMS(profileCoalesceMS int, overrides map[string]any) int {
	baseline := normalizeCoalesceWindowMS(profileCoalesceMS)
	if len(overrides) == 0 {
		return baseline
	}

	raw, ok := overrides["coalesce_window_ms"]
	if !ok || raw == nil {
		return baseline
	}

	if parsed, ok := parseValidCoalesceOverride(raw); ok {
		return parsed
	}

	return baseline
}

func parseValidCoalesceOverride(raw any) (int, bool) {
	switch v := raw.(type) {
	case int:
		if v >= minAITurnCoalesceWindowMS && v <= maxAITurnCoalesceWindowMS {
			return v, true
		}
	case int32:
		if v >= minAITurnCoalesceWindowMS && v <= maxAITurnCoalesceWindowMS {
			return int(v), true
		}
	case int64:
		if v >= minAITurnCoalesceWindowMS && v <= maxAITurnCoalesceWindowMS {
			return int(v), true
		}
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v {
			return 0, false
		}
		if v >= minAITurnCoalesceWindowMS && v <= maxAITurnCoalesceWindowMS {
			return int(v), true
		}
	case json.Number:
		n, err := strconv.ParseInt(v.String(), 10, 64)
		if err == nil && n >= minAITurnCoalesceWindowMS && n <= maxAITurnCoalesceWindowMS {
			return int(n), true
		}
	}

	return 0, false
}

func resolveEffectiveMediaPolicy(profilePolicy string, overrides map[string]any) string {
	if len(overrides) > 0 {
		if raw, ok := overrides["media_policy"]; ok {
			if s, ok := raw.(string); ok && models.IsValidAIProfileMediaPolicy(s) {
				return s
			}
		}
	}

	return profilePolicy
}

func isNilJob(job any) bool {
	if job == nil {
		return true
	}
	v := reflect.ValueOf(job)
	return v.Kind() == reflect.Pointer && v.IsNil()
}
