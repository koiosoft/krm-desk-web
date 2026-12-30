package presence

import (
	"context"
	"net/http"
	"strings"
	"time"

	laravelauth "go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/jobs"
	"app/middleware"
	"app/models"
	"app/services"
	"app/ws"
)

const availabilityOnline = "online"

// SocketInput carries the WebSocket socket identifier submitted to
// POST /presence/heartbeat and POST /presence/disconnect.
type SocketInput struct {
	SocketID string `json:"socket_id"`
}

// Rules validates that socket_id is present, bounded, and free of surrounding whitespace.
func (f *SocketInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.SocketID, rule.Required, rule.Max(255), rule.Func(func(_ context.Context, field validation.Field) error {
			val := field.String()
			if strings.TrimSpace(val) != val {
				return field.Fail("The :attribute field must not have leading or trailing whitespace.")
			}

			return nil
		})),
	)
}

// Heartbeat handles POST /presence/heartbeat by refreshing socket_id in the
// tenant-scoped Redis ZSET with score now + 90s, promoting offline
// tenant_users.availability to online while preserving away, debouncing
// last_active_at updates, and returning a 200 JSON payload.
func Heartbeat(r *web.Request) *web.Response {
	if r.Method != http.MethodPost {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	var (
		availability string
		lastActiveAt *time.Time
	)

	if resp := withTenantMember(r, func(txCtx context.Context, tenant models.Tenant, member models.TenantUser) error {
		form, err := r.Validate[SocketInput]()
		if err != nil {
			return err
		}

		now := date.Now(txCtx).UTC()
		shouldUpdateLastActive, err := (services.AgentCache{}).AcquireLastActiveDebounce(txCtx, tenant.ID, member.UserID)
		if err != nil {
			return err
		}

		effectiveAvailability := availabilityOnline
		if member.Availability == availabilityAway {
			effectiveAvailability = availabilityAway
		}

		availabilityChanged := member.Availability != effectiveAvailability
		updates := db.Values{}
		if availabilityChanged {
			updates["availability"] = effectiveAvailability
		}
		if shouldUpdateLastActive {
			updates["last_active_at"] = &now
		}

		if len(updates) > 0 {
			if updateErr := model.Update(txCtx, &member, updates); updateErr != nil {
				if shouldUpdateLastActive {
					_ = (services.AgentCache{}).ForgetLastActiveDebounce(txCtx, tenant.ID, member.UserID)
				}
				return updateErr
			}
		}

		if hbErr := ws.HeartbeatSocket(txCtx, tenant.ID, member.UserID, form.SocketID); hbErr != nil {
			if shouldUpdateLastActive {
				_ = (services.AgentCache{}).ForgetLastActiveDebounce(txCtx, tenant.ID, member.UserID)
			}
			return hbErr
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
			var cacheErr error
			if availabilityChanged || shouldUpdateLastActive {
				cacheErr = (services.AgentCache{}).SetPresence(afterCtx, tenant.ID, member.UserID, services.AgentPresence{
					TenantID:     tenant.ID,
					UserID:       member.UserID,
					Availability: effectiveAvailability,
					LastActiveAt: effectiveLastActive,
				})
			} else {
				touched, touchErr := (services.AgentCache{}).TouchPresence(afterCtx, tenant.ID, member.UserID)
				if touchErr != nil {
					cacheErr = touchErr
				} else if !touched {
					cacheErr = (services.AgentCache{}).SetPresence(afterCtx, tenant.ID, member.UserID, services.AgentPresence{
						TenantID:     tenant.ID,
						UserID:       member.UserID,
						Availability: effectiveAvailability,
						LastActiveAt: effectiveLastActive,
					})
				}
			}
			if cacheErr != nil {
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

// Disconnect handles POST /presence/disconnect by removing socket_id, purging
// expired sockets, and dispatching CheckAgentOfflineJob delayed by 30s after
// commit only when no active sockets remain.
func Disconnect(r *web.Request) *web.Response {
	if r.Method != http.MethodPost {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	var remaining int64

	if resp := withTenantMember(r, func(txCtx context.Context, tenant models.Tenant, member models.TenantUser) error {
		form, err := r.Validate[SocketInput]()
		if err != nil {
			return err
		}

		agentPtr, agentErr := findOptionalAgent(txCtx, tenant.ID, member.UserID)
		if agentErr != nil {
			return agentErr
		}

		var agentUUID *string
		if agentPtr != nil && agentPtr.UUID != "" {
			uuid := agentPtr.UUID
			agentUUID = &uuid
		}

		remaining, err = ws.DisconnectSocket(txCtx, tenant.ID, member.UserID, form.SocketID)
		if err != nil {
			return err
		}

		if remaining == 0 {
			job := jobs.CheckAgentOfflineJob{
				TenantID:   tenant.ID,
				TenantUUID: tenant.UUID,
				UserID:     member.UserID,
				AgentUUID:  agentUUID,
			}

			return services.AfterCommit(txCtx, func(afterCtx context.Context) error {
				_, dispatchErr := jobs.DispatchCheckAgentOffline(afterCtx, job)
				return dispatchErr
			})
		}

		return nil
	}); resp != nil {
		return resp
	}

	return web.JSON(map[string]any{
		"remaining_sockets":        remaining,
		"offline_check_dispatched": remaining == 0,
	})
}

func withTenantMember(
	r *web.Request,
	fn func(txCtx context.Context, tenant models.Tenant, member models.TenantUser) error,
) *web.Response {
	user := models.CurrentUser(r)
	if user == nil || user.ID <= 0 || !r.HasSession() {
		return web.Redirect("/login")
	}

	activeTenantID, ok := r.Session().Value[int64](middleware.ActiveTenantSessionKey)
	if !ok || activeTenantID <= 0 {
		return web.Redirect("/login")
	}

	var unauthorized bool

	err := (services.TenantContext{}).WithTenantTx(r, activeTenantID, user.ID, func(txCtx context.Context) error {
		tenant, tenantErr := model.Query[models.Tenant]().
			WhereEq("id", activeTenantID).
			WhereEq("is_active", true).
			First(txCtx)
		if tenantErr != nil {
			if db.IsNotFound(tenantErr) {
				unauthorized = true
				return nil
			}
			return tenantErr
		}

		member, memberErr := model.Query[models.TenantUser]().
			WhereEq("tenant_id", activeTenantID).
			WhereEq("user_id", user.ID).
			First(txCtx)
		if memberErr != nil {
			if db.IsNotFound(memberErr) {
				unauthorized = true
				return nil
			}
			return memberErr
		}

		return fn(txCtx, tenant, member)
	})
	if err != nil {
		return web.Fail(err)
	}
	if unauthorized {
		return invalidateAndRedirect(r, user.ID)
	}

	return nil
}

func findOptionalAgent(ctx context.Context, tenantID, userID int64) (*models.Agent, error) {
	agent, err := model.Query[models.Agent]().
		WhereEq("tenant_id", tenantID).
		WhereEq("user_id", userID).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}

	return &agent, nil
}

func invalidateAndRedirect(r *web.Request, userID int64) *web.Response {
	if config.From(r).Session.Driver == "redis" && r.HasSession() {
		if sessionID := r.Session().ID(); sessionID != "" {
			if err := (services.SessionIndex{}).RevokeOne(r, userID, sessionID); err != nil {
				return web.Fail(err)
			}
		}
	}

	if err := laravelauth.Logout(r); err != nil {
		return web.Fail(err)
	}

	inertia.ClearHistory(r)

	return web.Redirect("/login")
}
