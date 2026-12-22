package schedule

import (
	"context"
	"time"
)

// Locker acquires distributed locks for scheduled task coordination.
type Locker interface {
	// Acquire tries to lock key for ttl. It returns ok=false with a nil error
	// when another holder owns the lock.
	Acquire(ctx context.Context, key string, ttl time.Duration) (lock Lock, ok bool, err error)
}

// Lock is an acquired distributed lock.
type Lock interface {
	// Extend renews the lock for the TTL given to Acquire.
	Extend(ctx context.Context) (bool, error)
	// Release frees the lock if it still belongs to this holder.
	Release(ctx context.Context) (bool, error)
}
