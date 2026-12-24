package websocket

import (
	"errors"
	"log/slog"
	"net/http"
)

// Hub tracks upgraded connections and explicit rooms.
type Hub struct {
	cfg            Config
	logger         *slog.Logger
	allowedOrigins map[string]struct{}
	checkOrigin    func(*http.Request) bool
}

// New validates cfg and returns a Hub. Zero-valued fields take their defaults;
// invalid durations, limits, buffer sizes, cross-field constraints, and origins
// return an error naming the offending field.
func New(cfg Config) (*Hub, error) {
	cfg = applyDefaults(cfg)
	allowed, errs := buildAllowedOrigins(cfg.AllowedOrigins)
	errs = append(errs, validateConfig(cfg)...)
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	h := &Hub{
		cfg:            cfg,
		logger:         cfg.Logger,
		allowedOrigins: allowed,
	}
	h.checkOrigin = buildOriginChecker(cfg, allowed)
	return h, nil
}
