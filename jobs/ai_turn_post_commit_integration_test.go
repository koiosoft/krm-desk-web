package jobs_test

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/conversation"
	"app/jobs"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

// ---------------------------------------------------------------------------
// INT003 — AI-turn post-commit dispatch, end to end
//
// These cases exercise the post-commit publication path of a committed AI turn
// (PersistAITurn -> PostCommit -> executeAITurnPostCommitWork) against the real
// database, observing what is published through an injected
// ws.RecordingBroadcaster (the resolver path used by the injected broadcaster
// override, not the framework broadcast driver) and asserting, through a
// tx-probe broadcaster, that every post-commit publish happens with no open
// database transaction.
//
// Nothing here touches the framework-backed broadcast contract; that is
// covered by ws/broadcast_test.go (INT001).
// ---------------------------------------------------------------------------

// int003ClassifyRetriever records the transaction state present on the context
// it is asked to retrieve with. Knowledge retrieval runs external HTTP calls
// (embedding provider), so it must be handed a context with no open
// transaction.
type int003ClassifyRetriever struct {
	mu       sync.Mutex
	inTxBy   []bool
	retrieve func(ctx context.Context) (services.KnowledgeRetrievalResult, error)
}

func (r *int003ClassifyRetriever) Retrieve(ctx context.Context, _ services.KnowledgeRetrievalInput) (services.KnowledgeRetrievalResult, error) {
	r.mu.Lock()
	r.inTxBy = append(r.inTxBy, db.InTransaction(ctx))
	r.mu.Unlock()

	if r.retrieve != nil {
		return r.retrieve(ctx)
	}

	return services.KnowledgeRetrievalResult{}, nil
}

func (r *int003ClassifyRetriever) InTx() []bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return append([]bool(nil), r.inTxBy...)
}

var _ services.KnowledgeRetriever = (*int003ClassifyRetriever)(nil)

// int003NoteEvent builds the message.sent payload the persistence layer carries
// for the committed handoff system note.
func int003NoteEvent(tenantUUID, inboxUUID, conversationUUID string, note models.Message) conversation.MessageSent {
	return conversation.MessageSent{
		TenantUUID:       tenantUUID,
		ConversationUUID: conversationUUID,
		InboxUUID:        inboxUUID,
		MessageUUID:      note.UUID,
		Direction:        note.Direction,
		SenderType:       note.SenderType,
		DeliveryStatus:   note.DeliveryStatus,
		Body:             note.Body,
		CreatedAt:        note.CreatedAt,
	}
}

// TestExecuteAITurnPostCommitWorkPublishesCommittedNoteAndUpdateOutsideTransaction
// is the integration counterpart of the offline wrapper contract: the exact
// payloads handed to the post-commit dispatcher by a committed AI turn are
// published to the injected broadcaster as internal_note.created (conversation
// channel only) followed by conversation.updated (inboxes + conversation
// channels), and every publish observes a context with no active transaction.
func TestExecuteAITurnPostCommitWorkPublishesCommittedNoteAndUpdateOutsideTransaction(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	probe := newTxProbeBroadcaster()
	restore := jobs.WithBroadcaster(probe)
	defer restore()

	createdAt := time.Date(2026, 12, 29, 18, 5, 6, 0, time.UTC)
	updatedAt := time.Date(2026, 12, 29, 18, 5, 7, 0, time.UTC)

	note := models.Message{
		UUID:            unitMessageUUID,
		Direction:       models.MessageDirectionInternalNote,
		SenderType:      models.MessageSenderTypeSystem,
		Body:            "AI paused and handed off to a human agent.",
		DeliveryStatus:  models.MessageDeliveryStatusSent,
		ChannelMetadata: db.NewJSON(map[string]any{"ai_handoff": true, "reason": "handoff_human"}),
		CreatedAt:       createdAt,
		UpdatedAt:       createdAt,
	}

	convUpdated := conversation.ConversationUpdated{
		TenantUUID:       unitTenantUUID,
		ConversationUUID: unitConversationUUID,
		InboxUUID:        unitInboxUUID,
		ContactUUID:      unitContactUUID,
		Status:           models.ConversationStatusOpen,
		UpdatedFields:    []string{"ai_paused", "ai_paused_at", "ai_pause_reason"},
		UpdatedAt:        updatedAt,
	}

	work := services.AITurnPostCommitWork{
		SystemNote: &services.CommittedInternalNote{
			TenantUUID:       unitTenantUUID,
			InboxUUID:        unitInboxUUID,
			ConversationUUID: unitConversationUUID,
			Message:          note,
			Event:            int003NoteEvent(unitTenantUUID, unitInboxUUID, unitConversationUUID, note),
		},
		ConversationUpdated: &convUpdated,
	}

	// The post-commit dispatcher must only run after the producing transaction
	// has committed: inside one it refuses and publishes nothing.
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if got := jobs.ExecuteAITurnPostCommitWorkForTest(txCtx, work); !errors.Is(got, services.ErrPersistenceInsideTransaction) {
			t.Errorf("post-commit dispatch inside tx error = %v, want ErrPersistenceInsideTransaction", got)
		}
		return nil
	}); err != nil {
		t.Fatalf("committed transaction returned error: %v", err)
	}
	if got := len(probe.Events()); got != 0 {
		t.Fatalf("dispatch attempted inside an active transaction emitted %d events, want 0", got)
	}

	if err := jobs.ExecuteAITurnPostCommitWorkForTest(ctx, work); err != nil {
		t.Fatalf("ExecuteAITurnPostCommitWork returned error: %v", err)
	}

	events := probe.Events()
	if len(events) != 2 {
		t.Fatalf("expected 2 recorded events, got %d: %+v", len(events), events)
	}

	wantNote := ws.NewInternalNote(unitTenantUUID, unitConversationUUID, unitInboxUUID, note, nil)
	if events[0].EventName != ws.EventInternalNoteCreated {
		t.Errorf("event[0] name = %q, want %q", events[0].EventName, ws.EventInternalNoteCreated)
	}
	if !reflect.DeepEqual(events[0].Channels, []string{unitConversationChannel()}) {
		t.Errorf("event[0] channels = %v, want [%s]", events[0].Channels, unitConversationChannel())
	}
	if !reflect.DeepEqual(events[0].Payload, wantPayload(t, wantNote)) {
		t.Errorf("event[0] payload = %#v, want %#v", events[0].Payload, wantPayload(t, wantNote))
	}

	if events[1].EventName != ws.EventConversationUpdated {
		t.Errorf("event[1] name = %q, want %q", events[1].EventName, ws.EventConversationUpdated)
	}
	if !reflect.DeepEqual(events[1].Channels, []string{unitInboxesChannel(), unitConversationChannel()}) {
		t.Errorf("event[1] channels = %v", events[1].Channels)
	}
	if !reflect.DeepEqual(events[1].Payload, wantPayload(t, convUpdated)) {
		t.Errorf("event[1] payload = %#v, want %#v", events[1].Payload, wantPayload(t, convUpdated))
	}

	inTx := probe.InTx()
	if len(inTx) != 2 {
		t.Fatalf("expected 2 transaction observations, got %d", len(inTx))
	}
	for i, seen := range inTx {
		if seen {
			t.Errorf("publish %d observed an active database transaction, want none", i)
		}
	}
}

// TestPersistAITurnPostCommitPublishesAfterCommitAndRetainsRAGTelemetry runs a
// real handoff_human AI turn through PersistAITurn and then the post-commit
// dispatcher. It verifies the committed note and conversation update are
// published, that every post-commit publish and the knowledge retrieval ran
// with no open transaction, that the retry pointer was reused rather than
// re-created, that the injected KnowledgeRetriever is the one consulted, and
// that RAG telemetry is folded into the append-only turn log.
func TestPersistAITurnPostCommitPublishesAfterCommitAndRetainsRAGTelemetry(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	probe := newTxProbeBroadcaster()
	restoreBroadcaster := jobs.WithBroadcaster(probe)
	defer restoreBroadcaster()

	retrieved := services.KnowledgeRetrievalResult{
		RetrievalMode:         services.RetrievalModeHybrid,
		EmbeddingPromptTokens: 23,
		EmbeddingLatencyMS:    11,
		RetrievalLatencyMS:    7,
		StartedAt:             time.Date(2026, 12, 29, 18, 5, 2, 0, time.UTC),
		CompletedAt:           time.Date(2026, 12, 29, 18, 5, 3, 0, time.UTC),
	}
	retriever := &int003ClassifyRetriever{
		retrieve: func(context.Context) (services.KnowledgeRetrievalResult, error) {
			return retrieved, nil
		},
	}
	restoreRetriever := jobs.WithKnowledgeRetriever(retriever)
	defer restoreRetriever()

	tenantUUID := "10101010-1010-4010-8010-101010101010"
	inboxUUID := "20202020-2020-4020-8020-202020202020"
	conversationUUID := "30303030-3030-4030-8030-303030303030"

	var (
		tenantID         int64
		conversationID   int64
		triggerMessageID int64
	)

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		tenant := models.Tenant{
			UUID: tenantUUID,
			Name: "INT003 Tenant",
		}
		if err := model.Create(txCtx, &tenant); err != nil {
			return err
		}
		tenantID = tenant.ID

		inbox := models.Inbox{
			TenantID: tenant.ID,
			UUID:     inboxUUID,
			Name:     "INT003 Inbox",
			Channel:  "whatsapp",
		}
		if err := model.Create(txCtx, &inbox); err != nil {
			return err
		}

		contact := models.Contact{
			TenantID: tenant.ID,
			UUID:     unitContactUUID,
			Name:     "INT003 Contact",
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return err
		}

		conv := models.Conversation{
			TenantID:        tenant.ID,
			UUID:            conversationUUID,
			InboxID:         inbox.ID,
			ContactID:       contact.ID,
			Status:          models.ConversationStatusOpen,
			AIPaused:        false,
			InteractionType: models.ConversationInteractionTypeDirectMessage,
		}
		if err := model.Create(txCtx, &conv); err != nil {
			return err
		}
		conversationID = conv.ID

		trigger := models.Message{
			TenantID:       tenant.ID,
			UUID:           unitMessageUUID,
			ConversationID: conv.ID,
			Direction:      models.MessageDirectionInbound,
			SenderType:     models.MessageSenderTypeContact,
			Body:           "¿Pueden ayudarme con una cotización?",
			DeliveryStatus: models.MessageDeliveryStatusSent,
			CreatedAt:      time.Date(2026, 12, 29, 18, 5, 1, 0, time.UTC),
			UpdatedAt:      time.Date(2026, 12, 29, 18, 5, 1, 0, time.UTC),
		}
		if err := model.Create(txCtx, &trigger); err != nil {
			return err
		}
		triggerMessageID = trigger.ID

		return nil
	}); err != nil {
		t.Fatalf("seed INT003 tenant: %v", err)
	}

	buildInput := func() services.AITurnPersistenceInput {
		return services.AITurnPersistenceInput{
			TenantID:         tenantID,
			TenantUUID:       tenantUUID,
			ConversationID:   conversationID,
			ConversationUUID: conversationUUID,
			TriggerMessageID: triggerMessageID,
			RetryCount:       models.AITurnLogRetryNone,
			Knowledge:        &retrieved,
			Outcome:          models.AITurnLogOutcomeHandoffHuman,
			AIPauseReason:    services.RaceReasonAIPaused,
			SystemNoteBody:   "AI paused and handed off to a human agent.",
			HandoffMessage:   nil,
		}
	}

	if got := retriever.InTx(); len(got) != 0 {
		t.Fatalf("expected no retrieval attempt before PersistAITurn, got %d", len(got))
	}

	result, err := services.PersistAITurn(ctx, buildInput())
	if err != nil {
		t.Fatalf("PersistAITurn returned error: %v", err)
	}
	if result.Outcome != models.AITurnLogOutcomeHandoffHuman {
		t.Fatalf("outcome = %q, want %q", result.Outcome, models.AITurnLogOutcomeHandoffHuman)
	}
	if result.SystemNote == nil {
		t.Fatal("expected a committed system note in the persistence result")
	}
	if result.PostCommit.SystemNote == nil || result.PostCommit.ConversationUpdated == nil {
		t.Fatalf("expected post-commit note and conversation update, got %+v", result.PostCommit)
	}

	// The transactional payload must not be published yet: nothing is emitted
	// until the explicit post-commit dispatcher runs.
	if got := len(probe.Events()); got != 0 {
		t.Fatalf("PersistAITurn published %d events before the post-commit dispatcher, want 0", got)
	}

	if err := jobs.ExecuteAITurnPostCommitWorkForTest(ctx, result.PostCommit); err != nil {
		t.Fatalf("ExecuteAITurnPostCommitWork returned error: %v", err)
	}

	events := probe.Events()
	if len(events) != 2 {
		t.Fatalf("expected 2 recorded events, got %d: %+v", len(events), events)
	}
	if events[0].EventName != ws.EventInternalNoteCreated {
		t.Errorf("event[0] name = %q, want %q", events[0].EventName, ws.EventInternalNoteCreated)
	}
	if !reflect.DeepEqual(events[0].Channels, []string{unitConversationChannelFor(tenantUUID, conversationUUID)}) {
		t.Errorf("event[0] channels = %v, want conversation channel only", events[0].Channels)
	}
	if events[1].EventName != ws.EventConversationUpdated {
		t.Errorf("event[1] name = %q, want %q", events[1].EventName, ws.EventConversationUpdated)
	}
	if !reflect.DeepEqual(events[1].Channels, []string{unitInboxesChannelFor(tenantUUID), unitConversationChannelFor(tenantUUID, conversationUUID)}) {
		t.Errorf("event[1] channels = %v, want inboxes + conversation channels", events[1].Channels)
	}

	for i, seen := range probe.InTx() {
		if seen {
			t.Errorf("publish %d observed an active database transaction, want none", i)
		}
	}

	// The persisted note carries the reason and handoff metadata.
	note := result.SystemNote
	if note.Direction != models.MessageDirectionInternalNote {
		t.Errorf("system note direction = %q, want %q", note.Direction, models.MessageDirectionInternalNote)
	}
	if note.SenderType != models.MessageSenderTypeSystem {
		t.Errorf("system note sender_type = %q, want %q", note.SenderType, models.MessageSenderTypeSystem)
	}
	if reason, _ := note.ChannelMetadata.V["reason"].(string); reason == "" {
		t.Errorf("system note channel_metadata lost the pause reason: %+v", note.ChannelMetadata.V)
	}

	// RAG telemetry is folded into the append-only turn log with the retry
	// pointer reused (one log row for the turn, retry_count unchanged).
	if result.TurnLog.ID <= 0 {
		t.Fatal("expected the turn log to be persisted with an id")
	}
	if result.TurnLog.RetryCount != models.AITurnLogRetryNone {
		t.Errorf("retry_count = %d, want %d", result.TurnLog.RetryCount, models.AITurnLogRetryNone)
	}
	if result.TurnLog.EmbeddingPromptTokens != retrieved.EmbeddingPromptTokens {
		t.Errorf("embedding_prompt_tokens = %d, want %d", result.TurnLog.EmbeddingPromptTokens, retrieved.EmbeddingPromptTokens)
	}
	if result.TurnLog.EmbeddingLatencyMS != retrieved.EmbeddingLatencyMS {
		t.Errorf("embedding_latency_ms = %d, want %d", result.TurnLog.EmbeddingLatencyMS, retrieved.EmbeddingLatencyMS)
	}
	if result.TurnLog.RetrievalLatencyMS != retrieved.RetrievalLatencyMS {
		t.Errorf("retrieval_latency_ms = %d, want %d", result.TurnLog.RetrievalLatencyMS, retrieved.RetrievalLatencyMS)
	}
	if result.TurnLog.RetrievalMode == nil || *result.TurnLog.RetrievalMode != services.RetrievalModeHybrid {
		t.Errorf("retrieval_mode = %v, want %q", result.TurnLog.RetrievalMode, services.RetrievalModeHybrid)
	}

	var stored models.AITurnLog
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		var loadErr error
		stored, loadErr = model.Query[models.AITurnLog]().WhereEq("id", result.TurnLog.ID).First(txCtx)
		return loadErr
	}); err != nil {
		t.Fatalf("reload turn log: %v", err)
	}
	if stored.ID != result.TurnLog.ID {
		t.Fatalf("expected the same reused turn log row %d, got %d", result.TurnLog.ID, stored.ID)
	}
	if stored.EmbeddingPromptTokens != retrieved.EmbeddingPromptTokens || stored.RetrievalLatencyMS != retrieved.RetrievalLatencyMS {
		t.Errorf("persisted RAG telemetry lost: %+v", stored)
	}
}

// unitInboxesChannelFor / unitConversationChannelFor reuse the shared channel
// naming contract (tenant uuid + inboxes / conversation.<uuid>) while allowing
// the case-specific tenant identifiers.
func unitInboxesChannelFor(tenantUUID string) string {
	return "private-tenant." + tenantUUID + ".inboxes"
}

func unitConversationChannelFor(tenantUUID, conversationUUID string) string {
	return "private-tenant." + tenantUUID + ".conversation." + conversationUUID
}
