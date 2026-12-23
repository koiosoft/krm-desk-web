package services

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strconv"

	"go.laravel.com/config"
	"go.laravel.com/redis"
)

const userSessionsKeyPrefix = "user_sessions:"

// SessionIndex tracks active Redis session IDs per user and revokes
// individual or all sessions on demand.
type SessionIndex struct{}

// Track records sessionID in the user's Redis session index set.
func (SessionIndex) Track(ctx context.Context, userID int64, sessionID string) error {
	if userID <= 0 {
		return errors.New("session index: userID must be positive")
	}
	if sessionID == "" {
		return errors.New("session index: sessionID is required")
	}

	client, _ := sessionIndexClient(ctx)
	if err := client.SAdd(ctx, userSessionsKey(userID), sessionID).Err(); err != nil {
		return fmt.Errorf("session index: track session: %w", err)
	}

	return nil
}

// RevokeOne removes sessionID from the user's index set and deletes the
// underlying Laravel Redis session key.
func (SessionIndex) RevokeOne(ctx context.Context, userID int64, sessionID string) error {
	if userID <= 0 {
		return errors.New("session index: userID must be positive")
	}
	if sessionID == "" {
		return errors.New("session index: sessionID is required")
	}

	client, prefix := sessionIndexClient(ctx)
	if err := client.Del(ctx, prefix+sessionID).Err(); err != nil {
		return fmt.Errorf("session index: delete session: %w", err)
	}
	if err := client.SRem(ctx, userSessionsKey(userID), sessionID).Err(); err != nil {
		return fmt.Errorf("session index: remove tracked session: %w", err)
	}

	return nil
}

// RevokeAll deletes every underlying Redis session key tracked for userID
// and removes the user's session index set.
func (SessionIndex) RevokeAll(ctx context.Context, userID int64) error {
	if userID <= 0 {
		return errors.New("session index: userID must be positive")
	}

	client, prefix := sessionIndexClient(ctx)
	indexKey := userSessionsKey(userID)

	sessionIDs, err := client.SMembers(ctx, indexKey).Result()
	if err != nil {
		return fmt.Errorf("session index: list tracked sessions: %w", err)
	}

	if len(sessionIDs) > 0 {
		if _, err := client.Pipelined(ctx, func(pipe redis.Pipeliner) error {
			for _, id := range sessionIDs {
				if id == "" {
					continue
				}
				pipe.Del(ctx, prefix+id)
				pipe.SRem(ctx, indexKey, id)
			}

			return nil
		}); err != nil {
			return fmt.Errorf("session index: delete tracked sessions: %w", err)
		}
	}

	if err := client.Del(ctx, indexKey).Err(); err != nil {
		return fmt.Errorf("session index: delete index: %w", err)
	}

	return nil
}

func sessionIndexClient(ctx context.Context) (redis.Client, string) {
	cfg := config.From(ctx)
	connName := cmp.Or(cfg.Session.Connection, "default")

	return redis.Connection(ctx, connName), cfg.Cache.Prefix
}

func userSessionsKey(userID int64) string {
	return userSessionsKeyPrefix + strconv.FormatInt(userID, 10)
}
