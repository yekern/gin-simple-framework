package websocket

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"

	gorilla "github.com/gorilla/websocket"

	"github.com/yekern/gin-simple-framework/web"
)

// HandlerFunc runs after a connection has been upgraded. Returning nil closes
// the connection with 1000, returning an error logs it and closes with 1011,
// and a panic is recovered, logged, and closes with 1011. c must only be used
// to read request information and must not outlive the call.
type HandlerFunc func(c *web.Context, conn *Conn) error

var (
	errNilHandler   = errors.New("websocket: nil handler")
	errHandlerPanic = errors.New("websocket: handler panicked")
)

// Hub tracks upgraded connections and explicit rooms.
type Hub struct {
	cfg            Config
	logger         *slog.Logger
	allowedOrigins map[string]struct{}
	checkOrigin    func(*http.Request) bool
	upgrader       gorilla.Upgrader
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
	h.upgrader = gorilla.Upgrader{
		HandshakeTimeout: cfg.HandshakeTimeout,
		CheckOrigin:      h.checkOrigin,
		Subprotocols:     cfg.Subprotocols,
	}
	return h, nil
}

// Handler returns a raw endpoint handler that validates the origin, upgrades
// the request to a WebSocket connection, and runs handle until it returns.
// Handshake failures are written by the underlying upgrader as plaintext HTTP
// errors and are not turned into JSON envelopes. A nil handle returns an error
// before upgrading.
func (h *Hub) Handler(handle HandlerFunc) web.DataHandlerFunc {
	return func(c *web.Context) (any, error) {
		if handle == nil {
			return nil, errNilHandler
		}
		raw, err := h.upgrader.Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			h.logger.Warn("upgrade failed", "component", "websocket", "error", err.Error())
			if !c.Writer.Written() {
				http.Error(c.Writer, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			}
			return nil, nil
		}

		ctx, cancel := context.WithCancel(context.WithoutCancel(c.Request.Context()))
		conn := newConn(raw, ctx, cancel, h.cfg, h.logger)
		c.Request = c.Request.WithContext(ctx)

		err = h.runHandler(handle, c, conn)
		switch {
		case err == nil:
			_ = conn.Close(CloseNormal, "")
		case errors.Is(err, errHandlerPanic):
			_ = conn.Close(CloseInternalError, "")
		default:
			h.logger.Error("handler failed", "component", "websocket", "error", err.Error())
			_ = conn.Close(CloseInternalError, "")
		}
		return nil, nil
	}
}

func (h *Hub) runHandler(handle HandlerFunc, c *web.Context, conn *Conn) (err error) {
	defer func() {
		if r := recover(); r != nil {
			h.logger.Error("handler panic", "component", "websocket", "error", fmt.Sprint(r), "stack", string(debug.Stack()))
			err = errHandlerPanic
		}
	}()
	return handle(c, conn)
}
