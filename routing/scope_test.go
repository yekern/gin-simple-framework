package routing

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yekern/gin-simple-framework/web"
)

func plainHandler(value string, calls *int) web.DataHandlerFunc {
	return func(c *web.Context) (any, error) {
		if calls != nil {
			*calls++
		}
		if value != "" {
			return value, nil
		}
		return c.Param("value"), nil
	}
}

func TestConstraints(t *testing.T) {
	savedMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(savedMode) })

	t.Run("builtin and custom constraints", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		var calls int
		h := plainHandler("ok", &calls)
		r.GET("/num/:value", h).Where("value", Number)
		r.GET("/alpha/:value", h).Where("value", Alpha)
		r.GET("/alnum/:value", h).Where("value", AlphaNumeric)
		r.GET("/uuid/:value", h).Where("value", UUID)
		r.GET("/ulid/:value", h).Where("value", ULID)
		r.GET("/in/:value", h).Where("value", In("red", "blue"))
		r.GET("/re/:value", h).Where("value", Matches(`^[a-z]{2}\d{2}$`))
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}

		cases := []struct {
			path string
			ok   bool
		}{
			{"/num/123", true},
			{"/num/12a", false},
			{"/alpha/abcXYZ", true},
			{"/alpha/ab1", false},
			{"/alnum/abc123", true},
			{"/alnum/abc-1", false},
			{"/uuid/550e8400-e29b-41d4-a716-446655440000", true},
			{"/uuid/550e8400e29b41d4a716446655440000", false},
			{"/ulid/01ARZ3NDEKTSV4RRFFQ69G5FAV", true},
			{"/ulid/01arz3ndektsv4rrffq69g5fav", false},
			{"/ulid/01ARZ3NDEKTSV4RRFFQ69G5FA", false},
			{"/in/red", true},
			{"/in/green", false},
			{"/re/ab12", true},
			{"/re/abc12", false},
		}
		for _, tc := range cases {
			calls = 0
			w := serveEngine(t, r, http.MethodGet, tc.path, "", nil)
			env := decodeRoutingEnvelope(t, w.Body.Bytes())
			if tc.ok {
				if env.Code != 0 || env.Msg != "success" || string(env.Data) != `"ok"` || calls != 1 {
					t.Fatalf("%s valid response = %+v calls=%d", tc.path, env, calls)
				}
				continue
			}
			if env.Code != 40400 || env.Msg != "资源不存在" || string(env.Data) != "null" || calls != 0 {
				t.Fatalf("%s invalid response = %+v data=%s calls=%d", tc.path, env, env.Data, calls)
			}
		}
	})

	t.Run("group scope, inherited subgroups, override and missing param", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		files := r.Group("/files").Where("name", Matches(`^[a-z0-9._-]+$`)).Where("id", Number)
		files.GET("/list", func(c *web.Context) (any, error) { return "list", nil })
		files.GET("/:name", func(c *web.Context) (any, error) {
			return c.Param("name"), nil
		})
		files.Group("/sub").GET("/:name", func(c *web.Context) (any, error) {
			return c.Param("name"), nil
		})
		files.GET("/item/:id", func(c *web.Context) (any, error) {
			return c.Param("id"), nil
		})
		files.GET("/override/:id", func(c *web.Context) (any, error) {
			return c.Param("id"), nil
		}).Where("id", Alpha)
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}

		check := func(path string, wantOK bool, wantData string) {
			t.Helper()
			w := serveEngine(t, r, http.MethodGet, path, "", nil)
			env := decodeRoutingEnvelope(t, w.Body.Bytes())
			if wantOK {
				if env.Code != 0 || string(env.Data) != wantData {
					t.Fatalf("%s response = %+v data=%s", path, env, env.Data)
				}
				return
			}
			if env.Code != 40400 || env.Msg != "资源不存在" || string(env.Data) != "null" {
				t.Fatalf("%s response = %+v data=%s", path, env, env.Data)
			}
		}
		check("/files/list", true, `"list"`)
		check("/files/a_b.txt", true, `"a_b.txt"`)
		check("/files/Bad!", false, "")
		check("/files/sub/ok.name", true, `"ok.name"`)
		check("/files/sub/Bad!", false, "")
		check("/files/item/42", true, `"42"`)
		check("/files/item/x", false, "")
		check("/files/override/abc", true, `"abc"`)
		check("/files/override/42", false, "")
	})

	t.Run("middleware runs before constraint check and handler does not", func(t *testing.T) {
		logger, buf := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		var order []string
		r.Use(func(c *gin.Context) {
			order = append(order, "root")
			c.Next()
		})
		g := r.Group("/api")
		g.Use(func(c *gin.Context) {
			order = append(order, "group")
			c.Next()
		})
		g.GET("/users/:id", func(c *web.Context) (any, error) {
			order = append(order, "handler")
			return c.Param("id"), nil
		}).Middleware(func(c *gin.Context) {
			order = append(order, "route")
			c.Next()
		}).Where("id", Number)
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}

		w := serveEngine(t, r, http.MethodGet, "/api/users/abc", "", nil)
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 40400 || env.Msg != "资源不存在" || string(env.Data) != "null" {
			t.Fatalf("response = %+v data=%s", env, env.Data)
		}
		if strings.Join(order, ",") != "root,group,route" {
			t.Fatalf("order = %v, want middleware only", order)
		}
		logs := parseRoutingLogs(t, buf)
		if len(logs) != 1 || logs[0]["component"] != "http" || logs[0]["code"] != float64(40400) || logs[0]["level"] != "WARN" {
			t.Fatalf("logs = %v", logs)
		}
	})

	t.Run("constraint applies to raw Handle routes", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.Handle(http.MethodGet, "/raw/:id", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			_, _ = io.WriteString(w, "raw")
		})).Where("id", Number)
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}
		w := serveEngine(t, r, http.MethodGet, "/raw/7", "", nil)
		if w.Body.String() != "raw" {
			t.Fatalf("valid raw body = %q", w.Body.String())
		}
		w = serveEngine(t, r, http.MethodGet, "/raw/x", "", nil)
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 40400 || env.Msg != "资源不存在" || string(env.Data) != "null" {
			t.Fatalf("invalid raw response = %+v data=%s", env, env.Data)
		}
	})

	t.Run("wildcard constraint receives path without leading slash", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.GET("/tail/*path", func(c *web.Context) (any, error) {
			return c.Param("path"), nil
		}).Where("path", In("a/b"))
		r.GET("/numtail/*path", func(c *web.Context) (any, error) {
			return c.Param("path"), nil
		}).Where("path", Number)
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}

		w := serveEngine(t, r, http.MethodGet, "/tail/a/b", "", nil)
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `"/a/b"` {
			t.Fatalf("valid wildcard response = %+v data=%s", env, env.Data)
		}
		w = serveEngine(t, r, http.MethodGet, "/tail/c", "", nil)
		env = decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 40400 || env.Msg != "资源不存在" {
			t.Fatalf("invalid wildcard response = %+v", env)
		}
		w = serveEngine(t, r, http.MethodGet, "/numtail/123", "", nil)
		env = decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `"/123"` {
			t.Fatalf("valid numeric wildcard response = %+v data=%s", env, env.Data)
		}
		w = serveEngine(t, r, http.MethodGet, "/numtail/12/34", "", nil)
		env = decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 40400 || env.Msg != "资源不存在" {
			t.Fatalf("invalid numeric wildcard response = %+v", env)
		}
	})

	t.Run("invalid constraints fail Build", func(t *testing.T) {
		h := func(c *web.Context) (any, error) { return nil, nil }
		buildErr := func(setup func(r *Engine)) error {
			t.Helper()
			r, err := New(web.Config{})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			setup(r)
			return r.Build()
		}

		err := buildErr(func(r *Engine) {
			r.GET("/users/:id", h).Where("id", Matches("["))
		})
		if err == nil || !strings.Contains(err.Error(), "Matches") {
			t.Fatalf("invalid route Match error = %v", err)
		}

		err = buildErr(func(r *Engine) {
			r.Group("/files").Where("name", Matches("[")).GET("/:name", h)
		})
		if err == nil || !strings.Contains(err.Error(), "Matches") {
			t.Fatalf("invalid group Match error = %v", err)
		}

		err = buildErr(func(r *Engine) {
			r.Group("/files").Where("name", Matches("[")).GET("/list", h)
		})
		if err != nil {
			t.Fatalf("unused group invalid Match should be ignored: %v", err)
		}

		err = buildErr(func(r *Engine) {
			r.GET("/users/:id", h).Where("id", nil)
		})
		if err == nil || !strings.Contains(err.Error(), "nil constraint") {
			t.Fatalf("nil route constraint error = %v", err)
		}

		err = buildErr(func(r *Engine) {
			r.Group("/users").Where("id", nil).GET("/:id", h)
		})
		if err == nil || !strings.Contains(err.Error(), "nil constraint") {
			t.Fatalf("nil group constraint error = %v", err)
		}

		err = buildErr(func(r *Engine) {
			r.GET("/users", h).Where("id", Number)
		})
		if err == nil || !strings.Contains(err.Error(), "Where") {
			t.Fatalf("missing param error = %v", err)
		}
	})
}

func TestTimeout(t *testing.T) {
	savedMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(savedMode) })

	t.Run("group timeout and route override return 50400", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		waitCtx := func(c *web.Context) (any, error) {
			<-c.Request.Context().Done()
			return nil, c.Request.Context().Err()
		}
		group := r.Group("/slow").Timeout(5 * time.Second)
		group.GET("/inherit", waitCtx)
		group.GET("/route", waitCtx).Timeout(20 * time.Millisecond)
		nested := group.Group("/nested").Timeout(20 * time.Millisecond)
		nested.GET("/inner", waitCtx)
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}

		for _, path := range []string{"/slow/route", "/slow/nested/inner"} {
			start := time.Now()
			w := serveEngine(t, r, http.MethodGet, path, "", nil)
			env := decodeRoutingEnvelope(t, w.Body.Bytes())
			if env.Code != 50400 || env.Msg != "请求超时" || string(env.Data) != "null" {
				t.Fatalf("%s response = %+v data=%s", path, env, env.Data)
			}
			if elapsed := time.Since(start); elapsed > 2*time.Second {
				t.Fatalf("%s took %s, timeout override not applied", path, elapsed)
			}
		}
	})

	t.Run("handler exceeding deadline without writing gets 50400", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.Handle(http.MethodGet, "/raw", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			<-req.Context().Done()
		})).Timeout(20 * time.Millisecond)
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}
		w := serveEngine(t, r, http.MethodGet, "/raw", "", nil)
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 50400 || env.Msg != "请求超时" || string(env.Data) != "null" {
			t.Fatalf("response = %+v data=%s", env, env.Data)
		}
	})

	t.Run("already written response is not rewritten", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.GET("/written", func(c *web.Context) (any, error) {
			time.Sleep(40 * time.Millisecond)
			c.JSON(http.StatusCreated, gin.H{"raw": true})
			return nil, nil
		}).Timeout(20 * time.Millisecond)
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}
		w := serveEngine(t, r, http.MethodGet, "/written", "", nil)
		if w.Code != http.StatusCreated || w.Body.String() != `{"raw":true}` {
			t.Fatalf("response = %d %q", w.Code, w.Body.String())
		}
	})

	t.Run("Timeout(0) clears inherited timeout", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		g := r.Group("/t").Timeout(20 * time.Millisecond)
		g.GET("/cleared", func(c *web.Context) (any, error) {
			time.Sleep(40 * time.Millisecond)
			_, hasDeadline := c.Request.Context().Deadline()
			return struct {
				HasDeadline bool `json:"has_deadline"`
			}{HasDeadline: hasDeadline}, nil
		}).Timeout(0)
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}
		w := serveEngine(t, r, http.MethodGet, "/t/cleared", "", nil)
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `{"has_deadline":false}` {
			t.Fatalf("response = %+v data=%s", env, env.Data)
		}
	})
}

func TestWithout(t *testing.T) {
	savedMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(savedMode) })

	recorder := func(order *[]string, name string) gin.HandlerFunc {
		return func(c *gin.Context) {
			*order = append(*order, name)
			c.Next()
		}
	}

	t.Run("route and group exclusions keep order", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		var order []string
		handler := func(c *web.Context) (any, error) {
			order = append(order, "handler")
			return "ok", nil
		}
		r.Use(recorder(&order, "root"))
		r.UseNamed("auth", recorder(&order, "auth1"), recorder(&order, "auth2"))
		api := r.Group("/api")
		api.Use(recorder(&order, "group"))
		api.UseNamed("audit", recorder(&order, "audit"))
		api.UseNamed("trace", recorder(&order, "trace"))
		api.GET("/public", handler).Without("auth")
		api.GET("/both", handler)
		api.GET("/no-audit", handler).Without("audit", "unknown")
		api.GET("/plain", handler).Middleware(recorder(&order, "route"))
		derived := api.Without("audit")
		derived.GET("/derived", handler)
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}

		check := func(path, wantOrder string) {
			t.Helper()
			order = nil
			w := serveEngine(t, r, http.MethodGet, path, "", nil)
			env := decodeRoutingEnvelope(t, w.Body.Bytes())
			if env.Code != 0 || string(env.Data) != `"ok"` {
				t.Fatalf("%s response = %+v data=%s", path, env, env.Data)
			}
			if got := strings.Join(order, ","); got != wantOrder {
				t.Fatalf("%s order = %q, want %q", path, got, wantOrder)
			}
		}
		check("/api/public", "root,group,audit,trace,handler")
		check("/api/both", "root,auth1,auth2,group,audit,trace,handler")
		check("/api/no-audit", "root,auth1,auth2,group,trace,handler")
		check("/api/plain", "root,auth1,auth2,group,audit,trace,route,handler")
		check("/api/derived", "root,auth1,auth2,group,trace,handler")

		byPath := make(map[string]RouteInfo)
		for _, info := range r.Routes() {
			byPath[info.Path] = info
		}
		if got := strings.Join(byPath["/api/public"].Middleware, ","); got != "audit,trace" {
			t.Fatalf("/api/public named middleware = %q", got)
		}
		if got := strings.Join(byPath["/api/both"].Middleware, ","); got != "auth,audit,trace" {
			t.Fatalf("/api/both named middleware = %q", got)
		}
		if got := strings.Join(byPath["/api/derived"].Middleware, ","); got != "auth,trace" {
			t.Fatalf("/api/derived named middleware = %q", got)
		}
	})

	t.Run("unnamed middleware cannot be excluded", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		var order []string
		h := func(c *web.Context) (any, error) {
			order = append(order, "handler")
			return "ok", nil
		}
		g := r.Group("/g", recorder(&order, "path"))
		g.Use(recorder(&order, "plain"))
		g.GET("/x", h).Without("plain", "path")
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}
		order = nil
		w := serveEngine(t, r, http.MethodGet, "/g/x", "", nil)
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `"ok"` {
			t.Fatalf("response = %+v data=%s", env, env.Data)
		}
		if got := strings.Join(order, ","); got != "path,plain,handler" {
			t.Fatalf("order = %q", got)
		}
	})

	t.Run("empty UseNamed is a no-op", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.UseNamed("auth")
		r.UseNamed("auth")
		r.GET("/x", func(c *web.Context) (any, error) { return "ok", nil })
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}
		infos := r.Routes()
		if len(infos) != 1 || len(infos[0].Middleware) != 0 {
			t.Fatalf("Routes = %+v, want no phantom named middleware", infos)
		}
		w := serveEngine(t, r, http.MethodGet, "/x", "", nil)
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `"ok"` {
			t.Fatalf("response = %+v data=%s", env, env.Data)
		}
	})

	t.Run("excluded duplicate names do not fail Build", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		var order []string
		noop := func(name string) gin.HandlerFunc {
			return func(c *gin.Context) {
				order = append(order, name)
				c.Next()
			}
		}
		r.UseNamed("auth", noop("auth-root"))
		g := r.Group("/g")
		g.UseNamed("auth", noop("auth-group"))
		g.GET("/public", func(c *web.Context) (any, error) {
			order = append(order, "handler")
			return "ok", nil
		}).Without("auth")
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}
		w := serveEngine(t, r, http.MethodGet, "/g/public", "", nil)
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `"ok"` {
			t.Fatalf("response = %+v data=%s", env, env.Data)
		}
		if got := strings.Join(order, ","); got != "handler" {
			t.Fatalf("order = %q, want only handler", got)
		}
	})

	t.Run("invalid and duplicate names fail Build", func(t *testing.T) {
		h := func(c *web.Context) (any, error) { return nil, nil }
		noop := func(c *gin.Context) { c.Next() }
		buildErr := func(setup func(r *Engine)) error {
			t.Helper()
			r, err := New(web.Config{})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			setup(r)
			return r.Build()
		}

		for _, setup := range []func(r *Engine){
			func(r *Engine) { r.UseNamed("", noop).GET("/x", h) },
			func(r *Engine) { r.UseNamed("Auth", noop).GET("/x", h) },
			func(r *Engine) { r.Group("/g").UseNamed("-bad", noop).GET("/x", h) },
			func(r *Engine) { r.GET("/x", h).Without("") },
			func(r *Engine) { r.GET("/x", h).Without("Bad") },
			func(r *Engine) { r.Group("/g").Without("").GET("/x", h) },
		} {
			err := buildErr(setup)
			if err == nil || !strings.Contains(err.Error(), "invalid") {
				t.Fatalf("Build error = %v, want invalid middleware name", err)
			}
		}

		for _, setup := range []func(r *Engine){
			func(r *Engine) {
				r.UseNamed("auth", noop)
				r.Group("/g").UseNamed("auth", noop).GET("/x", h)
			},
			func(r *Engine) {
				api := r.Group("/api")
				api.UseNamed("auth", noop)
				api.UseNamed("auth", noop)
				api.GET("/x", h)
			},
		} {
			err := buildErr(setup)
			if err == nil || !strings.Contains(err.Error(), "duplicate named middleware") {
				t.Fatalf("Build error = %v, want duplicate named middleware", err)
			}
		}

		err := buildErr(func(r *Engine) {
			r.UseNamed("api.auth-1", noop)
			r.GET("/x", h).Without("api.auth-1", "unknown")
		})
		if err != nil {
			t.Fatalf("valid names should build: %v", err)
		}
	})
}

func TestMiddlewareRegistrationOrder(t *testing.T) {
	savedMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(savedMode) })

	recorder := func(order *[]string, name string) gin.HandlerFunc {
		return func(c *gin.Context) {
			*order = append(*order, name)
			c.Next()
		}
	}

	t.Run("root Use after fallback registration applies once", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		var order []string
		r.Fallback(func(c *web.Context) (any, error) {
			order = append(order, "fallback")
			return "fb:" + c.Param("fallback"), nil
		})
		r.Use(recorder(&order, "root"))
		r.UseNamed("auth", recorder(&order, "auth"))
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}

		w := serveEngine(t, r, http.MethodGet, "/missing", "", nil)
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `"fb:missing"` {
			t.Fatalf("fallback response = %+v data=%s", env, env.Data)
		}
		if got := strings.Join(order, ","); got != "root,auth,fallback" {
			t.Fatalf("order = %q, want root,auth,fallback", got)
		}
	})

	t.Run("group and root Use after route registration apply to existing routes", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		var order []string
		handler := func(c *web.Context) (any, error) {
			order = append(order, "handler")
			return "ok", nil
		}
		api := r.Group("/api")
		v1 := api.Group("/v1")
		named := api.Name("api.")
		api.GET("/items", handler)
		v1.GET("/items", handler)
		named.GET("/named", handler)
		r.GET("/late-root", handler)
		api.Use(recorder(&order, "group"))
		api.UseNamed("audit", recorder(&order, "audit"))
		r.Use(recorder(&order, "root"))
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}

		for _, path := range []string{"/api/items", "/api/v1/items", "/api/named"} {
			order = nil
			w := serveEngine(t, r, http.MethodGet, path, "", nil)
			env := decodeRoutingEnvelope(t, w.Body.Bytes())
			if env.Code != 0 || string(env.Data) != `"ok"` {
				t.Fatalf("%s response = %+v data=%s", path, env, env.Data)
			}
			if got := strings.Join(order, ","); got != "root,group,audit,handler" {
				t.Fatalf("%s order = %q, want root,group,audit,handler", path, got)
			}
		}

		order = nil
		w := serveEngine(t, r, http.MethodGet, "/late-root", "", nil)
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `"ok"` {
			t.Fatalf("root route response = %+v data=%s", env, env.Data)
		}
		if got := strings.Join(order, ","); got != "root,handler" {
			t.Fatalf("root route order = %q, want root,handler", got)
		}
	})

	t.Run("fallback runs root and group chain once in order", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		var order []string
		r.Use(recorder(&order, "root"))
		api := r.Group("/api")
		api.Use(recorder(&order, "api"))
		api.Fallback(func(c *web.Context) (any, error) {
			order = append(order, "fallback")
			return "api:" + c.Param("fallback"), nil
		})
		r.Use(recorder(&order, "late-root"))
		api.Use(recorder(&order, "late-api"))
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}

		w := serveEngine(t, r, http.MethodGet, "/api/missing", "", nil)
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `"api:missing"` {
			t.Fatalf("fallback response = %+v data=%s", env, env.Data)
		}
		if got := strings.Join(order, ","); got != "root,late-root,api,late-api,fallback" {
			t.Fatalf("order = %q, want root,late-root,api,late-api,fallback", got)
		}
	})
}
