package csrf

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yekern/gin-simple-framework/cookie"
	"github.com/yekern/gin-simple-framework/web"
)

func newCSRFEngine(t *testing.T, p *Protector, handler web.DataHandlerFunc) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(web.WrapMiddleware(p.Middleware()))
	r.Any("/test", web.Wrap(handler))
	return r
}

func findCSRFCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, ck := range cookies {
		if ck.Name == name {
			return ck
		}
	}
	return nil
}

func assertRawToken(t *testing.T, token string) {
	t.Helper()
	if len(token) != 43 {
		t.Fatalf("token length = %d, want 43", len(token))
	}
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		t.Fatalf("token is not base64 RawURL: %v", err)
	}
	if len(decoded) != tokenBytes {
		t.Fatalf("decoded token length = %d, want %d", len(decoded), tokenBytes)
	}
}

func verifySignedCookie(t *testing.T, jar *cookie.Jar, name, value string) string {
	t.Helper()
	gin.SetMode(gin.TestMode)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: name, Value: value})
	gc, _ := gin.CreateTestContext(httptest.NewRecorder())
	gc.Request = req
	token, err := jar.GetSigned(&web.Context{Context: gc}, name)
	if err != nil {
		t.Fatalf("GetSigned(%q): %v", name, err)
	}
	return token
}

func tamperCookieValue(value string) string {
	b := []byte(value)
	if b[len(b)-1] == 'A' {
		b[len(b)-1] = 'B'
	} else {
		b[len(b)-1] = 'A'
	}
	return string(b)
}

func TestIssue(t *testing.T) {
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

	safeMethods := []string{
		http.MethodGet,
		http.MethodHead,
		http.MethodOptions,
		http.MethodTrace,
	}

	t.Run("safe methods issue signed cookie", func(t *testing.T) {
		var captured string
		r := newCSRFEngine(t, p, func(c *web.Context) (any, error) {
			captured = Token(c)
			return nil, nil
		})

		for _, method := range safeMethods {
			t.Run(method, func(t *testing.T) {
				captured = ""
				before := time.Now()
				w := httptest.NewRecorder()
				r.ServeHTTP(w, httptest.NewRequest(method, "/test", nil))
				after := time.Now()

				token := captured
				assertRawToken(t, token)

				ck := findCSRFCookie(w.Result().Cookies(), "XSRF-TOKEN")
				if ck == nil {
					t.Fatal("missing XSRF-TOKEN cookie")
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
				earliest := before.Add(defaultLifetime - time.Second)
				latest := after.Add(defaultLifetime + time.Second)
				if ck.Expires.IsZero() || ck.Expires.Location() != time.UTC ||
					ck.Expires.Before(earliest) || ck.Expires.After(latest) {
					t.Fatalf("Expires %v outside [%v, %v]", ck.Expires, earliest, latest)
				}
				if got := verifySignedCookie(t, jar, "XSRF-TOKEN", ck.Value); got != token {
					t.Fatalf("signed cookie token = %q, want %q", got, token)
				}
			})
		}
	})

	t.Run("valid cookie is reused across safe methods", func(t *testing.T) {
		raw, err := generateToken()
		if err != nil {
			t.Fatalf("generateToken: %v", err)
		}
		signed, err := jar.Signed("XSRF-TOKEN", raw, defaultLifetime)
		if err != nil {
			t.Fatalf("jar.Signed: %v", err)
		}

		var captured string
		r := newCSRFEngine(t, p, func(c *web.Context) (any, error) {
			captured = Token(c)
			return nil, nil
		})

		for _, method := range safeMethods {
			t.Run(method, func(t *testing.T) {
				captured = ""
				req := httptest.NewRequest(method, "/test", nil)
				req.AddCookie(&http.Cookie{Name: "XSRF-TOKEN", Value: signed.Value})
				w := httptest.NewRecorder()
				r.ServeHTTP(w, req)

				if captured != raw {
					t.Fatalf("Token = %q, want %q", captured, raw)
				}
				if got := w.Result().Cookies(); len(got) != 0 {
					t.Fatalf("valid cookie was reissued: %v", got)
				}
			})
		}
	})

	t.Run("expired tampered or garbage cookie is reissued", func(t *testing.T) {
		oldToken, err := generateToken()
		if err != nil {
			t.Fatalf("generateToken: %v", err)
		}
		expiring, err := jar.Signed("XSRF-TOKEN", oldToken, time.Nanosecond)
		if err != nil {
			t.Fatalf("jar.Signed: %v", err)
		}
		valid, err := jar.Signed("XSRF-TOKEN", oldToken, defaultLifetime)
		if err != nil {
			t.Fatalf("jar.Signed: %v", err)
		}
		time.Sleep(5 * time.Millisecond)

		cases := []struct {
			name  string
			value string
		}{
			{name: "expired", value: expiring.Value},
			{name: "tampered", value: tamperCookieValue(valid.Value)},
			{name: "garbage", value: "not-a-signed-cookie"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var captured string
				r := newCSRFEngine(t, p, func(c *web.Context) (any, error) {
					captured = Token(c)
					return nil, nil
				})
				req := httptest.NewRequest(http.MethodGet, "/test", nil)
				req.AddCookie(&http.Cookie{Name: "XSRF-TOKEN", Value: tc.value})
				w := httptest.NewRecorder()
				r.ServeHTTP(w, req)

				if captured == "" || captured == oldToken {
					t.Fatalf("Token = %q, want a new token", captured)
				}
				assertRawToken(t, captured)
				ck := findCSRFCookie(w.Result().Cookies(), "XSRF-TOKEN")
				if ck == nil {
					t.Fatal("missing replacement XSRF-TOKEN cookie")
				}
				if ck.HttpOnly {
					t.Fatal("HttpOnly must be false")
				}
				if got := verifySignedCookie(t, jar, "XSRF-TOKEN", ck.Value); got != captured {
					t.Fatalf("replacement cookie token = %q, want %q", got, captured)
				}
			})
		}
	})

	t.Run("custom cookie name is issued", func(t *testing.T) {
		custom, err := New(jar, Options{Cookie: "MY-XSRF"})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		var captured string
		r := newCSRFEngine(t, custom, func(c *web.Context) (any, error) {
			captured = Token(c)
			return nil, nil
		})
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/test", nil))

		assertRawToken(t, captured)
		if ck := findCSRFCookie(w.Result().Cookies(), "XSRF-TOKEN"); ck != nil {
			t.Fatalf("default cookie unexpectedly issued: %+v", ck)
		}
		ck := findCSRFCookie(w.Result().Cookies(), "MY-XSRF")
		if ck == nil || ck.HttpOnly {
			t.Fatalf("custom cookie = %+v", ck)
		}
		if got := verifySignedCookie(t, jar, "MY-XSRF", ck.Value); got != captured {
			t.Fatalf("signed custom token = %q, want %q", got, captured)
		}
	})

	t.Run("token context read and unmounted empty", func(t *testing.T) {
		if got := Token(nil); got != "" {
			t.Fatalf("Token(nil) = %q", got)
		}

		gin.SetMode(gin.TestMode)
		gc, _ := gin.CreateTestContext(httptest.NewRecorder())
		c := &web.Context{Context: gc}
		if got := Token(c); got != "" {
			t.Fatalf("empty context Token = %q", got)
		}
		c.Set(tokenContextKey, "raw-token")
		if got := Token(c); got != "raw-token" {
			t.Fatalf("context Token = %q, want raw-token", got)
		}

		captured := "sentinel"
		r := gin.New()
		r.GET("/test", web.Wrap(func(c *web.Context) (any, error) {
			captured = Token(c)
			return nil, nil
		}))
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/test", nil))
		if captured != "" {
			t.Fatalf("unmounted Token = %q, want empty", captured)
		}
	})
}
