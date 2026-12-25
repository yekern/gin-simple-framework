package websocket

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"sync"
	"time"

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

	mu        sync.RWMutex
	closed    bool
	conns     map[*Conn]struct{}
	rooms     map[string]map[*Conn]struct{}
	handlers  sync.WaitGroup
	closeOnce sync.Once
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
		conns:          make(map[*Conn]struct{}),
		rooms:          make(map[string]map[*Conn]struct{}),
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
// before upgrading, and a closed hub returns ErrClosed before upgrading.
func (h *Hub) Handler(handle HandlerFunc) web.DataHandlerFunc {
	return func(c *web.Context) (any, error) {
		if handle == nil {
			return nil, errNilHandler
		}
		if h.isClosed() {
			return nil, ErrClosed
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
		conn := newConn(raw, ctx, cancel, h.cfg)
		if !h.register(conn) {
			_ = conn.Close(CloseGoingAway, "server shutting down")
			return nil, nil
		}
		defer h.handlers.Done()
		defer h.unregister(conn)
		go func() {
			<-conn.Done()
			h.unregister(conn)
		}()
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

// Join adds conn to room. Empty room names and closed or unregistered
// connections are ignored; repeated calls are idempotent.
func (h *Hub) Join(room string, conn *Conn) {
	if room == "" || conn == nil || conn.closed.Load() {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	if _, ok := h.conns[conn]; !ok {
		return
	}
	members := h.rooms[room]
	if members == nil {
		members = make(map[*Conn]struct{})
		h.rooms[room] = members
	}
	members[conn] = struct{}{}
}

// Leave removes conn from room. It is idempotent and ignores empty room names.
func (h *Hub) Leave(room string, conn *Conn) {
	if room == "" || conn == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	members := h.rooms[room]
	if members == nil {
		return
	}
	delete(members, conn)
	if len(members) == 0 {
		delete(h.rooms, room)
	}
}

// Broadcast encodes payload once as JSON and enqueues it as a text message to
// every connection in room; an empty room name targets all registered
// connections. It returns the number of successful enqueues; slow or closed
// connections are skipped. It returns ErrClosed after the hub is closed.
func (h *Hub) Broadcast(room string, payload any) (int, error) {
	if h.isClosed() {
		return 0, ErrClosed
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	conns, closed := h.snapshot(room)
	if closed {
		return 0, ErrClosed
	}
	return h.enqueueAll(conns, gorilla.TextMessage, data), nil
}

// BroadcastMessage enqueues a copy of msg to every connection in room as-is
// and returns the number of successful enqueues. An invalid message type
// returns 0; an empty room name targets all registered connections.
func (h *Hub) BroadcastMessage(room string, msg Message) int {
	switch msg.Type {
	case Text, Binary:
	default:
		return 0
	}
	conns, closed := h.snapshot(room)
	if closed {
		return 0
	}
	sent := 0
	for _, conn := range conns {
		if err := conn.SendMessage(msg); err == nil {
			sent++
		}
	}
	return sent
}

func (h *Hub) enqueueAll(conns []*Conn, messageType int, data []byte) int {
	sent := 0
	for _, conn := range conns {
		if err := conn.enqueue(messageType, data); err == nil {
			sent++
		}
	}
	return sent
}

// Count returns the number of connections in room, or all registered
// connections when room is empty.
func (h *Hub) Count(room string) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if room == "" {
		return len(h.conns)
	}
	return len(h.rooms[room])
}

// Close closes every connection with 1001, waits for the close actions to
// finish, and then waits for active handlers to return (bounded by
// ShutdownTimeout). It is idempotent. Afterwards new upgrades fail with
// ErrClosed, Broadcast returns ErrClosed, and Count returns 0.
func (h *Hub) Close() error {
	h.closeOnce.Do(func() {
		h.mu.Lock()
		h.closed = true
		conns := make([]*Conn, 0, len(h.conns))
		for conn := range h.conns {
			conns = append(conns, conn)
		}
		h.conns = make(map[*Conn]struct{})
		h.rooms = make(map[string]map[*Conn]struct{})
		h.mu.Unlock()

		var wg sync.WaitGroup
		for _, conn := range conns {
			wg.Add(1)
			go func(conn *Conn) {
				defer wg.Done()
				_ = conn.Close(CloseGoingAway, "server shutting down")
			}(conn)
		}
		wg.Wait()
		h.waitHandlers()
	})
	return nil
}

func (h *Hub) waitHandlers() {
	done := make(chan struct{})
	go func() {
		h.handlers.Wait()
		close(done)
	}()
	timer := time.NewTimer(h.cfg.ShutdownTimeout)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		h.logger.Warn("handler shutdown timed out", "component", "websocket", "timeout", h.cfg.ShutdownTimeout)
	}
}

func (h *Hub) isClosed() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.closed
}

func (h *Hub) register(conn *Conn) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return false
	}
	h.conns[conn] = struct{}{}
	h.handlers.Add(1)
	return true
}

func (h *Hub) unregister(conn *Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.conns, conn)
	for room, members := range h.rooms {
		if _, ok := members[conn]; !ok {
			continue
		}
		delete(members, conn)
		if len(members) == 0 {
			delete(h.rooms, room)
		}
	}
}

func (h *Hub) snapshot(room string) ([]*Conn, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.closed {
		return nil, true
	}
	source := h.conns
	if room != "" {
		source = h.rooms[room]
	}
	conns := make([]*Conn, 0, len(source))
	for conn := range source {
		conns = append(conns, conn)
	}
	return conns, false
}
