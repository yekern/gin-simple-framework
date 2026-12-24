package websocket

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	gorilla "github.com/gorilla/websocket"
)

const (
	maxCloseReasonBytes = 123
	recvQueueSize       = 16
)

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

// MessageType identifies a data message kind.
type MessageType int

const (
	Text MessageType = iota + 1
	Binary
)

// Message is a text or binary data message. Data is owned by the caller.
type Message struct {
	Type MessageType
	Data []byte
}

// CloseError reports a peer Close frame (including a 1009 read-limit close).
type CloseError struct {
	Code int
	Text string
}

// Error implements error.
func (e *CloseError) Error() string {
	if e.Text != "" {
		return fmt.Sprintf("websocket: close %d: %s", e.Code, e.Text)
	}
	return fmt.Sprintf("websocket: close %d", e.Code)
}

type outbound struct {
	messageType int
	data        []byte
}

// Conn is an upgraded WebSocket connection.
type Conn struct {
	ws     *gorilla.Conn
	cfg    Config
	logger *slog.Logger

	ctx    context.Context
	cancel context.CancelFunc

	recv        chan Message
	send        chan outbound
	pendingZero chan struct{}
	pending     atomic.Int64

	errMu   sync.Mutex
	readErr error

	closeOnce sync.Once
	closeDone chan struct{}
	closed    atomic.Bool
}

func newConn(wsConn *gorilla.Conn, ctx context.Context, cancel context.CancelFunc, cfg Config, logger *slog.Logger) *Conn {
	c := &Conn{
		ws:          wsConn,
		cfg:         cfg,
		logger:      logger,
		ctx:         ctx,
		cancel:      cancel,
		recv:        make(chan Message, recvQueueSize),
		send:        make(chan outbound, cfg.SendBuffer),
		pendingZero: make(chan struct{}, 1),
		closeDone:   make(chan struct{}),
	}
	wsConn.SetReadLimit(cfg.ReadLimit)
	_ = wsConn.SetReadDeadline(time.Now().Add(cfg.PongWait))
	wsConn.SetPongHandler(func(string) error {
		return wsConn.SetReadDeadline(time.Now().Add(cfg.PongWait))
	})
	wsConn.SetCloseHandler(func(code int, text string) error {
		msg := gorilla.FormatCloseMessage(code, "")
		_ = wsConn.WriteControl(gorilla.CloseMessage, msg, time.Now().Add(cfg.WriteTimeout))
		return nil
	})
	go c.readPump()
	go c.writePump()
	return c
}

// Read returns the next data message. Control frames are handled internally.
// Only one goroutine may call Read or ReadJSON at a time.
func (c *Conn) Read() (Message, error) {
	select {
	case msg := <-c.recv:
		return msg, nil
	default:
	}
	select {
	case msg := <-c.recv:
		return msg, nil
	case <-c.ctx.Done():
		select {
		case msg := <-c.recv:
			return msg, nil
		default:
			return Message{}, c.readError()
		}
	}
}

// ReadJSON reads the next data message and unmarshals it into v. A decoding
// error is returned unchanged and does not close the connection.
func (c *Conn) ReadJSON(v any) error {
	msg, err := c.Read()
	if err != nil {
		return err
	}
	return json.Unmarshal(msg.Data, v)
}

// Send encodes payload as JSON and enqueues it as a text message. Encoding
// errors are returned without affecting the connection. It returns
// ErrSendQueueFull (and closes the connection with 1013) when the send buffer
// is full, or ErrClosed when the connection is closed.
func (c *Conn) Send(payload any) error {
	if c.closed.Load() {
		return ErrClosed
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return c.enqueue(gorilla.TextMessage, data)
}

// SendMessage copies msg and enqueues it as a text or binary message. It
// returns ErrInvalidMessageType for an unknown type.
func (c *Conn) SendMessage(msg Message) error {
	var messageType int
	switch msg.Type {
	case Text:
		messageType = gorilla.TextMessage
	case Binary:
		messageType = gorilla.BinaryMessage
	default:
		return ErrInvalidMessageType
	}
	data := append([]byte(nil), msg.Data...)
	return c.enqueue(messageType, data)
}

func (c *Conn) enqueue(messageType int, data []byte) error {
	if c.closed.Load() {
		return ErrClosed
	}
	c.pending.Add(1)
	select {
	case c.send <- outbound{messageType: messageType, data: data}:
		return nil
	default:
		c.pending.Add(-1)
		if c.closed.Load() {
			return ErrClosed
		}
		c.terminateAsync(CloseTryAgainLater, "send buffer full", fmt.Errorf("websocket: send buffer full: %w", ErrClosed))
		return ErrSendQueueFull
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
// frame is written or WriteTimeout elapses. code accepts 1000–1003,
// 1007–1011, 1013, and 3000–4999; other codes return ErrInvalidCloseCode.
// reason must be valid UTF-8 and at most 123 bytes, otherwise
// ErrInvalidCloseReason is returned. It is safe for concurrent use and
// idempotent: later calls return nil.
func (c *Conn) Close(code int, reason string) error {
	if err := validateClose(code, reason); err != nil {
		return err
	}
	deadline := time.Now().Add(c.cfg.WriteTimeout)
	c.waitPending(deadline)
	c.terminateUntil(code, reason, true, deadline, fmt.Errorf("websocket: closed locally: %w", ErrClosed))
	return nil
}

// waitPending waits for queued and in-flight sends to be written, bounded by
// deadline or connection termination.
func (c *Conn) waitPending(deadline time.Time) {
	for c.pending.Load() > 0 {
		if c.closed.Load() {
			return
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return
		}
		timer := time.NewTimer(remaining)
		select {
		case <-c.pendingZero:
			timer.Stop()
		case <-timer.C:
			return
		case <-c.ctx.Done():
			timer.Stop()
			return
		}
	}
}

func (c *Conn) completePending() {
	if c.pending.Add(-1) == 0 {
		select {
		case c.pendingZero <- struct{}{}:
		default:
		}
	}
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
	return code >= 1000 && code <= 1003 ||
		code >= 1007 && code <= 1011 ||
		code == CloseTryAgainLater ||
		code >= 3000 && code <= 4999
}

// terminate finishes the connection once: records the terminal read error,
// cancels the context, optionally writes a Close frame, and closes the
// underlying connection.
func (c *Conn) terminate(code int, reason string, sendClose bool, readErr error) {
	c.terminateUntil(code, reason, sendClose, time.Now().Add(c.cfg.WriteTimeout), readErr)
}

func (c *Conn) terminateUntil(code int, reason string, sendClose bool, deadline time.Time, readErr error) {
	c.closeOnce.Do(func() {
		defer close(c.closeDone)
		c.closed.Store(true)
		if readErr == nil {
			readErr = fmt.Errorf("websocket: connection closed: %w", ErrClosed)
		}
		c.setReadErr(readErr)
		c.cancel()
		if sendClose {
			msg := gorilla.FormatCloseMessage(code, reason)
			_ = c.ws.WriteControl(gorilla.CloseMessage, msg, deadline)
		}
		_ = c.ws.Close()
	})
	<-c.closeDone
}

// terminateAsync claims termination synchronously (so later closes cannot
// override the close code) and performs the blocking Close frame write in the
// background.
func (c *Conn) terminateAsync(code int, reason string, readErr error) {
	c.closeOnce.Do(func() {
		c.closed.Store(true)
		c.setReadErr(readErr)
		c.cancel()
		go func() {
			defer close(c.closeDone)
			msg := gorilla.FormatCloseMessage(code, reason)
			_ = c.ws.WriteControl(gorilla.CloseMessage, msg, time.Now().Add(c.cfg.WriteTimeout))
			_ = c.ws.Close()
		}()
	})
}

func (c *Conn) setReadErr(err error) {
	c.errMu.Lock()
	c.readErr = err
	c.errMu.Unlock()
}

func (c *Conn) readError() error {
	c.errMu.Lock()
	err := c.readErr
	c.errMu.Unlock()
	if err != nil {
		return err
	}
	return fmt.Errorf("websocket: connection closed: %w", ErrClosed)
}

func (c *Conn) readPump() {
	for {
		if err := c.ws.SetReadDeadline(time.Now().Add(c.cfg.PongWait)); err != nil {
			c.handleReadError(err)
			return
		}
		messageType, data, err := c.ws.ReadMessage()
		if err != nil {
			c.handleReadError(err)
			return
		}
		var msgType MessageType
		switch messageType {
		case gorilla.TextMessage:
			msgType = Text
		case gorilla.BinaryMessage:
			msgType = Binary
		default:
			continue
		}
		select {
		case c.recv <- Message{Type: msgType, Data: data}:
		case <-c.ctx.Done():
			return
		}
	}
}

func (c *Conn) handleReadError(err error) {
	if errors.Is(err, gorilla.ErrReadLimit) {
		c.terminate(0, "", false, &CloseError{Code: CloseMessageTooBig, Text: "read limit exceeded"})
		return
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		c.terminate(CloseGoingAway, "heartbeat timeout", true, fmt.Errorf("websocket: heartbeat timeout: %w: %w", err, ErrClosed))
		return
	}
	var closeErr *gorilla.CloseError
	if errors.As(err, &closeErr) && closeErr.Code != gorilla.CloseAbnormalClosure {
		c.terminate(0, "", false, &CloseError{Code: closeErr.Code, Text: closeErr.Text})
		return
	}
	c.terminate(0, "", false, fmt.Errorf("websocket: read failed: %w: %w", err, ErrClosed))
}

func (c *Conn) writePump() {
	ticker := time.NewTicker(c.cfg.PingInterval)
	defer ticker.Stop()
	for {
		if c.closed.Load() {
			return
		}
		select {
		case <-c.ctx.Done():
			return
		case <-ticker.C:
			if c.closed.Load() {
				return
			}
			if err := c.ws.WriteControl(gorilla.PingMessage, nil, time.Now().Add(c.cfg.WriteTimeout)); err != nil {
				if errors.Is(err, gorilla.ErrCloseSent) {
					return
				}
				c.terminate(0, "", false, fmt.Errorf("websocket: ping failed: %w: %w", err, ErrClosed))
				return
			}
		case out := <-c.send:
			if c.closed.Load() {
				c.completePending()
				return
			}
			err := c.ws.SetWriteDeadline(time.Now().Add(c.cfg.WriteTimeout))
			if err == nil {
				err = c.ws.WriteMessage(out.messageType, out.data)
			}
			c.completePending()
			if err != nil {
				if errors.Is(err, gorilla.ErrCloseSent) {
					return
				}
				c.terminate(0, "", false, fmt.Errorf("websocket: write failed: %w: %w", err, ErrClosed))
				return
			}
		}
	}
}
