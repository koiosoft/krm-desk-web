package models

import (
	"time"

	"go.laravel.com/model"
)

type Tenant struct {
	model.Model

	ID            int64     `json:"-" db:"id"`
	UUID          string    `json:"uuid" db:"uuid"`
	Name          string    `json:"name" db:"name"`
	Slug          string    `json:"slug" db:"slug"`
	BrandPrimary  string    `json:"brand_primary" db:"brand_primary"`
	BrandAccent   string    `json:"brand_accent" db:"brand_accent"`
	LogoURL       *string   `json:"logo_url" db:"logo_url"`
	DefaultLocale string    `json:"default_locale" db:"default_locale,default"`
	IsActive      bool      `json:"is_active" db:"is_active,default"`
	CreatedAt     time.Time `json:"created_at" db:"created_at"`
	UpdatedAt     time.Time `json:"updated_at" db:"updated_at"`
}

func (Tenant) TableName() string {
	return "tenants"
}

func (Tenant) RouteKeyName() string {
	return "uuid"
}
