package web

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestWrap(t *testing.T) {
	t.Run("success envelope", func(t *testing.T) {
		type resp struct {
			UserID uint64 `json:"user_id"`
		}
		w := perform(t, http.MethodGet, "/test", Wrap(func(c *Context) (any, error) {
			return resp{UserID: 1001}, nil
		}), "", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", w.Code)
		}
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || env.Msg != "success" {
			t.Fatalf("envelope = %+v, want code 0 msg success", env)
		}
		if string(env.Data) != `{"user_id":1001}` {
			t.Fatalf("data = %s", env.Data)
		}
	})

	t.Run("nil data writes data null", func(t *testing.T) {
		w := perform(t, http.MethodGet, "/test", Wrap(func(c *Context) (any, error) {
			return nil, nil
		}), "", nil)
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || env.Msg != "success" || string(env.Data) != "null" {
			t.Fatalf("envelope = %+v data=%s", env, env.Data)
		}
	})

	t.Run("handler error goes through Fail", func(t *testing.T) {
		silenceDefault(t)
		w := perform(t, http.MethodGet, "/test", Wrap(func(c *Context) (any, error) {
			return map[string]any{"ignored": true}, NewBizError(10001, "用户名已存在")
		}), "", nil)
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 10001 || env.Msg != "用户名已存在" || string(env.Data) != "null" {
			t.Fatalf("envelope = %+v data=%s", env, env.Data)
		}
	})

	t.Run("already written response is not overwritten", func(t *testing.T) {
		w := perform(t, http.MethodGet, "/test", Wrap(func(c *Context) (any, error) {
			c.JSON(http.StatusCreated, gin.H{"raw": "written"})
			return map[string]any{"ignored": true}, nil
		}), "", nil)
		if w.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201", w.Code)
		}
		if got := w.Body.String(); got != `{"raw":"written"}` {
			t.Fatalf("body = %q", got)
		}
	})

	t.Run("raw file response is not enveloped", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "download.txt")
		if err := os.WriteFile(path, []byte("file-payload"), 0o600); err != nil {
			t.Fatalf("write file: %v", err)
		}
		w := perform(t, http.MethodGet, "/test", Wrap(func(c *Context) (any, error) {
			c.File(path)
			return nil, nil
		}), "", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", w.Code)
		}
		if got := w.Body.String(); got != "file-payload" {
			t.Fatalf("body = %q", got)
		}
	})
}
