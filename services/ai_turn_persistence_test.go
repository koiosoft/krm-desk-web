package services_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/conversation"
	"app/llm"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

func TestPersistAITurnGuardsAndPostCommitGuards(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	invalidCases := []struct {
		name  string
		ctx   context.Context
		input services.AITurnPersistenceInput
	}{
		{
			name: "nil context",
			ctx:  nil,
			input: services.AITurnPersistenceInput{
				TenantID:       1,
				TenantUUID:     str.UUID7(),
				ConversationID: 2,
				Outcome:        models.AITurnLogOutcomeError,
			},
		},
		{
			name: "missing tenant_id",
			ctx:  ctx,
			input: services.AITurnPersistenceInput{
				TenantUUID:     str.UUID7(),
				ConversationID: 2,
				Outcome:        models.AITurnLogOutcomeError,
			},
		},
		{
			name: "missing tenant_uuid",
			ctx:  ctx,
			input: services.AITurnPersistenceInput{
				TenantID:       1,
				ConversationID: 2,
				Outcome:        models.AITurnLogOutcomeError,
			},
		},
		{
			name: "missing conversation_id",
			ctx:  ctx,
			input: services.AITurnPersistenceInput{
				TenantID:   1,
				TenantUUID: str.UUID7(),
				Outcome:    models.AITurnLogOutcomeError,
			},
		},
		{
			name: "invalid retry_count",
			ctx:  ctx,
			input: services.AITurnPersistenceInput{
				TenantID:       1,
				TenantUUID:     str.UUID7(),
				ConversationID: 2,
				RetryCount:     2,
				Outcome:        models.AITurnLogOutcomeError,
			},
		},
		{
			name: "invalid outcome",
			ctx:  ctx,
			input: services.AITurnPersistenceInput{
				TenantID:       1,
				TenantUUID:     str.UUID7(),
				ConversationID: 2,
				Outcome:        "unknown_outcome",
			},
		},
		{
			name: "empty response text for sent",
			ctx:  ctx,
			input: services.AITurnPersistenceInput{
				TenantID:       1,
				TenantUUID:     str.UUID7(),
				ConversationID: 2,
				Outcome:        models.AITurnLogOutcomeSent,
				ResponseText:   "   ",
			},
		},
		{
			name: "incomplete JEV regenerate action",
			ctx:  ctx,
			input: services.AITurnPersistenceInput{
				TenantID:       1,
				TenantUUID:     str.UUID7(),
				ConversationID: 2,
				JEVTurn: &services.JEVTurnResult{
					Action: services.SupervisorActionRegenerate,
				},
			},
		},
		{
			name: "preturn proceed without generation",
			ctx:  ctx,
			input: services.AITurnPersistenceInput{
				TenantID:       1,
				TenantUUID:     str.UUID7(),
				ConversationID: 2,
				PreTurn: &services.AIPreTurnResult{
					Decision: services.AIPreTurnDecisionProceed,
				},
			},
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := services.PersistAITurn(tc.ctx, tc.input); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}

	t.Run("rejects active database transaction on PersistAITurn and ExecuteAITurnPostCommitWork", func(t *testing.T) {
		err := db.Transaction(ctx, func(txCtx context.Context) error {
			_, persistErr := services.PersistAITurn(txCtx, services.AITurnPersistenceInput{
				TenantID:       1,
				TenantUUID:     str.UUID7(),
				ConversationID: 2,
				Outcome:        models.AITurnLogOutcomeError,
			})
			if !errors.Is(persistErr, services.ErrPersistenceInsideTransaction) {
				t.Fatalf("PersistAITurn error = %v, want ErrPersistenceInsideTransaction", persistErr)
			}

			execErr := services.ExecuteAITurnPostCommitWork(txCtx, services.AITurnPostCommitWork{}, services.AITurnPostCommitDispatchers{})
			if !errors.Is(execErr, services.ErrPersistenceInsideTransaction) {
				t.Fatalf("ExecuteAITurnPostCommitWork error = %v, want ErrPersistenceInsideTransaction", execErr)
			}

			return nil
		})
		if err != nil {
			t.Fatalf("transaction wrapper: %v", err)
		}
	})

	t.Run("requires DispatchOutgoingMessage when OutgoingMessage is present", func(t *testing.T) {
		err := services.ExecuteAITurnPostCommitWork(ctx, services.AITurnPostCommitWork{
			OutgoingMessage: &services.CommittedOutgoingMessage{
				TenantID:   1,
				TenantUUID: str.UUID7(),
				MessageID:  10,
			},
		}, services.AITurnPostCommitDispatchers{})
		if err == nil {
			t.Fatal("expected error when DispatchOutgoingMessage is nil")
		}
	})
}

func TestPersistAITurnSentWithFullTelemetryAndExplicitPostCommit(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	t0 := time.Date(2026, 12, 26, 16, 0, 0, 0, time.UTC)
	client.TravelTo(t0)

	fix := seedAITurnFixture(t, ctx, "persist-sent")
	setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

	// Assign the JEV-enabled AI agent to the conversation.
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		return model.Update(txCtx, &fix.conversation, db.Values{
			"assigned_agent_id": fix.assignedAIAgent.ID,
		})
	}); err != nil {
		t.Fatalf("assign jev agent: %v", err)
	}

	preTurn, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
		TenantID:         fix.tenantID,
		TenantUUID:       fix.tenantUUID,
		ConversationID:   fix.conversation.ID,
		ConversationUUID: fix.conversation.UUID,
		TriggerMessageID: fix.triggerMessageID,
	})
	if err != nil {
		t.Fatalf("EvaluateAIPreTurn: %v", err)
	}
	if preTurn.Decision != services.AIPreTurnDecisionProceed || preTurn.Snapshot == nil {
		t.Fatalf("expected proceed snapshot, got %+v", preTurn)
	}

	t1 := t0.Add(2 * time.Second)
	client.TravelTo(t1)

	verdict := services.JEVVerdictClarify
	reason := "Clarified order timeframe; raw secret sk-or-supersecret123456 redacted."
	genResult := services.PrimaryGenerationResult{
		PrimaryModelID:    fix.primaryModel.ID,
		PrimaryModelUUID:  fix.primaryModel.UUID,
		PrimaryCreditTier: models.AIModelCreditTier5x,
		Content:           "Initial draft response.",
		Usage: llm.TokenUsage{
			PromptTokens:     120,
			CompletionTokens: 45,
			TotalTokens:      165,
		},
		LatencyMS:  410,
		RetryCount: 1,
	}
	jevTurn := services.JEVTurnResult{
		FinalGeneration: genResult,
		Supervision: services.JEVSupervisionResult{
			JEVEnabled:         true,
			Bypassed:           false,
			Action:             services.SupervisorActionSendFused,
			TurnLogOutcome:     models.AITurnLogOutcomeSent,
			Verdict:            &verdict,
			ResponseText:       "Your order arrives tomorrow between 9am and 12pm.",
			DecisionModelID:    fix.decisionModel.ID,
			DecisionModelUUID:  fix.decisionModel.UUID,
			DecisionCreditTier: models.AIModelCreditTier1x,
			Usage: llm.TokenUsage{
				PromptTokens:     80,
				CompletionTokens: 25,
				TotalTokens:      105,
			},
			LatencyMS:  190,
			RetryCount: 1,
			Reason:     &reason,
		},
		RegenerationCount:      1,
		RetryCount:             1,
		Action:                 services.SupervisorActionSendFused,
		TurnLogOutcome:         models.AITurnLogOutcomeSent,
		ResponseText:           "Your order arrives tomorrow between 9am and 12pm.",
		TotalPrimaryUsage:      llm.TokenUsage{PromptTokens: 240, CompletionTokens: 90, TotalTokens: 330},
		TotalPrimaryLatencyMS:  820,
		TotalDecisionUsage:     llm.TokenUsage{PromptTokens: 150, CompletionTokens: 40, TotalTokens: 190},
		TotalDecisionLatencyMS: 380,
		Reason:                 &reason,
	}

	persisted, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
		PreTurn:    &preTurn,
		Generation: &genResult,
		JEVTurn:    &jevTurn,
	})
	if err != nil {
		t.Fatalf("PersistAITurn: %v", err)
	}

	if persisted.Outcome != models.AITurnLogOutcomeSent ||
		persisted.DiscardedRace ||
		persisted.AIPaused ||
		persisted.OutgoingMessage == nil ||
		persisted.SystemNote != nil {
		t.Fatalf("unexpected persisted result: %+v", persisted)
	}
	if !persisted.PostCommit.HasWork() ||
		persisted.PostCommit.OutgoingMessage == nil ||
		persisted.PostCommit.SystemNote != nil ||
		persisted.PostCommit.ConversationUpdated != nil {
		t.Fatalf("unexpected post-commit work: %+v", persisted.PostCommit)
	}

	// Verify DB state inside a fresh read transaction.
	conv := reloadConversation(t, ctx, fix.tenantID, fix.conversation.ID)
	if conv.AIPaused || conv.LastMessageAt == nil || !conv.LastMessageAt.Equal(t1) {
		t.Fatalf("conversation state = (ai_paused=%t, last_message_at=%v), want (false, %v)", conv.AIPaused, conv.LastMessageAt, t1)
	}

	var (
		outMsg  models.Message
		turnLog models.AITurnLog
	)
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var loadErr error
		outMsg, loadErr = model.Query[models.Message]().
			WhereEq("tenant_id", fix.tenantID).
			WhereEq("id", persisted.OutgoingMessage.ID).
			First(txCtx)
		if loadErr != nil {
			return loadErr
		}
		turnLog, loadErr = model.Query[models.AITurnLog]().
			WhereEq("tenant_id", fix.tenantID).
			WhereEq("id", persisted.TurnLog.ID).
			First(txCtx)
		return loadErr
	}); err != nil {
		t.Fatalf("reload message and turn log: %v", err)
	}

	if outMsg.Direction != models.MessageDirectionOutbound ||
		outMsg.SenderType != models.MessageSenderTypeAgent ||
		outMsg.SenderAgentID == nil || *outMsg.SenderAgentID != fix.assignedAIAgent.ID ||
		outMsg.DeliveryStatus != models.MessageDeliveryStatusPending ||
		outMsg.Body != "Your order arrives tomorrow between 9am and 12pm." {
		t.Fatalf("unexpected outgoing message: %+v", outMsg)
	}

	if turnLog.Outcome != models.AITurnLogOutcomeSent ||
		turnLog.TriggerMessageID == nil || *turnLog.TriggerMessageID != fix.triggerMessageID ||
		turnLog.ResponseMessageID == nil || *turnLog.ResponseMessageID != outMsg.ID ||
		turnLog.AgentID == nil || *turnLog.AgentID != fix.assignedAIAgent.ID ||
		turnLog.AIProfileID == nil || *turnLog.AIProfileID != fix.jevProfile.ID ||
		turnLog.PrimaryModelID == nil || *turnLog.PrimaryModelID != fix.primaryModel.ID ||
		turnLog.DecisionModelID == nil || *turnLog.DecisionModelID != fix.decisionModel.ID ||
		turnLog.JEVVerdict == nil || *turnLog.JEVVerdict != string(services.JEVVerdictClarify) ||
		turnLog.RetryCount != 1 ||
		turnLog.PrimaryPromptTokens == nil || *turnLog.PrimaryPromptTokens != 240 ||
		turnLog.PrimaryCompletionTokens == nil || *turnLog.PrimaryCompletionTokens != 90 ||
		turnLog.DecisionPromptTokens == nil || *turnLog.DecisionPromptTokens != 150 ||
		turnLog.DecisionCompletionTokens == nil || *turnLog.DecisionCompletionTokens != 40 ||
		turnLog.TotalTokens == nil || *turnLog.TotalTokens != 520 ||
		turnLog.PrimaryLatencyMS == nil || *turnLog.PrimaryLatencyMS != 820 ||
		turnLog.DecisionLatencyMS == nil || *turnLog.DecisionLatencyMS != 380 ||
		turnLog.TotalLatencyMS == nil || *turnLog.TotalLatencyMS != 1200 ||
		turnLog.PrimaryCreditTier == nil || *turnLog.PrimaryCreditTier != models.AIModelCreditTier5x ||
		turnLog.DecisionCreditTier == nil || *turnLog.DecisionCreditTier != models.AIModelCreditTier1x {
		t.Fatalf("unexpected turn log fields: %+v", turnLog)
	}
	if turnLog.Reason == nil || strings.Contains(*turnLog.Reason, "sk-or-supersecret123456") || !strings.Contains(*turnLog.Reason, "[REDACTED]") {
		t.Fatalf("expected sanitized reason, got %v", turnLog.Reason)
	}

	// Verify append-only enforcement on ai_turn_logs.
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		return model.Update(txCtx, &turnLog, db.Values{"outcome": models.AITurnLogOutcomeError})
	}); !errors.Is(err, models.ErrAITurnLogImmutable) {
		t.Fatalf("expected ErrAITurnLogImmutable on update, got %v", err)
	}

	// Verify explicit post-commit execution and Redis error propagation.
	var dispatched []services.CommittedOutgoingMessage
	if err := services.ExecuteAITurnPostCommitWork(ctx, persisted.PostCommit, services.AITurnPostCommitDispatchers{
		DispatchOutgoingMessage: func(_ context.Context, msg services.CommittedOutgoingMessage) error {
			dispatched = append(dispatched, msg)
			return nil
		},
	}); err != nil {
		t.Fatalf("ExecuteAITurnPostCommitWork: %v", err)
	}
	if len(dispatched) != 1 || dispatched[0].MessageID != outMsg.ID || dispatched[0].TenantUUID != fix.tenantUUID {
		t.Fatalf("unexpected dispatched outgoing messages: %+v", dispatched)
	}

	redisErr := errors.New("redis unavailable")
	if err := services.ExecuteAITurnPostCommitWork(ctx, persisted.PostCommit, services.AITurnPostCommitDispatchers{
		DispatchOutgoingMessage: func(_ context.Context, _ services.CommittedOutgoingMessage) error {
			return redisErr
		},
	}); !errors.Is(err, redisErr) {
		t.Fatalf("expected redisErr propagation, got %v", err)
	}
}

func TestPersistAITurnRaceDetectionAndDiscardedRace(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	t0 := time.Date(2026, 12, 26, 16, 15, 0, 0, time.UTC)
	client.TravelTo(t0)

	raceCases := []struct {
		name           string
		mutateBetween  func(t *testing.T, txCtx context.Context, fix aiTurnTestFixture)
		wantRaceReason string
	}{
		{
			name: "conversation resolved between Tx1 and Tx2",
			mutateBetween: func(_ *testing.T, txCtx context.Context, fix aiTurnTestFixture) {
				if err := model.Update(txCtx, &fix.conversation, db.Values{
					"status": models.ConversationStatusResolved,
				}); err != nil {
					t.Fatalf("resolve conversation: %v", err)
				}
			},
			wantRaceReason: services.RaceReasonConversationNotOpen,
		},
		{
			name: "ai_paused enabled between Tx1 and Tx2",
			mutateBetween: func(_ *testing.T, txCtx context.Context, fix aiTurnTestFixture) {
				if err := model.Update(txCtx, &fix.conversation, db.Values{
					"ai_paused": true,
				}); err != nil {
					t.Fatalf("pause ai: %v", err)
				}
			},
			wantRaceReason: services.RaceReasonAIPaused,
		},
		{
			name: "newer inbound message arrived between Tx1 and Tx2",
			mutateBetween: func(_ *testing.T, txCtx context.Context, fix aiTurnTestFixture) {
				newer := models.Message{
					TenantID:       fix.tenantID,
					UUID:           str.UUID7(),
					ConversationID: fix.conversation.ID,
					Direction:      models.MessageDirectionInbound,
					SenderType:     models.MessageSenderTypeContact,
					Body:           "Wait, ignore that, new question!",
					DeliveryStatus: models.MessageDeliveryStatusSent,
				}
				if err := model.Create(txCtx, &newer); err != nil {
					t.Fatalf("insert newer inbound: %v", err)
				}
			},
			wantRaceReason: services.RaceReasonNewerInboundMessage,
		},
	}

	for i, tc := range raceCases {
		t.Run(tc.name, func(t *testing.T) {
			fix := seedAITurnFixture(t, ctx, "persist-race-"+string(rune('a'+i)))
			setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

			if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
				return model.Update(txCtx, &fix.conversation, db.Values{
					"assigned_agent_id": fix.assignedAIAgent.ID,
				})
			}); err != nil {
				t.Fatalf("assign jev agent: %v", err)
			}

			preTurn, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
				TenantID:         fix.tenantID,
				TenantUUID:       fix.tenantUUID,
				ConversationID:   fix.conversation.ID,
				ConversationUUID: fix.conversation.UUID,
				TriggerMessageID: fix.triggerMessageID,
			})
			if err != nil {
				t.Fatalf("EvaluateAIPreTurn: %v", err)
			}

			if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
				tc.mutateBetween(t, txCtx, fix)
				return nil
			}); err != nil {
				t.Fatalf("mutate between Tx1 and Tx2: %v", err)
			}

			verdict := services.JEVVerdictApprove
			genRes := services.PrimaryGenerationResult{
				PrimaryModelID:    fix.primaryModel.ID,
				PrimaryModelUUID:  fix.primaryModel.UUID,
				PrimaryCreditTier: models.AIModelCreditTier5x,
				Content:           "Generated answer that must not be sent.",
				Usage:             llm.TokenUsage{PromptTokens: 50, CompletionTokens: 20, TotalTokens: 70},
				LatencyMS:         200,
			}
			jevTurn := services.JEVTurnResult{
				FinalGeneration: genRes,
				Supervision: services.JEVSupervisionResult{
					JEVEnabled:         true,
					Action:             services.SupervisorActionSendGenerated,
					TurnLogOutcome:     models.AITurnLogOutcomeSent,
					Verdict:            &verdict,
					ResponseText:       genRes.Content,
					DecisionModelID:    fix.decisionModel.ID,
					DecisionCreditTier: models.AIModelCreditTier1x,
					Usage:              llm.TokenUsage{PromptTokens: 30, CompletionTokens: 10, TotalTokens: 40},
					LatencyMS:          90,
				},
				Action:                 services.SupervisorActionSendGenerated,
				TurnLogOutcome:         models.AITurnLogOutcomeSent,
				ResponseText:           genRes.Content,
				TotalPrimaryUsage:      genRes.Usage,
				TotalPrimaryLatencyMS:  200,
				TotalDecisionUsage:     llm.TokenUsage{PromptTokens: 30, CompletionTokens: 10, TotalTokens: 40},
				TotalDecisionLatencyMS: 90,
			}

			persisted, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
				PreTurn:    &preTurn,
				Generation: &genRes,
				JEVTurn:    &jevTurn,
			})
			if err != nil {
				t.Fatalf("PersistAITurn: %v", err)
			}

			if persisted.Outcome != models.AITurnLogOutcomeDiscardedRace ||
				!persisted.DiscardedRace ||
				persisted.RaceReason != tc.wantRaceReason ||
				persisted.OutgoingMessage != nil ||
				persisted.SystemNote != nil ||
				persisted.PostCommit.HasWork() {
				t.Fatalf("unexpected discarded_race result: %+v", persisted)
			}

			var outboundCount int
			if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
				var err error
				outboundCount, err = model.Query[models.Message]().
					WhereEq("tenant_id", fix.tenantID).
					WhereEq("conversation_id", fix.conversation.ID).
					WhereEq("direction", models.MessageDirectionOutbound).
					Count(txCtx)
				return err
			}); err != nil {
				t.Fatalf("count outbound messages: %v", err)
			}
			if outboundCount != 0 {
				t.Fatalf("expected 0 outbound messages on discarded_race, got %d", outboundCount)
			}

			// Spent tokens/latencies and verdict must still be logged on discarded_race.
			if persisted.TurnLog.ResponseMessageID != nil ||
				persisted.TurnLog.Outcome != models.AITurnLogOutcomeDiscardedRace ||
				persisted.TurnLog.JEVVerdict == nil || *persisted.TurnLog.JEVVerdict != string(services.JEVVerdictApprove) ||
				persisted.TurnLog.TotalTokens == nil || *persisted.TurnLog.TotalTokens != 110 ||
				persisted.TurnLog.TotalLatencyMS == nil || *persisted.TurnLog.TotalLatencyMS != 290 ||
				persisted.TurnLog.PrimaryCreditTier == nil || *persisted.TurnLog.PrimaryCreditTier != models.AIModelCreditTier5x ||
				persisted.TurnLog.DecisionCreditTier == nil || *persisted.TurnLog.DecisionCreditTier != models.AIModelCreditTier1x ||
				persisted.TurnLog.Reason == nil || *persisted.TurnLog.Reason != tc.wantRaceReason {
				t.Fatalf("unexpected discarded_race turn log: %+v", persisted.TurnLog)
			}
		})
	}

	t.Run("non-inbound internal note between Tx1 and Tx2 does not trigger discarded_race", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "persist-non-inbound-ok")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		preTurn, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			note := models.Message{
				TenantID:       fix.tenantID,
				UUID:           str.UUID7(),
				ConversationID: fix.conversation.ID,
				Direction:      models.MessageDirectionInternalNote,
				SenderType:     models.MessageSenderTypeSystem,
				Body:           "Internal status note",
				DeliveryStatus: models.MessageDeliveryStatusSent,
			}
			return model.Create(txCtx, &note)
		}); err != nil {
			t.Fatalf("insert internal note: %v", err)
		}

		genRes := services.PrimaryGenerationResult{
			PrimaryModelID:    fix.primaryModel.ID,
			PrimaryModelUUID:  fix.primaryModel.UUID,
			PrimaryCreditTier: models.AIModelCreditTier1x,
			Content:           "Safe to send reply.",
			Usage:             llm.TokenUsage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15},
			LatencyMS:         50,
		}

		persisted, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
			PreTurn:    &preTurn,
			Generation: &genRes,
		})
		if err != nil {
			t.Fatalf("PersistAITurn: %v", err)
		}
		if persisted.Outcome != models.AITurnLogOutcomeSent || persisted.DiscardedRace || persisted.OutgoingMessage == nil {
			t.Fatalf("expected sent without false race, got %+v", persisted)
		}
	})

	t.Run("serializes against concurrent conversation row lock and discards after lock release", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "persist-concurrent-lock")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		preTurn, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}

		locked := make(chan struct{})
		release := make(chan struct{})
		txDone := make(chan error, 1)

		go func() {
			txDone <- (services.TenantContext{}).WithTenantOnlyTx(db.Concurrent(ctx), fix.tenantID, func(txCtx context.Context) error {
				var id int64
				if err := db.SelectOneInto(txCtx, &id, `
					SELECT id FROM conversations WHERE tenant_id = ? AND id = ? FOR UPDATE
				`, fix.tenantID, fix.conversation.ID); err != nil {
					return err
				}
				close(locked)
				<-release

				newer := models.Message{
					TenantID:       fix.tenantID,
					UUID:           str.UUID7(),
					ConversationID: fix.conversation.ID,
					Direction:      models.MessageDirectionInbound,
					SenderType:     models.MessageSenderTypeContact,
					Body:           "Concurrent inbound message",
					DeliveryStatus: models.MessageDeliveryStatusSent,
				}
				return model.Create(txCtx, &newer)
			})
		}()

		<-locked

		persistDone := make(chan struct {
			res services.AITurnPersistenceResult
			err error
		}, 1)
		go func() {
			genRes := services.PrimaryGenerationResult{
				PrimaryModelID:    fix.primaryModel.ID,
				PrimaryModelUUID:  fix.primaryModel.UUID,
				PrimaryCreditTier: models.AIModelCreditTier1x,
				Content:           "Concurrent draft reply",
				Usage:             llm.TokenUsage{PromptTokens: 12, CompletionTokens: 8, TotalTokens: 20},
				LatencyMS:         75,
			}
			res, persistErr := services.PersistAITurn(db.Concurrent(ctx), services.AITurnPersistenceInput{
				PreTurn:    &preTurn,
				Generation: &genRes,
			})
			persistDone <- struct {
				res services.AITurnPersistenceResult
				err error
			}{res: res, err: persistErr}
		}()

		// Confirm PersistAITurn blocks on the conversation FOR UPDATE lock before release.
		select {
		case early := <-persistDone:
			t.Fatalf("expected PersistAITurn to wait on FOR UPDATE lock, finished early: %+v (err=%v)", early.res, early.err)
		case <-time.After(80 * time.Millisecond):
		}

		close(release)
		if err := <-txDone; err != nil {
			t.Fatalf("concurrent lock tx: %v", err)
		}

		got := <-persistDone
		if got.err != nil {
			t.Fatalf("PersistAITurn after lock release: %v", got.err)
		}
		if got.res.Outcome != models.AITurnLogOutcomeDiscardedRace ||
			!got.res.DiscardedRace ||
			got.res.RaceReason != services.RaceReasonNewerInboundMessage ||
			got.res.OutgoingMessage != nil ||
			got.res.PostCommit.HasWork() {
			t.Fatalf("expected discarded_race after concurrent inbound commit, got %+v", got.res)
		}
	})
}

func TestPersistAITurnZeroTokenHandoffAndFallbackHandoff(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	t0 := time.Date(2026, 12, 26, 16, 30, 0, 0, time.UTC)
	client.TravelTo(t0)

	t.Run("zero-token handoff with configured handoff message pauses AI, creates system note, and returns broadcasts", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "persist-handoff-with-msg")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		configuredHandoff := "Connecting you with a specialist now."
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			if err := model.Update(txCtx, &fix.defaultProfile, db.Values{
				"media_policy":          models.AIProfileMediaPolicyHandoffHuman,
				"media_handoff_message": configuredHandoff,
			}); err != nil {
				return err
			}
			_, err := insertAttachmentForMessage(txCtx, fix.tenantID, fix.conversation.ID, fix.triggerMessageID, models.AttachmentStatusPending)
			return err
		}); err != nil {
			t.Fatalf("setup handoff fixture: %v", err)
		}

		preTurn, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}

		pauseTime := t0.Add(5 * time.Second)
		client.TravelTo(pauseTime)

		events := eventtest.New(client)

		persisted, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
			PreTurn: &preTurn,
		})
		if err != nil {
			t.Fatalf("PersistAITurn: %v", err)
		}

		if persisted.Outcome != models.AITurnLogOutcomeHandoffHuman ||
			!persisted.AIPaused ||
			persisted.DiscardedRace ||
			persisted.SystemNote == nil ||
			persisted.OutgoingMessage == nil {
			t.Fatalf("unexpected handoff persistence result: %+v", persisted)
		}

		conv := reloadConversation(t, ctx, fix.tenantID, fix.conversation.ID)
		if !conv.AIPaused ||
			conv.AIPausedAt == nil || !conv.AIPausedAt.Equal(pauseTime) ||
			conv.AIPauseReason == nil || *conv.AIPauseReason != services.PreTurnReasonMediaHandoffHuman ||
			conv.LastMessageAt == nil || !conv.LastMessageAt.Equal(pauseTime) {
			t.Fatalf("unexpected paused conversation state: %+v", conv)
		}

		if persisted.SystemNote.Direction != models.MessageDirectionInternalNote ||
			persisted.SystemNote.SenderType != models.MessageSenderTypeSystem ||
			persisted.SystemNote.SenderAgentID != nil ||
			persisted.SystemNote.DeliveryStatus != models.MessageDeliveryStatusSent {
			t.Fatalf("unexpected system note: %+v", persisted.SystemNote)
		}
		if persisted.SystemNote.ChannelMetadata.V["ai_handoff"] != true ||
			persisted.SystemNote.ChannelMetadata.V["reason"] != services.PreTurnReasonMediaHandoffHuman ||
			persisted.SystemNote.ChannelMetadata.V["system_event"] != models.SystemEventMediaPolicyHandoff {
			t.Fatalf("unexpected media handoff note metadata: %+v", persisted.SystemNote.ChannelMetadata.V)
		}
		code, params := models.ExtractSystemEvent(persisted.SystemNote.ChannelMetadata.V)
		if code == nil || *code != models.SystemEventMediaPolicyHandoff {
			t.Fatalf("ExtractSystemEvent code = %v, want %q", code, models.SystemEventMediaPolicyHandoff)
		}
		if len(params) != 1 || params[models.SystemParamReason] != services.PreTurnReasonMediaHandoffHuman {
			t.Fatalf("ExtractSystemEvent params = %v", params)
		}

		if persisted.OutgoingMessage.Direction != models.MessageDirectionOutbound ||
			persisted.OutgoingMessage.Body != configuredHandoff ||
			persisted.OutgoingMessage.DeliveryStatus != models.MessageDeliveryStatusPending {
			t.Fatalf("unexpected outgoing handoff message: %+v", persisted.OutgoingMessage)
		}

		if persisted.TurnLog.Outcome != models.AITurnLogOutcomeHandoffHuman ||
			persisted.TurnLog.ResponseMessageID == nil || *persisted.TurnLog.ResponseMessageID != persisted.OutgoingMessage.ID ||
			persisted.TurnLog.TotalTokens == nil || *persisted.TurnLog.TotalTokens != 0 ||
			persisted.TurnLog.TotalLatencyMS == nil || *persisted.TurnLog.TotalLatencyMS != 0 {
			t.Fatalf("unexpected handoff turn log: %+v", persisted.TurnLog)
		}

		if persisted.PostCommit.OutgoingMessage == nil ||
			persisted.PostCommit.SystemNote == nil ||
			persisted.PostCommit.ConversationUpdated == nil {
			t.Fatalf("expected all 3 post-commit payloads for handoff with message, got %+v", persisted.PostCommit)
		}

		var (
			dispatchedOut  int
			publishedNote  int
			publishedConv  int
			updatedPayload conversation.ConversationUpdated
		)
		if err := services.ExecuteAITurnPostCommitWork(ctx, persisted.PostCommit, services.AITurnPostCommitDispatchers{
			DispatchOutgoingMessage: func(_ context.Context, msg services.CommittedOutgoingMessage) error {
				dispatchedOut++
				if msg.MessageID != persisted.OutgoingMessage.ID {
					t.Fatalf("dispatched msg id = %d, want %d", msg.MessageID, persisted.OutgoingMessage.ID)
				}
				return nil
			},
			PublishInternalNote: func(_ context.Context, note services.CommittedInternalNote) error {
				publishedNote++
				if note.Message.ID != persisted.SystemNote.ID {
					t.Fatalf("published note id = %d, want %d", note.Message.ID, persisted.SystemNote.ID)
				}
				return nil
			},
			PublishConversationUpdated: func(_ context.Context, ev conversation.ConversationUpdated) error {
				publishedConv++
				updatedPayload = ev
				return nil
			},
		}); err != nil {
			t.Fatalf("ExecuteAITurnPostCommitWork: %v", err)
		}

		if dispatchedOut != 1 || publishedNote != 1 || publishedConv != 1 {
			t.Fatalf("unexpected post-commit counts: out=%d note=%d conv=%d", dispatchedOut, publishedNote, publishedConv)
		}
		if len(updatedPayload.UpdatedFields) < 3 || updatedPayload.UpdatedFields[0] != "ai_paused" {
			t.Fatalf("unexpected ConversationUpdated fields: %+v", updatedPayload.UpdatedFields)
		}
		events.AssertDispatchedTimes[conversation.MessageSent](1)
		events.AssertDispatchedTimes[conversation.ConversationUpdated](1)
	})

	t.Run("zero-token handoff without optional handoff message skips outgoing message and sets response_message_id nil", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "persist-handoff-no-msg")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			_, err := insertAttachmentForMessage(txCtx, fix.tenantID, fix.conversation.ID, fix.triggerMessageID, models.AttachmentStatusReady)
			return err
		}); err != nil {
			t.Fatalf("insert attachment: %v", err)
		}

		preTurn, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}

		persisted, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
			PreTurn: &preTurn,
		})
		if err != nil {
			t.Fatalf("PersistAITurn: %v", err)
		}

		if persisted.Outcome != models.AITurnLogOutcomeHandoffHuman ||
			!persisted.AIPaused ||
			persisted.OutgoingMessage != nil ||
			persisted.SystemNote == nil ||
			persisted.TurnLog.ResponseMessageID != nil ||
			persisted.PostCommit.OutgoingMessage != nil ||
			persisted.PostCommit.SystemNote == nil ||
			persisted.PostCommit.ConversationUpdated == nil {
			t.Fatalf("unexpected handoff-without-message result: %+v", persisted)
		}
	})

	t.Run("fallback_handoff from JEV supervision pauses AI and preserves decision telemetry", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "persist-fallback-handoff")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		handoffMsg := "A human agent will take over shortly."
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			if err := model.Update(txCtx, &fix.jevProfile, db.Values{
				"handoff_message": handoffMsg,
			}); err != nil {
				return err
			}
			return model.Update(txCtx, &fix.conversation, db.Values{
				"assigned_agent_id": fix.assignedAIAgent.ID,
			})
		}); err != nil {
			t.Fatalf("setup fallback handoff fixture: %v", err)
		}

		preTurn, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}

		fbReason := "jev_fallback_handoff_human: provider_timeout"
		fbErr := "ai supervisor: decision provider timed out"
		genRes := services.PrimaryGenerationResult{
			PrimaryModelID:    fix.primaryModel.ID,
			PrimaryModelUUID:  fix.primaryModel.UUID,
			PrimaryCreditTier: models.AIModelCreditTier5x,
			Content:           "Draft never sent",
			Usage:             llm.TokenUsage{PromptTokens: 40, CompletionTokens: 15, TotalTokens: 55},
			LatencyMS:         150,
		}
		jevTurn := services.JEVTurnResult{
			FinalGeneration: genRes,
			Supervision: services.JEVSupervisionResult{
				JEVEnabled:         true,
				Action:             services.SupervisorActionHandoffHuman,
				TurnLogOutcome:     models.AITurnLogOutcomeFallbackHandoff,
				HandoffMessage:     &handoffMsg,
				RequestSystemNote:  true,
				SystemNoteBody:     "AI paused and handed off to a human agent after JEV supervisor fallback.",
				DecisionModelID:    fix.decisionModel.ID,
				DecisionCreditTier: models.AIModelCreditTier1x,
				LatencyMS:          5000,
				FallbackApplied:    true,
				FallbackAction:     models.AIProfileJEVFallbackActionHandoffHuman,
				Reason:             &fbReason,
				SanitizedError:     &fbErr,
			},
			Action:                 services.SupervisorActionHandoffHuman,
			TurnLogOutcome:         models.AITurnLogOutcomeFallbackHandoff,
			HandoffMessage:         &handoffMsg,
			RequestSystemNote:      true,
			SystemNoteBody:         "AI paused and handed off to a human agent after JEV supervisor fallback.",
			TotalPrimaryUsage:      genRes.Usage,
			TotalPrimaryLatencyMS:  150,
			TotalDecisionLatencyMS: 5000,
			Reason:                 &fbReason,
			SanitizedError:         &fbErr,
		}

		persisted, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
			PreTurn:    &preTurn,
			Generation: &genRes,
			JEVTurn:    &jevTurn,
		})
		if err != nil {
			t.Fatalf("PersistAITurn: %v", err)
		}

		if persisted.Outcome != models.AITurnLogOutcomeFallbackHandoff ||
			!persisted.AIPaused ||
			persisted.SystemNote == nil ||
			persisted.OutgoingMessage == nil ||
			persisted.OutgoingMessage.Body != handoffMsg ||
			persisted.TurnLog.LastError == nil || *persisted.TurnLog.LastError != fbErr ||
			persisted.TurnLog.DecisionCreditTier == nil || *persisted.TurnLog.DecisionCreditTier != models.AIModelCreditTier1x ||
			persisted.TurnLog.PrimaryCreditTier == nil || *persisted.TurnLog.PrimaryCreditTier != models.AIModelCreditTier5x {
			t.Fatalf("unexpected fallback_handoff result: %+v", persisted)
		}
		if persisted.SystemNote.ChannelMetadata.V["ai_handoff"] != true ||
			persisted.SystemNote.ChannelMetadata.V["reason"] != fbReason ||
			persisted.SystemNote.ChannelMetadata.V["system_event"] != models.SystemEventAIFallbackHandoff {
			t.Fatalf("unexpected fallback handoff note metadata: %+v", persisted.SystemNote.ChannelMetadata.V)
		}
	})

	t.Run("zero-token handoff discards on race without pausing AI or creating system note", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "persist-handoff-race")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			_, err := insertAttachmentForMessage(txCtx, fix.tenantID, fix.conversation.ID, fix.triggerMessageID, models.AttachmentStatusPending)
			return err
		}); err != nil {
			t.Fatalf("insert attachment: %v", err)
		}

		preTurn, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			newer := models.Message{
				TenantID:       fix.tenantID,
				UUID:           str.UUID7(),
				ConversationID: fix.conversation.ID,
				Direction:      models.MessageDirectionInbound,
				SenderType:     models.MessageSenderTypeContact,
				Body:           "Never mind, here is text instead",
				DeliveryStatus: models.MessageDeliveryStatusSent,
			}
			return model.Create(txCtx, &newer)
		}); err != nil {
			t.Fatalf("insert newer inbound: %v", err)
		}

		persisted, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
			PreTurn: &preTurn,
		})
		if err != nil {
			t.Fatalf("PersistAITurn: %v", err)
		}

		if persisted.Outcome != models.AITurnLogOutcomeDiscardedRace ||
			!persisted.DiscardedRace ||
			persisted.AIPaused ||
			persisted.SystemNote != nil ||
			persisted.OutgoingMessage != nil ||
			persisted.PostCommit.HasWork() {
			t.Fatalf("expected discarded_race without pause or note, got %+v", persisted)
		}

		conv := reloadConversation(t, ctx, fix.tenantID, fix.conversation.ID)
		if conv.AIPaused || conv.AIPausedAt != nil || conv.AIPauseReason != nil {
			t.Fatalf("expected ai_paused unchanged on discarded handoff race, got %+v", conv)
		}
	})
}

func TestPersistAITurnAskTextErrorSkippedPreturnAndTenantIsolation(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	t0 := time.Date(2026, 12, 26, 17, 0, 0, 0, time.UTC)
	client.TravelTo(t0)

	t.Run("ask_text persists configured media_ask_text_message without pausing AI", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "persist-ask-text")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		askMsg := "Please send your request as text so I can help."
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			if err := model.Update(txCtx, &fix.defaultProfile, db.Values{
				"media_policy":           models.AIProfileMediaPolicyAskText,
				"media_ask_text_message": askMsg,
			}); err != nil {
				return err
			}
			_, err := insertAttachmentForMessage(txCtx, fix.tenantID, fix.conversation.ID, fix.triggerMessageID, models.AttachmentStatusPending)
			return err
		}); err != nil {
			t.Fatalf("setup ask_text fixture: %v", err)
		}

		preTurn, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}

		persisted, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
			PreTurn: &preTurn,
		})
		if err != nil {
			t.Fatalf("PersistAITurn: %v", err)
		}

		if persisted.Outcome != models.AITurnLogOutcomeAskText ||
			persisted.AIPaused ||
			persisted.SystemNote != nil ||
			persisted.OutgoingMessage == nil ||
			persisted.OutgoingMessage.Body != askMsg ||
			persisted.PostCommit.OutgoingMessage == nil ||
			persisted.PostCommit.SystemNote != nil ||
			persisted.PostCommit.ConversationUpdated != nil {
			t.Fatalf("unexpected ask_text result: %+v", persisted)
		}

		conv := reloadConversation(t, ctx, fix.tenantID, fix.conversation.ID)
		if conv.AIPaused || conv.AIPausedAt != nil || conv.AIPauseReason != nil {
			t.Fatalf("ask_text must not pause AI: %+v", conv)
		}

		if persisted.TurnLog.Outcome != models.AITurnLogOutcomeAskText ||
			persisted.TurnLog.ResponseMessageID == nil || *persisted.TurnLog.ResponseMessageID != persisted.OutgoingMessage.ID ||
			persisted.TurnLog.TotalTokens == nil || *persisted.TurnLog.TotalTokens != 0 ||
			persisted.TurnLog.Reason == nil || *persisted.TurnLog.Reason != services.PreTurnReasonMediaAskText {
			t.Fatalf("unexpected ask_text turn log: %+v", persisted.TurnLog)
		}
	})

	t.Run("ask_text without configured media_ask_text_message leaves ai_paused false and avoids empty outbound message", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "persist-ask-text-empty")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			if err := model.Update(txCtx, &fix.defaultProfile, db.Values{
				"media_policy":           models.AIProfileMediaPolicyAskText,
				"media_ask_text_message": nil,
			}); err != nil {
				return err
			}
			_, err := insertAttachmentForMessage(txCtx, fix.tenantID, fix.conversation.ID, fix.triggerMessageID, models.AttachmentStatusPending)
			return err
		}); err != nil {
			t.Fatalf("setup ask_text empty fixture: %v", err)
		}

		preTurn, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}

		persisted, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
			PreTurn: &preTurn,
		})
		if err != nil {
			t.Fatalf("PersistAITurn: %v", err)
		}
		if persisted.Outcome != models.AITurnLogOutcomeAskText ||
			persisted.AIPaused ||
			persisted.OutgoingMessage != nil ||
			persisted.TurnLog.ResponseMessageID != nil ||
			persisted.PostCommit.HasWork() {
			t.Fatalf("unexpected empty ask_text result: %+v", persisted)
		}
	})

	t.Run("error outcome sanitizes secrets and preserves telemetry without pausing AI", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "persist-error")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conversation, db.Values{
				"assigned_agent_id": fix.assignedAIAgent.ID,
			})
		}); err != nil {
			t.Fatalf("assign jev agent: %v", err)
		}

		preTurn, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}

		rawErr := "Authorization: Bearer secret-token-999 failed for tenant_id=42 at sk-or-live-abcdef123456"
		genRes := services.PrimaryGenerationResult{
			PrimaryModelID:    fix.primaryModel.ID,
			PrimaryModelUUID:  fix.primaryModel.UUID,
			PrimaryCreditTier: models.AIModelCreditTier5x,
			LatencyMS:         650,
			RetryCount:        0,
			SanitizedError:    &rawErr,
		}

		persisted, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
			PreTurn:    &preTurn,
			Generation: &genRes,
			Outcome:    models.AITurnLogOutcomeError,
		})
		if err != nil {
			t.Fatalf("PersistAITurn: %v", err)
		}

		if persisted.Outcome != models.AITurnLogOutcomeError ||
			persisted.AIPaused ||
			persisted.OutgoingMessage != nil ||
			persisted.SystemNote != nil ||
			persisted.PostCommit.HasWork() {
			t.Fatalf("unexpected error persistence result: %+v", persisted)
		}

		if persisted.TurnLog.LastError == nil ||
			strings.Contains(*persisted.TurnLog.LastError, "secret-token-999") ||
			strings.Contains(*persisted.TurnLog.LastError, "sk-or-live-abcdef123456") ||
			strings.Contains(*persisted.TurnLog.LastError, "tenant_id=42") {
			t.Fatalf("last_error leaked raw secret or internal ID: %v", persisted.TurnLog.LastError)
		}

		jsonBytes, err := json.Marshal(persisted.TurnLog)
		if err != nil {
			t.Fatalf("MarshalJSON: %v", err)
		}
		if strings.Contains(string(jsonBytes), "last_error") {
			t.Fatalf("JSON output exposed last_error: %s", string(jsonBytes))
		}

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, nil))
		logger.Info("persisted", slog.Any("result", persisted))
		if strings.Contains(logBuf.String(), "secret-token-999") || strings.Contains(logBuf.String(), "sk-or-live-abcdef123456") {
			t.Fatalf("slog output leaked raw error: %s", logBuf.String())
		}
	})

	t.Run("skipped_preturn reuses existing Tx1 log without duplication and cross-tenant isolation holds", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "persist-skipped-rls")
		otherFix := seedAITurnFixture(t, ctx, "persist-other-tenant")

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conversation, db.Values{
				"status": models.ConversationStatusResolved,
			})
		}); err != nil {
			t.Fatalf("resolve conversation: %v", err)
		}

		preTurn, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}

		persisted, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
			PreTurn: &preTurn,
		})
		if err != nil {
			t.Fatalf("PersistAITurn skipped_preturn: %v", err)
		}
		if persisted.Outcome != models.AITurnLogOutcomeSkippedPreturn ||
			persisted.TurnLog.ID != preTurn.TurnLog.ID ||
			persisted.PostCommit.HasWork() {
			t.Fatalf("unexpected skipped_preturn result: %+v", persisted)
		}
		if got := countTurnLogsForConversation(t, ctx, fix.tenantID, fix.conversation.ID); got != 1 {
			t.Fatalf("expected 1 skipped_preturn log without duplication, got %d", got)
		}

		// Direct skipped_preturn persistence appends an append-only zero-token log when no Tx1 log exists.
		directSkipReason := services.PreTurnReasonAIPaused
		directSkipped, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			TriggerMessageID: fix.triggerMessageID,
			Outcome:          models.AITurnLogOutcomeSkippedPreturn,
			Reason:           &directSkipReason,
		})
		if err != nil {
			t.Fatalf("PersistAITurn direct skipped_preturn: %v", err)
		}
		if directSkipped.Outcome != models.AITurnLogOutcomeSkippedPreturn ||
			directSkipped.TurnLog.ResponseMessageID != nil ||
			directSkipped.TurnLog.TotalTokens == nil || *directSkipped.TurnLog.TotalTokens != 0 ||
			directSkipped.PostCommit.HasWork() {
			t.Fatalf("unexpected direct skipped_preturn result: %+v", directSkipped)
		}

		// Cross-tenant conversation access must fail cleanly under RLS.
		_, err = services.PersistAITurn(ctx, services.AITurnPersistenceInput{
			TenantID:       otherFix.tenantID,
			TenantUUID:     otherFix.tenantUUID,
			ConversationID: fix.conversation.ID,
			Outcome:        models.AITurnLogOutcomeError,
		})
		if !errors.Is(err, services.ErrTurnConversationNotFound) {
			t.Fatalf("expected ErrTurnConversationNotFound for cross-tenant conversation, got %v", err)
		}
	})
}

func TestPersistAITurnKnowledgeTelemetryAndFallbackDiagnostics(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	t0 := time.Date(2026, 12, 27, 18, 0, 0, 0, time.UTC)
	client.TravelTo(t0)

	t.Run("persists hybrid retrieval telemetry, compact chunks, and adds tokens/latencies with JEV", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "persist-knowledge-hybrid")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conversation, db.Values{
				"assigned_agent_id": fix.assignedAIAgent.ID,
			})
		}); err != nil {
			t.Fatalf("assign jev agent: %v", err)
		}

		preTurn, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}

		chunkItemUUID := str.UUID7()
		chunkCollectionUUID := str.UUID7()
		knowledge := services.KnowledgeRetrievalResult{
			RetrievalMode: services.RetrievalModeHybrid,
			AlwaysInclude: []services.RetrievedSnippet{
				{
					ItemUUID:       str.UUID7(),
					CollectionUUID: chunkCollectionUUID,
					Title:          "Hours",
					Content:        "SECRET_KNOWLEDGE_SNIPPET_CONTENT",
					Priority:       1,
					Source:         services.RetrievalSourceAlwaysInclude,
				},
			},
			OnDemand: []services.RetrievedChunk{
				{
					ChunkUUID:      str.UUID7(),
					ItemUUID:       chunkItemUUID,
					CollectionUUID: chunkCollectionUUID,
					ChunkIndex:     2,
					Title:          "Shipping",
					Content:        "SECRET_KNOWLEDGE_CHUNK_CONTENT",
					Priority:       5,
					Score:          0.875,
					Source:         services.RetrievalSourceHybrid,
				},
			},
			EmbeddingPromptTokens: 24,
			EmbeddingLatencyMS:    42,
			RetrievalLatencyMS:    67,
		}

		genResult := services.PrimaryGenerationResult{
			PrimaryModelID:    fix.primaryModel.ID,
			PrimaryModelUUID:  fix.primaryModel.UUID,
			PrimaryCreditTier: models.AIModelCreditTier5x,
			Content:           "Orders ship in 2 business days.",
			Usage:             llm.TokenUsage{PromptTokens: 120, CompletionTokens: 30, TotalTokens: 150},
			LatencyMS:         300,
		}
		approve := services.JEVVerdictApprove
		jevTurn := services.JEVTurnResult{
			FinalGeneration: genResult,
			Supervision: services.JEVSupervisionResult{
				JEVEnabled:         true,
				Action:             services.SupervisorActionSendGenerated,
				TurnLogOutcome:     models.AITurnLogOutcomeSent,
				Verdict:            &approve,
				ResponseText:       "Orders ship in 2 business days.",
				DecisionModelID:    fix.decisionModel.ID,
				DecisionModelUUID:  fix.decisionModel.UUID,
				DecisionCreditTier: models.AIModelCreditTier1x,
				Usage:              llm.TokenUsage{PromptTokens: 80, CompletionTokens: 20, TotalTokens: 100},
				LatencyMS:          110,
			},
			Action:                 services.SupervisorActionSendGenerated,
			TurnLogOutcome:         models.AITurnLogOutcomeSent,
			ResponseText:           "Orders ship in 2 business days.",
			TotalPrimaryUsage:      genResult.Usage,
			TotalPrimaryLatencyMS:  300,
			TotalDecisionUsage:     llm.TokenUsage{PromptTokens: 80, CompletionTokens: 20, TotalTokens: 100},
			TotalDecisionLatencyMS: 110,
		}

		in := services.AITurnPersistenceInput{
			PreTurn:    &preTurn,
			Knowledge:  &knowledge,
			Generation: &genResult,
			JEVTurn:    &jevTurn,
		}

		var logBuf bytes.Buffer
		slog.New(slog.NewTextHandler(&logBuf, nil)).Info("persist_input", slog.Any("input", in))
		if !strings.Contains(logBuf.String(), "has_knowledge=true") ||
			strings.Contains(logBuf.String(), "SECRET_KNOWLEDGE_SNIPPET_CONTENT") ||
			strings.Contains(logBuf.String(), "SECRET_KNOWLEDGE_CHUNK_CONTENT") {
			t.Fatalf("unexpected AITurnPersistenceInput slog output: %s", logBuf.String())
		}

		persisted, err := services.PersistAITurn(ctx, in)
		if err != nil {
			t.Fatalf("PersistAITurn: %v", err)
		}

		var reloaded models.AITurnLog
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			var loadErr error
			reloaded, loadErr = model.Query[models.AITurnLog]().
				WhereEq("tenant_id", fix.tenantID).
				WhereEq("id", persisted.TurnLog.ID).
				First(txCtx)
			return loadErr
		}); err != nil {
			t.Fatalf("reload turn log: %v", err)
		}

		if reloaded.RetrievalMode == nil || *reloaded.RetrievalMode != models.AITurnLogRetrievalModeHybrid {
			t.Fatalf("RetrievalMode = %v, want %q", reloaded.RetrievalMode, models.AITurnLogRetrievalModeHybrid)
		}
		if reloaded.EmbeddingPromptTokens != 24 || reloaded.EmbeddingLatencyMS != 42 || reloaded.RetrievalLatencyMS != 67 {
			t.Fatalf("unexpected embedding/retrieval telemetry: %+v", reloaded)
		}
		if reloaded.TotalTokens == nil || *reloaded.TotalTokens != 274 {
			t.Fatalf("TotalTokens = %v, want 274 (150 primary + 100 JEV + 24 embedding)", reloaded.TotalTokens)
		}
		if reloaded.TotalLatencyMS == nil || *reloaded.TotalLatencyMS != 519 {
			t.Fatalf("TotalLatencyMS = %v, want 519 (300 primary + 110 JEV + 42 embedding + 67 retrieval)", reloaded.TotalLatencyMS)
		}
		if len(reloaded.RetrievedChunks.V) != 1 {
			t.Fatalf("RetrievedChunks len = %d, want 1", len(reloaded.RetrievedChunks.V))
		}
		gotChunk := reloaded.RetrievedChunks.V[0]
		if gotChunk.ItemUUID != chunkItemUUID ||
			gotChunk.CollectionUUID != chunkCollectionUUID ||
			gotChunk.ChunkIndex != 2 ||
			gotChunk.Source != services.RetrievalSourceHybrid ||
			gotChunk.Score != 0.875 {
			t.Fatalf("unexpected compact chunk: %+v", gotChunk)
		}
		if reloaded.LastError != nil {
			t.Fatalf("expected nil LastError for hybrid sent, got %v", reloaded.LastError)
		}
	})

	t.Run("adds embedding_prompt_tokens without losing primary aggregate total_tokens when no breakdown exists", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "persist-knowledge-aggregate-total")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		preTurn, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}

		knowledge := services.KnowledgeRetrievalResult{
			RetrievalMode:         services.RetrievalModeHybrid,
			EmbeddingPromptTokens: 25,
			EmbeddingLatencyMS:    30,
			RetrievalLatencyMS:    55,
		}
		genResult := services.PrimaryGenerationResult{
			PrimaryModelID:    fix.primaryModel.ID,
			PrimaryModelUUID:  fix.primaryModel.UUID,
			PrimaryCreditTier: models.AIModelCreditTier5x,
			Content:           "Aggregate total reply.",
			Usage:             llm.TokenUsage{PromptTokens: 0, CompletionTokens: 0, TotalTokens: 900},
			LatencyMS:         250,
		}

		persisted, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
			PreTurn:    &preTurn,
			Knowledge:  &knowledge,
			Generation: &genResult,
		})
		if err != nil {
			t.Fatalf("PersistAITurn: %v", err)
		}

		if persisted.TurnLog.TotalTokens == nil || *persisted.TurnLog.TotalTokens != 925 {
			t.Fatalf("TotalTokens = %v, want 925 (900 aggregate primary + 25 embedding)", persisted.TurnLog.TotalTokens)
		}
		if persisted.TurnLog.TotalLatencyMS == nil || *persisted.TurnLog.TotalLatencyMS != 335 {
			t.Fatalf("TotalLatencyMS = %v, want 335 (250 primary + 30 embedding + 55 retrieval)", persisted.TurnLog.TotalLatencyMS)
		}

		approve := services.JEVVerdictApprove
		jevWithAggregate := services.JEVTurnResult{
			FinalGeneration: genResult,
			Supervision: services.JEVSupervisionResult{
				JEVEnabled:         true,
				Action:             services.SupervisorActionSendGenerated,
				TurnLogOutcome:     models.AITurnLogOutcomeSent,
				Verdict:            &approve,
				ResponseText:       "Aggregate total reply with JEV.",
				DecisionModelID:    fix.decisionModel.ID,
				DecisionModelUUID:  fix.decisionModel.UUID,
				DecisionCreditTier: models.AIModelCreditTier1x,
				Usage:              llm.TokenUsage{PromptTokens: 0, CompletionTokens: 0, TotalTokens: 100},
				LatencyMS:          80,
			},
			Action:                 services.SupervisorActionSendGenerated,
			TurnLogOutcome:         models.AITurnLogOutcomeSent,
			ResponseText:           "Aggregate total reply with JEV.",
			TotalPrimaryUsage:      genResult.Usage,
			TotalPrimaryLatencyMS:  250,
			TotalDecisionUsage:     llm.TokenUsage{PromptTokens: 0, CompletionTokens: 0, TotalTokens: 100},
			TotalDecisionLatencyMS: 80,
		}

		persistedJEV, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
			PreTurn:    &preTurn,
			Knowledge:  &knowledge,
			Generation: &genResult,
			JEVTurn:    &jevWithAggregate,
		})
		if err != nil {
			t.Fatalf("PersistAITurn with JEV aggregate: %v", err)
		}
		if persistedJEV.TurnLog.TotalTokens == nil || *persistedJEV.TurnLog.TotalTokens != 1025 {
			t.Fatalf("JEV TotalTokens = %v, want 1025 (900 aggregate primary + 100 aggregate JEV + 25 embedding)", persistedJEV.TurnLog.TotalTokens)
		}
		if persistedJEV.TurnLog.TotalLatencyMS == nil || *persistedJEV.TurnLog.TotalLatencyMS != 415 {
			t.Fatalf("JEV TotalLatencyMS = %v, want 415 (250 primary + 80 JEV + 30 embedding + 55 retrieval)", persistedJEV.TurnLog.TotalLatencyMS)
		}
	})

	t.Run("supersedes initial Generation provider-only TotalTokens with retried JEVTurn TotalPrimaryUsage", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "persist-jev-retried-aggregate-total")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		preTurn, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}

		knowledge := services.KnowledgeRetrievalResult{
			RetrievalMode:         services.RetrievalModeHybrid,
			EmbeddingPromptTokens: 25,
			EmbeddingLatencyMS:    30,
			RetrievalLatencyMS:    55,
		}
		initialGen := services.PrimaryGenerationResult{
			PrimaryModelID:    fix.primaryModel.ID,
			PrimaryModelUUID:  fix.primaryModel.UUID,
			PrimaryCreditTier: models.AIModelCreditTier5x,
			Content:           "Initial provider-only draft.",
			Usage:             llm.TokenUsage{PromptTokens: 0, CompletionTokens: 0, TotalTokens: 900},
			LatencyMS:         250,
		}
		retriedGen := initialGen
		retriedGen.Content = "Retried provider-only draft."
		retriedGen.RetryCount = 1

		clarify := services.JEVVerdictClarify
		jevRetried := services.JEVTurnResult{
			FinalGeneration: retriedGen,
			Supervision: services.JEVSupervisionResult{
				JEVEnabled:         true,
				Action:             services.SupervisorActionSendFused,
				TurnLogOutcome:     models.AITurnLogOutcomeSent,
				Verdict:            &clarify,
				ResponseText:       "Retried JEV reply.",
				DecisionModelID:    fix.decisionModel.ID,
				DecisionModelUUID:  fix.decisionModel.UUID,
				DecisionCreditTier: models.AIModelCreditTier1x,
				Usage:              llm.TokenUsage{PromptTokens: 0, CompletionTokens: 0, TotalTokens: 50},
				LatencyMS:          80,
				RetryCount:         1,
			},
			RegenerationCount:      1,
			RetryCount:             1,
			Action:                 services.SupervisorActionSendFused,
			TurnLogOutcome:         models.AITurnLogOutcomeSent,
			ResponseText:           "Retried JEV reply.",
			TotalPrimaryUsage:      llm.TokenUsage{PromptTokens: 0, CompletionTokens: 0, TotalTokens: 1800},
			TotalPrimaryLatencyMS:  520,
			TotalDecisionUsage:     llm.TokenUsage{PromptTokens: 0, CompletionTokens: 0, TotalTokens: 100},
			TotalDecisionLatencyMS: 160,
		}

		persisted, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
			PreTurn:    &preTurn,
			Knowledge:  &knowledge,
			Generation: &initialGen,
			JEVTurn:    &jevRetried,
		})
		if err != nil {
			t.Fatalf("PersistAITurn: %v", err)
		}

		if persisted.TurnLog.RetryCount != 1 {
			t.Fatalf("RetryCount = %d, want 1", persisted.TurnLog.RetryCount)
		}
		if persisted.TurnLog.TotalTokens == nil || *persisted.TurnLog.TotalTokens != 1925 {
			t.Fatalf("TotalTokens = %v, want 1925 (1800 retried primary + 100 JEV + 25 embedding)", persisted.TurnLog.TotalTokens)
		}
		if persisted.TurnLog.TotalLatencyMS == nil || *persisted.TurnLog.TotalLatencyMS != 765 {
			t.Fatalf("TotalLatencyMS = %v, want 765 (520 retried primary + 160 JEV + 30 embedding + 55 retrieval)", persisted.TurnLog.TotalLatencyMS)
		}
	})

	t.Run("preserves Knowledge.SanitizedError in last_error when lexical_fallback still ends with outcome sent", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "persist-knowledge-lexical-sent")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conversation, db.Values{
				"assigned_agent_id": fix.assignedAIAgent.ID,
			})
		}); err != nil {
			t.Fatalf("assign jev agent: %v", err)
		}

		preTurn, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}

		diag := "embedding request timeout after 8000ms for sk-or-secret999"
		knowledge := services.KnowledgeRetrievalResult{
			RetrievalMode:         services.RetrievalModeLexicalFallback,
			EmbeddingPromptTokens: 0,
			EmbeddingLatencyMS:    8000,
			RetrievalLatencyMS:    8025,
			SanitizedError:        &diag,
		}
		genResult := services.PrimaryGenerationResult{
			PrimaryModelID:    fix.primaryModel.ID,
			PrimaryModelUUID:  fix.primaryModel.UUID,
			PrimaryCreditTier: models.AIModelCreditTier5x,
			Content:           "Lexical fallback response.",
			Usage:             llm.TokenUsage{PromptTokens: 90, CompletionTokens: 30, TotalTokens: 120},
			LatencyMS:         200,
		}
		approve := services.JEVVerdictApprove
		jevTurn := services.JEVTurnResult{
			FinalGeneration: genResult,
			Supervision: services.JEVSupervisionResult{
				JEVEnabled:         true,
				Action:             services.SupervisorActionSendGenerated,
				TurnLogOutcome:     models.AITurnLogOutcomeSent,
				Verdict:            &approve,
				ResponseText:       "Lexical fallback response.",
				DecisionModelID:    fix.decisionModel.ID,
				DecisionModelUUID:  fix.decisionModel.UUID,
				DecisionCreditTier: models.AIModelCreditTier1x,
				Usage:              llm.TokenUsage{PromptTokens: 50, CompletionTokens: 10, TotalTokens: 60},
				LatencyMS:          80,
			},
			Action:                 services.SupervisorActionSendGenerated,
			TurnLogOutcome:         models.AITurnLogOutcomeSent,
			ResponseText:           "Lexical fallback response.",
			TotalPrimaryUsage:      genResult.Usage,
			TotalPrimaryLatencyMS:  200,
			TotalDecisionUsage:     llm.TokenUsage{PromptTokens: 50, CompletionTokens: 10, TotalTokens: 60},
			TotalDecisionLatencyMS: 80,
		}

		persisted, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
			PreTurn:    &preTurn,
			Knowledge:  &knowledge,
			Generation: &genResult,
			JEVTurn:    &jevTurn,
		})
		if err != nil {
			t.Fatalf("PersistAITurn: %v", err)
		}

		if persisted.Outcome != models.AITurnLogOutcomeSent {
			t.Fatalf("Outcome = %q, want %q", persisted.Outcome, models.AITurnLogOutcomeSent)
		}
		if persisted.TurnLog.RetrievalMode == nil || *persisted.TurnLog.RetrievalMode != models.AITurnLogRetrievalModeLexicalFallback {
			t.Fatalf("RetrievalMode = %v, want %q", persisted.TurnLog.RetrievalMode, models.AITurnLogRetrievalModeLexicalFallback)
		}
		if persisted.TurnLog.LastError == nil {
			t.Fatal("expected Knowledge.SanitizedError preserved in last_error on lexical_fallback sent outcome, got nil")
		}
		if !strings.Contains(*persisted.TurnLog.LastError, "embedding request timeout after 8000ms") ||
			strings.Contains(*persisted.TurnLog.LastError, "sk-or-secret999") {
			t.Fatalf("unexpected sanitized last_error: %q", *persisted.TurnLog.LastError)
		}

		var reloaded models.AITurnLog
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			var loadErr error
			reloaded, loadErr = model.Query[models.AITurnLog]().
				WhereEq("tenant_id", fix.tenantID).
				WhereEq("id", persisted.TurnLog.ID).
				First(txCtx)
			return loadErr
		}); err != nil {
			t.Fatalf("reload turn log: %v", err)
		}
		if reloaded.LastError == nil || *reloaded.LastError != *persisted.TurnLog.LastError {
			t.Fatalf("reloaded.LastError = %v, want %v", reloaded.LastError, persisted.TurnLog.LastError)
		}
	})

	t.Run("retains fatal primary or JEV error and combines with fallback diagnostic within 500-rune cap", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "persist-knowledge-both-fail")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		preTurn, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}

		embedErr := "embedder 503 unavailable"
		primaryErr := "primary provider 502 bad gateway"
		knowledge := services.KnowledgeRetrievalResult{
			RetrievalMode:      services.RetrievalModeLexicalFallback,
			EmbeddingLatencyMS: 120,
			RetrievalLatencyMS: 140,
			SanitizedError:     &embedErr,
		}
		genResult := services.PrimaryGenerationResult{
			PrimaryModelID:    fix.primaryModel.ID,
			PrimaryModelUUID:  fix.primaryModel.UUID,
			PrimaryCreditTier: models.AIModelCreditTier5x,
			LatencyMS:         400,
			SanitizedError:    &primaryErr,
		}

		persisted, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
			PreTurn:    &preTurn,
			Knowledge:  &knowledge,
			Generation: &genResult,
			Outcome:    models.AITurnLogOutcomeError,
		})
		if err != nil {
			t.Fatalf("PersistAITurn short combined: %v", err)
		}
		if persisted.TurnLog.LastError == nil ||
			!strings.Contains(*persisted.TurnLog.LastError, primaryErr) ||
			!strings.Contains(*persisted.TurnLog.LastError, embedErr) {
			t.Fatalf("expected both primary and fallback errors retained, got %v", persisted.TurnLog.LastError)
		}

		longJEVErr := strings.Repeat("J", 490)
		longEmbedErr := strings.Repeat("E", 120)
		jevFallback := services.JEVTurnResult{
			FinalGeneration: services.PrimaryGenerationResult{
				PrimaryModelID:    fix.primaryModel.ID,
				PrimaryModelUUID:  fix.primaryModel.UUID,
				PrimaryCreditTier: models.AIModelCreditTier5x,
				Content:           "draft",
				Usage:             llm.TokenUsage{PromptTokens: 40, CompletionTokens: 10, TotalTokens: 50},
				LatencyMS:         100,
			},
			Supervision: services.JEVSupervisionResult{
				JEVEnabled:         true,
				Action:             services.SupervisorActionHandoffHuman,
				TurnLogOutcome:     models.AITurnLogOutcomeFallbackHandoff,
				DecisionModelID:    fix.decisionModel.ID,
				DecisionCreditTier: models.AIModelCreditTier1x,
				LatencyMS:          200,
				FallbackApplied:    true,
				SanitizedError:     &longJEVErr,
			},
			Action:                 services.SupervisorActionHandoffHuman,
			TurnLogOutcome:         models.AITurnLogOutcomeFallbackHandoff,
			TotalPrimaryUsage:      llm.TokenUsage{PromptTokens: 40, CompletionTokens: 10, TotalTokens: 50},
			TotalPrimaryLatencyMS:  100,
			TotalDecisionLatencyMS: 200,
			SanitizedError:         &longJEVErr,
		}
		longKnowledge := services.KnowledgeRetrievalResult{
			RetrievalMode:  services.RetrievalModeLexicalFallback,
			SanitizedError: &longEmbedErr,
		}

		capped, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
			PreTurn:    &preTurn,
			Knowledge:  &longKnowledge,
			Generation: &jevFallback.FinalGeneration,
			JEVTurn:    &jevFallback,
		})
		if err != nil {
			t.Fatalf("PersistAITurn capped combined: %v", err)
		}
		if capped.TurnLog.LastError == nil {
			t.Fatal("expected non-nil capped LastError")
		}
		if runeLen := utf8.RuneCountInString(*capped.TurnLog.LastError); runeLen > 500 {
			t.Fatalf("LastError exceeded 500 runes: got %d", runeLen)
		}
		if !strings.HasPrefix(*capped.TurnLog.LastError, longJEVErr) {
			t.Fatalf("expected fatal JEV error retained at start of LastError, got %q", *capped.TurnLog.LastError)
		}
	})
}

func TestPersistAITurnSmartSilenceUnreadTransitionsAndBroadcaster(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	t0 := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	client.TravelTo(t0)

	seedUnread := func(t *testing.T, fix aiTurnTestFixture, unread int) {
		t.Helper()
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conversation, db.Values{
				"unread_count": unread,
			})
		}); err != nil {
			t.Fatalf("seed unread_count=%d: %v", unread, err)
		}
	}

	publishWithRecorder := func(t *testing.T, work services.AITurnPostCommitWork) *ws.RecordingBroadcaster {
		t.Helper()
		recorder := ws.NewRecordingBroadcaster()
		if err := services.ExecuteAITurnPostCommitWork(ctx, work, services.AITurnPostCommitDispatchers{
			DispatchOutgoingMessage: func(_ context.Context, _ services.CommittedOutgoingMessage) error {
				return nil
			},
			PublishInternalNote: func(execCtx context.Context, note services.CommittedInternalNote) error {
				return recorder.PublishInternalNote(execCtx, ws.NewInternalNote(note.TenantUUID, note.ConversationUUID, note.InboxUUID, note.Message, nil))
			},
			PublishConversationUpdated: func(execCtx context.Context, ev conversation.ConversationUpdated) error {
				return recorder.PublishConversationUpdated(execCtx, ev)
			},
		}); err != nil {
			t.Fatalf("ExecuteAITurnPostCommitWork: %v", err)
		}
		return recorder
	}

	assertRecordedUnread := func(t *testing.T, recorder *ws.RecordingBroadcaster, wantUnread int) {
		t.Helper()
		var convUpdates []ws.RecordedEvent
		for _, ev := range recorder.Events() {
			if ev.EventName == ws.EventConversationUpdated {
				convUpdates = append(convUpdates, ev)
			}
		}
		if len(convUpdates) != 1 {
			t.Fatalf("recorded conversation.updated count = %d, want 1 (all=%+v)", len(convUpdates), recorder.Events())
		}
		rawUnread, ok := convUpdates[0].Payload["unread_count"]
		if !ok {
			t.Fatalf("conversation.updated payload missing unread_count: %+v", convUpdates[0].Payload)
		}
		gotUnread, ok := rawUnread.(float64)
		if !ok || int(gotUnread) != wantUnread {
			t.Fatalf("conversation.updated payload unread_count = %v, want %d", rawUnread, wantUnread)
		}
	}

	t.Run("sent resets positive unread_count to 0 and publishes post-COMMIT unread_count=0", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "unread-sent-reset")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))
		seedUnread(t, fix, 3)

		genRes := services.PrimaryGenerationResult{
			PrimaryModelID:    fix.primaryModel.ID,
			PrimaryModelUUID:  fix.primaryModel.UUID,
			PrimaryCreditTier: models.AIModelCreditTier5x,
			Content:           "All set!",
			Usage:             llm.TokenUsage{PromptTokens: 20, CompletionTokens: 10, TotalTokens: 30},
			LatencyMS:         100,
		}

		persisted, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			Generation:       &genRes,
			Outcome:          models.AITurnLogOutcomeSent,
		})
		if err != nil {
			t.Fatalf("PersistAITurn sent: %v", err)
		}

		conv := reloadConversation(t, ctx, fix.tenantID, fix.conversation.ID)
		if conv.UnreadCount != 0 {
			t.Fatalf("conv.UnreadCount = %d, want 0", conv.UnreadCount)
		}
		if persisted.PostCommit.ConversationUpdated == nil || persisted.PostCommit.ConversationUpdated.UnreadCount != 0 {
			t.Fatalf("expected PostCommit.ConversationUpdated with UnreadCount=0, got %+v", persisted.PostCommit.ConversationUpdated)
		}

		recorder := publishWithRecorder(t, persisted.PostCommit)
		assertRecordedUnread(t, recorder, 0)
	})

	t.Run("ask_text resets positive unread_count to 0 with and without optional message", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			body string
		}{
			{name: "with_message", body: "Please type your question."},
			{name: "without_message", body: ""},
		} {
			t.Run(tc.name, func(t *testing.T) {
				fix := seedAITurnFixture(t, ctx, "unread-ask-"+tc.name)
				setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))
				seedUnread(t, fix, 2)

				persisted, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
					TenantID:         fix.tenantID,
					TenantUUID:       fix.tenantUUID,
					ConversationID:   fix.conversation.ID,
					ConversationUUID: fix.conversation.UUID,
					TriggerMessageID: fix.triggerMessageID,
					Outcome:          models.AITurnLogOutcomeAskText,
					ResponseText:     tc.body,
				})
				if err != nil {
					t.Fatalf("PersistAITurn ask_text: %v", err)
				}

				conv := reloadConversation(t, ctx, fix.tenantID, fix.conversation.ID)
				if conv.UnreadCount != 0 {
					t.Fatalf("conv.UnreadCount = %d, want 0", conv.UnreadCount)
				}
				if persisted.PostCommit.ConversationUpdated == nil || persisted.PostCommit.ConversationUpdated.UnreadCount != 0 {
					t.Fatalf("expected PostCommit.ConversationUpdated with UnreadCount=0, got %+v", persisted.PostCommit.ConversationUpdated)
				}

				recorder := publishWithRecorder(t, persisted.PostCommit)
				assertRecordedUnread(t, recorder, 0)
			})
		}
	})

	t.Run("handoff_human and fallback_handoff preserve positive unread_count and raise zero to 1", func(t *testing.T) {
		for _, tc := range []struct {
			name          string
			outcome       string
			initialUnread int
			wantUnread    int
		}{
			{name: "handoff_human_preserves_4", outcome: models.AITurnLogOutcomeHandoffHuman, initialUnread: 4, wantUnread: 4},
			{name: "handoff_human_raises_0_to_1", outcome: models.AITurnLogOutcomeHandoffHuman, initialUnread: 0, wantUnread: 1},
			{name: "fallback_handoff_preserves_3", outcome: models.AITurnLogOutcomeFallbackHandoff, initialUnread: 3, wantUnread: 3},
			{name: "fallback_handoff_raises_0_to_1", outcome: models.AITurnLogOutcomeFallbackHandoff, initialUnread: 0, wantUnread: 1},
		} {
			t.Run(tc.name, func(t *testing.T) {
				fix := seedAITurnFixture(t, ctx, "unread-"+tc.name)
				setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))
				seedUnread(t, fix, tc.initialUnread)

				persisted, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
					TenantID:         fix.tenantID,
					TenantUUID:       fix.tenantUUID,
					ConversationID:   fix.conversation.ID,
					ConversationUUID: fix.conversation.UUID,
					TriggerMessageID: fix.triggerMessageID,
					Outcome:          tc.outcome,
				})
				if err != nil {
					t.Fatalf("PersistAITurn %s: %v", tc.outcome, err)
				}

				conv := reloadConversation(t, ctx, fix.tenantID, fix.conversation.ID)
				if conv.UnreadCount != tc.wantUnread {
					t.Fatalf("conv.UnreadCount = %d, want %d", conv.UnreadCount, tc.wantUnread)
				}
				if persisted.PostCommit.ConversationUpdated == nil || persisted.PostCommit.ConversationUpdated.UnreadCount != tc.wantUnread {
					t.Fatalf("PostCommit.ConversationUpdated.UnreadCount = %v, want %d", persisted.PostCommit.ConversationUpdated, tc.wantUnread)
				}

				recorder := publishWithRecorder(t, persisted.PostCommit)
				assertRecordedUnread(t, recorder, tc.wantUnread)
			})
		}
	})

	t.Run("rollback leaves unread_count untouched and emits nothing through broadcaster", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "unread-rollback")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))
		seedUnread(t, fix, 3)

		if _, err := db.Exec(ctx, `
			CREATE OR REPLACE FUNCTION fail_unread_turn_log_insert() RETURNS trigger AS $$
			BEGIN
				RAISE EXCEPTION 'simulated rollback on ai_turn_logs insert';
			END;
			$$ LANGUAGE plpgsql;

			CREATE TRIGGER trg_fail_unread_turn_log_insert
			BEFORE INSERT ON ai_turn_logs
			FOR EACH ROW EXECUTE FUNCTION fail_unread_turn_log_insert();
		`); err != nil {
			t.Fatalf("install rollback trigger: %v", err)
		}
		t.Cleanup(func() {
			_, _ = db.Exec(ctx, `
				DROP TRIGGER IF EXISTS trg_fail_unread_turn_log_insert ON ai_turn_logs;
				DROP FUNCTION IF EXISTS fail_unread_turn_log_insert();
			`)
		})

		recorder := ws.NewRecordingBroadcaster()
		res, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			Outcome:          models.AITurnLogOutcomeHandoffHuman,
		})
		if err == nil {
			t.Fatal("expected PersistAITurn to fail when ai_turn_logs insert fails")
		}
		if res.PostCommit.HasWork() {
			t.Fatalf("expected empty PostCommit on rollback, got %+v", res.PostCommit)
		}
		if got := len(recorder.Events()); got != 0 {
			t.Fatalf("expected 0 broadcast events on rollback, got %d", got)
		}

		conv := reloadConversation(t, ctx, fix.tenantID, fix.conversation.ID)
		if conv.UnreadCount != 3 {
			t.Fatalf("conv.UnreadCount after rollback = %d, want 3", conv.UnreadCount)
		}
	})
}

func TestPersistAITurnJEVHandoffSystemNoteMetadata(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	t0 := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	client.TravelTo(t0)

	t.Run("JEV handoff note merges additive system_event=jev_handoff and preserves legacy metadata and body", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "persist-jev-handoff-note")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		preTurn, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}

		jevReason := "  Customer requested escalation to billing specialist  "
		verdict := services.JEVVerdictHandoffHuman
		genRes := services.PrimaryGenerationResult{
			PrimaryModelID:    fix.primaryModel.ID,
			PrimaryModelUUID:  fix.primaryModel.UUID,
			PrimaryCreditTier: models.AIModelCreditTier5x,
			Content:           "Draft never sent",
			Usage:             llm.TokenUsage{PromptTokens: 30, CompletionTokens: 12, TotalTokens: 42},
			LatencyMS:         120,
		}
		noteBody := "AI paused and handed off to a human agent by JEV supervisor."
		jevTurn := services.JEVTurnResult{
			FinalGeneration: genRes,
			Supervision: services.JEVSupervisionResult{
				JEVEnabled:         true,
				Action:             services.SupervisorActionHandoffHuman,
				TurnLogOutcome:     models.AITurnLogOutcomeHandoffHuman,
				Verdict:            &verdict,
				RequestSystemNote:  true,
				SystemNoteBody:     noteBody,
				SystemNoteEvent:    models.SystemEventJEVHandoff,
				DecisionModelID:    fix.decisionModel.ID,
				DecisionCreditTier: models.AIModelCreditTier1x,
				LatencyMS:          80,
				Reason:             &jevReason,
			},
			Action:                 services.SupervisorActionHandoffHuman,
			TurnLogOutcome:         models.AITurnLogOutcomeHandoffHuman,
			RequestSystemNote:      true,
			SystemNoteBody:         noteBody,
			SystemNoteEvent:        models.SystemEventJEVHandoff,
			TotalPrimaryUsage:      genRes.Usage,
			TotalPrimaryLatencyMS:  120,
			TotalDecisionLatencyMS: 80,
			Reason:                 &jevReason,
		}

		persisted, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
			PreTurn:    &preTurn,
			Generation: &genRes,
			JEVTurn:    &jevTurn,
		})
		if err != nil {
			t.Fatalf("PersistAITurn: %v", err)
		}
		if persisted.SystemNote == nil {
			t.Fatal("expected JEV handoff system note")
		}
		if persisted.SystemNote.Body != noteBody {
			t.Fatalf("SystemNote.Body = %q, want %q", persisted.SystemNote.Body, noteBody)
		}

		meta := persisted.SystemNote.ChannelMetadata.V
		if meta["ai_handoff"] != true {
			t.Fatalf("meta[ai_handoff] = %v, want true", meta["ai_handoff"])
		}
		if meta["reason"] != "Customer requested escalation to billing specialist" {
			t.Fatalf("meta[reason] = %v, want trimmed reason", meta["reason"])
		}
		if meta["system_event"] != models.SystemEventJEVHandoff {
			t.Fatalf("meta[system_event] = %v, want %q", meta["system_event"], models.SystemEventJEVHandoff)
		}

		code, params := models.ExtractSystemEvent(meta)
		if code == nil || *code != models.SystemEventJEVHandoff {
			t.Fatalf("ExtractSystemEvent code = %v, want %q", code, models.SystemEventJEVHandoff)
		}
		if len(params) != 1 || params[models.SystemParamReason] != "Customer requested escalation to billing specialist" {
			t.Fatalf("ExtractSystemEvent params = %v", params)
		}
	})

	t.Run("JEV handoff system_params.reason applies shared 200-rune whitelist and redacts secrets/paths without truncating legacy reason", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "persist-jev-handoff-sanitize")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		preTurn, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}

		longReason := "Policy breach /var/app/secret.pem tenant_id=42 Bearer sk-or-v1-secret123456 " + strings.Repeat("á", 180)
		verdict := services.JEVVerdictHandoffHuman
		genRes := services.PrimaryGenerationResult{
			PrimaryModelID:    fix.primaryModel.ID,
			PrimaryModelUUID:  fix.primaryModel.UUID,
			PrimaryCreditTier: models.AIModelCreditTier5x,
			Content:           "Draft never sent",
			Usage:             llm.TokenUsage{PromptTokens: 20, CompletionTokens: 10, TotalTokens: 30},
			LatencyMS:         100,
		}
		jevTurn := services.JEVTurnResult{
			FinalGeneration: genRes,
			Supervision: services.JEVSupervisionResult{
				JEVEnabled:         true,
				Action:             services.SupervisorActionHandoffHuman,
				TurnLogOutcome:     models.AITurnLogOutcomeHandoffHuman,
				Verdict:            &verdict,
				RequestSystemNote:  true,
				SystemNoteBody:     "AI paused and handed off to a human agent by JEV supervisor.",
				SystemNoteEvent:    models.SystemEventJEVHandoff,
				DecisionModelID:    fix.decisionModel.ID,
				DecisionCreditTier: models.AIModelCreditTier1x,
				LatencyMS:          60,
				Reason:             &longReason,
			},
			Action:                 services.SupervisorActionHandoffHuman,
			TurnLogOutcome:         models.AITurnLogOutcomeHandoffHuman,
			RequestSystemNote:      true,
			SystemNoteBody:         "AI paused and handed off to a human agent by JEV supervisor.",
			SystemNoteEvent:        models.SystemEventJEVHandoff,
			TotalPrimaryUsage:      genRes.Usage,
			TotalPrimaryLatencyMS:  100,
			TotalDecisionLatencyMS: 60,
			Reason:                 &longReason,
		}

		persisted, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
			PreTurn:    &preTurn,
			Generation: &genRes,
			JEVTurn:    &jevTurn,
		})
		if err != nil {
			t.Fatalf("PersistAITurn: %v", err)
		}

		meta := persisted.SystemNote.ChannelMetadata.V
		if meta["ai_handoff"] != true {
			t.Fatalf("meta[ai_handoff] = %v, want true", meta["ai_handoff"])
		}
		legacyReason, _ := meta["reason"].(string)
		if utf8.RuneCountInString(legacyReason) <= models.MaxSystemParamRunes {
			t.Fatalf("expected legacy meta[reason] to preserve >200 rune sanitizeTurnReason length, got %d (%q)", utf8.RuneCountInString(legacyReason), legacyReason)
		}

		code, params := models.ExtractSystemEvent(meta)
		if code == nil || *code != models.SystemEventJEVHandoff {
			t.Fatalf("ExtractSystemEvent code = %v, want %q", code, models.SystemEventJEVHandoff)
		}
		paramReason := params[models.SystemParamReason]
		if gotRunes := utf8.RuneCountInString(paramReason); gotRunes != models.MaxSystemParamRunes {
			t.Fatalf("system_params.reason rune count = %d, want %d (%q)", gotRunes, models.MaxSystemParamRunes, paramReason)
		}
		if !strings.HasSuffix(paramReason, "...") {
			t.Fatalf("expected system_params.reason '...' suffix, got %q", paramReason)
		}
		for _, leaked := range []string{"/var/app/secret.pem", "=42", "sk-or-v1-secret123456"} {
			if strings.Contains(paramReason, leaked) {
				t.Fatalf("system_params.reason leaked %q: %q", leaked, paramReason)
			}
		}
	})
}

func TestPersistAITurnMediaPolicyHandoffSystemNoteMetadata(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	t0 := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	client.TravelTo(t0)

	t.Run("media-policy handoff preserves body and legacy metadata while merging additive system_event and system_params", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "persist-media-handoff-note")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			if err := model.Update(txCtx, &fix.primaryModel, db.Values{"supports_vision": false}); err != nil {
				return err
			}
			if err := model.Update(txCtx, &fix.defaultProfile, db.Values{
				"media_policy": models.AIProfileMediaPolicyAnalyzeWithAI,
			}); err != nil {
				return err
			}
			_, err := insertAttachmentForMessage(txCtx, fix.tenantID, fix.conversation.ID, fix.triggerMessageID, models.AttachmentStatusPending)
			return err
		}); err != nil {
			t.Fatalf("setup media handoff fixture: %v", err)
		}

		preTurn, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}

		persisted, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
			PreTurn: &preTurn,
		})
		if err != nil {
			t.Fatalf("PersistAITurn: %v", err)
		}
		if persisted.SystemNote == nil {
			t.Fatal("expected media-policy handoff system note")
		}
		if persisted.SystemNote.Body != preTurn.SystemNoteBody {
			t.Fatalf("SystemNote.Body = %q, want %q", persisted.SystemNote.Body, preTurn.SystemNoteBody)
		}

		meta := persisted.SystemNote.ChannelMetadata.V
		if meta["ai_handoff"] != true {
			t.Fatalf("meta[ai_handoff] = %v, want true", meta["ai_handoff"])
		}
		if meta["reason"] != services.PreTurnReasonMediaVisionUnsupported {
			t.Fatalf("meta[reason] = %v, want %q", meta["reason"], services.PreTurnReasonMediaVisionUnsupported)
		}
		if meta["system_event"] != models.SystemEventMediaPolicyHandoff {
			t.Fatalf("meta[system_event] = %v, want %q", meta["system_event"], models.SystemEventMediaPolicyHandoff)
		}

		code, params := models.ExtractSystemEvent(meta)
		if code == nil || *code != models.SystemEventMediaPolicyHandoff {
			t.Fatalf("ExtractSystemEvent code = %v, want %q", code, models.SystemEventMediaPolicyHandoff)
		}
		if len(params) != 1 || params[models.SystemParamReason] != services.PreTurnReasonMediaVisionUnsupported {
			t.Fatalf("ExtractSystemEvent params = %v", params)
		}
	})

	t.Run("media-policy handoff strips disk paths and secrets and caps system_params.reason at 200 runes", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "persist-media-handoff-sanitize")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			_, err := insertAttachmentForMessage(txCtx, fix.tenantID, fix.conversation.ID, fix.triggerMessageID, models.AttachmentStatusReady)
			return err
		}); err != nil {
			t.Fatalf("setup attachment: %v", err)
		}

		preTurn, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}

		sensitiveReason := "media_policy_handoff_human /var/app/storage/tenants/7/conversations/9/photo.png Bearer sk-or-v1-secret123456 " + strings.Repeat("á", 180)
		persisted, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
			PreTurn:       &preTurn,
			AIPauseReason: sensitiveReason,
		})
		if err != nil {
			t.Fatalf("PersistAITurn: %v", err)
		}

		meta := persisted.SystemNote.ChannelMetadata.V
		if meta["ai_handoff"] != true {
			t.Fatalf("meta[ai_handoff] = %v, want true", meta["ai_handoff"])
		}
		if meta["system_event"] != models.SystemEventMediaPolicyHandoff {
			t.Fatalf("meta[system_event] = %v, want %q", meta["system_event"], models.SystemEventMediaPolicyHandoff)
		}

		code, params := models.ExtractSystemEvent(meta)
		if code == nil || *code != models.SystemEventMediaPolicyHandoff {
			t.Fatalf("ExtractSystemEvent code = %v, want %q", code, models.SystemEventMediaPolicyHandoff)
		}
		paramReason := params[models.SystemParamReason]
		if gotRunes := utf8.RuneCountInString(paramReason); gotRunes != models.MaxSystemParamRunes {
			t.Fatalf("system_params.reason rune count = %d, want %d (%q)", gotRunes, models.MaxSystemParamRunes, paramReason)
		}
		if !strings.HasSuffix(paramReason, "...") {
			t.Fatalf("expected system_params.reason '...' suffix, got %q", paramReason)
		}
		for _, leaked := range []string{"/var/app/storage", "tenants/7", "photo.png", "sk-or-v1-secret123456"} {
			if strings.Contains(paramReason, leaked) {
				t.Fatalf("system_params.reason leaked %q: %q", leaked, paramReason)
			}
		}
	})
}

func TestPersistAITurnAIFallbackHandoffSystemNoteMetadata(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	t0 := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	client.TravelTo(t0)

	t.Run("JEV fallback handoff preserves body and legacy metadata while merging additive ai_fallback_handoff", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "persist-fallback-handoff-note")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		preTurn, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}

		handoffMsg := "Passing you to our support team."
		fbReason := "jev_fallback_handoff_human: provider_timeout"
		fbErr := "ai supervisor: decision provider timed out"
		genRes := services.PrimaryGenerationResult{
			PrimaryModelID:    fix.primaryModel.ID,
			PrimaryModelUUID:  fix.primaryModel.UUID,
			PrimaryCreditTier: models.AIModelCreditTier5x,
			Content:           "Draft never sent",
			Usage:             llm.TokenUsage{PromptTokens: 40, CompletionTokens: 15, TotalTokens: 55},
			LatencyMS:         150,
		}
		noteBody := "AI paused and handed off to a human agent after JEV supervisor fallback."
		jevTurn := services.JEVTurnResult{
			FinalGeneration: genRes,
			Supervision: services.JEVSupervisionResult{
				JEVEnabled:         true,
				Action:             services.SupervisorActionHandoffHuman,
				TurnLogOutcome:     models.AITurnLogOutcomeFallbackHandoff,
				HandoffMessage:     &handoffMsg,
				RequestSystemNote:  true,
				SystemNoteBody:     noteBody,
				SystemNoteEvent:    models.SystemEventAIFallbackHandoff,
				DecisionModelID:    fix.decisionModel.ID,
				DecisionCreditTier: models.AIModelCreditTier1x,
				LatencyMS:          5000,
				FallbackApplied:    true,
				FallbackAction:     models.AIProfileJEVFallbackActionHandoffHuman,
				Reason:             &fbReason,
				SanitizedError:     &fbErr,
			},
			Action:                 services.SupervisorActionHandoffHuman,
			TurnLogOutcome:         models.AITurnLogOutcomeFallbackHandoff,
			HandoffMessage:         &handoffMsg,
			RequestSystemNote:      true,
			SystemNoteBody:         noteBody,
			SystemNoteEvent:        models.SystemEventAIFallbackHandoff,
			TotalPrimaryUsage:      genRes.Usage,
			TotalPrimaryLatencyMS:  150,
			TotalDecisionLatencyMS: 5000,
			Reason:                 &fbReason,
			SanitizedError:         &fbErr,
		}

		persisted, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
			PreTurn:    &preTurn,
			Generation: &genRes,
			JEVTurn:    &jevTurn,
		})
		if err != nil {
			t.Fatalf("PersistAITurn: %v", err)
		}
		if persisted.SystemNote == nil {
			t.Fatal("expected fallback handoff system note")
		}
		if persisted.SystemNote.Body != noteBody {
			t.Fatalf("SystemNote.Body = %q, want %q", persisted.SystemNote.Body, noteBody)
		}

		meta := persisted.SystemNote.ChannelMetadata.V
		if meta["ai_handoff"] != true {
			t.Fatalf("meta[ai_handoff] = %v, want true", meta["ai_handoff"])
		}
		if meta["reason"] != fbReason {
			t.Fatalf("meta[reason] = %v, want %q", meta["reason"], fbReason)
		}
		if meta["system_event"] != models.SystemEventAIFallbackHandoff {
			t.Fatalf("meta[system_event] = %v, want %q", meta["system_event"], models.SystemEventAIFallbackHandoff)
		}

		code, params := models.ExtractSystemEvent(meta)
		if code == nil || *code != models.SystemEventAIFallbackHandoff {
			t.Fatalf("ExtractSystemEvent code = %v, want %q", code, models.SystemEventAIFallbackHandoff)
		}
		if len(params) != 1 || params[models.SystemParamReason] != fbReason {
			t.Fatalf("ExtractSystemEvent params = %v", params)
		}
	})

	t.Run("direct fallback outcome without JEVTurn uses default fallback body, maps to ai_fallback_handoff, and sanitizes diagnostics", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "persist-direct-fallback-sanitize")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

		preTurn, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}

		diagReason := "retry limit reached: provider failed at /var/app/storage/key.pem tenant_id=42 external_message_id=wamid.777 Bearer sk-or-v1-secret123456 " + strings.Repeat("á", 170)
		persisted, err := services.PersistAITurn(ctx, services.AITurnPersistenceInput{
			PreTurn: &preTurn,
			Outcome: models.AITurnLogOutcomeFallbackHandoff,
			Reason:  &diagReason,
		})
		if err != nil {
			t.Fatalf("PersistAITurn: %v", err)
		}
		if persisted.SystemNote == nil {
			t.Fatal("expected fallback handoff system note")
		}
		if persisted.SystemNote.Body != "AI paused and handed off to a human agent after fallback." {
			t.Fatalf("unexpected fallback SystemNote.Body: %q", persisted.SystemNote.Body)
		}

		meta := persisted.SystemNote.ChannelMetadata.V
		if meta["ai_handoff"] != true {
			t.Fatalf("meta[ai_handoff] = %v, want true", meta["ai_handoff"])
		}
		legacyReason, _ := meta["reason"].(string)
		if legacyReason == "" {
			t.Fatal("expected legacy meta[reason] preserved")
		}
		if meta["system_event"] != models.SystemEventAIFallbackHandoff {
			t.Fatalf("meta[system_event] = %v, want %q", meta["system_event"], models.SystemEventAIFallbackHandoff)
		}

		code, params := models.ExtractSystemEvent(meta)
		if code == nil || *code != models.SystemEventAIFallbackHandoff {
			t.Fatalf("ExtractSystemEvent code = %v, want %q", code, models.SystemEventAIFallbackHandoff)
		}
		paramReason := params[models.SystemParamReason]
		if gotRunes := utf8.RuneCountInString(paramReason); gotRunes != models.MaxSystemParamRunes {
			t.Fatalf("system_params.reason rune count = %d, want %d (%q)", gotRunes, models.MaxSystemParamRunes, paramReason)
		}
		if !strings.HasSuffix(paramReason, "...") {
			t.Fatalf("expected system_params.reason '...' suffix, got %q", paramReason)
		}
		for _, leaked := range []string{"/var/app/storage", "=42", "wamid.777", "sk-or-v1-secret123456"} {
			if strings.Contains(paramReason, leaked) {
				t.Fatalf("system_params.reason leaked %q: %q", leaked, paramReason)
			}
		}
	})
}
