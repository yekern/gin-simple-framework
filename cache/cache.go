package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/database"
	"github.com/yekern/gin-simple-framework/redis"
	"golang.org/x/sync/singleflight"
)

var (
	// ErrEmptyPrefix is returned by ClearPrefix when the cache prefix is empty.
	ErrEmptyPrefix = errors.New("cache: prefix is empty")
	// ErrInvalidCounter is returned when an existing counter value is not an int64.
	ErrInvalidCounter = errors.New("cache: counter value is not an integer")
	// ErrValueTooLarge is returned by DatabaseStore when a value exceeds the payload limit.
	ErrValueTooLarge = errors.New("cache: value too large")
)

// Store is the driver contract. Keys passed to Store already include the
// Cache prefix.
type Store interface {
	Get(ctx context.Context, key string) (value []byte, ok bool, err error)
	Put(ctx context.Context, key string, value []byte, ttl time.Duration) error
	Delete(ctx context.Context, key string) error
	Pull(ctx context.Context, key string) (value []byte, ok bool, err error)
	Increment(ctx context.Context, key string, delta int64, ttl time.Duration) (int64, error)
	ClearPrefix(ctx context.Context, prefix string) error
}

// Dependencies are the optional managers injected into cache driver factories.
type Dependencies struct {
	Env    *config.Env
	Redis  *redis.Manager
	DB     *database.Manager
	Logger *slog.Logger
}

// DriverContext is passed to a DriverFactory when Open creates a Store.
type DriverContext struct {
	Dependencies
	Config Config
}

// DriverFactory builds a Store for the selected driver.
type DriverFactory func(ctx DriverContext) (Store, error)

var (
	driversMu         sync.RWMutex
	drivers           = make(map[string]DriverFactory)
	builtinDriverName = map[string]struct{}{"memory": {}, "redis": {}, "file": {}, "database": {}}
	driverNamePattern = regexp.MustCompile(`^[a-z0-9_]+$`)
)

func normalizeDriverName(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

// RegisterDriver registers a custom cache driver. Names are matched
// case-insensitively after trimming, must match [a-z0-9_]+, and cannot be
// empty, duplicated, or shadow a built-in driver.
func RegisterDriver(name string, factory DriverFactory) error {
	normalized := normalizeDriverName(name)
	if normalized == "" {
		return errors.New("cache: driver name must not be empty")
	}
	if !driverNamePattern.MatchString(normalized) {
		return fmt.Errorf("cache: invalid driver name %q", name)
	}
	if factory == nil {
		return fmt.Errorf("cache: driver %q factory must not be nil", normalized)
	}

	driversMu.Lock()
	defer driversMu.Unlock()
	if _, reserved := builtinDriverName[normalized]; reserved {
		return fmt.Errorf("cache: driver %q is built in", normalized)
	}
	if _, exists := drivers[normalized]; exists {
		return fmt.Errorf("cache: driver %q is already registered", normalized)
	}
	drivers[normalized] = factory
	return nil
}

func registerBuiltinDriver(name string, factory DriverFactory) error {
	driversMu.Lock()
	defer driversMu.Unlock()
	if _, exists := drivers[name]; exists {
		return fmt.Errorf("cache: driver %q is already registered", name)
	}
	drivers[name] = factory
	return nil
}

func lookupDriver(name string) (DriverFactory, bool) {
	driversMu.RLock()
	defer driversMu.RUnlock()
	factory, ok := drivers[name]
	return factory, ok
}

// Cache wraps a Store with key prefixing, JSON encoding, singleflight Remember,
// and error logging.
type Cache struct {
	store  Store
	prefix string // normalized, includes trailing ':' when non-empty
	logger *slog.Logger
	groups sync.Map // map[reflect.Type]*singleflight.Group; isolates Remember by result type
}

func (c *Cache) rememberGroup[T any]() *singleflight.Group {
	key := reflect.TypeFor[T]()
	if group, ok := c.groups.Load(key); ok {
		return group.(*singleflight.Group)
	}
	group, _ := c.groups.LoadOrStore(key, &singleflight.Group{})
	return group.(*singleflight.Group)
}

// New creates a Cache around an explicit Store. A nil logger uses
// slog.Default. The prefix is normalized and an empty prefix adds nothing.
func New(store Store, prefix string, logger *slog.Logger) *Cache {
	if logger == nil {
		logger = slog.Default()
	}
	return &Cache{
		store:  store,
		prefix: normalizePrefix(prefix),
		logger: logger.With("component", "cache"),
	}
}

// Open resolves cfg.Driver through the driver registry, calls its factory once,
// and wraps the resulting Store in a Cache.
func Open(cfg Config, deps Dependencies) (*Cache, error) {
	name := normalizeDriverName(cfg.Driver)
	factory, ok := lookupDriver(name)
	if !ok {
		return nil, fmt.Errorf("cache: driver %q is not registered", name)
	}
	store, err := factory(DriverContext{
		Dependencies: deps,
		Config:       cfg,
	})
	if err != nil {
		return nil, fmt.Errorf("cache: driver %q: %w", name, err)
	}
	if store == nil {
		return nil, fmt.Errorf("cache: driver %q returned nil store", name)
	}
	return New(store, cfg.Prefix, deps.Logger), nil
}

// normalizePrefix trims whitespace, converts internal whitespace to "-", strips
// trailing ":", and appends ":" when non-empty.
func normalizePrefix(prefix string) string {
	p := strings.TrimSpace(prefix)
	p = strings.Join(strings.Fields(p), "-")
	p = strings.TrimRight(p, ":")
	if p == "" {
		return ""
	}
	return p + ":"
}

func (c *Cache) fullKey(key string) string {
	return c.prefix + key
}

func (c *Cache) logError(op, key string, err error) {
	if err == nil {
		return
	}
	c.logger.Error("cache error", "op", op, "key", key, "err", err)
}

// Has reports whether key exists without decoding its value.
func (c *Cache) Has(ctx context.Context, key string) (bool, error) {
	fullKey := c.fullKey(key)
	_, ok, err := c.store.Get(ctx, fullKey)
	if err != nil {
		c.logError("has", fullKey, err)
		return false, err
	}
	return ok, nil
}

// Forget deletes key. A missing key is not an error.
func (c *Cache) Forget(ctx context.Context, key string) error {
	fullKey := c.fullKey(key)
	if err := c.store.Delete(ctx, fullKey); err != nil {
		c.logError("forget", fullKey, err)
		return err
	}
	return nil
}

// Increment atomically adds delta to the counter at key.
func (c *Cache) Increment(ctx context.Context, key string, delta int64, ttl time.Duration) (int64, error) {
	fullKey := c.fullKey(key)
	n, err := c.store.Increment(ctx, fullKey, delta, ttl)
	if err != nil {
		c.logError("increment", fullKey, err)
		return 0, err
	}
	return n, nil
}

// ClearPrefix removes all keys under this cache's prefix. It refuses to run
// when the cache prefix is empty.
func (c *Cache) ClearPrefix(ctx context.Context) error {
	if c.prefix == "" {
		err := ErrEmptyPrefix
		c.logError("clear_prefix", "", err)
		return err
	}
	if err := c.store.ClearPrefix(ctx, c.prefix); err != nil {
		c.logError("clear_prefix", c.prefix, err)
		return err
	}
	return nil
}

// Get decodes the cached JSON value at key. A miss returns the zero value,
// false, nil.
func Get[T any](ctx context.Context, c *Cache, key string) (T, bool, error) {
	var zero T
	fullKey := c.fullKey(key)
	data, ok, err := c.store.Get(ctx, fullKey)
	if err != nil {
		c.logError("get", fullKey, err)
		return zero, false, err
	}
	if !ok {
		return zero, false, nil
	}
	var value T
	if err := json.Unmarshal(data, &value); err != nil {
		c.logError("get", fullKey, err)
		return zero, false, err
	}
	return value, true, nil
}

// Put encodes value as JSON and stores it under key. ttl <= 0 stores the key
// without expiration.
func Put[T any](ctx context.Context, c *Cache, key string, value T, ttl time.Duration) error {
	fullKey := c.fullKey(key)
	data, err := json.Marshal(value)
	if err != nil {
		c.logError("put", fullKey, err)
		return err
	}
	if err := c.store.Put(ctx, fullKey, data, ttl); err != nil {
		c.logError("put", fullKey, err)
		return err
	}
	return nil
}

// PutForever stores value without expiration.
func PutForever[T any](ctx context.Context, c *Cache, key string, value T) error {
	return Put(ctx, c, key, value, 0)
}

// Pull atomically reads and deletes key. A miss returns the zero value, false,
// nil.
func Pull[T any](ctx context.Context, c *Cache, key string) (T, bool, error) {
	var zero T
	fullKey := c.fullKey(key)
	data, ok, err := c.store.Pull(ctx, fullKey)
	if err != nil {
		c.logError("pull", fullKey, err)
		return zero, false, err
	}
	if !ok {
		return zero, false, nil
	}
	var value T
	if err := json.Unmarshal(data, &value); err != nil {
		c.logError("pull", fullKey, err)
		return zero, false, err
	}
	return value, true, nil
}

type rememberResult[T any] struct {
	value T
}

// Remember returns the cached value or runs loader once per key concurrently
// and stores its JSON result. Loader errors are not cached; loader panics are
// recovered into errors without poisoning singleflight state.
func Remember[T any](ctx context.Context, c *Cache, key string, ttl time.Duration, loader func(context.Context) (T, error)) (T, error) {
	var zero T
	fullKey := c.fullKey(key)

	data, ok, err := c.store.Get(ctx, fullKey)
	if err != nil {
		c.logError("remember", fullKey, err)
		return zero, err
	}
	if ok {
		var value T
		if err := json.Unmarshal(data, &value); err != nil {
			c.logError("remember", fullKey, err)
			return zero, err
		}
		return value, nil
	}

	v, err, _ := c.rememberGroup[T]().Do(fullKey, func() (any, error) {
		result, runErr := func() (res rememberResult[T], err error) {
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Errorf("cache: remember loader panic: %v", r)
				}
			}()
			value, loaderErr := loader(ctx)
			if loaderErr != nil {
				return res, loaderErr
			}
			encoded, marshalErr := json.Marshal(value)
			if marshalErr != nil {
				return res, marshalErr
			}
			if putErr := c.store.Put(ctx, fullKey, encoded, ttl); putErr != nil {
				return res, putErr
			}
			return rememberResult[T]{value: value}, nil
		}()
		if runErr != nil {
			c.logError("remember", fullKey, runErr)
			return nil, runErr
		}
		return result, nil
	})
	if err != nil {
		return zero, err
	}
	result, ok := v.(rememberResult[T])
	if !ok {
		return zero, errors.New("cache: unexpected remember result type")
	}
	return result.value, nil
}

// RememberForever is Remember with no expiration.
func RememberForever[T any](ctx context.Context, c *Cache, key string, loader func(context.Context) (T, error)) (T, error) {
	return Remember(ctx, c, key, 0, loader)
}
