package websocket

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	gorilla "github.com/gorilla/websocket"

	"github.com/yekern/gin-simple-framework/routing"
	"github.com/yekern/gin-simple-framework/web"
)

func TestConn(t *testing.T) {
	t.Run("text binary send message copies and invalid type", func(t *testing.T) {
		hub, err := New(Config{Logger: discardLogger()})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		type result struct {
			first       Message
			firstErr    error
			second      Message
			secondErr   error
			sendErr     error
			binSendErr  error
			invalidType error
		}
		results := make(chan result, 1)
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(func(c *web.Context, conn *Conn) error {
				var res result
				res.first, res.firstErr = conn.Read()
				res.second, res.secondErr = conn.Read()

				payload := []byte("copy-me")
				res.sendErr = conn.SendMessage(Message{Type: Text, Data: payload})
				copy(payload, "MUTATED!!")

				res.invalidType = conn.SendMessage(Message{Type: MessageType(42), Data: []byte("x")})

				binaryCopy := []byte{9, 8, 7}
				res.binSendErr = conn.SendMessage(Message{Type: Binary, Data: binaryCopy})
				binaryCopy[0] = 0

				results <- res
				return nil
			}))
		})
		conn, _, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()
		if err := conn.WriteMessage(gorilla.TextMessage, []byte("hello")); err != nil {
			t.Fatalf("write text: %v", err)
		}
		if err := conn.WriteMessage(gorilla.BinaryMessage, []byte{1, 2, 3}); err != nil {
			t.Fatalf("write binary: %v", err)
		}

		if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatalf("set read deadline: %v", err)
		}
		mt, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read reply text: %v", err)
		}
		if mt != gorilla.TextMessage || string(data) != "copy-me" {
			t.Fatalf("reply 1 = (%d, %q), want text copy-me", mt, data)
		}
		mt, data, err = conn.ReadMessage()
		if err != nil {
			t.Fatalf("read reply binary: %v", err)
		}
		if mt != gorilla.BinaryMessage || string(data) != string([]byte{9, 8, 7}) {
			t.Fatalf("reply 2 = (%d, %v), want binary [9 8 7]", mt, data)
		}
		if closeErr := readCloseError(t, conn); closeErr.Code != CloseNormal {
			t.Fatalf("close code = %d, want 1000", closeErr.Code)
		}

		res := <-results
		if res.firstErr != nil || res.first.Type != Text || string(res.first.Data) != "hello" {
			t.Fatalf("first read = (%+v, %v)", res.first, res.firstErr)
		}
		if res.secondErr != nil || res.second.Type != Binary || string(res.second.Data) != string([]byte{1, 2, 3}) {
			t.Fatalf("second read = (%+v, %v)", res.second, res.secondErr)
		}
		if res.sendErr != nil || res.binSendErr != nil {
			t.Fatalf("send errors = (%v, %v)", res.sendErr, res.binSendErr)
		}
		if !errors.Is(res.invalidType, ErrInvalidMessageType) {
			t.Fatalf("invalid type error = %v, want ErrInvalidMessageType", res.invalidType)
		}
	})

	t.Run("send json encode error keeps connection", func(t *testing.T) {
		hub, err := New(Config{Logger: discardLogger()})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		results := make(chan error, 1)
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(func(c *web.Context, conn *Conn) error {
				encodeErr := conn.Send(make(chan int))
				if encodeErr != nil {
					if errors.Is(encodeErr, ErrClosed) {
						t.Errorf("encode error must not be ErrClosed: %v", encodeErr)
					}
				}
				results <- encodeErr
				return conn.Send(map[string]string{"ok": "yes"})
			}))
		})
		conn, _, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()
		if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatalf("set read deadline: %v", err)
		}
		_, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read reply: %v", err)
		}
		var payload map[string]string
		if err := json.Unmarshal(data, &payload); err != nil || payload["ok"] != "yes" {
			t.Fatalf("reply = %q, err=%v", data, err)
		}
		if closeErr := readCloseError(t, conn); closeErr.Code != CloseNormal {
			t.Fatalf("close code = %d, want 1000", closeErr.Code)
		}
		if encodeErr := <-results; encodeErr == nil {
			t.Fatal("expected JSON encode error")
		}
	})

	t.Run("read json decode error keeps connection", func(t *testing.T) {
		hub, err := New(Config{Logger: discardLogger()})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		type result struct {
			decodeErr error
			value     struct {
				Name string `json:"name"`
			}
			readErr error
		}
		results := make(chan result, 1)
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(func(c *web.Context, conn *Conn) error {
				var res result
				res.decodeErr = conn.ReadJSON(&res.value)
				res.readErr = conn.ReadJSON(&res.value)
				results <- res
				return conn.Send(map[string]string{"name": "reply"})
			}))
		})
		conn, _, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()
		if err := conn.WriteMessage(gorilla.TextMessage, []byte("not-json")); err != nil {
			t.Fatalf("write bad json: %v", err)
		}
		if err := conn.WriteMessage(gorilla.TextMessage, []byte(`{"name":"ok"}`)); err != nil {
			t.Fatalf("write good json: %v", err)
		}
		if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatalf("set read deadline: %v", err)
		}
		_, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read reply: %v", err)
		}
		var reply map[string]string
		if err := json.Unmarshal(data, &reply); err != nil || reply["name"] != "reply" {
			t.Fatalf("reply = %q, err=%v", data, err)
		}
		if closeErr := readCloseError(t, conn); closeErr.Code != CloseNormal {
			t.Fatalf("close code = %d, want 1000", closeErr.Code)
		}
		res := <-results
		if _, ok := res.decodeErr.(*json.SyntaxError); !ok {
			t.Fatalf("decode error = %T %v, want *json.SyntaxError", res.decodeErr, res.decodeErr)
		}
		if res.readErr != nil || res.value.Name != "ok" {
			t.Fatalf("second read = (%+v, %v)", res.value, res.readErr)
		}
	})

	t.Run("read limit closes with 1009", func(t *testing.T) {
		hub, err := New(Config{Logger: discardLogger(), ReadLimit: 16})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		results := make(chan error, 1)
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(func(c *web.Context, conn *Conn) error {
				_, err := conn.Read()
				results <- err
				return nil
			}))
		})
		conn, _, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()
		if err := conn.WriteMessage(gorilla.TextMessage, []byte(strings.Repeat("x", 32))); err != nil {
			t.Fatalf("write oversized: %v", err)
		}
		if closeErr := readCloseError(t, conn); closeErr.Code != CloseMessageTooBig {
			t.Fatalf("client close code = %d, want 1009", closeErr.Code)
		}
		readErr := <-results
		var closeErr *CloseError
		if !errors.As(readErr, &closeErr) || closeErr.Code != CloseMessageTooBig {
			t.Fatalf("Read error = %T %v, want *CloseError{Code:1009}", readErr, readErr)
		}
	})

	t.Run("peer close returns close error", func(t *testing.T) {
		hub, err := New(Config{Logger: discardLogger()})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		results := make(chan error, 1)
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(func(c *web.Context, conn *Conn) error {
				_, err := conn.Read()
				results <- err
				return nil
			}))
		})
		conn, _, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()
		if err := conn.WriteControl(gorilla.CloseMessage, gorilla.FormatCloseMessage(CloseNormal, "bye"), time.Now().Add(time.Second)); err != nil {
			t.Fatalf("write close: %v", err)
		}
		if closeErr := readCloseError(t, conn); closeErr.Code != CloseNormal {
			t.Fatalf("echo close code = %d, want 1000", closeErr.Code)
		}
		readErr := <-results
		var closeErr *CloseError
		if !errors.As(readErr, &closeErr) || closeErr.Code != CloseNormal || closeErr.Text != "bye" {
			t.Fatalf("Read error = %T %v, want *CloseError{1000, bye}", readErr, readErr)
		}
	})

	t.Run("abrupt disconnect wraps ErrClosed and cancels context", func(t *testing.T) {
		hub, err := New(Config{Logger: discardLogger()})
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
				<-conn.Done()
				results <- result{readErr: readErr, ctxErr: conn.Context().Err()}
				return nil
			}))
		})
		conn, _, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		_ = conn.UnderlyingConn().Close()

		res := <-results
		if !errors.Is(res.readErr, ErrClosed) {
			t.Fatalf("Read error = %T %v, want wrapped ErrClosed", res.readErr, res.readErr)
		}
		var closeErr *CloseError
		if errors.As(res.readErr, &closeErr) {
			t.Fatalf("abrupt disconnect must not be *CloseError: %v", closeErr)
		}
		if !errors.Is(res.ctxErr, context.Canceled) {
			t.Fatalf("context error = %v, want context.Canceled", res.ctxErr)
		}
	})

	t.Run("send queue full closes with 1013 and closed send returns ErrClosed", func(t *testing.T) {
		hub, err := New(Config{
			Logger:       discardLogger(),
			SendBuffer:   1,
			WriteTimeout: 5 * time.Second,
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		type result struct {
			fullErr    error
			closedSend error
			closedMsg  error
		}
		results := make(chan result, 1)
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(func(c *web.Context, conn *Conn) error {
				res := result{}
				big := strings.Repeat("x", 256*1024)
				for range 100 {
					sendErr := conn.Send(big)
					if errors.Is(sendErr, ErrSendQueueFull) {
						res.fullErr = sendErr
						break
					}
					if sendErr != nil {
						res.fullErr = sendErr
						results <- res
						return nil
					}
				}
				<-conn.Done()
				res.closedSend = conn.Send("after")
				res.closedMsg = conn.SendMessage(Message{Type: Text, Data: []byte("after")})
				results <- res
				return res.fullErr
			}))
		})
		conn, _, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()

		select {
		case res := <-results:
			if !errors.Is(res.fullErr, ErrSendQueueFull) {
				t.Fatalf("queue full error = %v, want ErrSendQueueFull", res.fullErr)
			}
			if !errors.Is(res.closedSend, ErrClosed) || !errors.Is(res.closedMsg, ErrClosed) {
				t.Fatalf("closed send errors = (%v, %v), want ErrClosed", res.closedSend, res.closedMsg)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for send queue full")
		}

		var closeErr *gorilla.CloseError
		for {
			if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatalf("set read deadline: %v", err)
			}
			_, _, err := conn.ReadMessage()
			if err == nil {
				continue
			}
			var ce *gorilla.CloseError
			if errors.As(err, &ce) {
				closeErr = ce
				break
			}
			t.Fatalf("expected close error 1013, got %v", err)
		}
		if closeErr.Code != CloseTryAgainLater {
			t.Fatalf("close code = %d, want 1013", closeErr.Code)
		}
	})

	t.Run("concurrent send send message and close", func(t *testing.T) {
		hub, err := New(Config{
			Logger:       discardLogger(),
			SendBuffer:   512,
			WriteTimeout: 3 * time.Second,
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		closeErrors := make(chan []error, 1)
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(func(c *web.Context, conn *Conn) error {
				var wg sync.WaitGroup
				for i := range 8 {
					wg.Add(1)
					go func(i int) {
						defer wg.Done()
						for j := range 20 {
							if j%2 == 0 {
								_ = conn.Send(map[string]int{"i": i, "j": j})
							} else {
								_ = conn.SendMessage(Message{Type: Text, Data: []byte(fmt.Sprintf("%d-%d", i, j))})
							}
						}
					}(i)
				}
				wg.Wait()
				errs := make([]error, 4)
				var closeWG sync.WaitGroup
				for i := range len(errs) {
					closeWG.Add(1)
					go func(i int) {
						defer closeWG.Done()
						errs[i] = conn.Close(CloseNormal, "bye")
					}(i)
				}
				closeWG.Wait()
				closeErrors <- errs
				return nil
			}))
		})
		conn, _, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()

		if err := conn.WriteMessage(gorilla.TextMessage, []byte("hello")); err != nil {
			t.Fatalf("write: %v", err)
		}
		var finalErr error
		for {
			if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatalf("set read deadline: %v", err)
			}
			_, _, err := conn.ReadMessage()
			if err == nil {
				continue
			}
			finalErr = err
			break
		}
		var closeErr *gorilla.CloseError
		if !errors.As(finalErr, &closeErr) || closeErr.Code != CloseNormal {
			t.Fatalf("final read error = %T %v, want close 1000", finalErr, finalErr)
		}
		for _, err := range <-closeErrors {
			if err != nil {
				t.Fatalf("concurrent Close error: %v", err)
			}
		}
	})

	t.Run("receive queue backpressure keeps messages in order", func(t *testing.T) {
		const total = recvQueueSize + 4
		hub, err := New(Config{Logger: discardLogger()})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		serverConns := make(chan *Conn, 1)
		startRead := make(chan struct{})
		results := make(chan []Message, 1)
		readErrs := make(chan error, 1)
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(func(c *web.Context, conn *Conn) error {
				serverConns <- conn
				<-startRead
				msgs := make([]Message, 0, total)
				for range total {
					msg, err := conn.Read()
					if err != nil {
						readErrs <- err
						return nil
					}
					msgs = append(msgs, msg)
				}
				results <- msgs
				return nil
			}))
		})
		client, _, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer client.Close()
		var serverConn *Conn
		select {
		case serverConn = <-serverConns:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for server conn")
		}

		for i := range total {
			if err := client.WriteMessage(gorilla.TextMessage, []byte(fmt.Sprintf("msg-%02d", i))); err != nil {
				t.Fatalf("write %d: %v", i, err)
			}
		}
		waitFor(t, "receive queue full", func() bool {
			return len(serverConn.recv) == recvQueueSize
		})
		time.Sleep(50 * time.Millisecond)
		if got := len(serverConn.recv); got != recvQueueSize {
			t.Fatalf("receive queue length = %d while paused, want %d", got, recvQueueSize)
		}
		close(startRead)

		select {
		case msgs := <-results:
			if len(msgs) != total {
				t.Fatalf("read %d messages, want %d", len(msgs), total)
			}
			for i, msg := range msgs {
				want := fmt.Sprintf("msg-%02d", i)
				if msg.Type != Text || string(msg.Data) != want {
					t.Fatalf("message %d = (%d, %q), want text %q", i, msg.Type, msg.Data, want)
				}
			}
		case err := <-readErrs:
			t.Fatalf("handler Read: %v", err)
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for handler reads")
		}
	})

	t.Run("read message data is owned by caller", func(t *testing.T) {
		hub, err := New(Config{Logger: discardLogger()})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		results := make(chan []byte, 1)
		readErrs := make(chan error, 1)
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(func(c *web.Context, conn *Conn) error {
				first, err := conn.Read()
				if err != nil {
					readErrs <- err
					return nil
				}
				firstData := first.Data
				if _, err := conn.Read(); err != nil {
					readErrs <- err
					return nil
				}
				results <- firstData
				return nil
			}))
		})
		client, _, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer client.Close()
		if err := client.WriteMessage(gorilla.TextMessage, []byte("first-message")); err != nil {
			t.Fatalf("write first: %v", err)
		}
		if err := client.WriteMessage(gorilla.TextMessage, []byte("second-message-with-different-length")); err != nil {
			t.Fatalf("write second: %v", err)
		}

		select {
		case data := <-results:
			if string(data) != "first-message" {
				t.Fatalf("first message data = %q after second read, want %q", data, "first-message")
			}
		case err := <-readErrs:
			t.Fatalf("handler Read: %v", err)
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for handler reads")
		}
	})
}
