package jobs

import (
	"context"
	"errors"

	"go.laravel.com/db"
	"go.laravel.com/queue"

	"app/services"
)

var (
	reconcileMissedAITurnsForTenant = services.ReconcileMissedAITurnsForTenant
	dispatchMissedAITurn            = func(
		ctx context.Context,
		input services.AITurnDispatchInput,
		cfg services.EligibleAITurnConfig,
		buildJob services.AITurnJobBuilder,
	) (queue.JobID, error) {
		return services.DispatchAITurn(ctx, input, cfg, buildJob)
	}
)

// ReconcileMissedAITurnsJob enumerates active webhook tenants, selects
// eligible orphaned inbound messages within AI_RECONCILE_WINDOW_MINUTES past
// AI_RECONCILE_GRACE_SECONDS inside independent tenant transactions, and
// invokes DispatchAITurn strictly after COMMIT.
type ReconcileMissedAITurnsJob struct{}

func (j ReconcileMissedAITurnsJob) Handle(ctx context.Context) error {
	if ctx == nil {
		return errors.New("reconcile missed ai turns: context is required")
	}
	if db.InTransaction(ctx) {
		return errors.New("reconcile missed ai turns: must run outside an active transaction")
	}

	cfg, err := resolveAutomationConfig(ctx)
	if err != nil {
		return err
	}

	tenants, err := services.ListActiveWebhookTenants(ctx)
	if err != nil {
		return err
	}

	reconcileWindow := cfg.AIReconcileWindow()
	gracePeriod := cfg.AIReconcileGrace()

	var errs []error
	for _, tenant := range tenants {
		res, reconcileErr := reconcileMissedAITurnsForTenant(ctx, services.ReconcileMissedAITurnsInput{
			TenantID:        tenant.TenantID,
			TenantUUID:      tenant.TenantUUID,
			ReconcileWindow: reconcileWindow,
			GracePeriod:     gracePeriod,
		})
		if reconcileErr != nil {
			errs = append(errs, reconcileErr)
		}

		for _, intent := range res.DispatchIntents {
			if _, dispatchErr := dispatchMissedAITurn(ctx, intent.Input, intent.Config, buildProcessAITurnJob); dispatchErr != nil {
				errs = append(errs, dispatchErr)
			}
		}
	}

	return errors.Join(errs...)
}
