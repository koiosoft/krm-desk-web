package jobs

import (
	"context"
	"errors"

	"go.laravel.com/db"
	"go.laravel.com/queue"

	"app/services"
)

var (
	recoverStuckOutboundForTenant = services.RecoverStuckOutboundMessagesForTenant
	dispatchOutboundMessage       = func(ctx context.Context, job SendOutgoingMessageJob) error {
		_, err := queue.Dispatch(ctx, job)
		return err
	}
)

// RecoverStuckOutboundMessagesJob enumerates active webhook tenants, recovers
// outbound messages stuck in processing beyond OUTBOUND_PROCESSING_TIMEOUT_MINUTES
// inside independent tenant transactions, and dispatches re-sends or publishes
// .message.sent events strictly after COMMIT.
type RecoverStuckOutboundMessagesJob struct{}

func (j RecoverStuckOutboundMessagesJob) Handle(ctx context.Context) error {
	if ctx == nil {
		return errors.New("recover stuck outbound messages: context is required")
	}
	if db.InTransaction(ctx) {
		return errors.New("recover stuck outbound messages: must run outside an active transaction")
	}

	cfg, err := resolveAutomationConfig(ctx)
	if err != nil {
		return err
	}

	tenants, err := services.ListActiveWebhookTenants(ctx)
	if err != nil {
		return err
	}

	processingTimeout := cfg.OutboundProcessingTimeout()
	maxRecoveryAttempts := cfg.OutboundMaxRecoveryAttempts

	var errs []error
	for _, tenant := range tenants {
		res, recoverErr := recoverStuckOutboundForTenant(ctx, services.RecoverOutboundInput{
			TenantID:            tenant.TenantID,
			TenantUUID:          tenant.TenantUUID,
			ProcessingTimeout:   processingTimeout,
			MaxRecoveryAttempts: maxRecoveryAttempts,
		})
		if recoverErr != nil {
			errs = append(errs, recoverErr)
		}

		for _, intent := range res.DispatchIntents {
			if err := dispatchOutboundMessage(ctx, SendOutgoingMessageJob{
				TenantID:   intent.TenantID,
				TenantUUID: intent.TenantUUID,
				MessageID:  intent.MessageID,
			}); err != nil {
				errs = append(errs, err)
			}
		}

		for _, item := range res.Exhausted {
			if err := publishMessageSent(ctx, item.MessageSent); err != nil {
				errs = append(errs, err)
			}
		}
	}

	return errors.Join(errs...)
}
