package routing

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yekern/gin-simple-framework/i18n"
	"github.com/yekern/gin-simple-framework/validation"
	"github.com/yekern/gin-simple-framework/web"
)

type routingEnvelope struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

func newRoutingLogger() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})), &buf
}

func parseRoutingLogs(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var logs []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("parse log line %q: %v", line, err)
		}
		logs = append(logs, entry)
	}
	return logs
}

func decodeRoutingEnvelope(t *testing.T, body []byte) routingEnvelope {
	t.Helper()
	var env routingEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("decode envelope %q: %v", body, err)
	}
	return env
}

func serveEngine(t *testing.T, r http.Handler, method, target, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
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

func TestConfigDebug(t *testing.T) {
	savedMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(savedMode) })

	t.Run("invalid trusted proxies return error", func(t *testing.T) {
		for _, proxy := range []string{"not-an-ip", "10.0.0.0/99"} {
			if _, err := New(web.Config{TrustedProxies: []string{proxy}}); err == nil {
				t.Fatalf("New should reject proxy %q", proxy)
			}
		}
	})

	t.Run("empty trusted proxies disables proxy headers", func(t *testing.T) {
		r, err := New(web.Config{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if gin.Mode() != gin.ReleaseMode {
			t.Fatalf("gin mode = %q, want %q", gin.Mode(), gin.ReleaseMode)
		}
		r.Engine.GET("/ip", func(c *gin.Context) {
			c.String(http.StatusOK, c.ClientIP())
		})
		req := httptest.NewRequest(http.MethodGet, "/ip", nil)
		req.RemoteAddr = "203.0.113.9:1234"
		req.Header.Set("X-Forwarded-For", "198.51.100.7")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if got := w.Body.String(); got != "203.0.113.9" {
			t.Fatalf("ClientIP = %q, want remote IP", got)
		}
	})

	t.Run("valid trusted proxies trust forwarded headers", func(t *testing.T) {
		r, err := New(web.Config{TrustedProxies: []string{"10.0.0.0/8"}})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.Engine.GET("/ip", func(c *gin.Context) {
			c.String(http.StatusOK, c.ClientIP())
		})
		req := httptest.NewRequest(http.MethodGet, "/ip", nil)
		req.RemoteAddr = "10.1.2.3:1234"
		req.Header.Set("X-Forwarded-For", "203.0.113.5")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if got := w.Body.String(); got != "203.0.113.5" {
			t.Fatalf("ClientIP = %q, want forwarded IP", got)
		}
	})

	t.Run("Debug maps gin mode and unknown error echo", func(t *testing.T) {
		t.Run("release hides error detail and logs with configured logger", func(t *testing.T) {
			logger, buf := newRoutingLogger()
			r, err := New(web.Config{Debug: false, Logger: logger})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if gin.Mode() != gin.ReleaseMode {
				t.Fatalf("gin mode = %q, want release", gin.Mode())
			}
			r.GET("/boom", func(c *web.Context) (any, error) {
				return nil, errors.New("secret detail")
			})
			if err := r.Build(); err != nil {
				t.Fatalf("Build: %v", err)
			}
			w := serveEngine(t, r, http.MethodGet, "/boom", "", nil)
			env := decodeRoutingEnvelope(t, w.Body.Bytes())
			if env.Code != 50000 || env.Msg != "系统内部错误" || strings.Contains(w.Body.String(), "secret detail") {
				t.Fatalf("response = %+v body=%s", env, w.Body.String())
			}
			logs := parseRoutingLogs(t, buf)
			if len(logs) != 1 {
				t.Fatalf("logs = %v, want one wrap log", logs)
			}
			entry := logs[0]
			if entry["level"] != "ERROR" || entry["component"] != "http" ||
				!strings.Contains(toString(entry["error"]), "secret detail") {
				t.Fatalf("log entry = %v", entry)
			}
		})

		t.Run("debug echoes error detail", func(t *testing.T) {
			logger, _ := newRoutingLogger()
			r, err := New(web.Config{Debug: true, Logger: logger})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if gin.Mode() != gin.DebugMode {
				t.Fatalf("gin mode = %q, want debug", gin.Mode())
			}
			r.GET("/boom", func(c *web.Context) (any, error) {
				return nil, errors.New("debug detail")
			})
			if err := r.Build(); err != nil {
				t.Fatalf("Build: %v", err)
			}
			w := serveEngine(t, r, http.MethodGet, "/boom", "", nil)
			env := decodeRoutingEnvelope(t, w.Body.Bytes())
			if env.Code != 50000 || env.Msg != "debug detail" {
				t.Fatalf("response = %+v", env)
			}
		})
	})

	t.Run("Recovery logs panic and stack with configured logger", func(t *testing.T) {
		logger, buf := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.GET("/panic", func(c *web.Context) (any, error) {
			panic("boom")
		})
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}
		w := serveEngine(t, r, http.MethodGet, "/panic", "", nil)
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 50000 || env.Msg != "系统内部错误" {
			t.Fatalf("response = %+v", env)
		}
		logs := parseRoutingLogs(t, buf)
		if len(logs) != 1 {
			t.Fatalf("logs = %v, want one recovery log", logs)
		}
		entry := logs[0]
		if entry["level"] != "ERROR" || entry["component"] != "http" || entry["panic"] != "boom" {
			t.Fatalf("log entry = %v", entry)
		}
		if stack, _ := entry["stack"].(string); !strings.Contains(stack, "goroutine") {
			t.Fatalf("stack = %q", stack)
		}
	})
}

func toString(value any) string {
	if s, ok := value.(string); ok {
		return s
	}
	return ""
}

func TestValidatorWiring(t *testing.T) {
	savedMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(savedMode) })

	type req struct {
		Name string `json:"name" binding:"required"`
	}
	handler := func(c *web.Context) (any, error) {
		var in req
		if err := c.ShouldBindJSON(&in); err != nil {
			return nil, err
		}
		return in, nil
	}

	t.Run("nil validator installs default validator", func(t *testing.T) {
		r, err := New(web.Config{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.POST("/users", handler)
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}
		w := serveEngine(t, r, http.MethodPost, "/users", `{}`, map[string]string{"Content-Type": "application/json"})
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 42200 || env.Msg != "name: 不能为空" {
			t.Fatalf("envelope = %+v", env)
		}

		w = serveEngine(t, r, http.MethodPost, "/users", `{"name":"tom"}`, map[string]string{"Content-Type": "application/json"})
		env = decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `{"name":"tom"}` {
			t.Fatalf("valid response = %+v data=%s", env, env.Data)
		}
	})

	t.Run("provided validator is installed", func(t *testing.T) {
		tr, err := i18n.New("zh-CN", "en")
		if err != nil {
			t.Fatalf("i18n.New: %v", err)
		}
		if err := tr.Add("zh-CN", "validation.required", "必填字段"); err != nil {
			t.Fatalf("tr.Add: %v", err)
		}
		v, err := validation.New(
			validation.WithTranslator(tr),
			validation.WithDefaultLocale("zh-CN"),
		)
		if err != nil {
			t.Fatalf("validation.New: %v", err)
		}
		r, err := New(web.Config{Validator: v})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.POST("/users", handler)
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}
		w := serveEngine(t, r, http.MethodPost, "/users", `{}`, map[string]string{"Content-Type": "application/json"})
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 42200 || env.Msg != "name: 必填字段" {
			t.Fatalf("envelope = %+v", env)
		}
	})
}

func TestEngineMethods(t *testing.T) {
	savedMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(savedMode) })

	t.Run("forwarding signatures are unambiguous", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if r.Engine == nil {
			t.Fatal("embedded gin.Engine is nil")
		}
		var _ http.Handler = r
		var (
			_ func(string, ...gin.HandlerFunc) *RouterGroup      = r.Group
			_ func(...gin.HandlerFunc) *RouterGroup              = r.Use
			_ func(string, ...gin.HandlerFunc) *RouterGroup      = r.UseNamed
			_ func(string) *RouterGroup                          = r.Name
			_ func(string, Constraint) *RouterGroup              = r.Where
			_ func(time.Duration) *RouterGroup                   = r.Timeout
			_ func(...string) *RouterGroup                       = r.Without
			_ func(string, web.DataHandlerFunc) *Route           = r.GET
			_ func(string, web.DataHandlerFunc) *Route           = r.POST
			_ func(string, web.DataHandlerFunc) *Route           = r.PUT
			_ func(string, web.DataHandlerFunc) *Route           = r.PATCH
			_ func(string, web.DataHandlerFunc) *Route           = r.DELETE
			_ func(string, web.DataHandlerFunc) *Route           = r.OPTIONS
			_ func(string, web.DataHandlerFunc) *Route           = r.HEAD
			_ func(string, web.DataHandlerFunc) *Route           = r.ANY
			_ func([]string, string, web.DataHandlerFunc) *Route = r.Match
			_ func(string, string, http.Handler) *Route          = r.Handle
			_ func(string, Resource)                             = r.Resource
			_ func(web.DataHandlerFunc)                          = r.Fallback
			_ func() error                                       = r.Build
			_ func(...string) error                              = r.Run
			_ func(string, string, string) error                 = r.RunTLS
			_ func(string) error                                 = r.RunUnix
			_ func(int) error                                    = r.RunFd
			_ func(net.Listener) error                           = r.RunListener
			_ func(string, string, string) error                 = r.RunQUIC
			_ func(string, string) gin.IRoutes                   = r.Static
			_                                                    = r.Engine.Handle
			_                                                    = r.Engine.Run
		)
	})

	t.Run("wrapped and raw routes", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.GET("/wrapped", func(c *web.Context) (any, error) {
			return "ok", nil
		})
		r.Handle(http.MethodGet, "/raw", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "raw-body")
		}))
		r.Handle("", "/raw-any", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			_, _ = io.WriteString(w, "raw-any")
		}))
		r.Match([]string{"get", "DeLeTe", "get"}, "/match", func(c *web.Context) (any, error) {
			return "matched", nil
		})
		r.ANY("/any", func(c *web.Context) (any, error) {
			return "any", nil
		})
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}

		w := serveEngine(t, r, http.MethodGet, "/wrapped", "", nil)
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `"ok"` {
			t.Fatalf("wrapped response = %+v data=%s", env, env.Data)
		}

		w = serveEngine(t, r, http.MethodGet, "/raw", "", nil)
		if w.Code != http.StatusOK || w.Body.String() != "raw-body" || strings.Contains(w.Body.String(), `"code"`) {
			t.Fatalf("raw response = %d %q", w.Code, w.Body.String())
		}

		w = serveEngine(t, r, http.MethodPost, "/raw-any", "", nil)
		if w.Code != http.StatusOK || w.Body.String() != "raw-any" {
			t.Fatalf("raw-any response = %d %q", w.Code, w.Body.String())
		}

		for _, method := range []string{http.MethodGet, http.MethodDelete} {
			w = serveEngine(t, r, method, "/match", "", nil)
			env = decodeRoutingEnvelope(t, w.Body.Bytes())
			if env.Code != 0 || string(env.Data) != `"matched"` {
				t.Fatalf("%s /match response = %+v", method, env)
			}
		}
		w = serveEngine(t, r, http.MethodPatch, "/any", "", nil)
		env = decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `"any"` {
			t.Fatalf("PATCH /any response = %+v", env)
		}

		var matchRoute *Route
		for _, route := range r.routes {
			if route.path == "/match" {
				matchRoute = route
			}
		}
		if matchRoute == nil || strings.Join(matchRoute.methods, ",") != "GET,DELETE" {
			t.Fatalf("match route methods = %v", matchRoute)
		}
	})

	t.Run("group middleware order and derived scope", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		var order []string
		r.Use(func(c *gin.Context) {
			order = append(order, "root")
			c.Next()
		})
		api := r.Group("/api")
		api.Use(func(c *gin.Context) {
			order = append(order, "group")
			c.Next()
		})
		api.GET("/ok", func(c *web.Context) (any, error) {
			order = append(order, "handler")
			return "ok", nil
		})

		derived := api.Name("api.").Where("id", Constraint(func(string) bool { return true })).Timeout(time.Second).Without("missing")
		if api.namePrefix != "" || api.timeoutSet || len(api.wheres) != 0 || len(api.without) != 0 {
			t.Fatalf("derived scope mutated original group: %+v", api)
		}
		if derived.namePrefix != "api." || !derived.timeoutSet || derived.timeout != time.Second ||
			len(derived.wheres) != 1 || len(derived.without) != 1 {
			t.Fatalf("derived group = %+v", derived)
		}
		route := derived.GET("/users/:id", func(c *web.Context) (any, error) {
			return c.Param("id"), nil
		})
		if route.Name("show") != route || route.name != "api.show" {
			t.Fatalf("route name = %q", route.name)
		}
		if route.Middleware(func(c *gin.Context) { c.Next() }) != route ||
			route.Where("id", Constraint(func(string) bool { return true })) != route ||
			route.Timeout(2*time.Second) != route ||
			route.Without("missing") != route {
			t.Fatal("route chain methods should return the route")
		}
		if !route.timeoutSet || route.timeout != 2*time.Second || len(route.wheres) != 1 || len(route.middleware) != 1 {
			t.Fatalf("route scope = %+v", route)
		}
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}

		w := serveEngine(t, r, http.MethodGet, "/api/ok", "", nil)
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `"ok"` {
			t.Fatalf("response = %+v data=%s", env, env.Data)
		}
		if strings.Join(order, ",") != "root,group,handler" {
			t.Fatalf("middleware order = %v", order)
		}
	})

	t.Run("native gin escape hatches", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte("static"), 0o600); err != nil {
			t.Fatalf("write file: %v", err)
		}
		r.Engine.GET("/native", func(c *gin.Context) {
			c.String(http.StatusOK, "native")
		})
		r.Engine.Handle(http.MethodGet, "/gin-handle", func(c *gin.Context) {
			c.String(http.StatusOK, "gin-handle")
		})
		r.Engine.Static("/assets", dir)

		for path, want := range map[string]string{
			"/native":       "native",
			"/gin-handle":   "gin-handle",
			"/assets/f.txt": "static",
		} {
			w := serveEngine(t, r, http.MethodGet, path, "", nil)
			if w.Code != http.StatusOK || w.Body.String() != want {
				t.Fatalf("%s: status=%d body=%q", path, w.Code, w.Body.String())
			}
		}
	})

	t.Run("lazy build serves routes without explicit Build", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.GET("/lazy", func(c *web.Context) (any, error) {
			return "lazy", nil
		})
		w := serveEngine(t, r, http.MethodGet, "/lazy", "", nil)
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `"lazy"` {
			t.Fatalf("response = %+v data=%s", env, env.Data)
		}
	})

	t.Run("resource and fallback forwarding", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.Resource("/items", Resource{
			Index: func(c *web.Context) (any, error) { return "index", nil },
			Show:  func(c *web.Context) (any, error) { return c.Param("id"), nil },
			Update: func(c *web.Context) (any, error) {
				return "updated:" + c.Param("id"), nil
			},
		})
		r.Fallback(func(c *web.Context) (any, error) {
			return nil, web.NewBizError(40400, "missing")
		})
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}
		w := serveEngine(t, r, http.MethodGet, "/items", "", nil)
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `"index"` {
			t.Fatalf("index = %+v data=%s", env, env.Data)
		}
		w = serveEngine(t, r, http.MethodGet, "/items/7", "", nil)
		env = decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `"7"` {
			t.Fatalf("show = %+v data=%s", env, env.Data)
		}
		w = serveEngine(t, r, http.MethodPatch, "/items/7", "", nil)
		env = decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `"updated:7"` {
			t.Fatalf("update = %+v data=%s", env, env.Data)
		}
	})
}

func TestEngineRunBuildsRoutes(t *testing.T) {
	savedMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(savedMode) })

	handler := func(c *web.Context) (any, error) { return "ok", nil }

	t.Run("Run builds and registers routes before listening", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.GET("/ready", handler)

		err = r.Run("bad-address")
		if err == nil {
			t.Fatal("Run with invalid address should return an error")
		}
		if strings.Contains(err.Error(), "after Build") || strings.Contains(err.Error(), "/ready") {
			t.Fatalf("Run returned a build error for valid routes: %v", err)
		}
		if !r.built {
			t.Fatal("Run returned without calling Build")
		}
		w := httptest.NewRecorder()
		r.Engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ready", nil))
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `"ok"` {
			t.Fatalf("route registered by Run = %+v data=%s", env, env.Data)
		}
	})

	t.Run("Run returns Build error without listening", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.GET("/dup", handler)
		r.GET("/dup", handler)

		err = r.Run("bad-address")
		if err == nil || !strings.Contains(err.Error(), "/dup") {
			t.Fatalf("Run error = %v, want duplicate route Build error", err)
		}
		if !r.built {
			t.Fatal("Run returned without building")
		}
	})

	t.Run("Run surfaces late registration errors", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.GET("/ok", handler)
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}
		r.GET("/late", handler)

		err = r.Run("bad-address")
		if err == nil || !strings.Contains(err.Error(), "/late") || !strings.Contains(err.Error(), "after Build") {
			t.Fatalf("Run error = %v, want late registration error", err)
		}
	})

	t.Run("all listen entry points build before delegating", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		_ = ln.Close()
		cases := map[string]func(*Engine) error{
			"Run":         func(r *Engine) error { return r.Run("bad-address") },
			"RunTLS":      func(r *Engine) error { return r.RunTLS("bad-address", "cert.pem", "key.pem") },
			"RunUnix":     func(r *Engine) error { return r.RunUnix(filepath.Join(t.TempDir(), "missing", "routing.sock")) },
			"RunFd":       func(r *Engine) error { return r.RunFd(-1) },
			"RunListener": func(r *Engine) error { return r.RunListener(ln) },
			"RunQUIC":     func(r *Engine) error { return r.RunQUIC("bad-address", "cert.pem", "key.pem") },
		}
		for name, call := range cases {
			t.Run(name, func(t *testing.T) {
				logger, _ := newRoutingLogger()
				r, err := New(web.Config{Logger: logger})
				if err != nil {
					t.Fatalf("New: %v", err)
				}
				r.GET("/dup", handler)
				r.GET("/dup", handler)
				err = call(r)
				if err == nil || !strings.Contains(err.Error(), "/dup") {
					t.Fatalf("%s error = %v, want duplicate route Build error", name, err)
				}
				if !r.built {
					t.Fatalf("%s returned without building", name)
				}
			})
		}
	})
}
