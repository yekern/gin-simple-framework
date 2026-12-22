package web

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func serveWithID(t *testing.T, logger *slog.Logger, debug bool, h DataHandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(gc *gin.Context) {
		gc.Set("request_id", "req-123")
		gc.Next()
	})
	r.GET("/test", WrapWith(h, WrapOptions{Debug: debug, Logger: logger}))
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func singleLog(t *testing.T, logs []map[string]any) map[string]any {
	t.Helper()
	if len(logs) != 1 {
		t.Fatalf("logs = %v, want exactly 1 entry", logs)
	}
	return logs[0]
}

func TestFail(t *testing.T) {
	t.Run("BizError uses code and msg and logs warn", func(t *testing.T) {
		logger, buf := newJSONLogger()
		w := serveWithID(t, logger, false, func(c *Context) (any, error) {
			return nil, NewBizError(40100, "未登录")
		})
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", w.Code)
		}
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 40100 || env.Msg != "未登录" || string(env.Data) != "null" {
			t.Fatalf("envelope = %+v data=%s", env, env.Data)
		}
		entry := singleLog(t, parseLogs(t, buf))
		if entry["level"] != "WARN" || entry["component"] != "http" || entry["request_id"] != "req-123" {
			t.Fatalf("log entry = %v", entry)
		}
		if entry["code"] != float64(40100) || entry["error"] != "未登录" {
			t.Fatalf("log fields = %v", entry)
		}
	})

	t.Run("wrapped BizError is recognized", func(t *testing.T) {
		logger, buf := newJSONLogger()
		w := serveWithID(t, logger, false, func(c *Context) (any, error) {
			return nil, fmt.Errorf("outer: %w", NewBizError(40400, "不存在"))
		})
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 40400 || env.Msg != "不存在" {
			t.Fatalf("envelope = %+v", env)
		}
		entry := singleLog(t, parseLogs(t, buf))
		if entry["level"] != "WARN" || !strings.Contains(fmt.Sprint(entry["error"]), "不存在") {
			t.Fatalf("log entry = %v", entry)
		}
	})

	t.Run("5xx BizError logs error and keeps its msg", func(t *testing.T) {
		logger, buf := newJSONLogger()
		w := serveWithID(t, logger, false, func(c *Context) (any, error) {
			return nil, &BizError{Code: 50000, Msg: "系统内部错误", Cause: errors.New("db down")}
		})
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 50000 || env.Msg != "系统内部错误" {
			t.Fatalf("envelope = %+v", env)
		}
		entry := singleLog(t, parseLogs(t, buf))
		if entry["level"] != "ERROR" || !strings.Contains(fmt.Sprint(entry["error"]), "db down") {
			t.Fatalf("log entry = %v", entry)
		}
	})

	t.Run("unknown error hides detail in release", func(t *testing.T) {
		logger, buf := newJSONLogger()
		w := serveWithID(t, logger, false, func(c *Context) (any, error) {
			return nil, errors.New("secret detail")
		})
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 50000 || env.Msg != "系统内部错误" {
			t.Fatalf("envelope = %+v", env)
		}
		if strings.Contains(w.Body.String(), "secret detail") {
			t.Fatalf("release response leaked error: %s", w.Body.String())
		}
		entry := singleLog(t, parseLogs(t, buf))
		if entry["level"] != "ERROR" || entry["request_id"] != "req-123" {
			t.Fatalf("log entry = %v", entry)
		}
		if !strings.Contains(fmt.Sprint(entry["error"]), "secret detail") {
			t.Fatalf("log should keep cause: %v", entry)
		}
	})

	t.Run("unknown error echoes detail in debug", func(t *testing.T) {
		logger, _ := newJSONLogger()
		w := serveWithID(t, logger, true, func(c *Context) (any, error) {
			return nil, errors.New("debug detail")
		})
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 50000 || env.Msg != "debug detail" {
			t.Fatalf("envelope = %+v", env)
		}
	})

	t.Run("deadline exceeded maps 50400", func(t *testing.T) {
		logger, buf := newJSONLogger()
		w := serveWithID(t, logger, false, func(c *Context) (any, error) {
			return nil, fmt.Errorf("query: %w", context.DeadlineExceeded)
		})
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 50400 || env.Msg != "请求超时" {
			t.Fatalf("envelope = %+v", env)
		}
		entry := singleLog(t, parseLogs(t, buf))
		if entry["level"] != "ERROR" {
			t.Fatalf("log entry = %v", entry)
		}
	})

	t.Run("max bytes error maps 41300", func(t *testing.T) {
		logger, buf := newJSONLogger()
		w := serveWithID(t, logger, false, func(c *Context) (any, error) {
			return nil, fmt.Errorf("read body: %w", &http.MaxBytesError{Limit: 8})
		})
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 41300 || env.Msg != "请求体过大" {
			t.Fatalf("envelope = %+v", env)
		}
		entry := singleLog(t, parseLogs(t, buf))
		if entry["level"] != "WARN" {
			t.Fatalf("log entry = %v", entry)
		}
	})

	t.Run("response already written only logs warning", func(t *testing.T) {
		logger, buf := newJSONLogger()
		w := serveWithID(t, logger, false, func(c *Context) (any, error) {
			c.String(http.StatusOK, "ok")
			c.Fail(NewBizError(42200, "late"))
			return nil, nil
		})
		if got := w.Body.String(); got != "ok" {
			t.Fatalf("body = %q, want untouched", got)
		}
		entry := singleLog(t, parseLogs(t, buf))
		if entry["level"] != "WARN" || entry["msg"] != "response already written" || entry["code"] != float64(42200) {
			t.Fatalf("log entry = %v", entry)
		}
	})

	t.Run("request_id omitted when absent", func(t *testing.T) {
		logger, buf := newJSONLogger()
		gin.SetMode(gin.TestMode)
		r := gin.New()
		r.GET("/test", WrapWith(func(c *Context) (any, error) {
			return nil, errors.New("boom")
		}, WrapOptions{Logger: logger}))
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		entry := singleLog(t, parseLogs(t, buf))
		if _, ok := entry["request_id"]; ok {
			t.Fatalf("request_id should be absent: %v", entry)
		}
	})
}
