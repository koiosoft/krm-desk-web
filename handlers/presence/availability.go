package presence

import (
	"context"
	"net/http"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/models"
	"app/services"
	"app/ws"
)

const (
	availabilityAway    = "away"
	availabilityOffline = "offline"
)

// AvailabilityInput carries the explicit availability state submitted to
// POST /presence/availability.
type AvailabilityInput struct {
	Availability string `json:"availability"`
}

// Rules validates that availability is present and one of online, away, or offline.
func (f *AvailabilityInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Availability, rule.Required, rule.In(
			availabilityOnline,
			availabilityAway,
			availabilityOffline,
		)),
	)
}

// Availability handles explicit availability updates by validating the target
// state, updating tenant_users.availability and last_active_at using
// date.Now(ctx), synchronizing services.AgentCache after commit for all three
// explicit states, and publishing availability.updated only when the stored
// availability changed.
func Availability(r *web.Request) *web.Response {
	if r.Method != http.MethodPost {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	var (
		availability string
		lastActiveAt *time.Time
	)

	if resp := withTenantMember(r, func(txCtx context.Context, tenant models.Tenant, member models.TenantUser) error {
		form, err := r.Validate[AvailabilityInput]()
		if err != nil {
			return err
		}

		now := date.Now(txCtx).UTC()
		availabilityChanged := member.Availability != form.Availability

		if updateErr := model.Update(txCtx, &member, db.Values{
			"availability":   form.Availability,
			"last_active_at": &now,
		}); updateErr != nil {
			return updateErr
		}

		availability = member.Availability
		lastActiveAt = member.LastActiveAt

		effectiveLastActive := now
		if member.LastActiveAt != nil {
			effectiveLastActive = member.LastActiveAt.UTC()
		}

		var (
			availabilityEv  ws.AvailabilityUpdated
			shouldBroadcast bool
		)
		if availabilityChanged {
			agentPtr, agentErr := findOptionalAgent(txCtx, tenant.ID, member.UserID)
			if agentErr != nil {
				return agentErr
			}

			updatedAt := member.UpdatedAt
			if updatedAt.IsZero() {
				updatedAt = now
			}
			availabilityEv = ws.NewAvailabilityUpdated(tenant.UUID, member, agentPtr, updatedAt)
			shouldBroadcast = true
		}

		return services.AfterCommit(txCtx, func(afterCtx context.Context) error {
			if cacheErr := (services.AgentCache{}).SetPresence(afterCtx, tenant.ID, member.UserID, services.AgentPresence{
				TenantID:     tenant.ID,
				UserID:       member.UserID,
				Availability: availability,
				LastActiveAt: effectiveLastActive,
			}); cacheErr != nil {
				return cacheErr
			}

			if shouldBroadcast {
				return resolveBroadcaster().PublishAvailabilityUpdated(afterCtx, availabilityEv)
			}

			return nil
		})
	}); resp != nil {
		return resp
	}

	return web.JSON(map[string]any{
		"availability":   availability,
		"last_active_at": lastActiveAt,
	})
}
