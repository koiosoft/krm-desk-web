package models

import (
	"time"

	"go.laravel.com/model"
)

type TenantUser struct {
	model.Model

	ID           int64      `json:"id" db:"id"`
	TenantID     int64      `json:"tenant_id" db:"tenant_id"`
	UserID       int64      `json:"user_id" db:"user_id"`
	Role         string     `json:"role" db:"role,default"`
	Availability string     `json:"availability" db:"availability,default"`
	LastActiveAt *time.Time `json:"last_active_at" db:"last_active_at"`
	CreatedAt    time.Time  `json:"created_at" db:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at" db:"updated_at"`
}

func (TenantUser) TableName() string {
	return "tenant_users"
}
