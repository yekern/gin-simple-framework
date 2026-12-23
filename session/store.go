package session

import (
	"context"
	"sync"
	"time"
)

// Store is the session persistence contract. Load returns found=false when the
// id is absent or expired.
type Store interface {
	Load(ctx context.Context, id string) (payload []byte, found bool, err error)
	Save(ctx context.Context, id string, payload []byte, ttl time.Duration) error
	Delete(ctx context.Context, id string) error
}

// now is replaceable inside the package so tests can control time.
var now = time.Now

type memoryEntry struct {
	payload   []byte
	expiresAt time.Time
}

// MemoryStore keeps session payloads in a process-local map with lazy TTL
// expiration and no background goroutine. It is safe for concurrent use.
type MemoryStore struct {
	mu      sync.Mutex
	entries map[string]memoryEntry
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{entries: make(map[string]memoryEntry)}
}

// Load returns a copy of the stored payload unless the id is missing or
// expired. Expired entries are removed lazily.
func (s *MemoryStore) Load(_ context.Context, id string) ([]byte, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.entries[id]
	if !ok {
		return nil, false, nil
	}
	if memoryExpired(entry, now()) {
		delete(s.entries, id)
		return nil, false, nil
	}
	return append([]byte(nil), entry.payload...), true, nil
}

// Save stores a copy of payload under id. A positive ttl sets an expiry from
// the current time; ttl <= 0 stores the entry without expiry.
func (s *MemoryStore) Save(_ context.Context, id string, payload []byte, ttl time.Duration) error {
	entry := memoryEntry{payload: append([]byte(nil), payload...)}
	if ttl > 0 {
		entry.expiresAt = now().Add(ttl)
	}
	s.mu.Lock()
	s.entries[id] = entry
	s.mu.Unlock()
	return nil
}

// Delete removes id. Deleting a missing id succeeds.
func (s *MemoryStore) Delete(_ context.Context, id string) error {
	s.mu.Lock()
	delete(s.entries, id)
	s.mu.Unlock()
	return nil
}

func memoryExpired(entry memoryEntry, at time.Time) bool {
	return !entry.expiresAt.IsZero() && !at.Before(entry.expiresAt)
}
