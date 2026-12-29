package inboxes

import (
	"context"
	"net/http"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/inbox"
	"app/models"
)

// UpdateInput carries the validated request payload for PUT /inboxes/{uuid}.
type UpdateInput struct {
	Name             validation.Sometimes[string]  `json:"name"`
	Channel          validation.Sometimes[string]  `json:"channel"`
	Category         validation.Sometimes[*string] `json:"category"`
	Config           inbox.ConfigUpdate            `json:"config"`
	IsActive         validation.Sometimes[bool]    `json:"is_active"`
	FromAddress      validation.Sometimes[*string] `json:"from_address" transform:"lowercase"`
	FromNameTemplate validation.Sometimes[*string] `json:"from_name_template"`
	ReplyToAddress   validation.Sometimes[*string] `json:"reply_to_address" transform:"lowercase"`
}

// Rules validates optional inbox metadata and channel fields when supplied.
func (f *UpdateInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.Max(255)),
		rule.Field(&f.Channel, rule.Required, rule.Func(func(_ context.Context, field validation.Field) error {
			if !models.IsSupportedInboxChannel(field.String()) {
				return field.Fail("The :attribute must be one of: " + strings.Join(models.SupportedInboxChannels(), ", ") + ".")
			}

			return nil
		})),
		rule.Field(&f.Category, rule.Max(100)),
	)
}

// Update handles PUT /inboxes/{uuid} inside a tenant-scoped RLS transaction,
// updating metadata and optional configuration while preserving encrypted_config
// when config is omitted and validating email fields for email channels.
func Update(r *web.Request) *web.Response {
	if r.Method != http.MethodPut {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	if resp := withTenantInbox(r, func(txCtx context.Context, target models.Inbox) error {
		form, err := r.Validate[UpdateInput]()
		if err != nil {
			return err
		}

		effectiveChannel := target.Channel
		if form.Channel.Present {
			effectiveChannel = form.Channel.Value
		}

		emailUpdate := inbox.EmailFieldsUpdate{
			FromAddress:      form.FromAddress,
			FromNameTemplate: form.FromNameTemplate,
			ReplyToAddress:   form.ReplyToAddress,
		}
		validatedEmail, err := inbox.ValidateEmailFieldsUpdate(txCtx, effectiveChannel, emailUpdate)
		if err != nil {
			return err
		}

		values := db.Values{}
		if form.Name.Present {
			values["name"] = strings.TrimSpace(form.Name.Value)
		}
		if form.Channel.Present {
			values["channel"] = form.Channel.Value
		}
		if form.Category.Present {
			values["category"] = normalizeUpdatedCategory(form.Category.Value)
		}
		if form.IsActive.Present {
			values["is_active"] = form.IsActive.Value
		}
		if validatedEmail.FromAddress.Present {
			values["from_address"] = validatedEmail.FromAddress.Value
		}
		if validatedEmail.FromNameTemplate.Present {
			values["from_name_template"] = validatedEmail.FromNameTemplate.Value
		}
		if validatedEmail.ReplyToAddress.Present {
			values["reply_to_address"] = validatedEmail.ReplyToAddress.Value
		}
		if form.Channel.Present && effectiveChannel == models.InboxChannelEmail {
			merged, err := inbox.ValidateEmailFields(txCtx, effectiveChannel, mergedEmailFields(&target, validatedEmail))
			if err != nil {
				return err
			}
			values["from_address"] = merged.FromAddress
			values["reply_to_address"] = merged.ReplyToAddress
		}
		if models.InboxChannelHasExternalConfig(effectiveChannel) {
			if form.Config.Present {
				encryptedCfg, err := inbox.ResolveWhatsAppConfigMapUpdate(txCtx, target.EncryptedConfig, form.Config)
				if err != nil {
					return err
				}
				values["encrypted_config"] = encryptedCfg
			} else {
				if err := validateStoredWhatsAppConfig(txCtx, target.EncryptedConfig); err != nil {
					return err
				}
			}
		} else if form.Config.Present {
			encryptedCfg, err := inbox.ResolveConfigUpdate(txCtx, target.EncryptedConfig, form.Config)
			if err != nil {
				return err
			}
			values["encrypted_config"] = encryptedCfg
		}

		if len(values) == 0 {
			return nil
		}

		return model.Update(txCtx, &target, values)
	}); resp != nil {
		return resp
	}

	return redirectInboxesIndex(r)
}

func normalizeUpdatedCategory(category *string) string {
	if category != nil {
		if trimmed := strings.TrimSpace(*category); trimmed != "" {
			return trimmed
		}
	}

	return models.InboxCategoryGeneral
}

func mergedEmailFields(target *models.Inbox, update inbox.EmailFieldsUpdate) inbox.EmailFields {
	fields := inbox.EmailFieldsFromInbox(target)
	if update.FromAddress.Present {
		fields.FromAddress = update.FromAddress.Value
	}
	if update.FromNameTemplate.Present {
		fields.FromNameTemplate = update.FromNameTemplate.Value
	}
	if update.ReplyToAddress.Present {
		fields.ReplyToAddress = update.ReplyToAddress.Value
	}

	return fields
}

func validateStoredWhatsAppConfig(ctx context.Context, encrypted string) error {
	var existing inbox.WhatsAppConfig
	if strings.TrimSpace(encrypted) != "" {
		decrypted, err := inbox.DecryptWhatsAppConfig(ctx, encrypted)
		if err != nil {
			return err
		}
		existing = decrypted
	}

	_, err := inbox.ValidateWhatsAppConfig(ctx, existing)
	return err
}
