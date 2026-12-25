// Package websocket upgrades HTTP requests to WebSocket connections and
// provides explicit rooms with broadcast. It is an opt-in package; the app
// assembles a default Hub when Options.Modules.WebSocket is non-nil.
package websocket

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/yekern/gin-simple-framework/config"
)

const (
	defaultHandshakeTimeout = 10 * time.Second
	defaultReadLimit        = 65536
	defaultWriteTimeout     = 10 * time.Second
	defaultPingInterval     = 30 * time.Second
	defaultPongWait         = 60 * time.Second
	defaultSendBuffer       = 64
	defaultShutdownTimeout  = 5 * time.Second
)

// Config describes WebSocket server settings. Zero values fall back to the
// defaults documented in docs/websocket.md.
type Config struct {
	HandshakeTimeout time.Duration            // WEBSOCKET_HANDSHAKE_TIMEOUT; default 10s
	ReadLimit        int64                    // WEBSOCKET_READ_LIMIT; default 65536
	WriteTimeout     time.Duration            // WEBSOCKET_WRITE_TIMEOUT; default 10s
	PingInterval     time.Duration            // WEBSOCKET_PING_INTERVAL; default 30s
	PongWait         time.Duration            // WEBSOCKET_PONG_WAIT; default 60s
	SendBuffer       int                      // WEBSOCKET_SEND_BUFFER; default 64
	ShutdownTimeout  time.Duration            // WEBSOCKET_SHUTDOWN_TIMEOUT; default 5s
	AllowedOrigins   []string                 // WEBSOCKET_ALLOWED_ORIGINS; empty = same-origin only
	Subprotocols     []string                 // code only
	CheckOrigin      func(*http.Request) bool // code only; overrides AllowedOrigins
	Logger           *slog.Logger             // code only; nil uses slog.Default()
}

// Options carries code-only WebSocket settings used when the app assembles the
// default Hub (app.Options.Modules.WebSocket). Environment settings come from
// WEBSOCKET_* via ConfigFromEnv; a nil Options field falls back to the app
// logger or the documented default.
type Options struct {
	Subprotocols []string
	CheckOrigin  func(*http.Request) bool
	Logger       *slog.Logger
}

// DefaultConfig returns a Config with every default applied.
func DefaultConfig() Config {
	return Config{
		HandshakeTimeout: defaultHandshakeTimeout,
		ReadLimit:        defaultReadLimit,
		WriteTimeout:     defaultWriteTimeout,
		PingInterval:     defaultPingInterval,
		PongWait:         defaultPongWait,
		SendBuffer:       defaultSendBuffer,
		ShutdownTimeout:  defaultShutdownTimeout,
		Logger:           slog.Default(),
	}
}

// ConfigFromEnv reads WEBSOCKET_* settings. Invalid values are recorded in
// env.Err and fall back to their defaults; invalid origin entries are recorded
// and dropped while valid entries are kept. PingInterval >= PongWait resets
// both fields to their defaults.
func ConfigFromEnv(env *config.Env) Config {
	cfg := DefaultConfig()

	cfg.HandshakeTimeout = env.Duration("WEBSOCKET_HANDSHAKE_TIMEOUT", cfg.HandshakeTimeout)
	if cfg.HandshakeTimeout <= 0 {
		env.AddError("WEBSOCKET_HANDSHAKE_TIMEOUT", "must be positive")
		cfg.HandshakeTimeout = defaultHandshakeTimeout
	}

	cfg.ReadLimit = env.Int64("WEBSOCKET_READ_LIMIT", cfg.ReadLimit)
	if cfg.ReadLimit <= 0 {
		env.AddError("WEBSOCKET_READ_LIMIT", "must be positive")
		cfg.ReadLimit = defaultReadLimit
	}

	cfg.WriteTimeout = env.Duration("WEBSOCKET_WRITE_TIMEOUT", cfg.WriteTimeout)
	if cfg.WriteTimeout <= 0 {
		env.AddError("WEBSOCKET_WRITE_TIMEOUT", "must be positive")
		cfg.WriteTimeout = defaultWriteTimeout
	}

	cfg.PingInterval = env.Duration("WEBSOCKET_PING_INTERVAL", cfg.PingInterval)
	if cfg.PingInterval <= 0 {
		env.AddError("WEBSOCKET_PING_INTERVAL", "must be positive")
		cfg.PingInterval = defaultPingInterval
	}

	cfg.PongWait = env.Duration("WEBSOCKET_PONG_WAIT", cfg.PongWait)
	if cfg.PongWait <= 0 {
		env.AddError("WEBSOCKET_PONG_WAIT", "must be positive")
		cfg.PongWait = defaultPongWait
	}

	cfg.SendBuffer = env.Int("WEBSOCKET_SEND_BUFFER", cfg.SendBuffer)
	if cfg.SendBuffer <= 0 {
		env.AddError("WEBSOCKET_SEND_BUFFER", "must be positive")
		cfg.SendBuffer = defaultSendBuffer
	}

	cfg.ShutdownTimeout = env.Duration("WEBSOCKET_SHUTDOWN_TIMEOUT", cfg.ShutdownTimeout)
	if cfg.ShutdownTimeout <= 0 {
		env.AddError("WEBSOCKET_SHUTDOWN_TIMEOUT", "must be positive")
		cfg.ShutdownTimeout = defaultShutdownTimeout
	}

	cfg.AllowedOrigins = nil
	for i, raw := range env.List("WEBSOCKET_ALLOWED_ORIGINS") {
		if _, err := parseOrigin(raw); err != nil {
			env.AddError("WEBSOCKET_ALLOWED_ORIGINS", fmt.Sprintf("invalid origin at index %d", i))
			continue
		}
		cfg.AllowedOrigins = append(cfg.AllowedOrigins, raw)
	}

	if cfg.PingInterval >= cfg.PongWait {
		env.AddError("WEBSOCKET_PING_INTERVAL", "must be less than WEBSOCKET_PONG_WAIT")
		env.AddError("WEBSOCKET_PONG_WAIT", "must be greater than WEBSOCKET_PING_INTERVAL")
		cfg.PingInterval = defaultPingInterval
		cfg.PongWait = defaultPongWait
	}

	return cfg
}

// applyDefaults fills zero-valued fields with their defaults.
func applyDefaults(cfg Config) Config {
	if cfg.HandshakeTimeout == 0 {
		cfg.HandshakeTimeout = defaultHandshakeTimeout
	}
	if cfg.ReadLimit == 0 {
		cfg.ReadLimit = defaultReadLimit
	}
	if cfg.WriteTimeout == 0 {
		cfg.WriteTimeout = defaultWriteTimeout
	}
	if cfg.PingInterval == 0 {
		cfg.PingInterval = defaultPingInterval
	}
	if cfg.PongWait == 0 {
		cfg.PongWait = defaultPongWait
	}
	if cfg.SendBuffer == 0 {
		cfg.SendBuffer = defaultSendBuffer
	}
	if cfg.ShutdownTimeout == 0 {
		cfg.ShutdownTimeout = defaultShutdownTimeout
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return cfg
}

func validateConfig(cfg Config) []error {
	var errs []error
	add := func(field, reason string) {
		errs = append(errs, fmt.Errorf("websocket: %s: %s", field, reason))
	}

	if cfg.HandshakeTimeout < 0 {
		add("HandshakeTimeout", "must be positive")
	}
	if cfg.ReadLimit <= 0 {
		add("ReadLimit", "must be positive")
	}
	if cfg.WriteTimeout < 0 {
		add("WriteTimeout", "must be positive")
	}
	if cfg.PingInterval < 0 {
		add("PingInterval", "must be positive")
	}
	if cfg.PongWait < 0 {
		add("PongWait", "must be positive")
	}
	if cfg.SendBuffer <= 0 {
		add("SendBuffer", "must be positive")
	}
	if cfg.ShutdownTimeout < 0 {
		add("ShutdownTimeout", "must be positive")
	}
	if cfg.PingInterval < cfg.PongWait {
		return errs
	}
	add("PingInterval", "must be less than PongWait")
	add("PongWait", "must be greater than PingInterval")
	return errs
}

// parseOrigin normalizes an exact http(s)://host[:port] origin to lowercase
// scheme://host. Wildcards, paths, queries, fragments, and userinfo are
// rejected.
func parseOrigin(raw string) (string, error) {
	if raw == "" {
		return "", errors.New("empty origin")
	}
	if strings.Contains(raw, "*") {
		return "", errors.New("wildcards are not supported")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", errors.New("scheme must be http or https")
	}
	if u.Hostname() == "" {
		return "", errors.New("missing host")
	}
	if u.User != nil {
		return "", errors.New("userinfo is not allowed")
	}
	if u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("path, query, and fragment are not allowed")
	}
	if err := validatePort(u.Host); err != nil {
		return "", err
	}
	return scheme + "://" + strings.ToLower(u.Host), nil
}

func validatePort(host string) error {
	if strings.HasPrefix(host, "[") {
		if strings.HasSuffix(host, "]") {
			return nil
		}
		_, port, err := net.SplitHostPort(host)
		if err != nil {
			return errors.New("invalid port")
		}
		return validatePortNumber(port)
	}
	if i := strings.LastIndex(host, ":"); i >= 0 {
		return validatePortNumber(host[i+1:])
	}
	return nil
}

func validatePortNumber(port string) error {
	if port == "" {
		return errors.New("invalid port")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return errors.New("invalid port")
	}
	return nil
}

// buildAllowedOrigins indexes valid origins; invalid entries are reported as
// separate errors carrying the index only.
func buildAllowedOrigins(origins []string) (map[string]struct{}, []error) {
	allowed := make(map[string]struct{}, len(origins))
	var errs []error
	for i, raw := range origins {
		key, err := parseOrigin(raw)
		if err != nil {
			errs = append(errs, fmt.Errorf("websocket: AllowedOrigins: invalid origin at index %d: %w", i, err))
			continue
		}
		allowed[key] = struct{}{}
	}
	return allowed, errs
}

func buildOriginChecker(cfg Config, allowed map[string]struct{}) func(*http.Request) bool {
	if cfg.CheckOrigin != nil {
		return cfg.CheckOrigin
	}
	return func(r *http.Request) bool {
		return originAllowed(r, allowed)
	}
}

func originAllowed(r *http.Request, allowed map[string]struct{}) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	if len(allowed) == 0 {
		u, err := url.Parse(origin)
		if err != nil || u.Hostname() == "" {
			return false
		}
		return strings.EqualFold(u.Host, r.Host)
	}
	key, err := parseOrigin(origin)
	if err != nil {
		return false
	}
	_, ok := allowed[key]
	return ok
}
