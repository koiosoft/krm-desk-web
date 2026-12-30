package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/models"
)

const (
	// DefaultAITurnReconcileBatchSize bounds the number of candidate inbound
	// messages inspected per tenant transaction.
	DefaultAITurnReconcileBatchSize = 100
)

// ReconcileMissedAITurnsInput configures missed post-COMMIT AI turn
// reconciliation for a single tenant.
type ReconcileMissedAITurnsInput struct {
	TenantID        int64
	TenantUUID      string
	ReconcileWindow time.Duration
	GracePeriod     time.Duration
	BatchSize       int
}

// MissedAITurnDispatchIntent holds the validated dispatch input and resolved
// AI runtime configuration for an orphaned inbound message, returned strictly
// after COMMIT for post-transaction DispatchAITurn execution.
type MissedAITurnDispatchIntent struct {
	Input  AITurnDispatchInput
	Config EligibleAITurnConfig
}

// ReconcileMissedAITurnsResult holds all eligible missed AI turn dispatch
// intents discovered for a tenant.
type ReconcileMissedAITurnsResult struct {
	DispatchIntents []MissedAITurnDispatchIntent
}

type candidateMissedInboundMessage struct {
	MessageID        int64     `db:"message_id"`
	ConversationID   int64     `db:"conversation_id"`
	ConversationUUID string    `db:"conversation_uuid"`
	CreatedAt        time.Time `db:"created_at"`
}

type aiTurnReconcileBatch struct {
	scannedCount  int
	lastMessageID int64
	intents       []MissedAITurnDispatchIntent
}

// ReconcileMissedAITurnsForTenant enumerates orphaned inbound messages for a
// single tenant inside independent WithTenantOnlyTx transactions using
// date.Now(ctx), ReconcileWindow, and GracePeriod.
//
// Only messages with no ai_turn_logs witness for (tenant_id, trigger_message_id),
// no newer inbound/outbound message, an eligible AI turn configuration, and no
// pending attachments governed by media_policy = 'analyze_with_ai' are returned
// for post-COMMIT DispatchAITurn recovery.
func ReconcileMissedAITurnsForTenant(ctx context.Context, input ReconcileMissedAITurnsInput) (ReconcileMissedAITurnsResult, error) {
	if ctx == nil {
		return ReconcileMissedAITurnsResult{}, errors.New("ai turn reconciler: context is required")
	}
	if db.InTransaction(ctx) {
		return ReconcileMissedAITurnsResult{}, errors.New("ai turn reconciler: must run outside an active transaction")
	}
	if input.TenantID <= 0 {
		return ReconcileMissedAITurnsResult{}, errors.New("ai turn reconciler: tenant_id must be positive")
	}
	tenantUUID := strings.TrimSpace(input.TenantUUID)
	if tenantUUID == "" {
		return ReconcileMissedAITurnsResult{}, errors.New("ai turn reconciler: tenant_uuid is required")
	}
	if input.ReconcileWindow <= 0 {
		return ReconcileMissedAITurnsResult{}, errors.New("ai turn reconciler: reconcile_window must be positive")
	}
	if input.GracePeriod <= 0 {
		return ReconcileMissedAITurnsResult{}, errors.New("ai turn reconciler: grace_period must be positive")
	}

	batchSize := input.BatchSize
	if batchSize <= 0 {
		batchSize = DefaultAITurnReconcileBatchSize
	}

	var (
		result         ReconcileMissedAITurnsResult
		afterMessageID int64
	)
	for {
		batch, err := reconcileMissedAITurnBatch(
			ctx,
			input.TenantID,
			tenantUUID,
			input.ReconcileWindow,
			input.GracePeriod,
			afterMessageID,
			batchSize,
		)
		if len(batch.intents) > 0 {
			result.DispatchIntents = append(result.DispatchIntents, batch.intents...)
		}
		if err != nil {
			return result, err
		}
		if batch.scannedCount < batchSize {
			break
		}
		afterMessageID = batch.lastMessageID
	}

	return result, nil
}

func reconcileMissedAITurnBatch(
	ctx context.Context,
	tenantID int64,
	tenantUUID string,
	reconcileWindow time.Duration,
	gracePeriod time.Duration,
	afterMessageID int64,
	batchSize int,
) (aiTurnReconcileBatch, error) {
	var batch aiTurnReconcileBatch

	err := (TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		now := date.Now(txCtx).UTC()
		windowStart := now.Add(-reconcileWindow)
		graceCutoff := now.Add(-gracePeriod)
		if windowStart.After(graceCutoff) {
			return nil
		}

		candidates, err := db.Select[candidateMissedInboundMessage](txCtx, `
			SELECT
				m.id AS message_id,
				m.conversation_id,
				c.uuid::text AS conversation_uuid,
				m.created_at
			FROM messages m
			INNER JOIN conversations c
				ON c.tenant_id = m.tenant_id
			   AND c.id = m.conversation_id
			WHERE m.tenant_id = ?
			  AND m.id > ?
			  AND m.direction = ?
			  AND m.created_at >= ?
			  AND m.created_at <= ?
			  AND c.status = ?
			  AND c.ai_paused = FALSE
			  AND NOT EXISTS (
				SELECT 1
				FROM ai_turn_logs atl
				WHERE atl.tenant_id = m.tenant_id
				  AND atl.trigger_message_id = m.id
			  )
			  AND NOT EXISTS (
				SELECT 1
				FROM messages newer_in
				WHERE newer_in.tenant_id = m.tenant_id
				  AND newer_in.conversation_id = m.conversation_id
				  AND newer_in.direction = ?
				  AND (newer_in.id > m.id OR newer_in.created_at > m.created_at)
			  )
			  AND NOT EXISTS (
				SELECT 1
				FROM messages newer_out
				WHERE newer_out.tenant_id = m.tenant_id
				  AND newer_out.conversation_id = m.conversation_id
				  AND newer_out.direction = ?
				  AND (
					newer_out.created_at > m.created_at
					OR (newer_out.created_at = m.created_at AND newer_out.id > m.id)
				  )
			  )
			ORDER BY m.id ASC
			LIMIT ?
		`,
			tenantID,
			afterMessageID,
			models.MessageDirectionInbound,
			windowStart,
			graceCutoff,
			models.ConversationStatusOpen,
			models.MessageDirectionInbound,
			models.MessageDirectionOutbound,
			batchSize,
		)
		if err != nil {
			return fmt.Errorf("ai turn reconciler: select candidate inbound messages for tenant %d: %w", tenantID, err)
		}

		batch.scannedCount = len(candidates)
		if len(candidates) == 0 {
			return nil
		}
		batch.lastMessageID = candidates[len(candidates)-1].MessageID

		for _, cand := range candidates {
			aiCfg, eligible, cfgErr := ResolveEligibleAITurnConfig(txCtx, tenantID, cand.ConversationID)
			if cfgErr != nil {
				return cfgErr
			}
			if !eligible {
				continue
			}

			if aiCfg.EffectiveMediaPolicy == models.AIProfileMediaPolicyAnalyzeWithAI {
				hasPending, attErr := hasPendingCurrentTurnAttachment(
					txCtx,
					tenantID,
					cand.ConversationID,
					models.Message{ID: cand.MessageID, CreatedAt: cand.CreatedAt},
				)
				if attErr != nil {
					return attErr
				}
				if hasPending {
					continue
				}
			}

			batch.intents = append(batch.intents, MissedAITurnDispatchIntent{
				Input: AITurnDispatchInput{
					TenantID:         tenantID,
					TenantUUID:       tenantUUID,
					ConversationID:   cand.ConversationID,
					ConversationUUID: cand.ConversationUUID,
					TriggerMessageID: cand.MessageID,
				},
				Config: aiCfg,
			})
		}

		return nil
	})
	if err != nil {
		return aiTurnReconcileBatch{}, err
	}

	return batch, nil
}

func hasPendingCurrentTurnAttachment(
	ctx context.Context,
	tenantID int64,
	conversationID int64,
	triggerMsg models.Message,
) (bool, error) {
	atts, err := collectCurrentTurnAttachments(ctx, tenantID, conversationID, triggerMsg)
	if err != nil {
		return false, err
	}

	for _, att := range atts {
		if att.Status == models.AttachmentStatusPending {
			return true, nil
		}
	}

	return false, nil
}
