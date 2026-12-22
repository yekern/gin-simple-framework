package redis

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

const defaultLockTTL = 30 * time.Second

const (
	lockExtendScript = `if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("PEXPIRE", KEYS[1], ARGV[2])
end
return 0`

	lockReleaseScript = `if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("DEL", KEYS[1])
end
return 0`
)

// Lock is a distributed lock bound to one prefixed key and a random token.
// Acquire is atomic SET NX PX; Extend and Release only act when the token
// still matches, so a non-holder or expired lock cannot be modified.
type Lock struct {
	client *Client
	key    string
	ttl    time.Duration
	token  string
}

// Lock creates a lock for key with the given ttl. A ttl <= 0 defaults to 30s.
// The key receives this connection's prefix.
func (c *Client) Lock(key string, ttl time.Duration) (*Lock, error) {
	if ttl <= 0 {
		ttl = defaultLockTTL
	}
	token, err := newLockToken()
	if err != nil {
		return nil, err
	}
	return &Lock{
		client: c,
		key:    c.Key(key),
		ttl:    ttl,
		token:  token,
	}, nil
}

func newLockToken() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("redis: generate lock token: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// Acquire tries to take the lock. It returns true only when the lock was free.
func (l *Lock) Acquire(ctx context.Context) (bool, error) {
	ok, err := l.client.raw.SetNX(ctx, l.key, l.token, l.ttl).Result()
	if err != nil {
		return false, err
	}
	return ok, nil
}

// Extend resets the lock's expiry to its original ttl when this instance still
// holds the lock.
func (l *Lock) Extend(ctx context.Context) (bool, error) {
	result, err := l.client.raw.Eval(ctx, lockExtendScript, []string{l.key}, l.token, l.ttlMillis()).Result()
	if err != nil {
		return false, err
	}
	return lockScriptOK(result)
}

// Release deletes the lock when this instance still holds it.
func (l *Lock) Release(ctx context.Context) (bool, error) {
	result, err := l.client.raw.Eval(ctx, lockReleaseScript, []string{l.key}, l.token).Result()
	if err != nil {
		return false, err
	}
	return lockScriptOK(result)
}

func (l *Lock) ttlMillis() int64 {
	return max(l.ttl.Milliseconds(), 1)
}

func lockScriptOK(result any) (bool, error) {
	n, ok := result.(int64)
	if !ok {
		return false, fmt.Errorf("redis: unexpected lock script result type %T", result)
	}
	return n > 0, nil
}

// Eval runs script with keys prefixed by this connection.
func (c *Client) Eval(ctx context.Context, script string, keys []string, args ...any) (any, error) {
	return c.raw.Eval(ctx, script, c.prefixedKeys(keys), args...).Result()
}

// Script is a reusable Lua script whose SHA is cached by Redis.
type Script struct {
	src    string
	script *goredis.Script
}

// NewScript creates a reusable script. RunScript validates that the source is
// non-empty and runs it via EVALSHA with automatic EVAL fallback.
func NewScript(src string) *Script {
	return &Script{src: src, script: goredis.NewScript(src)}
}

// RunScript runs script with keys prefixed by this connection. It uses
// EVALSHA and falls back to EVAL when the server has not cached the script.
func (c *Client) RunScript(ctx context.Context, script *Script, keys []string, args ...any) (any, error) {
	if script == nil {
		return nil, errors.New("redis: script must not be nil")
	}
	if strings.TrimSpace(script.src) == "" {
		return nil, errors.New("redis: script source must not be empty")
	}
	return script.script.Run(ctx, c.raw, c.prefixedKeys(keys), args...).Result()
}
