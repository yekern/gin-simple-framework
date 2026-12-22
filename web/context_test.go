package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestContext(t *testing.T) {
	t.Run("embedded gin methods are available", func(t *testing.T) {
		gin.SetMode(gin.TestMode)
		r := gin.New()
		r.GET("/users/:id", Wrap(func(c *Context) (any, error) {
			type resp struct {
				ID    string `json:"id"`
				Q     string `json:"q"`
				Token string `json:"token"`
			}
			return resp{ID: c.Param("id"), Q: c.Query("q"), Token: c.GetHeader("X-Token")}, nil
		}))
		req := httptest.NewRequest(http.MethodGet, "/users/42?q=find", nil)
		req.Header.Set("X-Token", "abc")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `{"id":"42","q":"find","token":"abc"}` {
			t.Fatalf("envelope = %+v data=%s", env, env.Data)
		}
	})

	t.Run("UserID reads uint64 only", func(t *testing.T) {
		gin.SetMode(gin.TestMode)
		r := gin.New()
		h := Wrap(func(c *Context) (any, error) {
			return struct {
				UserID uint64 `json:"user_id"`
			}{UserID: c.UserID()}, nil
		})
		r.GET("/ok", func(gc *gin.Context) { gc.Set("user_id", uint64(7)) }, h)
		r.GET("/string", func(gc *gin.Context) { gc.Set("user_id", "7") }, h)
		r.GET("/int", func(gc *gin.Context) { gc.Set("user_id", 7) }, h)
		r.GET("/none", h)

		for path, want := range map[string]uint64{"/ok": 7, "/string": 0, "/int": 0, "/none": 0} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			env := decodeEnvelope(t, w.Body.Bytes())
			var data struct {
				UserID uint64 `json:"user_id"`
			}
			if err := json.Unmarshal(env.Data, &data); err != nil {
				t.Fatalf("%s: decode data: %v", path, err)
			}
			if data.UserID != want {
				t.Fatalf("%s: UserID = %d, want %d", path, data.UserID, want)
			}
		}
	})

	t.Run("WrapWith Debug controls unknown error echo", func(t *testing.T) {
		logger, _ := newJSONLogger()
		h := func(c *Context) (any, error) {
			return nil, errors.New("detail only in debug")
		}
		w := perform(t, http.MethodGet, "/test", WrapWith(h, WrapOptions{Debug: false, Logger: logger}), "", nil)
		if env := decodeEnvelope(t, w.Body.Bytes()); env.Code != 50000 || env.Msg != "系统内部错误" {
			t.Fatalf("release envelope = %+v", env)
		}
		w = perform(t, http.MethodGet, "/test", WrapWith(h, WrapOptions{Debug: true, Logger: logger}), "", nil)
		if env := decodeEnvelope(t, w.Body.Bytes()); env.Code != 50000 || env.Msg != "detail only in debug" {
			t.Fatalf("debug envelope = %+v", env)
		}
	})

	t.Run("WrapMiddleware defaults Debug false and aborts", func(t *testing.T) {
		silenceDefault(t)
		gin.SetMode(gin.TestMode)
		called := false
		r := gin.New()
		r.GET("/test",
			WrapMiddleware(func(c *Context) {
				c.Fail(errors.New("private detail"))
				c.Abort()
			}),
			Wrap(func(c *Context) (any, error) {
				called = true
				return "ok", nil
			}),
		)
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 50000 || env.Msg != "系统内部错误" {
			t.Fatalf("envelope = %+v", env)
		}
		if called {
			t.Fatal("handler should not run after middleware abort")
		}
		if w.Body.String() != `{"code":50000,"msg":"系统内部错误","data":null}` {
			t.Fatalf("body = %q", w.Body.String())
		}
	})

	t.Run("WrapMiddleware shares gin context and Next", func(t *testing.T) {
		gin.SetMode(gin.TestMode)
		r := gin.New()
		r.GET("/test",
			WrapMiddleware(func(c *Context) {
				c.Set("user_id", uint64(9))
				c.Set("role", "admin")
				c.Next()
			}),
			Wrap(func(c *Context) (any, error) {
				role, _ := c.Get("role")
				roleStr, _ := role.(string)
				return struct {
					UserID uint64 `json:"user_id"`
					Role   string `json:"role"`
				}{UserID: c.UserID(), Role: roleStr}, nil
			}),
		)
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || string(env.Data) != `{"user_id":9,"role":"admin"}` {
			t.Fatalf("envelope = %+v data=%s", env, env.Data)
		}
	})
}
