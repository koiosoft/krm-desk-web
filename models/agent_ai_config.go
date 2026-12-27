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

type AgentAIConfig struct {
	model.Model

	ID          int64                   `json:"-" db:"id"`
	TenantID    int64                   `json:"-" db:"tenant_id"`
	UUID        string                  `json:"uuid" db:"uuid"`
	AgentID     int64                   `json:"-" db:"agent_id"`
	AIProfileID int64                   `json:"-" db:"ai_profile_id"`
	Overrides   db.JSON[map[string]any] `json:"overrides" db:"overrides,default"`
	CreatedAt   time.Time               `json:"created_at" db:"created_at"`
	UpdatedAt   time.Time               `json:"updated_at" db:"updated_at"`

	Tenant    *Tenant    `json:"tenant,omitzero" model:"belongs_to"`
	Agent     *Agent     `json:"agent,omitzero" model:"belongs_to"`
	AIProfile *AIProfile `json:"ai_profile,omitzero" model:"belongs_to,foreign_key=ai_profile_id"`
}

func (AgentAIConfig) TableName() string {
	return "agent_ai_configs"
}

func (AgentAIConfig) RouteKeyName() string {
	return "uuid"
}

func (c *AgentAIConfig) Creating(_ context.Context) error {
	if strings.TrimSpace(c.UUID) == "" {
		c.UUID = str.UUID7()
	}

	return nil
}

// AgentQuery returns a tenant-scoped model query for this config's Agent.
func (c AgentAIConfig) AgentQuery() *model.Builder[Agent] {
	return model.Query[Agent]().
		WhereEq("tenant_id", c.TenantID).
		WhereEq("id", c.AgentID)
}

// AIProfileQuery returns a tenant-scoped model query for this config's AIProfile.
func (c AgentAIConfig) AIProfileQuery() *model.Builder[AIProfile] {
	return model.Query[AIProfile]().
		WhereEq("tenant_id", c.TenantID).
		WhereEq("id", c.AIProfileID)
}

// AgentAIConfigsForTenant scopes a model query to agent AI configs owned by tenantID.
func AgentAIConfigsForTenant(tenantID int64) func(*model.Builder[AgentAIConfig]) *model.Builder[AgentAIConfig] {
	return func(q *model.Builder[AgentAIConfig]) *model.Builder[AgentAIConfig] {
		return q.WhereEq("tenant_id", tenantID)
	}
}

// AgentAIConfigForAgent scopes a model query to the config assigned to agentID within tenantID.
func AgentAIConfigForAgent(tenantID, agentID int64) func(*model.Builder[AgentAIConfig]) *model.Builder[AgentAIConfig] {
	return func(q *model.Builder[AgentAIConfig]) *model.Builder[AgentAIConfig] {
		return q.WhereEq("tenant_id", tenantID).WhereEq("agent_id", agentID)
	}
}

// AgentAIConfigsForProfile scopes a model query to configs referencing profileID within tenantID.
func AgentAIConfigsForProfile(tenantID, profileID int64) func(*model.Builder[AgentAIConfig]) *model.Builder[AgentAIConfig] {
	return func(q *model.Builder[AgentAIConfig]) *model.Builder[AgentAIConfig] {
		return q.WhereEq("tenant_id", tenantID).WhereEq("ai_profile_id", profileID)
	}
}

// AgentAIConfigsWithTenantRelations scopes an AgentAIConfig query to tenantID and
// eager-loads its agent and ai_profile constrained to the same tenant.
func AgentAIConfigsWithTenantRelations(tenantID int64) func(*model.Builder[AgentAIConfig]) *model.Builder[AgentAIConfig] {
	return func(q *model.Builder[AgentAIConfig]) *model.Builder[AgentAIConfig] {
		return q.WhereEq("tenant_id", tenantID).
			WithWhere("agent", func(aq *model.Builder[Agent]) *model.Builder[Agent] {
				return aq.WhereEq("tenant_id", tenantID)
			}).
			WithWhere("ai_profile", func(pq *model.Builder[AIProfile]) *model.Builder[AIProfile] {
				return pq.WhereEq("tenant_id", tenantID)
			})
	}
}

// AgentAIConfigsTable returns a tenant-scoped *db.Query over agent_ai_configs.
func AgentAIConfigsTable(tenantID int64) *db.Query {
	return db.Table(AgentAIConfig{}.TableName()).WhereEq("tenant_id", tenantID)
}

// AgentAIConfigsWithProfileTable returns a tenant-scoped *db.Query joining
// agent_ai_configs with agents and ai_profiles on matching tenant_id.
func AgentAIConfigsWithProfileTable(tenantID int64) *db.Query {
	return db.Table("agent_ai_configs AS c").
		JoinOn("agents AS a", func(q *db.Query) *db.Query {
			return q.WhereColumn("a.id", "=", "c.agent_id").
				WhereColumn("a.tenant_id", "=", "c.tenant_id")
		}).
		JoinOn("ai_profiles AS p", func(q *db.Query) *db.Query {
			return q.WhereColumn("p.id", "=", "c.ai_profile_id").
				WhereColumn("p.tenant_id", "=", "c.tenant_id")
		}).
		WhereEq("c.tenant_id", tenantID)
}

// MarshalJSON serializes only public snake_case AgentAIConfig fields and
// sanitized relationships without internal IDs.
func (c AgentAIConfig) MarshalJSON() ([]byte, error) {
	overrides := c.Overrides.V
	if overrides == nil {
		overrides = map[string]any{}
	}

	payload := safeAgentAIConfigResponse{
		UUID:      c.UUID,
		Overrides: overrides,
		CreatedAt: c.CreatedAt,
		UpdatedAt: c.UpdatedAt,
		Tenant:    safeRelation(c.Tenant, c.RelationLoaded("tenant"), mapSafeTenant),
		Agent:     safeRelation(c.Agent, c.RelationLoaded("agent"), mapSafeAgent),
		AIProfile: safeRelation(c.AIProfile, c.RelationLoaded("ai_profile"), identityAIProfile),
	}

	return json.Marshal(payload)
}

// LogValue logs safe AgentAIConfig attributes without internal IDs.
func (c AgentAIConfig) LogValue() slog.Value {
	attrs := []slog.Attr{
		slog.String("uuid", c.UUID),
	}
	if c.Agent != nil {
		attrs = append(attrs, slog.String("agent_uuid", c.Agent.UUID))
	}
	if c.AIProfile != nil {
		attrs = append(attrs, slog.Any("ai_profile", *c.AIProfile))
	}

	return slog.GroupValue(attrs...)
}

func identityAIProfile(p AIProfile) AIProfile {
	return p
}

type safeAgentAIConfigResponse struct {
	UUID      string         `json:"uuid"`
	Overrides map[string]any `json:"overrides"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	Tenant    **safeTenant   `json:"tenant,omitzero"`
	Agent     **safeAgent    `json:"agent,omitzero"`
	AIProfile **AIProfile    `json:"ai_profile,omitzero"`
}
