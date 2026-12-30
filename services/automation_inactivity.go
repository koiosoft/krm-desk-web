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
	"go.laravel.com/str"

	"app/conversation"
	"app/models"
)

const (
	// DefaultInactivityBatchSize bounds the number of stale open conversations
	// claimed per tenant transaction using FOR UPDATE SKIP LOCKED.
	DefaultInactivityBatchSize = 100

	// InactivityAbandonedNoteBody is recorded as a system internal_note when
	// inactivity automation transitions an open conversation to abandoned.
	InactivityAbandonedNoteBody = "Conversation closed as abandoned due to inactivity."
)

// WebhookTenant identifies an active tenant from the pre-RLS webhook_tenants
// index table.
type WebhookTenant struct {
	TenantID   int64  `db:"tenant_id"`
	TenantUUID string `db:"tenant_uuid"`
}

// ListActiveWebhookTenants returns active tenants ordered by tenant_id from
// webhook_tenants WHERE is_active = true.
func ListActiveWebhookTenants(ctx context.Context) ([]WebhookTenant, error) {
	if ctx == nil {
		return nil, errors.New("automation inactivity: context is required")
	}

	tenants, err := db.Select[WebhookTenant](ctx, `
		SELECT tenant_id, tenant_uuid::text AS tenant_uuid
		FROM webhook_tenants
		WHERE is_active = TRUE
		ORDER BY tenant_id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("automation inactivity: list active webhook tenants: %w", err)
	}

	return tenants, nil
}

// ClosedConversationInactivity holds the committed inactivity transition and
// system note payloads for post-COMMIT event dispatch and Reverb broadcast.
type ClosedConversationInactivity struct {
	TenantUUID          string
	InboxUUID           string
	ConversationUUID    string
	SystemNote          models.Message
	NoteEvent           conversation.MessageSent
	ConversationUpdated conversation.ConversationUpdated
}

// CloseAbandonedInput configures bounded-batch inactivity closure for a single
// tenant.
type CloseAbandonedInput struct {
	TenantID       int64
	TenantUUID     string
	AbandonedAfter time.Duration
	BatchSize      int
}

// CloseAbandonedResult holds all committed conversation closures for a tenant.
type CloseAbandonedResult struct {
	Closed []ClosedConversationInactivity
}

type claimedAbandonedConversation struct {
	ID                       int64      `db:"id"`
	UUID                     string     `db:"uuid"`
	InboxID                  int64      `db:"inbox_id"`
	ContactID                int64      `db:"contact_id"`
	AssignedAgentID          *int64     `db:"assigned_agent_id"`
	Status                   string     `db:"status"`
	InteractionType          string     `db:"interaction_type"`
	MessagingWindowExpiresAt *time.Time `db:"messaging_window_expires_at"`
	Subject                  *string    `db:"subject"`
	UnreadCount              int        `db:"unread_count"`
	UpdatedAt                time.Time  `db:"updated_at"`
}

// CloseAbandonedConversationsForTenant transitions stale open conversations for
// a single tenant in bounded batches using WithTenantOnlyTx and FOR UPDATE SKIP
// LOCKED, inserting a system internal_note in each tenant transaction.
func CloseAbandonedConversationsForTenant(ctx context.Context, input CloseAbandonedInput) (CloseAbandonedResult, error) {
	if ctx == nil {
		return CloseAbandonedResult{}, errors.New("automation inactivity: context is required")
	}
	if db.InTransaction(ctx) {
		return CloseAbandonedResult{}, errors.New("automation inactivity: must run outside an active transaction")
	}
	if input.TenantID <= 0 {
		return CloseAbandonedResult{}, errors.New("automation inactivity: tenant_id must be positive")
	}
	tenantUUID := strings.TrimSpace(input.TenantUUID)
	if tenantUUID == "" {
		return CloseAbandonedResult{}, errors.New("automation inactivity: tenant_uuid is required")
	}
	if input.AbandonedAfter <= 0 {
		return CloseAbandonedResult{}, errors.New("automation inactivity: abandoned_after must be positive")
	}

	batchSize := input.BatchSize
	if batchSize <= 0 {
		batchSize = DefaultInactivityBatchSize
	}

	var result CloseAbandonedResult
	for {
		batchClosed, err := closeAbandonedBatch(ctx, input.TenantID, tenantUUID, input.AbandonedAfter, batchSize)
		if len(batchClosed) > 0 {
			result.Closed = append(result.Closed, batchClosed...)
		}
		if err != nil {
			return result, err
		}
		if len(batchClosed) < batchSize {
			break
		}
	}

	return result, nil
}

func closeAbandonedBatch(
	ctx context.Context,
	tenantID int64,
	tenantUUID string,
	abandonedAfter time.Duration,
	batchSize int,
) ([]ClosedConversationInactivity, error) {
	var closed []ClosedConversationInactivity

	err := (TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		now := date.Now(txCtx).UTC()
		cutoff := now.Add(-abandonedAfter)

		claimed, err := db.Select[claimedAbandonedConversation](txCtx, `
			WITH claimed AS (
				SELECT id
				FROM conversations
				WHERE tenant_id = ?
				  AND status = ?
				  AND COALESCE(last_message_at, created_at) <= ?
				ORDER BY id ASC
				LIMIT ?
				FOR UPDATE SKIP LOCKED
			)
			UPDATE conversations c
			SET status = ?,
			    updated_at = ?
			FROM claimed
			WHERE c.tenant_id = ?
			  AND c.id = claimed.id
			RETURNING
				c.id,
				c.uuid::text AS uuid,
				c.inbox_id,
				c.contact_id,
				c.assigned_agent_id,
				c.status,
				c.interaction_type,
				c.messaging_window_expires_at,
				c.subject,
				c.unread_count,
				c.updated_at
		`,
			tenantID,
			models.ConversationStatusOpen,
			cutoff,
			batchSize,
			models.ConversationStatusAbandoned,
			now,
			tenantID,
		)
		if err != nil {
			return fmt.Errorf("automation inactivity: claim stale conversations for tenant %d: %w", tenantID, err)
		}
		if len(claimed) == 0 {
			return nil
		}

		slices.SortFunc(claimed, func(a, b claimedAbandonedConversation) int {
			return cmp.Compare(a.ID, b.ID)
		})

		inboxesByID, contactsByID, agentsByID, err := loadAbandonedContextMaps(txCtx, tenantID, claimed)
		if err != nil {
			return err
		}

		closed = make([]ClosedConversationInactivity, 0, len(claimed))
		for _, row := range claimed {
			inb, ok := inboxesByID[row.InboxID]
			if !ok {
				return fmt.Errorf("automation inactivity: inbox %d not found for conversation %d", row.InboxID, row.ID)
			}
			contact, ok := contactsByID[row.ContactID]
			if !ok {
				return fmt.Errorf("automation inactivity: contact %d not found for conversation %d", row.ContactID, row.ID)
			}

			var assignedAgent *models.Agent
			if row.AssignedAgentID != nil {
				if ag, found := agentsByID[*row.AssignedAgentID]; found {
					assignedAgent = &ag
				}
			}

			note := models.Message{
				TenantID:       tenantID,
				UUID:           str.UUID7(),
				ConversationID: row.ID,
				Direction:      models.MessageDirectionInternalNote,
				SenderType:     models.MessageSenderTypeSystem,
				SenderAgentID:  nil,
				Body:           InactivityAbandonedNoteBody,
				DeliveryStatus: models.MessageDeliveryStatusSent,
				ChannelMetadata: db.NewJSON(models.MergeSystemEventMetadata(
					map[string]any{
						"automation_event": "inactivity_abandoned",
						"previous_status":  models.ConversationStatusOpen,
					},
					models.SystemEventInactivityAbandoned,
					nil,
				)),
				CreatedAt: now,
				UpdatedAt: now,
			}
			if err := model.Create(txCtx, &note); err != nil {
				return fmt.Errorf("automation inactivity: create system note for conversation %d: %w", row.ID, err)
			}

			updatedAt := row.UpdatedAt
			if updatedAt.IsZero() {
				updatedAt = now
			}

			convUpdated := conversation.ConversationUpdated{
				TenantUUID:               tenantUUID,
				ConversationUUID:         row.UUID,
				InboxUUID:                inb.UUID,
				ContactUUID:              contact.UUID,
				Status:                   row.Status,
				PreviousStatus:           models.ConversationStatusOpen,
				InteractionType:          row.InteractionType,
				MessagingWindowExpiresAt: row.MessagingWindowExpiresAt,
				Subject:                  row.Subject,
				UnreadCount:              row.UnreadCount,
				UpdatedFields:            []string{"status"},
				UpdatedAt:                updatedAt,
			}
			if assignedAgent != nil {
				convUpdated.AgentUUID = assignedAgent.UUID
				convUpdated.AgentKind = assignedAgent.Kind
			}

			noteEvent := conversation.MessageSent{
				TenantUUID:               tenantUUID,
				ConversationUUID:         row.UUID,
				InboxUUID:                inb.UUID,
				ContactUUID:              contact.UUID,
				MessageUUID:              note.UUID,
				Channel:                  inb.Channel,
				Direction:                note.Direction,
				SenderType:               note.SenderType,
				DeliveryStatus:           note.DeliveryStatus,
				Body:                     note.Body,
				InteractionType:          row.InteractionType,
				MessagingWindowExpiresAt: row.MessagingWindowExpiresAt,
				CreatedAt:                note.CreatedAt,
			}

			closed = append(closed, ClosedConversationInactivity{
				TenantUUID:          tenantUUID,
				InboxUUID:           inb.UUID,
				ConversationUUID:    row.UUID,
				SystemNote:          note,
				NoteEvent:           noteEvent,
				ConversationUpdated: convUpdated,
			})
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return closed, nil
}

func loadAbandonedContextMaps(
	ctx context.Context,
	tenantID int64,
	rows []claimedAbandonedConversation,
) (map[int64]models.Inbox, map[int64]models.Contact, map[int64]models.Agent, error) {
	inboxIDs := make([]int64, 0, len(rows))
	contactIDs := make([]int64, 0, len(rows))
	agentIDs := make([]int64, 0, len(rows))

	seenInboxes := make(map[int64]struct{}, len(rows))
	seenContacts := make(map[int64]struct{}, len(rows))
	seenAgents := make(map[int64]struct{}, len(rows))

	for _, row := range rows {
		if _, ok := seenInboxes[row.InboxID]; !ok {
			seenInboxes[row.InboxID] = struct{}{}
			inboxIDs = append(inboxIDs, row.InboxID)
		}
		if _, ok := seenContacts[row.ContactID]; !ok {
			seenContacts[row.ContactID] = struct{}{}
			contactIDs = append(contactIDs, row.ContactID)
		}
		if row.AssignedAgentID != nil {
			if _, ok := seenAgents[*row.AssignedAgentID]; !ok {
				seenAgents[*row.AssignedAgentID] = struct{}{}
				agentIDs = append(agentIDs, *row.AssignedAgentID)
			}
		}
	}

	inboxes, err := model.Query[models.Inbox]().
		WhereEq("tenant_id", tenantID).
		WhereIn("id", inboxIDs).
		Get(ctx)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("automation inactivity: load inboxes: %w", err)
	}
	inboxesByID := make(map[int64]models.Inbox, len(inboxes))
	for _, inb := range inboxes {
		inboxesByID[inb.ID] = inb
	}

	contacts, err := model.Query[models.Contact]().
		WhereEq("tenant_id", tenantID).
		WhereIn("id", contactIDs).
		Get(ctx)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("automation inactivity: load contacts: %w", err)
	}
	contactsByID := make(map[int64]models.Contact, len(contacts))
	for _, contact := range contacts {
		contactsByID[contact.ID] = contact
	}

	agentsByID := make(map[int64]models.Agent, len(agentIDs))
	if len(agentIDs) > 0 {
		agents, err := model.Query[models.Agent]().
			WhereEq("tenant_id", tenantID).
			WhereIn("id", agentIDs).
			Get(ctx)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("automation inactivity: load agents: %w", err)
		}
		for _, ag := range agents {
			agentsByID[ag.ID] = ag
		}
	}

	return inboxesByID, contactsByID, agentsByID, nil
}
