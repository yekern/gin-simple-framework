package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"strings"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

// ErrNotFound is returned when a requested key or hash field does not exist.
// TTL is the documented exception: a missing key returns (-2, nil), an existing
// key without expiry returns (-1, nil).
var ErrNotFound = goredis.Nil

func normalizePrefix(prefix string) string {
	p := strings.TrimSpace(prefix)
	for strings.HasSuffix(p, ":") {
		p = strings.TrimSpace(strings.TrimSuffix(p, ":"))
	}
	return p
}

// Key returns the full key including this connection's prefix. An empty
// prefix returns name unchanged; an already prefixed key is not prefixed twice.
func (c *Client) Key(name string) string {
	if c.prefix == "" {
		return name
	}
	if strings.HasPrefix(name, c.prefix+":") {
		return name
	}
	return c.prefix + ":" + name
}

func (c *Client) prefixedKeys(keys []string) []string {
	out := make([]string, len(keys))
	for i, key := range keys {
		out[i] = c.Key(key)
	}
	return out
}

func expiration(ttl time.Duration) time.Duration {
	if ttl <= 0 {
		return 0
	}
	return ttl
}

// String commands.

func (c *Client) Get(ctx context.Context, key string) (string, error) {
	return c.raw.Get(ctx, c.Key(key)).Result()
}

func (c *Client) Set(ctx context.Context, key string, value any, ttl time.Duration) error {
	return c.raw.Set(ctx, c.Key(key), value, expiration(ttl)).Err()
}

func (c *Client) SetNX(ctx context.Context, key string, value any, ttl time.Duration) (bool, error) {
	return c.raw.SetNX(ctx, c.Key(key), value, expiration(ttl)).Result()
}

func (c *Client) GetDel(ctx context.Context, key string) (string, error) {
	return c.raw.GetDel(ctx, c.Key(key)).Result()
}

func (c *Client) MGet(ctx context.Context, keys ...string) ([]any, error) {
	return c.raw.MGet(ctx, c.prefixedKeys(keys)...).Result()
}

func (c *Client) MSet(ctx context.Context, values map[string]any) error {
	args := make([]any, 0, len(values)*2)
	for key, value := range values {
		args = append(args, c.Key(key), value)
	}
	return c.raw.MSet(ctx, args...).Err()
}

func (c *Client) Delete(ctx context.Context, keys ...string) (int64, error) {
	return c.raw.Del(ctx, c.prefixedKeys(keys)...).Result()
}

func (c *Client) Exists(ctx context.Context, key string) (bool, error) {
	n, err := c.raw.Exists(ctx, c.Key(key)).Result()
	return n > 0, err
}

func (c *Client) Expire(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	return c.raw.Expire(ctx, c.Key(key), ttl).Result()
}

func (c *Client) Persist(ctx context.Context, key string) (bool, error) {
	return c.raw.Persist(ctx, c.Key(key)).Result()
}

func (c *Client) TTL(ctx context.Context, key string) (time.Duration, error) {
	return c.raw.TTL(ctx, c.Key(key)).Result()
}

func (c *Client) IncrBy(ctx context.Context, key string, delta int64) (int64, error) {
	return c.raw.IncrBy(ctx, c.Key(key), delta).Result()
}

func (c *Client) IncrByFloat(ctx context.Context, key string, delta float64) (float64, error) {
	return c.raw.IncrByFloat(ctx, c.Key(key), delta).Result()
}

// Hash commands.

func (c *Client) HGet(ctx context.Context, key, field string) (string, error) {
	return c.raw.HGet(ctx, c.Key(key), field).Result()
}

func (c *Client) HMGet(ctx context.Context, key string, fields ...string) ([]any, error) {
	return c.raw.HMGet(ctx, c.Key(key), fields...).Result()
}

func (c *Client) HSet(ctx context.Context, key string, values map[string]any) error {
	return c.raw.HSet(ctx, c.Key(key), values).Err()
}

func (c *Client) HGetAll(ctx context.Context, key string) (map[string]string, error) {
	return c.raw.HGetAll(ctx, c.Key(key)).Result()
}

func (c *Client) HDel(ctx context.Context, key string, fields ...string) (int64, error) {
	return c.raw.HDel(ctx, c.Key(key), fields...).Result()
}

func (c *Client) HExists(ctx context.Context, key, field string) (bool, error) {
	return c.raw.HExists(ctx, c.Key(key), field).Result()
}

func (c *Client) HIncrBy(ctx context.Context, key, field string, delta int64) (int64, error) {
	return c.raw.HIncrBy(ctx, c.Key(key), field, delta).Result()
}

// Set commands.

func (c *Client) SAdd(ctx context.Context, key string, members ...any) (int64, error) {
	return c.raw.SAdd(ctx, c.Key(key), members...).Result()
}

func (c *Client) SRem(ctx context.Context, key string, members ...any) (int64, error) {
	return c.raw.SRem(ctx, c.Key(key), members...).Result()
}

func (c *Client) SMembers(ctx context.Context, key string) ([]string, error) {
	return c.raw.SMembers(ctx, c.Key(key)).Result()
}

func (c *Client) SIsMember(ctx context.Context, key string, member any) (bool, error) {
	return c.raw.SIsMember(ctx, c.Key(key), member).Result()
}

func (c *Client) SCard(ctx context.Context, key string) (int64, error) {
	return c.raw.SCard(ctx, c.Key(key)).Result()
}

// Sorted set commands.

func (c *Client) ZAdd(ctx context.Context, key string, members ...goredis.Z) (int64, error) {
	return c.raw.ZAdd(ctx, c.Key(key), members...).Result()
}

func (c *Client) ZRem(ctx context.Context, key string, members ...any) (int64, error) {
	return c.raw.ZRem(ctx, c.Key(key), members...).Result()
}

func (c *Client) ZScore(ctx context.Context, key string, member any) (float64, bool, error) {
	score, err := c.raw.ZScore(ctx, c.Key(key), memberString(member)).Result()
	if errors.Is(err, goredis.Nil) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return score, true, nil
}

func (c *Client) ZIncrBy(ctx context.Context, key string, delta float64, member any) (float64, error) {
	return c.raw.ZIncrBy(ctx, c.Key(key), delta, memberString(member)).Result()
}

func memberString(member any) string {
	switch m := member.(type) {
	case string:
		return m
	case []byte:
		return string(m)
	default:
		return fmt.Sprint(member)
	}
}

func (c *Client) ZRangeByScore(ctx context.Context, key, min, max string) ([]string, error) {
	return c.raw.ZRangeByScore(ctx, c.Key(key), &goredis.ZRangeBy{Min: min, Max: max}).Result()
}

func (c *Client) ZRangeByScoreWithScores(ctx context.Context, key, min, max string) ([]goredis.Z, error) {
	return c.raw.ZRangeByScoreWithScores(ctx, c.Key(key), &goredis.ZRangeBy{Min: min, Max: max}).Result()
}

func (c *Client) ZCard(ctx context.Context, key string) (int64, error) {
	return c.raw.ZCard(ctx, c.Key(key)).Result()
}

// List commands.

func (c *Client) LPush(ctx context.Context, key string, values ...any) (int64, error) {
	return c.raw.LPush(ctx, c.Key(key), values...).Result()
}

func (c *Client) RPush(ctx context.Context, key string, values ...any) (int64, error) {
	return c.raw.RPush(ctx, c.Key(key), values...).Result()
}

func (c *Client) LPop(ctx context.Context, key string) (string, error) {
	return c.raw.LPop(ctx, c.Key(key)).Result()
}

func (c *Client) RPop(ctx context.Context, key string) (string, error) {
	return c.raw.RPop(ctx, c.Key(key)).Result()
}

func (c *Client) LLen(ctx context.Context, key string) (int64, error) {
	return c.raw.LLen(ctx, c.Key(key)).Result()
}

func (c *Client) LRange(ctx context.Context, key string, start, stop int64) ([]string, error) {
	return c.raw.LRange(ctx, c.Key(key), start, stop).Result()
}

func (c *Client) LIndex(ctx context.Context, key string, index int64) (string, error) {
	return c.raw.LIndex(ctx, c.Key(key), index).Result()
}

func (c *Client) LTrim(ctx context.Context, key string, start, stop int64) error {
	return c.raw.LTrim(ctx, c.Key(key), start, stop).Err()
}

// Scan iterates over keys matching match relative to this connection's prefix.
// Returned keys have the prefix removed so they can be passed directly to the
// wrapper methods. An empty match scans all keys under the prefix; count <= 0
// defaults to 100.
func (c *Client) Scan(ctx context.Context, match string, count int64) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		if count <= 0 {
			count = 100
		}
		pattern := match
		if pattern == "" {
			pattern = "*"
		}
		if c.prefix != "" {
			pattern = c.prefix + ":" + pattern
		}

		var cursor uint64
		for {
			keys, next, err := c.raw.Scan(ctx, cursor, pattern, count).Result()
			if err != nil {
				yield("", err)
				return
			}
			for _, key := range keys {
				if c.prefix != "" {
					key = strings.TrimPrefix(key, c.prefix+":")
				}
				if !yield(key, nil) {
					return
				}
			}
			cursor = next
			if cursor == 0 {
				return
			}
		}
	}
}

// JSON helpers.

// SetJSON marshals value as JSON and stores it under key. Serialization errors
// return before touching Redis. A ttl <= 0 stores the key without expiration.
func SetJSON[T any](ctx context.Context, c *Client, key string, value T, ttl time.Duration) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return c.Set(ctx, key, data, ttl)
}

// GetJSON reads and unmarshals the JSON value stored under key. A missing key
// returns the zero value, false, nil; malformed JSON returns the zero value,
// false, and the parse error.
func GetJSON[T any](ctx context.Context, c *Client, key string) (T, bool, error) {
	var zero T
	raw, err := c.Get(ctx, key)
	if errors.Is(err, ErrNotFound) {
		return zero, false, nil
	}
	if err != nil {
		return zero, false, err
	}
	var value T
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		return zero, false, err
	}
	return value, true, nil
}
