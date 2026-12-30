package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/conversation"
	"app/models"
)

const (
	RaceReasonConversationNotOpen = "conversation_not_open"
	RaceReasonAIPaused            = "ai_paused"
	RaceReasonNewerInboundMessage = "newer_inbound_message"
	defaultHandoffSystemNote      = "AI paused and handed off to a human agent."
	defaultFallbackHandoffNote    = "AI paused and handed off to a human agent after fallback."
	maxPersistenceReasonRunes     = 240
)

var (
	// ErrPersistenceInsideTransaction indicates Tx2 persistence or post-commit dispatch was called inside an open database transaction.
	ErrPersistenceInsideTransaction = errors.New("ai turn persistence: must run outside active database transactions")

	// ErrInvalidPersistenceInput indicates the persistence input is missing required identifiers or has an unsupported outcome state.
	ErrInvalidPersistenceInput = errors.New("ai turn persistence: invalid input")

	// ErrTurnConversationNotFound indicates the target conversation does not exist in the tenant scope.
	ErrTurnConversationNotFound = errors.New("ai turn persistence: conversation not found")
)

// AITurnPersistenceInput carries the resolved turn context, optional Pre-Turn,
// knowledge retrieval, primary generation, and JEV supervision results to commit atomically in Tx2.
type AITurnPersistenceInput struct {
	TenantID         int64
	TenantUUID       string
	ConversationID   int64
	ConversationUUID string
	TriggerMessageID int64
	TriggerTimestamp *time.Time
	RetryCount       int

	Snapshot   *AIPreTurnSnapshot
	PreTurn    *AIPreTurnResult
	Knowledge  *KnowledgeRetrievalResult
	Generation *PrimaryGenerationResult
	JEVTurn    *JEVTurnResult

	Outcome        string
	ResponseText   string
	Reason         *string
	LastError      *string
	AIPauseReason  string
	SystemNoteBody string
	HandoffMessage *string
}

// LogValue redacts message bodies, handoff messages, and raw errors from slog output.
func (in AITurnPersistenceInput) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("tenant_uuid", in.TenantUUID),
		slog.String("conversation_uuid", in.ConversationUUID),
		slog.String("outcome", in.Outcome),
		slog.Int("retry_count", in.RetryCount),
		slog.Bool("has_snapshot", in.Snapshot != nil),
		slog.Bool("has_preturn", in.PreTurn != nil),
		slog.Bool("has_knowledge", in.Knowledge != nil),
		slog.Bool("has_generation", in.Generation != nil),
		slog.Bool("has_jev_turn", in.JEVTurn != nil),
		slog.Bool("has_error", in.LastError != nil && strings.TrimSpace(*in.LastError) != ""),
	)
}

// Format prevents fmt verbs from leaking message text or raw error details.
func (in AITurnPersistenceInput) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(
		f,
		"AITurnPersistenceInput{conversation_uuid:%q, outcome:%q, retry_count:%d}",
		in.ConversationUUID,
		in.Outcome,
		in.RetryCount,
	)
}

// CommittedOutgoingMessage describes a persisted pending outbound message
// returned by Tx2 for explicit post-transaction SendOutgoingMessageJob dispatch.
type CommittedOutgoingMessage struct {
	TenantID         int64
	TenantUUID       string
	ConversationID   int64
	ConversationUUID string
	MessageID        int64
	MessageUUID      string
	Body             string
	Direction        string
	SenderType       string
	DeliveryStatus   string
	CreatedAt        time.Time
}

// CommittedInternalNote describes a persisted system internal note returned by
// Tx2 for explicit post-transaction event dispatch and Reverb broadcast.
type CommittedInternalNote struct {
	TenantUUID       string
	InboxUUID        string
	ConversationUUID string
	Message          models.Message
	Event            conversation.MessageSent
}

// AITurnPostCommitWork holds committed side-effect payloads produced by Tx2 for
// explicit post-transaction execution instead of db.AfterCommit callbacks.
type AITurnPostCommitWork struct {
	OutgoingMessage     *CommittedOutgoingMessage
	SystemNote          *CommittedInternalNote
	ConversationUpdated *conversation.ConversationUpdated
}

// HasWork reports whether any post-transaction queue dispatch or broadcast work was produced.
func (w AITurnPostCommitWork) HasWork() bool {
	return w.OutgoingMessage != nil || w.SystemNote != nil || w.ConversationUpdated != nil
}

// AITurnPostCommitDispatchers defines explicit post-transaction callbacks for
// Redis queue dispatch and Reverb broadcasts without creating package cycles.
type AITurnPostCommitDispatchers struct {
	DispatchOutgoingMessage    func(context.Context, CommittedOutgoingMessage) error
	PublishInternalNote        func(context.Context, CommittedInternalNote) error
	PublishConversationUpdated func(context.Context, conversation.ConversationUpdated) error
}

// AITurnPersistenceResult captures the committed outcome, appended AITurnLog,
// optional created messages, race/pause state, and explicit post-commit work.
type AITurnPersistenceResult struct {
	Outcome         string
	DiscardedRace   bool
	RaceReason      string
	AIPaused        bool
	TurnLog         models.AITurnLog
	OutgoingMessage *models.Message
	SystemNote      *models.Message
	PostCommit      AITurnPostCommitWork
}

// LogValue redacts message bodies and raw error text from slog output.
func (r AITurnPersistenceResult) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("outcome", r.Outcome),
		slog.Bool("discarded_race", r.DiscardedRace),
		slog.String("race_reason", r.RaceReason),
		slog.Bool("ai_paused", r.AIPaused),
		slog.Any("turn_log", r.TurnLog),
		slog.Bool("has_outgoing_message", r.OutgoingMessage != nil),
		slog.Bool("has_system_note", r.SystemNote != nil),
	)
}

// Format prevents fmt verbs from leaking message text or raw error details.
func (r AITurnPersistenceResult) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(
		f,
		"AITurnPersistenceResult{outcome:%q, discarded_race:%t, ai_paused:%t, has_outgoing:%t, has_note:%t}",
		r.Outcome,
		r.DiscardedRace,
		r.AIPaused,
		r.OutgoingMessage != nil,
		r.SystemNote != nil,
	)
}

type resolvedTurnPersistencePlan struct {
	tenantID         int64
	tenantUUID       string
	conversationID   int64
	conversationUUID string
	triggerMessageID int64
	triggerTimestamp *time.Time
	snapshot         *AIPreTurnSnapshot
	outcome          string
	responseText     string
	handoffMessage   *string
	systemNoteBody   string
	systemEvent      string
	aiPauseReason    string
	turnLogTemplate  models.AITurnLog
	alreadyPersisted *models.AITurnLog
}

// PersistAITurn runs Tx2 inside a tenant-scoped transaction to re-check
// conversation status, ai_paused, and newer inbound messages under a row lock
// before persisting any outgoing reply, handoff pause, system note, or
// append-only ai_turn_logs entry.
//
// Committed outgoing-message and broadcast payloads are returned in
// PostCommit for explicit post-transaction execution; db.AfterCommit is never
// used so Redis or Reverb failures surface directly to the caller.
func PersistAITurn(ctx context.Context, input AITurnPersistenceInput) (AITurnPersistenceResult, error) {
	if ctx == nil {
		return AITurnPersistenceResult{}, errors.New("ai turn persistence: context is required")
	}
	if db.InTransaction(ctx) {
		return AITurnPersistenceResult{}, ErrPersistenceInsideTransaction
	}

	plan, err := resolveTurnPersistencePlan(input)
	if err != nil {
		return AITurnPersistenceResult{}, err
	}

	if plan.alreadyPersisted != nil {
		return AITurnPersistenceResult{
			Outcome: models.AITurnLogOutcomeSkippedPreturn,
			TurnLog: *plan.alreadyPersisted,
		}, nil
	}

	var result AITurnPersistenceResult
	err = (TenantContext{}).WithTenantOnlyTx(ctx, plan.tenantID, func(txCtx context.Context) error {
		now := date.Now(txCtx).UTC()

		var lockedID int64
		if lockErr := db.SelectOneInto(txCtx, &lockedID, `
			SELECT id
			FROM conversations
			WHERE tenant_id = ?
			  AND id = ?
			FOR UPDATE
		`, plan.tenantID, plan.conversationID); lockErr != nil {
			if db.IsNotFound(lockErr) {
				return ErrTurnConversationNotFound
			}
			return fmt.Errorf("ai turn persistence: lock conversation: %w", lockErr)
		}

		conv, err := model.Query[models.Conversation]().
			WhereEq("tenant_id", plan.tenantID).
			WhereEq("id", lockedID).
			First(txCtx)
		if err != nil {
			if db.IsNotFound(err) {
				return ErrTurnConversationNotFound
			}
			return fmt.Errorf("ai turn persistence: load conversation: %w", err)
		}

		convUUID := strings.TrimSpace(conv.UUID)
		if convUUID == "" {
			convUUID = plan.conversationUUID
		}

		triggerTS, err := resolvePersistenceTriggerTimestamp(txCtx, plan.tenantID, conv.ID, plan.triggerMessageID, plan.triggerTimestamp)
		if err != nil {
			return err
		}

		entry := plan.turnLogTemplate
		entry.TenantID = plan.tenantID
		entry.ConversationID = conv.ID
		entry.CreatedAt = now
		if plan.triggerMessageID > 0 {
			trigID := plan.triggerMessageID
			entry.TriggerMessageID = &trigID
		}

		if shouldCheckTurnRace(plan.outcome) {
			raceReason, raced, raceErr := detectTurnRace(txCtx, plan.tenantID, conv, plan.triggerMessageID, triggerTS)
			if raceErr != nil {
				return raceErr
			}
			if raced {
				entry.Outcome = models.AITurnLogOutcomeDiscardedRace
				entry.ResponseMessageID = nil
				entry.Reason = sanitizeTurnReason(raceReason)

				if createErr := model.Create(txCtx, &entry); createErr != nil {
					return fmt.Errorf("ai turn persistence: create discarded_race turn log: %w", createErr)
				}

				result = AITurnPersistenceResult{
					Outcome:       models.AITurnLogOutcomeDiscardedRace,
					DiscardedRace: true,
					RaceReason:    raceReason,
					AIPaused:      conv.AIPaused,
					TurnLog:       entry,
				}
				return nil
			}
		}

		switch plan.outcome {
		case models.AITurnLogOutcomeSent:
			previousUnreadCount := conv.UnreadCount
			outgoing, err := createAIOutboundMessage(txCtx, plan.tenantID, conv.ID, entry.AgentID, plan.responseText, now)
			if err != nil {
				return err
			}

			if updateErr := model.Update(txCtx, &conv, db.Values{
				"last_message_at": &outgoing.CreatedAt,
				"unread_count":    0,
				"updated_at":      now,
			}); updateErr != nil {
				return fmt.Errorf("ai turn persistence: update conversation last_message_at: %w", updateErr)
			}

			entry.Outcome = models.AITurnLogOutcomeSent
			entry.ResponseMessageID = &outgoing.ID
			if createErr := model.Create(txCtx, &entry); createErr != nil {
				return fmt.Errorf("ai turn persistence: create sent turn log: %w", createErr)
			}

			postCommit := AITurnPostCommitWork{
				OutgoingMessage: buildCommittedOutgoingMessage(plan.tenantID, plan.tenantUUID, conv.ID, convUUID, outgoing),
			}
			if previousUnreadCount != conv.UnreadCount {
				convUpdated, ctxErr := buildConversationUpdatedWithContext(
					txCtx,
					plan.tenantID,
					plan.tenantUUID,
					convUUID,
					conv,
					[]string{"last_message_at", "unread_count"},
					now,
				)
				if ctxErr != nil {
					return ctxErr
				}
				postCommit.ConversationUpdated = &convUpdated
			}

			result = AITurnPersistenceResult{
				Outcome:         models.AITurnLogOutcomeSent,
				AIPaused:        conv.AIPaused,
				TurnLog:         entry,
				OutgoingMessage: &outgoing,
				PostCommit:      postCommit,
			}
			return nil

		case models.AITurnLogOutcomeAskText:
			previousUnreadCount := conv.UnreadCount
			var outgoing *models.Message
			convUpdates := db.Values{
				"unread_count": 0,
				"updated_at":   now,
			}
			updatedFields := []string{"unread_count"}
			if trimmed := strings.TrimSpace(plan.responseText); trimmed != "" {
				created, err := createAIOutboundMessage(txCtx, plan.tenantID, conv.ID, entry.AgentID, trimmed, now)
				if err != nil {
					return err
				}
				outgoing = &created
				convUpdates["last_message_at"] = &created.CreatedAt
				updatedFields = []string{"last_message_at", "unread_count"}
				entry.ResponseMessageID = &created.ID
			}

			if outgoing != nil || previousUnreadCount != 0 {
				if updateErr := model.Update(txCtx, &conv, convUpdates); updateErr != nil {
					return fmt.Errorf("ai turn persistence: update conversation ask_text: %w", updateErr)
				}
			}

			entry.Outcome = models.AITurnLogOutcomeAskText
			if createErr := model.Create(txCtx, &entry); createErr != nil {
				return fmt.Errorf("ai turn persistence: create ask_text turn log: %w", createErr)
			}

			var postCommit AITurnPostCommitWork
			if outgoing != nil {
				postCommit.OutgoingMessage = buildCommittedOutgoingMessage(plan.tenantID, plan.tenantUUID, conv.ID, convUUID, *outgoing)
			}
			if previousUnreadCount != conv.UnreadCount {
				convUpdated, ctxErr := buildConversationUpdatedWithContext(
					txCtx,
					plan.tenantID,
					plan.tenantUUID,
					convUUID,
					conv,
					updatedFields,
					now,
				)
				if ctxErr != nil {
					return ctxErr
				}
				postCommit.ConversationUpdated = &convUpdated
			}

			result = AITurnPersistenceResult{
				Outcome:         models.AITurnLogOutcomeAskText,
				AIPaused:        conv.AIPaused,
				TurnLog:         entry,
				OutgoingMessage: outgoing,
				PostCommit:      postCommit,
			}
			return nil

		case models.AITurnLogOutcomeHandoffHuman, models.AITurnLogOutcomeFallbackHandoff:
			inb, contact, assignedAgent, err := loadConversationBroadcastContext(txCtx, plan.tenantID, conv)
			if err != nil {
				return err
			}

			pauseReason := sanitizeTurnReason(plan.aiPauseReason)
			if pauseReason == nil {
				fallback := plan.outcome
				pauseReason = &fallback
			}

			systemNote, err := createHandoffSystemNote(
				txCtx,
				plan.tenantID,
				conv.ID,
				plan.systemNoteBody,
				*pauseReason,
				plan.systemEvent,
				now,
			)
			if err != nil {
				return err
			}

			var outgoing *models.Message
			if plan.handoffMessage != nil {
				if trimmed := strings.TrimSpace(*plan.handoffMessage); trimmed != "" {
					created, err := createAIOutboundMessage(txCtx, plan.tenantID, conv.ID, entry.AgentID, trimmed, now)
					if err != nil {
						return err
					}
					outgoing = &created
					entry.ResponseMessageID = &created.ID
				}
			}

			convUpdates := db.Values{
				"ai_paused":       true,
				"ai_paused_at":    &now,
				"ai_pause_reason": *pauseReason,
				"updated_at":      now,
			}
			updatedFields := []string{"ai_paused", "ai_paused_at", "ai_pause_reason"}
			if conv.UnreadCount < 1 {
				convUpdates["unread_count"] = 1
				updatedFields = append(updatedFields, "unread_count")
			}
			if outgoing != nil {
				convUpdates["last_message_at"] = &outgoing.CreatedAt
				updatedFields = append(updatedFields, "last_message_at")
			}

			if updateErr := model.Update(txCtx, &conv, convUpdates); updateErr != nil {
				return fmt.Errorf("ai turn persistence: pause conversation ai: %w", updateErr)
			}

			entry.Outcome = plan.outcome
			if createErr := model.Create(txCtx, &entry); createErr != nil {
				return fmt.Errorf("ai turn persistence: create handoff turn log: %w", createErr)
			}

			noteEvent := conversation.MessageSent{
				TenantUUID:               plan.tenantUUID,
				ConversationUUID:         convUUID,
				InboxUUID:                inb.UUID,
				ContactUUID:              contact.UUID,
				MessageUUID:              systemNote.UUID,
				Channel:                  inb.Channel,
				Direction:                systemNote.Direction,
				SenderType:               systemNote.SenderType,
				DeliveryStatus:           systemNote.DeliveryStatus,
				Body:                     systemNote.Body,
				InteractionType:          conv.InteractionType,
				MessagingWindowExpiresAt: conv.MessagingWindowExpiresAt,
				CreatedAt:                systemNote.CreatedAt,
			}

			convUpdated := buildConversationUpdatedEvent(
				plan.tenantUUID,
				convUUID,
				conv,
				inb,
				contact,
				assignedAgent,
				updatedFields,
				now,
			)

			postCommit := AITurnPostCommitWork{
				SystemNote: &CommittedInternalNote{
					TenantUUID:       plan.tenantUUID,
					InboxUUID:        inb.UUID,
					ConversationUUID: convUUID,
					Message:          systemNote,
					Event:            noteEvent,
				},
				ConversationUpdated: &convUpdated,
			}
			if outgoing != nil {
				postCommit.OutgoingMessage = buildCommittedOutgoingMessage(plan.tenantID, plan.tenantUUID, conv.ID, convUUID, *outgoing)
			}

			result = AITurnPersistenceResult{
				Outcome:         plan.outcome,
				AIPaused:        true,
				TurnLog:         entry,
				OutgoingMessage: outgoing,
				SystemNote:      &systemNote,
				PostCommit:      postCommit,
			}
			return nil

		case models.AITurnLogOutcomeDiscardedRace:
			entry.Outcome = models.AITurnLogOutcomeDiscardedRace
			entry.ResponseMessageID = nil
			if createErr := model.Create(txCtx, &entry); createErr != nil {
				return fmt.Errorf("ai turn persistence: create discarded_race turn log: %w", createErr)
			}

			raceReason := ""
			if entry.Reason != nil {
				raceReason = *entry.Reason
			}
			result = AITurnPersistenceResult{
				Outcome:       models.AITurnLogOutcomeDiscardedRace,
				DiscardedRace: true,
				RaceReason:    raceReason,
				AIPaused:      conv.AIPaused,
				TurnLog:       entry,
			}
			return nil

		case models.AITurnLogOutcomeError:
			entry.Outcome = models.AITurnLogOutcomeError
			entry.ResponseMessageID = nil
			if createErr := model.Create(txCtx, &entry); createErr != nil {
				return fmt.Errorf("ai turn persistence: create error turn log: %w", createErr)
			}

			result = AITurnPersistenceResult{
				Outcome:  models.AITurnLogOutcomeError,
				AIPaused: conv.AIPaused,
				TurnLog:  entry,
			}
			return nil

		case models.AITurnLogOutcomeSkippedPreturn:
			entry.Outcome = models.AITurnLogOutcomeSkippedPreturn
			entry.ResponseMessageID = nil
			if createErr := model.Create(txCtx, &entry); createErr != nil {
				return fmt.Errorf("ai turn persistence: create skipped_preturn turn log: %w", createErr)
			}

			result = AITurnPersistenceResult{
				Outcome:  models.AITurnLogOutcomeSkippedPreturn,
				AIPaused: conv.AIPaused,
				TurnLog:  entry,
			}
			return nil

		default:
			return fmt.Errorf("%w: unsupported outcome %q", ErrInvalidPersistenceInput, plan.outcome)
		}
	})
	if err != nil {
		return AITurnPersistenceResult{}, err
	}

	return result, nil
}

// ExecuteAITurnPostCommitWork explicitly dispatches committed outgoing-message
// jobs, domain events, and Reverb broadcasts after Tx2 has committed.
func ExecuteAITurnPostCommitWork(ctx context.Context, work AITurnPostCommitWork, dispatchers AITurnPostCommitDispatchers) error {
	if ctx == nil {
		return errors.New("ai turn persistence: context is required")
	}
	if db.InTransaction(ctx) {
		return ErrPersistenceInsideTransaction
	}

	if work.OutgoingMessage != nil {
		if dispatchers.DispatchOutgoingMessage == nil {
			return errors.New("ai turn persistence: outgoing message dispatcher is required")
		}
		if err := dispatchers.DispatchOutgoingMessage(ctx, *work.OutgoingMessage); err != nil {
			return fmt.Errorf("ai turn persistence: dispatch outgoing message: %w", err)
		}
	}

	if work.SystemNote != nil {
		if err := event.Dispatch(ctx, work.SystemNote.Event); err != nil {
			return fmt.Errorf("ai turn persistence: dispatch system note event: %w", err)
		}
		if dispatchers.PublishInternalNote != nil {
			if err := dispatchers.PublishInternalNote(ctx, *work.SystemNote); err != nil {
				return fmt.Errorf("ai turn persistence: publish system note: %w", err)
			}
		}
	}

	if work.ConversationUpdated != nil {
		if err := event.Dispatch(ctx, *work.ConversationUpdated); err != nil {
			return fmt.Errorf("ai turn persistence: dispatch conversation updated event: %w", err)
		}
		if dispatchers.PublishConversationUpdated != nil {
			if err := dispatchers.PublishConversationUpdated(ctx, *work.ConversationUpdated); err != nil {
				return fmt.Errorf("ai turn persistence: publish conversation updated: %w", err)
			}
		}
	}

	return nil
}

func resolveTurnPersistencePlan(input AITurnPersistenceInput) (resolvedTurnPersistencePlan, error) {
	snapshot := input.Snapshot
	if snapshot == nil && input.PreTurn != nil {
		snapshot = input.PreTurn.Snapshot
	}

	tenantID := input.TenantID
	if tenantID <= 0 && snapshot != nil {
		tenantID = snapshot.TenantID
	}
	if tenantID <= 0 && input.PreTurn != nil && input.PreTurn.TurnLog != nil {
		tenantID = input.PreTurn.TurnLog.TenantID
	}
	if tenantID <= 0 {
		return resolvedTurnPersistencePlan{}, fmt.Errorf("%w: tenant_id must be positive", ErrInvalidPersistenceInput)
	}

	tenantUUID := strings.TrimSpace(input.TenantUUID)
	if tenantUUID == "" && snapshot != nil {
		tenantUUID = strings.TrimSpace(snapshot.TenantUUID)
	}

	conversationID := input.ConversationID
	if conversationID <= 0 && snapshot != nil {
		conversationID = snapshot.ConversationID
	}
	if conversationID <= 0 && input.PreTurn != nil && input.PreTurn.TurnLog != nil {
		conversationID = input.PreTurn.TurnLog.ConversationID
	}
	if conversationID <= 0 {
		return resolvedTurnPersistencePlan{}, fmt.Errorf("%w: conversation_id must be positive", ErrInvalidPersistenceInput)
	}

	conversationUUID := strings.TrimSpace(input.ConversationUUID)
	if conversationUUID == "" && snapshot != nil {
		conversationUUID = strings.TrimSpace(snapshot.ConversationUUID)
	}

	triggerMessageID := input.TriggerMessageID
	if triggerMessageID <= 0 && snapshot != nil {
		triggerMessageID = snapshot.TriggerMessageID
	}
	if triggerMessageID <= 0 && input.PreTurn != nil && input.PreTurn.TurnLog != nil && input.PreTurn.TurnLog.TriggerMessageID != nil {
		triggerMessageID = *input.PreTurn.TurnLog.TriggerMessageID
	}

	var triggerTS *time.Time
	if input.TriggerTimestamp != nil && !input.TriggerTimestamp.IsZero() {
		t := input.TriggerTimestamp.UTC()
		triggerTS = &t
	} else if snapshot != nil && !snapshot.TriggerTimestamp.IsZero() {
		t := snapshot.TriggerTimestamp.UTC()
		triggerTS = &t
	}

	if !models.IsValidAITurnLogRetryCount(input.RetryCount) {
		return resolvedTurnPersistencePlan{}, fmt.Errorf("ai turn persistence: %w", models.ErrInvalidAITurnLogRetryCount)
	}

	if input.PreTurn != nil &&
		input.PreTurn.Decision == AIPreTurnDecisionSkipped &&
		input.PreTurn.TurnLog != nil &&
		input.PreTurn.TurnLog.ID > 0 &&
		strings.TrimSpace(input.Outcome) == "" &&
		input.Generation == nil &&
		input.JEVTurn == nil {
		copied := *input.PreTurn.TurnLog
		return resolvedTurnPersistencePlan{
			tenantID:         tenantID,
			tenantUUID:       tenantUUID,
			conversationID:   conversationID,
			conversationUUID: conversationUUID,
			triggerMessageID: triggerMessageID,
			triggerTimestamp: triggerTS,
			snapshot:         snapshot,
			outcome:          models.AITurnLogOutcomeSkippedPreturn,
			alreadyPersisted: &copied,
		}, nil
	}

	if tenantUUID == "" {
		return resolvedTurnPersistencePlan{}, fmt.Errorf("%w: tenant_uuid is required", ErrInvalidPersistenceInput)
	}

	outcome, err := resolveTargetOutcome(input)
	if err != nil {
		return resolvedTurnPersistencePlan{}, err
	}

	entry := buildBaseTurnLog(snapshot, input)

	responseText := strings.TrimSpace(input.ResponseText)
	if responseText == "" {
		switch {
		case outcome == models.AITurnLogOutcomeAskText:
			if input.PreTurn != nil && input.PreTurn.OptionalMessage != nil {
				responseText = strings.TrimSpace(*input.PreTurn.OptionalMessage)
			} else if snapshot != nil && snapshot.MediaAskTextMessage != nil {
				responseText = strings.TrimSpace(*snapshot.MediaAskTextMessage)
			}
		case input.JEVTurn != nil && strings.TrimSpace(input.JEVTurn.ResponseText) != "":
			responseText = strings.TrimSpace(input.JEVTurn.ResponseText)
		case input.Generation != nil && strings.TrimSpace(input.Generation.Content) != "":
			responseText = strings.TrimSpace(input.Generation.Content)
		}
	}

	if outcome == models.AITurnLogOutcomeSent && responseText == "" {
		return resolvedTurnPersistencePlan{}, fmt.Errorf("%w: response text is required for sent outcome", ErrInvalidPersistenceInput)
	}

	handoffMessage := resolveHandoffMessage(input, snapshot)
	systemNoteBody := resolveSystemNoteBody(input, outcome)
	aiPauseReason := resolveAIPauseReason(input, entry.Reason, outcome)
	systemEvent := resolveHandoffSystemEvent(input, outcome, aiPauseReason)

	return resolvedTurnPersistencePlan{
		tenantID:         tenantID,
		tenantUUID:       tenantUUID,
		conversationID:   conversationID,
		conversationUUID: conversationUUID,
		triggerMessageID: triggerMessageID,
		triggerTimestamp: triggerTS,
		snapshot:         snapshot,
		outcome:          outcome,
		responseText:     responseText,
		handoffMessage:   handoffMessage,
		systemNoteBody:   systemNoteBody,
		systemEvent:      systemEvent,
		aiPauseReason:    aiPauseReason,
		turnLogTemplate:  entry,
	}, nil
}

func resolveTargetOutcome(input AITurnPersistenceInput) (string, error) {
	if explicit := strings.TrimSpace(input.Outcome); explicit != "" {
		if !models.IsValidAITurnLogOutcome(explicit) {
			return "", fmt.Errorf("ai turn persistence: %w: %q", models.ErrInvalidAITurnLogOutcome, explicit)
		}
		return explicit, nil
	}

	if input.JEVTurn != nil {
		if input.JEVTurn.Action == SupervisorActionRegenerate {
			return "", fmt.Errorf("%w: incomplete JEV turn awaiting regeneration", ErrInvalidPersistenceInput)
		}
		outcome := strings.TrimSpace(input.JEVTurn.TurnLogOutcome)
		if !models.IsValidAITurnLogOutcome(outcome) {
			return "", fmt.Errorf("%w: invalid JEV turn outcome %q", ErrInvalidPersistenceInput, outcome)
		}
		return outcome, nil
	}

	if input.Generation != nil {
		if input.Generation.SanitizedError != nil && strings.TrimSpace(*input.Generation.SanitizedError) != "" {
			return models.AITurnLogOutcomeError, nil
		}
		return models.AITurnLogOutcomeSent, nil
	}

	if input.PreTurn != nil {
		switch input.PreTurn.Decision {
		case AIPreTurnDecisionHandoffHuman:
			return models.AITurnLogOutcomeHandoffHuman, nil
		case AIPreTurnDecisionAskText:
			return models.AITurnLogOutcomeAskText, nil
		case AIPreTurnDecisionSkipped:
			return models.AITurnLogOutcomeSkippedPreturn, nil
		default:
			return "", fmt.Errorf("%w: preturn decision %q cannot be persisted without generation or explicit outcome", ErrInvalidPersistenceInput, input.PreTurn.Decision)
		}
	}

	return "", fmt.Errorf("%w: outcome is required", ErrInvalidPersistenceInput)
}

func buildBaseTurnLog(snapshot *AIPreTurnSnapshot, input AITurnPersistenceInput) models.AITurnLog {
	entry := models.AITurnLog{
		RetryCount: input.RetryCount,
	}

	if snapshot != nil {
		if snapshot.AgentID > 0 {
			id := snapshot.AgentID
			entry.AgentID = &id
		}
		if snapshot.AIProfileID > 0 {
			id := snapshot.AIProfileID
			entry.AIProfileID = &id
		}
		if snapshot.PrimaryModel.ID > 0 {
			id := snapshot.PrimaryModel.ID
			entry.PrimaryModelID = &id
		}
		if tier := strings.TrimSpace(snapshot.PrimaryModel.CreditTier); tier != "" {
			entry.PrimaryCreditTier = &tier
		}
		if snapshot.DecisionModel != nil {
			if snapshot.DecisionModel.ID > 0 {
				id := snapshot.DecisionModel.ID
				entry.DecisionModelID = &id
			}
			if tier := strings.TrimSpace(snapshot.DecisionModel.CreditTier); tier != "" {
				entry.DecisionCreditTier = &tier
			}
		}
	}

	if input.Generation != nil {
		input.Generation.ApplyToTurnLog(&entry)
	}

	if input.JEVTurn != nil {
		// Let JEVTurn's aggregated TotalPrimaryUsage supersede an earlier single-attempt Generation total.
		entry.TotalTokens = nil
		input.JEVTurn.ApplyToTurnLog(&entry)
	} else if input.Generation == nil {
		applyZeroTokenMetrics(&entry, snapshot)
		if input.PreTurn != nil && strings.TrimSpace(input.PreTurn.Reason) != "" {
			entry.Reason = sanitizeTurnReason(input.PreTurn.Reason)
		}
	}

	if input.Reason != nil && strings.TrimSpace(*input.Reason) != "" {
		entry.Reason = sanitizeTurnReason(*input.Reason)
	} else if entry.Reason != nil {
		entry.Reason = sanitizeTurnReason(*entry.Reason)
	}

	var fatalErr *string
	if input.LastError != nil && strings.TrimSpace(*input.LastError) != "" {
		fatalErr = models.SanitizeAITurnLogError(*input.LastError)
	} else if entry.LastError != nil {
		fatalErr = models.SanitizeAITurnLogError(*entry.LastError)
	}

	if input.Knowledge != nil {
		entry.LastError = nil
		input.Knowledge.ApplyToTurnLog(&entry)
		addKnowledgeTelemetry(&entry)
		entry.LastError = mergeTurnLogErrors(fatalErr, entry.LastError)
	} else {
		entry.LastError = fatalErr
	}

	return entry
}

func addKnowledgeTelemetry(entry *models.AITurnLog) {
	if entry == nil {
		return
	}

	totalTokens := max(0, entry.EmbeddingPromptTokens)
	if entry.TotalTokens != nil {
		totalTokens += max(0, *entry.TotalTokens)
	}
	entry.TotalTokens = &totalTokens

	totalLatencyMS := max(0, entry.EmbeddingLatencyMS) + max(0, entry.RetrievalLatencyMS)
	if entry.TotalLatencyMS != nil {
		totalLatencyMS += max(0, *entry.TotalLatencyMS)
	}
	entry.TotalLatencyMS = &totalLatencyMS
}

func mergeTurnLogErrors(fatalErr, knowledgeErr *string) *string {
	if fatalErr == nil {
		return knowledgeErr
	}
	if knowledgeErr == nil {
		return fatalErr
	}
	if *fatalErr == *knowledgeErr || strings.Contains(*fatalErr, *knowledgeErr) {
		return fatalErr
	}

	return models.SanitizeAITurnLogError(*fatalErr + "; " + *knowledgeErr)
}

func applyZeroTokenMetrics(entry *models.AITurnLog, snapshot *AIPreTurnSnapshot) {
	zero := 0
	entry.PrimaryPromptTokens = &zero
	entry.PrimaryCompletionTokens = &zero
	entry.PrimaryLatencyMS = &zero
	entry.TotalTokens = &zero
	entry.TotalLatencyMS = &zero

	if snapshot != nil && snapshot.DecisionModel != nil {
		entry.DecisionPromptTokens = &zero
		entry.DecisionCompletionTokens = &zero
		entry.DecisionLatencyMS = &zero
	}
}

func resolveHandoffMessage(input AITurnPersistenceInput, snapshot *AIPreTurnSnapshot) *string {
	candidates := []*string{input.HandoffMessage}
	if input.JEVTurn != nil {
		candidates = append(candidates, input.JEVTurn.HandoffMessage)
	}
	if input.PreTurn != nil {
		candidates = append(candidates, input.PreTurn.OptionalMessage)
	}
	if snapshot != nil {
		if input.PreTurn != nil && input.PreTurn.Decision == AIPreTurnDecisionHandoffHuman {
			candidates = append(candidates, snapshot.MediaHandoffMessage, snapshot.HandoffMessage)
		} else if input.JEVTurn != nil || input.Outcome == models.AITurnLogOutcomeHandoffHuman || input.Outcome == models.AITurnLogOutcomeFallbackHandoff {
			candidates = append(candidates, snapshot.HandoffMessage)
		}
	}

	for _, c := range candidates {
		if c == nil {
			continue
		}
		if trimmed := strings.TrimSpace(*c); trimmed != "" {
			return &trimmed
		}
	}

	return nil
}

func resolveSystemNoteBody(input AITurnPersistenceInput, outcome string) string {
	candidates := []string{input.SystemNoteBody}
	if input.JEVTurn != nil {
		candidates = append(candidates, input.JEVTurn.SystemNoteBody)
	}
	if input.PreTurn != nil {
		candidates = append(candidates, input.PreTurn.SystemNoteBody)
	}

	for _, c := range candidates {
		if trimmed := strings.TrimSpace(c); trimmed != "" {
			return trimmed
		}
	}

	if outcome == models.AITurnLogOutcomeFallbackHandoff {
		return defaultFallbackHandoffNote
	}

	return defaultHandoffSystemNote
}

func resolveAIPauseReason(input AITurnPersistenceInput, turnReason *string, outcome string) string {
	candidates := []string{input.AIPauseReason}
	if input.PreTurn != nil {
		candidates = append(candidates, input.PreTurn.AIPauseReason)
	}
	if turnReason != nil {
		candidates = append(candidates, *turnReason)
	}
	candidates = append(candidates, outcome)

	for _, c := range candidates {
		if trimmed := strings.TrimSpace(c); trimmed != "" {
			return trimmed
		}
	}

	return models.AITurnLogOutcomeHandoffHuman
}

func resolveHandoffSystemEvent(input AITurnPersistenceInput, outcome, pauseReason string) string {
	switch outcome {
	case models.AITurnLogOutcomeHandoffHuman, models.AITurnLogOutcomeFallbackHandoff:
	default:
		return ""
	}

	if outcome == models.AITurnLogOutcomeFallbackHandoff {
		return models.SystemEventAIFallbackHandoff
	}

	if input.JEVTurn != nil {
		if code, ok := models.SanitizeSystemEventCode(input.JEVTurn.SystemNoteEvent); ok {
			return code
		}
		return models.SystemEventJEVHandoff
	}

	if input.PreTurn != nil {
		if code, ok := models.SanitizeSystemEventCode(input.PreTurn.SystemNoteEvent); ok {
			return code
		}
		if input.PreTurn.Decision == AIPreTurnDecisionHandoffHuman {
			return models.SystemEventMediaPolicyHandoff
		}
	}

	if isMediaPolicyHandoffReason(pauseReason) {
		return models.SystemEventMediaPolicyHandoff
	}

	switch strings.TrimSpace(input.SystemNoteBody) {
	case defaultJEVFallbackHandoffSystemNote, defaultJEVRetryLimitHandoffSystemNote, defaultFallbackHandoffNote:
		return models.SystemEventAIFallbackHandoff
	case defaultJEVHandoffSystemNote:
		return models.SystemEventJEVHandoff
	}

	return ""
}

func isMediaPolicyHandoffReason(reason string) bool {
	switch strings.TrimSpace(reason) {
	case PreTurnReasonMediaHandoffHuman,
		PreTurnReasonMediaVisionUnsupported,
		PreTurnReasonMediaAttachmentFailed:
		return true
	default:
		return false
	}
}

func shouldCheckTurnRace(outcome string) bool {
	switch outcome {
	case models.AITurnLogOutcomeSent,
		models.AITurnLogOutcomeHandoffHuman,
		models.AITurnLogOutcomeFallbackHandoff,
		models.AITurnLogOutcomeAskText:
		return true
	default:
		return false
	}
}

func detectTurnRace(
	ctx context.Context,
	tenantID int64,
	conv models.Conversation,
	triggerMessageID int64,
	triggerTimestamp *time.Time,
) (string, bool, error) {
	if conv.Status != models.ConversationStatusOpen {
		return RaceReasonConversationNotOpen, true, nil
	}
	if conv.AIPaused {
		return RaceReasonAIPaused, true, nil
	}
	if triggerMessageID > 0 && triggerTimestamp != nil && !triggerTimestamp.IsZero() {
		newer, err := hasNewerInboundMessage(ctx, tenantID, conv.ID, triggerMessageID, *triggerTimestamp)
		if err != nil {
			return "", false, err
		}
		if newer {
			return RaceReasonNewerInboundMessage, true, nil
		}
	}

	return "", false, nil
}

func resolvePersistenceTriggerTimestamp(
	ctx context.Context,
	tenantID int64,
	conversationID int64,
	triggerMessageID int64,
	provided *time.Time,
) (*time.Time, error) {
	if provided != nil && !provided.IsZero() {
		t := provided.UTC()
		return &t, nil
	}
	if triggerMessageID <= 0 {
		return nil, nil
	}

	msg, err := model.Query[models.Message]().
		WhereEq("tenant_id", tenantID).
		WhereEq("conversation_id", conversationID).
		WhereEq("id", triggerMessageID).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("ai turn persistence: load trigger message timestamp: %w", err)
	}

	t := msg.CreatedAt.UTC()
	return &t, nil
}

func createAIOutboundMessage(
	ctx context.Context,
	tenantID int64,
	conversationID int64,
	agentID *int64,
	body string,
	now time.Time,
) (models.Message, error) {
	senderType := models.MessageSenderTypeSystem
	var senderAgentID *int64
	if agentID != nil && *agentID > 0 {
		id := *agentID
		senderType = models.MessageSenderTypeAgent
		senderAgentID = &id
	}

	msg := models.Message{
		TenantID:        tenantID,
		UUID:            str.UUID7(),
		ConversationID:  conversationID,
		Direction:       models.MessageDirectionOutbound,
		SenderType:      senderType,
		SenderAgentID:   senderAgentID,
		Body:            body,
		DeliveryStatus:  models.MessageDeliveryStatusPending,
		ChannelMetadata: db.NewJSON(map[string]any{}),
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := model.Create(ctx, &msg); err != nil {
		return models.Message{}, fmt.Errorf("ai turn persistence: create outgoing message: %w", err)
	}

	return msg, nil
}

func buildHandoffSystemNoteMetadata(reason, systemEvent string) map[string]any {
	return models.MergeSystemEventMetadata(
		map[string]any{
			"ai_handoff": true,
			"reason":     reason,
		},
		systemEvent,
		map[string]any{
			models.SystemParamReason: reason,
		},
	)
}

func createHandoffSystemNote(
	ctx context.Context,
	tenantID int64,
	conversationID int64,
	body string,
	reason string,
	systemEvent string,
	now time.Time,
) (models.Message, error) {
	msg := models.Message{
		TenantID:        tenantID,
		UUID:            str.UUID7(),
		ConversationID:  conversationID,
		Direction:       models.MessageDirectionInternalNote,
		SenderType:      models.MessageSenderTypeSystem,
		SenderAgentID:   nil,
		Body:            body,
		DeliveryStatus:  models.MessageDeliveryStatusSent,
		ChannelMetadata: db.NewJSON(buildHandoffSystemNoteMetadata(reason, systemEvent)),
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := model.Create(ctx, &msg); err != nil {
		return models.Message{}, fmt.Errorf("ai turn persistence: create handoff system note: %w", err)
	}

	return msg, nil
}

func loadConversationBroadcastContext(
	ctx context.Context,
	tenantID int64,
	conv models.Conversation,
) (models.Inbox, models.Contact, *models.Agent, error) {
	inb, err := model.Query[models.Inbox]().
		WhereEq("tenant_id", tenantID).
		WhereEq("id", conv.InboxID).
		First(ctx)
	if err != nil {
		return models.Inbox{}, models.Contact{}, nil, fmt.Errorf("ai turn persistence: load inbox: %w", err)
	}

	contact, err := model.Query[models.Contact]().
		WhereEq("tenant_id", tenantID).
		WhereEq("id", conv.ContactID).
		First(ctx)
	if err != nil {
		return models.Inbox{}, models.Contact{}, nil, fmt.Errorf("ai turn persistence: load contact: %w", err)
	}

	var assignedAgent *models.Agent
	if conv.AssignedAgentID != nil {
		agent, agentErr := model.Query[models.Agent]().
			WhereEq("tenant_id", tenantID).
			WhereEq("id", *conv.AssignedAgentID).
			First(ctx)
		if agentErr != nil && !db.IsNotFound(agentErr) {
			return models.Inbox{}, models.Contact{}, nil, fmt.Errorf("ai turn persistence: load assigned agent: %w", agentErr)
		}
		if agentErr == nil {
			assignedAgent = &agent
		}
	}

	return inb, contact, assignedAgent, nil
}

func buildConversationUpdatedWithContext(
	ctx context.Context,
	tenantID int64,
	tenantUUID string,
	convUUID string,
	conv models.Conversation,
	updatedFields []string,
	now time.Time,
) (conversation.ConversationUpdated, error) {
	inb, contact, assignedAgent, err := loadConversationBroadcastContext(ctx, tenantID, conv)
	if err != nil {
		return conversation.ConversationUpdated{}, err
	}

	return buildConversationUpdatedEvent(tenantUUID, convUUID, conv, inb, contact, assignedAgent, updatedFields, now), nil
}

func buildConversationUpdatedEvent(
	tenantUUID string,
	convUUID string,
	conv models.Conversation,
	inb models.Inbox,
	contact models.Contact,
	assignedAgent *models.Agent,
	updatedFields []string,
	now time.Time,
) conversation.ConversationUpdated {
	ev := conversation.ConversationUpdated{
		TenantUUID:               tenantUUID,
		ConversationUUID:         convUUID,
		InboxUUID:                inb.UUID,
		ContactUUID:              contact.UUID,
		Status:                   conv.Status,
		InteractionType:          conv.InteractionType,
		MessagingWindowExpiresAt: conv.MessagingWindowExpiresAt,
		Subject:                  conv.Subject,
		UnreadCount:              conv.UnreadCount,
		UpdatedFields:            updatedFields,
		UpdatedAt:                now,
	}
	if assignedAgent != nil {
		ev.AgentUUID = assignedAgent.UUID
		ev.AgentKind = assignedAgent.Kind
	}

	return ev
}

func buildCommittedOutgoingMessage(
	tenantID int64,
	tenantUUID string,
	conversationID int64,
	conversationUUID string,
	msg models.Message,
) *CommittedOutgoingMessage {
	return &CommittedOutgoingMessage{
		TenantID:         tenantID,
		TenantUUID:       tenantUUID,
		ConversationID:   conversationID,
		ConversationUUID: conversationUUID,
		MessageID:        msg.ID,
		MessageUUID:      msg.UUID,
		Body:             msg.Body,
		Direction:        msg.Direction,
		SenderType:       msg.SenderType,
		DeliveryStatus:   msg.DeliveryStatus,
		CreatedAt:        msg.CreatedAt,
	}
}

func sanitizeTurnReason(raw string) *string {
	sanitized := models.SanitizeAITurnLogError(raw)
	if sanitized == nil {
		return nil
	}

	msg := *sanitized
	if utf8.RuneCountInString(msg) > maxPersistenceReasonRunes {
		runes := []rune(msg)
		msg = string(runes[:maxPersistenceReasonRunes-3]) + "..."
	}

	return &msg
}
