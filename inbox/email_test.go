package inbox

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/models"
)

func strPtr(s string) *string {
	return &s
}

type testInboxEmailCreatePayload struct {
	Name    string `json:"name"`
	Channel string `json:"channel"`
	EmailFields
}

func (f *testInboxEmailCreatePayload) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.Max(255)),
		rule.Field(&f.Channel, rule.Required, ChannelRule{}),
	)
}

type testInboxEmailPatchPayload struct {
	EmailFieldsUpdate
}

func TestNormalizeEmailAddressAndOptionalFields(t *testing.T) {
	if got := NormalizeEmailAddress("  Support+Team@Example.COM \t"); got != "support+team@example.com" {
		t.Fatalf("NormalizeEmailAddress = %q, want %q", got, "support+team@example.com")
	}
	if got := NormalizeOptionalEmailAddress(nil); got != nil {
		t.Fatalf("NormalizeOptionalEmailAddress(nil) = %v, want nil", *got)
	}
	if got := NormalizeOptionalEmailAddress(strPtr("   \t ")); got != nil {
		t.Fatalf("NormalizeOptionalEmailAddress(blank) = %v, want nil", *got)
	}

	got := NormalizeEmailFields(EmailFields{
		FromAddress:      strPtr("  Billing@Example.COM "),
		FromNameTemplate: strPtr("{{agent.name}} | Support Team"),
		ReplyToAddress:   strPtr("  Reply+Desk@Example.ORG "),
	})
	if got.FromAddress == nil || *got.FromAddress != "billing@example.com" {
		t.Fatalf("FromAddress = %v, want billing@example.com", got.FromAddress)
	}
	if got.ReplyToAddress == nil || *got.ReplyToAddress != "reply+desk@example.org" {
		t.Fatalf("ReplyToAddress = %v, want reply+desk@example.org", got.ReplyToAddress)
	}
	if got.FromNameTemplate == nil || *got.FromNameTemplate != "{{agent.name}} | Support Team" {
		t.Fatalf("FromNameTemplate = %v, want preserved template", got.FromNameTemplate)
	}
}

func TestValidateAndApplyEmailFieldsForEmailAndNonEmailChannels(t *testing.T) {
	ctx := context.Background()

	// Optional fields may all be nil on email channel.
	emptyValidated, err := ValidateEmailFields(ctx, ChannelEmail, EmailFields{})
	if err != nil {
		t.Fatalf("ValidateEmailFields(empty) error = %v", err)
	}
	if emptyValidated.FromAddress != nil || emptyValidated.FromNameTemplate != nil || emptyValidated.ReplyToAddress != nil {
		t.Fatalf("expected nil optional fields, got %+v", emptyValidated)
	}

	// Whitespace-only email addresses normalize to nil and pass; arbitrary template syntax is preserved.
	in := models.Inbox{
		Channel: ChannelEmail,
	}
	err = ApplyEmailFields(ctx, &in, EmailFields{
		FromAddress:      strPtr("   "),
		FromNameTemplate: strPtr("{agent_name} via %s {{tenant}}"),
		ReplyToAddress:   strPtr("  Support@Example.COM  "),
	})
	if err != nil {
		t.Fatalf("ApplyEmailFields(valid) error = %v", err)
	}
	if in.FromAddress != nil {
		t.Fatalf("FromAddress = %q, want nil for blank input", *in.FromAddress)
	}
	if in.FromNameTemplate == nil || *in.FromNameTemplate != "{agent_name} via %s {{tenant}}" {
		t.Fatalf("FromNameTemplate = %v, want preserved template", in.FromNameTemplate)
	}
	if in.ReplyToAddress == nil || *in.ReplyToAddress != "support@example.com" {
		t.Fatalf("ReplyToAddress = %v, want support@example.com", in.ReplyToAddress)
	}

	// Invalid email formats on channel='email' surface as 422 without mutating target.
	invalidCases := []struct {
		name      string
		fields    EmailFields
		wantField string
	}{
		{
			name:      "invalid from_address",
			fields:    EmailFields{FromAddress: strPtr("not-an-email")},
			wantField: "from_address",
		},
		{
			name:      "display name in from_address",
			fields:    EmailFields{FromAddress: strPtr("Support <support@example.com>")},
			wantField: "from_address",
		},
		{
			name:      "invalid reply_to_address",
			fields:    EmailFields{FromAddress: strPtr("ok@example.com"), ReplyToAddress: strPtr("bad@")},
			wantField: "reply_to_address",
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			before := in
			err := ApplyEmailFields(ctx, &in, tc.fields)
			if err == nil {
				t.Fatal("ApplyEmailFields expected validation error, got nil")
			}
			if status := web.StatusOf(err); status != http.StatusUnprocessableEntity {
				t.Fatalf("web.StatusOf(err) = %d, want %d", status, http.StatusUnprocessableEntity)
			}
			inputErr, ok := errors.AsType[*web.InputError](err)
			if !ok {
				t.Fatalf("expected *web.InputError, got %T", err)
			}
			if len(inputErr.Fields.Messages(tc.wantField)) == 0 {
				t.Fatalf("expected error for field %q, got %+v", tc.wantField, inputErr.Fields)
			}
			if in != before {
				t.Fatalf("ApplyEmailFields mutated target on failure: got %+v, want %+v", in, before)
			}
		})
	}

	// Non-email channels do not enforce email-format validation and preserve optional fields.
	for _, ch := range []string{ChannelLivechat, ChannelWhatsApp, ChannelMeta, ChannelMercadoLibre} {
		wa := models.Inbox{Channel: ch}
		err := ApplyEmailFields(ctx, &wa, EmailFields{
			FromAddress:      strPtr("non-email-placeholder"),
			FromNameTemplate: strPtr("Custom Template"),
			ReplyToAddress:   strPtr("another-placeholder"),
		})
		if err != nil {
			t.Fatalf("ApplyEmailFields(%s) error = %v", ch, err)
		}
		if wa.FromAddress == nil || *wa.FromAddress != "non-email-placeholder" {
			t.Fatalf("ApplyEmailFields(%s) did not preserve FromAddress", ch)
		}
	}
}

func TestEmailFieldsUpdatePreservesOmittedAndClearsExplicitNull(t *testing.T) {
	ctx := context.Background()

	target := models.Inbox{
		Channel:          ChannelEmail,
		FromAddress:      strPtr("initial@example.com"),
		FromNameTemplate: strPtr("{{agent}}"),
		ReplyToAddress:   strPtr("reply@example.com"),
	}

	// 1. Omitted fields leave target untouched and report changed == false.
	var omitted EmailFieldsUpdate
	if err := json.Unmarshal([]byte(`{}`), &omitted); err != nil {
		t.Fatalf("unmarshal omitted: %v", err)
	}
	changed, err := ApplyEmailFieldsUpdate(ctx, &target, omitted)
	if err != nil {
		t.Fatalf("ApplyEmailFieldsUpdate(omitted) error = %v", err)
	}
	if changed {
		t.Fatal("ApplyEmailFieldsUpdate(omitted) changed = true, want false")
	}
	if *target.FromAddress != "initial@example.com" || *target.FromNameTemplate != "{{agent}}" || *target.ReplyToAddress != "reply@example.com" {
		t.Fatalf("omitted update mutated target: %+v", target)
	}

	// 2. Partial update normalizes supplied email, preserves omitted fields, and clears explicit null.
	var partial EmailFieldsUpdate
	if err := json.Unmarshal([]byte(`{"from_address":"  Updated@Example.COM ","reply_to_address":null}`), &partial); err != nil {
		t.Fatalf("unmarshal partial: %v", err)
	}
	changed, err = ApplyEmailFieldsUpdate(ctx, &target, partial)
	if err != nil {
		t.Fatalf("ApplyEmailFieldsUpdate(partial) error = %v", err)
	}
	if !changed {
		t.Fatal("ApplyEmailFieldsUpdate(partial) changed = false, want true")
	}
	if target.FromAddress == nil || *target.FromAddress != "updated@example.com" {
		t.Fatalf("target.FromAddress = %v, want updated@example.com", target.FromAddress)
	}
	if target.FromNameTemplate == nil || *target.FromNameTemplate != "{{agent}}" {
		t.Fatalf("target.FromNameTemplate = %v, want preserved {{agent}}", target.FromNameTemplate)
	}
	if target.ReplyToAddress != nil {
		t.Fatalf("target.ReplyToAddress = %v, want nil after explicit null", *target.ReplyToAddress)
	}

	// 3. Invalid partial update returns 422 and preserves target.
	var invalid EmailFieldsUpdate
	if err := json.Unmarshal([]byte(`{"reply_to_address":"invalid"}`), &invalid); err != nil {
		t.Fatalf("unmarshal invalid: %v", err)
	}
	changed, err = ApplyEmailFieldsUpdate(ctx, &target, invalid)
	if err == nil {
		t.Fatal("ApplyEmailFieldsUpdate(invalid) expected error, got nil")
	}
	if changed {
		t.Fatal("ApplyEmailFieldsUpdate(invalid) changed = true, want false")
	}
	if status := web.StatusOf(err); status != http.StatusUnprocessableEntity {
		t.Fatalf("web.StatusOf(err) = %d, want %d", status, http.StatusUnprocessableEntity)
	}
	if target.ReplyToAddress != nil {
		t.Fatalf("target.ReplyToAddress mutated on error: %v", *target.ReplyToAddress)
	}
}

func TestValidateInboxEmailAndErrorGuards(t *testing.T) {
	ctx := context.Background()

	if _, err := ValidateEmailFields(nil, ChannelEmail, EmailFields{}); err == nil {
		t.Fatal("ValidateEmailFields(nil ctx) = nil, want error")
	}
	if _, err := ValidateEmailFieldsUpdate(nil, ChannelEmail, EmailFieldsUpdate{}); err == nil {
		t.Fatal("ValidateEmailFieldsUpdate(nil ctx) = nil, want error")
	}
	if err := ApplyEmailFields(nil, &models.Inbox{}, EmailFields{}); err == nil {
		t.Fatal("ApplyEmailFields(nil ctx) = nil, want error")
	}
	if err := ApplyEmailFields(ctx, nil, EmailFields{}); err == nil {
		t.Fatal("ApplyEmailFields(nil target) = nil, want error")
	}
	if _, err := ApplyEmailFieldsUpdate(nil, &models.Inbox{}, EmailFieldsUpdate{}); err == nil {
		t.Fatal("ApplyEmailFieldsUpdate(nil ctx) = nil, want error")
	}
	if _, err := ApplyEmailFieldsUpdate(ctx, nil, EmailFieldsUpdate{}); err == nil {
		t.Fatal("ApplyEmailFieldsUpdate(nil target) = nil, want error")
	}
	if err := ValidateInboxEmail(nil, &models.Inbox{}); err == nil {
		t.Fatal("ValidateInboxEmail(nil ctx) = nil, want error")
	}
	if err := ValidateInboxEmail(ctx, nil); err == nil {
		t.Fatal("ValidateInboxEmail(nil target) = nil, want error")
	}

	in := models.Inbox{
		Channel:          ChannelEmail,
		FromAddress:      strPtr("  Help@Example.COM "),
		FromNameTemplate: strPtr("Help Desk"),
		ReplyToAddress:   strPtr("  NoReply@Example.COM "),
	}
	if err := ValidateInboxEmail(ctx, &in); err != nil {
		t.Fatalf("ValidateInboxEmail(valid) error = %v", err)
	}
	if *in.FromAddress != "help@example.com" || *in.ReplyToAddress != "noreply@example.com" {
		t.Fatalf("ValidateInboxEmail did not normalize addresses: %+v", in)
	}

	in.FromAddress = strPtr("bad-email")
	if err := ValidateInboxEmail(ctx, &in); web.StatusOf(err) != http.StatusUnprocessableEntity {
		t.Fatalf("ValidateInboxEmail(invalid) status = %d, want 422", web.StatusOf(err))
	}
}

func TestEmailValidationHTTPRequestLifecycle(t *testing.T) {
	client := laraveltest.New(t, laravel.Options{
		Routes: laravel.Routes{
			API: func(route *routing.Router, _ *config.Config) {
				route.Post("/inboxes", func(r *web.Request) *web.Response {
					form, err := r.Validate[testInboxEmailCreatePayload]()
					if err != nil {
						return web.Fail(err)
					}

					in := models.Inbox{
						Name:    form.Name,
						Channel: form.Channel,
					}
					if err := ApplyEmailFields(r, &in, form.EmailFields); err != nil {
						return web.Fail(err)
					}

					return web.JSON(map[string]any{
						"channel":            in.Channel,
						"from_address":       in.FromAddress,
						"from_name_template": in.FromNameTemplate,
						"reply_to_address":   in.ReplyToAddress,
					})
				})

				route.Patch("/inboxes/email", func(r *web.Request) *web.Response {
					form, err := r.Validate[testInboxEmailPatchPayload]()
					if err != nil {
						return web.Fail(err)
					}

					in := models.Inbox{
						Channel:          ChannelEmail,
						FromAddress:      strPtr("existing@example.com"),
						FromNameTemplate: strPtr("Existing Template"),
						ReplyToAddress:   strPtr("existing-reply@example.com"),
					}
					if _, err := ApplyEmailFieldsUpdate(r, &in, form.EmailFieldsUpdate); err != nil {
						return web.Fail(err)
					}

					return web.JSON(map[string]any{
						"from_address":       in.FromAddress,
						"from_name_template": in.FromNameTemplate,
						"reply_to_address":   in.ReplyToAddress,
					})
				})
			},
		},
	}, laraveltest.Env(baseTestEnv(crypt.GenerateKey(crypt.AES256CBC)))).WithHeader("Accept", "application/json")

	// Valid email channel normalizes addresses and preserves arbitrary template syntax.
	client.PostJSON("/api/inboxes", map[string]any{
		"name":               "Support Email",
		"channel":            "email",
		"from_address":       "  Support+Team@Example.COM ",
		"from_name_template": "{{agent.name}} <Support>",
		"reply_to_address":   "  Reply@Example.ORG  ",
	}).AssertOK().AssertJSON(map[string]any{
		"channel":            "email",
		"from_address":       "support+team@example.com",
		"from_name_template": "{{agent.name}} <Support>",
		"reply_to_address":   "reply@example.org",
	})

	// Blank optional email fields normalize to null and succeed.
	client.PostJSON("/api/inboxes", map[string]any{
		"name":             "Minimal Email",
		"channel":          "email",
		"from_address":     "   ",
		"reply_to_address": "",
	}).AssertOK().AssertJSON(map[string]any{
		"channel":            "email",
		"from_address":       nil,
		"from_name_template": nil,
		"reply_to_address":   nil,
	})

	// Invalid email formats on channel='email' fail with 422 Unprocessable Entity.
	client.PostJSON("/api/inboxes", map[string]any{
		"name":             "Bad Email",
		"channel":          "email",
		"from_address":     "invalid-email",
		"reply_to_address": "also-invalid",
	}).AssertStatus(http.StatusUnprocessableEntity).
		AssertInvalid("from_address", "reply_to_address")

	// Non-email channel skips email-format validation.
	client.PostJSON("/api/inboxes", map[string]any{
		"name":         "WhatsApp Inbox",
		"channel":      "whatsapp",
		"from_address": "not-an-email",
	}).AssertOK()

	// Partial update normalizes supplied fields, preserves omitted fields, and rejects invalid emails with 422.
	client.PatchJSON("/api/inboxes/email", map[string]any{
		"from_address":     "  NEW@Example.COM ",
		"reply_to_address": nil,
	}).AssertOK().AssertJSON(map[string]any{
		"from_address":       "new@example.com",
		"from_name_template": "Existing Template",
		"reply_to_address":   nil,
	})

	client.PatchJSON("/api/inboxes/email", map[string]any{
		"reply_to_address": "not-valid",
	}).AssertStatus(http.StatusUnprocessableEntity).
		AssertInvalid("reply_to_address")
}
