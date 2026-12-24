package websocket

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	gorilla "github.com/gorilla/websocket"
)

const maxCloseReasonBytes = 123

// Close codes from the WebSocket protocol.
const (
	CloseNormal          = 1000
	CloseGoingAway       = 1001
	ClosePolicyViolation = 1008
	CloseMessageTooBig   = 1009
	CloseInternalError   = 1011
	CloseTryAgainLater   = 1013
)

// Sentinel errors returned by Conn and Hub operations.
var (
	ErrClosed             = errors.New("websocket: connection closed")
	ErrSendQueueFull      = errors.New("websocket: send buffer full")
	ErrInvalidMessageType = errors.New("websocket: invalid message type")
	ErrInvalidCloseCode   = errors.New("websocket: invalid close code")
	ErrInvalidCloseReason = errors.New("websocket: invalid close reason")
)

// Conn is an upgraded WebSocket connection.
type Conn struct {
	ws     *gorilla.Conn
	cfg    Config
	logger *slog.Logger

	ctx    context.Context
	cancel context.CancelFunc

	closeOnce sync.Once
	closed    atomic.Bool
}

func newConn(wsConn *gorilla.Conn, ctx context.Context, cancel context.CancelFunc, cfg Config, logger *slog.Logger) *Conn {
	return &Conn{
		ws:     wsConn,
		cfg:    cfg,
		logger: logger,
		ctx:    ctx,
		cancel: cancel,
	}
}

// Context returns the connection-scoped context. It carries the handshake
// request values and is canceled when the connection ends.
func (c *Conn) Context() context.Context {
	return c.ctx
}

// Done is equivalent to Context().Done().
func (c *Conn) Done() <-chan struct{} {
	return c.ctx.Done()
}

// RemoteAddr returns the remote network address of the connection.
func (c *Conn) RemoteAddr() string {
	if c.ws == nil {
		return ""
	}
	return c.ws.RemoteAddr().String()
}

// Close sends a Close frame and closes the connection, blocking until the
// frame is written or WriteTimeout elapses. It is safe for concurrent use and
// idempotent: later calls return nil.
func (c *Conn) Close(code int, reason string) error {
	if err := validateClose(code, reason); err != nil {
		return err
	}
	c.closeWith(code, reason)
	return nil
}

func validateClose(code int, reason string) error {
	if !validCloseCode(code) {
		return ErrInvalidCloseCode
	}
	if !utf8.ValidString(reason) || len(reason) > maxCloseReasonBytes {
		return ErrInvalidCloseReason
	}
	return nil
}

func validCloseCode(code int) bool {
	switch {
	case code >= 1000 && code <= 1003:
		return true
	case code >= 1007 && code <= 1011:
		return true
	case code >= 3000 && code <= 4999:
		return true
	default:
		return false
	}
}

func (c *Conn) closeWith(code int, reason string) {
	c.closeOnce.Do(func() {
		c.closed.Store(true)
		msg := gorilla.FormatCloseMessage(code, reason)
		deadline := time.Now().Add(c.cfg.WriteTimeout)
		_ = c.ws.WriteControl(gorilla.CloseMessage, msg, deadline)
		_ = c.ws.Close()
		c.cancel()
	})
}
