package jobs

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/models"
	"app/services"
	"app/ws"
)

const (
	// AgentOfflineGraceDelay is the grace delay before verifying whether a
	// disconnected agent still has no active sockets and marking them offline.
	AgentOfflineGraceDelay = 30 * time.Second

	agentAvailabilityOffline = "offline"
)

// CheckAgentOfflineJob purges expired socket entries for a tenant member,
// sets tenant_users.availability to offline inside WithTenantTx when no active
// sockets remain, and broadcasts AvailabilityUpdated after COMMIT.
type CheckAgentOfflineJob struct {
	TenantID   int64   `json:"tenant_id"`
	TenantUUID string  `json:"tenant_uuid"`
	UserID     int64   `json:"user_id"`
	AgentUUID  *string `json:"agent_uuid,omitempty"`
}

// DispatchCheckAgentOffline enqueues CheckAgentOfflineJob with the 30s grace delay.
func DispatchCheckAgentOffline(ctx context.Context, job CheckAgentOfflineJob) (queue.JobID, error) {
	return queue.Delay(AgentOfflineGraceDelay).Dispatch(ctx, job)
}

func (j CheckAgentOfflineJob) Handle(ctx context.Context) error {
	tenantUUID := strings.TrimSpace(j.TenantUUID)
	if j.TenantID <= 0 {
		return queue.Fail(errors.New("check agent offline: tenant_id must be positive"))
	}
	if tenantUUID == "" {
		return queue.Fail(errors.New("check agent offline: tenant_uuid is required"))
	}
	if j.UserID <= 0 {
		return queue.Fail(errors.New("check agent offline: user_id must be positive"))
	}

	hasActive, err := ws.HasActiveSockets(ctx, j.TenantID, j.UserID)
	if err != nil {
		return fmt.Errorf("check agent offline: check active sockets: %w", err)
	}
	if hasActive {
		return nil
	}

	callerInTx := db.InTransaction(ctx)
	var (
		availabilityEv  ws.AvailabilityUpdated
		shouldBroadcast bool
	)

	err = (services.TenantContext{}).WithTenantTx(ctx, j.TenantID, j.UserID, func(txCtx context.Context) error {
		member, err := model.Query[models.TenantUser]().
			WhereEq("tenant_id", j.TenantID).
			WhereEq("user_id", j.UserID).
			First(txCtx)
		if err != nil {
			if db.IsNotFound(err) {
				return queue.Fail(fmt.Errorf("check agent offline: tenant user not found for tenant %d user %d", j.TenantID, j.UserID))
			}
			return fmt.Errorf("check agent offline: load tenant user: %w", err)
		}

		now := date.Now(txCtx).UTC()
		if err := model.Update(txCtx, &member, db.Values{
			"availability": agentAvailabilityOffline,
		}); err != nil {
			return fmt.Errorf("check agent offline: update tenant user: %w", err)
		}

		updatedAt := member.UpdatedAt
		if updatedAt.IsZero() {
			updatedAt = now
		}

		var agentPtr *models.Agent
		agent, err := model.Query[models.Agent]().
			WhereEq("tenant_id", j.TenantID).
			WhereEq("user_id", j.UserID).
			First(txCtx)
		if err != nil {
			if !db.IsNotFound(err) {
				return fmt.Errorf("check agent offline: load agent: %w", err)
			}
		} else {
			agentPtr = &agent
		}

		availabilityEv = ws.NewAvailabilityUpdated(tenantUUID, member, agentPtr, updatedAt)
		shouldBroadcast = true

		if callerInTx {
			return services.AfterCommit(txCtx, func(afterCtx context.Context) error {
				return ws.PublishAvailabilityUpdated(afterCtx, availabilityEv)
			})
		}

		return nil
	})
	if err != nil {
		return err
	}
	if !shouldBroadcast || callerInTx {
		return nil
	}

	return ws.PublishAvailabilityUpdated(ctx, availabilityEv)
}
