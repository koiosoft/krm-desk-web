package jobs

import (
	"context"
	"errors"

	"go.laravel.com/db"
	"go.laravel.com/event"

	appconfig "app/config"
	"app/services"
	"app/ws"
)

var closeAbandonedForTenant = services.CloseAbandonedConversationsForTenant

// CloseAbandonedConversationsJob enumerates active webhook tenants, transitions
// stale open conversations beyond AUTOMATION_ABANDONED_AFTER_HOURS to abandoned
// inside independent tenant transactions, and publishes committed inactivity
// events through ws.Broadcaster.
type CloseAbandonedConversationsJob struct{}

func (j CloseAbandonedConversationsJob) Handle(ctx context.Context) error {
	if ctx == nil {
		return errors.New("close abandoned conversations: context is required")
	}
	if db.InTransaction(ctx) {
		return errors.New("close abandoned conversations: must run outside an active transaction")
	}

	cfg, err := resolveAutomationConfig(ctx)
	if err != nil {
		return err
	}

	tenants, err := services.ListActiveWebhookTenants(ctx)
	if err != nil {
		return err
	}

	abandonedAfter := cfg.AbandonedAfter()
	broadcaster := resolveBroadcaster()

	var firstErr error
	for _, tenant := range tenants {
		res, closeErr := closeAbandonedForTenant(ctx, services.CloseAbandonedInput{
			TenantID:       tenant.TenantID,
			TenantUUID:     tenant.TenantUUID,
			AbandonedAfter: abandonedAfter,
		})
		if closeErr != nil && firstErr == nil {
			firstErr = closeErr
		}

		for _, item := range res.Closed {
			wsNote := ws.NewInternalNote(
				item.TenantUUID,
				item.ConversationUUID,
				item.InboxUUID,
				item.SystemNote,
				nil,
			)
			if err := event.Dispatch(ctx, item.NoteEvent); err != nil {
				if firstErr == nil {
					firstErr = err
				}
			} else if err := broadcaster.PublishInternalNote(ctx, wsNote); err != nil {
				if firstErr == nil {
					firstErr = err
				}
			}

			if err := event.Dispatch(ctx, item.ConversationUpdated); err != nil {
				if firstErr == nil {
					firstErr = err
				}
			} else if err := broadcaster.PublishConversationUpdated(ctx, item.ConversationUpdated); err != nil {
				if firstErr == nil {
					firstErr = err
				}
			}
		}
	}

	return firstErr
}

func resolveAutomationConfig(ctx context.Context) (appconfig.Automation, error) {
	if cfg := lookupAutomationConfig(ctx); cfg != nil {
		return *cfg, nil
	}

	return appconfig.LoadAutomation(nil)
}

func lookupAutomationConfig(ctx context.Context) (cfg *appconfig.Automation) {
	if ctx == nil {
		return nil
	}

	defer func() {
		if recover() != nil {
			cfg = nil
		}
	}()

	return appconfig.AutomationFrom(ctx)
}
