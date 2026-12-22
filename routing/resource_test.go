package routing

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/yekern/gin-simple-framework/web"
)

func TestResource(t *testing.T) {
	savedMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(savedMode) })

	noop := func(c *web.Context) (any, error) { return nil, nil }

	t.Run("CRUD routes, names and parameter", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		api := r.Group("/api/v1").Name("api.")
		api.Resource("articles", Resource{
			Index:   func(c *web.Context) (any, error) { return "index", nil },
			Store:   func(c *web.Context) (any, error) { return "store", nil },
			Show:    func(c *web.Context) (any, error) { return c.Param("id"), nil },
			Update:  func(c *web.Context) (any, error) { return "update:" + c.Param("id"), nil },
			Destroy: func(c *web.Context) (any, error) { return "destroy", nil },
		})
		api.Resource("posts", Resource{
			Show:      func(c *web.Context) (any, error) { return c.Param("slug"), nil },
			Parameter: "slug",
		})
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}

		infos := r.Routes()
		want := []struct {
			methods string
			path    string
			name    string
		}{
			{"GET", "/api/v1/articles", "api.articles.index"},
			{"POST", "/api/v1/articles", "api.articles.store"},
			{"GET", "/api/v1/articles/:id", "api.articles.show"},
			{"PATCH,PUT", "/api/v1/articles/:id", "api.articles.update"},
			{"DELETE", "/api/v1/articles/:id", "api.articles.destroy"},
			{"GET", "/api/v1/posts/:slug", "api.posts.show"},
		}
		if len(infos) != len(want) {
			t.Fatalf("Routes len = %d: %+v", len(infos), infos)
		}
		for i, expected := range want {
			info := infos[i]
			if strings.Join(info.Methods, ",") != expected.methods || info.Path != expected.path || info.Name != expected.name {
				t.Fatalf("route[%d] = %+v, want %+v", i, info, expected)
			}
		}

		url, err := r.URL("api.articles.show", map[string]string{"id": "7"})
		if err != nil || url != "/api/v1/articles/7" {
			t.Fatalf("URL = %q, %v", url, err)
		}

		check := func(method, path, wantData string) {
			t.Helper()
			w := serveEngine(t, r, method, path, "", nil)
			env := decodeRoutingEnvelope(t, w.Body.Bytes())
			if env.Code != 0 || string(env.Data) != wantData {
				t.Fatalf("%s %s response = %+v data=%s", method, path, env, env.Data)
			}
		}
		check(http.MethodGet, "/api/v1/articles", `"index"`)
		check(http.MethodPost, "/api/v1/articles", `"store"`)
		check(http.MethodGet, "/api/v1/articles/7", `"7"`)
		check(http.MethodPut, "/api/v1/articles/7", `"update:7"`)
		check(http.MethodPatch, "/api/v1/articles/7", `"update:7"`)
		check(http.MethodDelete, "/api/v1/articles/7", `"destroy"`)
		check(http.MethodGet, "/api/v1/posts/hello-world", `"hello-world"`)
	})

	t.Run("nil actions are skipped", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.Resource("items", Resource{
			Index: func(c *web.Context) (any, error) { return "index", nil },
		})
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}
		infos := r.Routes()
		if len(infos) != 1 || infos[0].Name != "items.index" {
			t.Fatalf("Routes = %+v", infos)
		}
	})

	t.Run("invalid resource definitions fail Build", func(t *testing.T) {
		buildErr := func(setup func(r *Engine)) error {
			t.Helper()
			r, err := New(web.Config{})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			setup(r)
			return r.Build()
		}

		for _, name := range []string{"", "///"} {
			err := buildErr(func(r *Engine) {
				r.Resource(name, Resource{Index: noop})
			})
			if err == nil || !strings.Contains(err.Error(), "resource name") {
				t.Fatalf("empty resource name %q Build error = %v", name, err)
			}
		}

		for _, param := range []string{"1id", "bad-id", "bad name"} {
			err := buildErr(func(r *Engine) {
				r.Resource("users", Resource{Show: noop, Parameter: param})
			})
			if err == nil || !strings.Contains(err.Error(), "parameter") {
				t.Fatalf("invalid parameter %q Build error = %v", param, err)
			}
		}

		err := buildErr(func(r *Engine) {
			r.Resource("users", Resource{Show: noop})
			r.GET("/users/:id", noop)
		})
		if err == nil || !strings.Contains(err.Error(), "duplicate route") {
			t.Fatalf("resource conflict Build error = %v", err)
		}
	})
}

func TestNotFound(t *testing.T) {
	savedMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(savedMode) })

	t.Run("default 404 and 405 envelopes with global middleware", func(t *testing.T) {
		logger, buf := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.Use(web.RequestID(), web.AccessLog(logger))
		h := func(c *web.Context) (any, error) { return "ok", nil }
		r.POST("/only-post", h)
		r.PUT("/only-post", h)
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}

		w := serveEngine(t, r, http.MethodGet, "/missing", "", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("404 HTTP status = %d", w.Code)
		}
		if w.Header().Get("X-Request-ID") == "" {
			t.Fatal("404 response missing X-Request-ID from global middleware")
		}
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 40400 || env.Msg != "资源不存在" || string(env.Data) != "null" {
			t.Fatalf("404 response = %+v data=%s", env, env.Data)
		}

		w = serveEngine(t, r, http.MethodGet, "/only-post", "", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("405 HTTP status = %d", w.Code)
		}
		allow := w.Header().Get("Allow")
		if !strings.Contains(allow, "POST") || !strings.Contains(allow, "PUT") {
			t.Fatalf("Allow = %q, want POST and PUT", allow)
		}
		env = decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 40500 || env.Msg != "请求方法不允许" || string(env.Data) != "null" {
			t.Fatalf("405 response = %+v data=%s", env, env.Data)
		}

		logs := parseRoutingLogs(t, buf)
		var saw404, saw405, sawAccess bool
		for _, entry := range logs {
			if entry["component"] != "http" {
				continue
			}
			if entry["level"] == "WARN" && entry["code"] == float64(40400) {
				saw404 = true
			}
			if entry["level"] == "WARN" && entry["code"] == float64(40500) {
				saw405 = true
			}
			if entry["msg"] == "access" {
				sawAccess = true
			}
		}
		if !saw404 || !saw405 || !sawAccess {
			t.Fatalf("logs missing expected entries: 404=%v 405=%v access=%v logs=%v", saw404, saw405, sawAccess, logs)
		}
	})

	t.Run("global fallback and 405 not handled by fallback", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		h := func(c *web.Context) (any, error) { return "ok", nil }
		r.GET("/users", h)
		r.Fallback(func(c *web.Context) (any, error) {
			return nil, web.NewBizError(40400, "接口不存在: "+c.Param("fallback"))
		})
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}

		w := serveEngine(t, r, http.MethodGet, "/missing/path", "", nil)
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 40400 || env.Msg != "接口不存在: missing/path" || string(env.Data) != "null" {
			t.Fatalf("fallback response = %+v data=%s", env, env.Data)
		}

		w = serveEngine(t, r, http.MethodPost, "/users", "", nil)
		env = decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 40500 || env.Msg != "请求方法不允许" {
			t.Fatalf("405 response = %+v", env)
		}
	})

	t.Run("prefix fallback longest match and fallback parameter", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		respond := func(source string) web.DataHandlerFunc {
			return func(c *web.Context) (any, error) {
				return struct {
					Source string `json:"source"`
					Rest   string `json:"rest"`
				}{Source: source, Rest: c.Param("fallback")}, nil
			}
		}
		r.Fallback(respond("root"))
		api := r.Group("/api")
		api.Fallback(respond("api"))
		v1 := api.Group("/v1")
		v1.Fallback(respond("v1"))
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}

		cases := map[string]string{
			"/x/y":             `{"source":"root","rest":"x/y"}`,
			"/api/x/y":         `{"source":"api","rest":"x/y"}`,
			"/api/v1/users/7":  `{"source":"v1","rest":"users/7"}`,
			"/api/v1":          `{"source":"v1","rest":""}`,
			"/api/v2/x":        `{"source":"api","rest":"v2/x"}`,
			"/apix":            `{"source":"root","rest":"apix"}`,
			"/api/v1ish/other": `{"source":"api","rest":"v1ish/other"}`,
		}
		for path, want := range cases {
			w := serveEngine(t, r, http.MethodGet, path, "", nil)
			env := decodeRoutingEnvelope(t, w.Body.Bytes())
			if env.Code != 0 || string(env.Data) != want {
				t.Fatalf("%s response = %+v data=%s, want %s", path, env, env.Data, want)
			}
		}
	})

	t.Run("group fallback runs inherited middleware and Without", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		var order []string
		mw := func(name string) gin.HandlerFunc {
			return func(c *gin.Context) {
				order = append(order, name)
				c.Next()
			}
		}
		r.Use(mw("root"))
		api := r.Group("/api")
		api.UseNamed("auth", mw("auth"))
		api.Use(mw("audit"))
		api.Fallback(func(c *web.Context) (any, error) {
			order = append(order, "fallback")
			return "api:" + c.Param("fallback"), nil
		})
		public := api.Group("/public").Without("auth")
		public.Fallback(func(c *web.Context) (any, error) {
			order = append(order, "public-fallback")
			return "public:" + c.Param("fallback"), nil
		})
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}

		order = nil
		w := serveEngine(t, r, http.MethodGet, "/api/missing", "", nil)
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `"api:missing"` {
			t.Fatalf("api fallback response = %+v data=%s", env, env.Data)
		}
		if got := strings.Join(order, ","); got != "root,auth,audit,fallback" {
			t.Fatalf("api fallback order = %q", got)
		}

		order = nil
		w = serveEngine(t, r, http.MethodGet, "/api/public/missing", "", nil)
		env = decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `"public:missing"` {
			t.Fatalf("public fallback response = %+v data=%s", env, env.Data)
		}
		if got := strings.Join(order, ","); got != "root,audit,public-fallback" {
			t.Fatalf("public fallback order = %q", got)
		}
	})

	t.Run("constraint failure does not trigger custom fallback", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		var handlerCalls int
		r.GET("/users/:id", func(c *web.Context) (any, error) {
			handlerCalls++
			return c.Param("id"), nil
		}).Where("id", Number)
		r.Fallback(func(c *web.Context) (any, error) {
			return nil, web.NewBizError(40400, "custom fallback")
		})
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}
		w := serveEngine(t, r, http.MethodGet, "/users/abc", "", nil)
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 40400 || env.Msg != "资源不存在" || string(env.Data) != "null" || handlerCalls != 0 {
			t.Fatalf("response = %+v data=%s calls=%d", env, env.Data, handlerCalls)
		}
	})

	t.Run("fallback clears stale partial-match params", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.GET("/files/:fallback", func(c *web.Context) (any, error) {
			return c.Param("fallback"), nil
		})
		r.Fallback(func(c *web.Context) (any, error) {
			return c.Param("fallback"), nil
		})
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}

		w := serveEngine(t, r, http.MethodGet, "/files/abc", "", nil)
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `"abc"` {
			t.Fatalf("matched route response = %+v data=%s", env, env.Data)
		}

		w = serveEngine(t, r, http.MethodGet, "/files/abc/other", "", nil)
		env = decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `"files/abc/other"` {
			t.Fatalf("fallback response = %+v data=%s, want remaining path", env, env.Data)
		}
	})

	t.Run("parameterized fallback prefixes fail Build", func(t *testing.T) {
		for _, prefix := range []string{"/api/:version", "/files/*path"} {
			r, err := New(web.Config{})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			r.Group(prefix).Fallback(func(c *web.Context) (any, error) { return nil, nil })
			err = r.Build()
			if err == nil || !strings.Contains(err.Error(), "prefix") || !strings.Contains(err.Error(), "parameters") {
				t.Fatalf("Build error for prefix %q = %v", prefix, err)
			}
		}
	})

	t.Run("fallback uses configured debug logger", func(t *testing.T) {
		logger, buf := newRoutingLogger()
		r, err := New(web.Config{Debug: true, Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		api := r.Group("/api")
		api.Fallback(func(c *web.Context) (any, error) {
			return nil, errors.New("fallback detail")
		})
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}
		w := serveEngine(t, r, http.MethodGet, "/api/missing", "", nil)
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 50000 || env.Msg != "fallback detail" {
			t.Fatalf("response = %+v", env)
		}
		logs := parseRoutingLogs(t, buf)
		if len(logs) == 0 || logs[0]["component"] != "http" || logs[0]["level"] != "ERROR" ||
			!strings.Contains(toString(logs[0]["error"]), "fallback detail") {
			t.Fatalf("logs = %v", logs)
		}
	})
}
