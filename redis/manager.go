package redis

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	goredis "github.com/redis/go-redis/v9"
	"github.com/redis/go-redis/v9/maintnotifications"
)

const (
	modeStandalone = "standalone"
	modeSentinel   = "sentinel"
	modeCluster    = "cluster"
)

var connectionNamePattern = regexp.MustCompile(`^[a-z0-9_]+$`)

// Manager owns the opened Redis connections and the default connection name.
type Manager struct {
	mu          sync.Mutex
	clients     map[string]*Client
	defaultName string
	names       []string
	closed      bool
}

// Client wraps one go-redis client with its connection prefix and logger.
type Client struct {
	raw    goredis.UniversalClient
	prefix string
	logger *slog.Logger
}

// Raw returns the underlying go-redis client. Commands issued through Raw do
// not receive the connection key prefix.
func (c *Client) Raw() goredis.UniversalClient {
	return c.raw
}

// Ping checks that the Redis server is reachable.
func (c *Client) Ping(ctx context.Context) error {
	return c.raw.Ping(ctx).Err()
}

// Close releases this connection's resources.
func (c *Client) Close() error {
	return c.raw.Close()
}

type plannedConnection struct {
	name string
	cfg  ConnectionConfig
}

// Open validates cfg, then creates and pings every configured connection in
// ascending name order. On failure it closes any connections already created.
func Open(ctx context.Context, cfg Config, logger *slog.Logger) (*Manager, error) {
	planned, defaultName, err := validateConfig(cfg)
	if err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}

	mgr := &Manager{
		clients:     make(map[string]*Client, len(planned)),
		defaultName: defaultName,
		names:       make([]string, len(planned)),
	}
	for i, p := range planned {
		mgr.names[i] = p.name
	}

	closeOpened := func() {
		for _, name := range mgr.names {
			if client, ok := mgr.clients[name]; ok {
				_ = client.Close()
			}
		}
	}

	for _, p := range planned {
		client, err := newClient(p.name, p.cfg, cfg.Debug, logger)
		if err != nil {
			closeOpened()
			return nil, err
		}
		if err := client.Ping(ctx); err != nil {
			_ = client.Close()
			closeOpened()
			message := redactError(err, p.cfg.Password)
			return nil, fmt.Errorf("redis: connection %q: ping failed: %w", p.name, message)
		}
		mgr.clients[p.name] = client
	}
	return mgr, nil
}

// Default returns the default connection. Open guarantees it exists.
func (m *Manager) Default() *Client {
	return m.clients[m.defaultName]
}

// Client returns the named connection. An empty name selects the default.
func (m *Manager) Client(name string) (*Client, error) {
	if name == "" {
		name = m.defaultName
	}
	client, ok := m.clients[name]
	if !ok {
		return nil, fmt.Errorf("redis: unknown connection %q", name)
	}
	return client, nil
}

// Names returns all connection names in ascending order.
func (m *Manager) Names() []string {
	return append([]string(nil), m.names...)
}

// DefaultName returns the default connection name.
func (m *Manager) DefaultName() string {
	return m.defaultName
}

// Close closes every connection. It is idempotent and joins close errors.
func (m *Manager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}
	m.closed = true

	var errs []error
	for _, name := range m.names {
		client, ok := m.clients[name]
		if !ok {
			continue
		}
		if err := client.Close(); err != nil {
			errs = append(errs, fmt.Errorf("redis: close connection %q: %w", name, err))
		}
	}
	return errors.Join(errs...)
}

func newClient(name string, cfg ConnectionConfig, debug bool, logger *slog.Logger) (*Client, error) {
	raw, err := newRawClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("redis: connection %q: %w", name, err)
	}
	scoped := logger.With("component", "redis", "connection", name)
	raw.AddHook(newLoggingHook(scoped, debug, cfg.SlowThreshold))
	return &Client{raw: raw, prefix: normalizePrefix(cfg.Prefix), logger: scoped}, nil
}

func newRawClient(cfg ConnectionConfig) (goredis.UniversalClient, error) {
	switch normalizeMode(cfg.Mode) {
	case modeStandalone:
		return goredis.NewClient(standaloneOptions(cfg)), nil
	case modeSentinel:
		return goredis.NewFailoverClient(failoverOptions(cfg)), nil
	case modeCluster:
		return goredis.NewClusterClient(clusterOptions(cfg)), nil
	default:
		return nil, fmt.Errorf("unsupported MODE %q", cfg.Mode)
	}
}

func standaloneOptions(cfg ConnectionConfig) *goredis.Options {
	return &goredis.Options{
		Addr:                     net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
		Username:                 cfg.Username,
		Password:                 cfg.Password,
		DB:                       cfg.DB,
		PoolSize:                 cfg.PoolSize,
		DialTimeout:              cfg.DialTimeout,
		ReadTimeout:              cfg.ReadTimeout,
		WriteTimeout:             cfg.WriteTimeout,
		DisableIdentity:          true,
		MaintNotificationsConfig: disabledMaintNotifications(),
	}
}

func disabledMaintNotifications() *maintnotifications.Config {
	return &maintnotifications.Config{Mode: maintnotifications.ModeDisabled}
}

func failoverOptions(cfg ConnectionConfig) *goredis.FailoverOptions {
	return &goredis.FailoverOptions{
		MasterName:      cfg.MasterName,
		SentinelAddrs:   append([]string(nil), cfg.Addrs...),
		Username:        cfg.Username,
		Password:        cfg.Password,
		DB:              cfg.DB,
		PoolSize:        cfg.PoolSize,
		DialTimeout:     cfg.DialTimeout,
		ReadTimeout:     cfg.ReadTimeout,
		WriteTimeout:    cfg.WriteTimeout,
		DisableIdentity: true,
	}
}

func clusterOptions(cfg ConnectionConfig) *goredis.ClusterOptions {
	return &goredis.ClusterOptions{
		Addrs:                    append([]string(nil), cfg.Addrs...),
		Username:                 cfg.Username,
		Password:                 cfg.Password,
		PoolSize:                 cfg.PoolSize,
		DialTimeout:              cfg.DialTimeout,
		ReadTimeout:              cfg.ReadTimeout,
		WriteTimeout:             cfg.WriteTimeout,
		DisableIdentity:          true,
		MaintNotificationsConfig: disabledMaintNotifications(),
	}
}

func normalizeMode(mode string) string {
	return strings.ToLower(strings.TrimSpace(mode))
}

func validateConfig(cfg Config) ([]plannedConnection, string, error) {
	names, err := connectionNames(cfg)
	if err != nil {
		return nil, "", err
	}

	defaultName := cfg.Default
	if defaultName == "" {
		if len(names) != 1 {
			return nil, "", errors.New("redis: default connection must be set when multiple connections are configured")
		}
		defaultName = names[0]
	}
	foundDefault := false
	for _, name := range names {
		if name == defaultName {
			foundDefault = true
			break
		}
	}
	if !foundDefault {
		return nil, "", fmt.Errorf("redis: default connection %q is not configured", defaultName)
	}

	planned := make([]plannedConnection, 0, len(names))
	for _, name := range names {
		connCfg := cfg.Connections[name]
		if err := validateConnection(name, connCfg); err != nil {
			return nil, "", err
		}
		planned = append(planned, plannedConnection{name: name, cfg: connCfg})
	}
	return planned, defaultName, nil
}

func connectionNames(cfg Config) ([]string, error) {
	var names []string
	if len(cfg.names) > 0 {
		names = append(names, cfg.names...)
	} else {
		names = make([]string, 0, len(cfg.Connections))
		for name := range cfg.Connections {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil, errors.New("redis: no connections configured")
	}

	seen := make(map[string]struct{}, len(names))
	for _, name := range names {
		if name == "" {
			return nil, errors.New("redis: connection name must not be empty")
		}
		if !connectionNamePattern.MatchString(name) {
			return nil, fmt.Errorf("redis: invalid connection name %q", name)
		}
		if _, duplicate := seen[name]; duplicate {
			return nil, fmt.Errorf("redis: duplicate connection name %q", name)
		}
		seen[name] = struct{}{}
		if _, ok := cfg.Connections[name]; !ok {
			return nil, fmt.Errorf("redis: connection %q is missing from config", name)
		}
	}
	if len(cfg.Connections) != len(seen) {
		return nil, errors.New("redis: connection config does not match configured connection names")
	}
	sort.Strings(names)
	return names, nil
}

func validateConnection(name string, cfg ConnectionConfig) error {
	mode := normalizeMode(cfg.Mode)
	switch mode {
	case modeStandalone, modeSentinel, modeCluster:
	default:
		return fmt.Errorf("redis: connection %q: unsupported MODE %q", name, cfg.Mode)
	}

	if cfg.DB < 0 {
		return fmt.Errorf("redis: connection %q: DB must not be negative", name)
	}
	if cfg.PoolSize < 0 {
		return fmt.Errorf("redis: connection %q: POOL_SIZE must not be negative", name)
	}
	if cfg.DialTimeout < 0 {
		return fmt.Errorf("redis: connection %q: DIAL_TIMEOUT must not be negative", name)
	}
	if cfg.ReadTimeout < 0 {
		return fmt.Errorf("redis: connection %q: READ_TIMEOUT must not be negative", name)
	}
	if cfg.WriteTimeout < 0 {
		return fmt.Errorf("redis: connection %q: WRITE_TIMEOUT must not be negative", name)
	}
	if cfg.SlowThreshold < 0 {
		return fmt.Errorf("redis: connection %q: SLOW_THRESHOLD must not be negative", name)
	}

	switch mode {
	case modeStandalone:
		if cfg.Host == "" {
			return fmt.Errorf("redis: connection %q: HOST is required", name)
		}
		if cfg.Port < 1 || cfg.Port > 65535 {
			return fmt.Errorf("redis: connection %q: PORT must be between 1 and 65535", name)
		}
	case modeSentinel:
		if len(cfg.Addrs) == 0 {
			return fmt.Errorf("redis: connection %q: ADDRS is required", name)
		}
		if err := validateAddrs(cfg.Addrs); err != nil {
			return fmt.Errorf("redis: connection %q: ADDRS %s", name, err)
		}
		if cfg.MasterName == "" {
			return fmt.Errorf("redis: connection %q: MASTER_NAME is required", name)
		}
	case modeCluster:
		if len(cfg.Addrs) == 0 {
			return fmt.Errorf("redis: connection %q: ADDRS is required", name)
		}
		if err := validateAddrs(cfg.Addrs); err != nil {
			return fmt.Errorf("redis: connection %q: ADDRS %s", name, err)
		}
		if cfg.DB != 0 {
			return fmt.Errorf("redis: connection %q: DB must be 0 in cluster mode", name)
		}
	}
	return nil
}

func validateAddrs(addrs []string) error {
	for _, addr := range addrs {
		host, portText, err := net.SplitHostPort(addr)
		if err != nil || host == "" {
			return fmt.Errorf("contains invalid address %q", addr)
		}
		port, err := strconv.Atoi(portText)
		if err != nil || port < 1 || port > 65535 {
			return fmt.Errorf("contains invalid address %q", addr)
		}
	}
	return nil
}

func redactError(err error, secrets ...string) error {
	if err == nil {
		return nil
	}
	message := err.Error()
	changed := false
	for _, secret := range secrets {
		if secret != "" && strings.Contains(message, secret) {
			message = strings.ReplaceAll(message, secret, "[redacted]")
			changed = true
		}
	}
	if !changed {
		return err
	}
	return redactedError{message: message, cause: err}
}

type redactedError struct {
	message string
	cause   error
}

func (e redactedError) Error() string { return e.message }
func (e redactedError) Unwrap() error { return e.cause }
