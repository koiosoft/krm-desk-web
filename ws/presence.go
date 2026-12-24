package ws

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/redis"
)

const (
	// SocketPresenceTTL is the expiration window for each active socket entry
	// in an agent's Redis presence ZSET.
	SocketPresenceTTL = 90 * time.Second

	socketPresenceKeyTTL = 2 * SocketPresenceTTL
)

// PresenceStore tracks per-socket WebSocket presence in Redis ZSETs scoped by
// tenant and user. When Client or Now are nil, it resolves the default
// application Redis client (redis.From) and clock (date.Now) from ctx.
type PresenceStore struct {
	Client redis.Client
	Now    func(context.Context) time.Time
}

// AgentSocketsKey returns the Redis ZSET key for an agent's active sockets
// within a tenant: tenant:{tenant_id}:agent:{user_id}:sockets.
func AgentSocketsKey(tenantID, userID int64) string {
	return fmt.Sprintf("tenant:%d:agent:%d:sockets", tenantID, userID)
}

// HeartbeatSocket purges expired sockets for the member and refreshes socketID's
// expiration score to now + 90s using the default PresenceStore.
func HeartbeatSocket(ctx context.Context, tenantID, userID int64, socketID string) error {
	return PresenceStore{}.Heartbeat(ctx, tenantID, userID, socketID)
}

// DisconnectSocket removes socketID, purges expired sockets, and returns the
// number of active sockets remaining for the member using the default PresenceStore.
func DisconnectSocket(ctx context.Context, tenantID, userID int64, socketID string) (int64, error) {
	return PresenceStore{}.Disconnect(ctx, tenantID, userID, socketID)
}

// ActiveSocketCount purges expired sockets and returns the number of active
// sockets remaining for the member using the default PresenceStore.
func ActiveSocketCount(ctx context.Context, tenantID, userID int64) (int64, error) {
	return PresenceStore{}.ActiveSocketCount(ctx, tenantID, userID)
}

// HasActiveSockets purges expired sockets and reports whether the member has at
// least one active socket using the default PresenceStore.
func HasActiveSockets(ctx context.Context, tenantID, userID int64) (bool, error) {
	return PresenceStore{}.HasActiveSockets(ctx, tenantID, userID)
}

// Heartbeat purges expired entries in tenant:{tenant_id}:agent:{user_id}:sockets
// and records or refreshes only socketID with score now + 90s (Unix milliseconds).
func (s PresenceStore) Heartbeat(ctx context.Context, tenantID, userID int64, socketID string) error {
	if err := validateSocketContext(ctx, tenantID, userID, socketID); err != nil {
		return err
	}

	now := s.currentTime(ctx)
	key := AgentSocketsKey(tenantID, userID)
	cutoff := strconv.FormatInt(now.UnixMilli(), 10)
	expiresAtScore := float64(now.Add(SocketPresenceTTL).UnixMilli())

	_, err := s.redisClient(ctx).TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.ZRemRangeByScore(ctx, key, "-inf", cutoff)
		pipe.ZAdd(ctx, key, redis.Z{
			Score:  expiresAtScore,
			Member: socketID,
		})
		pipe.Expire(ctx, key, socketPresenceKeyTTL)

		return nil
	})
	if err != nil {
		return fmt.Errorf("ws: heartbeat socket presence: %w", err)
	}

	return nil
}

// Disconnect removes socketID from tenant:{tenant_id}:agent:{user_id}:sockets,
// purges expired entries, and returns the count of remaining active sockets.
func (s PresenceStore) Disconnect(ctx context.Context, tenantID, userID int64, socketID string) (int64, error) {
	if err := validateSocketContext(ctx, tenantID, userID, socketID); err != nil {
		return 0, err
	}

	now := s.currentTime(ctx)
	key := AgentSocketsKey(tenantID, userID)
	cutoff := strconv.FormatInt(now.UnixMilli(), 10)

	var countCmd *redis.IntCmd
	_, err := s.redisClient(ctx).TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.ZRem(ctx, key, socketID)
		pipe.ZRemRangeByScore(ctx, key, "-inf", cutoff)
		countCmd = pipe.ZCard(ctx, key)

		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("ws: disconnect socket presence: %w", err)
	}

	return countCmd.Val(), nil
}

// ActiveSocketCount purges expired socket entries from
// tenant:{tenant_id}:agent:{user_id}:sockets and returns the remaining active count.
func (s PresenceStore) ActiveSocketCount(ctx context.Context, tenantID, userID int64) (int64, error) {
	if err := validatePresenceContext(ctx, tenantID, userID); err != nil {
		return 0, err
	}

	now := s.currentTime(ctx)
	key := AgentSocketsKey(tenantID, userID)
	cutoff := strconv.FormatInt(now.UnixMilli(), 10)

	var countCmd *redis.IntCmd
	_, err := s.redisClient(ctx).TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.ZRemRangeByScore(ctx, key, "-inf", cutoff)
		countCmd = pipe.ZCard(ctx, key)

		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("ws: count active socket presence: %w", err)
	}

	return countCmd.Val(), nil
}

// HasActiveSockets purges expired entries and reports whether at least one
// active socket remains for the tenant member.
func (s PresenceStore) HasActiveSockets(ctx context.Context, tenantID, userID int64) (bool, error) {
	count, err := s.ActiveSocketCount(ctx, tenantID, userID)
	if err != nil {
		return false, err
	}

	return count > 0, nil
}

func (s PresenceStore) redisClient(ctx context.Context) redis.Client {
	if s.Client != nil {
		return s.Client
	}

	return redis.From(ctx)
}

func (s PresenceStore) currentTime(ctx context.Context) time.Time {
	if s.Now != nil {
		return s.Now(ctx).UTC()
	}

	return date.Now(ctx).UTC()
}

func validatePresenceContext(ctx context.Context, tenantID, userID int64) error {
	if ctx == nil {
		return errors.New("ws: context is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if tenantID <= 0 {
		return errors.New("ws: tenant_id must be positive")
	}
	if userID <= 0 {
		return errors.New("ws: user_id must be positive")
	}

	return nil
}

func validateSocketContext(ctx context.Context, tenantID, userID int64, socketID string) error {
	if err := validatePresenceContext(ctx, tenantID, userID); err != nil {
		return err
	}
	if socketID == "" || strings.TrimSpace(socketID) != socketID {
		return errors.New("ws: invalid socket_id")
	}

	return nil
}
