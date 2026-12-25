package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/conversation"
	"app/inbox"
	"app/models"
	"app/services"
	"app/ws"
)

const (
	maxLastErrorRunes             = 500
	defaultDeliveryErrorMsg       = "channel delivery failed"
	whatsAppWindowExpiredErrorMsg = "WhatsApp 24-hour messaging window has expired"
)

var (
	resolveChannelDriver     = inbox.Driver
	errWhatsAppWindowExpired = errors.New(whatsAppWindowExpiredErrorMsg)
)

var (
	urlUserInfoPattern    = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)([^/@\s]+@)`)
	authHeaderPattern     = regexp.MustCompile(`(?i)(authorization\s*[:=]\s*)(?:(?:bearer|basic|token)\s+)?([^\s,;]+)`)
	bearerBasicPattern    = regexp.MustCompile(`(?i)\b(bearer|basic)\s+([A-Za-z0-9._~+/=-]+)`)
	jsonSecretPattern     = regexp.MustCompile(`(?i)("(?:api[_-]?key|access[_-]?token|refresh[_-]?token|auth[_-]?token|verify[_-]?token|bot[_-]?token|client[_-]?secret|webhook[_-]?secret|encrypted[_-]?config|app[_-]?secret|signing[_-]?secret|smtp[_-]?pass(?:word)?|password|passwd|secret|token|credential|credentials|authorization|private[_-]?key)"\s*:\s*)"[^"]*"`)
	kvSecretPattern       = regexp.MustCompile(`(?i)\b((?:api[_-]?key|access[_-]?token|refresh[_-]?token|auth[_-]?token|verify[_-]?token|bot[_-]?token|client[_-]?secret|webhook[_-]?secret|encrypted[_-]?config|app[_-]?secret|signing[_-]?secret|smtp[_-]?pass(?:word)?|password|passwd|secret|token|credential|credentials|private[_-]?key)\s*[:=]\s*)("[^"]*"|'[^']*'|[^\s,&;)}\]]+)`)
	jsonInternalIDPattern = regexp.MustCompile(`(?i)("(?:tenant_id|inbox_id|conversation_id|message_id|contact_id|agent_id|sender_agent_id|user_id|attachment_id|storage_path)"\s*:\s*)(?:"[^"]*"|-?\d+)`)
	kvInternalIDPattern   = regexp.MustCompile(`(?i)\b((?:tenant_id|inbox_id|conversation_id|message_id|contact_id|agent_id|sender_agent_id|user_id|attachment_id|storage_path)\s*[:=]\s*)("[^"]*"|'[^']*'|[^\s,&;)}\]]+)`)
	storagePathPattern    = regexp.MustCompile(`(?i)\btenants/\d+/conversations/\d+/[^\s"']+`)
)

// SendOutgoingMessageJob claims a pending outbound message inside a tenant-only
// RLS transaction, invokes its ChannelDriver outside the transaction, persists
// the delivery result, and emits MessageSent and Reverb broadcasts after COMMIT.
type SendOutgoingMessageJob struct {
	TenantID   int64  `json:"tenant_id"`
	TenantUUID string `json:"tenant_uuid"`
	MessageID  int64  `json:"message_id"`
}

func (j SendOutgoingMessageJob) Handle(ctx context.Context) error {
	tenantUUID := strings.TrimSpace(j.TenantUUID)
	if j.TenantID <= 0 {
		return queue.Fail(errors.New("send outgoing message: tenant_id must be positive"))
	}
	if tenantUUID == "" {
		return queue.Fail(errors.New("send outgoing message: tenant_uuid is required"))
	}
	if j.MessageID <= 0 {
		return queue.Fail(errors.New("send outgoing message: message_id must be positive"))
	}

	callerInTx := db.InTransaction(ctx)

	claim, ok, err := j.claimPendingMessage(ctx)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}

	var (
		result  inbox.SendResult
		sendErr error
	)
	if isWhatsAppWindowExpired(claim.inbox, claim.msg, claim.conv, claim.claimedAt) {
		sendErr = errWhatsAppWindowExpired
	} else {
		var driver inbox.ChannelDriver
		driver, sendErr = resolveChannelDriver(claim.inbox.Channel)
		if sendErr == nil {
			result, sendErr = driver.Send(ctx, inbox.OutboundMessage{
				Inbox:        claim.inbox,
				Conversation: claim.conv,
				Message:      claim.msg,
				Contact:      claim.contact,
				Attachments:  buildOutboundAttachments(claim.attachments),
			})
		}
	}

	sent := buildMessageSentEvent(tenantUUID, claim, result, sendErr)

	var sanitizedErr string
	if sendErr != nil {
		if errors.Is(sendErr, errWhatsAppWindowExpired) {
			sanitizedErr = whatsAppWindowExpiredErrorMsg
		} else {
			sanitizedErr = sanitizeDeliveryError(ctx, sendErr, claim.inbox, collectClaimRedactions(claim)...)
		}
	}

	// If ctx was cancelled mid-send, still persist the failed status so the
	// claimed message is not left stuck in processing.
	persistCtx := ctx
	if sendErr != nil && ctx.Err() != nil {
		persistCtx = context.WithoutCancel(ctx)
	}

	err = (services.TenantContext{}).WithTenantOnlyTx(persistCtx, j.TenantID, func(txCtx context.Context) error {
		now := date.Now(txCtx)
		updates := db.Values{
			"delivery_status": sent.DeliveryStatus,
			"updated_at":      now,
		}
		if sendErr != nil {
			updates["last_error"] = sanitizedErr
		} else {
			updates["last_error"] = nil
			if extID := normalizeOptionalString(result.ExternalMessageID); extID != nil {
				updates["external_message_id"] = *extID
			}
			if len(result.ChannelMetadata) > 0 {
				updates["channel_metadata"] = db.NewJSON(mergeChannelMetadata(claim.msg.ChannelMetadata.V, result.ChannelMetadata))
			}
		}

		affected, updateErr := db.Table("messages").
			WhereEq("tenant_id", j.TenantID).
			WhereEq("id", claim.msg.ID).
			WhereEq("delivery_status", models.MessageDeliveryStatusProcessing).
			Update(txCtx, updates)
		if updateErr != nil {
			return fmt.Errorf("send outgoing message: update delivery status: %w", updateErr)
		}
		if affected == 0 {
			return queue.Fail(fmt.Errorf("send outgoing message: message %d is no longer processing", claim.msg.ID))
		}

		if sendErr == nil && len(claim.attachments) == 1 {
			if mediaID, ok := result.ChannelMetadata["whatsapp_media_id"].(string); ok {
				if trimmed := strings.TrimSpace(mediaID); trimmed != "" {
					if _, attErr := db.Table("attachments").
						WhereEq("tenant_id", j.TenantID).
						WhereEq("id", claim.attachments[0].ID).
						Update(txCtx, db.Values{
							"external_media_id": trimmed,
							"updated_at":        now,
						}); attErr != nil {
						return fmt.Errorf("send outgoing message: update attachment external_media_id: %w", attErr)
					}
					if len(sent.Attachments) == 1 {
						sent.Attachments[0].UpdatedAt = now
					}
				}
			}
		}

		if callerInTx {
			return services.AfterCommit(txCtx, func(afterCtx context.Context) error {
				return publishMessageSent(afterCtx, sent)
			})
		}

		return nil
	})
	if err != nil {
		return err
	}

	if !callerInTx {
		if pubErr := publishMessageSent(persistCtx, sent); pubErr != nil {
			if sendErr != nil {
				return errors.Join(queue.Fail(errors.New(sanitizedErr)), pubErr)
			}
			return pubErr
		}
	}

	if sendErr != nil {
		return queue.Fail(errors.New(sanitizedErr))
	}

	return nil
}

type outgoingClaim struct {
	msg         models.Message
	conv        models.Conversation
	inbox       models.Inbox
	contact     models.Contact
	agent       *models.Agent
	attachments []models.Attachment
	claimedAt   time.Time
}

func (j SendOutgoingMessageJob) claimPendingMessage(ctx context.Context) (outgoingClaim, bool, error) {
	var (
		claimed bool
		result  outgoingClaim
	)

	err := (services.TenantContext{}).WithTenantOnlyTx(ctx, j.TenantID, func(txCtx context.Context) error {
		now := date.Now(txCtx)
		var claimedID int64
		err := db.SelectOneInto(txCtx, &claimedID, `
			UPDATE messages
			SET delivery_status = ?,
			    attempts = attempts + 1,
			    updated_at = ?
			WHERE tenant_id = ?
			  AND id = ?
			  AND direction = ?
			  AND delivery_status = ?
			RETURNING id
		`,
			models.MessageDeliveryStatusProcessing,
			now,
			j.TenantID,
			j.MessageID,
			models.MessageDirectionOutbound,
			models.MessageDeliveryStatusPending,
		)
		if err != nil {
			if !db.IsNotFound(err) {
				return fmt.Errorf("send outgoing message: claim message: %w", err)
			}

			existing, findErr := model.Query[models.Message]().
				WhereEq("tenant_id", j.TenantID).
				WhereEq("id", j.MessageID).
				First(txCtx)
			if findErr != nil {
				if db.IsNotFound(findErr) {
					return queue.Fail(fmt.Errorf("send outgoing message: message %d not found in tenant %d", j.MessageID, j.TenantID))
				}
				return fmt.Errorf("send outgoing message: load message: %w", findErr)
			}
			if existing.Direction != models.MessageDirectionOutbound {
				return queue.Fail(fmt.Errorf("send outgoing message: message %d has non-outbound direction %q", j.MessageID, existing.Direction))
			}

			return nil
		}

		msg, err := model.Query[models.Message]().
			WhereEq("tenant_id", j.TenantID).
			WhereEq("id", claimedID).
			First(txCtx)
		if err != nil {
			return fmt.Errorf("send outgoing message: reload claimed message: %w", err)
		}

		conv, err := model.Query[models.Conversation]().
			WhereEq("tenant_id", j.TenantID).
			WhereEq("id", msg.ConversationID).
			First(txCtx)
		if err != nil {
			if db.IsNotFound(err) {
				return queue.Fail(fmt.Errorf("send outgoing message: conversation %d not found in tenant %d", msg.ConversationID, j.TenantID))
			}
			return fmt.Errorf("send outgoing message: load conversation: %w", err)
		}

		inb, err := model.Query[models.Inbox]().
			WhereEq("tenant_id", j.TenantID).
			WhereEq("id", conv.InboxID).
			WhereNull("deleted_at").
			First(txCtx)
		if err != nil {
			if db.IsNotFound(err) {
				return queue.Fail(fmt.Errorf("send outgoing message: inbox %d not found in tenant %d", conv.InboxID, j.TenantID))
			}
			return fmt.Errorf("send outgoing message: load inbox: %w", err)
		}

		contact, err := model.Query[models.Contact]().
			WhereEq("tenant_id", j.TenantID).
			WhereEq("id", conv.ContactID).
			First(txCtx)
		if err != nil {
			if db.IsNotFound(err) {
				return queue.Fail(fmt.Errorf("send outgoing message: contact %d not found in tenant %d", conv.ContactID, j.TenantID))
			}
			return fmt.Errorf("send outgoing message: load contact: %w", err)
		}

		var agent *models.Agent
		if msg.SenderAgentID != nil {
			loadedAgent, err := model.Query[models.Agent]().
				WhereEq("tenant_id", j.TenantID).
				WhereEq("id", *msg.SenderAgentID).
				First(txCtx)
			if err != nil {
				if db.IsNotFound(err) {
					return queue.Fail(fmt.Errorf("send outgoing message: sender agent %d not found in tenant %d", *msg.SenderAgentID, j.TenantID))
				}
				return fmt.Errorf("send outgoing message: load sender agent: %w", err)
			}
			agent = &loadedAgent
		}

		attachments, err := model.Query[models.Attachment]().
			WhereEq("tenant_id", j.TenantID).
			WhereEq("message_id", msg.ID).
			OrderBy("id").
			Get(txCtx)
		if err != nil {
			return fmt.Errorf("send outgoing message: load attachments: %w", err)
		}

		result = outgoingClaim{
			msg:         msg,
			conv:        conv,
			inbox:       inb,
			contact:     contact,
			agent:       agent,
			attachments: attachments,
			claimedAt:   now,
		}
		claimed = true
		return nil
	})
	if err != nil {
		return outgoingClaim{}, false, err
	}

	return result, claimed, nil
}

func buildMessageSentEvent(
	tenantUUID string,
	claim outgoingClaim,
	result inbox.SendResult,
	sendErr error,
) conversation.MessageSent {
	attachments := conversation.NewAttachments(claim.attachments)
	if sendErr == nil && len(attachments) == 1 {
		if mediaID, ok := result.ChannelMetadata["whatsapp_media_id"].(string); ok {
			if trimmed := strings.TrimSpace(mediaID); trimmed != "" {
				attachments[0].ExternalMediaID = &trimmed
			}
		}
	}

	ev := conversation.MessageSent{
		TenantUUID:               tenantUUID,
		ConversationUUID:         claim.conv.UUID,
		InboxUUID:                claim.inbox.UUID,
		ContactUUID:              claim.contact.UUID,
		MessageUUID:              claim.msg.UUID,
		Channel:                  claim.inbox.Channel,
		Direction:                claim.msg.Direction,
		SenderType:               claim.msg.SenderType,
		Body:                     claim.msg.Body,
		ExternalMessageID:        claim.msg.ExternalMessageID,
		InteractionType:          claim.conv.InteractionType,
		MessagingWindowExpiresAt: claim.conv.MessagingWindowExpiresAt,
		Attachments:              attachments,
		CreatedAt:                claim.msg.CreatedAt,
	}
	if claim.agent != nil {
		ev.AgentUUID = claim.agent.UUID
		ev.AgentKind = claim.agent.Kind
	}

	if sendErr != nil {
		ev.DeliveryStatus = models.MessageDeliveryStatusFailed
		return ev
	}

	ev.DeliveryStatus = models.MessageDeliveryStatusSent
	if extID := normalizeOptionalString(result.ExternalMessageID); extID != nil {
		ev.ExternalMessageID = extID
	}

	return ev
}

func publishMessageSent(ctx context.Context, sent conversation.MessageSent) error {
	if err := event.Dispatch(ctx, sent); err != nil {
		return err
	}

	return ws.PublishMessageSent(ctx, sent)
}

func buildOutboundAttachments(attachments []models.Attachment) []inbox.OutboundAttachment {
	if len(attachments) == 0 {
		return nil
	}

	out := make([]inbox.OutboundAttachment, 0, len(attachments))
	for _, att := range attachments {
		out = append(out, inbox.OutboundAttachment{
			UUID:             att.UUID,
			OriginalFilename: att.OriginalFilename,
			MimeType:         att.MimeType,
			SizeBytes:        att.SizeBytes,
			StorageDisk:      att.StorageDisk,
			StoragePath:      att.StoragePath,
			Status:           att.Status,
		})
	}

	return out
}

func mergeChannelMetadata(existing, incoming map[string]any) map[string]any {
	merged := make(map[string]any, len(existing)+len(incoming))
	for k, v := range existing {
		merged[k] = v
	}
	for k, v := range incoming {
		merged[k] = v
	}

	return merged
}

func isWhatsAppWindowExpired(inb models.Inbox, msg models.Message, conv models.Conversation, now time.Time) bool {
	if inb.Channel != models.InboxChannelWhatsApp {
		return false
	}
	if msg.Direction != models.MessageDirectionOutbound {
		return false
	}
	if conv.MessagingWindowExpiresAt == nil {
		return true
	}

	return !conv.MessagingWindowExpiresAt.After(now)
}

func collectClaimRedactions(claim outgoingClaim) []string {
	var redactions []string
	for _, att := range claim.attachments {
		if trimmed := strings.TrimSpace(att.StoragePath); trimmed != "" {
			redactions = append(redactions, trimmed)
		}
	}

	return redactions
}

func sanitizeDeliveryError(ctx context.Context, err error, inb models.Inbox, extraSecrets ...string) string {
	return sanitizeInboxError(ctx, err, inb, defaultDeliveryErrorMsg, extraSecrets...)
}

func sanitizeInboxError(ctx context.Context, err error, inb models.Inbox, fallback string, extraSecrets ...string) string {
	if err == nil {
		return ""
	}

	msg := err.Error()
	for _, secret := range collectInboxSecrets(ctx, inb, extraSecrets...) {
		msg = strings.ReplaceAll(msg, secret, "[REDACTED]")
	}

	msg = urlUserInfoPattern.ReplaceAllString(msg, "${1}[REDACTED]@")
	msg = authHeaderPattern.ReplaceAllString(msg, "${1}[REDACTED]")
	msg = bearerBasicPattern.ReplaceAllString(msg, "${1} [REDACTED]")
	msg = jsonSecretPattern.ReplaceAllString(msg, `${1}"[REDACTED]"`)
	msg = kvSecretPattern.ReplaceAllString(msg, "${1}[REDACTED]")
	msg = jsonInternalIDPattern.ReplaceAllString(msg, `${1}"[REDACTED]"`)
	msg = kvInternalIDPattern.ReplaceAllString(msg, "${1}[REDACTED]")
	msg = storagePathPattern.ReplaceAllString(msg, "[REDACTED]")

	msg = strings.Join(strings.Fields(msg), " ")
	if msg == "" {
		return fallback
	}

	if utf8.RuneCountInString(msg) <= maxLastErrorRunes {
		return msg
	}

	runes := []rune(msg)
	return string(runes[:maxLastErrorRunes-3]) + "..."
}

func collectInboxSecrets(ctx context.Context, inb models.Inbox, extraSecrets ...string) []string {
	seen := map[string]struct{}{}
	add := func(val string, minLen int) {
		if val == "" || len(val) < minLen {
			return
		}
		seen[val] = struct{}{}
	}

	add(inb.EncryptedConfig, 6)
	add(inb.WebhookSecret, 6)
	for _, extra := range extraSecrets {
		trimmed := strings.TrimSpace(extra)
		add(extra, 4)
		add(trimmed, 4)
	}

	if ctx != nil {
		if inb.WebhookSecret != "" {
			if secret, err := inbox.DecryptWebhookSecret(ctx, inb.WebhookSecret); err == nil {
				trimmed := strings.TrimSpace(secret)
				add(secret, 4)
				add(trimmed, 4)
			}
		}

		if inb.EncryptedConfig != "" {
			if cfg, err := inbox.DecryptConfig(ctx, inb.EncryptedConfig); err == nil && len(cfg) > 0 {
				collectConfigSecrets(cfg, "", add)
				if rawJSON, jsonErr := json.Marshal(cfg); jsonErr == nil {
					add(string(rawJSON), 6)
				}
			}
		}
	}

	secrets := make([]string, 0, len(seen))
	for s := range seen {
		secrets = append(secrets, s)
	}
	sort.Slice(secrets, func(i, j int) bool {
		if len(secrets[i]) != len(secrets[j]) {
			return len(secrets[i]) > len(secrets[j])
		}
		return secrets[i] < secrets[j]
	})

	return secrets
}

func collectConfigSecrets(value any, key string, add func(val string, minLen int)) {
	switch v := value.(type) {
	case map[string]any:
		for k, item := range v {
			collectConfigSecrets(item, k, add)
		}
	case inbox.Config:
		for k, item := range v {
			collectConfigSecrets(item, k, add)
		}
	case []any:
		for _, item := range v {
			collectConfigSecrets(item, key, add)
		}
	case string:
		trimmed := strings.TrimSpace(v)
		minLen := 4
		if isSensitiveConfigKey(key) {
			minLen = 3
		}
		add(v, minLen)
		add(trimmed, minLen)
	}
}

func isSensitiveConfigKey(key string) bool {
	lower := strings.ToLower(key)
	for _, token := range []string{
		"secret", "token", "key", "pass", "auth",
		"cred", "webhook", "bearer", "private", "cert", "sig",
	} {
		if strings.Contains(lower, token) {
			return true
		}
	}

	return false
}
