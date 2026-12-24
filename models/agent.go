package models

import (
	"time"

	"go.laravel.com/model"
)

const (
	AgentKindHuman = "human"
	AgentKindAI    = "ai"
)

type Agent struct {
	model.Model

	ID          int64     `json:"id" db:"id"`
	TenantID    int64     `json:"tenant_id" db:"tenant_id"`
	UUID        string    `json:"uuid" db:"uuid"`
	Kind        string    `json:"kind" db:"kind"`
	UserID      *int64    `json:"user_id" db:"user_id"`
	DisplayName string    `json:"display_name" db:"display_name"`
	IsActive    bool      `json:"is_active" db:"is_active,default"`
	CreatedAt   time.Time `json:"created_at" db:"created_at"`
	UpdatedAt   time.Time `json:"updated_at" db:"updated_at"`
}

func (Agent) TableName() string {
	return "agents"
}

func (Agent) RouteKeyName() string {
	return "uuid"
}
