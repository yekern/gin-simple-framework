package web

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/yekern/gin-simple-framework/i18n"
	"github.com/yekern/gin-simple-framework/validation"
)

type bindReq struct {
	Username string `json:"username" binding:"required"`
	Mobile   string `json:"mobile" binding:"required,mobile"`
	Age      int    `json:"age" form:"age"`
}

func installTestValidator(t *testing.T) *validation.Validator {
	t.Helper()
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
	return v
}

func bindJSONHandler(c *Context) (any, error) {
	var req bindReq
	if err := c.ShouldBindJSON(&req); err != nil {
		return nil, err
	}
	type resp struct {
		Username string `json:"username"`
		Mobile   string `json:"mobile"`
	}
	return resp{Username: req.Username, Mobile: req.Mobile}, nil
}

func TestValidation(t *testing.T) {
	v := installTestValidator(t)
	jsonHeaders := map[string]string{"Content-Type": "application/json"}

	t.Run("valid JSON binds and unwraps into success envelope", func(t *testing.T) {
		w := perform(t, http.MethodPost, "/test", Wrap(bindJSONHandler),
			`{"username":"tom","mobile":"13800138000"}`, jsonHeaders)
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || env.Msg != "success" {
			t.Fatalf("envelope = %+v", env)
		}
		if string(env.Data) != `{"username":"tom","mobile":"13800138000"}` {
			t.Fatalf("data = %s", env.Data)
		}
	})

	t.Run("validation failure maps 42200 with translated messages", func(t *testing.T) {
		w := perform(t, http.MethodPost, "/test", Wrap(bindJSONHandler), `{}`, jsonHeaders)
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 42200 || env.Msg != "username: 不能为空; mobile: 不能为空" || string(env.Data) != "null" {
			t.Fatalf("envelope = %+v data=%s", env, env.Data)
		}

		w = perform(t, http.MethodPost, "/test", Wrap(bindJSONHandler),
			`{"username":"tom","mobile":"123"}`, jsonHeaders)
		env = decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 42200 || env.Msg != "mobile: 手机号格式不正确" {
			t.Fatalf("envelope = %+v", env)
		}
	})

	t.Run("locale from request context translates messages", func(t *testing.T) {
		h := func(c *Context) (any, error) {
			c.Request = c.Request.WithContext(i18n.WithLocale(c.Request.Context(), "en"))
			var req bindReq
			if err := c.ShouldBindJSON(&req); err != nil {
				return nil, err
			}
			return nil, nil
		}
		w := perform(t, http.MethodPost, "/test", Wrap(h),
			`{"username":"tom","mobile":"123"}`, jsonHeaders)
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 42200 || env.Msg != "mobile: must be a valid mobile number" {
			t.Fatalf("envelope = %+v", env)
		}
	})

	t.Run("invalid JSON maps 40000", func(t *testing.T) {
		w := perform(t, http.MethodPost, "/test", Wrap(bindJSONHandler), `{"username":`, jsonHeaders)
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 40000 || env.Msg != "请求参数格式错误" {
			t.Fatalf("envelope = %+v", env)
		}
	})

	t.Run("empty body maps 40000", func(t *testing.T) {
		w := perform(t, http.MethodPost, "/test", Wrap(bindJSONHandler), "", jsonHeaders)
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 40000 || env.Msg != "请求参数格式错误" {
			t.Fatalf("envelope = %+v", env)
		}
	})

	t.Run("type mismatch maps 40000", func(t *testing.T) {
		w := perform(t, http.MethodPost, "/test", Wrap(bindJSONHandler),
			`{"username":123,"mobile":"13800138000"}`, jsonHeaders)
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 40000 || env.Msg != "请求参数格式错误" {
			t.Fatalf("envelope = %+v", env)
		}
	})

	t.Run("BindAndValid success writes once", func(t *testing.T) {
		h := func(c *Context) (any, error) {
			var req bindReq
			if !c.BindAndValid(&req) {
				return nil, nil
			}
			return struct {
				Username string `json:"username"`
			}{Username: req.Username}, nil
		}
		w := perform(t, http.MethodPost, "/test", Wrap(h),
			`{"username":"tom","mobile":"13800138000"}`, jsonHeaders)
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 0 || strings.Count(w.Body.String(), `"code"`) != 1 {
			t.Fatalf("body = %s", w.Body.String())
		}
	})

	t.Run("BindAndValid validation failure writes once and returns false", func(t *testing.T) {
		returned := true
		h := func(c *Context) (any, error) {
			var req bindReq
			if !c.BindAndValid(&req) {
				returned = false
				return nil, nil
			}
			return "unexpected", nil
		}
		w := perform(t, http.MethodPost, "/test", Wrap(h), `{}`, jsonHeaders)
		env := decodeEnvelope(t, w.Body.Bytes())
		if returned || env.Code != 42200 || env.Msg != "username: 不能为空; mobile: 不能为空" {
			t.Fatalf("returned=%v envelope=%+v", returned, env)
		}
		if strings.Count(w.Body.String(), `"code"`) != 1 {
			t.Fatalf("response written more than once: %s", w.Body.String())
		}
	})

	t.Run("BindAndValid format error maps 40000", func(t *testing.T) {
		h := func(c *Context) (any, error) {
			var req bindReq
			if !c.BindAndValid(&req) {
				return nil, nil
			}
			return nil, nil
		}
		w := perform(t, http.MethodPost, "/test", Wrap(h), `{`, jsonHeaders)
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 40000 || env.Msg != "请求参数格式错误" {
			t.Fatalf("envelope = %+v", env)
		}
	})

	t.Run("query type conversion error maps 40000", func(t *testing.T) {
		h := func(c *Context) (any, error) {
			var req bindReq
			if !c.BindAndValid(&req) {
				return nil, nil
			}
			return nil, nil
		}
		w := perform(t, http.MethodGet, "/test?age=abc", Wrap(h), "", nil)
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 40000 || env.Msg != "请求参数格式错误" {
			t.Fatalf("envelope = %+v", env)
		}
	})

	t.Run("validation Errors returned directly map 42200", func(t *testing.T) {
		h := func(c *Context) (any, error) {
			var req bindReq
			return nil, v.Validate(c.Request.Context(), &req)
		}
		w := perform(t, http.MethodGet, "/test", Wrap(h), "", nil)
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 42200 || env.Msg != "username: 不能为空; mobile: 不能为空" {
			t.Fatalf("envelope = %+v", env)
		}
	})

	t.Run("non-validation validator error maps 50000", func(t *testing.T) {
		h := func(c *Context) (any, error) {
			return nil, v.Validate(context.Background(), 42)
		}
		w := perform(t, http.MethodGet, "/test", Wrap(h), "", nil)
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 50000 || env.Msg != "系统内部错误" {
			t.Fatalf("envelope = %+v", env)
		}
	})
}
