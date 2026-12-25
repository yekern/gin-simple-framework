package commands

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/yekern/gin-simple-framework/routing"
	"github.com/yekern/gin-simple-framework/web"
)

func noopHandler(*web.Context) (any, error) { return nil, nil }

func noopMiddleware(*gin.Context) {}

func newRouteEngine(t *testing.T) *routing.Engine {
	t.Helper()
	engine, err := routing.New(web.Config{Logger: discardLogger()})
	if err != nil {
		t.Fatalf("routing.New: %v", err)
	}
	return engine
}

func runRouteList(t *testing.T, engine *routing.Engine, args ...string) (int, string, string) {
	t.Helper()
	app, out, errBuf := newCommandsApp(t, RouteList(engine))
	code := app.Run(context.Background(), append([]string{"route:list"}, args...))
	return code, out.String(), errBuf.String()
}

func seededRouteEngine(t *testing.T) *routing.Engine {
	t.Helper()
	engine := newRouteEngine(t)
	engine.GET("/users", noopHandler).Name("users.index")
	engine.POST("/users", noopHandler).Name("users.store")
	engine.Match([]string{http.MethodPost, http.MethodGet}, "/multi", noopHandler)
	engine.ANY("/any", noopHandler)
	engine.UseNamed("auth", noopMiddleware)
	engine.UseNamed("log", noopMiddleware)
	engine.GET("/both", noopHandler).Name("both")
	return engine
}

func TestRouteList(t *testing.T) {
	t.Run("prints route metadata", func(t *testing.T) {
		code, out, errBuf := runRouteList(t, seededRouteEngine(t))
		if code != 0 {
			t.Fatalf("exit code = %d, stderr=%q", code, errBuf)
		}
		if errBuf != "" {
			t.Fatalf("stderr = %q", errBuf)
		}
		for _, want := range []string{
			"METHOD",
			"PATH",
			"NAME",
			"MIDDLEWARE",
			"GET",
			"/users",
			"users.index",
			"users.store",
			"GET,POST",
			"/multi",
			"*",
			"/any",
			"auth,log",
			"/both",
		} {
			if !strings.Contains(out, want) {
				t.Fatalf("output missing %q:\n%s", want, out)
			}
		}
		if strings.Count(out, "\n") != 6 {
			t.Fatalf("expected header + 5 rows, got:\n%s", out)
		}
	})

	t.Run("filter by path", func(t *testing.T) {
		code, out, _ := runRouteList(t, seededRouteEngine(t), "--path=/users")
		if code != 0 {
			t.Fatalf("exit code = %d", code)
		}
		if !strings.Contains(out, "users.index") || !strings.Contains(out, "users.store") {
			t.Fatalf("missing /users routes:\n%s", out)
		}
		for _, absent := range []string{"/multi", "/any", "/both"} {
			if strings.Contains(out, absent) {
				t.Fatalf("unexpected route %q in output:\n%s", absent, out)
			}
		}
		if strings.Count(out, "\n") != 3 {
			t.Fatalf("expected header + 2 rows, got:\n%s", out)
		}
	})

	t.Run("filter by name", func(t *testing.T) {
		code, out, _ := runRouteList(t, seededRouteEngine(t), "--name=users")
		if code != 0 {
			t.Fatalf("exit code = %d", code)
		}
		if !strings.Contains(out, "users.index") || !strings.Contains(out, "users.store") {
			t.Fatalf("missing named routes:\n%s", out)
		}
		if strings.Contains(out, "/multi") || strings.Contains(out, "/any") || strings.Contains(out, "/both") {
			t.Fatalf("unexpected routes:\n%s", out)
		}
	})

	t.Run("filter by method is case insensitive", func(t *testing.T) {
		code, out, _ := runRouteList(t, seededRouteEngine(t), "--method=get")
		if code != 0 {
			t.Fatalf("exit code = %d", code)
		}
		if !strings.Contains(out, "users.index") {
			t.Fatalf("GET route missing:\n%s", out)
		}
		if !strings.Contains(out, "GET,POST") || !strings.Contains(out, "both") {
			t.Fatalf("matching GET routes missing:\n%s", out)
		}
		if strings.Contains(out, "users.store") || strings.Contains(out, "/any") {
			t.Fatalf("non-GET routes leaked:\n%s", out)
		}
		if strings.Count(out, "\n") != 4 {
			t.Fatalf("expected header + 3 rows, got:\n%s", out)
		}

		_, upperOut, _ := runRouteList(t, seededRouteEngine(t), "--method=GET")
		if upperOut != out {
			t.Fatalf("method filter should be case-insensitive:\nlower:\n%s\nupper:\n%s", out, upperOut)
		}
	})

	t.Run("filter by wildcard method", func(t *testing.T) {
		code, out, _ := runRouteList(t, seededRouteEngine(t), "--method=*")
		if code != 0 {
			t.Fatalf("exit code = %d", code)
		}
		if !strings.Contains(out, "/any") {
			t.Fatalf("ANY route missing:\n%s", out)
		}
		if strings.Count(out, "\n") != 2 {
			t.Fatalf("expected header + 1 row, got:\n%s", out)
		}
	})

	t.Run("combined filters", func(t *testing.T) {
		code, out, _ := runRouteList(t, seededRouteEngine(t), "--path=/users", "--method=post", "--name=store")
		if code != 0 {
			t.Fatalf("exit code = %d", code)
		}
		if !strings.Contains(out, "users.store") {
			t.Fatalf("store route missing:\n%s", out)
		}
		if strings.Count(out, "\n") != 2 {
			t.Fatalf("expected header + 1 row, got:\n%s", out)
		}
	})

	t.Run("no match prints header only", func(t *testing.T) {
		code, out, errBuf := runRouteList(t, seededRouteEngine(t), "--path=/does-not-exist")
		if code != 0 {
			t.Fatalf("exit code = %d, stderr=%q", code, errBuf)
		}
		if out != "METHOD  PATH  NAME  MIDDLEWARE\n" {
			t.Fatalf("output = %q", out)
		}
		if errBuf != "" {
			t.Fatalf("stderr = %q", errBuf)
		}
	})

	t.Run("build failure returns error", func(t *testing.T) {
		engine := newRouteEngine(t)
		engine.GET("/dup", noopHandler)
		engine.GET("/dup", noopHandler)
		app, out, errBuf := newCommandsApp(t, RouteList(engine))

		err := app.Execute(context.Background(), []string{"route:list"})
		if err == nil || !strings.Contains(err.Error(), "duplicate route") {
			t.Fatalf("Execute error = %v, want duplicate route", err)
		}
		if out.Len() != 0 {
			t.Fatalf("stdout on build failure = %q", out.String())
		}

		if code := app.Run(context.Background(), []string{"route:list"}); code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if !strings.Contains(errBuf.String(), "duplicate route") {
			t.Fatalf("stderr = %q", errBuf.String())
		}
	})

	t.Run("nil engine returns error", func(t *testing.T) {
		app, _, errBuf := newCommandsApp(t, RouteList(nil))
		if code := app.Run(context.Background(), []string{"route:list"}); code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if !strings.Contains(errBuf.String(), "route:list: nil engine") {
			t.Fatalf("stderr = %q", errBuf.String())
		}
	})

	t.Run("command metadata", func(t *testing.T) {
		cmd := RouteList(newRouteEngine(t))
		if cmd.Name() != "route:list" {
			t.Fatalf("name = %q", cmd.Name())
		}
	})
}

func TestTable(t *testing.T) {
	engine := newRouteEngine(t)
	engine.GET("/users", noopHandler).Name("users.index")
	engine.POST("/users", noopHandler).Name("users.store")
	engine.Match([]string{http.MethodPost, http.MethodGet}, "/multi", noopHandler)
	engine.ANY("/any", noopHandler)
	engine.UseNamed("auth", noopMiddleware)
	engine.UseNamed("log", noopMiddleware)
	engine.GET("/both", noopHandler).Name("both")

	code, out, errBuf := runRouteList(t, engine)
	if code != 0 || errBuf != "" {
		t.Fatalf("exit code = %d, stderr=%q", code, errBuf)
	}

	// Root UseNamed registered before Build applies to every routing route
	// (middleware is resolved from the final root/group scope at Build time).
	want := strings.Join([]string{
		"METHOD    PATH    NAME         MIDDLEWARE",
		"GET       /users  users.index  auth,log  ",
		"POST      /users  users.store  auth,log  ",
		"GET,POST  /multi  -            auth,log  ",
		"*         /any    -            auth,log  ",
		"GET       /both   both         auth,log  ",
		"",
	}, "\n")
	if out != want {
		t.Fatalf("table output:\n%q\nwant:\n%q", out, want)
	}

	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 6 {
		t.Fatalf("line count = %d", len(lines))
	}
	for i, line := range lines {
		if len(line) != len(lines[0]) {
			t.Fatalf("line %d length = %d, want %d: %q", i, len(line), len(lines[0]), line)
		}
	}
}
