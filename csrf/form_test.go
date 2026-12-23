package csrf

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/yekern/gin-simple-framework/cookie"
	"github.com/yekern/gin-simple-framework/web"
)

type countingBody struct {
	r     io.Reader
	reads int
}

func (b *countingBody) Read(p []byte) (int, error) {
	b.reads++
	return b.r.Read(p)
}

func (b *countingBody) Close() error {
	return nil
}

func serveFormRequest(t *testing.T, p *Protector, req *http.Request, handler web.DataHandlerFunc) (*httptest.ResponseRecorder, int) {
	t.Helper()
	var calls int
	wrapped := func(c *web.Context) (any, error) {
		calls++
		return handler(c)
	}
	r := newCSRFEngine(t, p, wrapped)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w, calls
}

func newFormContext(req *http.Request) *web.Context {
	gin.SetMode(gin.TestMode)
	gc, _ := gin.CreateTestContext(httptest.NewRecorder())
	gc.Request = req
	return &web.Context{Context: gc}
}

func multipartForm(t *testing.T, fields map[string]string) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	for name, value := range fields {
		if err := writer.WriteField(name, value); err != nil {
			t.Fatalf("WriteField(%q): %v", name, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("multipart close: %v", err)
	}
	return buf.Bytes(), writer.FormDataContentType()
}

func TestFormBody(t *testing.T) {
	jar := newSignedJar(t, cookie.Config{})
	p, err := New(jar, Options{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	raw := mustTestToken(t)
	cookieValue := signedTestCookieValue(t, jar, "XSRF-TOKEN", raw)

	t.Run("urlencoded token passes and body is restored", func(t *testing.T) {
		values := url.Values{"name": {"alice"}, "_token": {raw}}
		body := values.Encode()
		req := httptest.NewRequest(http.MethodPost, "/test", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
		req.AddCookie(&http.Cookie{Name: "XSRF-TOKEN", Value: cookieValue})

		var gotName, gotToken, gotContentType string
		w, calls := serveFormRequest(t, p, req, func(c *web.Context) (any, error) {
			gotName = c.PostForm("name")
			gotToken = c.PostForm("_token")
			gotContentType = c.GetHeader("Content-Type")
			return nil, nil
		})

		if calls != 1 {
			t.Fatalf("handler calls = %d, want 1", calls)
		}
		if code, _ := decodeCSRFEnvelope(t, w); code != 0 {
			t.Fatalf("code = %d, want 0", code)
		}
		if gotName != "alice" || gotToken != raw {
			t.Fatalf("PostForm name=%q token=%q", gotName, gotToken)
		}
		if gotContentType != "application/x-www-form-urlencoded; charset=UTF-8" {
			t.Fatalf("Content-Type = %q", gotContentType)
		}
	})

	t.Run("urlencoded body supports ShouldBind", func(t *testing.T) {
		values := url.Values{"name": {"alice"}, "_token": {raw}}
		req := httptest.NewRequest(http.MethodPost, "/test", strings.NewReader(values.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(&http.Cookie{Name: "XSRF-TOKEN", Value: cookieValue})

		var bound struct {
			Name string `form:"name"`
		}
		w, calls := serveFormRequest(t, p, req, func(c *web.Context) (any, error) {
			if err := c.ShouldBind(&bound); err != nil {
				return nil, err
			}
			return nil, nil
		})

		if calls != 1 {
			t.Fatalf("handler calls = %d, want 1", calls)
		}
		if code, _ := decodeCSRFEnvelope(t, w); code != 0 {
			t.Fatalf("code = %d, want 0", code)
		}
		if bound.Name != "alice" {
			t.Fatalf("bound name = %q, want alice", bound.Name)
		}
	})

	t.Run("multipart token passes and form is available", func(t *testing.T) {
		body, contentType := multipartForm(t, map[string]string{"name": "alice", "_token": raw})
		req := httptest.NewRequest(http.MethodPost, "/test", bytes.NewReader(body))
		req.Header.Set("Content-Type", contentType)
		req.AddCookie(&http.Cookie{Name: "XSRF-TOKEN", Value: cookieValue})

		var gotName, gotToken, gotContentType string
		w, calls := serveFormRequest(t, p, req, func(c *web.Context) (any, error) {
			gotName = c.PostForm("name")
			gotToken = c.PostForm("_token")
			gotContentType = c.GetHeader("Content-Type")
			return nil, nil
		})

		if calls != 1 {
			t.Fatalf("handler calls = %d, want 1", calls)
		}
		if code, _ := decodeCSRFEnvelope(t, w); code != 0 {
			t.Fatalf("code = %d, want 0", code)
		}
		if gotName != "alice" || gotToken != raw {
			t.Fatalf("PostForm name=%q token=%q", gotName, gotToken)
		}
		if gotContentType != contentType {
			t.Fatalf("Content-Type = %q, want %q", gotContentType, contentType)
		}
	})

	t.Run("multipart body is restored byte-for-byte", func(t *testing.T) {
		expected, contentType := multipartForm(t, map[string]string{"name": "alice", "_token": raw})
		req := httptest.NewRequest(http.MethodPost, "/test", bytes.NewReader(expected))
		req.Header.Set("Content-Type", contentType)
		req.AddCookie(&http.Cookie{Name: "XSRF-TOKEN", Value: cookieValue})

		var restored []byte
		w, calls := serveFormRequest(t, p, req, func(c *web.Context) (any, error) {
			var err error
			restored, err = io.ReadAll(c.Request.Body)
			if err != nil {
				return nil, err
			}
			return nil, nil
		})

		if calls != 1 {
			t.Fatalf("handler calls = %d, want 1", calls)
		}
		if code, _ := decodeCSRFEnvelope(t, w); code != 0 {
			t.Fatalf("code = %d, want 0", code)
		}
		if !bytes.Equal(restored, expected) {
			t.Fatalf("restored body differs: got %d bytes, want %d", len(restored), len(expected))
		}
	})

	t.Run("wrong malformed or non-form token rejected", func(t *testing.T) {
		multipartWrongBody, multipartWrongType := multipartForm(t, map[string]string{"name": "alice", "_token": "wrong"})
		cases := []struct {
			name        string
			contentType string
			body        string
		}{
			{
				name:        "urlencoded wrong token",
				contentType: "application/x-www-form-urlencoded",
				body:        url.Values{"name": {"alice"}, "_token": {"wrong"}}.Encode(),
			},
			{
				name:        "urlencoded malformed body",
				contentType: "application/x-www-form-urlencoded",
				body:        "name=alice&_token=%zz",
			},
			{
				name:        "multipart wrong token",
				contentType: multipartWrongType,
				body:        string(multipartWrongBody),
			},
			{
				name:        "plain text body",
				contentType: "text/plain",
				body:        "_token=" + raw,
			},
			{
				name:        "json body",
				contentType: "application/json",
				body:        `{"_token":"` + raw + `"}`,
			},
			{
				name:        "malformed multipart",
				contentType: "multipart/form-data; boundary=unused",
				body:        "not-a-multipart-body",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodPost, "/test", strings.NewReader(tc.body))
				req.Header.Set("Content-Type", tc.contentType)
				req.AddCookie(&http.Cookie{Name: "XSRF-TOKEN", Value: cookieValue})
				w, calls := serveFormRequest(t, p, req, func(c *web.Context) (any, error) {
					return nil, nil
				})
				assertCSRFRejected(t, w, calls, raw, cookieValue)
			})
		}
	})

	t.Run("large body is not parsed and remains untouched", func(t *testing.T) {
		padding := strings.Repeat("x", maxFormBody)
		payload := url.Values{"_token": {raw}, "padding": {padding}}.Encode()
		if len(payload) <= maxFormBody {
			t.Fatalf("payload length = %d, want > %d", len(payload), maxFormBody)
		}

		body := &countingBody{r: strings.NewReader(payload)}
		req := httptest.NewRequest(http.MethodPost, "/test", nil)
		req.Body = body
		req.ContentLength = int64(len(payload))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(&http.Cookie{Name: "XSRF-TOKEN", Value: cookieValue})
		w, calls := serveFormRequest(t, p, req, func(c *web.Context) (any, error) {
			return nil, nil
		})
		assertCSRFRejected(t, w, calls, raw, cookieValue)
		if body.reads != 0 {
			t.Fatalf("oversized body was read %d times, want 0", body.reads)
		}

		streamReq := httptest.NewRequest(http.MethodPost, "/test", strings.NewReader(payload))
		streamReq.ContentLength = -1
		streamReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if got := p.formToken(newFormContext(streamReq)); got != "" {
			t.Fatalf("oversized streaming form token = %q, want empty", got)
		}
		restored, err := io.ReadAll(streamReq.Body)
		if err != nil {
			t.Fatalf("read restored body: %v", err)
		}
		if !bytes.Equal(restored, []byte(payload)) {
			t.Fatalf("restored streaming body differs: got %d bytes, want %d", len(restored), len(payload))
		}
	})

	t.Run("custom form field name", func(t *testing.T) {
		customRaw := mustTestToken(t)
		customCookie := signedTestCookieValue(t, jar, "XSRF-TOKEN", customRaw)
		custom, err := New(jar, Options{Field: "csrf_token"})
		if err != nil {
			t.Fatalf("New: %v", err)
		}

		values := url.Values{"name": {"bob"}, "csrf_token": {customRaw}}
		req := httptest.NewRequest(http.MethodPost, "/test", strings.NewReader(values.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(&http.Cookie{Name: "XSRF-TOKEN", Value: customCookie})
		var gotName string
		w, calls := serveFormRequest(t, custom, req, func(c *web.Context) (any, error) {
			gotName = c.PostForm("name")
			return nil, nil
		})
		if calls != 1 {
			t.Fatalf("handler calls = %d, want 1", calls)
		}
		if code, _ := decodeCSRFEnvelope(t, w); code != 0 {
			t.Fatalf("code = %d, want 0", code)
		}
		if gotName != "bob" {
			t.Fatalf("name = %q, want bob", gotName)
		}

		defaultValues := url.Values{"name": {"bob"}, "_token": {customRaw}}
		req = httptest.NewRequest(http.MethodPost, "/test", strings.NewReader(defaultValues.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(&http.Cookie{Name: "XSRF-TOKEN", Value: customCookie})
		w, calls = serveFormRequest(t, custom, req, func(c *web.Context) (any, error) {
			return nil, nil
		})
		assertCSRFRejected(t, w, calls, customRaw, customCookie)
	})
}
