package websocket

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	gorilla "github.com/gorilla/websocket"

	"github.com/yekern/gin-simple-framework/routing"
	"github.com/yekern/gin-simple-framework/web"
)

func TestHeartbeat(t *testing.T) {
	t.Run("pings at interval and pongs keep connection alive", func(t *testing.T) {
		hub, err := New(Config{
			Logger:       discardLogger(),
			PingInterval: 30 * time.Millisecond,
			PongWait:     300 * time.Millisecond,
			WriteTimeout: 2 * time.Second,
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		handlerResults := make(chan error, 1)
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(func(c *web.Context, conn *Conn) error {
				for {
					msg, err := conn.Read()
					if err != nil {
						handlerResults <- err
						return nil
					}
					if err := conn.SendMessage(msg); err != nil {
						handlerResults <- err
						return nil
					}
				}
			}))
		})
		conn, _, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()

		pings := make(chan struct{}, 16)
		conn.SetPingHandler(func(appData string) error {
			select {
			case pings <- struct{}{}:
			default:
			}
			return conn.WriteControl(gorilla.PongMessage, []byte(appData), time.Now().Add(time.Second))
		})
		messages := make(chan []byte, 4)
		readErrs := make(chan error, 1)
		go func() {
			for {
				_, data, err := conn.ReadMessage()
				if err != nil {
					readErrs <- err
					return
				}
				messages <- data
			}
		}()

		for range 2 {
			select {
			case <-pings:
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for ping")
			}
		}

		// Wait past PongWait; answered pings must keep the connection alive.
		time.Sleep(400 * time.Millisecond)

		if err := conn.WriteMessage(gorilla.TextMessage, []byte("alive")); err != nil {
			t.Fatalf("write alive: %v", err)
		}
		select {
		case data := <-messages:
			if string(data) != "alive" {
				t.Fatalf("echo = %q, want alive", data)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("connection did not survive past PongWait")
		}

		if err := conn.WriteControl(gorilla.CloseMessage, gorilla.FormatCloseMessage(CloseNormal, ""), time.Now().Add(time.Second)); err != nil {
			t.Fatalf("write close: %v", err)
		}
		select {
		case err := <-readErrs:
			var closeErr *gorilla.CloseError
			if !errors.As(err, &closeErr) || closeErr.Code != CloseNormal {
				t.Fatalf("client read error = %T %v, want close 1000", err, err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("client did not end after close")
		}
		handlerErr := <-handlerResults
		var closeErr *CloseError
		if !errors.As(handlerErr, &closeErr) || closeErr.Code != CloseNormal {
			t.Fatalf("handler read error = %T %v, want *CloseError{1000}", handlerErr, handlerErr)
		}
	})

	t.Run("data frames renew read deadline", func(t *testing.T) {
		hub, err := New(Config{
			Logger:       discardLogger(),
			PingInterval: 100 * time.Millisecond,
			PongWait:     120 * time.Millisecond,
			WriteTimeout: 2 * time.Second,
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		handlerResults := make(chan error, 1)
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(func(c *web.Context, conn *Conn) error {
				for range 4 {
					if _, err := conn.Read(); err != nil {
						handlerResults <- err
						return nil
					}
				}
				handlerResults <- nil
				return nil
			}))
		})
		conn, _, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()
		conn.SetPingHandler(func(string) error { return nil })

		// Total send span (4 * 60ms) exceeds PongWait (120ms); each data frame
		// must renew the read deadline.
		for range 4 {
			time.Sleep(60 * time.Millisecond)
			if err := conn.WriteMessage(gorilla.TextMessage, []byte("tick")); err != nil {
				t.Fatalf("write tick: %v", err)
			}
		}
		if closeErr := readCloseError(t, conn); closeErr.Code != CloseNormal {
			t.Fatalf("close code = %d, want 1000", closeErr.Code)
		}
		if err := <-handlerResults; err != nil {
			t.Fatalf("handler read error: %v", err)
		}
	})

	t.Run("heartbeat timeout closes with 1001 and cancels context", func(t *testing.T) {
		hub, err := New(Config{
			Logger:       discardLogger(),
			PingInterval: 20 * time.Millisecond,
			PongWait:     80 * time.Millisecond,
			WriteTimeout: 2 * time.Second,
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		type result struct {
			readErr error
			ctxErr  error
		}
		results := make(chan result, 1)
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(func(c *web.Context, conn *Conn) error {
				_, readErr := conn.Read()
				results <- result{readErr: readErr, ctxErr: conn.Context().Err()}
				return nil
			}))
		})
		conn, _, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()
		conn.SetPingHandler(func(string) error { return nil })

		var res result
		select {
		case res = <-results:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for heartbeat timeout")
		}
		if !errors.Is(res.readErr, ErrClosed) {
			t.Fatalf("Read error = %T %v, want wrapped ErrClosed", res.readErr, res.readErr)
		}
		var closeErr *CloseError
		if errors.As(res.readErr, &closeErr) {
			t.Fatalf("heartbeat timeout must not be *CloseError: %v", closeErr)
		}
		if !errors.Is(res.ctxErr, context.Canceled) {
			t.Fatalf("context error = %v, want context.Canceled", res.ctxErr)
		}

		if got := readCloseError(t, conn); got.Code != CloseGoingAway {
			t.Fatalf("client close code = %d, want 1001", got.Code)
		}
	})

	t.Run("write timeout closes connection", func(t *testing.T) {
		hub, err := New(Config{
			Logger:       discardLogger(),
			PingInterval: 10 * time.Second,
			PongWait:     30 * time.Second,
			WriteTimeout: 60 * time.Millisecond,
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		type result struct {
			sendErr error
			readErr error
			ctxErr  error
		}
		results := make(chan result, 1)
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(func(c *web.Context, conn *Conn) error {
				sendErr := conn.Send(strings.Repeat("x", 8*1024*1024))
				<-conn.Done()
				_, readErr := conn.Read()
				results <- result{sendErr: sendErr, readErr: readErr, ctxErr: conn.Context().Err()}
				return nil
			}))
		})
		conn, _, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()
		if tcp, ok := conn.UnderlyingConn().(*net.TCPConn); ok {
			if err := tcp.SetReadBuffer(1024); err != nil {
				t.Fatalf("set read buffer: %v", err)
			}
		}

		select {
		case res := <-results:
			if res.sendErr != nil {
				t.Fatalf("Send error = %v, want nil (queued)", res.sendErr)
			}
			if !errors.Is(res.readErr, ErrClosed) {
				t.Fatalf("Read error = %T %v, want wrapped ErrClosed", res.readErr, res.readErr)
			}
			if !errors.Is(res.ctxErr, context.Canceled) {
				t.Fatalf("context error = %v, want context.Canceled", res.ctxErr)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for write timeout")
		}
	})
}
