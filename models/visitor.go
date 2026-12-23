package models

import (
	"time"

	"go.laravel.com/model"
)

type Visitor struct {
	model.Model

	ID         int64      `json:"id" db:"id"`
	TenantID   int64      `json:"tenant_id" db:"tenant_id"`
	UUID       string     `json:"uuid" db:"uuid"`
	ContactID  *int64     `json:"contact_id" db:"contact_id"`
	LastSeenAt *time.Time `json:"last_seen_at" db:"last_seen_at"`
	CreatedAt  time.Time  `json:"created_at" db:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at" db:"updated_at"`
}

func (Visitor) TableName() string {
	return "visitors"
}
