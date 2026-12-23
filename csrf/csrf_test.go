package csrf

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/cookie"
	"github.com/yekern/gin-simple-framework/web"
)

func TestRotate(t *testing.T) {
	jar := newSignedJar(t, cookie.Config{
		Path:     "/app",
		Domain:   "example.com",
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	p, err := New(jar, Options{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	t.Run("replaces cookie and updates context before response", func(t *testing.T) {
		var before, after string
		r := newCSRFEngine(t, p, func(c *web.Context) (any, error) {
			before = Token(c)
			if err := p.Rotate(c); err != nil {
				return nil, err
			}
			after = Token(c)
			return map[string]string{"token": after}, nil
		})

		beforeReq := time.Now()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/test", nil))
		afterReq := time.Now()

		if before == "" || after == "" {
			t.Fatalf("tokens before=%q after=%q", before, after)
		}
		if before == after {
			t.Fatalf("token was not rotated: %q", before)
		}
		assertRawToken(t, before)
		assertRawToken(t, after)
		if code, _ := decodeCSRFEnvelope(t, w); code != 0 {
			t.Fatalf("code = %d, want 0", code)
		}
		if got := len(w.Header().Values("Set-Cookie")); got != 1 {
			t.Fatalf("Set-Cookie headers = %d, want 1", got)
		}
		ck := findCSRFCookie(w.Result().Cookies(), "XSRF-TOKEN")
		if ck == nil {
			t.Fatal("missing rotated XSRF-TOKEN cookie")
		}
		if ck.HttpOnly {
			t.Fatal("HttpOnly must be false")
		}
		if ck.Path != "/app" || ck.Domain != "example.com" || !ck.Secure ||
			ck.SameSite != http.SameSiteStrictMode {
			t.Fatalf("cookie attributes = %+v", ck)
		}
		if ck.MaxAge != 7200 {
			t.Fatalf("MaxAge = %d, want 7200", ck.MaxAge)
		}
		earliest := beforeReq.Add(defaultLifetime - time.Second)
		latest := afterReq.Add(defaultLifetime + time.Second)
		if ck.Expires.IsZero() || ck.Expires.Location() != time.UTC ||
			ck.Expires.Before(earliest) || ck.Expires.After(latest) {
			t.Fatalf("Expires %v outside [%v, %v]", ck.Expires, earliest, latest)
		}
		if got := verifySignedCookie(t, jar, "XSRF-TOKEN", ck.Value); got != after {
			t.Fatalf("rotated cookie token = %q, want %q", got, after)
		}

		oldReq := httptest.NewRequest(http.MethodPost, "/test", nil)
		oldReq.Header.Set("X-CSRF-TOKEN", before)
		oldReq.AddCookie(&http.Cookie{Name: "XSRF-TOKEN", Value: ck.Value})
		oldW, oldCalls, _ := serveProtectedRequest(t, p, oldReq)
		assertCSRFRejected(t, oldW, oldCalls, before, after, ck.Value)

		newReq := httptest.NewRequest(http.MethodPost, "/test", nil)
		newReq.Header.Set("X-CSRF-TOKEN", after)
		newReq.AddCookie(&http.Cookie{Name: "XSRF-TOKEN", Value: ck.Value})
		newW, newCalls, token := serveProtectedRequest(t, p, newReq)
		assertCSRFPassed(t, newW, newCalls, token, after)
	})

	t.Run("failure keeps old token and writes no cookie", func(t *testing.T) {
		oldToken := mustTestToken(t)
		oldCookie := signedTestCookieValue(t, jar, "XSRF-TOKEN", oldToken)
		oldRead := randomRead
		randomRead = func([]byte) (int, error) {
			return 0, errors.New("entropy unavailable")
		}
		t.Cleanup(func() { randomRead = oldRead })

		var before, after string
		var rotateErr error
		r := newCSRFEngine(t, p, func(c *web.Context) (any, error) {
			before = Token(c)
			rotateErr = p.Rotate(c)
			after = Token(c)
			return nil, nil
		})
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.AddCookie(&http.Cookie{Name: "XSRF-TOKEN", Value: oldCookie})
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if rotateErr == nil {
			t.Fatal("Rotate succeeded, want error")
		}
		if before != oldToken || after != oldToken {
			t.Fatalf("tokens before=%q after=%q, want %q", before, after, oldToken)
		}
		if strings.Contains(rotateErr.Error(), oldToken) || strings.Contains(rotateErr.Error(), oldCookie) {
			t.Fatalf("error leaks token or cookie: %v", rotateErr)
		}
		if got := w.Header().Values("Set-Cookie"); len(got) != 0 {
			t.Fatalf("failure wrote cookies: %v", got)
		}
	})

	t.Run("nil context returns error", func(t *testing.T) {
		if err := p.Rotate(nil); err == nil {
			t.Fatal("Rotate(nil) succeeded, want error")
		}
		if err := p.Rotate(&web.Context{}); err == nil {
			t.Fatal("Rotate(empty) succeeded, want error")
		}
	})

	t.Run("custom cookie name is rotated", func(t *testing.T) {
		custom, err := New(jar, Options{Cookie: "CUSTOM-XSRF"})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		var before, after string
		r := newCSRFEngine(t, custom, func(c *web.Context) (any, error) {
			before = Token(c)
			if err := custom.Rotate(c); err != nil {
				return nil, err
			}
			after = Token(c)
			return nil, nil
		})
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/test", nil))
		if before == after || after == "" {
			t.Fatalf("tokens before=%q after=%q", before, after)
		}
		if ck := findCSRFCookie(w.Result().Cookies(), "XSRF-TOKEN"); ck != nil {
			t.Fatalf("default cookie unexpectedly issued: %+v", ck)
		}
		if got := len(w.Header().Values("Set-Cookie")); got != 1 {
			t.Fatalf("Set-Cookie headers = %d, want 1", got)
		}
		ck := findCSRFCookie(w.Result().Cookies(), "CUSTOM-XSRF")
		if ck == nil {
			t.Fatal("missing rotated CUSTOM-XSRF cookie")
		}
		if got := verifySignedCookie(t, jar, "CUSTOM-XSRF", ck.Value); got != after {
			t.Fatalf("custom rotated cookie token = %q, want %q", got, after)
		}
	})
}
