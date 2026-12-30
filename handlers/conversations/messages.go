package conversations

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/routing"
	"go.laravel.com/str"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	appconfig "app/config"
	"app/conversation"
	"app/jobs"
	"app/middleware"
	"app/models"
	"app/services"
	"app/ws"
)

const multipartEnvelopeHeadroom int64 = 2 << 20

// StoreMessageInput carries the validated request payload for
// POST /conversations/{uuid}/messages across JSON and multipart uploads.
type StoreMessageInput struct {
	Direction       string         `json:"direction"`
	Body            string         `json:"body"`
	ChannelMetadata map[string]any `json:"channel_metadata"`
	Attachment      *web.Upload    `json:"attachment"`
	Attachments     []*web.Upload  `json:"attachments"`
}

// Rules validates the message direction and at most one optional attachment.
func (f *StoreMessageInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Direction, rule.Required, rule.In(
			models.MessageDirectionOutbound,
			models.MessageDirectionInternalNote,
		)),
		rule.Field(&f.Attachments, rule.Max(1)),
	)
}

// StoreMessage handles POST /conversations/{uuid}/messages to create either an
// outbound agent reply (queued via SendOutgoingMessageJob after COMMIT) or an
// internal note (broadcast after COMMIT only to the internal agent-facing
// conversation channel), with an optional validated private attachment.
func StoreMessage(r *web.Request) *web.Response {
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

	convUUID := r.PathValue("uuid")
	if !routing.UUID(convUUID) {
		return web.Abort(http.StatusNotFound)
	}

	var (
		conv         models.Conversation
		createdProp  MessageProp
		invalid      validation.Errors
		tooLargeErr  error
		mediaStorage services.MediaStorage
		savedPath    string
		committed    bool
		unauthorized bool
		notFound     bool
		forbidden    bool
	)

	err := (services.TenantContext{}).WithTenantTx(r, activeTenantID, user.ID, func(txCtx context.Context) error {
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

		var convErr error
		conv, convErr = model.Query[models.Conversation]().
			WhereEq("tenant_id", activeTenantID).
			WhereEq("uuid", convUUID).
			First(txCtx)
		if convErr != nil {
			if db.IsNotFound(convErr) {
				notFound = true
				return nil
			}
			return convErr
		}

		agent, agentAllowed, agentErr := loadActiveHumanAgent(txCtx, activeTenantID, user.ID)
		if agentErr != nil {
			return agentErr
		}
		if !agentAllowed {
			forbidden = true
			return nil
		}

		maxBytes, maxErr := resolveMaxAttachmentBytes(r)
		if maxErr != nil {
			return maxErr
		}
		// Allow multipart framing and text fields on top of MAX_ATTACHMENT_BYTES so
		// AttachmentValidator enforces the exact byte cap on the uploaded file.
		limits := r.Limits()
		if limits.Uploads >= 0 && maxBytes <= math.MaxInt64-multipartEnvelopeHeadroom && limits.Uploads < maxBytes+multipartEnvelopeHeadroom {
			limits.Uploads = maxBytes + multipartEnvelopeHeadroom
			r.SetLimits(limits)
		}

		form, validateErr := r.Validate[StoreMessageInput]()
		if validateErr != nil {
			return validateErr
		}

		upload, singleOK := extractSingleAttachment(form)
		if !singleOK {
			invalid.Add("attachment", "At most one attachment file may be uploaded.")
			return nil
		}

		body := strings.TrimSpace(form.Body)
		if upload == nil && body == "" {
			invalid.Add("body", "The body field is required.")
			return nil
		}

		var (
			validated      services.ValidatedAttachment
			storageDisk    string
			storagePath    string
			attachmentUUID string
		)
		if upload != nil {
			validator, valInitErr := services.NewAttachmentValidator(maxBytes)
			if valInitErr != nil {
				return valInitErr
			}

			uploadedFile, openErr := upload.Open()
			if openErr != nil {
				return fmt.Errorf("store message: open upload: %w", openErr)
			}
			var valErr error
			validated, valErr = validator.ReadAndValidate(uploadedFile, upload.Name)
			_ = uploadedFile.Close()
			if valErr != nil {
				if errors.Is(valErr, services.ErrAttachmentTooLarge) {
					tooLargeErr = valErr
					return nil
				}
				if msg, ok := attachmentValidationMessage(valErr); ok {
					invalid.Add("attachment", msg)
					return nil
				}
				return valErr
			}

			var storageErr error
			storageDisk, mediaStorage, storageErr = resolveAttachmentStorage(r)
			if storageErr != nil {
				return storageErr
			}

			attachmentUUID = str.UUID7()
			var pathErr error
			storagePath, pathErr = services.BuildAttachmentStoragePath(activeTenantID, conv.ID, attachmentUUID, validated.MimeType)
			if pathErr != nil {
				return pathErr
			}
		}

		inb, inboxErr := model.Query[models.Inbox]().
			WhereEq("tenant_id", activeTenantID).
			WhereEq("id", conv.InboxID).
			WhereEq("is_active", true).
			WhereNull("deleted_at").
			First(txCtx)
		if inboxErr != nil {
			return inboxErr
		}

		contact, contactErr := model.Query[models.Contact]().
			WhereEq("tenant_id", activeTenantID).
			WhereEq("id", conv.ContactID).
			First(txCtx)
		if contactErr != nil {
			return contactErr
		}

		deliveryStatus := models.MessageDeliveryStatusPending
		if form.Direction == models.MessageDirectionInternalNote {
			deliveryStatus = models.MessageDeliveryStatusSent
		}

		metadata := stripReservedMetadata(form.ChannelMetadata)
		if metadata == nil {
			metadata = map[string]any{}
		}

		msg := models.Message{
			TenantID:        activeTenantID,
			UUID:            str.UUID7(),
			ConversationID:  conv.ID,
			Direction:       form.Direction,
			SenderType:      models.MessageSenderTypeAgent,
			SenderAgentID:   &agent.ID,
			Body:            body,
			DeliveryStatus:  deliveryStatus,
			ChannelMetadata: db.NewJSON(metadata),
		}
		if createErr := model.Create(txCtx, &msg); createErr != nil {
			return createErr
		}

		var (
			takeoverPlan *outboundTakeoverPlan
		)
		if form.Direction == models.MessageDirectionOutbound {
			var updateErr error
			takeoverPlan, updateErr = updateConversationForOutboundMessage(
				txCtx,
				activeTenantID,
				activeTenant.UUID,
				&conv,
				inb,
				contact,
				agent,
				msg,
			)
			if updateErr != nil {
				return updateErr
			}
		}

		var createdAtt *models.Attachment
		if upload != nil {
			if saveErr := mediaStorage.Save(txCtx, storagePath, bytes.NewReader(validated.Data)); saveErr != nil {
				return fmt.Errorf("store message: save attachment: %w", saveErr)
			}
			savedPath = storagePath
			// Clean up the disk file if the outer TenantContextTx transaction fails on COMMIT.
			r.AfterResponse(func() {
				if !committed && savedPath != "" && mediaStorage != nil {
					_ = mediaStorage.Delete(context.Background(), savedPath)
				}
			})

			att := models.Attachment{
				TenantID:         activeTenantID,
				UUID:             attachmentUUID,
				ConversationID:   conv.ID,
				MessageID:        msg.ID,
				StorageDisk:      storageDisk,
				StoragePath:      storagePath,
				OriginalFilename: validated.SanitizedName,
				MimeType:         validated.MimeType,
				SizeBytes:        validated.SizeBytes,
				Status:           models.AttachmentStatusReady,
			}
			if attErr := model.Create(txCtx, &att); attErr != nil {
				return attErr
			}
			createdAtt = &att
		}

		createdProp = buildCreatedMessageProp(msg, agent, createdAtt)

		if form.Direction == models.MessageDirectionOutbound {
			job := jobs.SendOutgoingMessageJob{
				TenantID:   activeTenantID,
				TenantUUID: activeTenant.UUID,
				MessageID:  msg.ID,
			}
			return services.AfterCommit(txCtx, func(afterCtx context.Context) error {
				committed = true
				if _, dispatchErr := queue.Dispatch(afterCtx, job); dispatchErr != nil {
					return dispatchErr
				}
				if takeoverPlan != nil {
					return publishOutboundTakeover(afterCtx, *takeoverPlan)
				}
				return nil
			})
		}

		var noteAttachments []models.Attachment
		if createdAtt != nil {
			noteAttachments = []models.Attachment{*createdAtt}
		}

		note := ws.NewInternalNote(activeTenant.UUID, conv.UUID, inb.UUID, msg, &agent, noteAttachments...)
		sentEvent := conversation.MessageSent{
			TenantUUID:               activeTenant.UUID,
			ConversationUUID:         conv.UUID,
			InboxUUID:                inb.UUID,
			ContactUUID:              contact.UUID,
			MessageUUID:              msg.UUID,
			Channel:                  inb.Channel,
			Direction:                msg.Direction,
			SenderType:               msg.SenderType,
			AgentUUID:                agent.UUID,
			AgentKind:                agent.Kind,
			DeliveryStatus:           msg.DeliveryStatus,
			Body:                     msg.Body,
			InteractionType:          conv.InteractionType,
			MessagingWindowExpiresAt: conv.MessagingWindowExpiresAt,
			Attachments:              conversation.NewAttachments(noteAttachments),
			CreatedAt:                msg.CreatedAt,
		}
		return services.AfterCommit(txCtx, func(afterCtx context.Context) error {
			committed = true
			if dispatchErr := event.Dispatch(afterCtx, sentEvent); dispatchErr != nil {
				return dispatchErr
			}
			return resolveBroadcaster().PublishInternalNote(afterCtx, note)
		})
	})
	if err != nil {
		if savedPath != "" && mediaStorage != nil {
			if delErr := mediaStorage.Delete(context.WithoutCancel(r), savedPath); delErr != nil {
				r.Report(delErr)
			}
			savedPath = ""
		}
		return web.Fail(err)
	}
	if unauthorized {
		return invalidateAndRedirect(r, user.ID)
	}
	if notFound {
		return web.Abort(http.StatusNotFound)
	}
	if forbidden {
		return web.JSON(map[string]any{
			"message": "An active human agent profile is required to send messages.",
		}).WithStatus(http.StatusForbidden)
	}
	if tooLargeErr != nil {
		return web.Fail(tooLargeErr)
	}
	if len(invalid) > 0 {
		return web.InvalidErrors(invalid)
	}

	if r.Header.Get("X-Inertia") != "" && !r.ExpectsJSON() {
		return redirectConversationShow(r, &conv)
	}

	return web.Created(createdProp)
}

func extractSingleAttachment(form StoreMessageInput) (*web.Upload, bool) {
	if form.Attachment != nil && len(form.Attachments) > 0 {
		return nil, false
	}
	if form.Attachment != nil {
		return form.Attachment, true
	}
	if len(form.Attachments) == 1 && form.Attachments[0] != nil {
		return form.Attachments[0], true
	}

	return nil, true
}

func attachmentValidationMessage(err error) (string, bool) {
	switch {
	case errors.Is(err, services.ErrEmptyAttachment):
		return "The attachment file must not be empty.", true
	case errors.Is(err, services.ErrDisguisedHTML):
		return "HTML or active markup attachments are not allowed.", true
	case errors.Is(err, services.ErrDisguisedExecutable):
		return "Executable attachments are not allowed.", true
	case errors.Is(err, services.ErrDisallowedAttachmentType):
		return "The attachment file type is not supported.", true
	default:
		return "", false
	}
}

func resolveMaxAttachmentBytes(ctx context.Context) (int64, error) {
	if mediaCfg := lookupMediaConfig(ctx); mediaCfg != nil && mediaCfg.MaxAttachmentBytes > 0 {
		return mediaCfg.MaxAttachmentBytes, nil
	}

	return services.MaxAttachmentBytes()
}

func resolveAttachmentStorage(ctx context.Context) (string, services.MediaStorage, error) {
	if mediaCfg := lookupMediaConfig(ctx); mediaCfg != nil {
		disk := strings.ToLower(strings.TrimSpace(mediaCfg.Disk))
		if disk == "" {
			disk = models.AttachmentStorageDiskLocal
		}
		if mediaCfg.Storage != nil {
			return disk, mediaCfg.Storage, nil
		}
		storage, err := mediaCfg.NewMediaStorage()
		if err != nil {
			return "", nil, err
		}
		return disk, storage, nil
	}

	storage, err := services.NewMediaStorage(models.AttachmentStorageDiskLocal, "")
	if err != nil {
		return "", nil, err
	}
	return models.AttachmentStorageDiskLocal, storage, nil
}

func lookupMediaConfig(ctx context.Context) (cfg *appconfig.Media) {
	if ctx == nil {
		return nil
	}

	defer func() {
		if recover() != nil {
			cfg = nil
		}
	}()

	return appconfig.MediaFrom(ctx)
}

func loadActiveHumanAgent(ctx context.Context, tenantID, userID int64) (models.Agent, bool, error) {
	agent, err := model.Query[models.Agent]().
		WhereEq("tenant_id", tenantID).
		WhereEq("user_id", userID).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return models.Agent{}, false, nil
		}
		return models.Agent{}, false, err
	}

	if !agent.IsActive || agent.Kind != models.AgentKindHuman {
		return models.Agent{}, false, nil
	}

	return agent, true, nil
}

type outboundTakeoverPlan struct {
	assignedEvent conversation.ConversationAssigned
	updatedEvent  conversation.ConversationUpdated
}

var outboundTakeoverUpdatedFields = []string{
	"ai_paused",
	"ai_paused_at",
	"ai_pause_reason",
	"assigned_agent_id",
	"unread_count",
	"last_message_at",
}

func updateConversationForOutboundMessage(
	ctx context.Context,
	tenantID int64,
	tenantUUID string,
	conv *models.Conversation,
	inb models.Inbox,
	contact models.Contact,
	humanAgent models.Agent,
	msg models.Message,
) (*outboundTakeoverPlan, error) {
	previousAgent, err := loadOptionalAgent(ctx, tenantID, conv.AssignedAgentID)
	if err != nil {
		return nil, err
	}

	isTakeover := previousAgent == nil || previousAgent.Kind != models.AgentKindHuman
	now := date.Now(ctx).UTC()
	updates := db.Values{
		"last_message_at": &msg.CreatedAt,
		"unread_count":    0,
		"updated_at":      now,
	}
	if isTakeover {
		updates["assigned_agent_id"] = humanAgent.ID
		updates["ai_paused"] = true
		if !conv.AIPaused || conv.AIPausedAt == nil {
			updates["ai_paused_at"] = &now
		}
		if conv.AIPauseReason == nil || strings.TrimSpace(*conv.AIPauseReason) == "" {
			pauseReason := humanTakeoverPauseReason
			updates["ai_pause_reason"] = &pauseReason
		}
	}

	if err := model.Update(ctx, conv, updates); err != nil {
		return nil, err
	}

	if !isTakeover {
		return nil, nil
	}

	updatedAt := resolvedUpdatedAt(conv, now)
	assignedEvent := conversation.ConversationAssigned{
		TenantUUID:       tenantUUID,
		ConversationUUID: conv.UUID,
		InboxUUID:        inb.UUID,
		AgentUUID:        humanAgent.UUID,
		AgentKind:        humanAgent.Kind,
		AssignedAt:       updatedAt,
	}
	if previousAgent != nil {
		assignedEvent.PreviousAgentUUID = previousAgent.UUID
		assignedEvent.PreviousAgentKind = previousAgent.Kind
	}

	updatedFields := make([]string, len(outboundTakeoverUpdatedFields))
	copy(updatedFields, outboundTakeoverUpdatedFields)

	updatedEvent := conversation.ConversationUpdated{
		TenantUUID:               tenantUUID,
		ConversationUUID:         conv.UUID,
		InboxUUID:                inb.UUID,
		ContactUUID:              contact.UUID,
		Status:                   conv.Status,
		InteractionType:          conv.InteractionType,
		MessagingWindowExpiresAt: conv.MessagingWindowExpiresAt,
		Subject:                  conv.Subject,
		AgentUUID:                humanAgent.UUID,
		AgentKind:                humanAgent.Kind,
		UnreadCount:              conv.UnreadCount,
		UpdatedFields:            updatedFields,
		UpdatedAt:                updatedAt,
	}

	return &outboundTakeoverPlan{
		assignedEvent: assignedEvent,
		updatedEvent:  updatedEvent,
	}, nil
}

func publishOutboundTakeover(ctx context.Context, plan outboundTakeoverPlan) error {
	broadcaster := resolveBroadcaster()

	if err := event.Dispatch(ctx, plan.assignedEvent); err != nil {
		return err
	}
	if err := broadcaster.PublishConversationAssigned(ctx, plan.assignedEvent); err != nil {
		return err
	}

	if err := event.Dispatch(ctx, plan.updatedEvent); err != nil {
		return err
	}
	if err := broadcaster.PublishConversationUpdated(ctx, plan.updatedEvent); err != nil {
		return err
	}

	return nil
}

func buildCreatedMessageProp(msg models.Message, agent models.Agent, att *models.Attachment) MessageProp {
	attachments := []AttachmentProp{}
	if att != nil {
		attachments = []AttachmentProp{{
			UUID:             att.UUID,
			OriginalFilename: att.OriginalFilename,
			MimeType:         att.MimeType,
			SizeBytes:        att.SizeBytes,
			ExternalMediaID:  att.ExternalMediaID,
			Status:           att.Status,
			CreatedAt:        att.CreatedAt,
			UpdatedAt:        att.UpdatedAt,
		}}
	}

	return MessageProp{
		UUID:       msg.UUID,
		Direction:  msg.Direction,
		SenderType: msg.SenderType,
		SenderAgent: &AgentProp{
			UUID:        agent.UUID,
			Kind:        agent.Kind,
			DisplayName: agent.DisplayName,
			IsActive:    agent.IsActive,
		},
		Body:              msg.Body,
		DeliveryStatus:    msg.DeliveryStatus,
		ExternalMessageID: msg.ExternalMessageID,
		ChannelMetadata:   normalizeMetadata(msg.ChannelMetadata.V),
		Attempts:          msg.Attempts,
		LastError:         sanitizeLastError(msg.LastError),
		Attachments:       attachments,
		CreatedAt:         msg.CreatedAt,
		UpdatedAt:         msg.UpdatedAt,
	}
}
