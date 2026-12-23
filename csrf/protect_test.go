package csrf

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/cookie"
	"github.com/yekern/gin-simple-framework/web"
)

func mustTestToken(t *testing.T) string {
	t.Helper()
	token, err := generateToken()
	if err != nil {
		t.Fatalf("generateToken: %v", err)
	}
	return token
}

func signedTestCookieValue(t *testing.T, jar *cookie.Jar, cookieName, token string) string {
	t.Helper()
	ck, err := jar.Signed(cookieName, token, defaultLifetime)
	if err != nil {
		t.Fatalf("jar.Signed(%q): %v", cookieName, err)
	}
	return ck.Value
}

func serveProtectedRequest(t *testing.T, p *Protector, req *http.Request) (*httptest.ResponseRecorder, int, string) {
	t.Helper()
	var calls int
	var token string
	r := newCSRFEngine(t, p, func(c *web.Context) (any, error) {
		calls++
		token = Token(c)
		return nil, nil
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w, calls, token
}

func decodeCSRFEnvelope(t *testing.T, w *httptest.ResponseRecorder) (int, string) {
	t.Helper()
	var envelope struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode envelope %q: %v", w.Body.String(), err)
	}
	return envelope.Code, envelope.Msg
}

func assertCSRFRejected(t *testing.T, w *httptest.ResponseRecorder, calls int, secrets ...string) {
	t.Helper()
	if calls != 0 {
		t.Fatalf("handler calls = %d, want 0", calls)
	}
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if got := w.Header().Get("X-CSRF-Error"); got != "token-mismatch" {
		t.Fatalf("X-CSRF-Error = %q, want token-mismatch", got)
	}
	if got := w.Header().Values("Set-Cookie"); len(got) != 0 {
		t.Fatalf("rejection wrote cookies: %v", got)
	}
	body := w.Body.String()
	for _, secret := range secrets {
		if secret != "" && strings.Contains(body, secret) {
			t.Fatalf("response leaks %q: %s", secret, body)
		}
	}
	code, msg := decodeCSRFEnvelope(t, w)
	if code != 40300 {
		t.Fatalf("code = %d, want 40300", code)
	}
	if msg != "CSRF token 校验失败" {
		t.Fatalf("msg = %q, want CSRF token 校验失败", msg)
	}
}

func assertCSRFPassed(t *testing.T, w *httptest.ResponseRecorder, calls int, token, wantToken string) {
	t.Helper()
	if calls != 1 {
		t.Fatalf("handler calls = %d, want 1", calls)
	}
	if token != wantToken {
		t.Fatalf("Token(c) = %q, want %q", token, wantToken)
	}
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if got := w.Header().Get("X-CSRF-Error"); got != "" {
		t.Fatalf("X-CSRF-Error = %q, want empty", got)
	}
	if got := w.Header().Values("Set-Cookie"); len(got) != 0 {
		t.Fatalf("valid cookie was reissued: %v", got)
	}
	if code, _ := decodeCSRFEnvelope(t, w); code != 0 {
		t.Fatalf("code = %d, want 0", code)
	}
}

func TestProtect(t *testing.T) {
	jar := newSignedJar(t, cookie.Config{})
	p, err := New(jar, Options{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	raw := mustTestToken(t)
	cookieValue := signedTestCookieValue(t, jar, "XSRF-TOKEN", raw)
	nonSafeMethods := []string{
		http.MethodPost,
		http.MethodPut,
		http.MethodPatch,
		http.MethodDelete,
	}

	t.Run("missing cookie rejected", func(t *testing.T) {
		for _, method := range nonSafeMethods {
			t.Run(method, func(t *testing.T) {
				req := httptest.NewRequest(method, "/test", nil)
				req.Header.Set("X-CSRF-TOKEN", raw)
				w, calls, _ := serveProtectedRequest(t, p, req)
				assertCSRFRejected(t, w, calls, raw)
			})
		}
	})

	t.Run("invalid cookie rejected", func(t *testing.T) {
		expiring, err := jar.Signed("XSRF-TOKEN", raw, time.Nanosecond)
		if err != nil {
			t.Fatalf("jar.Signed: %v", err)
		}
		time.Sleep(5 * time.Millisecond)

		cases := []struct {
			name  string
			value string
		}{
			{name: "tampered", value: tamperCookieValue(cookieValue)},
			{name: "expired", value: expiring.Value},
			{name: "garbage", value: "not-a-signed-cookie"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodPost, "/test", nil)
				req.Header.Set("X-CSRF-TOKEN", raw)
				req.AddCookie(&http.Cookie{Name: "XSRF-TOKEN", Value: tc.value})
				w, calls, _ := serveProtectedRequest(t, p, req)
				assertCSRFRejected(t, w, calls, raw, cookieValue)
			})
		}
	})

	t.Run("missing token source rejected", func(t *testing.T) {
		cases := []struct {
			name string
			req  *http.Request
		}{
			{
				name: "no token",
				req:  httptest.NewRequest(http.MethodPost, "/test", nil),
			},
			{
				name: "query token",
				req:  httptest.NewRequest(http.MethodPost, "/test?_token="+raw, nil),
			},
			{
				name: "json body token",
				req: func() *http.Request {
					req := httptest.NewRequest(http.MethodPost, "/test", strings.NewReader(`{"_token":"`+raw+`"}`))
					req.Header.Set("Content-Type", "application/json")
					return req
				}(),
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				tc.req.AddCookie(&http.Cookie{Name: "XSRF-TOKEN", Value: cookieValue})
				w, calls, _ := serveProtectedRequest(t, p, tc.req)
				assertCSRFRejected(t, w, calls, raw, cookieValue)
			})
		}
	})

	t.Run("wrong request token rejected", func(t *testing.T) {
		wrong := mustTestToken(t)
		if wrong == raw {
			t.Fatal("generated duplicate token")
		}
		wrongSigned := signedTestCookieValue(t, jar, "XSRF-TOKEN", wrong)

		cases := []struct {
			name   string
			header string
			value  string
		}{
			{name: "raw header", header: "X-CSRF-TOKEN", value: wrong},
			{name: "signed cookie header", header: "X-XSRF-TOKEN", value: wrongSigned},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodPost, "/test", nil)
				req.Header.Set(tc.header, tc.value)
				req.AddCookie(&http.Cookie{Name: "XSRF-TOKEN", Value: cookieValue})
				w, calls, _ := serveProtectedRequest(t, p, req)
				assertCSRFRejected(t, w, calls, raw, cookieValue, wrong, wrongSigned)
			})
		}
	})

	t.Run("accepted header sources pass", func(t *testing.T) {
		for _, method := range nonSafeMethods {
			t.Run(method, func(t *testing.T) {
				t.Run("raw token header", func(t *testing.T) {
					req := httptest.NewRequest(method, "/test", nil)
					req.Header.Set("X-CSRF-TOKEN", raw)
					req.AddCookie(&http.Cookie{Name: "XSRF-TOKEN", Value: cookieValue})
					w, calls, token := serveProtectedRequest(t, p, req)
					assertCSRFPassed(t, w, calls, token, raw)
				})
				t.Run("signed cookie header", func(t *testing.T) {
					req := httptest.NewRequest(method, "/test", nil)
					req.Header.Set("X-XSRF-TOKEN", cookieValue)
					req.AddCookie(&http.Cookie{Name: "XSRF-TOKEN", Value: cookieValue})
					w, calls, token := serveProtectedRequest(t, p, req)
					assertCSRFPassed(t, w, calls, token, raw)
				})
			})
		}
	})

	t.Run("custom option names", func(t *testing.T) {
		custom, err := New(jar, Options{
			Cookie:       "CUSTOM-XSRF",
			Header:       "X-CUSTOM-CSRF",
			CookieHeader: "X-CUSTOM-XSRF",
			Field:        "csrf_token",
			Lifetime:     time.Hour,
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		customRaw := mustTestToken(t)
		customCookie := signedTestCookieValue(t, jar, "CUSTOM-XSRF", customRaw)

		req := httptest.NewRequest(http.MethodPost, "/test", nil)
		req.Header.Set("X-CUSTOM-CSRF", customRaw)
		req.AddCookie(&http.Cookie{Name: "CUSTOM-XSRF", Value: customCookie})
		w, calls, token := serveProtectedRequest(t, custom, req)
		assertCSRFPassed(t, w, calls, token, customRaw)

		req = httptest.NewRequest(http.MethodPost, "/test", nil)
		req.Header.Set("X-CUSTOM-XSRF", customCookie)
		req.AddCookie(&http.Cookie{Name: "CUSTOM-XSRF", Value: customCookie})
		w, calls, token = serveProtectedRequest(t, custom, req)
		assertCSRFPassed(t, w, calls, token, customRaw)

		req = httptest.NewRequest(http.MethodPost, "/test", nil)
		req.Header.Set("X-CSRF-TOKEN", customRaw)
		req.AddCookie(&http.Cookie{Name: "CUSTOM-XSRF", Value: customCookie})
		w, calls, _ = serveProtectedRequest(t, custom, req)
		assertCSRFRejected(t, w, calls, customRaw, customCookie)
	})
}
