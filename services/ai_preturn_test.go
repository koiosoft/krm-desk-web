package services_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/models"
	"app/services"
	"app/tests"
)

func TestEvaluateAIPreTurnInputGuards(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	invalidCases := []struct {
		name  string
		ctx   context.Context
		input services.AIPreTurnInput
	}{
		{
			name: "nil context",
			ctx:  nil,
			input: services.AIPreTurnInput{
				TenantID:         1,
				ConversationID:   2,
				TriggerMessageID: 3,
			},
		},
		{
			name: "non-positive tenant_id",
			ctx:  ctx,
			input: services.AIPreTurnInput{
				TenantID:         0,
				ConversationID:   2,
				TriggerMessageID: 3,
			},
		},
		{
			name: "non-positive conversation_id",
			ctx:  ctx,
			input: services.AIPreTurnInput{
				TenantID:         1,
				ConversationID:   0,
				TriggerMessageID: 3,
			},
		},
		{
			name: "non-positive trigger_message_id",
			ctx:  ctx,
			input: services.AIPreTurnInput{
				TenantID:         1,
				ConversationID:   2,
				TriggerMessageID: 0,
			},
		},
		{
			name: "negative retry_count",
			ctx:  ctx,
			input: services.AIPreTurnInput{
				TenantID:         1,
				ConversationID:   2,
				TriggerMessageID: 3,
				RetryCount:       -1,
			},
		},
		{
			name: "retry_count above 1",
			ctx:  ctx,
			input: services.AIPreTurnInput{
				TenantID:         1,
				ConversationID:   2,
				TriggerMessageID: 3,
				RetryCount:       2,
			},
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := services.EvaluateAIPreTurn(tc.ctx, tc.input); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestEvaluateAIPreTurnStaleJobCoalescingAndNoop(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	t0 := time.Date(2026, 12, 26, 15, 0, 0, 0, time.UTC)
	client.TravelTo(t0)

	fix := seedAITurnFixture(t, ctx, "preturn-coalesce")
	setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, t0.Add(24*time.Hour))

	t.Run("absorbs trigger when newer inbound has id greater than trigger_message_id", func(t *testing.T) {
		var secondMsgID int64
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			msg2 := models.Message{
				TenantID:       fix.tenantID,
				UUID:           str.UUID7(),
				ConversationID: fix.conversation.ID,
				Direction:      models.MessageDirectionInbound,
				SenderType:     models.MessageSenderTypeContact,
				Body:           "Follow-up message",
				DeliveryStatus: models.MessageDeliveryStatusSent,
			}
			if err := model.Create(txCtx, &msg2); err != nil {
				return err
			}
			secondMsgID = msg2.ID
			return nil
		}); err != nil {
			t.Fatalf("insert second inbound: %v", err)
		}

		// Older job for fix.triggerMessageID is absorbed as a no-op with 0 logs.
		staleRes, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
			EnqueuedAt:       t0,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn stale: %v", err)
		}
		if staleRes.Decision != services.AIPreTurnDecisionNoop || !staleRes.AbsorbedStale || staleRes.ShouldCallLLM || staleRes.TokensUsed != 0 || staleRes.TurnLog != nil || staleRes.Snapshot != nil {
			t.Fatalf("unexpected stale result: %+v", staleRes)
		}

		if count := countTurnLogsForConversation(t, ctx, fix.tenantID, fix.conversation.ID); count != 0 {
			t.Fatalf("turn log count = %d, want 0 for absorbed stale job", count)
		}

		// Latest job for secondMsgID proceeds and closes Tx1 before LLM call.
		client.Travel(4 * time.Second)
		latestRes, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: secondMsgID,
			EnqueuedAt:       t0,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn latest: %v", err)
		}
		if latestRes.Decision != services.AIPreTurnDecisionProceed || !latestRes.ShouldCallLLM || latestRes.AbsorbedStale || latestRes.Snapshot == nil {
			t.Fatalf("unexpected latest result: %+v", latestRes)
		}
		if db.InTransaction(ctx) {
			t.Fatal("expected Tx1 to be closed after EvaluateAIPreTurn")
		}
	})

	t.Run("absorbs trigger when inbound message has created_at greater than trigger timestamp even with lower id", func(t *testing.T) {
		fixOutOfOrder := seedAITurnFixture(t, ctx, "preturn-ooo")
		setConversationWindow(t, ctx, fixOutOfOrder.tenantID, fixOutOfOrder.conversation.ID, t0.Add(24*time.Hour))

		var (
			olderIDWithLaterTime int64
			newerIDWithEarlyTime int64
		)
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fixOutOfOrder.tenantID, func(txCtx context.Context) error {
			// Insert an inbound message with a lower ID whose created_at is later than the trigger.
			m1 := models.Message{
				TenantID:       fixOutOfOrder.tenantID,
				UUID:           str.UUID7(),
				ConversationID: fixOutOfOrder.conversation.ID,
				Direction:      models.MessageDirectionInbound,
				SenderType:     models.MessageSenderTypeContact,
				Body:           "Delayed timestamp",
				DeliveryStatus: models.MessageDeliveryStatusSent,
				CreatedAt:      t0.Add(10 * time.Second),
				UpdatedAt:      t0.Add(10 * time.Second),
			}
			if err := model.Create(txCtx, &m1); err != nil {
				return err
			}
			olderIDWithLaterTime = m1.ID

			m2 := models.Message{
				TenantID:       fixOutOfOrder.tenantID,
				UUID:           str.UUID7(),
				ConversationID: fixOutOfOrder.conversation.ID,
				Direction:      models.MessageDirectionInbound,
				SenderType:     models.MessageSenderTypeContact,
				Body:           "Earlier timestamp",
				DeliveryStatus: models.MessageDeliveryStatusSent,
				CreatedAt:      t0.Add(2 * time.Second),
				UpdatedAt:      t0.Add(2 * time.Second),
			}
			if err := model.Create(txCtx, &m2); err != nil {
				return err
			}
			newerIDWithEarlyTime = m2.ID
			return nil
		}); err != nil {
			t.Fatalf("seed out-of-order messages: %v", err)
		}

		res, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fixOutOfOrder.tenantID,
			TenantUUID:       fixOutOfOrder.tenantUUID,
			ConversationID:   fixOutOfOrder.conversation.ID,
			ConversationUUID: fixOutOfOrder.conversation.UUID,
			TriggerMessageID: newerIDWithEarlyTime,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}
		if res.Decision != services.AIPreTurnDecisionNoop || !res.AbsorbedStale || res.ShouldCallLLM {
			t.Fatalf("expected stale absorption for created_at > trigger timestamp (other id=%d < trigger=%d), got %+v", olderIDWithLaterTime, newerIDWithEarlyTime, res)
		}
	})

	t.Run("internal note after trigger does not absorb inbound trigger", func(t *testing.T) {
		fixNote := seedAITurnFixture(t, ctx, "preturn-note-nonstale")
		setConversationWindow(t, ctx, fixNote.tenantID, fixNote.conversation.ID, t0.Add(24*time.Hour))

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fixNote.tenantID, func(txCtx context.Context) error {
			note := models.Message{
				TenantID:       fixNote.tenantID,
				UUID:           str.UUID7(),
				ConversationID: fixNote.conversation.ID,
				Direction:      models.MessageDirectionInternalNote,
				SenderType:     models.MessageSenderTypeSystem,
				Body:           "Internal system observation",
				DeliveryStatus: models.MessageDeliveryStatusSent,
			}
			return model.Create(txCtx, &note)
		}); err != nil {
			t.Fatalf("insert internal note: %v", err)
		}

		res, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fixNote.tenantID,
			TenantUUID:       fixNote.tenantUUID,
			ConversationID:   fixNote.conversation.ID,
			ConversationUUID: fixNote.conversation.UUID,
			TriggerMessageID: fixNote.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}
		if res.Decision != services.AIPreTurnDecisionProceed || !res.ShouldCallLLM {
			t.Fatalf("expected proceed when only internal_note followed trigger, got %+v", res)
		}
		for _, m := range res.Snapshot.Messages {
			if m.Direction == models.MessageDirectionInternalNote {
				t.Fatalf("internal_note leaked into snapshot messages: %+v", m)
			}
		}
	})

	t.Run("missing conversation or trigger message returns noop without error", func(t *testing.T) {
		missingConvRes, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			ConversationID:   fix.conversation.ID + 999999,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil || missingConvRes.Decision != services.AIPreTurnDecisionNoop || missingConvRes.ShouldCallLLM {
			t.Fatalf("missing conversation = (%+v, %v), want noop", missingConvRes, err)
		}

		missingMsgRes, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			ConversationID:   fix.conversation.ID,
			TriggerMessageID: fix.triggerMessageID + 999999,
		})
		if err != nil || missingMsgRes.Decision != services.AIPreTurnDecisionNoop || missingMsgRes.ShouldCallLLM {
			t.Fatalf("missing trigger msg = (%+v, %v), want noop", missingMsgRes, err)
		}
	})
}

func TestEvaluateAIPreTurnEligibilityAndMessagingWindows(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	now := time.Date(2026, 12, 26, 16, 0, 0, 0, time.UTC)
	client.TravelTo(now)

	t.Run("non-open status and ai_paused log skipped_preturn at 0 tokens", func(t *testing.T) {
		cases := []struct {
			name       string
			wantReason string
			mutate     func(ctx context.Context, fix aiTurnTestFixture) error
		}{
			{
				name:       "resolved conversation",
				wantReason: services.PreTurnReasonConversationNotOpen,
				mutate: func(txCtx context.Context, fix aiTurnTestFixture) error {
					return model.Update(txCtx, &fix.conversation, db.Values{"status": models.ConversationStatusResolved})
				},
			},
			{
				name:       "abandoned conversation",
				wantReason: services.PreTurnReasonConversationNotOpen,
				mutate: func(txCtx context.Context, fix aiTurnTestFixture) error {
					return model.Update(txCtx, &fix.conversation, db.Values{"status": models.ConversationStatusAbandoned})
				},
			},
			{
				name:       "ai_paused true",
				wantReason: services.PreTurnReasonAIPaused,
				mutate: func(txCtx context.Context, fix aiTurnTestFixture) error {
					return model.Update(txCtx, &fix.conversation, db.Values{"ai_paused": true})
				},
			},
			{
				name:       "ineligible human agent",
				wantReason: services.PreTurnReasonIneligibleConfig,
				mutate: func(txCtx context.Context, fix aiTurnTestFixture) error {
					return model.Update(txCtx, &fix.conversation, db.Values{"assigned_agent_id": fix.humanAgent.ID})
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				fix := seedAITurnFixture(t, ctx, "preturn-elig-"+strings.ReplaceAll(tc.name, " ", "-"))
				setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, now.Add(2*time.Hour))

				if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
					return tc.mutate(txCtx, fix)
				}); err != nil {
					t.Fatalf("mutate fixture: %v", err)
				}

				res, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
					TenantID:         fix.tenantID,
					TenantUUID:       fix.tenantUUID,
					ConversationID:   fix.conversation.ID,
					ConversationUUID: fix.conversation.UUID,
					TriggerMessageID: fix.triggerMessageID,
				})
				if err != nil {
					t.Fatalf("EvaluateAIPreTurn: %v", err)
				}
				assertSkippedPreTurnAtZeroTokens(t, ctx, fix.tenantID, fix.conversation.ID, tc.wantReason, now, res)
			})
		}
	})

	t.Run("whatsapp expired, boundary, and nil messaging_window_expires_at log skipped_preturn at 0 tokens", func(t *testing.T) {
		windowCases := []struct {
			name      string
			expiresAt *time.Time
		}{
			{"past window", new(now.Add(-time.Minute))},
			{"exact boundary equals now", new(now)},
			{"nil window on whatsapp", nil},
		}

		for _, wc := range windowCases {
			t.Run(wc.name, func(t *testing.T) {
				fix := seedAITurnFixture(t, ctx, "preturn-wa-win-"+strings.ReplaceAll(wc.name, " ", "-"))
				if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
					return model.Update(txCtx, &fix.conversation, db.Values{
						"messaging_window_expires_at": wc.expiresAt,
					})
				}); err != nil {
					t.Fatalf("update window: %v", err)
				}

				res, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
					TenantID:         fix.tenantID,
					TenantUUID:       fix.tenantUUID,
					ConversationID:   fix.conversation.ID,
					ConversationUUID: fix.conversation.UUID,
					TriggerMessageID: fix.triggerMessageID,
				})
				if err != nil {
					t.Fatalf("EvaluateAIPreTurn: %v", err)
				}
				assertSkippedPreTurnAtZeroTokens(t, ctx, fix.tenantID, fix.conversation.ID, services.PreTurnReasonMessagingWindowExpired, now, res)
				if res.TurnLog.AgentID == nil || *res.TurnLog.AgentID != fix.defaultAgent.ID ||
					res.TurnLog.AIProfileID == nil || *res.TurnLog.AIProfileID != fix.defaultProfile.ID ||
					res.TurnLog.PrimaryModelID == nil || *res.TurnLog.PrimaryModelID != fix.primaryModel.ID {
					t.Fatalf("expected skipped_preturn log to record resolved agent/profile/model IDs, got %+v", res.TurnLog)
				}
			})
		}
	})

	t.Run("non-whatsapp inbox without messaging window proceeds, while expired explicit window skips", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "preturn-livechat-win")
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.inbox, db.Values{
				"channel": models.InboxChannelLivechat,
			})
		}); err != nil {
			t.Fatalf("update inbox channel: %v", err)
		}

		res, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn livechat nil window: %v", err)
		}
		if res.Decision != services.AIPreTurnDecisionProceed || !res.ShouldCallLLM {
			t.Fatalf("expected livechat nil window to proceed, got %+v", res)
		}

		expired := now.Add(-time.Second)
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, expired)
		resExpired, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn expired explicit window: %v", err)
		}
		assertSkippedPreTurnAtZeroTokens(t, ctx, fix.tenantID, fix.conversation.ID, services.PreTurnReasonMessagingWindowExpired, now, resExpired)
	})
}

func TestEvaluateAIPreTurnMediaPoliciesAndAttachmentReadiness(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	now := time.Date(2026, 12, 26, 17, 0, 0, 0, time.UTC)
	client.TravelTo(now)

	t.Run("handoff_human runs before attachment readiness with 0 tokens, requests pause, note, and optional message", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "media-handoff-pending")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, now.Add(12*time.Hour))

		configuredMsg := "Transferring you to a specialist to review your image."
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			if err := model.Update(txCtx, &fix.defaultProfile, db.Values{
				"media_policy":          models.AIProfileMediaPolicyHandoffHuman,
				"media_handoff_message": configuredMsg,
			}); err != nil {
				return err
			}
			_, err := insertAttachmentForMessage(txCtx, fix.tenantID, fix.conversation.ID, fix.triggerMessageID, models.AttachmentStatusPending)
			return err
		}); err != nil {
			t.Fatalf("setup handoff_human fixture: %v", err)
		}

		res, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}
		if res.Decision != services.AIPreTurnDecisionHandoffHuman ||
			res.Outcome != models.AITurnLogOutcomeHandoffHuman ||
			res.ShouldCallLLM ||
			res.ShouldWaitAttachment ||
			res.TokensUsed != 0 ||
			res.AIPauseReason == "" ||
			!res.RequestSystemNote ||
			strings.TrimSpace(res.SystemNoteBody) == "" ||
			res.SystemNoteEvent != models.SystemEventMediaPolicyHandoff ||
			res.OptionalMessage == nil || *res.OptionalMessage != configuredMsg ||
			res.Snapshot == nil {
			t.Fatalf("unexpected handoff_human result: %+v", res)
		}

		// Pre-Turn requests pause rather than mutating ai_paused prematurely inside Tx1.
		conv := reloadConversation(t, ctx, fix.tenantID, fix.conversation.ID)
		if conv.AIPaused {
			t.Fatal("expected Tx1 Pre-Turn to leave ai_paused=false until caller commits handoff")
		}
	})

	t.Run("handoff_human allows nil optional message when neither media_handoff_message nor handoff_message is configured", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "media-handoff-no-msg")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, now.Add(12*time.Hour))

		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			_, err := insertAttachmentForMessage(txCtx, fix.tenantID, fix.conversation.ID, fix.triggerMessageID, models.AttachmentStatusReady)
			return err
		}); err != nil {
			t.Fatalf("setup attachment: %v", err)
		}

		res, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}
		if res.Decision != services.AIPreTurnDecisionHandoffHuman || !res.RequestSystemNote || res.SystemNoteEvent != models.SystemEventMediaPolicyHandoff || res.OptionalMessage != nil {
			t.Fatalf("expected handoff_human with nil OptionalMessage, got %+v", res)
		}
	})

	t.Run("ask_text runs before attachment readiness with 0 tokens and leaves ai_paused false", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "media-ask-text-pending")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, now.Add(12*time.Hour))

		askMsg := "Please describe your question in text so I can help."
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

		res, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}
		if res.Decision != services.AIPreTurnDecisionAskText ||
			res.Outcome != models.AITurnLogOutcomeAskText ||
			res.ShouldCallLLM ||
			res.ShouldWaitAttachment ||
			res.TokensUsed != 0 ||
			res.RequestSystemNote ||
			res.SystemNoteEvent != "" ||
			res.OptionalMessage == nil || *res.OptionalMessage != askMsg {
			t.Fatalf("unexpected ask_text result: %+v", res)
		}

		conv := reloadConversation(t, ctx, fix.tenantID, fix.conversation.ID)
		if conv.AIPaused {
			t.Fatal("ask_text must leave ai_paused=false")
		}
	})

	t.Run("analyze_with_ai falls back to handoff_human at 0 tokens when supports_vision is false", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "media-analyze-no-vision")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, now.Add(12*time.Hour))

		fallbackMsg := "A human agent will inspect your media shortly."
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			if err := model.Update(txCtx, &fix.primaryModel, db.Values{"supports_vision": false}); err != nil {
				return err
			}
			if err := model.Update(txCtx, &fix.defaultProfile, db.Values{
				"media_policy":    models.AIProfileMediaPolicyAnalyzeWithAI,
				"handoff_message": fallbackMsg,
			}); err != nil {
				return err
			}
			// Pending attachment must NOT cause wait when supports_vision is false.
			_, err := insertAttachmentForMessage(txCtx, fix.tenantID, fix.conversation.ID, fix.triggerMessageID, models.AttachmentStatusPending)
			return err
		}); err != nil {
			t.Fatalf("setup non-vision fixture: %v", err)
		}

		res, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}
		if res.Decision != services.AIPreTurnDecisionHandoffHuman ||
			res.Outcome != models.AITurnLogOutcomeHandoffHuman ||
			res.Reason != services.PreTurnReasonMediaVisionUnsupported ||
			res.ShouldWaitAttachment ||
			res.ShouldCallLLM ||
			res.TokensUsed != 0 ||
			!res.RequestSystemNote ||
			res.SystemNoteEvent != models.SystemEventMediaPolicyHandoff ||
			res.OptionalMessage == nil || *res.OptionalMessage != fallbackMsg {
			t.Fatalf("unexpected non-vision fallback result: %+v", res)
		}
	})

	t.Run("analyze_with_ai with supports_vision waits on pending, proceeds on ready, and falls back on failed", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "media-analyze-vision")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, now.Add(12*time.Hour))

		var attID int64
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			if err := model.Update(txCtx, &fix.primaryModel, db.Values{"supports_vision": true}); err != nil {
				return err
			}
			if err := model.Update(txCtx, &fix.defaultProfile, db.Values{
				"media_policy": models.AIProfileMediaPolicyAnalyzeWithAI,
			}); err != nil {
				return err
			}
			var err error
			attID, err = insertAttachmentForMessage(txCtx, fix.tenantID, fix.conversation.ID, fix.triggerMessageID, models.AttachmentStatusPending)
			return err
		}); err != nil {
			t.Fatalf("setup vision fixture: %v", err)
		}

		// 1. Pending attachment -> wait_attachment
		waitRes, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn wait: %v", err)
		}
		if waitRes.Decision != services.AIPreTurnDecisionWaitAttachment ||
			!waitRes.ShouldWaitAttachment ||
			waitRes.ShouldCallLLM ||
			waitRes.TokensUsed != 0 ||
			len(waitRes.PendingAttachmentIDs) != 1 || waitRes.PendingAttachmentIDs[0] != attID {
			t.Fatalf("unexpected wait result: %+v", waitRes)
		}

		// 2. Ready attachment -> proceed with attachment in immutable snapshot
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			_, err := db.Table("attachments").
				WhereEq("tenant_id", fix.tenantID).
				WhereEq("id", attID).
				Update(txCtx, db.Values{
					"status":       models.AttachmentStatusReady,
					"storage_path": fmt.Sprintf("tenants/%d/conversations/%d/img.png", fix.tenantID, fix.conversation.ID),
					"size_bytes":   2048,
				})
			return err
		}); err != nil {
			t.Fatalf("mark attachment ready: %v", err)
		}

		readyRes, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn ready: %v", err)
		}
		if readyRes.Decision != services.AIPreTurnDecisionProceed ||
			!readyRes.ShouldCallLLM ||
			readyRes.ShouldWaitAttachment ||
			readyRes.Snapshot == nil ||
			len(readyRes.Snapshot.CurrentTurnAttachments) != 1 ||
			readyRes.Snapshot.CurrentTurnAttachments[0].Status != models.AttachmentStatusReady {
			t.Fatalf("unexpected ready result: %+v", readyRes)
		}

		// 3. Failed attachment -> handoff_human at 0 tokens (never wait forever)
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			_, err := db.Table("attachments").
				WhereEq("tenant_id", fix.tenantID).
				WhereEq("id", attID).
				Update(txCtx, db.Values{"status": models.AttachmentStatusFailed})
			return err
		}); err != nil {
			t.Fatalf("mark attachment failed: %v", err)
		}

		failedRes, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessageID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn failed attachment: %v", err)
		}
		if services.PreTurnReasonMediaAttachmentFailed != "attachment_failed_fallback" ||
			failedRes.Decision != services.AIPreTurnDecisionHandoffHuman ||
			failedRes.Reason != services.PreTurnReasonMediaAttachmentFailed ||
			failedRes.SystemNoteEvent != models.SystemEventMediaPolicyHandoff ||
			failedRes.TokensUsed != 0 ||
			failedRes.ShouldWaitAttachment ||
			failedRes.ShouldCallLLM {
			t.Fatalf("unexpected failed attachment result: %+v", failedRes)
		}
	})

	t.Run("prior turn attachment before outbound reply does not affect new text turn", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "media-prior-turn")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, now.Add(12*time.Hour))

		var latestInboundID int64
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			if _, err := insertAttachmentForMessage(txCtx, fix.tenantID, fix.conversation.ID, fix.triggerMessageID, models.AttachmentStatusReady); err != nil {
				return err
			}
			outbound := models.Message{
				TenantID:       fix.tenantID,
				UUID:           str.UUID7(),
				ConversationID: fix.conversation.ID,
				Direction:      models.MessageDirectionOutbound,
				SenderType:     models.MessageSenderTypeAgent,
				SenderAgentID:  &fix.defaultAgent.ID,
				Body:           "Please send text.",
				DeliveryStatus: models.MessageDeliveryStatusSent,
			}
			if err := model.Create(txCtx, &outbound); err != nil {
				return err
			}
			inbound2 := models.Message{
				TenantID:       fix.tenantID,
				UUID:           str.UUID7(),
				ConversationID: fix.conversation.ID,
				Direction:      models.MessageDirectionInbound,
				SenderType:     models.MessageSenderTypeContact,
				Body:           "Here is my order number 12345",
				DeliveryStatus: models.MessageDeliveryStatusSent,
			}
			if err := model.Create(txCtx, &inbound2); err != nil {
				return err
			}
			latestInboundID = inbound2.ID
			return nil
		}); err != nil {
			t.Fatalf("setup prior turn: %v", err)
		}

		res, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: latestInboundID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}
		if res.Decision != services.AIPreTurnDecisionProceed || !res.ShouldCallLLM || len(res.Snapshot.CurrentTurnAttachments) != 0 {
			t.Fatalf("expected text turn after outbound reply to proceed cleanly, got %+v", res)
		}
	})

	t.Run("coalesced burst includes earlier inbound attachment when no outbound reply intervened", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "media-coalesced-burst")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, now.Add(12*time.Hour))

		var (
			attID int64
			m2ID  int64
		)
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			if err := model.Update(txCtx, &fix.primaryModel, db.Values{"supports_vision": true}); err != nil {
				return err
			}
			if err := model.Update(txCtx, &fix.defaultProfile, db.Values{
				"media_policy": models.AIProfileMediaPolicyAnalyzeWithAI,
			}); err != nil {
				return err
			}
			var err error
			attID, err = insertAttachmentForMessage(txCtx, fix.tenantID, fix.conversation.ID, fix.triggerMessageID, models.AttachmentStatusPending)
			if err != nil {
				return err
			}
			m2 := models.Message{
				TenantID:       fix.tenantID,
				UUID:           str.UUID7(),
				ConversationID: fix.conversation.ID,
				Direction:      models.MessageDirectionInbound,
				SenderType:     models.MessageSenderTypeContact,
				Body:           "Please check the photo above",
				DeliveryStatus: models.MessageDeliveryStatusSent,
			}
			if err := model.Create(txCtx, &m2); err != nil {
				return err
			}
			m2ID = m2.ID
			return nil
		}); err != nil {
			t.Fatalf("setup coalesced burst: %v", err)
		}

		res, err := services.EvaluateAIPreTurn(ctx, services.NewAIPreTurnInput(services.AITurnJobPayload{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: m2ID,
			EnqueuedAt:       now,
		}))
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}
		if res.Decision != services.AIPreTurnDecisionWaitAttachment || !res.ShouldWaitAttachment || len(res.PendingAttachmentIDs) != 1 || res.PendingAttachmentIDs[0] != attID {
			t.Fatalf("expected wait_attachment for coalesced burst attachment %d, got %+v", attID, res)
		}
	})

	t.Run("history_limit=1 restricts LLM history without hiding media on first message of 3-message inbound burst", func(t *testing.T) {
		for _, tc := range []struct {
			name            string
			mediaPolicy     string
			wantDecision    services.AIPreTurnDecision
			wantOutcome     string
			wantReason      string
			wantRequestNote bool
			wantOptionalMsg string
		}{
			{
				name:            "handoff_human",
				mediaPolicy:     models.AIProfileMediaPolicyHandoffHuman,
				wantDecision:    services.AIPreTurnDecisionHandoffHuman,
				wantOutcome:     models.AITurnLogOutcomeHandoffHuman,
				wantReason:      services.PreTurnReasonMediaHandoffHuman,
				wantRequestNote: true,
				wantOptionalMsg: "A human agent will review your attachment.",
			},
			{
				name:            "ask_text",
				mediaPolicy:     models.AIProfileMediaPolicyAskText,
				wantDecision:    services.AIPreTurnDecisionAskText,
				wantOutcome:     models.AITurnLogOutcomeAskText,
				wantReason:      services.PreTurnReasonMediaAskText,
				wantRequestNote: false,
				wantOptionalMsg: "Please describe your issue in text.",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				fix := seedAITurnFixture(t, ctx, "media-history-limit-1-"+tc.name)
				setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, now.Add(12*time.Hour))

				var (
					attID      int64
					triggerID  int64
					firstMsgAt = now.Add(1 * time.Second)
				)
				if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
					if err := model.Update(txCtx, &fix.defaultProfile, db.Values{
						"history_limit":          1,
						"media_policy":           tc.mediaPolicy,
						"media_handoff_message":  "A human agent will review your attachment.",
						"media_ask_text_message": "Please describe your issue in text.",
					}); err != nil {
						return err
					}
					if err := model.Update(txCtx, &fix.defaultConfig, db.Values{
						"overrides": db.NewJSON(map[string]any{"history_limit": 1}),
					}); err != nil {
						return err
					}

					// First burst message (seeded triggerMessageID) carries the attachment.
					var err error
					attID, err = insertAttachmentForMessage(txCtx, fix.tenantID, fix.conversation.ID, fix.triggerMessageID, models.AttachmentStatusReady)
					if err != nil {
						return err
					}

					// Internal note in the middle must not break the current-turn boundary.
					note := models.Message{
						TenantID:       fix.tenantID,
						UUID:           str.UUID7(),
						ConversationID: fix.conversation.ID,
						Direction:      models.MessageDirectionInternalNote,
						SenderType:     models.MessageSenderTypeSystem,
						Body:           "internal note during burst",
						DeliveryStatus: models.MessageDeliveryStatusSent,
						CreatedAt:      firstMsgAt.Add(1 * time.Second),
						UpdatedAt:      firstMsgAt.Add(1 * time.Second),
					}
					if err := model.Create(txCtx, &note); err != nil {
						return err
					}

					// Second and third inbound burst messages are text-only.
					m2 := models.Message{
						TenantID:       fix.tenantID,
						UUID:           str.UUID7(),
						ConversationID: fix.conversation.ID,
						Direction:      models.MessageDirectionInbound,
						SenderType:     models.MessageSenderTypeContact,
						Body:           "Second inbound message",
						DeliveryStatus: models.MessageDeliveryStatusSent,
						CreatedAt:      firstMsgAt.Add(2 * time.Second),
						UpdatedAt:      firstMsgAt.Add(2 * time.Second),
					}
					if err := model.Create(txCtx, &m2); err != nil {
						return err
					}

					m3 := models.Message{
						TenantID:       fix.tenantID,
						UUID:           str.UUID7(),
						ConversationID: fix.conversation.ID,
						Direction:      models.MessageDirectionInbound,
						SenderType:     models.MessageSenderTypeContact,
						Body:           "Third inbound message (text only)",
						DeliveryStatus: models.MessageDeliveryStatusSent,
						CreatedAt:      firstMsgAt.Add(3 * time.Second),
						UpdatedAt:      firstMsgAt.Add(3 * time.Second),
					}
					if err := model.Create(txCtx, &m3); err != nil {
						return err
					}
					triggerID = m3.ID
					return nil
				}); err != nil {
					t.Fatalf("setup history_limit=1 burst fixture: %v", err)
				}

				res, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
					TenantID:         fix.tenantID,
					TenantUUID:       fix.tenantUUID,
					ConversationID:   fix.conversation.ID,
					ConversationUUID: fix.conversation.UUID,
					TriggerMessageID: triggerID,
				})
				if err != nil {
					t.Fatalf("EvaluateAIPreTurn: %v", err)
				}
				if res.Decision != tc.wantDecision ||
					res.Outcome != tc.wantOutcome ||
					res.Reason != tc.wantReason ||
					res.ShouldCallLLM ||
					res.ShouldWaitAttachment ||
					res.TokensUsed != 0 ||
					res.RequestSystemNote != tc.wantRequestNote ||
					res.OptionalMessage == nil || *res.OptionalMessage != tc.wantOptionalMsg ||
					res.Snapshot == nil {
					t.Fatalf("unexpected result for %s: %+v", tc.name, res)
				}
				if res.Snapshot.EffectiveHistoryLimit != 1 || len(res.Snapshot.Messages) != 1 || res.Snapshot.Messages[0].ID != triggerID {
					t.Fatalf("expected LLM snapshot history restricted to 1 message (%d), got %+v", triggerID, res.Snapshot.Messages)
				}
				if len(res.Snapshot.CurrentTurnAttachments) != 1 || res.Snapshot.CurrentTurnAttachments[0].ID != attID {
					t.Fatalf("expected CurrentTurnAttachments to include attachment %d from first burst message, got %+v", attID, res.Snapshot.CurrentTurnAttachments)
				}
			})
		}
	})

	t.Run("current-turn attachment query uses (created_at, id) tie-breaking for outbound lower boundary", func(t *testing.T) {
		fix := seedAITurnFixture(t, ctx, "media-tuple-boundary")
		setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, now.Add(12*time.Hour))

		sameTS := now.Add(5 * time.Second)
		var (
			attIncludedID int64
			triggerID     int64
		)
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			if err := model.Update(txCtx, &fix.primaryModel, db.Values{"supports_vision": true}); err != nil {
				return err
			}
			if err := model.Update(txCtx, &fix.defaultProfile, db.Values{
				"history_limit": 1,
				"media_policy":  models.AIProfileMediaPolicyAnalyzeWithAI,
			}); err != nil {
				return err
			}

			// Prior inbound with media at sameTS (before outbound).
			priorInbound := models.Message{
				TenantID:       fix.tenantID,
				UUID:           str.UUID7(),
				ConversationID: fix.conversation.ID,
				Direction:      models.MessageDirectionInbound,
				SenderType:     models.MessageSenderTypeContact,
				Body:           "prior inbound at same timestamp",
				DeliveryStatus: models.MessageDeliveryStatusSent,
				CreatedAt:      sameTS,
				UpdatedAt:      sameTS,
			}
			if err := model.Create(txCtx, &priorInbound); err != nil {
				return err
			}
			if _, err := insertAttachmentForMessage(txCtx, fix.tenantID, fix.conversation.ID, priorInbound.ID, models.AttachmentStatusFailed); err != nil {
				return err
			}

			// Outbound reply at exact sameTS with higher ID becomes exclusive lower boundary.
			outbound := models.Message{
				TenantID:       fix.tenantID,
				UUID:           str.UUID7(),
				ConversationID: fix.conversation.ID,
				Direction:      models.MessageDirectionOutbound,
				SenderType:     models.MessageSenderTypeAgent,
				SenderAgentID:  &fix.defaultAgent.ID,
				Body:           "outbound reply at same timestamp",
				DeliveryStatus: models.MessageDeliveryStatusSent,
				CreatedAt:      sameTS,
				UpdatedAt:      sameTS,
			}
			if err := model.Create(txCtx, &outbound); err != nil {
				return err
			}

			// New inbound burst at sameTS after outbound: first message has ready attachment, second is text trigger.
			in1 := models.Message{
				TenantID:       fix.tenantID,
				UUID:           str.UUID7(),
				ConversationID: fix.conversation.ID,
				Direction:      models.MessageDirectionInbound,
				SenderType:     models.MessageSenderTypeContact,
				Body:           "new turn photo at same timestamp",
				DeliveryStatus: models.MessageDeliveryStatusSent,
				CreatedAt:      sameTS,
				UpdatedAt:      sameTS,
			}
			if err := model.Create(txCtx, &in1); err != nil {
				return err
			}
			var err error
			attIncludedID, err = insertAttachmentForMessage(txCtx, fix.tenantID, fix.conversation.ID, in1.ID, models.AttachmentStatusReady)
			if err != nil {
				return err
			}

			in2 := models.Message{
				TenantID:       fix.tenantID,
				UUID:           str.UUID7(),
				ConversationID: fix.conversation.ID,
				Direction:      models.MessageDirectionInbound,
				SenderType:     models.MessageSenderTypeContact,
				Body:           "follow-up text trigger at same timestamp",
				DeliveryStatus: models.MessageDeliveryStatusSent,
				CreatedAt:      sameTS,
				UpdatedAt:      sameTS,
			}
			if err := model.Create(txCtx, &in2); err != nil {
				return err
			}
			triggerID = in2.ID
			return nil
		}); err != nil {
			t.Fatalf("setup same-timestamp boundary fixture: %v", err)
		}

		res, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: triggerID,
		})
		if err != nil {
			t.Fatalf("EvaluateAIPreTurn: %v", err)
		}
		if res.Decision != services.AIPreTurnDecisionProceed || !res.ShouldCallLLM || res.Snapshot == nil {
			t.Fatalf("expected proceed with only post-outbound attachment, got %+v", res)
		}
		if len(res.Snapshot.Messages) != 1 || res.Snapshot.Messages[0].ID != triggerID {
			t.Fatalf("expected LLM snapshot messages capped at 1 (%d), got %+v", triggerID, res.Snapshot.Messages)
		}
		if len(res.Snapshot.CurrentTurnAttachments) != 1 || res.Snapshot.CurrentTurnAttachments[0].ID != attIncludedID {
			t.Fatalf("expected only attachment %d after outbound boundary, got %+v", attIncludedID, res.Snapshot.CurrentTurnAttachments)
		}
	})
}

func TestEvaluateAIPreTurnSnapshotHistoryLimitCoalesceTimeAndImmutability(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	start := time.Date(2026, 12, 26, 18, 0, 0, 0, time.UTC)
	client.TravelTo(start)

	fix := seedAITurnFixture(t, ctx, "preturn-snapshot")
	setConversationWindow(t, ctx, fix.tenantID, fix.conversation.ID, start.Add(24*time.Hour))

	var lastInboundID int64
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		// Force history_limit = 0 on profile row via SQL to verify default=20 normalization.
		if _, err := db.Exec(txCtx, "UPDATE ai_profiles SET history_limit = 0, guardrails = ? WHERE id = ?",
			db.NewJSON(map[string]any{"max_sentences": 3, "nested": map[string]any{"tone": "concise"}}),
			fix.defaultProfile.ID,
		); err != nil {
			return err
		}

		// Seed 24 additional alternating inbound/outbound messages + 2 internal notes (25 total public messages).
		for i := 1; i <= 24; i++ {
			ts := start.Add(time.Duration(i) * time.Second)
			msg := models.Message{
				TenantID:       fix.tenantID,
				UUID:           str.UUID7(),
				ConversationID: fix.conversation.ID,
				Direction:      models.MessageDirectionInbound,
				SenderType:     models.MessageSenderTypeContact,
				Body:           fmt.Sprintf("msg-%02d", i),
				DeliveryStatus: models.MessageDeliveryStatusSent,
				CreatedAt:      ts,
				UpdatedAt:      ts,
			}
			if i%2 == 0 && i < 24 {
				msg.Direction = models.MessageDirectionOutbound
				msg.SenderType = models.MessageSenderTypeAgent
				msg.SenderAgentID = &fix.defaultAgent.ID
			}
			if err := model.Create(txCtx, &msg); err != nil {
				return err
			}
			if msg.Direction == models.MessageDirectionInbound {
				lastInboundID = msg.ID
			}
		}

		note := models.Message{
			TenantID:       fix.tenantID,
			UUID:           str.UUID7(),
			ConversationID: fix.conversation.ID,
			Direction:      models.MessageDirectionInternalNote,
			SenderType:     models.MessageSenderTypeSystem,
			Body:           "secret internal note",
			DeliveryStatus: models.MessageDeliveryStatusSent,
			CreatedAt:      start.Add(25 * time.Second),
			UpdatedAt:      start.Add(25 * time.Second),
		}
		return model.Create(txCtx, &note)
	}); err != nil {
		t.Fatalf("seed history messages: %v", err)
	}

	evalTime := start.Add(24*time.Second + 1500*time.Millisecond)
	client.TravelTo(evalTime)

	res, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
		TenantID:         fix.tenantID,
		TenantUUID:       fix.tenantUUID,
		ConversationID:   fix.conversation.ID,
		ConversationUUID: fix.conversation.UUID,
		TriggerMessageID: lastInboundID,
		EnqueuedAt:       start.Add(24 * time.Second),
	})
	if err != nil {
		t.Fatalf("EvaluateAIPreTurn: %v", err)
	}
	if db.InTransaction(ctx) {
		t.Fatal("Tx1 must be closed before EvaluateAIPreTurn returns")
	}
	if res.Decision != services.AIPreTurnDecisionProceed || res.Snapshot == nil {
		t.Fatalf("expected proceed with snapshot, got %+v", res)
	}

	snap := res.Snapshot
	if snap.EffectiveHistoryLimit != models.AIProfileDefaultHistoryLimit {
		t.Fatalf("EffectiveHistoryLimit = %d, want default 20", snap.EffectiveHistoryLimit)
	}
	if len(snap.Messages) != 20 {
		t.Fatalf("len(Snapshot.Messages) = %d, want 20", len(snap.Messages))
	}
	if snap.Messages[0].Body != "msg-05" || snap.Messages[19].Body != "msg-24" {
		t.Fatalf("expected chronological messages msg-05..msg-24, got first=%q last=%q", snap.Messages[0].Body, snap.Messages[19].Body)
	}
	if !snap.EvaluatedAt.Equal(evalTime) {
		t.Fatalf("EvaluatedAt = %v, want %v", snap.EvaluatedAt, evalTime)
	}
	if snap.CoalesceWindowMS != 4000 || snap.CoalesceElapsedMS != 1500 || snap.CoalesceRemainingMS != 2500 {
		t.Fatalf("unexpected coalesce metrics: window=%d elapsed=%d remaining=%d", snap.CoalesceWindowMS, snap.CoalesceElapsedMS, snap.CoalesceRemainingMS)
	}

	// Mutating cloned snapshot maps/slices does not affect an independent Clone() or DB state.
	cloned := snap.Clone()
	snap.Guardrails["max_sentences"] = 999
	snap.Guardrails["nested"].(map[string]any)["tone"] = "mutated"
	snap.Messages[0].Body = "tampered"
	if cloned.Guardrails["max_sentences"] != float64(3) && cloned.Guardrails["max_sentences"] != 3 {
		t.Fatalf("cloned snapshot was affected by mutation: %#v", cloned.Guardrails)
	}
	if cloned.Guardrails["nested"].(map[string]any)["tone"] != "concise" {
		t.Fatalf("nested map in cloned snapshot was affected by mutation: %#v", cloned.Guardrails)
	}
	if cloned.Messages[0].Body != "msg-05" {
		t.Fatalf("cloned messages affected by mutation: %q", cloned.Messages[0].Body)
	}

	// Custom history_limit override caps snapshot messages to the overridden limit.
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		return model.Update(txCtx, &fix.defaultConfig, db.Values{
			"overrides": db.NewJSON(map[string]any{"history_limit": 3}),
		})
	}); err != nil {
		t.Fatalf("set history_limit override: %v", err)
	}

	overrideRes, err := services.EvaluateAIPreTurn(ctx, services.AIPreTurnInput{
		TenantID:         fix.tenantID,
		TenantUUID:       fix.tenantUUID,
		ConversationID:   fix.conversation.ID,
		ConversationUUID: fix.conversation.UUID,
		TriggerMessageID: lastInboundID,
	})
	if err != nil {
		t.Fatalf("EvaluateAIPreTurn with history_limit override: %v", err)
	}
	if overrideRes.Snapshot.EffectiveHistoryLimit != 3 || len(overrideRes.Snapshot.Messages) != 3 {
		t.Fatalf("override history_limit = (%d, len=%d), want (3, 3)", overrideRes.Snapshot.EffectiveHistoryLimit, len(overrideRes.Snapshot.Messages))
	}
	if overrideRes.Snapshot.Messages[0].Body != "msg-22" || overrideRes.Snapshot.Messages[2].Body != "msg-24" {
		t.Fatalf("expected msg-22..msg-24, got %+v", overrideRes.Snapshot.Messages)
	}
}

func TestEvaluateAIPreTurnCrossTenantIsolationUnderRLS(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	now := time.Date(2026, 12, 26, 19, 0, 0, 0, time.UTC)
	client.TravelTo(now)

	fixOne := seedAITurnFixture(t, ctx, "preturn-rls-1")
	fixTwo := seedAITurnFixture(t, ctx, "preturn-rls-2")
	setConversationWindow(t, ctx, fixOne.tenantID, fixOne.conversation.ID, now.Add(12*time.Hour))
	setConversationWindow(t, ctx, fixTwo.tenantID, fixTwo.conversation.ID, now.Add(12*time.Hour))

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		for _, stmt := range []string{
			"GRANT USAGE ON SCHEMA public TO krm_app",
			"GRANT SELECT ON conversations, messages, attachments, inboxes, contacts, agents, agent_ai_configs, ai_profiles, ai_models, ai_providers TO krm_app",
			"GRANT SELECT, INSERT ON ai_turn_logs TO krm_app",
			"GRANT USAGE ON SEQUENCE ai_turn_logs_id_seq TO krm_app",
			"SET LOCAL ROLE krm_app",
		} {
			if _, err := db.Exec(txCtx, stmt); err != nil {
				return err
			}
		}

		// Tenant 2 cannot evaluate Tenant 1's conversation/trigger message.
		crossRes, err := services.EvaluateAIPreTurn(txCtx, services.AIPreTurnInput{
			TenantID:         fixTwo.tenantID,
			TenantUUID:       fixTwo.tenantUUID,
			ConversationID:   fixOne.conversation.ID,
			ConversationUUID: fixOne.conversation.UUID,
			TriggerMessageID: fixOne.triggerMessageID,
		})
		if err != nil {
			return fmt.Errorf("cross-tenant EvaluateAIPreTurn error: %w", err)
		}
		if crossRes.Decision != services.AIPreTurnDecisionNoop || crossRes.ShouldCallLLM || crossRes.TurnLog != nil {
			return fmt.Errorf("expected noop on cross-tenant conversation, got %+v", crossRes)
		}

		// Tenant 2 can evaluate its own conversation under krm_app RLS.
		ownRes, err := services.EvaluateAIPreTurn(txCtx, services.AIPreTurnInput{
			TenantID:         fixTwo.tenantID,
			TenantUUID:       fixTwo.tenantUUID,
			ConversationID:   fixTwo.conversation.ID,
			ConversationUUID: fixTwo.conversation.UUID,
			TriggerMessageID: fixTwo.triggerMessageID,
		})
		if err != nil {
			return fmt.Errorf("own-tenant EvaluateAIPreTurn error: %w", err)
		}
		if ownRes.Decision != services.AIPreTurnDecisionProceed || !ownRes.ShouldCallLLM {
			return fmt.Errorf("expected tenant 2 own conversation to proceed, got %+v", ownRes)
		}

		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func setConversationWindow(t *testing.T, ctx context.Context, tenantID, conversationID int64, expiresAt time.Time) {
	t.Helper()

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		_, err := db.Table("conversations").
			WhereEq("tenant_id", tenantID).
			WhereEq("id", conversationID).
			Update(txCtx, db.Values{"messaging_window_expires_at": expiresAt})
		return err
	}); err != nil {
		t.Fatalf("set messaging_window_expires_at: %v", err)
	}
}

func insertAttachmentForMessage(ctx context.Context, tenantID, conversationID, messageID int64, status string) (int64, error) {
	att := models.Attachment{
		TenantID:         tenantID,
		UUID:             str.UUID7(),
		ConversationID:   conversationID,
		MessageID:        messageID,
		StorageDisk:      models.AttachmentStorageDiskLocal,
		StoragePath:      "",
		OriginalFilename: "photo.png",
		MimeType:         "image/png",
		SizeBytes:        1024,
		Status:           status,
	}
	if err := model.Create(ctx, &att); err != nil {
		return 0, err
	}

	return att.ID, nil
}

func countTurnLogsForConversation(t *testing.T, ctx context.Context, tenantID, conversationID int64) int {
	t.Helper()

	var count int
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		var err error
		count, err = model.Query[models.AITurnLog]().
			WhereEq("tenant_id", tenantID).
			WhereEq("conversation_id", conversationID).
			Count(txCtx)
		return err
	}); err != nil {
		t.Fatalf("count ai_turn_logs: %v", err)
	}

	return count
}

func reloadConversation(t *testing.T, ctx context.Context, tenantID, conversationID int64) models.Conversation {
	t.Helper()

	var conv models.Conversation
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		var err error
		conv, err = model.Query[models.Conversation]().
			WhereEq("tenant_id", tenantID).
			WhereEq("id", conversationID).
			First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload conversation: %v", err)
	}

	return conv
}

func assertSkippedPreTurnAtZeroTokens(
	t *testing.T,
	ctx context.Context,
	tenantID int64,
	conversationID int64,
	wantReason string,
	wantCreatedAt time.Time,
	res services.AIPreTurnResult,
) {
	t.Helper()

	if res.Decision != services.AIPreTurnDecisionSkipped ||
		res.Outcome != models.AITurnLogOutcomeSkippedPreturn ||
		res.Reason != wantReason ||
		res.ShouldCallLLM ||
		res.TokensUsed != 0 ||
		res.TurnLog == nil {
		t.Fatalf("unexpected skipped_preturn result (want reason=%q): %+v", wantReason, res)
	}

	var persisted models.AITurnLog
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		var err error
		persisted, err = model.Query[models.AITurnLog]().
			WhereEq("tenant_id", tenantID).
			WhereEq("conversation_id", conversationID).
			WhereEq("id", res.TurnLog.ID).
			First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload skipped_preturn log: %v", err)
	}

	if persisted.Outcome != models.AITurnLogOutcomeSkippedPreturn {
		t.Fatalf("persisted Outcome = %q, want %q", persisted.Outcome, models.AITurnLogOutcomeSkippedPreturn)
	}
	if persisted.TotalTokens == nil || *persisted.TotalTokens != 0 {
		t.Fatalf("persisted TotalTokens = %v, want 0", persisted.TotalTokens)
	}
	if persisted.PrimaryPromptTokens == nil || *persisted.PrimaryPromptTokens != 0 ||
		persisted.PrimaryCompletionTokens == nil || *persisted.PrimaryCompletionTokens != 0 {
		t.Fatalf("persisted primary tokens = (%v, %v), want (0, 0)", persisted.PrimaryPromptTokens, persisted.PrimaryCompletionTokens)
	}
	if persisted.Reason == nil || *persisted.Reason != wantReason {
		t.Fatalf("persisted Reason = %v, want %q", persisted.Reason, wantReason)
	}
	if !persisted.CreatedAt.Equal(wantCreatedAt) {
		t.Fatalf("persisted CreatedAt = %v, want %v", persisted.CreatedAt, wantCreatedAt)
	}
}

func TestAIPreTurnSnapshotLoggingAndFormattingRedactsSecrets(t *testing.T) {
	var (
		_ slog.LogValuer = (*services.AIProviderSnapshot)(nil)
		_ fmt.Formatter  = (*services.AIProviderSnapshot)(nil)
		_ slog.LogValuer = (*services.AIModelSnapshot)(nil)
		_ fmt.Formatter  = (*services.AIModelSnapshot)(nil)
		_ slog.LogValuer = (*services.AIPreTurnSnapshot)(nil)
		_ fmt.Formatter  = (*services.AIPreTurnSnapshot)(nil)
	)

	primaryKey := "enc-primary-provider-secret-key"
	decisionKey := "enc-decision-provider-secret-key"
	jevRules := "secret jev escalation rule"

	primaryProvider := services.AIProviderSnapshot{
		ID:              101,
		UUID:            "019442a0-7f5b-7c10-9a2e-001122334455",
		Name:            "OpenRouter Primary",
		Driver:          models.AIProviderDriverOpenAICompatible,
		BaseURL:         "https://openrouter.ai/api/v1",
		EncryptedAPIKey: &primaryKey,
		ExtraHeaders: map[string]string{
			"Authorization": "Bearer primary-header-secret",
			"X-Custom-Auth": "primary-custom-secret",
		},
	}
	decisionProvider := services.AIProviderSnapshot{
		ID:              202,
		UUID:            "019442a0-7f5b-7c10-9a2e-001122334466",
		Name:            "OpenRouter Decision",
		Driver:          models.AIProviderDriverOpenAICompatible,
		BaseURL:         "https://openrouter.ai/api/v1",
		EncryptedAPIKey: &decisionKey,
		ExtraHeaders: map[string]string{
			"X-Decision-Secret": "decision-header-secret",
		},
	}

	primaryModel := services.AIModelSnapshot{
		ID:             301,
		UUID:           "019442a0-7f5b-7c10-9a2e-001122335501",
		AIProviderID:   primaryProvider.ID,
		Name:           "Claude Sonnet",
		ModelSlug:      "anthropic/claude-sonnet-4",
		SupportsVision: true,
		CreditTier:     models.AIModelCreditTier5x,
		Provider:       primaryProvider,
	}
	decisionModel := services.AIModelSnapshot{
		ID:             302,
		UUID:           "019442a0-7f5b-7c10-9a2e-001122335502",
		AIProviderID:   decisionProvider.ID,
		Name:           "GPT-4o Mini",
		ModelSlug:      "openai/gpt-4o-mini",
		SupportsVision: false,
		CreditTier:     models.AIModelCreditTier1x,
		Provider:       decisionProvider,
	}

	snapshot := services.AIPreTurnSnapshot{
		TenantID:             11,
		TenantUUID:           "tenant-uuid-redaction",
		ConversationID:       22,
		ConversationUUID:     "conv-uuid-redaction",
		InboxID:              33,
		InboxUUID:            "inbox-uuid-redaction",
		InboxChannel:         models.InboxChannelWhatsApp,
		ContactID:            44,
		ContactUUID:          "contact-uuid-redaction",
		ContactName:          "Sensitive Contact Name",
		ConversationStatus:   models.ConversationStatusOpen,
		InteractionType:      models.ConversationInteractionTypeDirectMessage,
		TriggerMessageID:     55,
		TriggerMessageUUID:   "msg-uuid-redaction",
		AgentID:              66,
		AgentUUID:            "agent-uuid-redaction",
		AIProfileID:          77,
		AIProfileUUID:        "profile-uuid-redaction",
		SystemPrompt:         "confidential system prompt",
		JEVEnabled:           true,
		JEVRules:             &jevRules,
		JEVFallbackAction:    models.AIProfileJEVFallbackActionHandoffHuman,
		EffectiveMediaPolicy: models.AIProfileMediaPolicyAnalyzeWithAI,
		PrimaryModel:         primaryModel,
		DecisionModel:        &decisionModel,
		Messages: []services.AISnapshotMessage{
			{
				ID:        88,
				UUID:      "hist-msg-uuid",
				Direction: models.MessageDirectionInbound,
				Body:      "secret customer message body",
			},
		},
	}

	var providerText, providerJSON bytes.Buffer
	slog.New(slog.NewTextHandler(&providerText, nil)).Info("provider", slog.Any("provider", &primaryProvider))
	slog.New(slog.NewJSONHandler(&providerJSON, nil)).Info("provider", slog.Any("provider", &primaryProvider))

	var modelText, modelJSON bytes.Buffer
	slog.New(slog.NewTextHandler(&modelText, nil)).Info("model", slog.Any("model", &primaryModel))
	slog.New(slog.NewJSONHandler(&modelJSON, nil)).Info("model", slog.Any("model", &primaryModel))

	var snapText, snapJSON bytes.Buffer
	slog.New(slog.NewTextHandler(&snapText, nil)).Info("snapshot", slog.Any("snapshot", &snapshot))
	slog.New(slog.NewJSONHandler(&snapJSON, nil)).Info("snapshot", slog.Any("snapshot", &snapshot))

	outputs := map[string]string{
		"provider fmt":       fmt.Sprintf("%v | %+v | %#v", &primaryProvider, &primaryProvider, &primaryProvider),
		"provider slog text": providerText.String(),
		"provider slog json": providerJSON.String(),
		"model fmt":          fmt.Sprintf("%v | %+v | %#v", &primaryModel, &primaryModel, &primaryModel),
		"model slog text":    modelText.String(),
		"model slog json":    modelJSON.String(),
		"snapshot fmt":       fmt.Sprintf("%v | %+v | %#v", &snapshot, &snapshot, &snapshot),
		"snapshot slog text": snapText.String(),
		"snapshot slog json": snapJSON.String(),
	}

	forbidden := []string{
		primaryKey,
		decisionKey,
		"primary-header-secret",
		"primary-custom-secret",
		"decision-header-secret",
		"Authorization",
		"X-Custom-Auth",
		"X-Decision-Secret",
		"EncryptedAPIKey",
		"encrypted_api_key",
		"ExtraHeaders",
		"extra_headers",
		"confidential system prompt",
		jevRules,
		"secret customer message body",
		"Sensitive Contact Name",
	}

	for name, out := range outputs {
		for _, secret := range forbidden {
			if strings.Contains(out, secret) {
				t.Fatalf("%s leaked forbidden value %q: %s", name, secret, out)
			}
		}
		if !strings.Contains(out, "has_api_key") {
			t.Fatalf("%s missing expected has_api_key metadata: %s", name, out)
		}
	}

	blank := "   "
	noKeyProvider := primaryProvider
	noKeyProvider.EncryptedAPIKey = &blank
	if out := fmt.Sprintf("%+v", &noKeyProvider); !strings.Contains(out, "has_api_key:false") {
		t.Fatalf("expected has_api_key:false for blank key, got %s", out)
	}

	var (
		nilProvider *services.AIProviderSnapshot
		nilModel    *services.AIModelSnapshot
		nilSnapshot *services.AIPreTurnSnapshot
	)
	var nilText, nilJSON bytes.Buffer
	slog.New(slog.NewTextHandler(&nilText, nil)).Info("nils",
		slog.Any("provider", nilProvider),
		slog.Any("model", nilModel),
		slog.Any("snapshot", nilSnapshot),
	)
	slog.New(slog.NewJSONHandler(&nilJSON, nil)).Info("nils",
		slog.Any("provider", nilProvider),
		slog.Any("model", nilModel),
		slog.Any("snapshot", nilSnapshot),
	)
	nilFmt := fmt.Sprintf("%v | %+v | %#v", nilProvider, nilModel, nilSnapshot)
	if nilFmt != "<nil> | <nil> | <nil>" {
		t.Fatalf("unexpected nil pointer format output: %q", nilFmt)
	}
	if !strings.Contains(nilJSON.String(), `"provider":null`) ||
		!strings.Contains(nilJSON.String(), `"model":null`) ||
		!strings.Contains(nilJSON.String(), `"snapshot":null`) {
		t.Fatalf("unexpected nil pointer JSON output: %s", nilJSON.String())
	}

	snapWithoutDecision := snapshot
	snapWithoutDecision.DecisionModel = nil
	var noDecisionJSON bytes.Buffer
	slog.New(slog.NewJSONHandler(&noDecisionJSON, nil)).Info("snapshot", slog.Any("snapshot", &snapWithoutDecision))
	noDecisionFmt := fmt.Sprintf("%+v", &snapWithoutDecision)
	if strings.Contains(noDecisionJSON.String(), `"decision_model"`) {
		t.Fatalf("expected decision_model omitted from JSON when nil, got %s", noDecisionJSON.String())
	}
	if !strings.Contains(noDecisionFmt, "decision_model:<nil>") {
		t.Fatalf("expected decision_model:<nil> in formatted output, got %s", noDecisionFmt)
	}
}
