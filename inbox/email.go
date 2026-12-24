package inbox

import (
	"context"
	"errors"
	"strings"

	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/models"
)

// EmailFields holds the optional email-channel fields accepted on inbox
// payloads. Email addresses are lowercased on HTTP binding via the transform
// tag; from_name_template is preserved without syntax restrictions.
type EmailFields struct {
	FromAddress      *string `json:"from_address" transform:"lowercase"`
	FromNameTemplate *string `json:"from_name_template"`
	ReplyToAddress   *string `json:"reply_to_address" transform:"lowercase"`
}

// Rules validates optional from_address and reply_to_address email formats
// when validating email-channel payloads.
func (f *EmailFields) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.FromAddress, EmailAddressRule{}),
		rule.Field(&f.ReplyToAddress, EmailAddressRule{}),
	)
}

// Normalize trims and lowercases from_address and reply_to_address (converting
// blank strings to nil) while preserving from_name_template.
func (f *EmailFields) Normalize() {
	if f == nil {
		return
	}

	f.FromAddress = NormalizeOptionalEmailAddress(f.FromAddress)
	f.ReplyToAddress = NormalizeOptionalEmailAddress(f.ReplyToAddress)
}

// EmailFieldsUpdate represents a partial update for inbox email-channel fields,
// distinguishing omitted fields from explicit null or string values.
type EmailFieldsUpdate struct {
	FromAddress      validation.Sometimes[*string] `json:"from_address" transform:"lowercase"`
	FromNameTemplate validation.Sometimes[*string] `json:"from_name_template"`
	ReplyToAddress   validation.Sometimes[*string] `json:"reply_to_address" transform:"lowercase"`
}

// Rules validates supplied from_address and reply_to_address email formats when
// validating email-channel partial updates.
func (f *EmailFieldsUpdate) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.FromAddress, EmailAddressRule{}),
		rule.Field(&f.ReplyToAddress, EmailAddressRule{}),
	)
}

// Normalize trims and lowercases supplied from_address and reply_to_address
// values (converting blank strings to nil) while preserving from_name_template.
func (f *EmailFieldsUpdate) Normalize() {
	if f == nil {
		return
	}

	if f.FromAddress.Present {
		f.FromAddress.Value = NormalizeOptionalEmailAddress(f.FromAddress.Value)
	}
	if f.ReplyToAddress.Present {
		f.ReplyToAddress.Value = NormalizeOptionalEmailAddress(f.ReplyToAddress.Value)
	}
}

// EmailAddressRule validates an email address field when the target struct is
// for the email channel (either because no sibling "channel" field is present
// or because "channel" equals ChannelEmail).
type EmailAddressRule struct{}

func (EmailAddressRule) Validate(ctx context.Context, field validation.Field) error {
	ch := field.Other("channel")
	if ch.Present && ch.String() != ChannelEmail {
		return nil
	}

	return rule.Email.Validate(ctx, field)
}

// NormalizeEmailAddress trims surrounding whitespace and lowercases address.
func NormalizeEmailAddress(address string) string {
	return strings.ToLower(strings.TrimSpace(address))
}

// NormalizeOptionalEmailAddress trims and lowercases address, returning nil
// when address is nil or blank after trimming.
func NormalizeOptionalEmailAddress(address *string) *string {
	if address == nil {
		return nil
	}

	normalized := NormalizeEmailAddress(*address)
	if normalized == "" {
		return nil
	}

	return &normalized
}

// NormalizeEmailFields returns a copy of fields with from_address and
// reply_to_address trimmed and lowercased while preserving from_name_template.
func NormalizeEmailFields(fields EmailFields) EmailFields {
	fields.Normalize()
	return fields
}

// NormalizeEmailFieldsUpdate returns a copy of update with supplied
// from_address and reply_to_address values trimmed and lowercased while
// preserving from_name_template.
func NormalizeEmailFieldsUpdate(update EmailFieldsUpdate) EmailFieldsUpdate {
	update.Normalize()
	return update
}

// EmailFieldsFromInbox extracts the optional email fields from target.
func EmailFieldsFromInbox(target *models.Inbox) EmailFields {
	if target == nil {
		return EmailFields{}
	}

	return EmailFields{
		FromAddress:      target.FromAddress,
		FromNameTemplate: target.FromNameTemplate,
		ReplyToAddress:   target.ReplyToAddress,
	}
}

// ValidateEmailFields normalizes and validates fields when channel equals
// ChannelEmail, surfacing invalid email formats as a 422 *web.InputError.
// Non-email channels skip email-format validation and preserve fields as-is.
func ValidateEmailFields(ctx context.Context, channel string, fields EmailFields) (EmailFields, error) {
	if ctx == nil {
		return EmailFields{}, errors.New("inbox: context is required")
	}
	if channel != ChannelEmail {
		return fields, nil
	}

	normalized := NormalizeEmailFields(fields)
	failed, err := validation.Validate(ctx, &normalized)
	if err != nil {
		return EmailFields{}, err
	}
	if len(failed) > 0 {
		return EmailFields{}, &web.InputError{Fields: failed}
	}

	return normalized, nil
}

// ValidateEmailFieldsUpdate normalizes and validates supplied update fields
// when channel equals ChannelEmail, surfacing invalid email formats as a 422
// *web.InputError. Non-email channels skip email-format validation.
func ValidateEmailFieldsUpdate(ctx context.Context, channel string, update EmailFieldsUpdate) (EmailFieldsUpdate, error) {
	if ctx == nil {
		return EmailFieldsUpdate{}, errors.New("inbox: context is required")
	}
	if channel != ChannelEmail {
		return update, nil
	}

	normalized := NormalizeEmailFieldsUpdate(update)
	failed, err := validation.Validate(ctx, &normalized)
	if err != nil {
		return EmailFieldsUpdate{}, err
	}
	if len(failed) > 0 {
		return EmailFieldsUpdate{}, &web.InputError{Fields: failed}
	}

	return normalized, nil
}

// ApplyEmailFields validates (when target.Channel == ChannelEmail) and writes
// the optional email fields onto target in memory without writing to the
// database.
func ApplyEmailFields(ctx context.Context, target *models.Inbox, fields EmailFields) error {
	if ctx == nil {
		return errors.New("inbox: context is required")
	}
	if target == nil {
		return errors.New("inbox: model is required")
	}

	validated, err := ValidateEmailFields(ctx, target.Channel, fields)
	if err != nil {
		return err
	}

	target.FromAddress = validated.FromAddress
	target.FromNameTemplate = validated.FromNameTemplate
	target.ReplyToAddress = validated.ReplyToAddress

	return nil
}

// ApplyEmailFieldsUpdate validates (when target.Channel == ChannelEmail) and
// applies supplied email fields onto target in memory, preserving omitted
// fields. It reports whether any email field was supplied.
func ApplyEmailFieldsUpdate(ctx context.Context, target *models.Inbox, update EmailFieldsUpdate) (bool, error) {
	if ctx == nil {
		return false, errors.New("inbox: context is required")
	}
	if target == nil {
		return false, errors.New("inbox: model is required")
	}

	validated, err := ValidateEmailFieldsUpdate(ctx, target.Channel, update)
	if err != nil {
		return false, err
	}

	changed := false
	if validated.FromAddress.Present {
		target.FromAddress = validated.FromAddress.Value
		changed = true
	}
	if validated.FromNameTemplate.Present {
		target.FromNameTemplate = validated.FromNameTemplate.Value
		changed = true
	}
	if validated.ReplyToAddress.Present {
		target.ReplyToAddress = validated.ReplyToAddress.Value
		changed = true
	}

	return changed, nil
}

// ValidateInboxEmail validates and normalizes target's email fields in place
// when target.Channel equals ChannelEmail.
func ValidateInboxEmail(ctx context.Context, target *models.Inbox) error {
	if ctx == nil {
		return errors.New("inbox: context is required")
	}
	if target == nil {
		return errors.New("inbox: model is required")
	}

	return ApplyEmailFields(ctx, target, EmailFieldsFromInbox(target))
}
