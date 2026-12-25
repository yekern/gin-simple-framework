package web

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yekern/gin-simple-framework/i18n"
	"github.com/yekern/gin-simple-framework/logging"
	"github.com/yekern/gin-simple-framework/validation"
)

func captureDefault(t *testing.T) *bytes.Buffer {
	t.Helper()
	logger, buf := newJSONLogger()
	previous := slog.Default()
	slog.SetDefault(logger)
	t.Cleanup(func() { slog.SetDefault(previous) })
	return buf
}

func serveWithMiddlewares(t *testing.T, method, target, body string, headers map[string]string, middlewares []gin.HandlerFunc, h gin.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	handlers := append(append([]gin.HandlerFunc{}, middlewares...), h)
	r.Handle(method, "/test", handlers...)
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func validLogDuration(value any) bool {
	switch v := value.(type) {
	case string:
		d, err := time.ParseDuration(v)
		return err == nil && d >= 0
	case float64:
		return v >= 0
	default:
		return false
	}
}

func TestMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("Recovery recovers panic, logs context, writes 50000", func(t *testing.T) {
		logger, buf := newJSONLogger()
		r := gin.New()
		r.Use(RequestID(), Recovery(logger))
		afterCalled := false
		r.GET("/test",
			func(c *gin.Context) { panic("boom") },
			func(c *gin.Context) { afterCalled = true },
		)
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.Header.Set("X-Request-ID", "panic-req")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", w.Code)
		}
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 50000 || env.Msg != "系统内部错误" || string(env.Data) != "null" {
			t.Fatalf("envelope = %+v data=%s", env, env.Data)
		}
		if afterCalled {
			t.Fatal("handler after panic should not run")
		}
		entry := singleLog(t, parseLogs(t, buf))
		if entry["level"] != "ERROR" || entry["component"] != "http" || entry["request_id"] != "panic-req" {
			t.Fatalf("log entry = %v", entry)
		}
		if entry["panic"] != "boom" {
			t.Fatalf("panic field = %v", entry["panic"])
		}
		stack, _ := entry["stack"].(string)
		if !strings.Contains(stack, "goroutine") {
			t.Fatalf("stack field = %q", stack)
		}
	})

	t.Run("Recovery uses slog.Default when logger omitted", func(t *testing.T) {
		buf := captureDefault(t)
		r := gin.New()
		r.Use(Recovery())
		r.GET("/test", func(c *gin.Context) { panic("default-boom") })
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 50000 {
			t.Fatalf("envelope = %+v", env)
		}
		entry := singleLog(t, parseLogs(t, buf))
		if entry["level"] != "ERROR" || entry["panic"] != "default-boom" || entry["component"] != "http" {
			t.Fatalf("log entry = %v", entry)
		}
	})

	t.Run("Recovery keeps already written response", func(t *testing.T) {
		logger, buf := newJSONLogger()
		r := gin.New()
		r.Use(Recovery(logger))
		afterCalled := false
		r.GET("/test",
			func(c *gin.Context) {
				c.String(http.StatusAccepted, "partial")
				panic("late")
			},
			func(c *gin.Context) { afterCalled = true },
		)
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusAccepted || w.Body.String() != "partial" {
			t.Fatalf("response = %d %q", w.Code, w.Body.String())
		}
		if afterCalled {
			t.Fatal("handler after panic should not run")
		}
		entry := singleLog(t, parseLogs(t, buf))
		if entry["level"] != "ERROR" || entry["panic"] != "late" {
			t.Fatalf("log entry = %v", entry)
		}
	})

	t.Run("RequestID reuses valid header and propagates context logger", func(t *testing.T) {
		buf := captureDefault(t)
		r := gin.New()
		r.Use(RequestID())
		const id = "req-valid_1.2-3"
		var ginID string
		r.GET("/test", func(c *gin.Context) {
			ginID = c.GetString("request_id")
			logging.From(c.Request.Context()).Info("handler-log")
			c.String(http.StatusOK, "ok")
		})
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.Header.Set("X-Request-ID", id)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if got := w.Header().Get("X-Request-ID"); got != id {
			t.Fatalf("response X-Request-ID = %q, want %q", got, id)
		}
		if ginID != id {
			t.Fatalf("gin request_id = %q, want %q", ginID, id)
		}
		entry := singleLog(t, parseLogs(t, buf))
		if entry["msg"] != "handler-log" || entry["request_id"] != id {
			t.Fatalf("log entry = %v", entry)
		}
	})

	t.Run("RequestID keeps existing context logger", func(t *testing.T) {
		defaultBuf := captureDefault(t)
		custom, customBuf := newJSONLogger()
		r := gin.New()
		r.Use(func(c *gin.Context) {
			c.Request = c.Request.WithContext(logging.Into(c.Request.Context(), custom))
			c.Next()
		}, RequestID())
		r.GET("/test", func(c *gin.Context) {
			logging.From(c.Request.Context()).Info("ctx-log")
			c.String(http.StatusOK, "ok")
		})
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.Header.Set("X-Request-ID", "ctx-req")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		entry := singleLog(t, parseLogs(t, customBuf))
		if entry["msg"] != "ctx-log" || entry["request_id"] != "ctx-req" {
			t.Fatalf("custom log entry = %v", entry)
		}
		if strings.TrimSpace(defaultBuf.String()) != "" {
			t.Fatalf("default logger should not be used: %s", defaultBuf.String())
		}
	})

	t.Run("RequestID reuses valid ids and generates missing or invalid ones", func(t *testing.T) {
		genRe := regexp.MustCompile(`^[0-9a-f]{32}$`)
		cases := []struct {
			name   string
			header string
			reuse  bool
		}{
			{"missing", "", false},
			{"invalid char", "bad id", false},
			{"too long", strings.Repeat("a", 129), false},
			{"max length", strings.Repeat("A", 128), true},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				r := gin.New()
				r.Use(RequestID())
				var ginID string
				r.GET("/test", func(c *gin.Context) {
					ginID = c.GetString("request_id")
					c.String(http.StatusOK, ginID)
				})
				req := httptest.NewRequest(http.MethodGet, "/test", nil)
				if tc.header != "" {
					req.Header.Set("X-Request-ID", tc.header)
				}
				w := httptest.NewRecorder()
				r.ServeHTTP(w, req)

				got := w.Header().Get("X-Request-ID")
				if got == "" || got != ginID || got != w.Body.String() {
					t.Fatalf("header=%q gin=%q body=%q", got, ginID, w.Body.String())
				}
				if tc.reuse {
					if got != tc.header {
						t.Fatalf("valid header not reused: got %q, want %q", got, tc.header)
					}
				} else {
					if tc.header != "" && got == tc.header {
						t.Fatalf("invalid header reused: %q", got)
					}
					if !genRe.MatchString(got) {
						t.Fatalf("generated id = %q, want 32 hex chars", got)
					}
				}
			})
		}
	})

	t.Run("AccessLog writes fields and levels", func(t *testing.T) {
		cases := []struct {
			name   string
			query  string
			status int
			level  string
		}{
			{"success", "?q=1", http.StatusOK, "INFO"},
			{"client_error", "", http.StatusNotFound, "WARN"},
			{"server_error", "", http.StatusServiceUnavailable, "ERROR"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				logger, buf := newJSONLogger()
				r := gin.New()
				r.Use(RequestID(), AccessLog(logger))
				r.GET("/test", func(c *gin.Context) { c.String(tc.status, "body") })
				reqID := "access-" + tc.name
				req := httptest.NewRequest(http.MethodGet, "/test"+tc.query, nil)
				req.RemoteAddr = "203.0.113.9:4567"
				req.Header.Set("X-Request-ID", reqID)
				w := httptest.NewRecorder()
				r.ServeHTTP(w, req)

				entry := singleLog(t, parseLogs(t, buf))
				if entry["level"] != tc.level {
					t.Fatalf("level = %v, want %s", entry["level"], tc.level)
				}
				if entry["component"] != "http" || entry["request_id"] != reqID {
					t.Fatalf("log identity fields = %v", entry)
				}
				if entry["method"] != http.MethodGet || entry["path"] != "/test" {
					t.Fatalf("method/path = %v", entry)
				}
				if entry["status"] != float64(tc.status) {
					t.Fatalf("status = %v, want %d", entry["status"], tc.status)
				}
				if entry["client_ip"] != "203.0.113.9" {
					t.Fatalf("client_ip = %v", entry["client_ip"])
				}
				if !validLogDuration(entry["duration"]) {
					t.Fatalf("duration = %v (%T)", entry["duration"], entry["duration"])
				}
			})
		}
	})

	t.Run("AccessLog defaults to slog.Default", func(t *testing.T) {
		buf := captureDefault(t)
		r := gin.New()
		r.Use(AccessLog(nil))
		r.GET("/test", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		entry := singleLog(t, parseLogs(t, buf))
		if entry["level"] != "INFO" || entry["path"] != "/test" || entry["component"] != "http" {
			t.Fatalf("log entry = %v", entry)
		}
	})
}

func TestLimitTimeout(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("BodyLimit rejects known oversized Content-Length", func(t *testing.T) {
		buf := captureDefault(t)
		r := gin.New()
		called := false
		r.POST("/test", BodyLimit(4), func(c *gin.Context) {
			called = true
			c.String(http.StatusOK, "ok")
		})
		req := httptest.NewRequest(http.MethodPost, "/test", strings.NewReader("1234567890"))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if called {
			t.Fatal("handler should not run when Content-Length exceeds limit")
		}
		env := decodeEnvelope(t, w.Body.Bytes())
		if w.Code != http.StatusOK || env.Code != 41300 || env.Msg != "请求体过大" || string(env.Data) != "null" {
			t.Fatalf("envelope = %+v data=%s", env, env.Data)
		}
		entry := singleLog(t, parseLogs(t, buf))
		if entry["level"] != "WARN" || entry["code"] != float64(41300) {
			t.Fatalf("log entry = %v", entry)
		}
	})

	t.Run("BodyLimit maps unknown-length overflow to 41300", func(t *testing.T) {
		logger, _ := newJSONLogger()
		gin.SetMode(gin.TestMode)
		r := gin.New()
		r.POST("/test", BodyLimit(5), WrapWith(func(c *Context) (any, error) {
			var dst struct {
				Name string `json:"name"`
			}
			if err := c.ShouldBindJSON(&dst); err != nil {
				return nil, err
			}
			return dst, nil
		}, WrapOptions{Logger: logger}))
		req := httptest.NewRequest(http.MethodPost, "/test", strings.NewReader(`{"name":"0123456789"}`))
		req.ContentLength = -1
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 41300 || env.Msg != "请求体过大" {
			t.Fatalf("envelope = %+v", env)
		}
	})

	t.Run("BodyLimit passes body within limit", func(t *testing.T) {
		logger, _ := newJSONLogger()
		w := serveWithMiddlewares(t, http.MethodPost, "/test", `{"name":"tom"}`,
			map[string]string{"Content-Type": "application/json"},
			[]gin.HandlerFunc{BodyLimit(64)},
			WrapWith(func(c *Context) (any, error) {
				var dst struct {
					Name string `json:"name"`
				}
				if err := c.ShouldBindJSON(&dst); err != nil {
					return nil, err
				}
				return dst, nil
			}, WrapOptions{Logger: logger}),
		)
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `{"name":"tom"}` {
			t.Fatalf("envelope = %+v data=%s", env, env.Data)
		}
	})

	t.Run("BodyLimit non-positive is no-op", func(t *testing.T) {
		for _, n := range []int64{0, -1} {
			w := serveWithMiddlewares(t, http.MethodPost, "/test", `{"name":"long-body-value"}`,
				map[string]string{"Content-Type": "application/json"},
				[]gin.HandlerFunc{BodyLimit(n)},
				Wrap(func(c *Context) (any, error) {
					var dst struct {
						Name string `json:"name"`
					}
					if err := c.ShouldBindJSON(&dst); err != nil {
						return nil, err
					}
					return dst, nil
				}),
			)
			env := decodeEnvelope(t, w.Body.Bytes())
			if env.Code != 0 || string(env.Data) != `{"name":"long-body-value"}` {
				t.Fatalf("limit %d: envelope = %+v data=%s", n, env, env.Data)
			}
		}
	})

	t.Run("Timeout writes 50400 when deadline expires without response", func(t *testing.T) {
		buf := captureDefault(t)
		r := gin.New()
		r.Use(RequestID(), Timeout(10*time.Millisecond))
		r.GET("/test", func(c *gin.Context) {
			<-c.Request.Context().Done()
		})
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.Header.Set("X-Request-ID", "timeout-req")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		env := decodeEnvelope(t, w.Body.Bytes())
		if w.Code != http.StatusOK || env.Code != 50400 || env.Msg != "请求超时" || string(env.Data) != "null" {
			t.Fatalf("envelope = %+v data=%s", env, env.Data)
		}
		entry := singleLog(t, parseLogs(t, buf))
		if entry["level"] != "ERROR" || entry["code"] != float64(50400) || entry["request_id"] != "timeout-req" {
			t.Fatalf("log entry = %v", entry)
		}
	})

	t.Run("Timeout logs phase when response already written", func(t *testing.T) {
		buf := captureDefault(t)
		r := gin.New()
		r.Use(RequestID(), Timeout(10*time.Millisecond))
		r.GET("/test", func(c *gin.Context) {
			<-c.Request.Context().Done()
			c.String(http.StatusOK, "done")
		})
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.Header.Set("X-Request-ID", "late-resp")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusOK || w.Body.String() != "done" {
			t.Fatalf("response = %d %q", w.Code, w.Body.String())
		}
		entry := singleLog(t, parseLogs(t, buf))
		if entry["level"] != "WARN" || entry["phase"] != "timeout" ||
			entry["component"] != "http" || entry["request_id"] != "late-resp" {
			t.Fatalf("log entry = %v", entry)
		}
	})

	t.Run("Timeout maps returned DeadlineExceeded to 50400", func(t *testing.T) {
		silenceDefault(t)
		w := serveWithMiddlewares(t, http.MethodGet, "/test", "", nil,
			[]gin.HandlerFunc{Timeout(time.Second)},
			Wrap(func(c *Context) (any, error) {
				return nil, context.DeadlineExceeded
			}),
		)
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 50400 || env.Msg != "请求超时" {
			t.Fatalf("envelope = %+v", env)
		}
	})

	t.Run("Timeout handler respecting context returns 50400 once", func(t *testing.T) {
		buf := captureDefault(t)
		w := serveWithMiddlewares(t, http.MethodGet, "/test", "", nil,
			[]gin.HandlerFunc{RequestID(), Timeout(10 * time.Millisecond)},
			Wrap(func(c *Context) (any, error) {
				<-c.Request.Context().Done()
				return nil, c.Request.Context().Err()
			}),
		)
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 50400 || env.Msg != "请求超时" {
			t.Fatalf("envelope = %+v", env)
		}
		if strings.Count(w.Body.String(), `"code"`) != 1 {
			t.Fatalf("response written more than once: %s", w.Body.String())
		}
		var sawFail, sawTimeout bool
		for _, entry := range parseLogs(t, buf) {
			if entry["level"] == "ERROR" && entry["code"] == float64(50400) {
				sawFail = true
			}
			if entry["level"] == "WARN" && entry["phase"] == "timeout" {
				sawTimeout = true
			}
		}
		if !sawFail || !sawTimeout {
			t.Fatalf("logs missing fail/timeout entries: %s", buf.String())
		}
	})

	t.Run("Timeout non-positive is no-op", func(t *testing.T) {
		for _, d := range []time.Duration{0, -time.Millisecond} {
			w := serveWithMiddlewares(t, http.MethodGet, "/test", "", nil,
				[]gin.HandlerFunc{Timeout(d)},
				Wrap(func(c *Context) (any, error) {
					_, ok := c.Request.Context().Deadline()
					return struct {
						HasDeadline bool `json:"has_deadline"`
					}{HasDeadline: ok}, nil
				}),
			)
			env := decodeEnvelope(t, w.Body.Bytes())
			if env.Code != 0 || string(env.Data) != `{"has_deadline":false}` {
				t.Fatalf("timeout %s: envelope = %+v data=%s", d, env, env.Data)
			}
		}
	})
}

func TestBodyLimitConfig(t *testing.T) {
	t.Run("default enables 1MiB", func(t *testing.T) {
		env := serverTestEnv(t, nil)
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.BodyLimit != 1048576 {
			t.Fatalf("BodyLimit = %d, want 1048576", cfg.BodyLimit)
		}
	})
	t.Run("zero disables", func(t *testing.T) {
		env := serverTestEnv(t, map[string]string{"HTTP_BODY_LIMIT": "0"})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.BodyLimit != 0 {
			t.Fatalf("BodyLimit = %d, want 0", cfg.BodyLimit)
		}
	})
	t.Run("positive value", func(t *testing.T) {
		env := serverTestEnv(t, map[string]string{"HTTP_BODY_LIMIT": "2048"})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.BodyLimit != 2048 {
			t.Fatalf("BodyLimit = %d, want 2048", cfg.BodyLimit)
		}
	})
	t.Run("negative falls back and records error", func(t *testing.T) {
		env := serverTestEnv(t, map[string]string{"HTTP_BODY_LIMIT": "-1"})
		cfg := ConfigFromEnv(env)
		if cfg.BodyLimit != 1048576 {
			t.Fatalf("BodyLimit = %d, want 1048576", cfg.BodyLimit)
		}
		err := env.Err()
		if err == nil || !strings.Contains(err.Error(), "HTTP_BODY_LIMIT") {
			t.Fatalf("env.Err = %v, want HTTP_BODY_LIMIT error", err)
		}
	})
	t.Run("invalid falls back and records error", func(t *testing.T) {
		env := serverTestEnv(t, map[string]string{"HTTP_BODY_LIMIT": "many"})
		cfg := ConfigFromEnv(env)
		if cfg.BodyLimit != 1048576 {
			t.Fatalf("BodyLimit = %d, want 1048576", cfg.BodyLimit)
		}
		err := env.Err()
		if err == nil || !strings.Contains(err.Error(), "HTTP_BODY_LIMIT") {
			t.Fatalf("env.Err = %v, want HTTP_BODY_LIMIT error", err)
		}
	})
}

func TestLocale(t *testing.T) {
	tr, err := i18n.New("zh-CN", "en")
	if err != nil {
		t.Fatalf("i18n.New: %v", err)
	}
	v, err := validation.New(
		validation.WithTranslator(tr),
		validation.WithDefaultLocale("zh-CN"),
	)
	if err != nil {
		t.Fatalf("validation.New: %v", err)
	}
	if err := validation.InstallGin(v); err != nil {
		t.Fatalf("validation.InstallGin: %v", err)
	}
	jsonHeaders := map[string]string{"Content-Type": "application/json"}

	t.Run("Locale sets request locale and translates validation messages", func(t *testing.T) {
		enHeaders := map[string]string{
			"Content-Type":    "application/json",
			"Accept-Language": "en-US,en;q=0.9",
		}
		w := serveWithMiddlewares(t, http.MethodPost, "/test", `{"username":"tom","mobile":"123"}`,
			enHeaders, []gin.HandlerFunc{Locale(tr)}, Wrap(bindJSONHandler))
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 42200 || env.Msg != "mobile: must be a valid mobile number" {
			t.Fatalf("english envelope = %+v", env)
		}

		w = serveWithMiddlewares(t, http.MethodPost, "/test", `{"username":"tom","mobile":"123"}`,
			jsonHeaders, []gin.HandlerFunc{Locale(tr)}, Wrap(bindJSONHandler))
		env = decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 42200 || env.Msg != "mobile: 手机号格式不正确" {
			t.Fatalf("default envelope = %+v", env)
		}
	})

	t.Run("Locale stores resolved locale in request context", func(t *testing.T) {
		h := Wrap(func(c *Context) (any, error) {
			locale, ok := i18n.Locale(c.Request.Context())
			return struct {
				Locale string `json:"locale"`
				OK     bool   `json:"ok"`
			}{Locale: locale, OK: ok}, nil
		})
		w := serveWithMiddlewares(t, http.MethodGet, "/test", "",
			map[string]string{"Accept-Language": "en-US,en;q=0.9"}, []gin.HandlerFunc{Locale(tr)}, h)
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `{"locale":"en","ok":true}` {
			t.Fatalf("envelope = %+v data=%s", env, env.Data)
		}

		w = serveWithMiddlewares(t, http.MethodGet, "/test", "", nil, []gin.HandlerFunc{Locale(tr)}, h)
		env = decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `{"locale":"zh-CN","ok":true}` {
			t.Fatalf("default envelope = %+v data=%s", env, env.Data)
		}
	})

	t.Run("missing Locale middleware uses validator default locale", func(t *testing.T) {
		w := serveWithMiddlewares(t, http.MethodPost, "/test", `{"username":"tom","mobile":"123"}`,
			map[string]string{
				"Content-Type":    "application/json",
				"Accept-Language": "en-US,en;q=0.9",
			}, nil, Wrap(bindJSONHandler))
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 42200 || env.Msg != "mobile: 手机号格式不正确" {
			t.Fatalf("envelope = %+v", env)
		}
	})

	t.Run("nil translator is a no-op", func(t *testing.T) {
		w := serveWithMiddlewares(t, http.MethodGet, "/test", "",
			map[string]string{"Accept-Language": "en-US"},
			[]gin.HandlerFunc{Locale(nil)},
			Wrap(func(c *Context) (any, error) {
				_, ok := i18n.Locale(c.Request.Context())
				return struct {
					HasLocale bool `json:"has_locale"`
				}{HasLocale: ok}, nil
			}),
		)
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `{"has_locale":false}` {
			t.Fatalf("envelope = %+v data=%s", env, env.Data)
		}

		w = serveWithMiddlewares(t, http.MethodPost, "/test", `{"username":"tom","mobile":"123"}`,
			map[string]string{
				"Content-Type":    "application/json",
				"Accept-Language": "en-US",
			}, []gin.HandlerFunc{Locale(nil)}, Wrap(bindJSONHandler))
		env = decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 42200 || env.Msg != "mobile: 手机号格式不正确" {
			t.Fatalf("envelope = %+v", env)
		}
	})
}
