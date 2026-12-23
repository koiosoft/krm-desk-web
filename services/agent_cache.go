package services

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/date"
)

const (
	// AgentPresenceTTL is the lifetime of an agent's cached presence payload.
	AgentPresenceTTL = 10 * time.Minute
	// LastActiveDebounceTTL throttles database last_active_at updates per tenant and user.
	LastActiveDebounceTTL = 30 * time.Second
)

// AgentPresence holds an agent's cached availability and activity state within a tenant.
type AgentPresence struct {
	TenantID     int64     `json:"tenant_id"`
	UserID       int64     `json:"user_id"`
	Availability string    `json:"availability"`
	LastActiveAt time.Time `json:"last_active_at"`
}

// AgentCache manages tenant-scoped agent presence entries and last_active_at
// debounce keys in the application cache.
type AgentCache struct{}

// PresenceKey returns the tenant-scoped cache key for an agent's presence payload.
func (AgentCache) PresenceKey(tenantID, userID int64) string {
	return fmt.Sprintf("tenant:%d:agent:%d", tenantID, userID)
}

// LastActiveDebounceKey returns the tenant-scoped cache key used to throttle
// last_active_at database writes for a user within a tenant.
func (AgentCache) LastActiveDebounceKey(tenantID, userID int64) string {
	return fmt.Sprintf("tenant:%d:agent:%d:last_active_debounce", tenantID, userID)
}

// SetPresence stores the agent presence payload under tenant:{id}:agent:{user_id}
// with AgentPresenceTTL.
func (c AgentCache) SetPresence(ctx context.Context, tenantID, userID int64, presence AgentPresence) error {
	if err := validateTenantUserIDs(tenantID, userID); err != nil {
		return err
	}
	if !isValidAvailability(presence.Availability) {
		return fmt.Errorf("agent cache: invalid availability %q", presence.Availability)
	}

	presence.TenantID = tenantID
	presence.UserID = userID
	if presence.LastActiveAt.IsZero() {
		presence.LastActiveAt = date.Now(ctx).UTC()
	} else {
		presence.LastActiveAt = presence.LastActiveAt.UTC()
	}

	if err := cache.Put(ctx, c.PresenceKey(tenantID, userID), presence, AgentPresenceTTL); err != nil {
		return fmt.Errorf("agent cache: set presence: %w", err)
	}

	return nil
}

// GetPresence reads the cached presence payload for a tenant-scoped agent.
func (c AgentCache) GetPresence(ctx context.Context, tenantID, userID int64) (AgentPresence, bool, error) {
	if err := validateTenantUserIDs(tenantID, userID); err != nil {
		return AgentPresence{}, false, err
	}

	presence, ok, err := cache.Get[AgentPresence](ctx, c.PresenceKey(tenantID, userID))
	if err != nil {
		return AgentPresence{}, false, fmt.Errorf("agent cache: get presence: %w", err)
	}
	if !ok || presence.TenantID != tenantID || presence.UserID != userID {
		return AgentPresence{}, false, nil
	}

	return presence, true, nil
}

// GetManyPresence reads cached presence payloads for multiple userIDs within tenantID.
func (c AgentCache) GetManyPresence(ctx context.Context, tenantID int64, userIDs []int64) (map[int64]AgentPresence, error) {
	if tenantID <= 0 {
		return nil, errors.New("agent cache: tenantID must be positive")
	}
	if len(userIDs) == 0 {
		return map[int64]AgentPresence{}, nil
	}

	keys := make([]string, 0, len(userIDs))
	keyToUser := make(map[string]int64, len(userIDs))
	for _, userID := range userIDs {
		if userID <= 0 {
			return nil, errors.New("agent cache: userID must be positive")
		}
		key := c.PresenceKey(tenantID, userID)
		if _, seen := keyToUser[key]; seen {
			continue
		}
		keyToUser[key] = userID
		keys = append(keys, key)
	}

	cached, err := cache.Many[AgentPresence](ctx, keys...)
	if err != nil {
		return nil, fmt.Errorf("agent cache: get many presence: %w", err)
	}

	presences := make(map[int64]AgentPresence, len(cached))
	for key, presence := range cached {
		userID := keyToUser[key]
		if presence.TenantID != tenantID || presence.UserID != userID {
			continue
		}
		presences[userID] = presence
	}

	return presences, nil
}

// TouchPresence refreshes the TTL of an existing agent presence cache entry.
func (c AgentCache) TouchPresence(ctx context.Context, tenantID, userID int64) (bool, error) {
	if err := validateTenantUserIDs(tenantID, userID); err != nil {
		return false, err
	}

	touched, err := cache.Touch(ctx, c.PresenceKey(tenantID, userID), AgentPresenceTTL)
	if err != nil {
		return false, fmt.Errorf("agent cache: touch presence: %w", err)
	}

	return touched, nil
}

// ForgetPresence removes an agent's cached presence entry for tenantID.
func (c AgentCache) ForgetPresence(ctx context.Context, tenantID, userID int64) error {
	if err := validateTenantUserIDs(tenantID, userID); err != nil {
		return err
	}

	if err := cache.Forget(ctx, c.PresenceKey(tenantID, userID)); err != nil {
		return fmt.Errorf("agent cache: forget presence: %w", err)
	}

	return nil
}

// AcquireLastActiveDebounce atomically sets the tenant-scoped debounce key for
// LastActiveDebounceTTL if absent, returning true when a last_active_at write
// should proceed and false while still debounced.
func (c AgentCache) AcquireLastActiveDebounce(ctx context.Context, tenantID, userID int64) (bool, error) {
	if err := validateTenantUserIDs(tenantID, userID); err != nil {
		return false, err
	}

	acquired, err := cache.Add(ctx, c.LastActiveDebounceKey(tenantID, userID), true, LastActiveDebounceTTL)
	if err != nil {
		return false, fmt.Errorf("agent cache: acquire last active debounce: %w", err)
	}

	return acquired, nil
}

// IsLastActiveDebounced reports whether last_active_at updates are currently
// debounced for the given tenant and user.
func (c AgentCache) IsLastActiveDebounced(ctx context.Context, tenantID, userID int64) (bool, error) {
	if err := validateTenantUserIDs(tenantID, userID); err != nil {
		return false, err
	}

	debounced, err := cache.Has(ctx, c.LastActiveDebounceKey(tenantID, userID))
	if err != nil {
		return false, fmt.Errorf("agent cache: check last active debounce: %w", err)
	}

	return debounced, nil
}

// ForgetLastActiveDebounce deletes the tenant-scoped debounce key.
func (c AgentCache) ForgetLastActiveDebounce(ctx context.Context, tenantID, userID int64) error {
	if err := validateTenantUserIDs(tenantID, userID); err != nil {
		return err
	}

	if err := cache.Forget(ctx, c.LastActiveDebounceKey(tenantID, userID)); err != nil {
		return fmt.Errorf("agent cache: forget last active debounce: %w", err)
	}

	return nil
}

func validateTenantUserIDs(tenantID, userID int64) error {
	if tenantID <= 0 {
		return errors.New("agent cache: tenantID must be positive")
	}
	if userID <= 0 {
		return errors.New("agent cache: userID must be positive")
	}

	return nil
}

func isValidAvailability(availability string) bool {
	switch availability {
	case "online", "away", "offline":
		return true
	default:
		return false
	}
}
