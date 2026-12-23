package models

import (
	"time"

	"go.laravel.com/model"
)

type Contact struct {
	model.Model

	ID         int64     `json:"id" db:"id"`
	TenantID   int64     `json:"tenant_id" db:"tenant_id"`
	UUID       string    `json:"uuid" db:"uuid"`
	Name       string    `json:"name" db:"name"`
	Email      *string   `json:"email" db:"email"`
	Phone      *string   `json:"phone" db:"phone"`
	ExternalID *string   `json:"external_id" db:"external_id"`
	CreatedAt  time.Time `json:"created_at" db:"created_at"`
	UpdatedAt  time.Time `json:"updated_at" db:"updated_at"`
}

func (Contact) TableName() string {
	return "contacts"
}
