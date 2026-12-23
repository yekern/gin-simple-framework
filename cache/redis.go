package cache

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yekern/gin-simple-framework/redis"
)

const (
	redisPullScript = `local value = redis.call("GET", KEYS[1])
if not value then
	return nil
end
redis.call("DEL", KEYS[1])
return value`

	redisIncrementScript = `local existed = redis.call("EXISTS", KEYS[1])
local value = redis.call("INCRBY", KEYS[1], ARGV[1])
if existed == 0 and tonumber(ARGV[2]) > 0 then
	redis.call("PEXPIRE", KEYS[1], ARGV[2])
end
return value`
)

var errNilRedisClient = errors.New("cache: redis client is nil")

var redisGlobEscaper = strings.NewReplacer(
	`\`, `\\`,
	`*`, `\*`,
	`?`, `\?`,
	`[`, `\[`,
	`]`, `\]`,
)

func escapeRedisGlob(value string) string {
	return redisGlobEscaper.Replace(value)
}

func init() {
	if err := registerBuiltinDriver("redis", func(dc DriverContext) (Store, error) {
		if dc.Redis == nil {
			return nil, errors.New("cache: redis driver requires a redis manager")
		}
		name := dc.Config.RedisConnection
		client, err := dc.Redis.Client(name)
		if err != nil {
			return nil, fmt.Errorf("cache: redis connection %q: %w", name, err)
		}
		return NewRedis(client), nil
	}); err != nil {
		panic(err)
	}
}

// RedisStore stores cache entries in a redis.Client. The client is reused from
// redis.Manager and owns its own connection prefix and error logging.
type RedisStore struct {
	client *redis.Client
}

// NewRedis wraps a redis client as a Store. When client is nil every method
// returns an error.
func NewRedis(client *redis.Client) *RedisStore {
	return &RedisStore{client: client}
}

func (s *RedisStore) Get(ctx context.Context, key string) ([]byte, bool, error) {
	if s == nil || s.client == nil {
		return nil, false, errNilRedisClient
	}
	value, err := s.client.Get(ctx, key)
	if errors.Is(err, redis.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return []byte(value), true, nil
}

func (s *RedisStore) Put(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if s == nil || s.client == nil {
		return errNilRedisClient
	}
	return s.client.Set(ctx, key, value, ttl)
}

func (s *RedisStore) Delete(ctx context.Context, key string) error {
	if s == nil || s.client == nil {
		return errNilRedisClient
	}
	_, err := s.client.Delete(ctx, key)
	return err
}

func (s *RedisStore) Pull(ctx context.Context, key string) ([]byte, bool, error) {
	if s == nil || s.client == nil {
		return nil, false, errNilRedisClient
	}
	result, err := s.client.Eval(ctx, redisPullScript, []string{key})
	if err != nil {
		if errors.Is(err, redis.ErrNotFound) {
			return nil, false, nil
		}
		return nil, false, err
	}
	switch value := result.(type) {
	case nil:
		return nil, false, nil
	case string:
		return []byte(value), true, nil
	case []byte:
		return append([]byte(nil), value...), true, nil
	default:
		return nil, false, fmt.Errorf("cache: unexpected redis pull result type %T", result)
	}
}

func (s *RedisStore) Increment(ctx context.Context, key string, delta int64, ttl time.Duration) (int64, error) {
	if s == nil || s.client == nil {
		return 0, errNilRedisClient
	}
	var ttlMillis int64
	if ttl > 0 {
		ttlMillis = ttl.Milliseconds()
		if ttlMillis < 1 {
			ttlMillis = 1
		}
	}
	result, err := s.client.Eval(ctx, redisIncrementScript, []string{key}, delta, ttlMillis)
	if err != nil {
		if isRedisCounterError(err) {
			return 0, fmt.Errorf("%w: %v", ErrInvalidCounter, err)
		}
		return 0, err
	}
	switch value := result.(type) {
	case int64:
		return value, nil
	case int:
		return int64(value), nil
	default:
		return 0, fmt.Errorf("cache: unexpected redis increment result type %T", result)
	}
}

func isRedisCounterError(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "not an integer") ||
		strings.Contains(message, "overflow") ||
		strings.Contains(message, "out of range")
}

func (s *RedisStore) ClearPrefix(ctx context.Context, prefix string) error {
	if s == nil || s.client == nil {
		return errNilRedisClient
	}
	for key, err := range s.client.Scan(ctx, escapeRedisGlob(prefix)+"*", 500) {
		if err != nil {
			return err
		}
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		if _, err := s.client.Delete(ctx, key); err != nil {
			return err
		}
	}
	return nil
}
