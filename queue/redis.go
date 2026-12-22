package queue

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/yekern/gin-simple-framework/redis"
)

var errRedisClientNil = errors.New("queue: redis client is nil")

const (
	redisPushScriptSrc = `
local now = tonumber(ARGV[1])
local id = ARGV[2]
local payload = ARGV[3]
local delay = tonumber(ARGV[4])
if delay > 0 then
	redis.call("ZADD", KEYS[2], tostring(now + delay), id)
else
	redis.call("RPUSH", KEYS[1], id)
end
redis.call("HSET", KEYS[3], id, payload)
return 1`

	redisPushBulkScriptSrc = `
local now = tonumber(ARGV[1])
local count = 0
for i = 2, #ARGV, 3 do
	local id = ARGV[i]
	local payload = ARGV[i + 1]
	local delay = tonumber(ARGV[i + 2])
	if delay > 0 then
		redis.call("ZADD", KEYS[2], tostring(now + delay), id)
	else
		redis.call("RPUSH", KEYS[1], id)
	end
	redis.call("HSET", KEYS[3], id, payload)
	count = count + 1
end
return count`

	redisReserveScriptSrc = `
local now = tonumber(ARGV[1])
local lease = tonumber(ARGV[2])
local due = redis.call("ZRANGEBYSCORE", KEYS[2], "-inf", tostring(now), "LIMIT", "0", "100")
for i = 1, #due do
	local id = due[i]
	redis.call("ZREM", KEYS[2], id)
	redis.call("RPUSH", KEYS[1], id)
end
local expired = redis.call("ZRANGEBYSCORE", KEYS[3], "-inf", tostring(now))
for i = 1, #expired do
	local id = expired[i]
	redis.call("ZREM", KEYS[3], id)
	redis.call("RPUSH", KEYS[1], id)
end
local id = redis.call("LPOP", KEYS[1])
if not id then
	return nil
end
local attempts = redis.call("HINCRBY", KEYS[5], id, 1)
local payload = redis.call("HGET", KEYS[4], id)
if not payload then
	redis.call("HDEL", KEYS[5], id)
	return nil
end
redis.call("ZADD", KEYS[3], tostring(now + lease), id)
return {id, tostring(attempts), payload}`

	redisRenewScriptSrc = `
local now = tonumber(ARGV[1])
local lease = tonumber(ARGV[2])
local id = ARGV[3]
local attempts = ARGV[4]
if redis.call("HGET", KEYS[2], id) ~= attempts then
	return 0
end
local expiry = redis.call("ZSCORE", KEYS[1], id)
if not expiry then
	return 0
end
if tonumber(expiry) <= now then
	return 0
end
redis.call("ZADD", KEYS[1], tostring(now + lease), id)
return 1`

	redisDeleteScriptSrc = `
local now = tonumber(ARGV[1])
local id = ARGV[2]
local attempts = ARGV[3]
if redis.call("HGET", KEYS[3], id) ~= attempts then
	return 0
end
local expiry = redis.call("ZSCORE", KEYS[1], id)
if not expiry or tonumber(expiry) <= now then
	return 0
end
redis.call("ZREM", KEYS[1], id)
redis.call("HDEL", KEYS[2], id)
redis.call("HDEL", KEYS[3], id)
return 1`

	redisReleaseScriptSrc = `
local now = tonumber(ARGV[1])
local id = ARGV[2]
local attempts = ARGV[3]
local delay = tonumber(ARGV[4])
if redis.call("HGET", KEYS[2], id) ~= attempts then
	return 0
end
local expiry = redis.call("ZSCORE", KEYS[1], id)
if not expiry or tonumber(expiry) <= now then
	return 0
end
redis.call("ZREM", KEYS[1], id)
if delay > 0 then
	redis.call("ZADD", KEYS[4], tostring(now + delay), id)
else
	redis.call("RPUSH", KEYS[3], id)
end
return 1`

	redisClearScriptSrc = `
local count = redis.call("LLEN", KEYS[1]) + redis.call("ZCARD", KEYS[2]) + redis.call("ZCARD", KEYS[3])
redis.call("DEL", KEYS[1], KEYS[2], KEYS[3], KEYS[4], KEYS[5])
return count`

	redisSizesScriptSrc = `
local now = tonumber(ARGV[1])
local available = redis.call("LLEN", KEYS[1])
local delayedTotal = redis.call("ZCARD", KEYS[2])
local delayedDue = redis.call("ZCOUNT", KEYS[2], "-inf", tostring(now))
local reservedTotal = redis.call("ZCARD", KEYS[3])
local reservedExpired = redis.call("ZCOUNT", KEYS[3], "-inf", tostring(now))
return {available + delayedDue + reservedExpired, delayedTotal - delayedDue, reservedTotal - reservedExpired}`
)

var (
	redisPushScript     = redis.NewScript(redisPushScriptSrc)
	redisPushBulkScript = redis.NewScript(redisPushBulkScriptSrc)
	redisReserveScript  = redis.NewScript(redisReserveScriptSrc)
	redisRenewScript    = redis.NewScript(redisRenewScriptSrc)
	redisDeleteScript   = redis.NewScript(redisDeleteScriptSrc)
	redisReleaseScript  = redis.NewScript(redisReleaseScriptSrc)
	redisClearScript    = redis.NewScript(redisClearScriptSrc)
	redisSizesScript    = redis.NewScript(redisSizesScriptSrc)
)

var (
	_ BulkPusher = (*RedisDriver)(nil)
	_ Sizer      = (*RedisDriver)(nil)
)

func init() {
	if err := registerBuiltinDriver("redis", func(dc DriverContext) (Driver, error) {
		if dc.Redis == nil {
			return nil, errors.New("queue: redis driver requires a redis manager")
		}
		name := dc.Config.RedisConnection
		if name == "" {
			name = defaultConnection
		}
		client, err := dc.Redis.Client(name)
		if err != nil {
			return nil, fmt.Errorf("queue: redis connection %q: %w", name, err)
		}
		return NewRedisDriver(client), nil
	}); err != nil {
		panic(err)
	}
}

type redisQueueKeySet struct {
	available string
	delayed   string
	reserved  string
	payloads  string
	attempts  string
}

func redisKeys(queue string) redisQueueKeySet {
	prefix := "queues:{" + queue + "}:"
	return redisQueueKeySet{
		available: prefix + "available",
		delayed:   prefix + "delayed",
		reserved:  prefix + "reserved",
		payloads:  prefix + "payloads",
		attempts:  prefix + "attempts",
	}
}

// RedisDriver stores queue state in Redis using atomic Lua scripts.
type RedisDriver struct {
	client *redis.Client
}

// NewRedisDriver wraps a redis.Client. The client owns its connection prefix
// and lifecycle; the driver does not close it.
func NewRedisDriver(client *redis.Client) *RedisDriver {
	return &RedisDriver{client: client}
}

func redisDelayMillis(delay time.Duration) int64 {
	if delay <= 0 {
		return 0
	}
	ms := delay.Milliseconds()
	if ms == 0 {
		return 1
	}
	return ms
}

func (d *RedisDriver) run(ctx context.Context, script *redis.Script, keys []string, args ...any) (any, error) {
	if d == nil || d.client == nil {
		return nil, errRedisClientNil
	}
	return d.client.RunScript(ctx, script, keys, args...)
}

func redisScriptInt(result any) (int64, error) {
	switch value := result.(type) {
	case int64:
		return value, nil
	case string:
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("queue: parse redis int %q: %w", value, err)
		}
		return n, nil
	case []byte:
		n, err := strconv.ParseInt(string(value), 10, 64)
		if err != nil {
			return 0, fmt.Errorf("queue: parse redis int %q: %w", value, err)
		}
		return n, nil
	default:
		return 0, fmt.Errorf("queue: unexpected redis script result type %T", result)
	}
}

func redisResultString(value any) (string, bool) {
	switch v := value.(type) {
	case string:
		return v, true
	case []byte:
		return string(v), true
	case int64:
		return strconv.FormatInt(v, 10), true
	default:
		return "", false
	}
}

// Push stores one job envelope under queue. A positive delay places it in the
// delayed zset; otherwise it is appended to the available list. The ID is
// supplied by Queue and used unchanged.
func (d *RedisDriver) Push(ctx context.Context, queue, id string, payload []byte, delay time.Duration) error {
	keys := redisKeys(queue)
	_, err := d.run(ctx, redisPushScript,
		[]string{keys.available, keys.delayed, keys.payloads},
		time.Now().UnixMilli(), id, payload, redisDelayMillis(delay),
	)
	if err != nil {
		return fmt.Errorf("queue: redis push: %w", err)
	}
	return nil
}

// PushBulk stores items in batches of at most 1000 via one Lua call per batch.
func (d *RedisDriver) PushBulk(ctx context.Context, queue string, items []PushItem) error {
	if len(items) == 0 {
		return nil
	}
	keys := redisKeys(queue)
	now := time.Now().UnixMilli()
	for start := 0; start < len(items); start += bulkBatchSize {
		end := start + bulkBatchSize
		if end > len(items) {
			end = len(items)
		}
		batch := items[start:end]
		args := make([]any, 0, 1+len(batch)*3)
		args = append(args, now)
		for _, item := range batch {
			args = append(args, item.ID, item.Payload, redisDelayMillis(item.Delay))
		}
		if _, err := d.run(ctx, redisPushBulkScript,
			[]string{keys.available, keys.delayed, keys.payloads},
			args...,
		); err != nil {
			return fmt.Errorf("queue: redis push bulk: %w", err)
		}
	}
	return nil
}

// Reserve moves due delayed jobs and expired leases back to available, then
// atomically leases the first available job.
func (d *RedisDriver) Reserve(ctx context.Context, queues []string) (Reserved, error) {
	if d == nil || d.client == nil {
		return nil, errRedisClientNil
	}
	now := time.Now().UnixMilli()
	lease := Lease.Milliseconds()
	for _, queue := range queues {
		keys := redisKeys(queue)
		result, err := d.run(ctx, redisReserveScript,
			[]string{keys.available, keys.delayed, keys.reserved, keys.payloads, keys.attempts},
			now, lease,
		)
		if errors.Is(err, redis.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("queue: redis reserve: %w", err)
		}
		values, ok := result.([]any)
		if !ok || len(values) != 3 {
			return nil, fmt.Errorf("queue: unexpected redis reserve result %T", result)
		}
		id, ok := redisResultString(values[0])
		if !ok {
			return nil, fmt.Errorf("queue: unexpected redis reserve id type %T", values[0])
		}
		attempts, err := redisScriptInt(values[1])
		if err != nil {
			return nil, err
		}
		payload, ok := redisResultString(values[2])
		if !ok {
			return nil, fmt.Errorf("queue: unexpected redis reserve payload type %T", values[2])
		}
		return &redisReserved{
			driver:   d,
			queue:    queue,
			id:       id,
			payload:  []byte(payload),
			attempts: int(attempts),
		}, nil
	}
	return nil, nil
}

// Clear deletes every key in the queue and returns the number of jobs removed.
func (d *RedisDriver) Clear(ctx context.Context, queue string) (int64, error) {
	keys := redisKeys(queue)
	result, err := d.run(ctx, redisClearScript, []string{
		keys.available, keys.delayed, keys.reserved, keys.payloads, keys.attempts,
	})
	if err != nil {
		return 0, fmt.Errorf("queue: redis clear: %w", err)
	}
	n, err := redisScriptInt(result)
	if err != nil {
		return 0, err
	}
	return n, nil
}

// Sizes reports pending, delayed, and reserved job counts.
func (d *RedisDriver) Sizes(ctx context.Context, queue string) (Sizes, error) {
	keys := redisKeys(queue)
	result, err := d.run(ctx, redisSizesScript,
		[]string{keys.available, keys.delayed, keys.reserved},
		time.Now().UnixMilli(),
	)
	if err != nil {
		return Sizes{}, fmt.Errorf("queue: redis sizes: %w", err)
	}
	values, ok := result.([]any)
	if !ok || len(values) != 3 {
		return Sizes{}, fmt.Errorf("queue: unexpected redis sizes result %T", result)
	}
	pending, err := redisScriptInt(values[0])
	if err != nil {
		return Sizes{}, err
	}
	delayed, err := redisScriptInt(values[1])
	if err != nil {
		return Sizes{}, err
	}
	reserved, err := redisScriptInt(values[2])
	if err != nil {
		return Sizes{}, err
	}
	return Sizes{Pending: pending, Delayed: delayed, Reserved: reserved}, nil
}

type redisReserved struct {
	driver   *RedisDriver
	queue    string
	id       string
	payload  []byte
	attempts int
}

func (r *redisReserved) Queue() string   { return r.queue }
func (r *redisReserved) Payload() []byte { return r.payload }
func (r *redisReserved) Attempts() int   { return r.attempts }

func (r *redisReserved) Renew(ctx context.Context) (bool, error) {
	keys := redisKeys(r.queue)
	result, err := r.driver.run(ctx, redisRenewScript,
		[]string{keys.reserved, keys.attempts},
		time.Now().UnixMilli(), Lease.Milliseconds(), r.id, strconv.Itoa(r.attempts),
	)
	if err != nil {
		return false, fmt.Errorf("queue: redis renew: %w", err)
	}
	n, err := redisScriptInt(result)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (r *redisReserved) Delete(ctx context.Context) (bool, error) {
	keys := redisKeys(r.queue)
	result, err := r.driver.run(ctx, redisDeleteScript,
		[]string{keys.reserved, keys.payloads, keys.attempts},
		time.Now().UnixMilli(), r.id, strconv.Itoa(r.attempts),
	)
	if err != nil {
		return false, fmt.Errorf("queue: redis delete: %w", err)
	}
	n, err := redisScriptInt(result)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (r *redisReserved) Release(ctx context.Context, delay time.Duration) (bool, error) {
	keys := redisKeys(r.queue)
	result, err := r.driver.run(ctx, redisReleaseScript,
		[]string{keys.reserved, keys.attempts, keys.available, keys.delayed},
		time.Now().UnixMilli(), r.id, strconv.Itoa(r.attempts), redisDelayMillis(delay),
	)
	if err != nil {
		return false, fmt.Errorf("queue: redis release: %w", err)
	}
	n, err := redisScriptInt(result)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}
