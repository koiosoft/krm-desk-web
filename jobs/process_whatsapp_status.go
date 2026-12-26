package jobs

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/conversation"
	"app/models"
	"app/services"
)

// ProcessWhatsAppStatusJob applies an inbound WhatsApp delivery/read status
// update monotonically (sent < delivered < read) or marks delivery failed with
// sanitized last_error inside WithTenantOnlyTx, then emits safe broadcasts
// through AfterCommit.
type ProcessWhatsAppStatusJob struct {
	TenantID          int64          `json:"tenant_id"`
	TenantUUID        string         `json:"tenant_uuid"`
	InboxID           int64          `json:"inbox_id,omitempty"`
	InboxUUID         string         `json:"inbox_uuid,omitempty"`
	ExternalMessageID string         `json:"external_message_id"`
	Status            string         `json:"status"`
	RecipientID       string         `json:"recipient_id,omitempty"`
	Timestamp         string         `json:"timestamp,omitempty"`
	ErrorCode         int            `json:"error_code,omitempty"`
	ErrorMessage      *string        `json:"error_message,omitempty"`
	ChannelMetadata   map[string]any `json:"channel_metadata,omitempty"`
}

func (j ProcessWhatsAppStatusJob) Handle(ctx context.Context) error {
	tenantUUID := strings.TrimSpace(j.TenantUUID)
	inboxUUID := strings.TrimSpace(j.InboxUUID)
	extMsgID := strings.TrimSpace(j.ExternalMessageID)
	status := strings.ToLower(strings.TrimSpace(j.Status))

	if j.TenantID <= 0 {
		return queue.Fail(errors.New("process whatsapp status: tenant_id must be positive"))
	}
	if tenantUUID == "" {
		return queue.Fail(errors.New("process whatsapp status: tenant_uuid is required"))
	}
	if extMsgID == "" {
		return queue.Fail(errors.New("process whatsapp status: external_message_id is required"))
	}
	if status == "" {
		return queue.Fail(errors.New("process whatsapp status: status is required"))
	}
	if status != "failed" && whatsAppStatusRank(status) == 0 {
		return queue.Fail(fmt.Errorf("process whatsapp status: unsupported status %q", status))
	}

	return (services.TenantContext{}).WithTenantOnlyTx(ctx, j.TenantID, func(txCtx context.Context) error {
		msg, err := model.Query[models.Message]().
			WhereEq("tenant_id", j.TenantID).
			WhereEq("direction", models.MessageDirectionOutbound).
			WhereEq("external_message_id", extMsgID).
			WhereIn("conversation_id", inboxConversations(j.InboxID)).
			OrderByDesc("id").
			LockForUpdate().
			First(txCtx)
		if err != nil {
			if db.IsNotFound(err) {
				return nil
			}
			return fmt.Errorf("process whatsapp status: load message: %w", err)
		}
		if msg.Direction != models.MessageDirectionOutbound {
			return nil
		}

		currentStatus := currentWhatsAppStatus(msg.ChannelMetadata.V)
		if !shouldApplyWhatsAppStatus(currentStatus, msg.DeliveryStatus, status) {
			return nil
		}

		conv, err := model.Query[models.Conversation]().
			WhereEq("tenant_id", j.TenantID).
			WhereEq("id", msg.ConversationID).
			First(txCtx)
		if err != nil {
			if db.IsNotFound(err) {
				return queue.Fail(fmt.Errorf("process whatsapp status: conversation %d not found in tenant %d", msg.ConversationID, j.TenantID))
			}
			return fmt.Errorf("process whatsapp status: load conversation: %w", err)
		}
		if j.InboxID > 0 && conv.InboxID != j.InboxID {
			return nil
		}

		inb, err := model.Query[models.Inbox]().
			WhereEq("tenant_id", j.TenantID).
			WhereEq("id", conv.InboxID).
			First(txCtx)
		if err != nil {
			if db.IsNotFound(err) {
				return queue.Fail(fmt.Errorf("process whatsapp status: inbox %d not found in tenant %d", conv.InboxID, j.TenantID))
			}
			return fmt.Errorf("process whatsapp status: load inbox: %w", err)
		}
		if inboxUUID != "" && inb.UUID != inboxUUID {
			return nil
		}

		contact, err := model.Query[models.Contact]().
			WhereEq("tenant_id", j.TenantID).
			WhereEq("id", conv.ContactID).
			First(txCtx)
		if err != nil {
			if db.IsNotFound(err) {
				return queue.Fail(fmt.Errorf("process whatsapp status: contact %d not found in tenant %d", conv.ContactID, j.TenantID))
			}
			return fmt.Errorf("process whatsapp status: load contact: %w", err)
		}

		var agent *models.Agent
		if msg.SenderAgentID != nil {
			loadedAgent, err := model.Query[models.Agent]().
				WhereEq("tenant_id", j.TenantID).
				WhereEq("id", *msg.SenderAgentID).
				First(txCtx)
			if err != nil {
				if db.IsNotFound(err) {
					return queue.Fail(fmt.Errorf("process whatsapp status: sender agent %d not found in tenant %d", *msg.SenderAgentID, j.TenantID))
				}
				return fmt.Errorf("process whatsapp status: load sender agent: %w", err)
			}
			agent = &loadedAgent
		}

		now := date.Now(txCtx)
		metadata := mergeChannelMetadata(msg.ChannelMetadata.V, j.ChannelMetadata)
		metadata["whatsapp_status"] = status
		if trimmedTS := strings.TrimSpace(j.Timestamp); trimmedTS != "" {
			metadata["whatsapp_status_timestamp"] = trimmedTS
		}
		if trimmedRecipient := strings.TrimSpace(j.RecipientID); trimmedRecipient != "" {
			metadata["whatsapp_recipient_id"] = trimmedRecipient
		}
		if status == "failed" && j.ErrorCode != 0 {
			metadata["whatsapp_error_code"] = j.ErrorCode
		}

		updates := db.Values{
			"channel_metadata": db.NewJSON(metadata),
			"updated_at":       now,
		}

		deliveryStatus := msg.DeliveryStatus
		switch status {
		case "failed":
			deliveryStatus = models.MessageDeliveryStatusFailed
			updates["delivery_status"] = models.MessageDeliveryStatusFailed
			updates["last_error"] = sanitizeDeliveryError(txCtx, buildWhatsAppStatusError(j.ErrorMessage, j.ErrorCode), inb)
		case "sent", "delivered", "read":
			if msg.DeliveryStatus == models.MessageDeliveryStatusPending || msg.DeliveryStatus == models.MessageDeliveryStatusProcessing {
				deliveryStatus = models.MessageDeliveryStatusSent
				updates["delivery_status"] = models.MessageDeliveryStatusSent
				updates["last_error"] = nil
			}
		}

		if _, err := db.Table("messages").
			WhereEq("tenant_id", j.TenantID).
			WhereEq("id", msg.ID).
			Update(txCtx, updates); err != nil {
			return fmt.Errorf("process whatsapp status: update message: %w", err)
		}

		attachments, err := model.Query[models.Attachment]().
			WhereEq("tenant_id", j.TenantID).
			WhereEq("message_id", msg.ID).
			OrderBy("id").
			Get(txCtx)
		if err != nil {
			return fmt.Errorf("process whatsapp status: load attachments: %w", err)
		}

		sent := conversation.MessageSent{
			TenantUUID:               tenantUUID,
			ConversationUUID:         conv.UUID,
			InboxUUID:                inb.UUID,
			ContactUUID:              contact.UUID,
			MessageUUID:              msg.UUID,
			Channel:                  inb.Channel,
			Direction:                msg.Direction,
			SenderType:               msg.SenderType,
			DeliveryStatus:           deliveryStatus,
			Body:                     msg.Body,
			ExternalMessageID:        msg.ExternalMessageID,
			InteractionType:          conv.InteractionType,
			MessagingWindowExpiresAt: conv.MessagingWindowExpiresAt,
			Attachments:              conversation.NewAttachments(attachments),
			CreatedAt:                msg.CreatedAt,
		}
		if agent != nil {
			sent.AgentUUID = agent.UUID
			sent.AgentKind = agent.Kind
		}

		return services.AfterCommit(txCtx, func(afterCtx context.Context) error {
			return publishMessageSent(afterCtx, sent)
		})
	})
}

func currentWhatsAppStatus(metadata map[string]any) string {
	for _, key := range []string{"whatsapp_status", "wa_status"} {
		if val := stringFromMetadata(metadata, key); val != "" {
			return strings.ToLower(val)
		}
	}

	return ""
}

func whatsAppStatusRank(status string) int {
	switch status {
	case "sent":
		return 1
	case "delivered":
		return 2
	case "read":
		return 3
	default:
		return 0
	}
}

func shouldApplyWhatsAppStatus(currentWAStatus, currentDeliveryStatus, incomingStatus string) bool {
	if incomingStatus == "failed" {
		if currentDeliveryStatus == models.MessageDeliveryStatusFailed {
			return false
		}
		if currentWAStatus == "failed" {
			return false
		}
		if whatsAppStatusRank(currentWAStatus) >= whatsAppStatusRank("delivered") {
			return false
		}
		return true
	}

	if currentWAStatus == "failed" || currentDeliveryStatus == models.MessageDeliveryStatusFailed {
		return false
	}

	return whatsAppStatusRank(incomingStatus) > whatsAppStatusRank(currentWAStatus)
}

func inboxConversations(inboxID int64) *db.Query {
	q := db.Table("conversations").Select("id")
	if inboxID > 0 {
		q = q.WhereEq("inbox_id", inboxID)
	}

	return q
}
func buildWhatsAppStatusError(errMsg *string, errCode int) error {
	if normalized := normalizeOptionalString(errMsg); normalized != nil {
		if errCode != 0 && !strings.Contains(*normalized, strconv.Itoa(errCode)) {
			return fmt.Errorf("%s (code %d)", *normalized, errCode)
		}
		return errors.New(*normalized)
	}
	if errCode != 0 {
		return fmt.Errorf("whatsapp error %d", errCode)
	}

	return errors.New(defaultDeliveryErrorMsg)
}
