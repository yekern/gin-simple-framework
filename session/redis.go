package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/yekern/gin-simple-framework/redis"
)

var errRedisClientNil = errors.New("session: redis client is nil")

// RedisStore stores session payloads in a redis.Client. The client is reused
// from redis.Manager and owns its own connection prefix, TTL handling, and
// error logging.
type RedisStore struct {
	client *redis.Client
}

// NewRedisStore wraps client as a session Store. When client is nil every
// method returns an error.
func NewRedisStore(client *redis.Client) *RedisStore {
	return &RedisStore{client: client}
}

var _ Store = (*RedisStore)(nil)

func (s *RedisStore) check() (*redis.Client, error) {
	if s == nil || s.client == nil {
		return nil, errRedisClientNil
	}
	return s.client, nil
}

// redisSessionKey returns the Redis key for id. The session ID is hashed with
// SHA-256 so the stored key never exposes the raw cookie value; the cookie
// itself keeps the original ID.
func redisSessionKey(id string) string {
	sum := sha256.Sum256([]byte(id))
	return "session:" + hex.EncodeToString(sum[:])
}

// Load returns the stored payload for id. A missing or expired key returns
// found=false without an error.
func (s *RedisStore) Load(ctx context.Context, id string) ([]byte, bool, error) {
	client, err := s.check()
	if err != nil {
		return nil, false, err
	}
	value, err := client.Get(ctx, redisSessionKey(id))
	if errors.Is(err, redis.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("session: redis load: %w", err)
	}
	return []byte(value), true, nil
}

// Save stores payload with ttl; Redis expires the key automatically.
func (s *RedisStore) Save(ctx context.Context, id string, payload []byte, ttl time.Duration) error {
	client, err := s.check()
	if err != nil {
		return err
	}
	if err := client.Set(ctx, redisSessionKey(id), payload, ttl); err != nil {
		return fmt.Errorf("session: redis save: %w", err)
	}
	return nil
}

// Delete removes id. Deleting a missing id succeeds.
func (s *RedisStore) Delete(ctx context.Context, id string) error {
	client, err := s.check()
	if err != nil {
		return err
	}
	if _, err := client.Delete(ctx, redisSessionKey(id)); err != nil {
		return fmt.Errorf("session: redis delete: %w", err)
	}
	return nil
}
