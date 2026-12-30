package jobs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	appconfig "app/config"
	"app/conversation"
	"app/inbox"
	"app/models"
	"app/services"
)

const defaultMediaDownloadErrorMsg = "whatsapp media download failed"

var overrideMediaStorage services.MediaStorage

type whatsAppMediaDownloader interface {
	DownloadMedia(ctx context.Context, inb models.Inbox, mediaID string) (inbox.WhatsAppMedia, error)
}

// DownloadWhatsAppMediaJob downloads, validates, and stores an inbound
// WhatsApp media attachment for a pending attachments row inside tenant-scoped
// RLS transactions and publishes safe status updates after COMMIT.
type DownloadWhatsAppMediaJob struct {
	TenantID        int64  `json:"tenant_id"`
	TenantUUID      string `json:"tenant_uuid"`
	AttachmentID    int64  `json:"attachment_id"`
	AttachmentUUID  string `json:"attachment_uuid,omitempty"`
	InboxID         int64  `json:"inbox_id"`
	InboxUUID       string `json:"inbox_uuid,omitempty"`
	ConversationID  int64  `json:"conversation_id,omitempty"`
	MessageID       int64  `json:"message_id,omitempty"`
	ExternalMediaID string `json:"external_media_id"`
}

func (j DownloadWhatsAppMediaJob) Handle(ctx context.Context) error {
	tenantUUID := strings.TrimSpace(j.TenantUUID)
	attachmentUUID := strings.TrimSpace(j.AttachmentUUID)
	inboxUUID := strings.TrimSpace(j.InboxUUID)
	extMediaID := strings.TrimSpace(j.ExternalMediaID)

	if j.TenantID <= 0 {
		return queue.Fail(errors.New("download whatsapp media: tenant_id must be positive"))
	}
	if tenantUUID == "" {
		return queue.Fail(errors.New("download whatsapp media: tenant_uuid is required"))
	}
	if j.AttachmentID <= 0 {
		return queue.Fail(errors.New("download whatsapp media: attachment_id must be positive"))
	}
	if j.InboxID <= 0 {
		return queue.Fail(errors.New("download whatsapp media: inbox_id must be positive"))
	}
	if extMediaID == "" {
		return queue.Fail(errors.New("download whatsapp media: external_media_id is required"))
	}

	target, shouldProcess, err := j.loadDownloadTarget(ctx, attachmentUUID, inboxUUID, extMediaID)
	if err != nil {
		return err
	}
	if !shouldProcess {
		return nil
	}

	var (
		stored      storedWhatsAppMedia
		downloadErr error
	)
	if target.preErr != nil {
		downloadErr = target.preErr
	} else {
		stored, downloadErr = downloadAndStoreWhatsAppMedia(ctx, j.TenantID, target, extMediaID)
	}

	var sanitizedErr string
	if downloadErr != nil {
		sanitizedErr = sanitizeInboxError(ctx, downloadErr, target.inbox, defaultMediaDownloadErrorMsg)
	}

	// Preserve failure persistence even when ctx timed out or was cancelled mid-download.
	persistCtx := ctx
	if downloadErr != nil && ctx.Err() != nil {
		persistCtx = context.WithoutCancel(ctx)
	}

	resolvedInboxUUID := strings.TrimSpace(target.inbox.UUID)
	if resolvedInboxUUID == "" {
		resolvedInboxUUID = inboxUUID
	}

	callerInTx := db.InTransaction(persistCtx)

	var (
		committed  bool
		updatedEv  *conversation.AttachmentUpdated
		aiTurnPlan *aiTurnDispatchPlan
	)

	err = (services.TenantContext{}).WithTenantOnlyTx(persistCtx, j.TenantID, func(txCtx context.Context) error {
		now := date.Now(txCtx)
		var (
			affected  int64
			updateErr error
			status    string
			mimeType  string
			sizeBytes int64
		)

		if downloadErr != nil {
			status = models.AttachmentStatusFailed
			mimeType = target.att.MimeType
			sizeBytes = target.att.SizeBytes
			affected, updateErr = db.Table("attachments").
				WhereEq("tenant_id", j.TenantID).
				WhereEq("id", target.att.ID).
				WhereEq("status", models.AttachmentStatusPending).
				Update(txCtx, db.Values{
					"status":     models.AttachmentStatusFailed,
					"last_error": sanitizedErr,
					"updated_at": now,
				})
			if updateErr != nil {
				return fmt.Errorf("download whatsapp media: mark attachment failed: %w", updateErr)
			}
			if affected == 0 {
				return nil
			}
		} else {
			status = models.AttachmentStatusReady
			mimeType = stored.mimeType
			sizeBytes = stored.sizeBytes
			affected, updateErr = db.Table("attachments").
				WhereEq("tenant_id", j.TenantID).
				WhereEq("id", target.att.ID).
				WhereEq("status", models.AttachmentStatusPending).
				Update(txCtx, db.Values{
					"storage_disk": stored.disk,
					"storage_path": stored.path,
					"mime_type":    stored.mimeType,
					"size_bytes":   stored.sizeBytes,
					"status":       models.AttachmentStatusReady,
					"last_error":   nil,
					"updated_at":   now,
				})
			if updateErr != nil {
				return fmt.Errorf("download whatsapp media: mark attachment ready: %w", updateErr)
			}
			if affected == 0 {
				// Lost the attachment update race: another download already claimed this
				// pending row, so remove the file just written to avoid an orphan.
				if stored.storage != nil && stored.path != "" {
					_ = stored.storage.Delete(context.WithoutCancel(ctx), stored.path)
				}

				return nil
			}
		}

		if resolvedInboxUUID != "" {
			ev := conversation.AttachmentUpdated{
				TenantUUID:       tenantUUID,
				ConversationUUID: target.conv.UUID,
				InboxUUID:        resolvedInboxUUID,
				MessageUUID:      target.msg.UUID,
				AttachmentUUID:   target.att.UUID,
				OriginalFilename: target.att.OriginalFilename,
				MimeType:         mimeType,
				SizeBytes:        sizeBytes,
				ExternalMediaID:  target.att.ExternalMediaID,
				Status:           status,
				UpdatedAt:        now,
			}
			updatedEv = &ev
		}

		plan, aiErr := resolveDownloadAITurnPlan(txCtx, j.TenantID, tenantUUID, target)
		if aiErr != nil {
			return aiErr
		}
		aiTurnPlan = plan
		committed = true

		if callerInTx {
			return services.AfterCommit(txCtx, func(afterCtx context.Context) error {
				return dispatchDownloadPostCommit(afterCtx, j.AttachmentID, updatedEv, aiTurnPlan)
			})
		}

		return nil
	})
	if err != nil {
		if downloadErr == nil && stored.storage != nil && stored.path != "" {
			_ = stored.storage.Delete(context.WithoutCancel(ctx), stored.path)
		}
		return err
	}

	if committed && !callerInTx {
		if dispatchErr := dispatchDownloadPostCommit(persistCtx, j.AttachmentID, updatedEv, aiTurnPlan); dispatchErr != nil {
			return dispatchErr
		}
	}

	if downloadErr != nil {
		return queue.Fail(errors.New(sanitizedErr))
	}

	return nil
}

func resolveDownloadAITurnPlan(
	txCtx context.Context,
	tenantID int64,
	tenantUUID string,
	target downloadTarget,
) (*aiTurnDispatchPlan, error) {
	aiCfg, eligible, err := services.ResolveEligibleAITurnConfig(txCtx, tenantID, target.conv.ID)
	if err != nil {
		return nil, err
	}
	if !eligible {
		return nil, nil
	}
	if aiCfg.EffectiveMediaPolicy != models.AIProfileMediaPolicyAnalyzeWithAI || !aiCfg.PrimaryModel.SupportsVision {
		return nil, nil
	}

	triggerMessageID, inCurrentTurn, err := resolveCurrentTurnTriggerMessageID(txCtx, tenantID, target.conv.ID, target.msg)
	if err != nil {
		return nil, err
	}
	if !inCurrentTurn {
		return nil, nil
	}

	return &aiTurnDispatchPlan{
		input: services.AITurnDispatchInput{
			TenantID:         tenantID,
			TenantUUID:       tenantUUID,
			ConversationID:   target.conv.ID,
			ConversationUUID: target.conv.UUID,
			TriggerMessageID: triggerMessageID,
		},
		cfg: aiCfg,
	}, nil
}

func resolveCurrentTurnTriggerMessageID(
	txCtx context.Context,
	tenantID int64,
	conversationID int64,
	attachmentMsg models.Message,
) (int64, bool, error) {
	hasNewerOutbound, err := db.SelectOne[bool](txCtx, `
		SELECT EXISTS (
			SELECT 1
			FROM messages
			WHERE tenant_id = ?
			  AND conversation_id = ?
			  AND direction = ?
			  AND (id > ? OR created_at > ?)
		)
	`, tenantID, conversationID, models.MessageDirectionOutbound, attachmentMsg.ID, attachmentMsg.CreatedAt)
	if err != nil {
		return 0, false, fmt.Errorf("download whatsapp media: check newer outbound messages: %w", err)
	}
	if hasNewerOutbound {
		return 0, false, nil
	}

	latestInbound, err := model.Query[models.Message]().
		WhereEq("tenant_id", tenantID).
		WhereEq("conversation_id", conversationID).
		WhereEq("direction", models.MessageDirectionInbound).
		OrderByDesc("created_at").
		OrderByDesc("id").
		First(txCtx)
	if err != nil {
		if db.IsNotFound(err) {
			return attachmentMsg.ID, true, nil
		}
		return 0, false, fmt.Errorf("download whatsapp media: load latest inbound message: %w", err)
	}

	if latestInbound.ID > 0 {
		return latestInbound.ID, true, nil
	}

	return attachmentMsg.ID, true, nil
}

func dispatchDownloadPostCommit(
	ctx context.Context,
	attachmentID int64,
	updated *conversation.AttachmentUpdated,
	aiTurnPlan *aiTurnDispatchPlan,
) error {
	if updated != nil {
		if err := publishAttachmentUpdated(ctx, *updated); err != nil {
			return err
		}
	}

	if aiTurnPlan != nil {
		if _, err := services.DispatchAITurn(ctx, aiTurnPlan.input, aiTurnPlan.cfg, buildMediaReenqueueProcessAITurnJob(attachmentID)); err != nil {
			return err
		}
	}

	return nil
}

func buildMediaReenqueueProcessAITurnJob(attachmentID int64) services.AITurnJobBuilder {
	return func(payload services.AITurnJobPayload) any {
		return ProcessAITurnJob{
			TenantID:          payload.TenantID,
			TenantUUID:        payload.TenantUUID,
			ConversationID:    payload.ConversationID,
			ConversationUUID:  payload.ConversationUUID,
			TriggerMessageID:  payload.TriggerMessageID,
			EnqueuedAt:        payload.EnqueuedAt,
			MediaAttachmentID: attachmentID,
		}
	}
}

type downloadTarget struct {
	att    models.Attachment
	conv   models.Conversation
	msg    models.Message
	inbox  models.Inbox
	preErr error
}

type storedWhatsAppMedia struct {
	disk      string
	path      string
	mimeType  string
	sizeBytes int64
	storage   services.MediaStorage
}

func (j DownloadWhatsAppMediaJob) loadDownloadTarget(
	ctx context.Context,
	attachmentUUID string,
	inboxUUID string,
	extMediaID string,
) (downloadTarget, bool, error) {
	var (
		target        downloadTarget
		shouldProcess bool
	)

	err := (services.TenantContext{}).WithTenantOnlyTx(ctx, j.TenantID, func(txCtx context.Context) error {
		att, err := model.Query[models.Attachment]().
			WhereEq("tenant_id", j.TenantID).
			WhereEq("id", j.AttachmentID).
			First(txCtx)
		if err != nil {
			if db.IsNotFound(err) {
				return queue.Fail(fmt.Errorf("download whatsapp media: attachment %d not found in tenant %d", j.AttachmentID, j.TenantID))
			}
			return fmt.Errorf("download whatsapp media: load attachment: %w", err)
		}

		if attachmentUUID != "" && att.UUID != attachmentUUID {
			return queue.Fail(fmt.Errorf("download whatsapp media: attachment %d uuid mismatch", j.AttachmentID))
		}
		if j.ConversationID > 0 && att.ConversationID != j.ConversationID {
			return queue.Fail(fmt.Errorf("download whatsapp media: attachment %d conversation mismatch", j.AttachmentID))
		}
		if j.MessageID > 0 && att.MessageID != j.MessageID {
			return queue.Fail(fmt.Errorf("download whatsapp media: attachment %d message mismatch", j.AttachmentID))
		}
		if att.ExternalMediaID != nil && strings.TrimSpace(*att.ExternalMediaID) != "" && strings.TrimSpace(*att.ExternalMediaID) != extMediaID {
			return queue.Fail(fmt.Errorf("download whatsapp media: attachment %d external_media_id mismatch", j.AttachmentID))
		}
		if att.Status != models.AttachmentStatusPending {
			return nil
		}

		conv, err := model.Query[models.Conversation]().
			WhereEq("tenant_id", j.TenantID).
			WhereEq("id", att.ConversationID).
			First(txCtx)
		if err != nil {
			if db.IsNotFound(err) {
				return queue.Fail(fmt.Errorf("download whatsapp media: conversation %d not found in tenant %d", att.ConversationID, j.TenantID))
			}
			return fmt.Errorf("download whatsapp media: load conversation: %w", err)
		}
		if conv.InboxID != j.InboxID {
			return queue.Fail(fmt.Errorf("download whatsapp media: conversation %d does not belong to inbox %d", conv.ID, j.InboxID))
		}

		msg, err := model.Query[models.Message]().
			WhereEq("tenant_id", j.TenantID).
			WhereEq("id", att.MessageID).
			First(txCtx)
		if err != nil {
			if db.IsNotFound(err) {
				return queue.Fail(fmt.Errorf("download whatsapp media: message %d not found in tenant %d", att.MessageID, j.TenantID))
			}
			return fmt.Errorf("download whatsapp media: load message: %w", err)
		}

		target = downloadTarget{
			att:  att,
			conv: conv,
			msg:  msg,
		}
		shouldProcess = true

		inb, err := model.Query[models.Inbox]().
			WhereEq("tenant_id", j.TenantID).
			WhereEq("id", j.InboxID).
			WhereNull("deleted_at").
			First(txCtx)
		if err != nil {
			if db.IsNotFound(err) {
				target.preErr = fmt.Errorf("download whatsapp media: inbox %d not found in tenant %d", j.InboxID, j.TenantID)
				return nil
			}
			return fmt.Errorf("download whatsapp media: load inbox: %w", err)
		}

		target.inbox = inb
		if inboxUUID != "" && inb.UUID != inboxUUID {
			target.preErr = fmt.Errorf("download whatsapp media: inbox %d uuid mismatch", j.InboxID)
			return nil
		}
		if inb.Channel != models.InboxChannelWhatsApp {
			target.preErr = fmt.Errorf("download whatsapp media: inbox %d has unsupported channel %q", inb.ID, inb.Channel)
			return nil
		}

		return nil
	})
	if err != nil {
		return downloadTarget{}, false, err
	}

	return target, shouldProcess, nil
}

func downloadAndStoreWhatsAppMedia(
	ctx context.Context,
	tenantID int64,
	target downloadTarget,
	extMediaID string,
) (storedWhatsAppMedia, error) {
	driver, err := resolveChannelDriver(target.inbox.Channel)
	if err != nil {
		return storedWhatsAppMedia{}, err
	}

	downloader, ok := driver.(whatsAppMediaDownloader)
	if !ok {
		return storedWhatsAppMedia{}, fmt.Errorf("download whatsapp media: driver %T does not support media download", driver)
	}

	media, err := downloader.DownloadMedia(ctx, target.inbox, extMediaID)
	if err != nil {
		return storedWhatsAppMedia{}, err
	}

	maxBytes, err := resolveMaxAttachmentBytesForJob(ctx)
	if err != nil {
		return storedWhatsAppMedia{}, err
	}

	validator, err := services.NewAttachmentValidator(maxBytes)
	if err != nil {
		return storedWhatsAppMedia{}, err
	}

	detectedMIME, err := validator.ValidateBytes(media.Data)
	if err != nil {
		return storedWhatsAppMedia{}, err
	}

	storagePath, err := services.BuildAttachmentStoragePath(tenantID, target.att.ConversationID, target.att.UUID, detectedMIME)
	if err != nil {
		return storedWhatsAppMedia{}, err
	}

	storageDisk, storage, err := resolveAttachmentStorage(ctx)
	if err != nil {
		return storedWhatsAppMedia{}, err
	}

	if err := storage.Save(ctx, storagePath, bytes.NewReader(media.Data)); err != nil {
		return storedWhatsAppMedia{}, fmt.Errorf("download whatsapp media: save attachment: %w", err)
	}

	return storedWhatsAppMedia{
		disk:      storageDisk,
		path:      storagePath,
		mimeType:  detectedMIME,
		sizeBytes: int64(len(media.Data)),
		storage:   storage,
	}, nil
}

func resolveAttachmentStorage(ctx context.Context) (string, services.MediaStorage, error) {
	if overrideMediaStorage != nil {
		disk := models.AttachmentStorageDiskLocal
		if mediaCfg := lookupMediaConfig(ctx); mediaCfg != nil {
			if trimmed := strings.ToLower(strings.TrimSpace(mediaCfg.Disk)); trimmed != "" {
				disk = trimmed
			}
		}
		return disk, overrideMediaStorage, nil
	}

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

func resolveMaxAttachmentBytesForJob(ctx context.Context) (int64, error) {
	if mediaCfg := lookupMediaConfig(ctx); mediaCfg != nil && mediaCfg.MaxAttachmentBytes > 0 {
		return mediaCfg.MaxAttachmentBytes, nil
	}

	return services.MaxAttachmentBytes()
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
