package jobs

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/str"

	"app/conversation"
	"app/models"
	"app/services"
	"app/ws"
)

// ProcessIncomingMessageJob persists an inbound message inside a tenant-only
// RLS transaction, updates conversation state, and dispatches MessageReceived
// and Reverb broadcasts after COMMIT.
type ProcessIncomingMessageJob struct {
	TenantID          int64                 `json:"tenant_id"`
	TenantUUID        string                `json:"tenant_uuid"`
	InboxID           int64                 `json:"inbox_id,omitempty"`
	InboxUUID         string                `json:"inbox_uuid,omitempty"`
	ConversationID    int64                 `json:"conversation_id,omitempty"`
	ConversationUUID  string                `json:"conversation_uuid,omitempty"`
	ContactID         int64                 `json:"contact_id,omitempty"`
	ContactUUID       string                `json:"contact_uuid,omitempty"`
	Contact           services.ContactInput `json:"contact,omitzero"`
	ExternalThreadID  *string               `json:"external_thread_id,omitempty"`
	ExternalMessageID *string               `json:"external_message_id,omitempty"`
	Subject           *string               `json:"subject,omitempty"`
	Body              string                `json:"body"`
	ChannelMetadata   map[string]any        `json:"channel_metadata,omitempty"`
}

func (j ProcessIncomingMessageJob) Handle(ctx context.Context) error {
	tenantUUID := strings.TrimSpace(j.TenantUUID)
	inboxUUID := strings.TrimSpace(j.InboxUUID)
	convUUID := strings.TrimSpace(j.ConversationUUID)
	contactUUID := strings.TrimSpace(j.ContactUUID)
	extThreadID := normalizeOptionalString(j.ExternalThreadID)
	extMessageID := normalizeOptionalString(j.ExternalMessageID)
	subject := normalizeOptionalString(j.Subject)

	if j.TenantID <= 0 {
		return queue.Fail(errors.New("process incoming message: tenant_id must be positive"))
	}
	if tenantUUID == "" {
		return queue.Fail(errors.New("process incoming message: tenant_uuid is required"))
	}
	if j.InboxID <= 0 && inboxUUID == "" {
		return queue.Fail(errors.New("process incoming message: inbox_id or inbox_uuid is required"))
	}
	if strings.TrimSpace(j.Body) == "" {
		return queue.Fail(errors.New("process incoming message: body is required"))
	}

	callerInTx := db.InTransaction(ctx)
	var (
		inserted bool
		received conversation.MessageReceived
	)

	err := (services.TenantContext{}).WithTenantOnlyTx(ctx, j.TenantID, func(txCtx context.Context) error {
		inbox, err := resolveTenantInbox(txCtx, j.TenantID, j.InboxID, inboxUUID)
		if err != nil {
			return err
		}

		conv, contact, err := j.resolveConversationAndContact(txCtx, inbox, convUUID, contactUUID, extThreadID, subject)
		if err != nil {
			return err
		}

		now := date.Now(txCtx)
		msgUUID, createdAt, created, err := j.insertInboundMessage(txCtx, conv.ID, extMessageID, now)
		if err != nil {
			return err
		}
		if !created {
			return nil
		}

		updates := db.Values{"last_message_at": &now}
		if conv.Status == models.ConversationStatusAbandoned {
			updates["status"] = models.ConversationStatusOpen
		}
		if err := model.Update(txCtx, &conv, updates); err != nil {
			return fmt.Errorf("process incoming message: update conversation: %w", err)
		}

		received = conversation.MessageReceived{
			TenantUUID:        tenantUUID,
			ConversationUUID:  conv.UUID,
			InboxUUID:         inbox.UUID,
			ContactUUID:       contact.UUID,
			MessageUUID:       msgUUID,
			Channel:           inbox.Channel,
			Direction:         models.MessageDirectionInbound,
			SenderType:        models.MessageSenderTypeContact,
			Body:              j.Body,
			ExternalMessageID: extMessageID,
			CreatedAt:         createdAt,
		}
		inserted = true

		if callerInTx {
			return services.AfterCommit(txCtx, func(afterCtx context.Context) error {
				return publishMessageReceived(afterCtx, received)
			})
		}

		return nil
	})
	if err != nil {
		return err
	}
	if !inserted || callerInTx {
		return nil
	}

	return publishMessageReceived(ctx, received)
}

func (j ProcessIncomingMessageJob) resolveConversationAndContact(
	ctx context.Context,
	inbox models.Inbox,
	convUUID string,
	contactUUID string,
	extThreadID *string,
	subject *string,
) (models.Conversation, models.Contact, error) {
	if j.ConversationID > 0 || convUUID != "" {
		conv, err := resolveTenantConversation(ctx, j.TenantID, j.ConversationID, convUUID)
		if err != nil {
			return models.Conversation{}, models.Contact{}, err
		}
		if conv.InboxID != inbox.ID {
			return models.Conversation{}, models.Contact{}, queue.Fail(fmt.Errorf("process incoming message: conversation %d does not belong to inbox %d", conv.ID, inbox.ID))
		}

		contact, err := j.resolveContactForExistingConversation(ctx, conv.ContactID, contactUUID)
		if err != nil {
			return models.Conversation{}, models.Contact{}, err
		}

		return conv, contact, nil
	}

	contact, err := j.resolveOrCreateContact(ctx, contactUUID)
	if err != nil {
		return models.Conversation{}, models.Contact{}, err
	}

	conv, found, err := findReopenableConversation(ctx, j.TenantID, inbox.ID, contact.ID, extThreadID)
	if err != nil {
		return models.Conversation{}, models.Contact{}, err
	}
	if found {
		return conv, contact, nil
	}

	conv = models.Conversation{
		TenantID:         j.TenantID,
		UUID:             str.UUID7(),
		InboxID:          inbox.ID,
		ContactID:        contact.ID,
		Status:           models.ConversationStatusOpen,
		Subject:          subject,
		ExternalThreadID: extThreadID,
		ChannelMetadata:  db.NewJSON(map[string]any{}),
	}
	if err := model.Create(ctx, &conv); err != nil {
		return models.Conversation{}, models.Contact{}, fmt.Errorf("process incoming message: create conversation: %w", err)
	}

	return conv, contact, nil
}

func (j ProcessIncomingMessageJob) resolveContactForExistingConversation(ctx context.Context, expectedContactID int64, contactUUID string) (models.Contact, error) {
	if j.ContactID > 0 || contactUUID != "" {
		contact, err := resolveTenantContact(ctx, j.TenantID, j.ContactID, contactUUID)
		if err != nil {
			return models.Contact{}, err
		}
		if contact.ID != expectedContactID {
			return models.Contact{}, queue.Fail(fmt.Errorf("process incoming message: contact %d does not match conversation contact %d", contact.ID, expectedContactID))
		}
		return contact, nil
	}

	if hasContactInput(j.Contact) {
		contact, err := (services.ContactResolver{}).ResolveOrCreate(ctx, j.TenantID, j.Contact)
		if err != nil {
			return models.Contact{}, fmt.Errorf("process incoming message: resolve contact: %w", err)
		}
		if contact.ID != expectedContactID {
			return models.Contact{}, queue.Fail(fmt.Errorf("process incoming message: resolved contact %d does not match conversation contact %d", contact.ID, expectedContactID))
		}
		return contact, nil
	}

	return resolveTenantContact(ctx, j.TenantID, expectedContactID, "")
}

func (j ProcessIncomingMessageJob) resolveOrCreateContact(ctx context.Context, contactUUID string) (models.Contact, error) {
	if j.ContactID > 0 || contactUUID != "" {
		return resolveTenantContact(ctx, j.TenantID, j.ContactID, contactUUID)
	}
	if !hasContactInput(j.Contact) {
		return models.Contact{}, queue.Fail(errors.New("process incoming message: contact identifier or contact input is required"))
	}

	contact, err := (services.ContactResolver{}).ResolveOrCreate(ctx, j.TenantID, j.Contact)
	if err != nil {
		return models.Contact{}, fmt.Errorf("process incoming message: resolve contact: %w", err)
	}

	return contact, nil
}

func (j ProcessIncomingMessageJob) insertInboundMessage(
	ctx context.Context,
	conversationID int64,
	extMessageID *string,
	now time.Time,
) (string, time.Time, bool, error) {
	msgUUID := str.UUID7()
	metadata := j.ChannelMetadata
	if metadata == nil {
		metadata = map[string]any{}
	}

	if extMessageID != nil {
		var inserted struct {
			ID        int64     `db:"id"`
			UUID      string    `db:"uuid"`
			CreatedAt time.Time `db:"created_at"`
		}
		err := db.SelectOneInto(ctx, &inserted, `
			INSERT INTO messages (
				tenant_id, uuid, conversation_id, direction, sender_type, sender_agent_id,
				body, delivery_status, external_message_id, channel_metadata, attempts, created_at, updated_at
			)
			VALUES (?, ?, ?, ?, ?, NULL, ?, ?, ?, ?, 0, ?, ?)
			ON CONFLICT (tenant_id, conversation_id, external_message_id)
			WHERE external_message_id IS NOT NULL
			DO NOTHING
			RETURNING id, uuid, created_at
		`,
			j.TenantID,
			msgUUID,
			conversationID,
			models.MessageDirectionInbound,
			models.MessageSenderTypeContact,
			j.Body,
			models.MessageDeliveryStatusSent,
			*extMessageID,
			db.NewJSON(metadata),
			now,
			now,
		)
		if err != nil {
			if db.IsNotFound(err) {
				return "", time.Time{}, false, nil
			}
			return "", time.Time{}, false, fmt.Errorf("process incoming message: insert message: %w", err)
		}

		return inserted.UUID, inserted.CreatedAt, true, nil
	}

	msg := models.Message{
		TenantID:        j.TenantID,
		UUID:            msgUUID,
		ConversationID:  conversationID,
		Direction:       models.MessageDirectionInbound,
		SenderType:      models.MessageSenderTypeContact,
		SenderAgentID:   nil,
		Body:            j.Body,
		DeliveryStatus:  models.MessageDeliveryStatusSent,
		ChannelMetadata: db.NewJSON(metadata),
	}
	if err := model.Create(ctx, &msg); err != nil {
		return "", time.Time{}, false, fmt.Errorf("process incoming message: create message: %w", err)
	}

	return msg.UUID, msg.CreatedAt, true, nil
}

func resolveTenantInbox(ctx context.Context, tenantID, inboxID int64, inboxUUID string) (models.Inbox, error) {
	q := model.Query[models.Inbox]().
		WhereEq("tenant_id", tenantID).
		WhereNull("deleted_at")
	if inboxID > 0 {
		q = q.WhereEq("id", inboxID)
	}
	if inboxUUID != "" {
		q = q.WhereEq("uuid", inboxUUID)
	}

	inbox, err := q.First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return models.Inbox{}, queue.Fail(fmt.Errorf("process incoming message: inbox not found in tenant %d", tenantID))
		}
		return models.Inbox{}, fmt.Errorf("process incoming message: resolve inbox: %w", err)
	}

	return inbox, nil
}

func resolveTenantContact(ctx context.Context, tenantID, contactID int64, contactUUID string) (models.Contact, error) {
	q := model.Query[models.Contact]().WhereEq("tenant_id", tenantID)
	if contactID > 0 {
		q = q.WhereEq("id", contactID)
	}
	if contactUUID != "" {
		q = q.WhereEq("uuid", contactUUID)
	}

	contact, err := q.First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return models.Contact{}, queue.Fail(fmt.Errorf("process incoming message: contact not found in tenant %d", tenantID))
		}
		return models.Contact{}, fmt.Errorf("process incoming message: resolve contact: %w", err)
	}

	return contact, nil
}

func resolveTenantConversation(ctx context.Context, tenantID, conversationID int64, conversationUUID string) (models.Conversation, error) {
	q := model.Query[models.Conversation]().WhereEq("tenant_id", tenantID)
	if conversationID > 0 {
		q = q.WhereEq("id", conversationID)
	}
	if conversationUUID != "" {
		q = q.WhereEq("uuid", conversationUUID)
	}

	conv, err := q.First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return models.Conversation{}, queue.Fail(fmt.Errorf("process incoming message: conversation not found in tenant %d", tenantID))
		}
		return models.Conversation{}, fmt.Errorf("process incoming message: resolve conversation: %w", err)
	}

	return conv, nil
}

func findReopenableConversation(
	ctx context.Context,
	tenantID, inboxID, contactID int64,
	extThreadID *string,
) (models.Conversation, bool, error) {
	q := model.Query[models.Conversation]().
		WhereEq("tenant_id", tenantID).
		WhereEq("inbox_id", inboxID).
		WhereEq("contact_id", contactID).
		WhereIn("status", []string{models.ConversationStatusOpen, models.ConversationStatusAbandoned})
	if extThreadID != nil {
		q = q.WhereEq("external_thread_id", *extThreadID)
	}

	conv, err := q.OrderByDesc("id").First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return models.Conversation{}, false, nil
		}
		return models.Conversation{}, false, fmt.Errorf("process incoming message: find conversation: %w", err)
	}

	return conv, true, nil
}

func publishMessageReceived(ctx context.Context, received conversation.MessageReceived) error {
	if err := event.Dispatch(ctx, received); err != nil {
		return err
	}

	return ws.PublishMessageReceived(ctx, received)
}

func hasContactInput(input services.ContactInput) bool {
	return strings.TrimSpace(input.Name) != "" ||
		normalizeOptionalString(input.Email) != nil ||
		normalizeOptionalString(input.Phone) != nil
}

func normalizeOptionalString(val *string) *string {
	if val == nil {
		return nil
	}

	trimmed := strings.TrimSpace(*val)
	if trimmed == "" {
		return nil
	}

	return &trimmed
}
