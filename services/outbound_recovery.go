package services

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/conversation"
	"app/models"
)

const (
	// DefaultOutboundRecoveryBatchSize bounds the number of stuck processing
	// outbound messages claimed per tenant transaction using FOR UPDATE SKIP LOCKED.
	DefaultOutboundRecoveryBatchSize = 100

	// OutboundProcessingTimeoutError is persisted on outbound messages that
	// exhaust OUTBOUND_MAX_RECOVERY_ATTEMPTS while stuck in processing.
	OutboundProcessingTimeoutError = "delivery failed: processing timeout exceeded"
)

// OutboundDispatchIntent describes a recovered pending outbound message
// returned for post-COMMIT SendOutgoingMessageJob dispatch.
type OutboundDispatchIntent struct {
	TenantID   int64
	TenantUUID string
	MessageID  int64
}

// ExhaustedOutboundMessage holds a committed failed outbound message payload
// returned for post-COMMIT .message.sent event dispatch and Reverb broadcast.
type ExhaustedOutboundMessage struct {
	MessageID   int64
	MessageUUID string
	MessageSent conversation.MessageSent
}

// RecoverOutboundInput configures bounded-batch stuck-outbound recovery for a
// single tenant.
type RecoverOutboundInput struct {
	TenantID            int64
	TenantUUID          string
	ProcessingTimeout   time.Duration
	MaxRecoveryAttempts int
	BatchSize           int
}

// RecoverOutboundResult holds all committed outbound recovery transitions for
// a tenant.
type RecoverOutboundResult struct {
	DispatchIntents []OutboundDispatchIntent
	Exhausted       []ExhaustedOutboundMessage
}

type claimedStuckOutboundMessage struct {
	ID                int64     `db:"id"`
	UUID              string    `db:"uuid"`
	ConversationID    int64     `db:"conversation_id"`
	Direction         string    `db:"direction"`
	SenderType        string    `db:"sender_type"`
	SenderAgentID     *int64    `db:"sender_agent_id"`
	Body              string    `db:"body"`
	DeliveryStatus    string    `db:"delivery_status"`
	ExternalMessageID *string   `db:"external_message_id"`
	Attempts          int64     `db:"attempts"`
	CreatedAt         time.Time `db:"created_at"`
}

type outboundRecoveryBatch struct {
	claimedCount    int
	dispatchIntents []OutboundDispatchIntent
	exhausted       []ExhaustedOutboundMessage
}

// RecoverStuckOutboundMessagesForTenant claims outbound messages stuck in
// processing beyond ProcessingTimeout for a single tenant in bounded batches
// using WithTenantOnlyTx and FOR UPDATE SKIP LOCKED. Messages with
// attempts < MaxRecoveryAttempts are reset to pending for re-dispatch; messages
// with attempts >= MaxRecoveryAttempts are failed with OutboundProcessingTimeoutError.
func RecoverStuckOutboundMessagesForTenant(ctx context.Context, input RecoverOutboundInput) (RecoverOutboundResult, error) {
	if ctx == nil {
		return RecoverOutboundResult{}, errors.New("outbound recovery: context is required")
	}
	if db.InTransaction(ctx) {
		return RecoverOutboundResult{}, errors.New("outbound recovery: must run outside an active transaction")
	}
	if input.TenantID <= 0 {
		return RecoverOutboundResult{}, errors.New("outbound recovery: tenant_id must be positive")
	}
	tenantUUID := strings.TrimSpace(input.TenantUUID)
	if tenantUUID == "" {
		return RecoverOutboundResult{}, errors.New("outbound recovery: tenant_uuid is required")
	}
	if input.ProcessingTimeout <= 0 {
		return RecoverOutboundResult{}, errors.New("outbound recovery: processing_timeout must be positive")
	}
	if input.MaxRecoveryAttempts < 1 {
		return RecoverOutboundResult{}, errors.New("outbound recovery: max_recovery_attempts must be >= 1")
	}

	batchSize := input.BatchSize
	if batchSize <= 0 {
		batchSize = DefaultOutboundRecoveryBatchSize
	}

	var result RecoverOutboundResult
	for {
		batch, err := recoverOutboundBatch(
			ctx,
			input.TenantID,
			tenantUUID,
			input.ProcessingTimeout,
			input.MaxRecoveryAttempts,
			batchSize,
		)
		if len(batch.dispatchIntents) > 0 {
			result.DispatchIntents = append(result.DispatchIntents, batch.dispatchIntents...)
		}
		if len(batch.exhausted) > 0 {
			result.Exhausted = append(result.Exhausted, batch.exhausted...)
		}
		if err != nil {
			return result, err
		}
		if batch.claimedCount < batchSize {
			break
		}
	}

	return result, nil
}

func recoverOutboundBatch(
	ctx context.Context,
	tenantID int64,
	tenantUUID string,
	processingTimeout time.Duration,
	maxRecoveryAttempts int,
	batchSize int,
) (outboundRecoveryBatch, error) {
	var batch outboundRecoveryBatch

	err := (TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		now := date.Now(txCtx).UTC()
		cutoff := now.Add(-processingTimeout)
		maxAttempts := int64(maxRecoveryAttempts)

		claimed, err := db.Select[claimedStuckOutboundMessage](txCtx, `
			WITH claimed AS (
				SELECT id
				FROM messages
				WHERE tenant_id = ?
				  AND direction = ?
				  AND delivery_status = ?
				  AND updated_at <= ?
				ORDER BY id ASC
				LIMIT ?
				FOR UPDATE SKIP LOCKED
			)
			UPDATE messages m
			SET delivery_status = CASE
					WHEN m.attempts < ? THEN ?
					ELSE ?
				END,
				last_error = CASE
					WHEN m.attempts < ? THEN m.last_error
					ELSE ?
				END,
				updated_at = ?
			FROM claimed
			WHERE m.tenant_id = ?
			  AND m.id = claimed.id
			RETURNING
				m.id,
				m.uuid::text AS uuid,
				m.conversation_id,
				m.direction,
				m.sender_type,
				m.sender_agent_id,
				m.body,
				m.delivery_status,
				m.external_message_id,
				m.attempts,
				m.created_at
		`,
			tenantID,
			models.MessageDirectionOutbound,
			models.MessageDeliveryStatusProcessing,
			cutoff,
			batchSize,
			maxAttempts,
			models.MessageDeliveryStatusPending,
			models.MessageDeliveryStatusFailed,
			maxAttempts,
			OutboundProcessingTimeoutError,
			now,
			tenantID,
		)
		if err != nil {
			return fmt.Errorf("outbound recovery: claim stuck messages for tenant %d: %w", tenantID, err)
		}

		batch.claimedCount = len(claimed)
		if len(claimed) == 0 {
			return nil
		}

		slices.SortFunc(claimed, func(a, b claimedStuckOutboundMessage) int {
			return cmp.Compare(a.ID, b.ID)
		})

		var exhaustedRows []claimedStuckOutboundMessage
		for _, row := range claimed {
			if row.DeliveryStatus == models.MessageDeliveryStatusPending {
				batch.dispatchIntents = append(batch.dispatchIntents, OutboundDispatchIntent{
					TenantID:   tenantID,
					TenantUUID: tenantUUID,
					MessageID:  row.ID,
				})
				continue
			}

			exhaustedRows = append(exhaustedRows, row)
		}

		if len(exhaustedRows) == 0 {
			return nil
		}

		convsByID, inboxesByID, contactsByID, agentsByID, attachmentsByMsgID, err := loadExhaustedOutboundContextMaps(txCtx, tenantID, exhaustedRows)
		if err != nil {
			return err
		}

		batch.exhausted = make([]ExhaustedOutboundMessage, 0, len(exhaustedRows))
		for _, row := range exhaustedRows {
			conv, ok := convsByID[row.ConversationID]
			if !ok {
				return fmt.Errorf("outbound recovery: conversation %d not found for message %d", row.ConversationID, row.ID)
			}
			inb, ok := inboxesByID[conv.InboxID]
			if !ok {
				return fmt.Errorf("outbound recovery: inbox %d not found for message %d", conv.InboxID, row.ID)
			}
			contact, ok := contactsByID[conv.ContactID]
			if !ok {
				return fmt.Errorf("outbound recovery: contact %d not found for message %d", conv.ContactID, row.ID)
			}

			ev := conversation.MessageSent{
				TenantUUID:               tenantUUID,
				ConversationUUID:         conv.UUID,
				InboxUUID:                inb.UUID,
				ContactUUID:              contact.UUID,
				MessageUUID:              row.UUID,
				Channel:                  inb.Channel,
				Direction:                row.Direction,
				SenderType:               row.SenderType,
				DeliveryStatus:           models.MessageDeliveryStatusFailed,
				Body:                     row.Body,
				ExternalMessageID:        row.ExternalMessageID,
				InteractionType:          conv.InteractionType,
				MessagingWindowExpiresAt: conv.MessagingWindowExpiresAt,
				Attachments:              conversation.NewAttachments(attachmentsByMsgID[row.ID]),
				CreatedAt:                row.CreatedAt,
			}
			if row.SenderAgentID != nil {
				if ag, found := agentsByID[*row.SenderAgentID]; found {
					ev.AgentUUID = ag.UUID
					ev.AgentKind = ag.Kind
				}
			}

			batch.exhausted = append(batch.exhausted, ExhaustedOutboundMessage{
				MessageID:   row.ID,
				MessageUUID: row.UUID,
				MessageSent: ev,
			})
		}

		return nil
	})
	if err != nil {
		return outboundRecoveryBatch{}, err
	}

	return batch, nil
}

func loadExhaustedOutboundContextMaps(
	ctx context.Context,
	tenantID int64,
	rows []claimedStuckOutboundMessage,
) (
	map[int64]models.Conversation,
	map[int64]models.Inbox,
	map[int64]models.Contact,
	map[int64]models.Agent,
	map[int64][]models.Attachment,
	error,
) {
	convIDs := make([]int64, 0, len(rows))
	messageIDs := make([]int64, 0, len(rows))
	agentIDs := make([]int64, 0, len(rows))

	seenConvs := make(map[int64]struct{}, len(rows))
	seenAgents := make(map[int64]struct{}, len(rows))

	for _, row := range rows {
		messageIDs = append(messageIDs, row.ID)
		if _, ok := seenConvs[row.ConversationID]; !ok {
			seenConvs[row.ConversationID] = struct{}{}
			convIDs = append(convIDs, row.ConversationID)
		}
		if row.SenderAgentID != nil {
			if _, ok := seenAgents[*row.SenderAgentID]; !ok {
				seenAgents[*row.SenderAgentID] = struct{}{}
				agentIDs = append(agentIDs, *row.SenderAgentID)
			}
		}
	}

	convs, err := model.Query[models.Conversation]().
		WhereEq("tenant_id", tenantID).
		WhereIn("id", convIDs).
		Get(ctx)
	if err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("outbound recovery: load conversations: %w", err)
	}
	convsByID := make(map[int64]models.Conversation, len(convs))
	inboxIDs := make([]int64, 0, len(convs))
	contactIDs := make([]int64, 0, len(convs))
	seenInboxes := make(map[int64]struct{}, len(convs))
	seenContacts := make(map[int64]struct{}, len(convs))
	for _, conv := range convs {
		convsByID[conv.ID] = conv
		if _, ok := seenInboxes[conv.InboxID]; !ok {
			seenInboxes[conv.InboxID] = struct{}{}
			inboxIDs = append(inboxIDs, conv.InboxID)
		}
		if _, ok := seenContacts[conv.ContactID]; !ok {
			seenContacts[conv.ContactID] = struct{}{}
			contactIDs = append(contactIDs, conv.ContactID)
		}
	}

	inboxesByID := make(map[int64]models.Inbox, len(inboxIDs))
	if len(inboxIDs) > 0 {
		inboxes, err := model.Query[models.Inbox]().
			WhereEq("tenant_id", tenantID).
			WhereIn("id", inboxIDs).
			Get(ctx)
		if err != nil {
			return nil, nil, nil, nil, nil, fmt.Errorf("outbound recovery: load inboxes: %w", err)
		}
		for _, inb := range inboxes {
			inboxesByID[inb.ID] = inb
		}
	}

	contactsByID := make(map[int64]models.Contact, len(contactIDs))
	if len(contactIDs) > 0 {
		contacts, err := model.Query[models.Contact]().
			WhereEq("tenant_id", tenantID).
			WhereIn("id", contactIDs).
			Get(ctx)
		if err != nil {
			return nil, nil, nil, nil, nil, fmt.Errorf("outbound recovery: load contacts: %w", err)
		}
		for _, contact := range contacts {
			contactsByID[contact.ID] = contact
		}
	}

	agentsByID := make(map[int64]models.Agent, len(agentIDs))
	if len(agentIDs) > 0 {
		agents, err := model.Query[models.Agent]().
			WhereEq("tenant_id", tenantID).
			WhereIn("id", agentIDs).
			Get(ctx)
		if err != nil {
			return nil, nil, nil, nil, nil, fmt.Errorf("outbound recovery: load agents: %w", err)
		}
		for _, ag := range agents {
			agentsByID[ag.ID] = ag
		}
	}

	attachments, err := model.Query[models.Attachment]().
		WhereEq("tenant_id", tenantID).
		WhereIn("message_id", messageIDs).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("outbound recovery: load attachments: %w", err)
	}
	attachmentsByMsgID := make(map[int64][]models.Attachment, len(rows))
	for _, att := range attachments {
		attachmentsByMsgID[att.MessageID] = append(attachmentsByMsgID[att.MessageID], att)
	}

	return convsByID, inboxesByID, contactsByID, agentsByID, attachmentsByMsgID, nil
}
