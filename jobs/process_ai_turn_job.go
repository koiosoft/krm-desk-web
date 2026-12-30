package jobs

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/queue"

	appconfig "app/config"
	"app/conversation"
	"app/llm"
	"app/models"
	"app/services"
	"app/ws"
)

const (
	aiAttachmentWaitRetryDelay = 2 * time.Second
	aiAttachmentWaitRetryFor   = 2 * time.Minute
	aiTurnUniqueFor            = time.Duration(appconfig.DefaultAIReconcileGraceSeconds)*time.Second + aiAttachmentWaitRetryFor + time.Minute
	aiTurnMaxErrors            = 1
	emptyPrimaryResponseError  = "ai generation: primary provider returned empty response"
)

var (
	overrideLLMRegistry   *llm.Registry
	overrideLLMClient     *http.Client
	overrideKnowledgeRetr services.KnowledgeRetriever
)

// ProcessAITurnJob orchestrates a delayed AI conversation turn:
// Tx1 coalescing/Pre-Turn evaluation, non-transactional primary generation and
// optional JEV supervision (with at most one retry), Tx2 race-safe persistence,
// and explicit post-commit SendOutgoingMessageJob dispatch and Reverb broadcasts.
type ProcessAITurnJob struct {
	TenantID          int64     `json:"tenant_id"`
	TenantUUID        string    `json:"tenant_uuid"`
	ConversationID    int64     `json:"conversation_id"`
	ConversationUUID  string    `json:"conversation_uuid"`
	TriggerMessageID  int64     `json:"trigger_message_id"`
	EnqueuedAt        time.Time `json:"enqueued_at"`
	MediaAttachmentID int64     `json:"media_attachment_id,omitzero"`
}

func (ProcessAITurnJob) JobOptions() queue.Options {
	return queue.Options{
		RetryFor:  aiAttachmentWaitRetryFor,
		MaxErrors: aiTurnMaxErrors,
		UniqueFor: aiTurnUniqueFor,
	}
}

func (j ProcessAITurnJob) UniqueID() string {
	if j.MediaAttachmentID > 0 {
		return fmt.Sprintf("%d:%d:media:%d", j.TenantID, j.TriggerMessageID, j.MediaAttachmentID)
	}
	return fmt.Sprintf("%d:%d", j.TenantID, j.TriggerMessageID)
}

func (j ProcessAITurnJob) Handle(ctx context.Context) error {
	if ctx == nil {
		return queue.Fail(errors.New("process ai turn: context is required"))
	}

	tenantUUID := strings.TrimSpace(j.TenantUUID)
	convUUID := strings.TrimSpace(j.ConversationUUID)
	if j.TenantID <= 0 {
		return queue.Fail(errors.New("process ai turn: tenant_id must be positive"))
	}
	if tenantUUID == "" {
		return queue.Fail(errors.New("process ai turn: tenant_uuid is required"))
	}
	if j.ConversationID <= 0 {
		return queue.Fail(errors.New("process ai turn: conversation_id must be positive"))
	}
	if j.TriggerMessageID <= 0 {
		return queue.Fail(errors.New("process ai turn: trigger_message_id must be positive"))
	}
	if db.InTransaction(ctx) {
		return queue.Fail(services.ErrPersistenceInsideTransaction)
	}

	preTurn, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
		TenantID:         j.TenantID,
		TenantUUID:       tenantUUID,
		ConversationID:   j.ConversationID,
		ConversationUUID: convUUID,
		TriggerMessageID: j.TriggerMessageID,
		EnqueuedAt:       j.EnqueuedAt,
		RetryCount:       models.AITurnLogRetryNone,
	})
	if err != nil {
		return err
	}

	switch preTurn.Decision {
	case services.AIPreTurnDecisionNoop, services.AIPreTurnDecisionSkipped:
		return nil

	case services.AIPreTurnDecisionWaitAttachment:
		return queue.Release(aiAttachmentWaitRetryDelay)

	case services.AIPreTurnDecisionHandoffHuman, services.AIPreTurnDecisionAskText:
		return j.persistAndDispatch(ctx, services.AITurnPersistenceInput{
			TenantID:         j.TenantID,
			TenantUUID:       tenantUUID,
			ConversationID:   j.ConversationID,
			ConversationUUID: resolveJobConversationUUID(convUUID, preTurn.Snapshot),
			TriggerMessageID: j.TriggerMessageID,
			RetryCount:       models.AITurnLogRetryNone,
			Snapshot:         preTurn.Snapshot,
			PreTurn:          &preTurn,
		})

	case services.AIPreTurnDecisionProceed:
		if preTurn.Snapshot == nil || !preTurn.ShouldCallLLM {
			return queue.Fail(services.ErrInvalidPrimarySnapshot)
		}

	default:
		return queue.Fail(fmt.Errorf("process ai turn: unsupported pre-turn decision %q", preTurn.Decision))
	}

	snapshot := preTurn.Snapshot.Clone()
	resolvedConvUUID := resolveJobConversationUUID(convUUID, &snapshot)
	mediaStorage, maxMediaBytes := resolveAIMediaDeps(ctx)

	retrievalQuery := buildCoalescedRetrievalQuery(snapshot)
	retrievalRes, retrievalErr := resolveKnowledgeRetriever().Retrieve(ctx, services.KnowledgeRetrievalInput{
		TenantID:      j.TenantID,
		AIProfileID:   snapshot.AIProfileID,
		Query:         retrievalQuery,
		EmbedRegistry: overrideLLMRegistry,
		HTTPClient:    overrideLLMClient,
	})
	if retrievalErr != nil {
		return j.persistRetrievalError(ctx, tenantUUID, resolvedConvUUID, &snapshot, &preTurn, retrievalErr)
	}
	knowledge := &retrievalRes

	primaryResult, primaryErr := services.GeneratePrimaryResponse(ctx, services.PrimaryGenerationInput{
		Snapshot:        snapshot,
		Knowledge:       knowledge,
		PriorRetryCount: models.AITurnLogRetryNone,
		Registry:        overrideLLMRegistry,
		HTTPClient:      overrideLLMClient,
		MediaStorage:    mediaStorage,
		MaxMediaBytes:   maxMediaBytes,
	})
	if primaryErr != nil {
		return j.persistPrimaryError(ctx, tenantUUID, resolvedConvUUID, &snapshot, &preTurn, knowledge, &primaryResult, primaryErr)
	}
	if strings.TrimSpace(primaryResult.Content) == "" {
		emptyErr := errors.New(emptyPrimaryResponseError)
		msg := emptyErr.Error()
		primaryResult.SanitizedError = &msg
		return j.persistPrimaryError(ctx, tenantUUID, resolvedConvUUID, &snapshot, &preTurn, knowledge, &primaryResult, emptyErr)
	}

	if !snapshot.JEVEnabled {
		return j.persistAndDispatch(ctx, services.AITurnPersistenceInput{
			TenantID:         j.TenantID,
			TenantUUID:       tenantUUID,
			ConversationID:   j.ConversationID,
			ConversationUUID: resolvedConvUUID,
			TriggerMessageID: j.TriggerMessageID,
			RetryCount:       primaryResult.RetryCount,
			Snapshot:         &snapshot,
			PreTurn:          &preTurn,
			Knowledge:        knowledge,
			Generation:       &primaryResult,
		})
	}

	jevResult, jevErr := services.SuperviseTurn(ctx, services.JEVTurnInput{
		Snapshot:          snapshot,
		InitialGeneration: primaryResult,
		Knowledge:         knowledge,
		Registry:          overrideLLMRegistry,
		HTTPClient:        overrideLLMClient,
		MediaStorage:      mediaStorage,
		MaxMediaBytes:     maxMediaBytes,
	})
	if jevErr != nil {
		return j.persistJEVError(ctx, tenantUUID, resolvedConvUUID, &snapshot, &preTurn, knowledge, &primaryResult, &jevResult, jevErr)
	}
	if jevResult.TurnLogOutcome == models.AITurnLogOutcomeSent && strings.TrimSpace(jevResult.ResponseText) == "" {
		emptyErr := errors.New(emptyPrimaryResponseError)
		msg := emptyErr.Error()
		jevResult.TurnLogOutcome = models.AITurnLogOutcomeError
		jevResult.SanitizedError = &msg
		return j.persistJEVError(ctx, tenantUUID, resolvedConvUUID, &snapshot, &preTurn, knowledge, &primaryResult, &jevResult, emptyErr)
	}

	return j.persistAndDispatch(ctx, services.AITurnPersistenceInput{
		TenantID:         j.TenantID,
		TenantUUID:       tenantUUID,
		ConversationID:   j.ConversationID,
		ConversationUUID: resolvedConvUUID,
		TriggerMessageID: j.TriggerMessageID,
		RetryCount:       jevResult.RetryCount,
		Snapshot:         &snapshot,
		PreTurn:          &preTurn,
		Knowledge:        knowledge,
		JEVTurn:          &jevResult,
	})
}

func (j ProcessAITurnJob) persistAndDispatch(ctx context.Context, input services.AITurnPersistenceInput) error {
	persisted, err := services.PersistAITurn(ctx, input)
	if err != nil {
		return err
	}
	if persisted.DiscardedRace {
		return nil
	}

	return executeAITurnPostCommitWork(ctx, persisted.PostCommit)
}

func (j ProcessAITurnJob) persistRetrievalError(
	ctx context.Context,
	tenantUUID string,
	convUUID string,
	snapshot *services.AIPreTurnSnapshot,
	preTurn *services.AIPreTurnResult,
	retErr error,
) error {
	lastErr := services.SanitizeKnowledgeRetrievalError(retErr)
	if lastErr == nil {
		lastErr = sanitizedTurnError(nil, retErr)
	}
	persistCtx := persistErrorContext(ctx)

	_, persistErr := services.PersistAITurn(persistCtx, services.AITurnPersistenceInput{
		TenantID:         j.TenantID,
		TenantUUID:       tenantUUID,
		ConversationID:   j.ConversationID,
		ConversationUUID: convUUID,
		TriggerMessageID: j.TriggerMessageID,
		RetryCount:       models.AITurnLogRetryNone,
		Snapshot:         snapshot,
		PreTurn:          preTurn,
		Outcome:          models.AITurnLogOutcomeError,
		LastError:        lastErr,
	})
	failErr := queue.Fail(sanitizedQueueError(lastErr))
	if persistErr != nil {
		return errors.Join(failErr, persistErr)
	}

	return failErr
}

func (j ProcessAITurnJob) persistPrimaryError(
	ctx context.Context,
	tenantUUID string,
	convUUID string,
	snapshot *services.AIPreTurnSnapshot,
	preTurn *services.AIPreTurnResult,
	knowledge *services.KnowledgeRetrievalResult,
	primaryResult *services.PrimaryGenerationResult,
	primaryErr error,
) error {
	lastErr := sanitizedTurnError(primaryResult.SanitizedError, primaryErr)
	persistCtx := persistErrorContext(ctx)

	_, persistErr := services.PersistAITurn(persistCtx, services.AITurnPersistenceInput{
		TenantID:         j.TenantID,
		TenantUUID:       tenantUUID,
		ConversationID:   j.ConversationID,
		ConversationUUID: convUUID,
		TriggerMessageID: j.TriggerMessageID,
		RetryCount:       primaryResult.RetryCount,
		Snapshot:         snapshot,
		PreTurn:          preTurn,
		Knowledge:        knowledge,
		Generation:       primaryResult,
		Outcome:          models.AITurnLogOutcomeError,
		LastError:        lastErr,
	})
	failErr := queue.Fail(sanitizedQueueError(lastErr))
	if persistErr != nil {
		return errors.Join(failErr, persistErr)
	}

	return failErr
}

func (j ProcessAITurnJob) persistJEVError(
	ctx context.Context,
	tenantUUID string,
	convUUID string,
	snapshot *services.AIPreTurnSnapshot,
	preTurn *services.AIPreTurnResult,
	knowledge *services.KnowledgeRetrievalResult,
	primaryResult *services.PrimaryGenerationResult,
	jevResult *services.JEVTurnResult,
	jevErr error,
) error {
	var existingSanitized *string
	if jevResult != nil {
		existingSanitized = jevResult.SanitizedError
	}
	lastErr := sanitizedTurnError(existingSanitized, jevErr)
	persistCtx := persistErrorContext(ctx)

	input := services.AITurnPersistenceInput{
		TenantID:         j.TenantID,
		TenantUUID:       tenantUUID,
		ConversationID:   j.ConversationID,
		ConversationUUID: convUUID,
		TriggerMessageID: j.TriggerMessageID,
		Snapshot:         snapshot,
		PreTurn:          preTurn,
		Knowledge:        knowledge,
		Outcome:          models.AITurnLogOutcomeError,
		LastError:        lastErr,
	}
	if jevResult != nil && jevResult.TurnLogOutcome == models.AITurnLogOutcomeError {
		input.RetryCount = jevResult.RetryCount
		input.JEVTurn = jevResult
	} else {
		input.RetryCount = primaryResult.RetryCount
		input.Generation = primaryResult
	}

	_, persistErr := services.PersistAITurn(persistCtx, input)
	failErr := queue.Fail(sanitizedQueueError(lastErr))
	if persistErr != nil {
		return errors.Join(failErr, persistErr)
	}

	return failErr
}

func executeAITurnPostCommitWork(ctx context.Context, work services.AITurnPostCommitWork) error {
	if !work.HasWork() {
		return nil
	}

	return services.ExecuteAITurnPostCommitWork(ctx, work, services.AITurnPostCommitDispatchers{
		DispatchOutgoingMessage: func(execCtx context.Context, out services.CommittedOutgoingMessage) error {
			_, err := queue.Dispatch(execCtx, SendOutgoingMessageJob{
				TenantID:   out.TenantID,
				TenantUUID: out.TenantUUID,
				MessageID:  out.MessageID,
			})
			return err
		},
		PublishInternalNote: func(execCtx context.Context, note services.CommittedInternalNote) error {
			wsNote := ws.NewInternalNote(
				note.TenantUUID,
				note.ConversationUUID,
				note.InboxUUID,
				note.Message,
				nil,
			)
			return resolveBroadcaster().PublishInternalNote(execCtx, wsNote)
		},
		PublishConversationUpdated: func(execCtx context.Context, ev conversation.ConversationUpdated) error {
			return resolveBroadcaster().PublishConversationUpdated(execCtx, ev)
		},
	})
}

func resolveKnowledgeRetriever() services.KnowledgeRetriever {
	if overrideKnowledgeRetr != nil {
		return overrideKnowledgeRetr
	}

	return services.NewPostgresHybridKnowledgeRetriever()
}

func buildCoalescedRetrievalQuery(snapshot services.AIPreTurnSnapshot) string {
	if len(snapshot.Messages) == 0 {
		return ""
	}

	endIdx := len(snapshot.Messages) - 1
	if snapshot.TriggerMessageID > 0 {
		for i := len(snapshot.Messages) - 1; i >= 0; i-- {
			if snapshot.Messages[i].ID == snapshot.TriggerMessageID {
				endIdx = i
				break
			}
		}
	}

	var coalesced []string
	for i := endIdx; i >= 0; i-- {
		msg := snapshot.Messages[i]
		if msg.Direction == models.MessageDirectionOutbound {
			break
		}
		if msg.Direction == models.MessageDirectionInbound {
			coalesced = append(coalesced, msg.Body)
		}
	}
	if len(coalesced) == 0 {
		return ""
	}

	slices.Reverse(coalesced)
	return services.ConcatCoalescedRetrievalQuery(coalesced, services.DefaultMaxRetrievalQueryRunes)
}

func resolveJobConversationUUID(convUUID string, snapshot *services.AIPreTurnSnapshot) string {
	if convUUID != "" {
		return convUUID
	}
	if snapshot != nil {
		return strings.TrimSpace(snapshot.ConversationUUID)
	}

	return ""
}

func resolveAIMediaDeps(ctx context.Context) (services.MediaStorage, int64) {
	var mediaStorage services.MediaStorage
	if _, storage, err := resolveAttachmentStorage(ctx); err == nil {
		mediaStorage = storage
	}

	maxBytes := services.DefaultMaxAttachmentBytes
	if n, err := resolveMaxAttachmentBytesForJob(ctx); err == nil && n > 0 {
		maxBytes = n
	}

	return mediaStorage, maxBytes
}

func persistErrorContext(ctx context.Context) context.Context {
	if ctx.Err() != nil {
		return context.WithoutCancel(ctx)
	}

	return ctx
}

func sanitizedTurnError(existing *string, err error) *string {
	if existing != nil && strings.TrimSpace(*existing) != "" {
		return models.SanitizeAITurnLogError(*existing)
	}
	if err != nil {
		return models.SanitizeAITurnLogError(err.Error())
	}

	return nil
}

func sanitizedQueueError(sanitized *string) error {
	if sanitized != nil && strings.TrimSpace(*sanitized) != "" {
		return errors.New(*sanitized)
	}

	return errors.New("process ai turn: failed")
}
