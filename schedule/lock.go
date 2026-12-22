package schedule

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/yekern/gin-simple-framework/redis"
)

const (
	minuteClaimTTL = 2 * time.Minute

	skipReasonClaimed     = "claimed"
	skipReasonOverlapping = "overlapping"

	logLockExtendFailed    = "schedule task lock extend failed"
	logLockExtendRejected  = "schedule task lock extend rejected"
	logLockReleaseFailed   = "schedule task lock release failed"
	logLockReleaseRejected = "schedule task lock release rejected"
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

// NewRedisLocker returns a Locker backed by redis.Client.Lock. Keys passed by
// the schedule already include LockPrefix and also receive the Redis
// connection's key prefix.
func NewRedisLocker(client *redis.Client) Locker {
	return &redisLocker{client: client}
}

type redisLocker struct {
	client *redis.Client
}

func (l *redisLocker) Acquire(ctx context.Context, key string, ttl time.Duration) (Lock, bool, error) {
	if l == nil || l.client == nil {
		return nil, false, errors.New("schedule: redis locker requires a redis client")
	}
	lock, err := l.client.Lock(key, ttl)
	if err != nil {
		return nil, false, err
	}
	ok, err := lock.Acquire(ctx)
	if err != nil {
		return nil, false, err
	}
	if !ok {
		return nil, false, nil
	}
	return &redisLock{lock: lock}, true, nil
}

type redisLock struct {
	lock *redis.Lock
}

func (l *redisLock) Extend(ctx context.Context) (bool, error) {
	return l.lock.Extend(ctx)
}

func (l *redisLock) Release(ctx context.Context) (bool, error) {
	return l.lock.Release(ctx)
}

func (s *Schedule) minuteClaimKey(taskName string, now time.Time) string {
	return fmt.Sprintf("%s:minute:%s:%s", s.cfg.LockPrefix, taskName, now.UTC().Format("200601021504"))
}

func (s *Schedule) overlapLockKey(taskName string) string {
	return fmt.Sprintf("%s:overlap:%s", s.cfg.LockPrefix, taskName)
}

func startOverlapRenewal(ctx context.Context, lock Lock, ttl time.Duration, logger *slog.Logger) func() {
	interval := ttl / 2
	if interval <= 0 {
		interval = ttl
	}
	extendCtx := context.WithoutCancel(ctx)
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				ok, err := lock.Extend(extendCtx)
				if err != nil {
					logger.Warn(logLockExtendFailed, "lock", "overlap", "err", err)
				} else if !ok {
					logger.Warn(logLockExtendRejected, "lock", "overlap")
				}
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(stop)
			<-done
		})
	}
}

func releaseOverlapLock(ctx context.Context, lock Lock, logger *slog.Logger) {
	ok, err := lock.Release(ctx)
	if err != nil {
		logger.Warn(logLockReleaseFailed, "lock", "overlap", "err", err)
		return
	}
	if !ok {
		logger.Warn(logLockReleaseRejected, "lock", "overlap")
	}
}
