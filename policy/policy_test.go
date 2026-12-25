package policy

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type testUser struct {
	ID    uint64
	Email string
	Role  string
}

type testPost struct {
	ID       uint64
	AuthorID uint64
	Title    string
	Public   bool
}

type otherRes struct{}
type valueRes struct{}
type unregisteredRes struct{}

type ctxKey struct{}

type allowAllPolicy[R any] struct{}

func (allowAllPolicy[R]) Allow(context.Context, *testUser, string, R) bool { return true }

type postPolicyFunc func(ctx context.Context, user *testUser, action string, post *testPost) bool

func (f postPolicyFunc) Allow(ctx context.Context, user *testUser, action string, post *testPost) bool {
	return f(ctx, user, action, post)
}

type valueRecvPolicy struct{}

func (valueRecvPolicy) Allow(context.Context, *testUser, string, valueRes) bool { return true }

type pointerRecvPolicy struct{}

func (*pointerRecvPolicy) Allow(context.Context, *testUser, string, otherRes) bool { return true }

func TestRegister(t *testing.T) {
	t.Run("nil gate", func(t *testing.T) {
		var nilGate *Gate[testUser]
		if err := Register(nilGate, allowAllPolicy[*testPost]{}); !errors.Is(err, ErrInvalidRegistration) {
			t.Fatalf("Register(nil gate) = %v, want ErrInvalidRegistration", err)
		}
		if err := Register[testUser, *testPost](nil, allowAllPolicy[*testPost]{}); !errors.Is(err, ErrInvalidRegistration) {
			t.Fatalf("Register(untyped nil gate) = %v, want ErrInvalidRegistration", err)
		}
	})

	t.Run("nil policy", func(t *testing.T) {
		g := New[testUser]()
		if err := Register[testUser, *testPost](g, nil); !errors.Is(err, ErrInvalidRegistration) {
			t.Fatalf("Register(nil policy) = %v, want ErrInvalidRegistration", err)
		}
		var p Policy[testUser, *testPost]
		if err := Register(g, p); !errors.Is(err, ErrInvalidRegistration) {
			t.Fatalf("Register(nil interface policy) = %v, want ErrInvalidRegistration", err)
		}
	})

	t.Run("typed nil policy", func(t *testing.T) {
		g := New[testUser]()
		var nilPtr Policy[testUser, *testPost] = (*allowAllPolicy[*testPost])(nil)
		if err := Register(g, nilPtr); !errors.Is(err, ErrInvalidRegistration) {
			t.Fatalf("Register(typed nil pointer policy) = %v, want ErrInvalidRegistration", err)
		}
		var nilFunc postPolicyFunc
		if err := Register(g, nilFunc); !errors.Is(err, ErrInvalidRegistration) {
			t.Fatalf("Register(typed nil func policy) = %v, want ErrInvalidRegistration", err)
		}
	})

	t.Run("interface resource type", func(t *testing.T) {
		g := New[testUser]()
		if err := Register(g, allowAllPolicy[any]{}); !errors.Is(err, ErrInvalidRegistration) {
			t.Fatalf("Register(interface R) = %v, want ErrInvalidRegistration", err)
		}
	})

	t.Run("value and pointer receivers", func(t *testing.T) {
		g := New[testUser]()
		if err := Register(g, valueRecvPolicy{}); err != nil {
			t.Fatalf("Register(value receiver policy) = %v, want nil", err)
		}
		if err := Register(g, &pointerRecvPolicy{}); err != nil {
			t.Fatalf("Register(pointer receiver policy) = %v, want nil", err)
		}
	})

	t.Run("duplicate resource type", func(t *testing.T) {
		g := New[testUser]()
		if err := Register[testUser, *testPost](g, allowAllPolicy[*testPost]{}); err != nil {
			t.Fatalf("first Register = %v, want nil", err)
		}
		dup := postPolicyFunc(func(context.Context, *testUser, string, *testPost) bool { return false })
		if err := Register(g, dup); !errors.Is(err, ErrAlreadyRegistered) {
			t.Fatalf("duplicate Register = %v, want ErrAlreadyRegistered", err)
		}
		if !g.Allow(context.Background(), &testUser{}, "view", &testPost{}) {
			t.Fatal("duplicate Register overwrote the existing policy")
		}
	})
}

func TestBefore(t *testing.T) {
	t.Run("nil gate and hook errors", func(t *testing.T) {
		var nilGate *Gate[testUser]
		hook := func(context.Context, *testUser) (bool, bool) { return false, false }
		if err := Before(nilGate, hook); !errors.Is(err, ErrInvalidRegistration) {
			t.Fatalf("Before(nil gate) = %v, want ErrInvalidRegistration", err)
		}
		g := New[testUser]()
		if err := Before(g, nil); !errors.Is(err, ErrInvalidRegistration) {
			t.Fatalf("Before(nil hook) = %v, want ErrInvalidRegistration", err)
		}
		var nilHook BeforeFunc[testUser]
		if err := Before(g, nilHook); !errors.Is(err, ErrInvalidRegistration) {
			t.Fatalf("Before(nil func hook) = %v, want ErrInvalidRegistration", err)
		}
	})

	t.Run("hooks append in order and continue to policy", func(t *testing.T) {
		g := New[testUser]()
		var order []string
		if err := Register(g, postPolicyFunc(func(ctx context.Context, user *testUser, action string, post *testPost) bool {
			if ctx.Value(ctxKey{}) != "marker" {
				t.Errorf("policy ctx value = %v, want marker", ctx.Value(ctxKey{}))
			}
			order = append(order, "policy")
			return true
		})); err != nil {
			t.Fatalf("Register = %v", err)
		}
		for _, name := range []string{"h1", "h2"} {
			name := name
			if err := Before(g, func(ctx context.Context, user *testUser) (bool, bool) {
				if ctx.Value(ctxKey{}) != "marker" {
					t.Errorf("hook %s ctx value = %v, want marker", name, ctx.Value(ctxKey{}))
				}
				order = append(order, name)
				return false, false
			}); err != nil {
				t.Fatalf("Before = %v", err)
			}
		}
		ctx := context.WithValue(context.Background(), ctxKey{}, "marker")
		if !g.Allow(ctx, &testUser{}, "view", &testPost{}) {
			t.Fatal("Allow = false, want true")
		}
		want := []string{"h1", "h2", "policy"}
		if !reflect.DeepEqual(order, want) {
			t.Fatalf("call order = %v, want %v", order, want)
		}
	})

	t.Run("first decided hook wins", func(t *testing.T) {
		g := New[testUser]()
		var calls []string
		if err := Register(g, postPolicyFunc(func(context.Context, *testUser, string, *testPost) bool {
			calls = append(calls, "policy")
			return true
		})); err != nil {
			t.Fatalf("Register = %v", err)
		}
		addHook := func(name string, allowed, decided bool) {
			t.Helper()
			if err := Before(g, func(context.Context, *testUser) (bool, bool) {
				calls = append(calls, name)
				return allowed, decided
			}); err != nil {
				t.Fatalf("Before(%s) = %v", name, err)
			}
		}
		addHook("h1", false, false)
		addHook("h2", false, true)
		addHook("h3", true, true)

		post := &testPost{ID: 7}
		if g.Allow(context.Background(), &testUser{}, "delete", post) {
			t.Fatal("Allow = true, want false")
		}
		if want := []string{"h1", "h2"}; !reflect.DeepEqual(calls, want) {
			t.Fatalf("Allow call order = %v, want %v", calls, want)
		}

		calls = nil
		err := g.Authorize(context.Background(), &testUser{}, "delete", post)
		if !errors.Is(err, ErrDenied) {
			t.Fatalf("Authorize err = %v, want ErrDenied", err)
		}
		var denied *DeniedError
		if !errors.As(err, &denied) {
			t.Fatalf("Authorize err = %T, want *DeniedError", err)
		}
		if denied.Action != "delete" || denied.Resource != reflect.TypeOf(post).String() {
			t.Fatalf("DeniedError = %+v, want action delete and resource %q", denied, reflect.TypeOf(post).String())
		}
		if want := []string{"h1", "h2"}; !reflect.DeepEqual(calls, want) {
			t.Fatalf("Authorize call order = %v, want %v", calls, want)
		}
	})

	t.Run("first decided allow skips later hooks and policy", func(t *testing.T) {
		g := New[testUser]()
		var calls []string
		if err := Register(g, postPolicyFunc(func(context.Context, *testUser, string, *testPost) bool {
			calls = append(calls, "policy")
			return false
		})); err != nil {
			t.Fatalf("Register = %v", err)
		}
		if err := Before(g, func(context.Context, *testUser) (bool, bool) {
			calls = append(calls, "h1")
			return false, false
		}); err != nil {
			t.Fatalf("Before = %v", err)
		}
		if err := Before(g, func(context.Context, *testUser) (bool, bool) {
			calls = append(calls, "h2")
			return true, true
		}); err != nil {
			t.Fatalf("Before = %v", err)
		}
		if err := Before(g, func(context.Context, *testUser) (bool, bool) {
			calls = append(calls, "h3")
			return false, true
		}); err != nil {
			t.Fatalf("Before = %v", err)
		}
		if !g.Allow(context.Background(), &testUser{}, "view", &testPost{}) {
			t.Fatal("Allow = false, want true")
		}
		if err := g.Authorize(context.Background(), &testUser{}, "view", &testPost{}); err != nil {
			t.Fatalf("Authorize = %v, want nil", err)
		}
		if want := []string{"h1", "h2", "h1", "h2"}; !reflect.DeepEqual(calls, want) {
			t.Fatalf("call order = %v, want %v", calls, want)
		}
	})

	t.Run("nil user passed through to hook and policy", func(t *testing.T) {
		g := New[testUser]()
		var (
			hookCalled   bool
			hookUser     *testUser
			policyCalled bool
			policyUser   *testUser
		)
		if err := Register(g, postPolicyFunc(func(_ context.Context, user *testUser, _ string, _ *testPost) bool {
			policyCalled = true
			policyUser = user
			return true
		})); err != nil {
			t.Fatalf("Register = %v", err)
		}
		if err := Before(g, func(_ context.Context, user *testUser) (bool, bool) {
			hookCalled = true
			hookUser = user
			return false, false
		}); err != nil {
			t.Fatalf("Before = %v", err)
		}
		ctx := context.Background()
		post := &testPost{ID: 1}
		if !g.Allow(ctx, nil, "view", post) {
			t.Fatal("Allow(nil user) = false, want true")
		}
		if !hookCalled || hookUser != nil {
			t.Fatalf("hook saw user = %v (called=%v), want nil", hookUser, hookCalled)
		}
		if !policyCalled || policyUser != nil {
			t.Fatalf("policy saw user = %v (called=%v), want nil", policyUser, policyCalled)
		}
		hookCalled, policyCalled = false, false
		if err := g.Authorize(ctx, nil, "view", post); err != nil {
			t.Fatalf("Authorize(nil user) = %v, want nil", err)
		}
		if !hookCalled || hookUser != nil || !policyCalled || policyUser != nil {
			t.Fatalf("Authorize saw hookUser=%v policyUser=%v (called=%v/%v), want both nil and called", hookUser, policyUser, hookCalled, policyCalled)
		}
	})
}

func TestGate(t *testing.T) {
	t.Run("policy allows and receives arguments", func(t *testing.T) {
		g := New[testUser]()
		var (
			gotCtx    context.Context
			gotUser   *testUser
			gotAction string
			gotPost   *testPost
		)
		if err := Register(g, postPolicyFunc(func(ctx context.Context, user *testUser, action string, post *testPost) bool {
			gotCtx, gotUser, gotAction, gotPost = ctx, user, action, post
			return true
		})); err != nil {
			t.Fatalf("Register = %v", err)
		}
		ctx := context.WithValue(context.Background(), ctxKey{}, "marker")
		user := &testUser{ID: 1}
		post := &testPost{ID: 2}
		for _, action := range []string{"view", "create", "", "custom-Action"} {
			if !g.Allow(ctx, user, action, post) {
				t.Errorf("Allow(%q) = false, want true", action)
			}
			if gotCtx != ctx || gotUser != user || gotAction != action || gotPost != post {
				t.Errorf("Allow(%q) passed ctx=%v user=%v action=%q post=%v", action, gotCtx == ctx, gotUser == user, gotAction, gotPost == post)
			}
			if err := g.Authorize(ctx, user, action, post); err != nil {
				t.Errorf("Authorize(%q) = %v, want nil", action, err)
			}
		}
	})

	t.Run("policy deny yields denied error", func(t *testing.T) {
		g := New[testUser]()
		if err := Register(g, postPolicyFunc(func(context.Context, *testUser, string, *testPost) bool {
			return false
		})); err != nil {
			t.Fatalf("Register = %v", err)
		}
		user := &testUser{ID: 1, Email: "secret@example.com"}
		post := &testPost{ID: 2, Title: "secret title"}
		if g.Allow(context.Background(), user, "update", post) {
			t.Fatal("Allow = true, want false")
		}
		err := g.Authorize(context.Background(), user, "update", post)
		if !errors.Is(err, ErrDenied) {
			t.Fatalf("Authorize err = %v, want ErrDenied", err)
		}
		if errors.Is(err, ErrNoPolicy) {
			t.Fatalf("Authorize err = %v, must not match ErrNoPolicy", err)
		}
		var denied *DeniedError
		if !errors.As(err, &denied) {
			t.Fatalf("Authorize err = %T, want *DeniedError", err)
		}
		if denied.Action != "update" || denied.Resource != reflect.TypeOf(post).String() {
			t.Fatalf("DeniedError = %+v, want action update and resource %q", denied, reflect.TypeOf(post).String())
		}
		if denied.Unwrap() != ErrDenied {
			t.Fatalf("DeniedError.Unwrap() = %v, want ErrDenied", denied.Unwrap())
		}
		if msg := err.Error(); msg == "" || strings.Contains(msg, "secret@example.com") || strings.Contains(msg, "secret title") {
			t.Fatalf("DeniedError message leaks business data or is empty: %q", msg)
		}
	})

	t.Run("nil user passed through", func(t *testing.T) {
		g := New[testUser]()
		var (
			called   bool
			seenUser *testUser
		)
		if err := Register(g, postPolicyFunc(func(_ context.Context, user *testUser, action string, post *testPost) bool {
			called = true
			seenUser = user
			return action == "view" && post != nil && post.Public
		})); err != nil {
			t.Fatalf("Register = %v", err)
		}
		if !g.Allow(context.Background(), nil, "view", &testPost{Public: true}) {
			t.Fatal("guest Allow(public) = false, want true")
		}
		if !called || seenUser != nil {
			t.Fatalf("policy saw user = %v (called=%v), want passthrough nil", seenUser, called)
		}
		if err := g.Authorize(context.Background(), nil, "view", &testPost{Public: true}); err != nil {
			t.Fatalf("guest Authorize(public) = %v, want nil", err)
		}
		err := g.Authorize(context.Background(), nil, "view", &testPost{Public: false})
		if !errors.Is(err, ErrDenied) {
			t.Fatalf("guest Authorize(draft) = %v, want ErrDenied", err)
		}
	})

	t.Run("missing policy untyped nil and unregistered type", func(t *testing.T) {
		g := New[testUser]()
		ctx := context.Background()
		user := &testUser{}

		for _, tc := range []struct {
			name     string
			resource any
		}{
			{"typed nil unregistered", (*testPost)(nil)},
			{"pointer unregistered", &testPost{}},
			{"value unregistered", otherRes{}},
			{"untyped nil", nil},
		} {
			if g.Allow(ctx, user, "view", tc.resource) {
				t.Errorf("%s: Allow = true, want false", tc.name)
			}
			err := g.Authorize(ctx, user, "view", tc.resource)
			if !errors.Is(err, ErrNoPolicy) {
				t.Errorf("%s: Authorize = %v, want ErrNoPolicy", tc.name, err)
			}
			if errors.Is(err, ErrDenied) {
				t.Errorf("%s: Authorize = %v, must not match ErrDenied", tc.name, err)
			}
		}
	})

	t.Run("nil gate fails closed", func(t *testing.T) {
		var g *Gate[testUser]
		ctx := context.Background()
		if g.Allow(ctx, &testUser{}, "view", &testPost{}) {
			t.Fatal("nil gate Allow = true, want false")
		}
		err := g.Authorize(ctx, &testUser{}, "view", &testPost{})
		if !errors.Is(err, ErrNoPolicy) {
			t.Fatalf("nil gate Authorize = %v, want ErrNoPolicy", err)
		}
		if errors.Is(err, ErrDenied) {
			t.Fatalf("nil gate Authorize = %v, must not match ErrDenied", err)
		}
		if g.Allow(ctx, nil, "view", nil) {
			t.Fatal("nil gate Allow(nil resource) = true, want false")
		}
		if err := g.Authorize(ctx, nil, "view", nil); !errors.Is(err, ErrNoPolicy) {
			t.Fatalf("nil gate Authorize(nil resource) = %v, want ErrNoPolicy", err)
		}
	})

	t.Run("before allow skips unregistered and untyped nil", func(t *testing.T) {
		g := New[testUser]()
		if err := Before(g, func(_ context.Context, user *testUser) (bool, bool) {
			if user != nil && user.Role == "admin" {
				return true, true
			}
			return false, false
		}); err != nil {
			t.Fatalf("Before = %v", err)
		}
		ctx := context.Background()
		admin := &testUser{Role: "admin"}

		if !g.Allow(ctx, admin, "delete", &testPost{}) {
			t.Fatal("admin Allow(unregistered typed) = false, want true")
		}
		if err := g.Authorize(ctx, admin, "delete", &testPost{}); err != nil {
			t.Fatalf("admin Authorize(unregistered typed) = %v, want nil", err)
		}
		if !g.Allow(ctx, admin, "delete", nil) {
			t.Fatal("admin Allow(untyped nil) = false, want true")
		}
		if err := g.Authorize(ctx, admin, "delete", nil); err != nil {
			t.Fatalf("admin Authorize(untyped nil) = %v, want nil", err)
		}

		policyCalled := false
		if err := Register(g, postPolicyFunc(func(context.Context, *testUser, string, *testPost) bool {
			policyCalled = true
			return false
		})); err != nil {
			t.Fatalf("Register = %v", err)
		}
		if !g.Allow(ctx, admin, "delete", &testPost{}) {
			t.Fatal("admin Allow(registered deny policy) = false, want true")
		}
		if err := g.Authorize(ctx, admin, "delete", &testPost{}); err != nil {
			t.Fatalf("admin Authorize(registered deny policy) = %v, want nil", err)
		}
		if policyCalled {
			t.Fatal("policy was called despite Before allow")
		}

		guest := &testUser{}
		if err := g.Authorize(ctx, guest, "delete", nil); !errors.Is(err, ErrNoPolicy) {
			t.Fatalf("non-admin Authorize(untyped nil) = %v, want ErrNoPolicy", err)
		}
	})

	t.Run("before deny keeps resource type name", func(t *testing.T) {
		g := New[testUser]()
		if err := Before(g, func(_ context.Context, user *testUser) (bool, bool) {
			if user != nil && user.Role == "banned" {
				return false, true
			}
			return false, false
		}); err != nil {
			t.Fatalf("Before = %v", err)
		}
		ctx := context.Background()
		banned := &testUser{Role: "banned"}

		err := g.Authorize(ctx, banned, "delete", nil)
		if !errors.Is(err, ErrDenied) {
			t.Fatalf("untyped nil deny err = %v, want ErrDenied", err)
		}
		var denied *DeniedError
		if !errors.As(err, &denied) {
			t.Fatalf("untyped nil deny err = %T, want *DeniedError", err)
		}
		if denied.Action != "delete" || denied.Resource != "" {
			t.Fatalf("untyped nil DeniedError = %+v, want action delete and empty resource", denied)
		}

		err = g.Authorize(ctx, banned, "delete", (*testPost)(nil))
		var typedDenied *DeniedError
		if !errors.As(err, &typedDenied) {
			t.Fatalf("typed nil deny err = %v, want *DeniedError", err)
		}
		if want := reflect.TypeOf((*testPost)(nil)).String(); typedDenied.Resource != want {
			t.Fatalf("typed nil DeniedError.Resource = %q, want %q", typedDenied.Resource, want)
		}
	})

	t.Run("typed nil resource resolves registered policy", func(t *testing.T) {
		g := New[testUser]()
		var (
			called bool
			got    *testPost
		)
		if err := Register(g, postPolicyFunc(func(_ context.Context, user *testUser, action string, post *testPost) bool {
			called = true
			got = post
			return action == "create" && post == nil && user != nil
		})); err != nil {
			t.Fatalf("Register = %v", err)
		}
		ctx := context.Background()
		user := &testUser{ID: 1}

		if !g.Allow(ctx, user, "create", (*testPost)(nil)) {
			t.Fatal("Allow(create, typed nil) = false, want true")
		}
		if !called || got != nil {
			t.Fatalf("policy saw post = %v (called=%v), want typed nil", got, called)
		}
		if err := g.Authorize(ctx, user, "create", (*testPost)(nil)); err != nil {
			t.Fatalf("Authorize(create, typed nil) = %v, want nil", err)
		}

		err := g.Authorize(ctx, user, "view", (*testPost)(nil))
		var denied *DeniedError
		if !errors.As(err, &denied) {
			t.Fatalf("Authorize(view, typed nil) = %v, want *DeniedError", err)
		}
		if want := reflect.TypeOf((*testPost)(nil)).String(); denied.Resource != want {
			t.Fatalf("DeniedError.Resource = %q, want %q", denied.Resource, want)
		}
	})

	t.Run("value and pointer resource keys are exact", func(t *testing.T) {
		ctx := context.Background()
		user := &testUser{}

		valueGate := New[testUser]()
		if err := Register(valueGate, allowAllPolicy[testPost]{}); err != nil {
			t.Fatalf("Register(value key) = %v", err)
		}
		if !valueGate.Allow(ctx, user, "view", testPost{}) {
			t.Fatal("value key Allow(value) = false, want true")
		}
		if valueGate.Allow(ctx, user, "view", &testPost{}) {
			t.Fatal("value key Allow(pointer) = true, want false")
		}
		if err := valueGate.Authorize(ctx, user, "view", &testPost{}); !errors.Is(err, ErrNoPolicy) {
			t.Fatalf("value key Authorize(pointer) = %v, want ErrNoPolicy", err)
		}

		pointerGate := New[testUser]()
		if err := Register(pointerGate, allowAllPolicy[*testPost]{}); err != nil {
			t.Fatalf("Register(pointer key) = %v", err)
		}
		if pointerGate.Allow(ctx, user, "view", testPost{}) {
			t.Fatal("pointer key Allow(value) = true, want false")
		}
		if !pointerGate.Allow(ctx, user, "view", &testPost{}) {
			t.Fatal("pointer key Allow(pointer) = false, want true")
		}
		if !pointerGate.Allow(ctx, user, "view", (*testPost)(nil)) {
			t.Fatal("pointer key Allow(typed nil) = false, want true")
		}
	})
}

type concTag1 struct{}
type concTag2 struct{}
type concTag3 struct{}
type concTag4 struct{}
type concTag5 struct{}
type concTag6 struct{}
type concTag7 struct{}
type concTag8 struct{}
type concTag9 struct{}
type concTag10 struct{}

type concRes[T any] struct{}

type reentrantKey struct{}

type reentrantPolicy struct {
	gate *Gate[testUser]
}

func (p reentrantPolicy) Allow(ctx context.Context, user *testUser, action string, _ concRes[concTag2]) bool {
	if _, ok := ctx.Value(reentrantKey{}).(bool); !ok {
		inner := context.WithValue(ctx, reentrantKey{}, true)
		return p.gate.Allow(inner, user, action, concRes[concTag1]{})
	}
	return true
}

func newReentrantHook(g *Gate[testUser]) BeforeFunc[testUser] {
	return func(ctx context.Context, user *testUser) (bool, bool) {
		if _, ok := ctx.Value(reentrantKey{}).(bool); ok {
			return false, false
		}
		inner := context.WithValue(ctx, reentrantKey{}, true)
		_ = g.Allow(inner, user, "view", concRes[concTag1]{})
		return false, false
	}
}

func TestConcurrent(t *testing.T) {
	g := New[testUser]()
	if err := Register(g, allowAllPolicy[concRes[concTag1]]{}); err != nil {
		t.Fatalf("Register(fixed) = %v", err)
	}
	if err := Register(g, reentrantPolicy{gate: g}); err != nil {
		t.Fatalf("Register(reentrant) = %v", err)
	}
	if err := Before(g, newReentrantHook(g)); err != nil {
		t.Fatalf("Before(reentrant) = %v", err)
	}

	errCh := make(chan error, 64)
	var wg sync.WaitGroup

	ctx := context.Background()
	user := &testUser{ID: 1}
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				if !g.Allow(ctx, user, "view", concRes[concTag1]{}) {
					errCh <- errors.New("fixed resource Allow = false")
					return
				}
				if err := g.Authorize(ctx, user, "view", concRes[concTag2]{}); err != nil {
					errCh <- fmt.Errorf("reentrant resource Authorize = %w", err)
					return
				}
				if g.Allow(ctx, nil, "view", concRes[concTag9]{}) {
					errCh <- errors.New("unregistered resource Allow = true")
					return
				}
				if err := g.Authorize(ctx, user, "view", concRes[concTag10]{}); !errors.Is(err, ErrNoPolicy) {
					errCh <- fmt.Errorf("unregistered resource Authorize = %v, want ErrNoPolicy", err)
					return
				}
				for _, resource := range []any{
					concRes[concTag3]{}, concRes[concTag4]{}, concRes[concTag5]{},
					concRes[concTag6]{}, concRes[concTag7]{}, concRes[concTag8]{},
				} {
					err := g.Authorize(ctx, user, "view", resource)
					if err != nil && !errors.Is(err, ErrNoPolicy) {
						errCh <- fmt.Errorf("concurrently registered resource: %w", err)
						return
					}
				}
			}
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		for _, err := range []error{
			Register(g, allowAllPolicy[concRes[concTag3]]{}),
			Register(g, allowAllPolicy[concRes[concTag4]]{}),
			Register(g, allowAllPolicy[concRes[concTag5]]{}),
			Register(g, allowAllPolicy[concRes[concTag6]]{}),
			Register(g, allowAllPolicy[concRes[concTag7]]{}),
			Register(g, allowAllPolicy[concRes[concTag8]]{}),
		} {
			if err != nil {
				errCh <- fmt.Errorf("concurrent Register = %w", err)
				return
			}
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 50 {
			if err := Before(g, func(context.Context, *testUser) (bool, bool) {
				return false, false
			}); err != nil {
				errCh <- fmt.Errorf("concurrent Before = %w", err)
				return
			}
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 50 {
			err := Register(g, allowAllPolicy[concRes[concTag1]]{})
			if !errors.Is(err, ErrAlreadyRegistered) {
				errCh <- fmt.Errorf("concurrent duplicate Register = %v, want ErrAlreadyRegistered", err)
				return
			}
		}
	}()

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("concurrent operations timed out (possible deadlock)")
	}
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
}
