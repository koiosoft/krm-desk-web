package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"strconv"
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

const whatsAppMessagingWindowDuration = 24 * time.Hour

// ProcessIncomingMessageJob persists an inbound message inside a tenant-only
// RLS transaction, updates conversation state, atomically records pending
// inbound media attachments, and dispatches downstream jobs and broadcasts
// after COMMIT. Deduplication guarantees idempotency only when external_message_id
// (also called wamid) is present; without it, each delivery creates a new message.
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
	EventTime         *time.Time            `json:"event_time,omitempty"`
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
	attachment, hasAttachment := parseInboundAttachment(j.ChannelMetadata)

	body := j.Body
	if strings.TrimSpace(body) == "" {
		if !hasAttachment {
			return queue.Fail(errors.New("process incoming message: body is required"))
		}
		body = ""
	}

	if j.TenantID <= 0 {
		return queue.Fail(errors.New("process incoming message: tenant_id must be positive"))
	}
	if tenantUUID == "" {
		return queue.Fail(errors.New("process incoming message: tenant_uuid is required"))
	}
	if j.InboxID <= 0 && inboxUUID == "" {
		return queue.Fail(errors.New("process incoming message: inbox_id or inbox_uuid is required"))
	}

	callerInTx := db.InTransaction(ctx)

	var (
		committed          bool
		downloadJob        *DownloadWhatsAppMediaJob
		received           conversation.MessageReceived
		bouncePlan         *incomingReopenBouncePlan
		rejectionMessageID int64
		aiTurnPlan         *aiTurnDispatchPlan
	)

	err := (services.TenantContext{}).WithTenantOnlyTx(ctx, j.TenantID, func(txCtx context.Context) error {
		inbox, err := resolveTenantInbox(txCtx, j.TenantID, j.InboxID, inboxUUID)
		if err != nil {
			return err
		}

		isWhatsAppAttachment := hasAttachment && inbox.Channel == models.InboxChannelWhatsApp
		if strings.TrimSpace(body) == "" && !isWhatsAppAttachment {
			return queue.Fail(errors.New("process incoming message: body is required"))
		}

		if extMessageID != nil {
			exists, err := lockAndCheckInboundMessageExists(txCtx, j.TenantID, inbox.ID, *extMessageID)
			if err != nil {
				return err
			}
			if exists {
				return nil
			}
		}

		conv, contact, err := j.resolveConversationAndContact(txCtx, inbox, convUUID, contactUUID, extThreadID, subject)
		if err != nil {
			return err
		}

		conv, err = lockAndReloadConversation(txCtx, j.TenantID, conv.ID)
		if err != nil {
			return err
		}

		now := date.Now(txCtx)
		eventTime := resolveInboundEventTime(j, now)

		msgID, msgUUID, createdAt, created, err := j.insertInboundMessage(txCtx, conv.ID, body, extMessageID, now)
		if err != nil {
			return err
		}
		if !created {
			return nil
		}

		isTerminalReopen := conv.Status == models.ConversationStatusAbandoned ||
			conv.Status == models.ConversationStatusResolved

		var (
			previousAssignedAgent *models.Agent
			nextAssignedAgent     *models.Agent
			nextAssignedAgentID   *int64
		)
		if isTerminalReopen {
			if conv.AssignedAgentID != nil {
				prevAgent, agentErr := model.Query[models.Agent]().
					WhereEq("tenant_id", j.TenantID).
					WhereEq("id", *conv.AssignedAgentID).
					First(txCtx)
				if agentErr != nil && !db.IsNotFound(agentErr) {
					return fmt.Errorf("process incoming message: load previous assigned agent: %w", agentErr)
				}
				if agentErr == nil {
					previousAssignedAgent = &prevAgent
				}
			}

			if inbox.DefaultAIAgentID != nil {
				aiAgent, agentErr := inbox.DefaultAIAgentQuery().
					WhereEq("kind", models.AgentKindAI).
					WhereEq("is_active", true).
					First(txCtx)
				if agentErr != nil && !db.IsNotFound(agentErr) {
					return fmt.Errorf("process incoming message: resolve default ai agent: %w", agentErr)
				}
				if agentErr == nil {
					nextAssignedAgent = &aiAgent
					nextAssignedAgentID = &aiAgent.ID
				}
			}
		}

		convState, err := updateConversationOnInbound(
			txCtx,
			j.TenantID,
			conv,
			inbox,
			extThreadID,
			eventTime,
			now,
			isTerminalReopen,
			nextAssignedAgentID,
		)
		if err != nil {
			return err
		}

		if isTerminalReopen {
			systemNote, noteErr := createReopenBounceSystemNote(txCtx, j.TenantID, conv.ID, conv.Status, now)
			if noteErr != nil {
				return noteErr
			}

			var assignedEvent *conversation.ConversationAssigned
			if !equalInt64Ptr(conv.AssignedAgentID, convState.AssignedAgentID) {
				ev := conversation.ConversationAssigned{
					TenantUUID:       tenantUUID,
					InboxUUID:        inbox.UUID,
					ConversationUUID: conv.UUID,
					AssignedAt:       convState.UpdatedAt,
				}
				if nextAssignedAgent != nil {
					ev.AgentUUID = nextAssignedAgent.UUID
					ev.AgentKind = nextAssignedAgent.Kind
				}
				if previousAssignedAgent != nil {
					ev.PreviousAgentUUID = previousAssignedAgent.UUID
					ev.PreviousAgentKind = previousAssignedAgent.Kind
				}
				assignedEvent = &ev
			}

			convUpdated := conversation.ConversationUpdated{
				TenantUUID:               tenantUUID,
				ConversationUUID:         conv.UUID,
				InboxUUID:                inbox.UUID,
				ContactUUID:              contact.UUID,
				Status:                   convState.Status,
				PreviousStatus:           conv.Status,
				InteractionType:          convState.InteractionType,
				MessagingWindowExpiresAt: convState.MessagingWindowExpiresAt,
				Subject:                  conv.Subject,
				UnreadCount:              convState.UnreadCount,
				UpdatedFields: []string{
					"status",
					"ai_paused",
					"ai_paused_at",
					"ai_pause_reason",
					"assigned_agent_id",
				},
				UpdatedAt: convState.UpdatedAt,
			}
			if nextAssignedAgent != nil {
				convUpdated.AgentUUID = nextAssignedAgent.UUID
				convUpdated.AgentKind = nextAssignedAgent.Kind
			}

			bouncePlan = &incomingReopenBouncePlan{
				assignedEvent: assignedEvent,
				noteEvent: conversation.MessageSent{
					TenantUUID:               tenantUUID,
					ConversationUUID:         conv.UUID,
					InboxUUID:                inbox.UUID,
					ContactUUID:              contact.UUID,
					MessageUUID:              systemNote.UUID,
					Channel:                  inbox.Channel,
					Direction:                systemNote.Direction,
					SenderType:               systemNote.SenderType,
					DeliveryStatus:           systemNote.DeliveryStatus,
					Body:                     systemNote.Body,
					InteractionType:          convState.InteractionType,
					MessagingWindowExpiresAt: convState.MessagingWindowExpiresAt,
					CreatedAt:                systemNote.CreatedAt,
				},
				wsNote:      ws.NewInternalNote(tenantUUID, conv.UUID, inbox.UUID, systemNote, nil),
				convUpdated: convUpdated,
			}
		}

		ingestionResult, err := services.ApplyWhatsAppMediaIngestion(txCtx, services.WhatsAppMediaIngestionInput{
			TenantID:       j.TenantID,
			InboxID:        inbox.ID,
			ConversationID: conv.ID,
			HasAttachment:  isWhatsAppAttachment,
		})
		if err != nil {
			return err
		}

		var createdAtt *models.Attachment
		if isWhatsAppAttachment && ingestionResult.ShouldStoreAttachment {
			extMediaID := attachment.ExternalMediaID
			attUUID := str.UUID7()

			var inserted struct {
				ID        int64     `db:"id"`
				UUID      string    `db:"uuid"`
				CreatedAt time.Time `db:"created_at"`
			}

			err := db.SelectOneInto(txCtx, &inserted, `
				INSERT INTO attachments (
					tenant_id, uuid, conversation_id, message_id, storage_disk, storage_path,
					original_filename, mime_type, size_bytes, external_media_id, status, created_at, updated_at
				)
				VALUES (?, ?, ?, ?, ?, '', ?, ?, 0, ?, 'pending', ?, ?)
				ON CONFLICT (tenant_id, external_media_id)
				WHERE external_media_id IS NOT NULL
				DO NOTHING
				RETURNING id, uuid, created_at
			`,
				j.TenantID,
				attUUID,
				conv.ID,
				msgID,
				models.AttachmentStorageDiskLocal,
				attachment.Filename,
				attachment.MimeType,
				extMediaID,
				now,
				now,
			)
			if err != nil && !db.IsNotFound(err) {
				return fmt.Errorf("process incoming message: create attachment: %w", err)
			}
			if err == nil {
				createdAtt = &models.Attachment{
					ID:               inserted.ID,
					TenantID:         j.TenantID,
					UUID:             inserted.UUID,
					ConversationID:   conv.ID,
					MessageID:        msgID,
					StorageDisk:      models.AttachmentStorageDiskLocal,
					StoragePath:      "",
					OriginalFilename: attachment.Filename,
					MimeType:         attachment.MimeType,
					SizeBytes:        0,
					ExternalMediaID:  &extMediaID,
					Status:           models.AttachmentStatusPending,
					CreatedAt:        inserted.CreatedAt,
					UpdatedAt:        inserted.CreatedAt,
				}

				downloadJob = &DownloadWhatsAppMediaJob{
					TenantID:        j.TenantID,
					TenantUUID:      tenantUUID,
					AttachmentID:    inserted.ID,
					AttachmentUUID:  inserted.UUID,
					InboxID:         inbox.ID,
					InboxUUID:       inbox.UUID,
					ConversationID:  conv.ID,
					MessageID:       msgID,
					ExternalMediaID: extMediaID,
				}
			}
		}

		received = conversation.MessageReceived{
			TenantUUID:               tenantUUID,
			ConversationUUID:         conv.UUID,
			InboxUUID:                inbox.UUID,
			ContactUUID:              contact.UUID,
			MessageUUID:              msgUUID,
			Channel:                  inbox.Channel,
			Direction:                models.MessageDirectionInbound,
			SenderType:               models.MessageSenderTypeContact,
			Body:                     body,
			ExternalMessageID:        extMessageID,
			InteractionType:          convState.InteractionType,
			MessagingWindowExpiresAt: convState.MessagingWindowExpiresAt,
			UnreadCount:              convState.UnreadCount,
			CreatedAt:                createdAt,
		}
		if createdAtt != nil {
			received.Attachments = []conversation.Attachment{conversation.NewAttachment(*createdAtt)}
		}

		if ingestionResult.RejectionMessage != nil {
			rejectionMessageID = ingestionResult.RejectionMessage.ID
		} else if !ingestionResult.ShouldRejectWithReply {
			aiCfg, eligible, aiErr := services.ResolveEligibleAITurnConfig(txCtx, j.TenantID, conv.ID)
			if aiErr != nil {
				return aiErr
			}
			if eligible {
				aiTurnPlan = &aiTurnDispatchPlan{
					input: services.AITurnDispatchInput{
						TenantID:         j.TenantID,
						TenantUUID:       tenantUUID,
						ConversationID:   conv.ID,
						ConversationUUID: conv.UUID,
						TriggerMessageID: msgID,
					},
					cfg: aiCfg,
				}
			}
		}

		committed = true
		if callerInTx {
			return services.AfterCommit(txCtx, func(afterCtx context.Context) error {
				return dispatchIncomingPostCommit(afterCtx, j.TenantID, tenantUUID, downloadJob, received, bouncePlan, rejectionMessageID, aiTurnPlan)
			})
		}

		return nil
	})
	if err != nil {
		return err
	}
	if !committed || callerInTx {
		return nil
	}

	return dispatchIncomingPostCommit(ctx, j.TenantID, tenantUUID, downloadJob, received, bouncePlan, rejectionMessageID, aiTurnPlan)
}

type aiTurnDispatchPlan struct {
	input services.AITurnDispatchInput
	cfg   services.EligibleAITurnConfig
}

type incomingReopenBouncePlan struct {
	assignedEvent *conversation.ConversationAssigned
	noteEvent     conversation.MessageSent
	wsNote        ws.InternalNote
	convUpdated   conversation.ConversationUpdated
}

func dispatchIncomingPostCommit(
	ctx context.Context,
	tenantID int64,
	tenantUUID string,
	downloadJob *DownloadWhatsAppMediaJob,
	received conversation.MessageReceived,
	bouncePlan *incomingReopenBouncePlan,
	rejectionMessageID int64,
	aiTurnPlan *aiTurnDispatchPlan,
) error {
	if downloadJob != nil {
		if _, dispatchErr := queue.Dispatch(ctx, *downloadJob); dispatchErr != nil {
			return dispatchErr
		}
	}

	if pubErr := publishMessageReceived(ctx, received); pubErr != nil {
		return pubErr
	}

	if bouncePlan != nil {
		if bouncePlan.assignedEvent != nil {
			if dispatchErr := event.Dispatch(ctx, *bouncePlan.assignedEvent); dispatchErr != nil {
				return dispatchErr
			}
			if pubErr := resolveBroadcaster().PublishConversationAssigned(ctx, *bouncePlan.assignedEvent); pubErr != nil {
				return pubErr
			}
		}
		if dispatchErr := event.Dispatch(ctx, bouncePlan.noteEvent); dispatchErr != nil {
			return dispatchErr
		}
		if pubErr := resolveBroadcaster().PublishInternalNote(ctx, bouncePlan.wsNote); pubErr != nil {
			return pubErr
		}
		if dispatchErr := event.Dispatch(ctx, bouncePlan.convUpdated); dispatchErr != nil {
			return dispatchErr
		}
		if pubErr := resolveBroadcaster().PublishConversationUpdated(ctx, bouncePlan.convUpdated); pubErr != nil {
			return pubErr
		}
	}

	if rejectionMessageID > 0 {
		if _, dispatchErr := queue.Dispatch(ctx, SendOutgoingMessageJob{
			TenantID:   tenantID,
			TenantUUID: tenantUUID,
			MessageID:  rejectionMessageID,
		}); dispatchErr != nil {
			return dispatchErr
		}
	}

	if aiTurnPlan != nil {
		if _, dispatchErr := services.DispatchAITurn(ctx, aiTurnPlan.input, aiTurnPlan.cfg, buildProcessAITurnJob); dispatchErr != nil {
			return dispatchErr
		}
	}

	return nil
}

func buildProcessAITurnJob(payload services.AITurnJobPayload) any {
	return ProcessAITurnJob{
		TenantID:         payload.TenantID,
		TenantUUID:       payload.TenantUUID,
		ConversationID:   payload.ConversationID,
		ConversationUUID: payload.ConversationUUID,
		TriggerMessageID: payload.TriggerMessageID,
		EnqueuedAt:       payload.EnqueuedAt,
	}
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

	conv, found, err := findReopenableConversation(ctx, j.TenantID, inbox, contact.ID, extThreadID)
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
		InteractionType:  defaultInteractionTypeForChannel(inbox.Channel),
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
	body string,
	extMessageID *string,
	now time.Time,
) (int64, string, time.Time, bool, error) {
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
			body,
			models.MessageDeliveryStatusSent,
			*extMessageID,
			db.NewJSON(metadata),
			now,
			now,
		)
		if err != nil {
			if db.IsNotFound(err) {
				return 0, "", time.Time{}, false, nil
			}
			return 0, "", time.Time{}, false, fmt.Errorf("process incoming message: insert message: %w", err)
		}

		return inserted.ID, inserted.UUID, inserted.CreatedAt, true, nil
	}

	msg := models.Message{
		TenantID:        j.TenantID,
		UUID:            msgUUID,
		ConversationID:  conversationID,
		Direction:       models.MessageDirectionInbound,
		SenderType:      models.MessageSenderTypeContact,
		SenderAgentID:   nil,
		Body:            body,
		DeliveryStatus:  models.MessageDeliveryStatusSent,
		ChannelMetadata: db.NewJSON(metadata),
	}
	if err := model.Create(ctx, &msg); err != nil {
		return 0, "", time.Time{}, false, fmt.Errorf("process incoming message: create message: %w", err)
	}

	return msg.ID, msg.UUID, msg.CreatedAt, true, nil
}

// lockAndCheckInboundMessageExists serializes concurrent deliveries for the same
// external message within a tenant/inbox and checks whether it was already persisted
// across any conversation status (including resolved).
func lockAndCheckInboundMessageExists(ctx context.Context, tenantID, inboxID int64, extMessageID string) (bool, error) {
	lockKey := fmt.Sprintf("%d:%d:%s", tenantID, inboxID, extMessageID)
	if _, err := db.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext(CAST(? AS TEXT)))", lockKey); err != nil {
		return false, fmt.Errorf("process incoming message: acquire dedup lock: %w", err)
	}

	exists, err := db.SelectOne[bool](ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM messages m
			INNER JOIN conversations c
			        ON c.id = m.conversation_id
			       AND c.tenant_id = m.tenant_id
			WHERE m.tenant_id = ?
			  AND c.inbox_id = ?
			  AND m.external_message_id = ?
		)
	`, tenantID, inboxID, extMessageID)
	if err != nil {
		return false, fmt.Errorf("process incoming message: check existing external message: %w", err)
	}

	return exists, nil
}

type updatedInboundConversationState struct {
	Status                   string     `db:"status"`
	InteractionType          string     `db:"interaction_type"`
	MessagingWindowExpiresAt *time.Time `db:"messaging_window_expires_at"`
	UnreadCount              int        `db:"unread_count"`
	AssignedAgentID          *int64     `db:"assigned_agent_id"`
	UpdatedAt                time.Time  `db:"updated_at"`
}

func updateConversationOnInbound(
	ctx context.Context,
	tenantID int64,
	conv models.Conversation,
	inbox models.Inbox,
	extThreadID *string,
	eventTime time.Time,
	now time.Time,
	isTerminalReopen bool,
	nextAssignedAgentID *int64,
) (updatedInboundConversationState, error) {
	setClauses := []string{
		"last_message_at = ?",
		"updated_at = ?",
		"unread_count = unread_count + 1",
		"status = CASE WHEN status IN (?, ?) THEN ? ELSE status END",
	}
	args := []any{
		now,
		now,
		models.ConversationStatusAbandoned,
		models.ConversationStatusResolved,
		models.ConversationStatusOpen,
	}

	if inbox.Channel == models.InboxChannelWhatsApp {
		windowExpiresAt := eventTime.Add(whatsAppMessagingWindowDuration)
		setClauses = append(setClauses,
			"interaction_type = ?",
			"external_thread_id = COALESCE(external_thread_id, CAST(? AS TEXT))",
			"messaging_window_expires_at = GREATEST(COALESCE(messaging_window_expires_at, ?), ?)",
		)
		args = append(args,
			models.ConversationInteractionTypeDirectMessage,
			extThreadID,
			windowExpiresAt,
			windowExpiresAt,
		)
	}

	if isTerminalReopen {
		setClauses = append(setClauses,
			"ai_paused = FALSE",
			"ai_paused_at = NULL",
			"ai_pause_reason = NULL",
			"assigned_agent_id = CAST(? AS BIGINT)",
		)
		args = append(args, nextAssignedAgentID)
	}

	args = append(args, tenantID, conv.ID)
	query := fmt.Sprintf(`
		UPDATE conversations
		SET %s
		WHERE tenant_id = ?
		  AND id = ?
		RETURNING status, interaction_type, messaging_window_expires_at, unread_count, assigned_agent_id, updated_at
	`, strings.Join(setClauses, ",\n\t\t    "))

	var state updatedInboundConversationState
	if err := db.SelectOneInto(ctx, &state, query, args...); err != nil {
		return updatedInboundConversationState{}, fmt.Errorf("process incoming message: update conversation: %w", err)
	}

	return state, nil
}

func createReopenBounceSystemNote(
	ctx context.Context,
	tenantID int64,
	conversationID int64,
	previousStatus string,
	now time.Time,
) (models.Message, error) {
	msg := models.Message{
		TenantID:       tenantID,
		UUID:           str.UUID7(),
		ConversationID: conversationID,
		Direction:      models.MessageDirectionInternalNote,
		SenderType:     models.MessageSenderTypeSystem,
		SenderAgentID:  nil,
		Body:           "Conversation reopened by inbound message and returned to AI automation.",
		DeliveryStatus: models.MessageDeliveryStatusSent,
		ChannelMetadata: db.NewJSON(models.MergeSystemEventMetadata(
			map[string]any{
				"automation_event": "reopen_bounce",
				"previous_status":  previousStatus,
			},
			models.SystemEventReopenHumanToBot,
			nil,
		)),
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := model.Create(ctx, &msg); err != nil {
		return models.Message{}, fmt.Errorf("process incoming message: create reopen system note: %w", err)
	}

	return msg, nil
}

func equalInt64Ptr(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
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

// lockAndReloadConversation acquires a FOR UPDATE row lock on the resolved
// conversation and reloads its committed state before reopen/assignment checks.
func lockAndReloadConversation(ctx context.Context, tenantID, conversationID int64) (models.Conversation, error) {
	var lockedID int64
	if err := db.SelectOneInto(ctx, &lockedID, `
		SELECT id
		FROM conversations
		WHERE tenant_id = ?
		  AND id = ?
		FOR UPDATE
	`, tenantID, conversationID); err != nil {
		if db.IsNotFound(err) {
			return models.Conversation{}, queue.Fail(fmt.Errorf("process incoming message: conversation %d not found in tenant %d", conversationID, tenantID))
		}
		return models.Conversation{}, fmt.Errorf("process incoming message: lock conversation: %w", err)
	}

	conv, err := model.Query[models.Conversation]().
		WhereEq("tenant_id", tenantID).
		WhereEq("id", lockedID).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return models.Conversation{}, queue.Fail(fmt.Errorf("process incoming message: conversation %d not found in tenant %d", lockedID, tenantID))
		}
		return models.Conversation{}, fmt.Errorf("process incoming message: reload conversation: %w", err)
	}

	return conv, nil
}

func findReopenableConversation(
	ctx context.Context,
	tenantID int64,
	inbox models.Inbox,
	contactID int64,
	extThreadID *string,
) (models.Conversation, bool, error) {
	baseQuery := func() *model.Builder[models.Conversation] {
		return model.Query[models.Conversation]().
			WhereEq("tenant_id", tenantID).
			WhereEq("inbox_id", inbox.ID).
			WhereEq("contact_id", contactID).
			WhereIn("status", []string{
				models.ConversationStatusOpen,
				models.ConversationStatusAbandoned,
				models.ConversationStatusResolved,
			})
	}

	q := baseQuery()
	if extThreadID != nil {
		q = q.WhereEq("external_thread_id", *extThreadID)
	}

	conv, err := q.OrderByDesc("id").First(ctx)
	if err == nil {
		return conv, true, nil
	}
	if !db.IsNotFound(err) {
		return models.Conversation{}, false, fmt.Errorf("process incoming message: find conversation: %w", err)
	}

	if extThreadID != nil && inbox.Channel == models.InboxChannelWhatsApp {
		fallback, fallbackErr := baseQuery().
			WhereNull("external_thread_id").
			OrderByDesc("id").
			First(ctx)
		if fallbackErr == nil {
			return fallback, true, nil
		}
		if !db.IsNotFound(fallbackErr) {
			return models.Conversation{}, false, fmt.Errorf("process incoming message: find conversation: %w", fallbackErr)
		}
	}

	return models.Conversation{}, false, nil
}

func defaultInteractionTypeForChannel(channel string) string {
	switch channel {
	case models.InboxChannelEmail:
		return models.ConversationInteractionTypeEmail
	case models.InboxChannelLivechat:
		return models.ConversationInteractionTypeLivechat
	default:
		return models.ConversationInteractionTypeDirectMessage
	}
}

type inboundAttachment struct {
	ExternalMediaID string
	MimeType        string
	Filename        string
}

func parseInboundAttachment(metadata map[string]any) (inboundAttachment, bool) {
	if len(metadata) == 0 {
		return inboundAttachment{}, false
	}

	mediaID := stringFromMetadata(metadata, "whatsapp_media_id")
	if mediaID == "" {
		return inboundAttachment{}, false
	}

	msgType := strings.ToLower(stringFromMetadata(metadata, "message_type"))
	switch msgType {
	case "", "image", "audio", "video", "document":
	default:
		return inboundAttachment{}, false
	}

	mimeType := normalizeAttachmentMimeType(stringFromMetadata(metadata, "whatsapp_media_mime_type"))
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}

	filename := services.SanitizeAttachmentFilename(stringFromMetadata(metadata, "whatsapp_media_filename"))

	return inboundAttachment{
		ExternalMediaID: mediaID,
		MimeType:        mimeType,
		Filename:        filename,
	}, true
}

func stringFromMetadata(metadata map[string]any, key string) string {
	raw, ok := metadata[key]
	if !ok || raw == nil {
		return ""
	}

	val, ok := raw.(string)
	if !ok {
		return ""
	}

	return strings.TrimSpace(val)
}

func normalizeAttachmentMimeType(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}

	if mediaType, _, err := mime.ParseMediaType(trimmed); err == nil {
		return strings.ToLower(strings.TrimSpace(mediaType))
	}

	if semi := strings.IndexByte(trimmed, ';'); semi >= 0 {
		trimmed = trimmed[:semi]
	}

	return strings.ToLower(strings.TrimSpace(trimmed))
}

func resolveInboundEventTime(j ProcessIncomingMessageJob, fallback time.Time) time.Time {
	var resolved time.Time

	if j.EventTime != nil && !j.EventTime.IsZero() {
		resolved = j.EventTime.UTC()
	} else if len(j.ChannelMetadata) > 0 {
		if raw, ok := j.ChannelMetadata["timestamp"]; ok && raw != nil {
			if parsed, ok := parseMetadataTimestamp(raw); ok {
				resolved = parsed
			}
		}
	}

	if resolved.IsZero() {
		return fallback.UTC()
	}

	now := fallback.UTC()
	earliest := now.Add(-24 * time.Hour)

	if resolved.Before(earliest) {
		return earliest
	}

	if resolved.After(now) {
		return now
	}

	return resolved
}

func parseMetadataTimestamp(raw any) (time.Time, bool) {
	switch v := raw.(type) {
	case time.Time:
		if !v.IsZero() {
			return v.UTC(), true
		}
	case int64:
		if v > 0 {
			return time.Unix(v, 0).UTC(), true
		}
	case int:
		if v > 0 {
			return time.Unix(int64(v), 0).UTC(), true
		}
	case float64:
		if v > 0 {
			return time.Unix(int64(v), 0).UTC(), true
		}
	case json.Number:
		if sec, err := v.Int64(); err == nil && sec > 0 {
			return time.Unix(sec, 0).UTC(), true
		}
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return time.Time{}, false
		}
		if sec, err := strconv.ParseInt(trimmed, 10, 64); err == nil && sec > 0 {
			return time.Unix(sec, 0).UTC(), true
		}
		if parsed, err := time.Parse(time.RFC3339Nano, trimmed); err == nil && !parsed.IsZero() {
			return parsed.UTC(), true
		}
	}

	return time.Time{}, false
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
