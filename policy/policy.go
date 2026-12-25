// Package policy provides opt-in resource-level authorization: typed policies,
// a per-user-type Gate, global Before hooks, and HTTP middleware.
package policy

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
)

// Policy is the resource policy contract. R is the resource type (pointer types
// such as *Post are recommended); action is a business-defined string.
type Policy[U, R any] interface {
	Allow(ctx context.Context, user *U, action string, resource R) bool
}

// BeforeFunc is a global hook evaluated before any policy. decided=false means
// "no opinion, continue"; the first decided=true hook decides the outcome.
type BeforeFunc[U any] func(ctx context.Context, user *U) (allowed bool, decided bool)

// Gate is an authorizer scoped to user type U. Construct it with New; a nil
// Gate behaves as if no policy is registered (fail-closed).
type Gate[U any] struct {
	mu       sync.RWMutex
	policies map[reflect.Type]func(context.Context, *U, string, any) bool
	before   []BeforeFunc[U]
}

// New returns an empty Gate for user type U.
func New[U any]() *Gate[U] {
	return &Gate[U]{
		policies: make(map[reflect.Type]func(context.Context, *U, string, any) bool),
	}
}

// Register registers p for the exact type R. R must be a concrete type and a
// resource type can only be registered once.
func Register[U, R any](g *Gate[U], p Policy[U, R]) error {
	if g == nil || isNilValue(p) {
		return ErrInvalidRegistration
	}
	rt := reflect.TypeFor[R]()
	if rt.Kind() == reflect.Interface {
		return ErrInvalidRegistration
	}
	allow := func(ctx context.Context, user *U, action string, resource any) bool {
		r, ok := resource.(R)
		if !ok {
			return false
		}
		return p.Allow(ctx, user, action, r)
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.policies == nil {
		g.policies = make(map[reflect.Type]func(context.Context, *U, string, any) bool)
	}
	if _, exists := g.policies[rt]; exists {
		return ErrAlreadyRegistered
	}
	g.policies[rt] = allow
	return nil
}

// Before appends a global hook. Hooks run in registration order; the first
// decided=true hook decides the outcome for all actions and resource types.
func Before[U any](g *Gate[U], hook BeforeFunc[U]) error {
	if g == nil || hook == nil {
		return ErrInvalidRegistration
	}
	g.mu.Lock()
	g.before = append(g.before, hook)
	g.mu.Unlock()
	return nil
}

// Allow reports whether the user may perform action on resource. Without a
// deciding Before hook, missing gates, unregistered resource types, and untyped
// nil resources all return false.
func (g *Gate[U]) Allow(ctx context.Context, user *U, action string, resource any) bool {
	verdict, _ := g.decide(ctx, user, action, resource)
	return verdict == verdictAllowed
}

// Authorize returns nil when allowed. A Before hook or policy denial returns
// *DeniedError (errors.Is ErrDenied); without a deciding Before hook, a nil
// Gate, an unregistered resource type, or an untyped nil resource returns an
// error wrapping ErrNoPolicy.
func (g *Gate[U]) Authorize(ctx context.Context, user *U, action string, resource any) error {
	if g == nil {
		return fmt.Errorf("policy: nil gate: %w", ErrNoPolicy)
	}
	verdict, typeName := g.decide(ctx, user, action, resource)
	switch verdict {
	case verdictAllowed:
		return nil
	case verdictDenied:
		return &DeniedError{Action: action, Resource: typeName}
	default:
		return fmt.Errorf("policy: action %q has no policy for resource %q: %w", action, typeName, ErrNoPolicy)
	}
}

// DeniedError describes a denied action. Resource is the dynamic type name of
// the resource ("" for an untyped nil resource).
type DeniedError struct {
	Action   string
	Resource string
}

// Error implements error.
func (e *DeniedError) Error() string {
	if e.Resource == "" {
		return fmt.Sprintf("policy: action %q denied", e.Action)
	}
	return fmt.Sprintf("policy: action %q denied on resource %s", e.Action, e.Resource)
}

// Unwrap returns ErrDenied so errors.Is(err, ErrDenied) matches.
func (e *DeniedError) Unwrap() error { return ErrDenied }

// Sentinel errors returned or wrapped by Gate operations.
var (
	ErrDenied              = errors.New("policy: denied")
	ErrNoPolicy            = errors.New("policy: no policy registered")
	ErrAlreadyRegistered   = errors.New("policy: policy already registered")
	ErrInvalidRegistration = errors.New("policy: invalid registration")
)

type verdict int

const (
	verdictNoPolicy verdict = iota
	verdictAllowed
	verdictDenied
)

func (g *Gate[U]) decide(ctx context.Context, user *U, action string, resource any) (verdict, string) {
	if g == nil {
		return verdictNoPolicy, ""
	}
	hooks, allow := g.snapshot(resource)
	typeName := resourceTypeName(resource)
	for _, hook := range hooks {
		allowed, decided := hook(ctx, user)
		if decided {
			if allowed {
				return verdictAllowed, typeName
			}
			return verdictDenied, typeName
		}
	}
	if allow == nil {
		return verdictNoPolicy, typeName
	}
	if allow(ctx, user, action, resource) {
		return verdictAllowed, typeName
	}
	return verdictDenied, typeName
}

func (g *Gate[U]) snapshot(resource any) ([]BeforeFunc[U], func(context.Context, *U, string, any) bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	hooks := g.before
	if len(hooks) > 0 {
		hooks = append([]BeforeFunc[U](nil), hooks...)
	}
	var allow func(context.Context, *U, string, any) bool
	if rt := reflect.TypeOf(resource); rt != nil {
		allow = g.policies[rt]
	}
	return hooks, allow
}

func resourceTypeName(resource any) string {
	rt := reflect.TypeOf(resource)
	if rt == nil {
		return ""
	}
	return rt.String()
}

func isNilValue(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Ptr, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}
