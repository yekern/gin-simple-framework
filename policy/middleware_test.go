package policy

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/yekern/gin-simple-framework/auth"
	"github.com/yekern/gin-simple-framework/web"
)

const middlewareTestSecret = "0123456789abcdef0123456789abcdef"

func (u testUser) AuthIdentifier() string { return strconv.FormatUint(u.ID, 10) }
func (u testUser) AuthPassword() string   { return u.Email }

type middlewareProvider struct {
	users map[string]*testUser
}

func (p middlewareProvider) Find(_ context.Context, id string) (*testUser, error) {
	u, ok := p.users[id]
	if !ok {
		return nil, auth.ErrUserNotFound
	}
	cp := *u
	return &cp, nil
}

type testEnvelope struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

const middlewarePostKey = "policy.test.post"

func newTestGuard(t *testing.T, user *testUser) (auth.JWT[testUser], string) {
	t.Helper()
	guard := auth.JWT[testUser]{
		Name:     "user",
		Secret:   middlewareTestSecret,
		Issuer:   "policy-test",
		Provider: middlewareProvider{users: map[string]*testUser{user.AuthIdentifier(): user}},
	}
	token, err := guard.Issue(context.Background(), user)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	return guard, token
}

func newMiddlewareEngine(t *testing.T, guard auth.JWT[testUser], mw web.MiddlewareFunc, handler web.DataHandlerFunc) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(web.WrapMiddleware(guard.Middleware()))
	if handler == nil {
		handler = func(*web.Context) (any, error) { return "ok", nil }
	}
	r.GET("/test", web.WrapMiddleware(mw), web.Wrap(handler))
	return r
}

func sendMiddlewareRequest(t *testing.T, r http.Handler, token string) testEnvelope {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("HTTP status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var env testEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope %q: %v", w.Body.String(), err)
	}
	return env
}

type zeroRes struct {
	N int
}

type zeroResPolicy struct {
	seen zeroRes
}

func (p *zeroResPolicy) Allow(_ context.Context, _ *testUser, action string, res zeroRes) bool {
	p.seen = res
	return action == "create" && res == (zeroRes{})
}

func TestMiddleware(t *testing.T) {
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(prevLogger) })

	if CodeForbidden != 40300 {
		t.Fatalf("CodeForbidden = %d, want 40300", CodeForbidden)
	}
	user := &testUser{ID: 7, Email: "author@example.com", Role: "user"}
	guard, token := newTestGuard(t, user)

	t.Run("unauthenticated returns 40100 before load", func(t *testing.T) {
		g := New[testUser]()
		if err := Before(g, func(context.Context, *testUser) (bool, bool) { return true, true }); err != nil {
			t.Fatalf("Before = %v", err)
		}
		loaderCalled := false
		load := func(*web.Context) (any, error) {
			loaderCalled = true
			return &testPost{ID: 1}, nil
		}
		handlerCalled := false
		handler := func(*web.Context) (any, error) {
			handlerCalled = true
			return "ok", nil
		}
		r := newMiddlewareEngine(t, guard, Require(g, "view", load), handler)
		for _, tc := range []struct {
			name  string
			token string
		}{
			{"no token", ""},
			{"invalid token", "not-a-token"},
		} {
			env := sendMiddlewareRequest(t, r, tc.token)
			if env.Code != auth.CodeUnauthenticated || env.Msg != "未登录或登录已过期" {
				t.Errorf("%s: code=%d msg=%q, want %d %q", tc.name, env.Code, env.Msg, auth.CodeUnauthenticated, "未登录或登录已过期")
			}
		}
		if loaderCalled || handlerCalled {
			t.Fatalf("loaderCalled=%v handlerCalled=%v, want both false", loaderCalled, handlerCalled)
		}
	})

	t.Run("loader errors pass through and abort", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			loadErr error
			code    int
			msg     string
		}{
			{"biz error", web.NewBizError(40400, "文章不存在"), 40400, "文章不存在"},
			{"plain error", errors.New("db down"), 50000, "系统内部错误"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				g := New[testUser]()
				if err := Before(g, func(context.Context, *testUser) (bool, bool) { return true, true }); err != nil {
					t.Fatalf("Before = %v", err)
				}
				handlerCalled := false
				handler := func(*web.Context) (any, error) {
					handlerCalled = true
					return "ok", nil
				}
				load := func(*web.Context) (any, error) { return nil, tc.loadErr }
				r := newMiddlewareEngine(t, guard, Require(g, "view", load), handler)
				env := sendMiddlewareRequest(t, r, token)
				if env.Code != tc.code || env.Msg != tc.msg {
					t.Fatalf("code=%d msg=%q, want %d %q", env.Code, env.Msg, tc.code, tc.msg)
				}
				if handlerCalled {
					t.Fatal("handler ran after loader error")
				}
			})
		}
	})

	t.Run("no policy returns 40300", func(t *testing.T) {
		g := New[testUser]()
		handlerCalled := false
		handler := func(*web.Context) (any, error) {
			handlerCalled = true
			return "ok", nil
		}
		load := func(*web.Context) (any, error) { return &testPost{ID: 1}, nil }
		r := newMiddlewareEngine(t, guard, Require(g, "view", load), handler)
		env := sendMiddlewareRequest(t, r, token)
		if env.Code != CodeForbidden || env.Msg != "无权限执行此操作" {
			t.Fatalf("code=%d msg=%q, want %d %q", env.Code, env.Msg, CodeForbidden, "无权限执行此操作")
		}
		if handlerCalled {
			t.Fatal("handler ran without policy")
		}
	})

	t.Run("nil gate fails closed with 40300", func(t *testing.T) {
		var nilGate *Gate[testUser]
		loaderCalled := false
		load := func(*web.Context) (any, error) {
			loaderCalled = true
			return &testPost{ID: 1}, nil
		}
		for _, tc := range []struct {
			name string
			mw   web.MiddlewareFunc
		}{
			{"Require", Require(nilGate, "view", load)},
			{"RequireType", RequireType[*testPost](nilGate, "create")},
		} {
			t.Run(tc.name, func(t *testing.T) {
				handlerCalled := false
				handler := func(*web.Context) (any, error) {
					handlerCalled = true
					return "ok", nil
				}
				r := newMiddlewareEngine(t, guard, tc.mw, handler)
				env := sendMiddlewareRequest(t, r, token)
				if env.Code != CodeForbidden || env.Msg != "无权限执行此操作" {
					t.Fatalf("code=%d msg=%q, want %d %q", env.Code, env.Msg, CodeForbidden, "无权限执行此操作")
				}
				if handlerCalled {
					t.Fatal("handler ran with nil gate")
				}
			})
		}
		if !loaderCalled {
			t.Fatal("Require did not load resource before nil-gate Authorize")
		}
	})

	t.Run("policy deny returns 40300", func(t *testing.T) {
		g := New[testUser]()
		if err := Register(g, postPolicyFunc(func(context.Context, *testUser, string, *testPost) bool {
			return false
		})); err != nil {
			t.Fatalf("Register = %v", err)
		}
		handlerCalled := false
		handler := func(*web.Context) (any, error) {
			handlerCalled = true
			return "ok", nil
		}
		load := func(*web.Context) (any, error) { return &testPost{ID: 1}, nil }
		r := newMiddlewareEngine(t, guard, Require(g, "update", load), handler)
		env := sendMiddlewareRequest(t, r, token)
		if env.Code != CodeForbidden || env.Msg != "无权限执行此操作" {
			t.Fatalf("code=%d msg=%q, want %d %q", env.Code, env.Msg, CodeForbidden, "无权限执行此操作")
		}
		if handlerCalled {
			t.Fatal("handler ran after policy deny")
		}
	})

	t.Run("before deny returns 40300 without calling policy", func(t *testing.T) {
		g := New[testUser]()
		policyCalled := false
		if err := Register(g, postPolicyFunc(func(context.Context, *testUser, string, *testPost) bool {
			policyCalled = true
			return true
		})); err != nil {
			t.Fatalf("Register = %v", err)
		}
		if err := Before(g, func(context.Context, *testUser) (bool, bool) { return false, true }); err != nil {
			t.Fatalf("Before = %v", err)
		}
		handlerCalled := false
		handler := func(*web.Context) (any, error) {
			handlerCalled = true
			return "ok", nil
		}
		load := func(*web.Context) (any, error) { return &testPost{ID: 1}, nil }
		r := newMiddlewareEngine(t, guard, Require(g, "view", load), handler)
		env := sendMiddlewareRequest(t, r, token)
		if env.Code != CodeForbidden || env.Msg != "无权限执行此操作" {
			t.Fatalf("code=%d msg=%q, want %d %q", env.Code, env.Msg, CodeForbidden, "无权限执行此操作")
		}
		if policyCalled || handlerCalled {
			t.Fatalf("policyCalled=%v handlerCalled=%v, want both false", policyCalled, handlerCalled)
		}
	})

	t.Run("before allow runs handler for unregistered and untyped nil", func(t *testing.T) {
		g := New[testUser]()
		var hookUser *testUser
		if err := Before(g, func(_ context.Context, u *testUser) (bool, bool) {
			hookUser = u
			return true, true
		}); err != nil {
			t.Fatalf("Before = %v", err)
		}
		for _, tc := range []struct {
			name string
			load ResourceFunc
		}{
			{"untyped nil", nil},
			{"unregistered typed", func(*web.Context) (any, error) { return otherRes{}, nil }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				handlerCalled := false
				handler := func(*web.Context) (any, error) {
					handlerCalled = true
					return "ok", nil
				}
				r := newMiddlewareEngine(t, guard, Require(g, "view", tc.load), handler)
				env := sendMiddlewareRequest(t, r, token)
				if env.Code != 0 || env.Msg != "success" {
					t.Fatalf("code=%d msg=%q, want 0 success", env.Code, env.Msg)
				}
				if !handlerCalled {
					t.Fatal("handler did not run after Before allow")
				}
				if hookUser == nil || hookUser.ID != user.ID {
					t.Fatalf("Before received user = %v, want ID %d", hookUser, user.ID)
				}
			})
		}
	})

	t.Run("load nil without before allow returns 40300", func(t *testing.T) {
		g := New[testUser]()
		handlerCalled := false
		handler := func(*web.Context) (any, error) {
			handlerCalled = true
			return "ok", nil
		}
		r := newMiddlewareEngine(t, guard, Require(g, "view", nil), handler)
		env := sendMiddlewareRequest(t, r, token)
		if env.Code != CodeForbidden || env.Msg != "无权限执行此操作" {
			t.Fatalf("code=%d msg=%q, want %d %q", env.Code, env.Msg, CodeForbidden, "无权限执行此操作")
		}
		if handlerCalled {
			t.Fatal("handler ran with nil loader and no Before allow")
		}
	})

	t.Run("allowed runs handler with loader context data", func(t *testing.T) {
		g := New[testUser]()
		var (
			policyCalled bool
			gotUser      *testUser
			gotAction    string
			gotPost      *testPost
		)
		if err := Register(g, postPolicyFunc(func(_ context.Context, u *testUser, action string, post *testPost) bool {
			policyCalled = true
			gotUser, gotAction, gotPost = u, action, post
			return u != nil && post != nil && action == "view" && u.ID == post.AuthorID
		})); err != nil {
			t.Fatalf("Register = %v", err)
		}
		loaded := &testPost{ID: 5, AuthorID: user.ID, Title: "hello"}
		load := func(c *web.Context) (any, error) {
			c.Set(middlewarePostKey, loaded)
			return loaded, nil
		}
		handlerCalled := false
		handler := func(c *web.Context) (any, error) {
			handlerCalled = true
			value, ok := c.Get(middlewarePostKey)
			if !ok {
				return nil, errors.New("loader did not store post in context")
			}
			post, ok := value.(*testPost)
			if !ok || post != loaded {
				return nil, errors.New("context post mismatch")
			}
			return post.Title, nil
		}
		r := newMiddlewareEngine(t, guard, Require(g, "view", load), handler)
		env := sendMiddlewareRequest(t, r, token)
		if env.Code != 0 || env.Msg != "success" {
			t.Fatalf("code=%d msg=%q, want 0 success", env.Code, env.Msg)
		}
		var title string
		if err := json.Unmarshal(env.Data, &title); err != nil {
			t.Fatalf("decode data %s: %v", env.Data, err)
		}
		if title != "hello" {
			t.Fatalf("data = %q, want %q", title, "hello")
		}
		if !handlerCalled || !policyCalled {
			t.Fatalf("handlerCalled=%v policyCalled=%v, want both true", handlerCalled, policyCalled)
		}
		if gotUser == nil || gotUser.ID != user.ID || gotAction != "view" || gotPost != loaded {
			t.Fatalf("policy args user=%v action=%q post=%v, want ID %d view loaded", gotUser, gotAction, gotPost, user.ID)
		}
	})

	t.Run("RequireType authorizes zero pointer for create", func(t *testing.T) {
		g := New[testUser]()
		var (
			policyCalled bool
			gotUser      *testUser
			gotAction    string
			gotPost      *testPost
			postWasNil   bool
		)
		if err := Register(g, postPolicyFunc(func(_ context.Context, u *testUser, action string, post *testPost) bool {
			policyCalled = true
			gotUser, gotAction, gotPost = u, action, post
			postWasNil = post == nil
			return action == "create" && post == nil && u != nil
		})); err != nil {
			t.Fatalf("Register = %v", err)
		}
		handlerCalled := false
		handler := func(*web.Context) (any, error) {
			handlerCalled = true
			return "created", nil
		}
		r := newMiddlewareEngine(t, guard, RequireType[*testPost](g, "create"), handler)
		env := sendMiddlewareRequest(t, r, token)
		if env.Code != 0 || env.Msg != "success" {
			t.Fatalf("code=%d msg=%q, want 0 success", env.Code, env.Msg)
		}
		var data string
		if err := json.Unmarshal(env.Data, &data); err != nil || data != "created" {
			t.Fatalf("data = %s (err=%v), want %q", env.Data, err, "created")
		}
		if !handlerCalled || !policyCalled {
			t.Fatalf("handlerCalled=%v policyCalled=%v, want both true", handlerCalled, policyCalled)
		}
		if gotUser == nil || gotUser.ID != user.ID || gotAction != "create" || !postWasNil || gotPost != nil {
			t.Fatalf("policy args user=%v action=%q post=%v (nil=%v), want ID %d create nil", gotUser, gotAction, gotPost, postWasNil, user.ID)
		}
	})

	t.Run("RequireType passes zero value resource", func(t *testing.T) {
		g := New[testUser]()
		policy := &zeroResPolicy{}
		if err := Register(g, policy); err != nil {
			t.Fatalf("Register = %v", err)
		}
		handlerCalled := false
		handler := func(*web.Context) (any, error) {
			handlerCalled = true
			return "ok", nil
		}
		r := newMiddlewareEngine(t, guard, RequireType[zeroRes](g, "create"), handler)
		env := sendMiddlewareRequest(t, r, token)
		if env.Code != 0 || env.Msg != "success" {
			t.Fatalf("code=%d msg=%q, want 0 success", env.Code, env.Msg)
		}
		if !handlerCalled {
			t.Fatal("handler did not run for value RequireType allow")
		}
		if policy.seen != (zeroRes{}) {
			t.Fatalf("policy saw %+v, want zero value", policy.seen)
		}
	})

	t.Run("RequireType deny returns 40300", func(t *testing.T) {
		g := New[testUser]()
		if err := Register(g, postPolicyFunc(func(context.Context, *testUser, string, *testPost) bool {
			return false
		})); err != nil {
			t.Fatalf("Register = %v", err)
		}
		handlerCalled := false
		handler := func(*web.Context) (any, error) {
			handlerCalled = true
			return "ok", nil
		}
		r := newMiddlewareEngine(t, guard, RequireType[*testPost](g, "create"), handler)
		env := sendMiddlewareRequest(t, r, token)
		if env.Code != CodeForbidden || env.Msg != "无权限执行此操作" {
			t.Fatalf("code=%d msg=%q, want %d %q", env.Code, env.Msg, CodeForbidden, "无权限执行此操作")
		}
		if handlerCalled {
			t.Fatal("handler ran after RequireType deny")
		}
	})
}
