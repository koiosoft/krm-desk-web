package jobs

import (
	"context"
	"net/http"
	"sync"
	"time"

	"go.laravel.com/queue"

	"app/conversation"
	"app/inbox"
	"app/llm"
	"app/services"
	"app/ws"
)

var broadcasterOverrideMu sync.Mutex

// WithBroadcaster swaps the job broadcaster for the duration of a test and
// returns a closure that restores the previous override. Passing nil restores
// the ws.DefaultBroadcaster fallback.
func WithBroadcaster(b ws.Broadcaster) func() {
	broadcasterOverrideMu.Lock()
	defer broadcasterOverrideMu.Unlock()

	prev := broadcasterOverride.Load()
	if b == nil {
		broadcasterOverride.Store(nil)
	} else {
		broadcasterOverride.Store(&b)
	}

	return func() {
		broadcasterOverrideMu.Lock()
		defer broadcasterOverrideMu.Unlock()

		broadcasterOverride.Store(prev)
	}
}

// ResolveBroadcasterForTest exposes resolveBroadcaster to the external jobs_test
// package so the fallback and override behavior can be asserted directly.
func ResolveBroadcasterForTest() ws.Broadcaster {
	return resolveBroadcaster()
}

// PublishMessageSentForTest exposes publishMessageSent to the external
// jobs_test package so the post-COMMIT wrapper can be exercised offline.
func PublishMessageSentForTest(ctx context.Context, sent conversation.MessageSent) error {
	return publishMessageSent(ctx, sent)
}

// PublishMessageReceivedForTest exposes publishMessageReceived to the external
// jobs_test package so the post-COMMIT wrapper can be exercised offline.
func PublishMessageReceivedForTest(ctx context.Context, received conversation.MessageReceived) error {
	return publishMessageReceived(ctx, received)
}

// PublishAttachmentUpdatedForTest exposes publishAttachmentUpdated to the
// external jobs_test package so the post-COMMIT wrapper can be exercised offline.
func PublishAttachmentUpdatedForTest(ctx context.Context, updated conversation.AttachmentUpdated) error {
	return publishAttachmentUpdated(ctx, updated)
}

// PublishAvailabilityUpdatedForTest exposes publishAvailabilityUpdated to the
// external jobs_test package so the offline-agent emission can be exercised offline.
func PublishAvailabilityUpdatedForTest(ctx context.Context, ev ws.AvailabilityUpdated) error {
	return publishAvailabilityUpdated(ctx, ev)
}

// ExecuteAITurnPostCommitWorkForTest exposes executeAITurnPostCommitWork to the
// external jobs_test package so the dispatcher callbacks can be exercised offline.
func ExecuteAITurnPostCommitWorkForTest(ctx context.Context, work services.AITurnPostCommitWork) error {
	return executeAITurnPostCommitWork(ctx, work)
}

func WithChannelDriverRegistry(reg *inbox.Registry) func() {
	prev := resolveChannelDriver
	if reg == nil {
		resolveChannelDriver = inbox.Driver
	} else {
		resolveChannelDriver = reg.Driver
	}

	return func() {
		resolveChannelDriver = prev
	}
}

func WithMediaStorage(storage services.MediaStorage) func() {
	prev := overrideMediaStorage
	overrideMediaStorage = storage

	return func() {
		overrideMediaStorage = prev
	}
}

func WithLLMRegistry(reg *llm.Registry) func() {
	prev := overrideLLMRegistry
	overrideLLMRegistry = reg

	return func() {
		overrideLLMRegistry = prev
	}
}

func WithLLMHTTPClient(client *http.Client) func() {
	prev := overrideLLMClient
	overrideLLMClient = client

	return func() {
		overrideLLMClient = prev
	}
}

func WithKnowledgeRetriever(retriever services.KnowledgeRetriever) func() {
	prev := overrideKnowledgeRetr
	overrideKnowledgeRetr = retriever

	return func() {
		overrideKnowledgeRetr = prev
	}
}

// ResolveInboundEventTimeForTest exposes resolveInboundEventTime to the
// external jobs_test package so the inclusive [now-24h, now] clamp can be
// unit-tested directly with a frozen reference time.
func ResolveInboundEventTimeForTest(j ProcessIncomingMessageJob, fallback time.Time) time.Time {
	return resolveInboundEventTime(j, fallback)
}

// SanitizedQueueErrorForTest exposes sanitizedQueueError to jobs_test.
func SanitizedQueueErrorForTest(sanitized *string) error {
	return sanitizedQueueError(sanitized)
}

// SanitizedTurnErrorForTest exposes sanitizedTurnError to jobs_test.
func SanitizedTurnErrorForTest(existing *string, err error) *string {
	return sanitizedTurnError(existing, err)
}

// WithCloseAbandonedForTenant swaps the per-tenant inactivity closure function
// for failure-isolation tests and returns a restore closure.
func WithCloseAbandonedForTenant(fn func(context.Context, services.CloseAbandonedInput) (services.CloseAbandonedResult, error)) func() {
	prev := closeAbandonedForTenant
	if fn == nil {
		closeAbandonedForTenant = services.CloseAbandonedConversationsForTenant
	} else {
		closeAbandonedForTenant = fn
	}

	return func() {
		closeAbandonedForTenant = prev
	}
}

// WithRecoverStuckOutboundForTenant swaps the per-tenant stuck-outbound
// recovery function for failure-isolation tests and returns a restore closure.
func WithRecoverStuckOutboundForTenant(fn func(context.Context, services.RecoverOutboundInput) (services.RecoverOutboundResult, error)) func() {
	prev := recoverStuckOutboundForTenant
	if fn == nil {
		recoverStuckOutboundForTenant = services.RecoverStuckOutboundMessagesForTenant
	} else {
		recoverStuckOutboundForTenant = fn
	}

	return func() {
		recoverStuckOutboundForTenant = prev
	}
}

// WithDispatchOutboundMessage swaps the post-COMMIT SendOutgoingMessageJob
// dispatcher for failure-isolation tests and returns a restore closure.
func WithDispatchOutboundMessage(fn func(context.Context, SendOutgoingMessageJob) error) func() {
	prev := dispatchOutboundMessage
	if fn == nil {
		dispatchOutboundMessage = func(ctx context.Context, job SendOutgoingMessageJob) error {
			_, err := queue.Dispatch(ctx, job)
			return err
		}
	} else {
		dispatchOutboundMessage = fn
	}

	return func() {
		dispatchOutboundMessage = prev
	}
}

// WithReconcileMissedAITurnsForTenant swaps the per-tenant AI turn
// reconciliation function for failure-isolation tests and returns a restore
// closure.
func WithReconcileMissedAITurnsForTenant(fn func(context.Context, services.ReconcileMissedAITurnsInput) (services.ReconcileMissedAITurnsResult, error)) func() {
	prev := reconcileMissedAITurnsForTenant
	if fn == nil {
		reconcileMissedAITurnsForTenant = services.ReconcileMissedAITurnsForTenant
	} else {
		reconcileMissedAITurnsForTenant = fn
	}

	return func() {
		reconcileMissedAITurnsForTenant = prev
	}
}

// WithDispatchMissedAITurn swaps the post-COMMIT DispatchAITurn caller for
// failure-isolation tests and returns a restore closure.
func WithDispatchMissedAITurn(fn func(context.Context, services.AITurnDispatchInput, services.EligibleAITurnConfig, services.AITurnJobBuilder) (queue.JobID, error)) func() {
	prev := dispatchMissedAITurn
	if fn == nil {
		dispatchMissedAITurn = func(
			ctx context.Context,
			input services.AITurnDispatchInput,
			cfg services.EligibleAITurnConfig,
			buildJob services.AITurnJobBuilder,
		) (queue.JobID, error) {
			return services.DispatchAITurn(ctx, input, cfg, buildJob)
		}
	} else {
		dispatchMissedAITurn = fn
	}

	return func() {
		dispatchMissedAITurn = prev
	}
}
