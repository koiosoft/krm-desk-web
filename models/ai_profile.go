package models

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"
)

const (
	AIProfileJEVFallbackActionHandoffHuman = "handoff_human"
	AIProfileJEVFallbackActionApprove      = "approve"

	AIProfileMediaPolicyHandoffHuman  = "handoff_human"
	AIProfileMediaPolicyAskText       = "ask_text"
	AIProfileMediaPolicyAnalyzeWithAI = "analyze_with_ai"

	AIProfileDefaultCoalesceWindowMS = 4000
	AIProfileDefaultHistoryLimit     = 20
)

type AIProfile struct {
	model.Model

	ID                  int64                   `json:"-" db:"id"`
	TenantID            int64                   `json:"-" db:"tenant_id"`
	UUID                string                  `json:"uuid" db:"uuid"`
	Name                string                  `json:"name" db:"name"`
	SystemPrompt        string                  `json:"system_prompt" db:"system_prompt,default"`
	Guardrails          db.JSON[map[string]any] `json:"guardrails" db:"guardrails,default"`
	JEVEnabled          bool                    `json:"jev_enabled" db:"jev_enabled,default"`
	JEVRules            *string                 `json:"jev_rules" db:"jev_rules"`
	JEVFallbackAction   string                  `json:"jev_fallback_action" db:"jev_fallback_action,default"`
	MediaPolicy         string                  `json:"media_policy" db:"media_policy,default"`
	MediaHandoffMessage *string                 `json:"media_handoff_message" db:"media_handoff_message"`
	MediaAskTextMessage *string                 `json:"media_ask_text_message" db:"media_ask_text_message"`
	HandoffMessage      *string                 `json:"handoff_message" db:"handoff_message"`
	CoalesceWindowMS    int                     `json:"coalesce_window_ms" db:"coalesce_window_ms,default"`
	HistoryLimit        int                     `json:"history_limit" db:"history_limit,default"`
	PrimaryModelID      int64                   `json:"-" db:"primary_model_id"`
	DecisionModelID     *int64                  `json:"-" db:"decision_model_id"`
	IsActive            bool                    `json:"is_active" db:"is_active,default"`
	CreatedAt           time.Time               `json:"created_at" db:"created_at"`
	UpdatedAt           time.Time               `json:"updated_at" db:"updated_at"`

	Tenant         *Tenant         `json:"tenant,omitzero" model:"belongs_to"`
	PrimaryModel   *AIModel        `json:"primary_model,omitzero" model:"belongs_to,foreign_key=primary_model_id"`
	DecisionModel  *AIModel        `json:"decision_model,omitzero" model:"belongs_to,foreign_key=decision_model_id"`
	AgentAIConfigs []AgentAIConfig `json:"agent_ai_configs,omitzero" model:"has_many,foreign_key=ai_profile_id"`
}

func (AIProfile) TableName() string {
	return "ai_profiles"
}

func (AIProfile) RouteKeyName() string {
	return "uuid"
}

func (p *AIProfile) Creating(_ context.Context) error {
	if strings.TrimSpace(p.UUID) == "" {
		p.UUID = str.UUID7()
	}

	return nil
}

// IsValidAIProfileJEVFallbackAction reports whether action is a supported JEV fallback action.
func IsValidAIProfileJEVFallbackAction(action string) bool {
	return action == AIProfileJEVFallbackActionHandoffHuman || action == AIProfileJEVFallbackActionApprove
}

// IsValidAIProfileMediaPolicy reports whether policy is a supported AI media policy.
func IsValidAIProfileMediaPolicy(policy string) bool {
	return policy == AIProfileMediaPolicyHandoffHuman ||
		policy == AIProfileMediaPolicyAskText ||
		policy == AIProfileMediaPolicyAnalyzeWithAI
}

// PrimaryModelQuery returns a tenant-scoped model query for this profile's primary AIModel.
func (p AIProfile) PrimaryModelQuery() *model.Builder[AIModel] {
	return model.Query[AIModel]().
		WhereEq("tenant_id", p.TenantID).
		WhereEq("id", p.PrimaryModelID)
}

// DecisionModelQuery returns a tenant-scoped model query for this profile's optional decision AIModel.
func (p AIProfile) DecisionModelQuery() *model.Builder[AIModel] {
	q := model.Query[AIModel]().WhereEq("tenant_id", p.TenantID)
	if p.DecisionModelID == nil {
		return q.WhereNull("id")
	}

	return q.WhereEq("id", *p.DecisionModelID)
}

// AgentAIConfigsQuery returns a tenant-scoped model query for agent AI configs using this profile.
func (p AIProfile) AgentAIConfigsQuery() *model.Builder[AgentAIConfig] {
	return model.Related[AgentAIConfig](&p, "agent_ai_configs").WhereEq("tenant_id", p.TenantID)
}

// AIProfilesForTenant scopes a model query to AI profiles owned by tenantID.
func AIProfilesForTenant(tenantID int64) func(*model.Builder[AIProfile]) *model.Builder[AIProfile] {
	return func(q *model.Builder[AIProfile]) *model.Builder[AIProfile] {
		return q.WhereEq("tenant_id", tenantID)
	}
}

// ActiveAIProfiles scopes a model query to active AI profiles.
func ActiveAIProfiles(q *model.Builder[AIProfile]) *model.Builder[AIProfile] {
	return q.WhereEq("is_active", true)
}

// AIProfilesWithTenantModels scopes an AIProfile query to tenantID and eager-loads
// primary_model and decision_model constrained to the same tenant.
func AIProfilesWithTenantModels(tenantID int64) func(*model.Builder[AIProfile]) *model.Builder[AIProfile] {
	return func(q *model.Builder[AIProfile]) *model.Builder[AIProfile] {
		return q.WhereEq("tenant_id", tenantID).
			WithWhere("primary_model", func(mq *model.Builder[AIModel]) *model.Builder[AIModel] {
				return mq.WhereEq("tenant_id", tenantID)
			}).
			WithWhere("decision_model", func(mq *model.Builder[AIModel]) *model.Builder[AIModel] {
				return mq.WhereEq("tenant_id", tenantID)
			})
	}
}

// AIProfilesTable returns a tenant-scoped *db.Query over ai_profiles.
func AIProfilesTable(tenantID int64) *db.Query {
	return db.Table(AIProfile{}.TableName()).WhereEq("tenant_id", tenantID)
}

// AIProfilesWithModelsTable returns a tenant-scoped *db.Query joining ai_profiles
// with primary and optional decision ai_models on matching tenant_id.
func AIProfilesWithModelsTable(tenantID int64) *db.Query {
	return db.Table("ai_profiles AS p").
		JoinOn("ai_models AS pm", func(q *db.Query) *db.Query {
			return q.WhereColumn("pm.id", "=", "p.primary_model_id").
				WhereColumn("pm.tenant_id", "=", "p.tenant_id")
		}).
		LeftJoinOn("ai_models AS dm", func(q *db.Query) *db.Query {
			return q.WhereColumn("dm.id", "=", "p.decision_model_id").
				WhereColumn("dm.tenant_id", "=", "p.tenant_id")
		}).
		WhereEq("p.tenant_id", tenantID)
}

// MarshalJSON serializes only public snake_case AIProfile fields without internal IDs.
func (p AIProfile) MarshalJSON() ([]byte, error) {
	guardrails := p.Guardrails.V
	if guardrails == nil {
		guardrails = map[string]any{}
	}

	var agentConfigsPayload *[]AgentAIConfig
	if p.RelationLoaded("agent_ai_configs") {
		loaded := p.AgentAIConfigs
		if loaded == nil {
			loaded = []AgentAIConfig{}
		}
		agentConfigsPayload = &loaded
	} else if len(p.AgentAIConfigs) > 0 {
		loaded := p.AgentAIConfigs
		agentConfigsPayload = &loaded
	}

	payload := safeAIProfileResponse{
		UUID:                p.UUID,
		Name:                p.Name,
		SystemPrompt:        p.SystemPrompt,
		Guardrails:          guardrails,
		JEVEnabled:          p.JEVEnabled,
		JEVRules:            p.JEVRules,
		JEVFallbackAction:   p.JEVFallbackAction,
		MediaPolicy:         p.MediaPolicy,
		MediaHandoffMessage: p.MediaHandoffMessage,
		MediaAskTextMessage: p.MediaAskTextMessage,
		HandoffMessage:      p.HandoffMessage,
		CoalesceWindowMS:    p.CoalesceWindowMS,
		HistoryLimit:        p.HistoryLimit,
		IsActive:            p.IsActive,
		CreatedAt:           p.CreatedAt,
		UpdatedAt:           p.UpdatedAt,
		Tenant:              safeRelation(p.Tenant, p.RelationLoaded("tenant"), mapSafeTenant),
		PrimaryModel:        safeRelation(p.PrimaryModel, p.RelationLoaded("primary_model"), identityAIModel),
		DecisionModel:       safeRelation(p.DecisionModel, p.RelationLoaded("decision_model"), identityAIModel),
		AgentAIConfigs:      agentConfigsPayload,
	}

	return json.Marshal(payload)
}

// LogValue logs safe AIProfile metadata without internal IDs.
func (p AIProfile) LogValue() slog.Value {
	attrs := []slog.Attr{
		slog.String("uuid", p.UUID),
		slog.String("name", p.Name),
		slog.Bool("jev_enabled", p.JEVEnabled),
		slog.String("jev_fallback_action", p.JEVFallbackAction),
		slog.String("media_policy", p.MediaPolicy),
		slog.Int("coalesce_window_ms", p.CoalesceWindowMS),
		slog.Int("history_limit", p.HistoryLimit),
		slog.Bool("is_active", p.IsActive),
	}
	if p.PrimaryModel != nil {
		attrs = append(attrs, slog.Any("primary_model", *p.PrimaryModel))
	}
	if p.DecisionModel != nil {
		attrs = append(attrs, slog.Any("decision_model", *p.DecisionModel))
	}

	return slog.GroupValue(attrs...)
}

func identityAIModel(m AIModel) AIModel {
	return m
}

type safeAIProfileResponse struct {
	UUID                string           `json:"uuid"`
	Name                string           `json:"name"`
	SystemPrompt        string           `json:"system_prompt"`
	Guardrails          map[string]any   `json:"guardrails"`
	JEVEnabled          bool             `json:"jev_enabled"`
	JEVRules            *string          `json:"jev_rules"`
	JEVFallbackAction   string           `json:"jev_fallback_action"`
	MediaPolicy         string           `json:"media_policy"`
	MediaHandoffMessage *string          `json:"media_handoff_message"`
	MediaAskTextMessage *string          `json:"media_ask_text_message"`
	HandoffMessage      *string          `json:"handoff_message"`
	CoalesceWindowMS    int              `json:"coalesce_window_ms"`
	HistoryLimit        int              `json:"history_limit"`
	IsActive            bool             `json:"is_active"`
	CreatedAt           time.Time        `json:"created_at"`
	UpdatedAt           time.Time        `json:"updated_at"`
	Tenant              **safeTenant     `json:"tenant,omitzero"`
	PrimaryModel        **AIModel        `json:"primary_model,omitzero"`
	DecisionModel       **AIModel        `json:"decision_model,omitzero"`
	AgentAIConfigs      *[]AgentAIConfig `json:"agent_ai_configs,omitzero"`
}
