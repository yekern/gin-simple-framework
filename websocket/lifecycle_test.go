package websocket

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	gorilla "github.com/gorilla/websocket"

	"github.com/yekern/gin-simple-framework/routing"
	"github.com/yekern/gin-simple-framework/web"
)

func TestLifecycle(t *testing.T) {
	t.Run("nil return closes with 1000", func(t *testing.T) {
		hub, err := New(Config{Logger: discardLogger()})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(func(c *web.Context, conn *Conn) error {
				return nil
			}))
		})
		conn, _, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()
		closeErr := readCloseError(t, conn)
		if closeErr.Code != CloseNormal {
			t.Fatalf("close code = %d, want 1000", closeErr.Code)
		}
	})

	t.Run("error logs and closes with 1011", func(t *testing.T) {
		logger, buf := captureLogger(t)
		hub, err := New(Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(func(c *web.Context, conn *Conn) error {
				return errors.New("handler failure")
			}))
		})
		conn, _, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()
		if closeErr := readCloseError(t, conn); closeErr.Code != CloseInternalError {
			t.Fatalf("close code = %d, want 1011", closeErr.Code)
		}

		entries := parseLogEntries(t, buf)
		found := false
		for _, entry := range entries {
			if entry["component"] == "websocket" && entry["msg"] == "handler failed" {
				found = true
				if entry["error"] == nil {
					t.Fatalf("handler failure log missing error attr: %v", entry)
				}
			}
		}
		if !found {
			t.Fatalf("expected component=websocket handler failure log entry, got %v", entries)
		}
	})

	t.Run("panic logs and closes with 1011", func(t *testing.T) {
		logger, buf := captureLogger(t)
		hub, err := New(Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(func(c *web.Context, conn *Conn) error {
				panic("boom")
			}))
		})
		conn, _, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()
		if closeErr := readCloseError(t, conn); closeErr.Code != CloseInternalError {
			t.Fatalf("close code = %d, want 1011", closeErr.Code)
		}

		entries := parseLogEntries(t, buf)
		found := false
		for _, entry := range entries {
			if entry["component"] == "websocket" && entry["stack"] != "" {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected component=websocket panic log with stack, got %v", entries)
		}
	})

	t.Run("connection context cancels and request context follows", func(t *testing.T) {
		hub, err := New(Config{Logger: discardLogger()})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		type ctxKey struct{}
		type state struct {
			sameContext bool
			valueOK     bool
			beforeErr   error
			closeErr    error
			connErr     error
			reqErr      error
			remoteAddr  string
		}
		results := make(chan state, 1)
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			group := engine.Group("/ws", func(gc *gin.Context) {
				gc.Request = gc.Request.WithContext(
					context.WithValue(gc.Request.Context(), ctxKey{}, "req-123"),
				)
			})
			group.GET("/echo", hub.Handler(func(c *web.Context, conn *Conn) error {
				reqCtx := c.Request.Context()
				st := state{
					sameContext: reqCtx == conn.Context(),
					valueOK:     reqCtx.Value(ctxKey{}) == "req-123",
					beforeErr:   reqCtx.Err(),
					closeErr:    conn.Close(CloseNormal, "bye"),
					remoteAddr:  conn.RemoteAddr(),
				}
				<-reqCtx.Done()
				<-conn.Done()
				st.reqErr = reqCtx.Err()
				st.connErr = conn.Context().Err()
				results <- st
				return nil
			}))
		})
		conn, _, err := dialWSTest(srv, "/ws/echo", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()
		if closeErr := readCloseError(t, conn); closeErr.Code != CloseNormal || closeErr.Text != "bye" {
			t.Fatalf("close = (%d, %q), want (1000, %q)", closeErr.Code, closeErr.Text, "bye")
		}
		st := <-results
		if !st.sameContext {
			t.Fatal("c.Request.Context() should be the connection context")
		}
		if !st.valueOK {
			t.Fatal("connection context should keep handshake request values")
		}
		if st.beforeErr != nil {
			t.Fatalf("context canceled before close: %v", st.beforeErr)
		}
		if st.closeErr != nil {
			t.Fatalf("Close: %v", st.closeErr)
		}
		if !errors.Is(st.reqErr, context.Canceled) || !errors.Is(st.connErr, context.Canceled) {
			t.Fatalf("contexts not canceled: req=%v conn=%v", st.reqErr, st.connErr)
		}
		if st.remoteAddr == "" {
			t.Fatal("RemoteAddr should be non-empty")
		}
	})

	t.Run("close validates code and reason and is idempotent", func(t *testing.T) {
		hub, err := New(Config{Logger: discardLogger()})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		type closeResult struct {
			invalidCode error
			longReason  error
			badUTF8     error
			valid       error
			again       error
		}
		results := make(chan closeResult, 1)
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(func(c *web.Context, conn *Conn) error {
				res := closeResult{
					invalidCode: conn.Close(1005, ""),
					longReason:  conn.Close(CloseNormal, strings.Repeat("a", 124)),
					badUTF8:     conn.Close(CloseNormal, string([]byte{0xff})),
					valid:       conn.Close(CloseNormal, "bye"),
					again:       conn.Close(CloseNormal, "again"),
				}
				results <- res
				return nil
			}))
		})
		conn, _, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()
		closeErr := readCloseError(t, conn)
		if closeErr.Code != CloseNormal || closeErr.Text != "bye" {
			t.Fatalf("close = (%d, %q), want (1000, %q)", closeErr.Code, closeErr.Text, "bye")
		}
		res := <-results
		if !errors.Is(res.invalidCode, ErrInvalidCloseCode) {
			t.Fatalf("1005 error = %v, want ErrInvalidCloseCode", res.invalidCode)
		}
		if !errors.Is(res.longReason, ErrInvalidCloseReason) {
			t.Fatalf("long reason error = %v, want ErrInvalidCloseReason", res.longReason)
		}
		if !errors.Is(res.badUTF8, ErrInvalidCloseReason) {
			t.Fatalf("bad UTF-8 error = %v, want ErrInvalidCloseReason", res.badUTF8)
		}
		if res.valid != nil || res.again != nil {
			t.Fatalf("valid/idempotent close errors = (%v, %v), want nil", res.valid, res.again)
		}
	})

	t.Run("close with 1013 sends 1013", func(t *testing.T) {
		hub, err := New(Config{Logger: discardLogger()})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		results := make(chan error, 1)
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(func(c *web.Context, conn *Conn) error {
				results <- conn.Close(CloseTryAgainLater, "")
				return nil
			}))
		})
		conn, _, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()
		closeErr := readCloseError(t, conn)
		if closeErr.Code != CloseTryAgainLater {
			t.Fatalf("close code = %d, want 1013", closeErr.Code)
		}
		if err := <-results; err != nil {
			t.Fatalf("Close(1013): %v", err)
		}
	})

	t.Run("close waits for pending write bounded by write timeout", func(t *testing.T) {
		const (
			writeTimeout = 500 * time.Millisecond
			clientDelay  = 100 * time.Millisecond
		)
		hub, err := New(Config{
			Logger:       discardLogger(),
			SendBuffer:   1,
			WriteTimeout: writeTimeout,
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		type result struct {
			sendErr  error
			closeErr error
			elapsed  time.Duration
		}
		results := make(chan result, 1)
		ready := make(chan struct{})
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(func(c *web.Context, conn *Conn) error {
				sendErr := conn.Send(strings.Repeat("x", 4*1024*1024))
				close(ready)
				if sendErr != nil {
					results <- result{sendErr: sendErr}
					return nil
				}
				start := time.Now()
				closeErr := conn.Close(CloseNormal, "")
				results <- result{closeErr: closeErr, elapsed: time.Since(start)}
				return nil
			}))
		})
		client, _, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer client.Close()
		if tcp, ok := client.UnderlyingConn().(*net.TCPConn); ok {
			if err := tcp.SetReadBuffer(1024); err != nil {
				t.Fatalf("set read buffer: %v", err)
			}
		}
		select {
		case <-ready:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for server send")
		}
		time.Sleep(clientDelay)

		var dataMessages int
		var closeErr *gorilla.CloseError
		for {
			if err := client.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatalf("set read deadline: %v", err)
			}
			mt, _, err := client.ReadMessage()
			if err == nil {
				if mt == gorilla.TextMessage {
					dataMessages++
				}
				continue
			}
			var ce *gorilla.CloseError
			if errors.As(err, &ce) {
				closeErr = ce
				break
			}
			t.Fatalf("client read error = %v, want close 1000", err)
		}
		if closeErr.Code != CloseNormal {
			t.Fatalf("close code = %d, want 1000", closeErr.Code)
		}
		if dataMessages != 1 {
			t.Fatalf("received %d data messages, want 1", dataMessages)
		}
		res := <-results
		if res.sendErr != nil || res.closeErr != nil {
			t.Fatalf("Send/Close errors = (%v, %v), want nil", res.sendErr, res.closeErr)
		}
		if res.elapsed < clientDelay/2 {
			t.Fatalf("Close returned after %v, expected it to wait for the pending write", res.elapsed)
		}
		if res.elapsed > 3*writeTimeout {
			t.Fatalf("Close took %v, expected a bound near WriteTimeout %v", res.elapsed, writeTimeout)
		}
	})

	t.Run("close frame already sent wins over handler error", func(t *testing.T) {
		hub, err := New(Config{Logger: discardLogger()})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(func(c *web.Context, conn *Conn) error {
				if err := conn.Close(CloseNormal, "first"); err != nil {
					return err
				}
				return errors.New("after close")
			}))
		})
		conn, _, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()
		if closeErr := readCloseError(t, conn); closeErr.Code != CloseNormal {
			t.Fatalf("close code = %d, want 1000", closeErr.Code)
		}
	})

	t.Run("close code and reason validation table", func(t *testing.T) {
		valid := []int{1000, 1001, 1002, 1003, 1007, 1008, 1009, 1010, 1011, 1013, 3000, 4999}
		for _, code := range valid {
			if err := validateClose(code, "ok"); err != nil {
				t.Fatalf("code %d should be valid: %v", code, err)
			}
		}
		invalid := []int{0, 999, 1004, 1005, 1006, 1012, 1014, 2999, 5000}
		for _, code := range invalid {
			if err := validateClose(code, "ok"); !errors.Is(err, ErrInvalidCloseCode) {
				t.Fatalf("code %d error = %v, want ErrInvalidCloseCode", code, err)
			}
		}
		if err := validateClose(CloseNormal, strings.Repeat("a", 123)); err != nil {
			t.Fatalf("123-byte reason should be valid: %v", err)
		}
		if err := validateClose(CloseNormal, strings.Repeat("a", 124)); !errors.Is(err, ErrInvalidCloseReason) {
			t.Fatalf("124-byte reason error = %v, want ErrInvalidCloseReason", err)
		}
		if err := validateClose(CloseNormal, string([]byte{0xff})); !errors.Is(err, ErrInvalidCloseReason) {
			t.Fatalf("invalid UTF-8 reason error = %v, want ErrInvalidCloseReason", err)
		}
	})
}
