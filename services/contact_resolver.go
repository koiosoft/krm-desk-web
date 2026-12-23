package services

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/models"
)

// ContactInput carries contact attributes for idempotent resolution or creation.
type ContactInput struct {
	Name  string  `json:"name"`
	Email *string `json:"email"`
	Phone *string `json:"phone"`
}

// ContactResolver idempotently resolves or creates tenant-scoped contacts
// within an active RLS transaction.
type ContactResolver struct{}

// ResolveOrCreate looks up a contact by (tenant_id, email) or (tenant_id, phone)
// using normalized email/phone values inside an active RLS transaction. If a
// matching contact exists, it returns it without inserting; otherwise it
// creates a new contact with a fresh UUID and returns the persisted model.
func (ContactResolver) ResolveOrCreate(ctx context.Context, tenantID int64, input ContactInput) (models.Contact, error) {
	if tenantID <= 0 {
		return models.Contact{}, errors.New("contact resolver: tenantID must be positive")
	}
	if !db.InTransaction(ctx) {
		return models.Contact{}, errors.New("contact resolver: active transaction is required")
	}

	currentTenantID, err := db.SelectOne[string](ctx, "SELECT COALESCE(current_setting('app.current_tenant_id', true), '')")
	if err != nil {
		return models.Contact{}, fmt.Errorf("contact resolver: read app.current_tenant_id: %w", err)
	}
	if currentTenantID == "" {
		return models.Contact{}, errors.New("contact resolver: app.current_tenant_id is not set")
	}
	if currentTenantID != strconv.FormatInt(tenantID, 10) {
		return models.Contact{}, fmt.Errorf("contact resolver: app.current_tenant_id %q does not match tenantID %d", currentTenantID, tenantID)
	}

	email := normalizeEmail(input.Email)
	phone := normalizePhone(input.Phone)

	existing, found, err := findExistingContact(ctx, tenantID, email, phone)
	if err != nil {
		return models.Contact{}, err
	}
	if found {
		return existing, nil
	}

	contact := models.Contact{
		TenantID: tenantID,
		UUID:     str.UUID7(),
		Name:     input.Name,
		Email:    email,
		Phone:    phone,
	}

	err = db.Transaction(ctx, func(txCtx context.Context) error {
		return model.Create(txCtx, &contact)
	})
	if err != nil {
		if db.IsUniqueViolation(err) {
			existing, found, lookupErr := findExistingContact(ctx, tenantID, email, phone)
			if lookupErr != nil {
				return models.Contact{}, lookupErr
			}
			if found {
				return existing, nil
			}
		}

		return models.Contact{}, fmt.Errorf("contact resolver: create contact: %w", err)
	}

	return contact, nil
}

func findExistingContact(ctx context.Context, tenantID int64, email, phone *string) (models.Contact, bool, error) {
	if email != nil {
		contact, err := model.Query[models.Contact]().
			WhereEq("tenant_id", tenantID).
			WhereEq("email", *email).
			First(ctx)
		if err == nil {
			return contact, true, nil
		}
		if !db.IsNotFound(err) {
			return models.Contact{}, false, fmt.Errorf("contact resolver: lookup by email: %w", err)
		}
	}

	if phone != nil {
		contact, err := model.Query[models.Contact]().
			WhereEq("tenant_id", tenantID).
			WhereEq("phone", *phone).
			First(ctx)
		if err == nil {
			return contact, true, nil
		}
		if !db.IsNotFound(err) {
			return models.Contact{}, false, fmt.Errorf("contact resolver: lookup by phone: %w", err)
		}
	}

	return models.Contact{}, false, nil
}

func normalizeEmail(email *string) *string {
	if email == nil {
		return nil
	}

	normalized := strings.TrimSpace(strings.ToLower(*email))
	if normalized == "" {
		return nil
	}

	return &normalized
}

func normalizePhone(phone *string) *string {
	if phone == nil {
		return nil
	}

	normalized := strings.TrimSpace(*phone)
	if normalized == "" {
		return nil
	}

	return &normalized
}
