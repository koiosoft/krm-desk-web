package conversations

import (
	"context"
	"net/http"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/urls"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/conversation"
	"app/middleware"
	"app/models"
	"app/services"
)

// StoreInput carries the validated request payload for POST /conversations.
type StoreInput struct {
	InboxUUID         string                `json:"inbox_uuid"`
	ContactUUID       *string               `json:"contact_uuid"`
	Contact           services.ContactInput `json:"contact"`
	AssignedAgentUUID *string               `json:"assigned_agent_uuid"`
	Subject           *string               `json:"subject"`
	ChannelMetadata   map[string]any        `json:"channel_metadata"`
}

// Rules validates public UUID references, contact attributes when creating or
// resolving a contact, and optional conversation metadata.
func (f *StoreInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.InboxUUID, rule.Required, rule.UUID),
		rule.Field(&f.ContactUUID, rule.UUID),
		rule.Field(&f.Contact.Name, rule.When(f.ContactUUID == nil, rule.Required), rule.Max(255)),
		rule.Field(&f.Contact.Email, rule.Email, rule.Max(255)),
		rule.Field(&f.Contact.Phone, rule.Max(50)),
		rule.Field(&f.AssignedAgentUUID, rule.UUID),
		rule.Field(&f.Subject, rule.Max(255)),
	)
}

// Store handles POST /conversations to create a manual test conversation for
// the active tenant using an active non-deleted inbox and services.ContactResolver,
// emitting ConversationCreated and its Reverb broadcast after COMMIT.
func Store(r *web.Request) *web.Response {
	if r.Method != http.MethodPost {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	user := models.CurrentUser(r)
	if user == nil || user.ID <= 0 || !r.HasSession() {
		return web.Redirect("/login")
	}

	activeTenantID, ok := r.Session().Value[int64](middleware.ActiveTenantSessionKey)
	if !ok || activeTenantID <= 0 {
		return web.Redirect("/login")
	}

	form, err := r.Validate[StoreInput]()
	if err != nil {
		return web.Fail(err)
	}
	form.ContactUUID = normalizeOptionalText(form.ContactUUID)
	form.AssignedAgentUUID = normalizeOptionalText(form.AssignedAgentUUID)

	var (
		conv         models.Conversation
		invalid      validation.Errors
		unauthorized bool
	)

	err = (services.TenantContext{}).WithTenantTx(r, activeTenantID, user.ID, func(txCtx context.Context) error {
		_, activeTenant, found, loadErr := loadActiveTenants(txCtx, user.ID, activeTenantID)
		if loadErr != nil {
			return loadErr
		}
		if !found {
			unauthorized = true
			return nil
		}

		if _, membershipErr := loadMembership(txCtx, activeTenantID, user.ID); membershipErr != nil {
			if db.IsNotFound(membershipErr) {
				unauthorized = true
				return nil
			}
			return membershipErr
		}

		inb, findInboxErr := model.Query[models.Inbox]().
			WhereEq("tenant_id", activeTenantID).
			WhereEq("uuid", form.InboxUUID).
			First(txCtx)
		if findInboxErr != nil {
			if db.IsNotFound(findInboxErr) {
				invalid.Add("inbox_uuid", "The selected inbox is invalid.")
				return nil
			}
			return findInboxErr
		}
		if inb.DeletedAt != nil || !inb.IsActive {
			invalid.Add("inbox_uuid", "The selected inbox is inactive or unavailable.")
			return nil
		}

		var (
			assignedAgent   *models.Agent
			assignedAgentID *int64
		)
		if form.AssignedAgentUUID != nil {
			agent, findAgentErr := model.Query[models.Agent]().
				WhereEq("tenant_id", activeTenantID).
				WhereEq("uuid", *form.AssignedAgentUUID).
				WhereEq("is_active", true).
				First(txCtx)
			if findAgentErr != nil {
				if db.IsNotFound(findAgentErr) {
					invalid.Add("assigned_agent_uuid", "The selected agent is invalid or inactive.")
					return nil
				}
				return findAgentErr
			}
			assignedAgent = &agent
			assignedAgentID = &agent.ID
		}

		contact, ok, resolveErr := resolveConversationContact(txCtx, activeTenantID, form, &invalid)
		if resolveErr != nil {
			return resolveErr
		}
		if !ok {
			return nil
		}

		metadata := stripReservedMetadata(form.ChannelMetadata)
		if metadata == nil {
			metadata = map[string]any{}
		}

		conv = models.Conversation{
			TenantID:        activeTenantID,
			UUID:            str.UUID7(),
			InboxID:         inb.ID,
			ContactID:       contact.ID,
			AssignedAgentID: assignedAgentID,
			Status:          models.ConversationStatusOpen,
			InteractionType: interactionTypeForChannel(inb.Channel),
			Subject:         normalizeOptionalText(form.Subject),
			ChannelMetadata: db.NewJSON(metadata),
		}
		if createErr := model.Create(txCtx, &conv); createErr != nil {
			return createErr
		}

		createdEvent := conversation.ConversationCreated{
			TenantUUID:               activeTenant.UUID,
			ConversationUUID:         conv.UUID,
			InboxUUID:                inb.UUID,
			ContactUUID:              contact.UUID,
			Channel:                  inb.Channel,
			Status:                   conv.Status,
			InteractionType:          conv.InteractionType,
			MessagingWindowExpiresAt: conv.MessagingWindowExpiresAt,
			Subject:                  conv.Subject,
			CreatedAt:                conv.CreatedAt,
		}
		if assignedAgent != nil {
			createdEvent.AgentUUID = assignedAgent.UUID
			createdEvent.AgentKind = assignedAgent.Kind
		}

		return services.AfterCommit(txCtx, func(afterCtx context.Context) error {
			return publishConversationCreated(afterCtx, createdEvent)
		})
	})
	if err != nil {
		return web.Fail(err)
	}
	if unauthorized {
		return invalidateAndRedirect(r, user.ID)
	}
	if len(invalid) > 0 {
		return web.InvalidErrors(invalid)
	}

	return redirectConversationShow(r, &conv)
}

func resolveConversationContact(
	ctx context.Context,
	tenantID int64,
	form StoreInput,
	invalid *validation.Errors,
) (models.Contact, bool, error) {
	if form.ContactUUID != nil {
		contact, err := model.Query[models.Contact]().
			WhereEq("tenant_id", tenantID).
			WhereEq("uuid", *form.ContactUUID).
			First(ctx)
		if err != nil {
			if db.IsNotFound(err) {
				invalid.Add("contact_uuid", "The selected contact is invalid.")
				return models.Contact{}, false, nil
			}
			return models.Contact{}, false, err
		}

		return contact, true, nil
	}

	name := strings.TrimSpace(form.Contact.Name)
	if name == "" {
		invalid.Add("contact.name", "The contact.name field is required.")
		return models.Contact{}, false, nil
	}

	contact, err := (services.ContactResolver{}).ResolveOrCreate(ctx, tenantID, services.ContactInput{
		Name:  name,
		Email: form.Contact.Email,
		Phone: form.Contact.Phone,
	})
	if err != nil {
		return models.Contact{}, false, err
	}

	return contact, true, nil
}

func publishConversationCreated(ctx context.Context, ev conversation.ConversationCreated) error {
	if err := event.Dispatch(ctx, ev); err != nil {
		return err
	}

	return resolveBroadcaster().PublishConversationCreated(ctx, ev)
}

func redirectConversationShow(r *web.Request, conv *models.Conversation) *web.Response {
	if urls.Has(r, "conversations.show") {
		return web.RedirectRoute("conversations.show", conv).WithStatus(http.StatusSeeOther)
	}

	return web.Redirect("/conversations/" + conv.UUID).WithStatus(http.StatusSeeOther)
}

func normalizeOptionalText(val *string) *string {
	if val == nil {
		return nil
	}

	trimmed := strings.TrimSpace(*val)
	if trimmed == "" {
		return nil
	}

	return &trimmed
}
func interactionTypeForChannel(channel string) string {
	switch channel {
	case models.InboxChannelEmail:
		return models.ConversationInteractionTypeEmail
	case models.InboxChannelLivechat:
		return models.ConversationInteractionTypeLivechat
	default:
		return models.ConversationInteractionTypeDirectMessage
	}
}
