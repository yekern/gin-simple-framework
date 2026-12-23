package csrf

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yekern/gin-simple-framework/cookie"
	"github.com/yekern/gin-simple-framework/web"
)

var csrfTestKeys = []string{strings.Repeat("k", 32)}

func newSignedJar(t *testing.T, cfg cookie.Config) *cookie.Jar {
	t.Helper()
	cfg.Keys = csrfTestKeys
	jar, err := cookie.New(cfg)
	if err != nil {
		t.Fatalf("cookie.New: %v", err)
	}
	return jar
}

func TestOptions(t *testing.T) {
	jar := newSignedJar(t, cookie.Config{Path: "/app", Secure: true, SameSite: http.SameSiteStrictMode})

	t.Run("defaults", func(t *testing.T) {
		p, err := New(jar, Options{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		want := Options{
			Cookie:       "XSRF-TOKEN",
			Header:       "X-CSRF-TOKEN",
			CookieHeader: "X-XSRF-TOKEN",
			Field:        "_token",
			Lifetime:     2 * time.Hour,
		}
		if p.opts != want {
			t.Fatalf("normalized options = %+v, want %+v", p.opts, want)
		}
	})

	t.Run("custom options are kept", func(t *testing.T) {
		opts := Options{
			Cookie:       "MY-XSRF.TOKEN",
			Header:       "X-MY-CSRF",
			CookieHeader: "X-MY-SIGNED",
			Field:        "csrf_token",
			Lifetime:     30 * time.Minute,
		}
		p, err := New(jar, opts)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if p.opts != opts {
			t.Fatalf("normalized options = %+v, want %+v", p.opts, opts)
		}
	})

	t.Run("negative lifetime rejected", func(t *testing.T) {
		for _, lifetime := range []time.Duration{-time.Nanosecond, -time.Hour} {
			p, err := New(jar, Options{Lifetime: lifetime})
			if err == nil || p != nil {
				t.Fatalf("lifetime %v: got protector=%v err=%v, want error", lifetime, p, err)
			}
		}
	})

	t.Run("invalid names rejected", func(t *testing.T) {
		for _, name := range []string{"bad name", "bad;name", "bad=name", "bad\nname", "令牌", " "} {
			if p, err := New(jar, Options{Cookie: name}); err == nil || p != nil {
				t.Fatalf("cookie %q accepted", name)
			}
			if p, err := New(jar, Options{Header: name}); err == nil || p != nil {
				t.Fatalf("header %q accepted", name)
			}
			if p, err := New(jar, Options{CookieHeader: name}); err == nil || p != nil {
				t.Fatalf("cookie header %q accepted", name)
			}
		}
	})

	t.Run("blank form field rejected", func(t *testing.T) {
		for _, field := range []string{" ", "\t", "\n"} {
			if p, err := New(jar, Options{Field: field}); err == nil || p != nil {
				t.Fatalf("field %q accepted", field)
			}
		}
	})

	t.Run("nil jar rejected", func(t *testing.T) {
		if p, err := New(nil, Options{}); err == nil || p != nil {
			t.Fatalf("got protector=%v err=%v, want error", p, err)
		}
	})

	t.Run("jar without signing key rejected", func(t *testing.T) {
		unsigned, err := cookie.New(cookie.Config{})
		if err != nil {
			t.Fatalf("cookie.New: %v", err)
		}
		p, err := New(unsigned, Options{})
		if err == nil || p != nil {
			t.Fatalf("got protector=%v err=%v, want error", p, err)
		}
		if !errors.Is(err, cookie.ErrKeyMissing) {
			t.Fatalf("error = %v, want wrapping cookie.ErrKeyMissing", err)
		}
	})
}

func TestErrors(t *testing.T) {
	jar := newSignedJar(t, cookie.Config{})

	t.Run("option errors do not echo supplied values", func(t *testing.T) {
		secret := "SENSITIVE-CSRF-TOKEN;bad"
		for _, opts := range []Options{
			{Cookie: secret},
			{Header: secret},
			{CookieHeader: secret},
		} {
			_, err := New(jar, opts)
			if err == nil {
				t.Fatalf("opts %+v accepted", opts)
			}
			if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "SENSITIVE") {
				t.Fatalf("error leaks supplied value: %v", err)
			}
		}
	})

	t.Run("unsigned jar error does not leak signed data", func(t *testing.T) {
		unsigned, err := cookie.New(cookie.Config{})
		if err != nil {
			t.Fatalf("cookie.New: %v", err)
		}
		_, err = New(unsigned, Options{})
		if err == nil {
			t.Fatal("New succeeded without signing key")
		}
		msg := err.Error()
		for _, forbidden := range []string{"v1.", "XSRF-TOKEN=", "probe"} {
			if strings.Contains(msg, forbidden) {
				t.Fatalf("error contains %q: %v", forbidden, msg)
			}
		}
	})

	t.Run("issuance failure hides token and cookie", func(t *testing.T) {
		old := randomRead
		randomRead = func([]byte) (int, error) {
			return 0, errors.New("entropy source failed: SECRET-DETAIL")
		}
		t.Cleanup(func() { randomRead = old })

		p, err := New(jar, Options{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}

		w := httptest.NewRecorder()
		gin.SetMode(gin.TestMode)
		gc, _ := gin.CreateTestContext(w)
		gc.Request = httptest.NewRequest(http.MethodGet, "/", nil)
		c := &web.Context{Context: gc}
		_, issueErr := p.issue(c)
		if issueErr == nil {
			t.Fatal("issue succeeded, want error")
		}
		msg := issueErr.Error()
		for _, forbidden := range []string{"v1.", "XSRF-TOKEN="} {
			if strings.Contains(msg, forbidden) {
				t.Fatalf("issue error contains %q: %v", forbidden, msg)
			}
		}
		if got := w.Header().Values("Set-Cookie"); len(got) != 0 {
			t.Fatalf("issue failure wrote cookies: %v", got)
		}

		r := gin.New()
		r.Use(web.WrapMiddleware(p.Middleware()))
		var handlerCalls int
		r.GET("/test", web.Wrap(func(c *web.Context) (any, error) {
			handlerCalls++
			return nil, nil
		}))

		w = httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/test", nil))
		if handlerCalls != 0 {
			t.Fatalf("handler calls = %d, want 0", handlerCalls)
		}
		if got := w.Header().Values("Set-Cookie"); len(got) != 0 {
			t.Fatalf("failure response wrote cookies: %v", got)
		}
		body := w.Body.String()
		for _, forbidden := range []string{"SECRET-DETAIL", "entropy", "v1.", "XSRF-TOKEN"} {
			if strings.Contains(body, forbidden) {
				t.Fatalf("failure response contains %q: %s", forbidden, body)
			}
		}
		var envelope struct {
			Code int `json:"code"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
			t.Fatalf("decode failure envelope: %v", err)
		}
		if envelope.Code != 50000 {
			t.Fatalf("failure code = %d, want 50000", envelope.Code)
		}
	})
}
