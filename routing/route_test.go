package routing

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yekern/gin-simple-framework/web"
)

func TestRouteWrap(t *testing.T) {
	savedMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(savedMode) })

	t.Run("GET and POST envelope and raw responses", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.GET("/ok", func(c *web.Context) (any, error) {
			return struct {
				Name string `json:"name"`
			}{Name: "tom"}, nil
		})
		r.POST("/biz", func(c *web.Context) (any, error) {
			return nil, web.NewBizError(10001, "用户名已存在")
		})
		r.GET("/written", func(c *web.Context) (any, error) {
			c.JSON(http.StatusCreated, gin.H{"raw": true})
			return nil, nil
		})
		r.GET("/fail", func(c *web.Context) (any, error) {
			return nil, errors.New("secret detail")
		})
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}

		w := serveEngine(t, r, http.MethodGet, "/ok", "", nil)
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || env.Msg != "success" || string(env.Data) != `{"name":"tom"}` {
			t.Fatalf("ok response = %+v data=%s", env, env.Data)
		}

		w = serveEngine(t, r, http.MethodPost, "/biz", "", nil)
		env = decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 10001 || env.Msg != "用户名已存在" || string(env.Data) != "null" {
			t.Fatalf("biz response = %+v data=%s", env, env.Data)
		}

		w = serveEngine(t, r, http.MethodGet, "/written", "", nil)
		if w.Code != http.StatusCreated || w.Body.String() != `{"raw":true}` {
			t.Fatalf("written response = %d %q", w.Code, w.Body.String())
		}

		w = serveEngine(t, r, http.MethodGet, "/fail", "", nil)
		env = decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 50000 || env.Msg != "系统内部错误" || strings.Contains(w.Body.String(), "secret detail") {
			t.Fatalf("fail response = %+v body=%s", env, w.Body.String())
		}
	})

	t.Run("Match multiple and empty methods", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.Match([]string{"GET", "POST"}, "/multi", func(c *web.Context) (any, error) {
			return "multi", nil
		})
		r.Match(nil, "/all", func(c *web.Context) (any, error) {
			return "all", nil
		})
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			w := serveEngine(t, r, method, "/multi", "", nil)
			env := decodeRoutingEnvelope(t, w.Body.Bytes())
			if env.Code != 0 || string(env.Data) != `"multi"` {
				t.Fatalf("%s /multi response = %+v", method, env)
			}
		}
		for _, method := range []string{http.MethodGet, http.MethodPatch} {
			w := serveEngine(t, r, method, "/all", "", nil)
			env := decodeRoutingEnvelope(t, w.Body.Bytes())
			if env.Code != 0 || string(env.Data) != `"all"` {
				t.Fatalf("%s /all response = %+v", method, env)
			}
		}
	})

	t.Run("Handle raw handler is not enveloped", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.Handle(http.MethodGet, "/raw", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "raw")
		}))
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}
		w := serveEngine(t, r, http.MethodGet, "/raw", "", nil)
		if w.Code != http.StatusOK || w.Body.String() != "raw" || strings.Contains(w.Body.String(), `"code"`) {
			t.Fatalf("raw response = %d %q", w.Code, w.Body.String())
		}
	})
}

func TestRouteChain(t *testing.T) {
	savedMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(savedMode) })

	t.Run("chaining, old style and middleware order", func(t *testing.T) {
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
		route := api.GET("/x/:id", func(c *web.Context) (any, error) {
			order = append(order, "handler")
			return c.Param("id"), nil
		}).Name("x").Middleware(func(c *gin.Context) {
			order = append(order, "route")
			c.Next()
		}).Where("id", Constraint(func(string) bool { return true })).Timeout(time.Second).Without("missing")
		if route == nil {
			t.Fatal("route is nil")
		}
		// Old style ignoring return values remains valid.
		api.GET("/old", func(c *web.Context) (any, error) {
			return "old", nil
		})
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}

		order = nil
		w := serveEngine(t, r, http.MethodGet, "/api/x/42", "", nil)
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `"42"` {
			t.Fatalf("chain response = %+v", env)
		}
		if strings.Join(order, ",") != "root,group,route,handler" {
			t.Fatalf("middleware order = %v", order)
		}

		w = serveEngine(t, r, http.MethodGet, "/api/old", "", nil)
		env = decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `"old"` {
			t.Fatalf("old style response = %+v", env)
		}
	})

	t.Run("Timeout(0) clears inherited timeout", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		g := r.Group("/t").Timeout(50 * time.Millisecond)
		g.GET("/inherit", func(c *web.Context) (any, error) {
			_, ok := c.Request.Context().Deadline()
			return struct {
				HasDeadline bool `json:"has_deadline"`
			}{HasDeadline: ok}, nil
		})
		g.GET("/cleared", func(c *web.Context) (any, error) {
			_, ok := c.Request.Context().Deadline()
			return struct {
				HasDeadline bool `json:"has_deadline"`
			}{HasDeadline: ok}, nil
		}).Timeout(0)
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}

		w := serveEngine(t, r, http.MethodGet, "/t/inherit", "", nil)
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `{"has_deadline":true}` {
			t.Fatalf("inherited response = %+v data=%s", env, env.Data)
		}
		w = serveEngine(t, r, http.MethodGet, "/t/cleared", "", nil)
		env = decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `{"has_deadline":false}` {
			t.Fatalf("cleared response = %+v data=%s", env, env.Data)
		}
	})

	t.Run("negative timeouts fail Build", func(t *testing.T) {
		handler := func(c *web.Context) (any, error) { return nil, nil }

		r, err := New(web.Config{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.GET("/bad", handler).Timeout(-time.Second)
		if err := r.Build(); err == nil || !strings.Contains(err.Error(), "timeout") {
			t.Fatalf("route negative timeout Build error = %v", err)
		}

		r, err = New(web.Config{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.Group("/bad").Timeout(-time.Second).GET("/x", handler)
		if err := r.Build(); err == nil || !strings.Contains(err.Error(), "timeout") {
			t.Fatalf("group negative timeout Build error = %v", err)
		}
	})

	t.Run("registration after Build is ignored and next Build errors", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.GET("/first", func(c *web.Context) (any, error) { return "first", nil })
		if err := r.Build(); err != nil {
			t.Fatalf("first Build: %v", err)
		}
		r.GET("/late", func(c *web.Context) (any, error) { return "late", nil })
		err = r.Build()
		if err == nil || !strings.Contains(err.Error(), "/late") {
			t.Fatalf("second Build error = %v", err)
		}
		infos := r.Routes()
		if len(infos) != 1 || infos[0].Path != "/first" {
			t.Fatalf("Routes = %+v", infos)
		}
	})
}

func TestNamedRoutes(t *testing.T) {
	savedMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(savedMode) })

	noop := func(c *gin.Context) { c.Next() }
	logger, _ := newRoutingLogger()
	r, err := New(web.Config{Logger: logger})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	r.UseNamed("root", noop)
	api := r.Group("/api/v1").Name("api.")
	api.UseNamed("auth", noop)
	api.UseNamed("audit", noop)
	api.GET("/users/:id", func(c *web.Context) (any, error) { return c.Param("id"), nil }).Name("users.show").Without("audit")
	api.Match([]string{"put", "patch", "PUT"}, "/users/:id", func(c *web.Context) (any, error) { return "updated", nil }).Name("users.update")
	api.GET("/files/*path", func(c *web.Context) (any, error) { return c.Param("path"), nil }).Name("files.get")
	api.ANY("/any", func(c *web.Context) (any, error) { return "any", nil }).Name("any")
	api.Handle("", "/raw", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = io.WriteString(w, "raw")
	})).Name("raw")
	api.Group("/v2").Name("v2.").GET("/ping", func(c *web.Context) (any, error) { return "pong", nil }).Name("ping")

	before := r.Routes()
	if len(before) != 6 {
		t.Fatalf("Routes before Build len = %d: %+v", len(before), before)
	}
	wantURL := "/api/v1/users/a%2Fb%20c"
	urlBefore, err := r.URL("api.users.show", map[string]string{"id": "a/b c"})
	if err != nil || urlBefore != wantURL {
		t.Fatalf("URL before Build = %q, %v", urlBefore, err)
	}
	wildcardBefore, err := r.URL("api.files.get", map[string]string{"path": "a/b c/d"})
	if err != nil || wildcardBefore != "/api/v1/files/a/b%20c/d" {
		t.Fatalf("wildcard URL before Build = %q, %v", wildcardBefore, err)
	}
	if _, err := r.URL("api.missing", nil); err == nil {
		t.Fatal("URL unknown name should error before Build")
	}
	if _, err := r.URL("api.users.show", nil); err == nil {
		t.Fatal("URL missing param should error before Build")
	}

	if err := r.Build(); err != nil {
		t.Fatalf("Build: %v", err)
	}
	after := r.Routes()
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("Routes changed across Build:\nbefore=%+v\nafter=%+v", before, after)
	}

	byName := make(map[string]RouteInfo, len(after))
	for _, info := range after {
		byName[info.Name] = info
	}
	if got := byName["api.v2.ping"].Path; got != "/api/v1/v2/ping" {
		t.Fatalf("nested name prefix route path = %q", got)
	}
	show := byName["api.users.show"]
	if show.Path != "/api/v1/users/:id" || strings.Join(show.Methods, ",") != "GET" ||
		strings.Join(show.Middleware, ",") != "root,auth" {
		t.Fatalf("users.show info = %+v", show)
	}
	update := byName["api.users.update"]
	if update.Path != "/api/v1/users/:id" || strings.Join(update.Methods, ",") != "PATCH,PUT" ||
		strings.Join(update.Middleware, ",") != "root,auth,audit" {
		t.Fatalf("users.update info = %+v", update)
	}
	if anyInfo := byName["api.any"]; strings.Join(anyInfo.Methods, ",") != "*" {
		t.Fatalf("any info = %+v", anyInfo)
	}
	if rawInfo := byName["api.raw"]; strings.Join(rawInfo.Methods, ",") != "*" {
		t.Fatalf("raw info = %+v", rawInfo)
	}

	urlAfter, err := r.URL("api.users.show", map[string]string{"id": "a/b c"})
	if err != nil || urlAfter != wantURL {
		t.Fatalf("URL after Build = %q, %v", urlAfter, err)
	}
	wildcardAfter, err := r.URL("api.files.get", map[string]string{"path": "a/b c/d"})
	if err != nil || wildcardAfter != wildcardBefore {
		t.Fatalf("wildcard URL after Build = %q, %v", wildcardAfter, err)
	}
	if _, err := r.URL("api.missing", nil); err == nil {
		t.Fatal("URL unknown name should error after Build")
	}
	if _, err := r.URL("api.users.show", nil); err == nil {
		t.Fatal("URL missing param should error after Build")
	}

	dup, err := New(web.Config{Logger: logger})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	handler := func(c *web.Context) (any, error) { return nil, nil }
	dup.GET("/a", handler).Name("same")
	dup.GET("/b", handler).Name("same")
	if _, err := dup.URL("same", nil); err == nil {
		t.Fatal("URL duplicate name should error")
	}
	if err := dup.Build(); err == nil || !strings.Contains(err.Error(), "same") {
		t.Fatalf("Build duplicate name error = %v", err)
	}
}

func TestRouteCode(t *testing.T) {
	savedMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(savedMode) })

	noop := func(c *gin.Context) { c.Next() }
	logger, _ := newRoutingLogger()
	r, err := New(web.Config{Logger: logger})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	r.UseNamed("root", noop)
	api := r.Group("/api/v1").Name("api.")
	handler := func(c *web.Context) (any, error) { return c.Param("id"), nil }
	show := api.GET("/users/:id", handler).Name("users.show").Code("users.view")
	if show == nil || show.code != "users.view" {
		t.Fatalf("route code = %v", show)
	}
	api.POST("/users", func(c *web.Context) (any, error) { return nil, nil }).Code("users.create")
	// Permission codes may be shared across routes; no uniqueness requirement.
	api.DELETE("/users/:id", handler).Code("users.view")
	api.GET("/health", func(c *web.Context) (any, error) { return "ok", nil })
	// An empty code clears a previously set code.
	cleared := api.GET("/clear", handler).Code("temp").Code("")
	if cleared == nil || cleared.code != "" {
		t.Fatalf("cleared route code = %v", cleared)
	}

	before := r.Routes()
	if len(before) != 5 {
		t.Fatalf("Routes before Build len = %d: %+v", len(before), before)
	}
	if err := r.Build(); err != nil {
		t.Fatalf("Build: %v", err)
	}
	after := r.Routes()
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("Routes changed across Build:\nbefore=%+v\nafter=%+v", before, after)
	}

	byPathMethod := make(map[string]RouteInfo, len(after))
	for _, info := range after {
		for _, method := range info.Methods {
			byPathMethod[method+" "+info.Path] = info
		}
	}
	// Code is returned as-is: the group Name prefix does not apply to it.
	if got := byPathMethod["GET /api/v1/users/:id"].Code; got != "users.view" {
		t.Fatalf("GET /users/:id code = %q", got)
	}
	if got := byPathMethod["POST /api/v1/users"].Code; got != "users.create" {
		t.Fatalf("POST /users code = %q", got)
	}
	if got := byPathMethod["DELETE /api/v1/users/:id"].Code; got != "users.view" {
		t.Fatalf("DELETE /users/:id code = %q", got)
	}
	if got := byPathMethod["GET /api/v1/health"].Code; got != "" {
		t.Fatalf("GET /health code = %q, want empty", got)
	}
	if got := byPathMethod["GET /api/v1/clear"].Code; got != "" {
		t.Fatalf("GET /clear code = %q, want empty", got)
	}
}

func TestBuildRejectsNilHandler(t *testing.T) {
	savedMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(savedMode) })

	t.Run("data handler func nil", func(t *testing.T) {
		r, err := New(web.Config{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.GET("/nil", nil)
		err = r.Build()
		if err == nil || !strings.Contains(err.Error(), "nil handler") || !strings.Contains(err.Error(), "/nil") {
			t.Fatalf("Build error = %v, want nil handler for /nil", err)
		}
	})

	t.Run("raw handler nil", func(t *testing.T) {
		r, err := New(web.Config{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.Handle(http.MethodPost, "/raw-nil", nil)
		err = r.Build()
		if err == nil || !strings.Contains(err.Error(), "nil handler") || !strings.Contains(err.Error(), "/raw-nil") {
			t.Fatalf("Build error = %v, want nil handler for /raw-nil", err)
		}
	})

	t.Run("valid handler still builds", func(t *testing.T) {
		r, err := New(web.Config{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.GET("/ok", func(*web.Context) (any, error) { return "ok", nil })
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}
	})
}

func TestBuild(t *testing.T) {
	savedMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(savedMode) })

	handler := func(c *web.Context) (any, error) { return nil, nil }

	t.Run("duplicate method and path", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.GET("/dup", handler)
		r.GET("/dup", handler)
		err = r.Build()
		if err == nil || !strings.Contains(err.Error(), "/dup") {
			t.Fatalf("Build error = %v", err)
		}
		if err2 := r.Build(); err2 == nil || err2.Error() != err.Error() {
			t.Fatalf("cached Build error = %v, want %v", err2, err)
		}
	})

	t.Run("wildcard route conflicts with explicit method", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.ANY("/any", handler)
		r.GET("/any", handler)
		if err := r.Build(); err == nil || !strings.Contains(err.Error(), "/any") {
			t.Fatalf("Build error = %v", err)
		}
	})

	t.Run("duplicate route name", func(t *testing.T) {
		r, err := New(web.Config{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.GET("/a", handler).Name("same")
		r.GET("/b", handler).Name("same")
		if err := r.Build(); err == nil || !strings.Contains(err.Error(), "same") {
			t.Fatalf("Build error = %v", err)
		}
	})

	t.Run("invalid route constraint parameter", func(t *testing.T) {
		r, err := New(web.Config{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.GET("/users", handler).Where("id", Constraint(func(string) bool { return true }))
		if err := r.Build(); err == nil || !strings.Contains(err.Error(), "Where") {
			t.Fatalf("Build error = %v", err)
		}
	})

	t.Run("group constraint missing parameter is ignored", func(t *testing.T) {
		r, err := New(web.Config{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		g := r.Group("/files").Where("name", Constraint(func(string) bool { return true }))
		g.GET("/list", handler)
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}
	})

	t.Run("gin registration conflict is returned as error", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.GET("/users/:id", handler)
		r.GET("/users/:name/profile", handler)
		err = r.Build()
		if err == nil || !strings.Contains(err.Error(), "register") {
			t.Fatalf("Build error = %v", err)
		}
	})

	t.Run("lazy Build failure returns 50000 envelope", func(t *testing.T) {
		logger, buf := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.GET("/dup", handler)
		r.GET("/dup", handler)
		w := serveEngine(t, r, http.MethodGet, "/dup", "", nil)
		env := decodeRoutingEnvelope(t, w.Body.Bytes())
		if env.Code != 50000 || env.Msg != "系统内部错误" || string(env.Data) != "null" {
			t.Fatalf("envelope = %+v data=%s", env, env.Data)
		}
		logs := parseRoutingLogs(t, buf)
		if len(logs) == 0 || logs[0]["component"] != "http" || logs[0]["level"] != "ERROR" {
			t.Fatalf("logs = %v", logs)
		}
	})

	t.Run("concurrent lazy Build is safe", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.GET("/ok", func(c *web.Context) (any, error) {
			return "ok", nil
		})

		const workers = 16
		start := make(chan struct{})
		type outcome struct {
			status int
			body   string
		}
		outcomes := make(chan outcome, workers)
		var wg sync.WaitGroup
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				req := httptest.NewRequest(http.MethodGet, "/ok", nil)
				rec := httptest.NewRecorder()
				r.ServeHTTP(rec, req)
				outcomes <- outcome{status: rec.Code, body: rec.Body.String()}
			}()
		}
		close(start)
		wg.Wait()
		close(outcomes)

		for out := range outcomes {
			if out.status != http.StatusOK {
				t.Fatalf("status = %d body=%q", out.status, out.body)
			}
			env := decodeRoutingEnvelope(t, []byte(out.body))
			if env.Code != 0 || string(env.Data) != `"ok"` {
				t.Fatalf("envelope = %+v data=%s", env, env.Data)
			}
		}
	})

	t.Run("web.Server.Serve and Run return Build errors before serving", func(t *testing.T) {
		logger, _ := newRoutingLogger()
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.GET("/dup", handler)
		r.GET("/dup", handler)

		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		srv := web.NewServer(r, web.ServerConfig{ShutdownTimeout: time.Second, Logger: logger})
		if err := srv.Serve(context.Background(), ln); err == nil {
			t.Fatal("Serve should return Build error")
		}
		if tcpLn, ok := ln.(*net.TCPListener); ok {
			_ = tcpLn.SetDeadline(time.Now())
		}
		if conn, acceptErr := ln.Accept(); acceptErr == nil {
			conn.Close()
			t.Fatal("listener should be closed after Build failure")
		}

		probe, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen probe: %v", err)
		}
		addr := probe.Addr().String()
		_ = probe.Close()
		runSrv := web.NewServer(r, web.ServerConfig{Addr: addr, ShutdownTimeout: time.Second, Logger: logger})
		if err := runSrv.Run(context.Background()); err == nil {
			t.Fatal("Run should return Build error")
		}
	})
}
