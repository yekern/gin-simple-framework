package cookie

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yekern/gin-simple-framework/web"
)

func withFixedNow(t *testing.T, at time.Time) {
	t.Helper()
	old := now
	now = func() time.Time { return at }
	t.Cleanup(func() { now = old })
}

func TestBuilders(t *testing.T) {
	fixed := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	withFixedNow(t, fixed)

	jar, err := New(Config{
		Path:     "/app",
		Domain:   "example.com",
		Secure:   true,
		HttpOnly: false,
		SameSite: http.SameSiteStrictMode,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	t.Run("plain rounds up and sets expires", func(t *testing.T) {
		ck := jar.Plain("theme", "dark", 1500*time.Millisecond)
		if ck.Name != "theme" || ck.Value != "dark" {
			t.Fatalf("unexpected name/value: %+v", ck)
		}
		if ck.MaxAge != 2 {
			t.Fatalf("MaxAge = %d, want 2", ck.MaxAge)
		}
		wantExpires := fixed.Add(2 * time.Second).UTC()
		if !ck.Expires.Equal(wantExpires) || ck.Expires.Location() != time.UTC {
			t.Fatalf("Expires = %v, want %v UTC", ck.Expires, wantExpires)
		}
		if ck.Path != "/app" || ck.Domain != "example.com" || !ck.Secure || ck.HttpOnly ||
			ck.SameSite != http.SameSiteStrictMode {
			t.Fatalf("defaults not inherited: %+v", ck)
		}
	})

	t.Run("plain minimum one second", func(t *testing.T) {
		ck := jar.Plain("k", "v", time.Nanosecond)
		if ck.MaxAge != 1 {
			t.Fatalf("MaxAge = %d, want 1", ck.MaxAge)
		}
		want := fixed.Add(time.Second).UTC()
		if !ck.Expires.Equal(want) {
			t.Fatalf("Expires = %v, want %v", ck.Expires, want)
		}
	})

	t.Run("plain session lifetime", func(t *testing.T) {
		for _, lifetime := range []time.Duration{0, -time.Second} {
			ck := jar.Plain("k", "v", lifetime)
			if ck.MaxAge != 0 || !ck.Expires.IsZero() {
				t.Fatalf("lifetime %v: MaxAge=%d Expires=%v", lifetime, ck.MaxAge, ck.Expires)
			}
		}
	})

	t.Run("session", func(t *testing.T) {
		ck := jar.Session("k", "v")
		if ck.MaxAge != 0 || !ck.Expires.IsZero() {
			t.Fatalf("MaxAge=%d Expires=%v", ck.MaxAge, ck.Expires)
		}
		if ck.Path != "/app" || ck.Domain != "example.com" || !ck.Secure || ck.HttpOnly ||
			ck.SameSite != http.SameSiteStrictMode {
			t.Fatalf("defaults not inherited: %+v", ck)
		}
	})

	t.Run("forever", func(t *testing.T) {
		ck := jar.Forever("consent", "accepted")
		wantMaxAge := int(MaxLifetime / time.Second)
		if ck.MaxAge != wantMaxAge {
			t.Fatalf("MaxAge = %d, want %d", ck.MaxAge, wantMaxAge)
		}
		wantExpires := fixed.Add(MaxLifetime).UTC()
		if !ck.Expires.Equal(wantExpires) || ck.Expires.Location() != time.UTC {
			t.Fatalf("Expires = %v, want %v UTC", ck.Expires, wantExpires)
		}
	})

	t.Run("forget", func(t *testing.T) {
		ck := jar.Forget("theme")
		if ck.Name != "theme" || ck.Value != "" {
			t.Fatalf("unexpected name/value: %+v", ck)
		}
		if ck.MaxAge != -1 {
			t.Fatalf("MaxAge = %d, want -1", ck.MaxAge)
		}
		if !ck.Expires.Before(fixed) || ck.Expires.Location() != time.UTC {
			t.Fatalf("Expires = %v, want past UTC", ck.Expires)
		}
		if ck.Path != "/app" || ck.Domain != "example.com" || !ck.Secure || ck.HttpOnly ||
			ck.SameSite != http.SameSiteStrictMode {
			t.Fatalf("defaults not inherited: %+v", ck)
		}
	})

	t.Run("returned cookie is independently mutable", func(t *testing.T) {
		ck := jar.Plain("theme", "dark", time.Hour)
		ck.Path = "/custom"
		ck.Domain = "other.example"
		ck.HttpOnly = true
		ck.Secure = false
		ck.SameSite = http.SameSiteLaxMode
		ck.MaxAge = 99
		ck.Expires = time.Time{}

		next := jar.Plain("theme", "dark", time.Hour)
		if next.Path != "/app" || next.Domain != "example.com" || next.HttpOnly ||
			!next.Secure || next.SameSite != http.SameSiteStrictMode ||
			next.MaxAge != 3600 || next.Expires.IsZero() {
			t.Fatalf("mutation leaked into next cookie: %+v", next)
		}
	})
}

func newTestContext(w http.ResponseWriter, req *http.Request) *web.Context {
	gin.SetMode(gin.TestMode)
	gc, _ := gin.CreateTestContext(w)
	gc.Request = req
	return &web.Context{Context: gc}
}

func parseSetCookies(t *testing.T, w *httptest.ResponseRecorder) []*http.Cookie {
	t.Helper()
	res := &http.Response{Header: w.Header()}
	return res.Cookies()
}

func cookieByName(t *testing.T, cookies []*http.Cookie, name string) *http.Cookie {
	t.Helper()
	for _, ck := range cookies {
		if ck.Name == name {
			return ck
		}
	}
	t.Fatalf("cookie %q not found in %v", name, cookies)
	return nil
}

func TestPlain(t *testing.T) {
	jar, err := New(DefaultConfig())
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	t.Run("set writes set-cookie header", func(t *testing.T) {
		w := httptest.NewRecorder()
		c := newTestContext(w, httptest.NewRequest(http.MethodGet, "/", nil))

		jar.Set(c, jar.Plain("theme", "dark", time.Hour))

		ck := cookieByName(t, parseSetCookies(t, w), "theme")
		if ck.Value != "dark" || ck.Path != "/" || !ck.HttpOnly ||
			ck.SameSite != http.SameSiteLaxMode || ck.MaxAge != 3600 || ck.Expires.IsZero() {
			t.Fatalf("unexpected set cookie: %+v", ck)
		}
	})

	t.Run("get reads request cookie", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.AddCookie(&http.Cookie{Name: "theme", Value: "dark"})
		c := newTestContext(httptest.NewRecorder(), req)

		got, err := jar.Get(c, "theme")
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if got != "dark" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("missing cookie returns http.ErrNoCookie", func(t *testing.T) {
		c := newTestContext(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		if _, err := jar.Get(c, "missing"); !errors.Is(err, http.ErrNoCookie) {
			t.Fatalf("got %v, want http.ErrNoCookie", err)
		}
	})

	t.Run("delete sends expired cookie", func(t *testing.T) {
		w := httptest.NewRecorder()
		c := newTestContext(w, httptest.NewRequest(http.MethodGet, "/", nil))

		jar.Delete(c, "theme")

		raw := strings.Join(w.Header().Values("Set-Cookie"), "\n")
		if !strings.Contains(raw, "theme=") || !strings.Contains(raw, "Max-Age=0") {
			t.Fatalf("unexpected Set-Cookie: %q", raw)
		}
		ck := cookieByName(t, parseSetCookies(t, w), "theme")
		if !ck.Expires.Before(time.Now()) {
			t.Fatalf("Expires should be in the past: %v", ck.Expires)
		}
		if ck.Path != "/" || !ck.HttpOnly {
			t.Fatalf("unexpected deleted cookie attributes: %+v", ck)
		}
	})

	t.Run("set then get in same request reads old value", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.AddCookie(&http.Cookie{Name: "theme", Value: "light"})
		w := httptest.NewRecorder()
		c := newTestContext(w, req)

		if got, err := jar.Get(c, "theme"); err != nil || got != "light" {
			t.Fatalf("initial Get = %q, %v", got, err)
		}
		jar.Set(c, jar.Plain("theme", "dark", time.Hour))
		if got, err := jar.Get(c, "theme"); err != nil || got != "light" {
			t.Fatalf("Get after Set = %q, %v; want old request value", got, err)
		}
		ck := cookieByName(t, parseSetCookies(t, w), "theme")
		if ck.Value != "dark" {
			t.Fatalf("response cookie value = %q", ck.Value)
		}
	})

	t.Run("custom path and domain forget override", func(t *testing.T) {
		w := httptest.NewRecorder()
		c := newTestContext(w, httptest.NewRequest(http.MethodGet, "/", nil))

		old := jar.Forget("refresh_token")
		old.Path = "/api"
		old.Domain = "example.com"
		jar.Set(c, old)

		ck := cookieByName(t, parseSetCookies(t, w), "refresh_token")
		if ck.Path != "/api" || ck.Domain != "example.com" || ck.MaxAge != -1 {
			t.Fatalf("unexpected cookie: %+v", ck)
		}
	})
}
