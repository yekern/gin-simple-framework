package websocket

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	gorilla "github.com/gorilla/websocket"

	"github.com/yekern/gin-simple-framework/routing"
	"github.com/yekern/gin-simple-framework/web"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}

func captureLogger(t *testing.T) (*slog.Logger, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return logger, &buf
}

func parseLogEntries(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var entries []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("decode log line %q: %v", line, err)
		}
		entries = append(entries, entry)
	}
	return entries
}

func newWSTestServer(t *testing.T, register func(*routing.Engine)) *httptest.Server {
	t.Helper()
	oldDefault := slog.Default()
	slog.SetDefault(discardLogger())
	t.Cleanup(func() { slog.SetDefault(oldDefault) })

	gin.SetMode(gin.TestMode)
	engine, err := routing.New(web.Config{Logger: discardLogger()})
	if err != nil {
		t.Fatalf("routing.New: %v", err)
	}
	register(engine)
	if err := engine.Build(); err != nil {
		t.Fatalf("engine.Build: %v", err)
	}
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)
	return srv
}

func wsURL(srv *httptest.Server, path string) string {
	return "ws" + strings.TrimPrefix(srv.URL, "http") + path
}

func dialWSTest(srv *httptest.Server, path string, header http.Header) (*gorilla.Conn, *http.Response, error) {
	dialer := gorilla.Dialer{HandshakeTimeout: 3 * time.Second}
	return dialer.Dial(wsURL(srv, path), header)
}

func readCloseError(t *testing.T, conn *gorilla.Conn) *gorilla.CloseError {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}
	_, _, err := conn.ReadMessage()
	var closeErr *gorilla.CloseError
	if !errors.As(err, &closeErr) {
		t.Fatalf("expected close error, got %v", err)
	}
	return closeErr
}

type upgradeResult struct {
	data any
	err  error
}

func TestUpgrade(t *testing.T) {
	t.Run("upgrade succeeds and handler returns nil nil", func(t *testing.T) {
		logger := discardLogger()
		hub, err := New(Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		wrapped := hub.Handler(func(c *web.Context, conn *Conn) error {
			return nil
		})
		results := make(chan upgradeResult, 1)
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", func(c *web.Context) (any, error) {
				data, err := wrapped(c)
				results <- upgradeResult{data: data, err: err}
				return data, err
			})
		})

		conn, resp, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()
		if resp.StatusCode != http.StatusSwitchingProtocols {
			t.Fatalf("status = %d, want 101", resp.StatusCode)
		}
		closeErr := readCloseError(t, conn)
		if closeErr.Code != CloseNormal {
			t.Fatalf("close code = %d, want 1000", closeErr.Code)
		}
		result := <-results
		if result.data != nil || result.err != nil {
			t.Fatalf("handler result = (%v, %v), want (nil, nil)", result.data, result.err)
		}
	})

	t.Run("nil handler errors before upgrade", func(t *testing.T) {
		hub, err := New(Config{Logger: discardLogger()})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(nil))
		})

		resp, err := http.Get(srv.URL + "/ws")
		if err != nil {
			t.Fatalf("GET: %v", err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		if resp.StatusCode == http.StatusSwitchingProtocols {
			t.Fatal("nil handler must not upgrade")
		}
		if got := resp.Header.Get("Content-Type"); !strings.Contains(got, "application/json") {
			t.Fatalf("Content-Type = %q, want JSON envelope", got)
		}
		var envelope struct {
			Code int    `json:"code"`
			Msg  string `json:"msg"`
		}
		if err := json.Unmarshal(body, &envelope); err != nil {
			t.Fatalf("decode envelope %q: %v", body, err)
		}
		if envelope.Code == 0 {
			t.Fatalf("expected failure envelope, got %s", body)
		}
	})

	t.Run("handshake failures are plaintext 4xx", func(t *testing.T) {
		hub, err := New(Config{Logger: discardLogger()})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		called := false
		handle := hub.Handler(func(c *web.Context, conn *Conn) error {
			called = true
			return nil
		})
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", handle)
			engine.POST("/ws", handle)
		})

		t.Run("missing upgrade headers", func(t *testing.T) {
			resp, err := http.Get(srv.URL + "/ws")
			if err != nil {
				t.Fatalf("GET: %v", err)
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", resp.StatusCode)
			}
			if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
				t.Fatalf("Content-Type = %q, want text/plain", ct)
			}
			if strings.HasPrefix(strings.TrimSpace(string(body)), "{") {
				t.Fatalf("handshake failure must not be a JSON envelope: %q", body)
			}
		})

		t.Run("non GET method", func(t *testing.T) {
			req, err := http.NewRequest(http.MethodPost, srv.URL+"/ws", nil)
			if err != nil {
				t.Fatalf("NewRequest: %v", err)
			}
			req.Header.Set("Connection", "Upgrade")
			req.Header.Set("Upgrade", "websocket")
			req.Header.Set("Sec-WebSocket-Version", "13")
			req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("POST: %v", err)
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want 405", resp.StatusCode)
			}
			if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
				t.Fatalf("Content-Type = %q, want text/plain", ct)
			}
			if strings.HasPrefix(strings.TrimSpace(string(body)), "{") {
				t.Fatalf("handshake failure must not be a JSON envelope: %q", body)
			}
		})

		t.Run("origin rejected", func(t *testing.T) {
			headers := http.Header{"Origin": {"http://evil.example"}}
			conn, resp, err := dialWSTest(srv, "/ws", headers)
			if err == nil {
				conn.Close()
				t.Fatal("expected origin rejection")
			}
			if resp == nil {
				t.Fatalf("expected HTTP response, got %v", err)
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", resp.StatusCode)
			}
			if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
				t.Fatalf("Content-Type = %q, want text/plain", ct)
			}
			if strings.HasPrefix(strings.TrimSpace(string(body)), "{") {
				t.Fatalf("origin rejection must not be a JSON envelope: %q", body)
			}
			if called {
				t.Fatal("handler must not run when origin is rejected")
			}
		})
	})

	t.Run("subprotocols negotiate matching value", func(t *testing.T) {
		hub, err := New(Config{
			Logger:       discardLogger(),
			Subprotocols: []string{"chat.v2", "chat.v1"},
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(func(c *web.Context, conn *Conn) error { return nil }))
		})
		conn, resp, err := dialWSTest(srv, "/ws", http.Header{"Sec-WebSocket-Protocol": {"chat.v1, chat.v2"}})
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()
		if resp.StatusCode != http.StatusSwitchingProtocols {
			t.Fatalf("status = %d, want 101", resp.StatusCode)
		}
		if got := resp.Header.Get("Sec-WebSocket-Protocol"); got != "chat.v2" {
			t.Fatalf("Sec-WebSocket-Protocol = %q, want %q", got, "chat.v2")
		}
		if got := conn.Subprotocol(); got != "chat.v2" {
			t.Fatalf("client subprotocol = %q, want %q", got, "chat.v2")
		}
		if closeErr := readCloseError(t, conn); closeErr.Code != CloseNormal {
			t.Fatalf("close code = %d, want 1000", closeErr.Code)
		}
	})

	t.Run("allowed origins accepted", func(t *testing.T) {
		hub, err := New(Config{
			Logger:         discardLogger(),
			AllowedOrigins: []string{"https://app.example"},
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(func(c *web.Context, conn *Conn) error { return nil }))
		})
		conn, resp, err := dialWSTest(srv, "/ws", http.Header{"Origin": {"https://app.example"}})
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()
		if resp.StatusCode != http.StatusSwitchingProtocols {
			t.Fatalf("status = %d, want 101", resp.StatusCode)
		}
		if closeErr := readCloseError(t, conn); closeErr.Code != CloseNormal {
			t.Fatalf("close code = %d, want 1000", closeErr.Code)
		}
	})

	t.Run("upstream auth failure does not upgrade", func(t *testing.T) {
		hub, err := New(Config{Logger: discardLogger()})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		called := false
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			group := engine.Group("/ws", gin.HandlerFunc(func(gc *gin.Context) {
				gc.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
					"code": 40100,
					"msg":  "unauthorized",
					"data": nil,
				})
			}))
			group.GET("/echo", hub.Handler(func(c *web.Context, conn *Conn) error {
				called = true
				return nil
			}))
		})

		conn, resp, err := dialWSTest(srv, "/ws/echo", nil)
		if err == nil {
			conn.Close()
			t.Fatal("expected dial failure")
		}
		if resp == nil {
			t.Fatalf("expected HTTP response, got %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", resp.StatusCode)
		}
		body, _ := io.ReadAll(resp.Body)
		if !strings.Contains(string(body), `"code":40100`) {
			t.Fatalf("expected JSON failure envelope, got %q", body)
		}
		if called {
			t.Fatal("handler must not run when upstream auth fails")
		}
	})
}

type broadcastCounter struct {
	calls *atomic.Int32
}

func (p broadcastCounter) MarshalJSON() ([]byte, error) {
	p.calls.Add(1)
	return []byte(`{"ok":true}`), nil
}

func waitFor(t *testing.T, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

type hubPeerServer struct {
	srv   *httptest.Server
	conns chan *Conn
}

func newHubPeerServer(t *testing.T, hub *Hub) *hubPeerServer {
	t.Helper()
	conns := make(chan *Conn, 16)
	srv := newWSTestServer(t, func(engine *routing.Engine) {
		engine.GET("/ws", hub.Handler(func(c *web.Context, conn *Conn) error {
			if room := c.Query("room"); room != "" {
				hub.Join(room, conn)
			}
			conns <- conn
			for {
				if _, err := conn.Read(); err != nil {
					return nil
				}
			}
		}))
	})
	return &hubPeerServer{srv: srv, conns: conns}
}

func (p *hubPeerServer) dial(t *testing.T, query string) (*gorilla.Conn, *Conn) {
	t.Helper()
	client, _, err := dialWSTest(p.srv, "/ws"+query, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	select {
	case serverConn := <-p.conns:
		return client, serverConn
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for server conn")
		return nil, nil
	}
}

func readWSMessage(t *testing.T, conn *gorilla.Conn) (int, []byte) {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}
	mt, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read message: %v", err)
	}
	return mt, data
}

func expectNoWSMessage(t *testing.T, conn *gorilla.Conn) {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}
	_, data, err := conn.ReadMessage()
	if err == nil {
		t.Fatalf("unexpected message: %q", data)
	}
	if ne, ok := err.(net.Error); !ok || !ne.Timeout() {
		t.Fatalf("read error = %v, want timeout", err)
	}
}

func TestHub(t *testing.T) {
	t.Run("join leave idempotent case sensitive and empty room", func(t *testing.T) {
		hub, err := New(Config{Logger: discardLogger()})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		peers := newHubPeerServer(t, hub)
		c1, s1 := peers.dial(t, "?room=Chat")
		_, s2 := peers.dial(t, "?room=Chat")

		if hub.Count("") != 2 || hub.Count("Chat") != 2 {
			t.Fatalf("initial counts = all:%d Chat:%d, want 2/2", hub.Count(""), hub.Count("Chat"))
		}
		hub.Join("Chat", s1)
		hub.Join("", s1)
		if hub.Count("Chat") != 2 || hub.Count("") != 2 {
			t.Fatalf("idempotent/empty join counts = all:%d Chat:%d, want 2/2", hub.Count(""), hub.Count("Chat"))
		}
		hub.Join("chat", s2)
		if hub.Count("chat") != 1 || hub.Count("Chat") != 2 {
			t.Fatalf("case sensitive counts = chat:%d Chat:%d, want 1/2", hub.Count("chat"), hub.Count("Chat"))
		}
		hub.Leave("Chat", s1)
		hub.Leave("Chat", s1)
		if hub.Count("Chat") != 1 {
			t.Fatalf("Chat count after leave = %d, want 1", hub.Count("Chat"))
		}

		if err := c1.Close(); err != nil {
			t.Fatalf("client close: %v", err)
		}
		waitFor(t, "closed connection removal", func() bool {
			return hub.Count("") == 1 && hub.Count("Chat") == 1
		})
		hub.Join("closed-room", s1)
		hub.Join("Chat", s1)
		if hub.Count("closed-room") != 0 || hub.Count("Chat") != 1 {
			t.Fatalf("closed conn join changed counts: closed-room:%d Chat:%d", hub.Count("closed-room"), hub.Count("Chat"))
		}
	})

	t.Run("room isolation and broadcast to all", func(t *testing.T) {
		hub, err := New(Config{Logger: discardLogger()})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		peers := newHubPeerServer(t, hub)
		ca, _ := peers.dial(t, "?room=a")
		cb, _ := peers.dial(t, "?room=b")
		cunjoined, _ := peers.dial(t, "")

		n, err := hub.Broadcast("a", map[string]string{"to": "a"})
		if err != nil || n != 1 {
			t.Fatalf("Broadcast(a) = (%d, %v), want (1, nil)", n, err)
		}
		if mt, data := readWSMessage(t, ca); mt != gorilla.TextMessage || string(data) != `{"to":"a"}` {
			t.Fatalf("room a client got (%d, %q), want text {\"to\":\"a\"}", mt, data)
		}
		expectNoWSMessage(t, cb)
		expectNoWSMessage(t, cunjoined)

		// A timed-out gorilla read leaves its connection unusable, so the
		// broadcast-all phase uses fresh connections on the same hub.
		for _, c := range []*gorilla.Conn{ca, cb, cunjoined} {
			if err := c.Close(); err != nil {
				t.Fatalf("client close: %v", err)
			}
		}
		waitFor(t, "all connections removed", func() bool { return hub.Count("") == 0 })

		ca2, _ := peers.dial(t, "?room=a")
		cb2, _ := peers.dial(t, "?room=b")
		cunjoined2, _ := peers.dial(t, "")
		n, err = hub.Broadcast("", map[string]string{"to": "all"})
		if err != nil || n != 3 {
			t.Fatalf("Broadcast(all) = (%d, %v), want (3, nil)", n, err)
		}
		for i, c := range []*gorilla.Conn{ca2, cb2, cunjoined2} {
			if mt, data := readWSMessage(t, c); mt != gorilla.TextMessage || string(data) != `{"to":"all"}` {
				t.Fatalf("all-broadcast client %d got (%d, %q), want text {\"to\":\"all\"}", i, mt, data)
			}
		}
	})

	t.Run("broadcast encodes once sends json and counts", func(t *testing.T) {
		hub, err := New(Config{Logger: discardLogger()})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		peers := newHubPeerServer(t, hub)
		c1, _ := peers.dial(t, "?room=news")
		c2, _ := peers.dial(t, "?room=news")

		var calls atomic.Int32
		n, err := hub.Broadcast("news", broadcastCounter{calls: &calls})
		if err != nil || n != 2 {
			t.Fatalf("Broadcast = (%d, %v), want (2, nil)", n, err)
		}
		if calls.Load() != 1 {
			t.Fatalf("payload encoded %d times, want 1", calls.Load())
		}
		for i, c := range []*gorilla.Conn{c1, c2} {
			mt, data := readWSMessage(t, c)
			if mt != gorilla.TextMessage || string(data) != `{"ok":true}` {
				t.Fatalf("client %d got (%d, %q), want text {}", i, mt, data)
			}
		}

		if n, err := hub.Broadcast("missing", map[string]string{"x": "y"}); n != 0 || err != nil {
			t.Fatalf("missing room Broadcast = (%d, %v), want (0, nil)", n, err)
		}

		if n, err := hub.Broadcast("", map[string]string{"all": "yes"}); n != 2 || err != nil {
			t.Fatalf("all Broadcast = (%d, %v), want (2, nil)", n, err)
		}
		for i, c := range []*gorilla.Conn{c1, c2} {
			mt, data := readWSMessage(t, c)
			var payload map[string]string
			if err := json.Unmarshal(data, &payload); err != nil || mt != gorilla.TextMessage || payload["all"] != "yes" {
				t.Fatalf("client %d all-message = (%d, %v, %q)", i, mt, err, data)
			}
		}
	})

	t.Run("broadcast encode error sends nothing", func(t *testing.T) {
		hub, err := New(Config{Logger: discardLogger()})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		peers := newHubPeerServer(t, hub)
		c1, _ := peers.dial(t, "?room=news")

		n, err := hub.Broadcast("news", make(chan int))
		if err == nil || n != 0 {
			t.Fatalf("encode error Broadcast = (%d, %v), want (0, error)", n, err)
		}
		if err := c1.SetReadDeadline(time.Now().Add(150 * time.Millisecond)); err != nil {
			t.Fatalf("set read deadline: %v", err)
		}
		_, _, readErr := c1.ReadMessage()
		var netErr net.Error
		if !errors.As(readErr, &netErr) || !netErr.Timeout() {
			t.Fatalf("expected no message and read timeout, got %v", readErr)
		}
	})

	t.Run("broadcast message text binary and copies", func(t *testing.T) {
		hub, err := New(Config{Logger: discardLogger()})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		peers := newHubPeerServer(t, hub)
		c1, _ := peers.dial(t, "?room=room")
		c2, _ := peers.dial(t, "?room=room")

		text := []byte("hi")
		n := hub.BroadcastMessage("room", Message{Type: Text, Data: text})
		text[0] = 'X'
		if n != 2 {
			t.Fatalf("BroadcastMessage text = %d, want 2", n)
		}
		for i, c := range []*gorilla.Conn{c1, c2} {
			mt, data := readWSMessage(t, c)
			if mt != gorilla.TextMessage || string(data) != "hi" {
				t.Fatalf("client %d text = (%d, %q), want text hi", i, mt, data)
			}
		}

		binary := []byte{1, 2, 3}
		n = hub.BroadcastMessage("room", Message{Type: Binary, Data: binary})
		binary[0] = 9
		if n != 2 {
			t.Fatalf("BroadcastMessage binary = %d, want 2", n)
		}
		for i, c := range []*gorilla.Conn{c1, c2} {
			mt, data := readWSMessage(t, c)
			if mt != gorilla.BinaryMessage || string(data) != string([]byte{1, 2, 3}) {
				t.Fatalf("client %d binary = (%d, %v), want binary [1 2 3]", i, mt, data)
			}
		}

		if n := hub.BroadcastMessage("room", Message{Type: MessageType(42)}); n != 0 {
			t.Fatalf("invalid type BroadcastMessage = %d, want 0", n)
		}
	})

	t.Run("auto cleanup removes rooms and registry", func(t *testing.T) {
		hub, err := New(Config{Logger: discardLogger()})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		peers := newHubPeerServer(t, hub)
		c1, _ := peers.dial(t, "?room=cleanup")
		if hub.Count("") != 1 || hub.Count("cleanup") != 1 {
			t.Fatalf("counts = all:%d cleanup:%d, want 1/1", hub.Count(""), hub.Count("cleanup"))
		}
		if err := c1.Close(); err != nil {
			t.Fatalf("client close: %v", err)
		}
		waitFor(t, "auto cleanup", func() bool {
			return hub.Count("") == 0 && hub.Count("cleanup") == 0
		})
	})

	t.Run("broadcast skips closed and slow connections", func(t *testing.T) {
		hub, err := New(Config{
			Logger:       discardLogger(),
			SendBuffer:   1,
			WriteTimeout: 5 * time.Second,
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		peers := newHubPeerServer(t, hub)
		c1, _ := peers.dial(t, "?room=room")
		c2, _ := peers.dial(t, "?room=room")

		// Closed connection: closed and unregistered connection is skipped.
		if err := c1.Close(); err != nil {
			t.Fatalf("client close: %v", err)
		}
		waitFor(t, "closed conn removal", func() bool {
			return hub.Count("room") == 1
		})
		n, err := hub.Broadcast("room", map[string]string{"x": "y"})
		if err != nil || n != 1 {
			t.Fatalf("broadcast after close = (%d, %v), want (1, nil)", n, err)
		}
		if mt, data := readWSMessage(t, c2); mt != gorilla.TextMessage || string(data) != `{"x":"y"}` {
			t.Fatalf("remaining client got (%d, %q)", mt, data)
		}

		// Slow client: c2 drains synchronously each round while s3 does not
		// read, so only s3's capacity-1 send queue can fill and be skipped.
		_, s3 := peers.dial(t, "?room=room")
		big := strings.Repeat("x", 256*1024)
		skipped := false
		for range 100 {
			n, err := hub.Broadcast("room", big)
			if err != nil {
				t.Fatalf("broadcast slow: %v", err)
			}
			if n < 2 {
				skipped = true
				break
			}
			if mt, data := readWSMessage(t, c2); mt != gorilla.TextMessage || len(data) == 0 {
				t.Fatalf("fast client got (%d, %d bytes), want text payload", mt, len(data))
			}
		}
		if !skipped {
			t.Fatal("expected slow connection to be skipped")
		}
		waitFor(t, "slow connection removal", func() bool {
			return hub.Count("room") == 1
		})
		select {
		case <-s3.Done():
		case <-time.After(2 * time.Second):
			t.Fatal("slow connection was not closed")
		}
		_ = c2.Close()
	})

	t.Run("hub close waits bounded by write timeout", func(t *testing.T) {
		const writeTimeout = 200 * time.Millisecond
		hub, err := New(Config{
			Logger:       discardLogger(),
			SendBuffer:   1,
			WriteTimeout: writeTimeout,
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		peers := newHubPeerServer(t, hub)
		client, _ := peers.dial(t, "?room=slow")
		if tcp, ok := client.UnderlyingConn().(*net.TCPConn); ok {
			if err := tcp.SetReadBuffer(1024); err != nil {
				t.Fatalf("set read buffer: %v", err)
			}
		}
		if n, err := hub.Broadcast("slow", strings.Repeat("x", 4*1024*1024)); err != nil || n != 1 {
			t.Fatalf("prime slow broadcast = (%d, %v), want (1, nil)", n, err)
		}

		start := time.Now()
		if err := hub.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		elapsed := time.Since(start)
		if elapsed < writeTimeout/2 {
			t.Fatalf("Close returned after %v, expected it to wait for the pending write (timeout %v)", elapsed, writeTimeout)
		}
		if elapsed > 3*writeTimeout {
			t.Fatalf("Close took %v, expected a bound near WriteTimeout %v", elapsed, writeTimeout)
		}
		_ = client.Close()
	})

	t.Run("hub close closes all with 1001 and rejects new requests", func(t *testing.T) {
		hub, err := New(Config{Logger: discardLogger()})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		errCh := make(chan error, 4)
		connsCh := make(chan *Conn, 4)
		wrapped := hub.Handler(func(c *web.Context, conn *Conn) error {
			connsCh <- conn
			for {
				if _, err := conn.Read(); err != nil {
					return nil
				}
			}
		})
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", func(c *web.Context) (any, error) {
				data, err := wrapped(c)
				if err != nil {
					errCh <- err
				}
				return data, err
			})
		})
		c1, _, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial c1: %v", err)
		}
		defer c1.Close()
		c2, _, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial c2: %v", err)
		}
		defer c2.Close()
		<-connsCh
		<-connsCh
		if hub.Count("") != 2 {
			t.Fatalf("Count before Close = %d, want 2", hub.Count(""))
		}

		if err := hub.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if hub.Count("") != 0 {
			t.Fatalf("Count after Close = %d, want 0", hub.Count(""))
		}
		if n, err := hub.Broadcast("", "x"); n != 0 || !errors.Is(err, ErrClosed) {
			t.Fatalf("Broadcast after Close = (%d, %v), want (0, ErrClosed)", n, err)
		}
		if n := hub.BroadcastMessage("", Message{Type: Text, Data: []byte("x")}); n != 0 {
			t.Fatalf("BroadcastMessage after Close = %d, want 0", n)
		}
		if err := hub.Close(); err != nil {
			t.Fatalf("second Close: %v", err)
		}

		for i, c := range []*gorilla.Conn{c1, c2} {
			closeErr := readCloseError(t, c)
			if closeErr.Code != CloseGoingAway {
				t.Fatalf("client %d close code = %d, want 1001", i, closeErr.Code)
			}
		}

		resp, err := http.Get(srv.URL + "/ws")
		if err != nil {
			t.Fatalf("GET after Close: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusSwitchingProtocols {
			t.Fatal("closed hub must not upgrade new requests")
		}
		if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "application/json") {
			t.Fatalf("Content-Type = %q, want JSON error envelope", ct)
		}
		select {
		case err := <-errCh:
			if !errors.Is(err, ErrClosed) {
				t.Fatalf("new request error = %v, want ErrClosed", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("new request did not return ErrClosed")
		}
	})

	t.Run("concurrent join leave broadcast and close", func(t *testing.T) {
		hub, err := New(Config{
			Logger:       discardLogger(),
			SendBuffer:   512,
			WriteTimeout: 2 * time.Second,
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		peers := newHubPeerServer(t, hub)
		clients := make([]*gorilla.Conn, 4)
		serverConns := make([]*Conn, 4)
		readerDone := make(chan struct{}, 4)
		for i := range clients {
			clients[i], serverConns[i] = peers.dial(t, "?room=room")
			go func(c *gorilla.Conn) {
				defer func() { readerDone <- struct{}{} }()
				for {
					if _, _, err := c.ReadMessage(); err != nil {
						return
					}
				}
			}(clients[i])
		}

		start := make(chan struct{})
		ready := make(chan struct{}, 8)
		var wg sync.WaitGroup
		for i := range 8 {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				ready <- struct{}{}
				for j := range 200 {
					conn := serverConns[i%len(serverConns)]
					hub.Join("room", conn)
					hub.Count("room")
					if j%5 == 0 {
						hub.Leave("room", conn)
					}
					if j%10 == 0 {
						if i%2 == 0 {
							_, _ = hub.Broadcast("room", map[string]int{"i": i, "j": j})
						} else {
							_ = hub.BroadcastMessage("room", Message{Type: Text, Data: []byte("x")})
						}
					}
				}
			}(i)
		}
		closeStart := make(chan struct{})
		go func() {
			for range 8 {
				<-ready
			}
			close(closeStart)
		}()
		closeErrs := make(chan error, 2)
		for range 2 {
			go func() {
				<-closeStart
				closeErrs <- hub.Close()
			}()
		}
		close(start)
		wg.Wait()
		for range 2 {
			if err := <-closeErrs; err != nil {
				t.Fatalf("concurrent Close: %v", err)
			}
		}
		waitFor(t, "readers to exit", func() bool { return len(readerDone) == len(clients) })
		if hub.Count("") != 0 || hub.Count("room") != 0 {
			t.Fatalf("counts after concurrent close = all:%d room:%d, want 0/0", hub.Count(""), hub.Count("room"))
		}
	})
}

func TestHubCloseWaitsHandlers(t *testing.T) {
	t.Run("Close waits for blocked handler to return", func(t *testing.T) {
		hub, err := New(Config{Logger: discardLogger(), ShutdownTimeout: time.Second})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		started := make(chan struct{})
		release := make(chan struct{})
		var releaseOnce sync.Once
		releaseHandler := func() { releaseOnce.Do(func() { close(release) }) }
		t.Cleanup(releaseHandler)
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(func(*web.Context, *Conn) error {
				close(started)
				<-release
				return nil
			}))
		})
		client, _, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer client.Close()
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("handler did not start")
		}

		closeDone := make(chan error, 1)
		go func() { closeDone <- hub.Close() }()
		select {
		case err := <-closeDone:
			t.Fatalf("Close returned before handler released: %v", err)
		case <-time.After(50 * time.Millisecond):
		}
		releaseHandler()
		select {
		case err := <-closeDone:
			if err != nil {
				t.Fatalf("Close: %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("Close did not return after handler released")
		}
		if hub.Count("") != 0 {
			t.Fatalf("Count after Close = %d, want 0", hub.Count(""))
		}
		if err := hub.Close(); err != nil {
			t.Fatalf("second Close: %v", err)
		}
	})

	t.Run("Close times out when handler ignores connection context", func(t *testing.T) {
		logger, buf := captureLogger(t)
		hub, err := New(Config{Logger: logger, ShutdownTimeout: 50 * time.Millisecond})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		started := make(chan struct{})
		handlerDone := make(chan struct{})
		block := make(chan struct{})
		var blockOnce sync.Once
		releaseBlock := func() { blockOnce.Do(func() { close(block) }) }
		t.Cleanup(releaseBlock)
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(func(*web.Context, *Conn) error {
				close(started)
				defer close(handlerDone)
				<-block
				return nil
			}))
		})
		client, _, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer client.Close()
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("handler did not start")
		}

		start := time.Now()
		closeDone := make(chan error, 1)
		go func() { closeDone <- hub.Close() }()
		select {
		case err := <-closeDone:
			if err != nil {
				t.Fatalf("Close: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Close did not return after ShutdownTimeout")
		}
		if elapsed := time.Since(start); elapsed < 40*time.Millisecond || elapsed > time.Second {
			t.Fatalf("Close took %s, want about 50ms ShutdownTimeout", elapsed)
		}
		var sawTimeout bool
		for _, entry := range parseLogEntries(t, buf) {
			if entry["level"] == "WARN" && entry["component"] == "websocket" &&
				entry["msg"] == "handler shutdown timed out" {
				sawTimeout = true
			}
		}
		if !sawTimeout {
			t.Fatalf("missing handler shutdown timeout warn log: %s", buf.String())
		}
		if err := hub.Close(); err != nil {
			t.Fatalf("second Close after timeout: %v", err)
		}
		releaseBlock()
		select {
		case <-handlerDone:
		case <-time.After(time.Second):
			t.Fatal("handler did not exit after release")
		}
	})
}
