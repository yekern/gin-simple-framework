package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/yekern/gin-simple-framework/redis"
)

// RefreshRecord is the server-side data stored for one refresh token.
type RefreshRecord struct {
	UserID string `json:"user_id"`
}

// RefreshStore persists refresh-token records keyed by guard and token hash.
type RefreshStore interface {
	Put(ctx context.Context, guard, hash string, record RefreshRecord, ttl time.Duration) error
	Consume(ctx context.Context, guard, hash string) (RefreshRecord, bool, error)
	Delete(ctx context.Context, guard, hash string) error
}

func effectiveRefreshTTL(ttl time.Duration) time.Duration {
	if ttl <= 0 {
		return defaultRefreshTTL
	}
	return ttl
}

// NewMemoryRefreshStore returns an in-process, lazily expiring RefreshStore.
func NewMemoryRefreshStore() RefreshStore {
	return &memoryRefreshStore{entries: make(map[refreshEntryKey]memoryRefreshEntry)}
}

type refreshEntryKey struct {
	guard string
	hash  string
}

type memoryRefreshEntry struct {
	record    RefreshRecord
	expiresAt time.Time
}

type memoryRefreshStore struct {
	mu      sync.Mutex
	entries map[refreshEntryKey]memoryRefreshEntry
}

func (s *memoryRefreshStore) Put(ctx context.Context, guard, hash string, record RefreshRecord, ttl time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries[refreshEntryKey{guard: guard, hash: hash}] = memoryRefreshEntry{
		record:    record,
		expiresAt: time.Now().Add(effectiveRefreshTTL(ttl)),
	}
	return nil
}

func (s *memoryRefreshStore) Consume(ctx context.Context, guard, hash string) (RefreshRecord, bool, error) {
	if err := ctx.Err(); err != nil {
		return RefreshRecord{}, false, err
	}
	key := refreshEntryKey{guard: guard, hash: hash}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.entries[key]
	if !ok {
		return RefreshRecord{}, false, nil
	}
	delete(s.entries, key)
	if !time.Now().Before(entry.expiresAt) {
		return RefreshRecord{}, false, nil
	}
	return entry.record, true, nil
}

func (s *memoryRefreshStore) Delete(ctx context.Context, guard, hash string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.entries, refreshEntryKey{guard: guard, hash: hash})
	return nil
}

// NewRedisRefreshStore returns a RefreshStore backed by Redis. Keys are
// "auth:refresh:<guard>:<hash>" and also receive the client's key prefix.
func NewRedisRefreshStore(client *redis.Client) RefreshStore {
	return &redisRefreshStore{client: client}
}

type redisRefreshStore struct {
	client *redis.Client
}

func (s *redisRefreshStore) check() error {
	if s == nil || s.client == nil {
		return fmt.Errorf("%w: redis refresh store requires a redis client", ErrInvalidConfig)
	}
	return nil
}

func refreshStoreKey(guard, hash string) string {
	return "auth:refresh:" + guard + ":" + hash
}

func (s *redisRefreshStore) Put(ctx context.Context, guard, hash string, record RefreshRecord, ttl time.Duration) error {
	if err := s.check(); err != nil {
		return err
	}
	data, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("auth: encode refresh record: %w", err)
	}
	if err := s.client.Set(ctx, refreshStoreKey(guard, hash), string(data), effectiveRefreshTTL(ttl)); err != nil {
		return fmt.Errorf("auth: store refresh token: %w", err)
	}
	return nil
}

func (s *redisRefreshStore) Consume(ctx context.Context, guard, hash string) (RefreshRecord, bool, error) {
	if err := s.check(); err != nil {
		return RefreshRecord{}, false, err
	}
	raw, err := s.client.GetDel(ctx, refreshStoreKey(guard, hash))
	if err != nil {
		if errors.Is(err, redis.ErrNotFound) {
			return RefreshRecord{}, false, nil
		}
		return RefreshRecord{}, false, fmt.Errorf("auth: consume refresh token: %w", err)
	}
	var record RefreshRecord
	if err := json.Unmarshal([]byte(raw), &record); err != nil {
		return RefreshRecord{}, false, fmt.Errorf("auth: decode refresh record: %w", err)
	}
	return record, true, nil
}

func (s *redisRefreshStore) Delete(ctx context.Context, guard, hash string) error {
	if err := s.check(); err != nil {
		return err
	}
	if _, err := s.client.Delete(ctx, refreshStoreKey(guard, hash)); err != nil {
		return fmt.Errorf("auth: delete refresh token: %w", err)
	}
	return nil
}
