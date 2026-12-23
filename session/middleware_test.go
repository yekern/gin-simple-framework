package session

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yekern/gin-simple-framework/cookie"
	"github.com/yekern/gin-simple-framework/web"
)

type probeStore struct {
	inner *MemoryStore

	loadCalls   int
	saveCalls   int
	deleteCalls int

	lastSaveID      string
	lastSavePayload []byte
	lastSaveTTL     time.Duration
	lastDeleteID    string

	loadErr   error
	saveErr   error
	deleteErr error
}

func newProbeStore() *probeStore {
	return &probeStore{inner: NewMemoryStore()}
}

func (s *probeStore) Load(ctx context.Context, id string) ([]byte, bool, error) {
	s.loadCalls++
	if s.loadErr != nil {
		return nil, false, s.loadErr
	}
	return s.inner.Load(ctx, id)
}

func (s *probeStore) Save(ctx context.Context, id string, payload []byte, ttl time.Duration) error {
	s.saveCalls++
	s.lastSaveID = id
	s.lastSavePayload = append([]byte(nil), payload...)
	s.lastSaveTTL = ttl
	if s.saveErr != nil {
		return s.saveErr
	}
	return s.inner.Save(ctx, id, payload, ttl)
}

func (s *probeStore) Delete(ctx context.Context, id string) error {
	s.deleteCalls++
	s.lastDeleteID = id
	if s.deleteErr != nil {
		return s.deleteErr
	}
	return s.inner.Delete(ctx, id)
}

func middlewareTestConfig() Config {
	cfg := validTestConfig()
	cfg.Lifetime = 30 * time.Minute
	return cfg
}

func newTestEngine(t *testing.T, mgr *Manager, handler web.DataHandlerFunc) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(web.WrapMiddleware(mgr.Middleware()))
	r.GET("/test", web.Wrap(handler))
	return r
}

func serveRequest(t *testing.T, r http.Handler, cookieName, cookieValue string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	if cookieName != "" {
		req.AddCookie(&http.Cookie{Name: cookieName, Value: cookieValue})
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func mustGenerateID(t *testing.T) string {
	t.Helper()
	id, err := generateID()
	if err != nil {
		t.Fatalf("generateID: %v", err)
	}
	return id
}

func seedStoredSession(t *testing.T, store *MemoryStore, id string, data map[string]any) {
	t.Helper()
	raw, err := newSession(id, data, nil).encode()
	if err != nil {
		t.Fatalf("encode seed: %v", err)
	}
	if err := store.Save(context.Background(), id, raw, time.Hour); err != nil {
		t.Fatalf("seed store: %v", err)
	}
}

func findCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, ck := range cookies {
		if ck.Name == name {
			return ck
		}
	}
	return nil
}

func silenceSlog(t *testing.T) {
	t.Helper()
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
}

func TestMiddleware(t *testing.T) {
	t.Run("new session writes cookie before handler and is not saved", func(t *testing.T) {
		store := newProbeStore()
		jar, err := cookie.New(cookie.Config{
			Path:     "/app",
			Domain:   "example.com",
			Secure:   true,
			HttpOnly: false,
			SameSite: http.SameSiteStrictMode,
		})
		if err != nil {
			t.Fatalf("cookie.New: %v", err)
		}
		cfg := middlewareTestConfig()
		cfg.Cookie = "my_sess"
		mgr, err := New(store, jar, cfg, nil)
		if err != nil {
			t.Fatalf("New: %v", err)
		}

		var handlerID string
		var sawHeader bool
		var handlerCalls int
		before := time.Now()
		r := newTestEngine(t, mgr, func(c *web.Context) (any, error) {
			handlerCalls++
			s := From(c)
			if s == nil {
				return nil, errors.New("session missing")
			}
			handlerID = s.ID()
			sawHeader = len(c.Writer.Header().Values("Set-Cookie")) > 0
			return map[string]string{"id": s.ID()}, nil
		})
		w := serveRequest(t, r, "", "")
		after := time.Now()

		if handlerCalls != 1 {
			t.Fatalf("handler calls = %d", handlerCalls)
		}
		if !sawHeader {
			t.Fatal("session cookie was not written before handler")
		}
		if !validID(handlerID) {
			t.Fatalf("generated ID %q is invalid", handlerID)
		}
		if store.loadCalls != 0 || store.saveCalls != 0 {
			t.Fatalf("untouched new session touched store: load=%d save=%d", store.loadCalls, store.saveCalls)
		}

		ck := findCookie(w.Result().Cookies(), "my_sess")
		if ck == nil {
			t.Fatal("missing session cookie")
		}
		if ck.Value != handlerID {
			t.Fatalf("cookie value %q != session id %q", ck.Value, handlerID)
		}
		if !ck.HttpOnly {
			t.Fatal("HttpOnly must be forced true")
		}
		if ck.Path != "/app" || ck.Domain != "example.com" || !ck.Secure ||
			ck.SameSite != http.SameSiteStrictMode {
			t.Fatalf("cookie attributes = %+v", ck)
		}
		if ck.MaxAge != 1800 {
			t.Fatalf("MaxAge = %d, want 1800", ck.MaxAge)
		}
		if ck.Expires.IsZero() {
			t.Fatal("missing Expires")
		}
		earliest := before.Add(30 * time.Minute).Add(-time.Second)
		latest := after.Add(30 * time.Minute).Add(time.Second)
		if ck.Expires.Before(earliest) || ck.Expires.After(latest) {
			t.Fatalf("Expires %v outside [%v, %v]", ck.Expires, earliest, latest)
		}
	})

	t.Run("existing session loads and refreshes ttl", func(t *testing.T) {
		store := newProbeStore()
		cfg := middlewareTestConfig()
		mgr, err := New(store, testJar(t), cfg, nil)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		id := mustGenerateID(t)
		seedStoredSession(t, store.inner, id, map[string]any{"name": "alice"})

		var handlerCalled bool
		var sawHeader bool
		r := newTestEngine(t, mgr, func(c *web.Context) (any, error) {
			handlerCalled = true
			sawHeader = len(c.Writer.Header().Values("Set-Cookie")) > 0
			if s := From(c); s != nil && s.ID() != id {
				return nil, errors.New("unexpected session id")
			}
			name, ok := Value[string](From(c), "name")
			if !ok {
				return nil, errors.New("missing name")
			}
			return map[string]string{"name": name}, nil
		})
		w := serveRequest(t, r, "session", id)

		if !handlerCalled {
			t.Fatal("handler not called")
		}
		if !sawHeader {
			t.Fatal("existing session cookie was not refreshed before handler")
		}
		if store.loadCalls != 1 || store.saveCalls != 1 {
			t.Fatalf("store calls: load=%d save=%d", store.loadCalls, store.saveCalls)
		}
		if store.lastSaveID != id || store.lastSaveTTL != cfg.Lifetime {
			t.Fatalf("save args id=%q ttl=%v", store.lastSaveID, store.lastSaveTTL)
		}
		loaded, err := decodeSession(id, store.lastSavePayload, nil)
		if err != nil {
			t.Fatalf("decode saved payload: %v", err)
		}
		if name, ok := Value[string](loaded, "name"); !ok || name != "alice" {
			t.Fatalf("saved data name=%q ok=%v", name, ok)
		}

		ck := findCookie(w.Result().Cookies(), "session")
		if ck == nil || ck.Value != id {
			t.Fatalf("refreshed cookie = %+v", ck)
		}
	})

	t.Run("invalid cookie id regenerates", func(t *testing.T) {
		for _, forged := range []string{"forged", strings.Repeat("!", sessionIDLength)} {
			store := newProbeStore()
			mgr, err := New(store, testJar(t), middlewareTestConfig(), nil)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			var handlerID string
			r := newTestEngine(t, mgr, func(c *web.Context) (any, error) {
				handlerID = From(c).ID()
				return nil, nil
			})
			w := serveRequest(t, r, "session", forged)

			if store.loadCalls != 0 || store.saveCalls != 0 {
				t.Fatalf("forged %q: store calls load=%d save=%d", forged, store.loadCalls, store.saveCalls)
			}
			if handlerID == forged || !validID(handlerID) {
				t.Fatalf("forged %q: handler id %q", forged, handlerID)
			}
			ck := findCookie(w.Result().Cookies(), "session")
			if ck == nil || ck.Value != handlerID {
				t.Fatalf("forged %q: cookie = %+v", forged, ck)
			}
		}
	})

	t.Run("valid but missing id regenerates", func(t *testing.T) {
		store := newProbeStore()
		mgr, err := New(store, testJar(t), middlewareTestConfig(), nil)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		oldID := mustGenerateID(t)
		var handlerID string
		r := newTestEngine(t, mgr, func(c *web.Context) (any, error) {
			handlerID = From(c).ID()
			return nil, nil
		})
		w := serveRequest(t, r, "session", oldID)

		if store.loadCalls != 1 || store.saveCalls != 0 {
			t.Fatalf("store calls load=%d save=%d", store.loadCalls, store.saveCalls)
		}
		if handlerID == oldID || !validID(handlerID) {
			t.Fatalf("handler id %q should replace %q", handlerID, oldID)
		}
		ck := findCookie(w.Result().Cookies(), "session")
		if ck == nil || ck.Value != handlerID {
			t.Fatalf("cookie = %+v", ck)
		}
	})

	t.Run("modified new session is saved and roundtrips", func(t *testing.T) {
		store := newProbeStore()
		cfg := middlewareTestConfig()
		mgr, err := New(store, testJar(t), cfg, nil)
		if err != nil {
			t.Fatalf("New: %v", err)
		}

		var firstID string
		r := newTestEngine(t, mgr, func(c *web.Context) (any, error) {
			s := From(c)
			firstID = s.ID()
			if err := s.Put("user", "bob"); err != nil {
				return nil, err
			}
			return nil, nil
		})
		w := serveRequest(t, r, "", "")
		if store.saveCalls != 1 {
			t.Fatalf("save calls = %d", store.saveCalls)
		}
		if store.lastSaveID != firstID || store.lastSaveTTL != cfg.Lifetime {
			t.Fatalf("save args id=%q ttl=%v", store.lastSaveID, store.lastSaveTTL)
		}
		saved, err := decodeSession(firstID, store.lastSavePayload, nil)
		if err != nil {
			t.Fatalf("decode saved: %v", err)
		}
		if user, ok := Value[string](saved, "user"); !ok || user != "bob" {
			t.Fatalf("saved user=%q ok=%v", user, ok)
		}
		ck := findCookie(w.Result().Cookies(), "session")
		if ck == nil || ck.Value != firstID {
			t.Fatalf("cookie = %+v", ck)
		}

		var secondUser string
		r2 := newTestEngine(t, mgr, func(c *web.Context) (any, error) {
			user, ok := Value[string](From(c), "user")
			if !ok {
				return nil, errors.New("missing user")
			}
			secondUser = user
			return nil, nil
		})
		serveRequest(t, r2, "session", ck.Value)
		if secondUser != "bob" {
			t.Fatalf("second request user = %q", secondUser)
		}
		if store.loadCalls != 1 || store.saveCalls != 2 {
			t.Fatalf("store calls load=%d save=%d", store.loadCalls, store.saveCalls)
		}
		if store.lastSaveID != ck.Value || store.lastSaveTTL != cfg.Lifetime {
			t.Fatalf("refresh save args id=%q ttl=%v", store.lastSaveID, store.lastSaveTTL)
		}
	})

	t.Run("load error aborts before handler", func(t *testing.T) {
		silenceSlog(t)
		store := newProbeStore()
		store.loadErr = errors.New("db unavailable")
		mgr, err := New(store, testJar(t), middlewareTestConfig(), nil)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		id := mustGenerateID(t)
		handlerCalled := false
		r := newTestEngine(t, mgr, func(c *web.Context) (any, error) {
			handlerCalled = true
			return "ok", nil
		})
		w := serveRequest(t, r, "session", id)

		if handlerCalled {
			t.Fatal("handler should not run after load failure")
		}
		body := w.Body.String()
		if !strings.Contains(body, `"code":50000`) || !strings.Contains(body, `"msg":"系统内部错误"`) {
			t.Fatalf("unexpected failure body: %s", body)
		}
		if store.saveCalls != 0 {
			t.Fatalf("save calls = %d", store.saveCalls)
		}
		if len(w.Header().Values("Set-Cookie")) != 0 {
			t.Fatalf("unexpected Set-Cookie on load failure: %v", w.Header().Values("Set-Cookie"))
		}
	})

	t.Run("corrupt payload aborts before handler", func(t *testing.T) {
		silenceSlog(t)
		store := newProbeStore()
		mgr, err := New(store, testJar(t), middlewareTestConfig(), nil)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		id := mustGenerateID(t)
		if err := store.inner.Save(context.Background(), id, []byte("{"), time.Hour); err != nil {
			t.Fatalf("seed corrupt payload: %v", err)
		}
		handlerCalled := false
		r := newTestEngine(t, mgr, func(c *web.Context) (any, error) {
			handlerCalled = true
			return "ok", nil
		})
		w := serveRequest(t, r, "session", id)

		if handlerCalled {
			t.Fatal("handler should not run after decode failure")
		}
		if !strings.Contains(w.Body.String(), `"code":50000`) {
			t.Fatalf("unexpected failure body: %s", w.Body.String())
		}
		if store.saveCalls != 0 {
			t.Fatalf("save calls = %d", store.saveCalls)
		}
	})

	t.Run("save error logs component and keeps response", func(t *testing.T) {
		store := newProbeStore()
		store.saveErr = errors.New("disk full")
		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, nil))
		mgr, err := New(store, testJar(t), middlewareTestConfig(), logger)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r := newTestEngine(t, mgr, func(c *web.Context) (any, error) {
			if err := From(c).Put("x", 1); err != nil {
				return nil, err
			}
			c.String(http.StatusCreated, "raw response")
			return nil, nil
		})
		w := serveRequest(t, r, "", "")

		if w.Code != http.StatusCreated || w.Body.String() != "raw response" {
			t.Fatalf("response changed: code=%d body=%q", w.Code, w.Body.String())
		}
		if store.saveCalls != 1 {
			t.Fatalf("save calls = %d", store.saveCalls)
		}
		logged := buf.String()
		if !strings.Contains(logged, `"component":"session"`) || !strings.Contains(logged, "disk full") {
			t.Fatalf("save error not logged with component: %s", logged)
		}
		if ck := findCookie(w.Result().Cookies(), "session"); ck == nil {
			t.Fatal("session cookie should still be written")
		}
	})

	t.Run("from without middleware returns nil", func(t *testing.T) {
		gin.SetMode(gin.TestMode)
		var got *Session
		r := gin.New()
		r.GET("/test", web.Wrap(func(c *web.Context) (any, error) {
			got = From(c)
			return "ok", nil
		}))
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if got != nil {
			t.Fatalf("From without middleware = %+v", got)
		}
		if From(nil) != nil {
			t.Fatal("From(nil) should be nil")
		}
	})
}
