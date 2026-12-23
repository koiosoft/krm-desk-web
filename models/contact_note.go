package models

import (
	"time"

	"go.laravel.com/model"
)

type ContactNote struct {
	model.Model

	ID           int64     `json:"id" db:"id"`
	TenantID     int64     `json:"tenant_id" db:"tenant_id"`
	ContactID    int64     `json:"contact_id" db:"contact_id"`
	AuthorUserID int64     `json:"author_user_id" db:"author_user_id"`
	Body         string    `json:"body" db:"body"`
	CreatedAt    time.Time `json:"created_at" db:"created_at"`
	UpdatedAt    time.Time `json:"updated_at" db:"updated_at"`
}

func (ContactNote) TableName() string {
	return "contact_notes"
}
