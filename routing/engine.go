package routing

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yekern/gin-simple-framework/validation"
	"github.com/yekern/gin-simple-framework/web"
)

var anyMethods = []string{
	http.MethodGet,
	http.MethodPost,
	http.MethodPut,
	http.MethodPatch,
	http.MethodHead,
	http.MethodOptions,
	http.MethodDelete,
	http.MethodConnect,
	http.MethodTrace,
}

// Engine wraps *gin.Engine and records route definitions until Build.
type Engine struct {
	*gin.Engine

	cfg      web.Config
	root     RouterGroup
	routes   []*Route
	built    bool
	buildErr error
	lateErr  []error
}

// New creates an Engine from cfg: configures trusted proxies, installs the
// validator into gin, sets gin mode from Debug, and installs Recovery.
func New(cfg web.Config) (*Engine, error) {
	g := gin.New()

	proxies := cfg.TrustedProxies
	if len(proxies) == 0 {
		proxies = nil
	}
	if err := g.SetTrustedProxies(proxies); err != nil {
		return nil, fmt.Errorf("routing: invalid trusted proxies: %w", err)
	}

	validator := cfg.Validator
	if validator == nil {
		created, err := validation.New()
		if err != nil {
			return nil, fmt.Errorf("routing: create validator: %w", err)
		}
		validator = created
	}
	if err := validation.InstallGin(validator); err != nil {
		return nil, fmt.Errorf("routing: install validator: %w", err)
	}

	if cfg.Debug {
		gin.SetMode(gin.DebugMode)
	} else {
		gin.SetMode(gin.ReleaseMode)
	}
	g.Use(web.Recovery(cfg.Logger))

	e := &Engine{Engine: g, cfg: cfg}
	e.root = RouterGroup{engine: e}
	return e, nil
}

// Group creates a child group.
func (e *Engine) Group(path string, handlers ...gin.HandlerFunc) *RouterGroup {
	return e.root.Group(path, handlers...)
}

// Use appends middleware to the root group.
func (e *Engine) Use(mw ...gin.HandlerFunc) *RouterGroup {
	return e.root.Use(mw...)
}

// UseNamed appends named middleware to the root group.
func (e *Engine) UseNamed(name string, mw ...gin.HandlerFunc) *RouterGroup {
	return e.root.UseNamed(name, mw...)
}

// Name sets the root route name prefix.
func (e *Engine) Name(prefix string) *RouterGroup {
	return e.root.Name(prefix)
}

// Where sets a root-level parameter constraint.
func (e *Engine) Where(param string, c Constraint) *RouterGroup {
	return e.root.Where(param, c)
}

// Timeout sets the root timeout scope.
func (e *Engine) Timeout(d time.Duration) *RouterGroup {
	return e.root.Timeout(d)
}

// Without excludes named middleware at the root scope.
func (e *Engine) Without(names ...string) *RouterGroup {
	return e.root.Without(names...)
}

// GET registers a GET route.
func (e *Engine) GET(path string, h web.DataHandlerFunc) *Route {
	return e.root.GET(path, h)
}

// POST registers a POST route.
func (e *Engine) POST(path string, h web.DataHandlerFunc) *Route {
	return e.root.POST(path, h)
}

// PUT registers a PUT route.
func (e *Engine) PUT(path string, h web.DataHandlerFunc) *Route {
	return e.root.PUT(path, h)
}

// PATCH registers a PATCH route.
func (e *Engine) PATCH(path string, h web.DataHandlerFunc) *Route {
	return e.root.PATCH(path, h)
}

// DELETE registers a DELETE route.
func (e *Engine) DELETE(path string, h web.DataHandlerFunc) *Route {
	return e.root.DELETE(path, h)
}

// OPTIONS registers an OPTIONS route.
func (e *Engine) OPTIONS(path string, h web.DataHandlerFunc) *Route {
	return e.root.OPTIONS(path, h)
}

// HEAD registers a HEAD route.
func (e *Engine) HEAD(path string, h web.DataHandlerFunc) *Route {
	return e.root.HEAD(path, h)
}

// ANY registers a route for all methods.
func (e *Engine) ANY(path string, h web.DataHandlerFunc) *Route {
	return e.root.ANY(path, h)
}

// Match registers a route for the given methods; empty methods means all.
func (e *Engine) Match(methods []string, path string, h web.DataHandlerFunc) *Route {
	return e.root.Match(methods, path, h)
}

// Handle registers a raw http.Handler route; empty method means all.
func (e *Engine) Handle(method, path string, h http.Handler) *Route {
	return e.root.Handle(method, path, h)
}

// Resource registers a resourceful route set.
func (e *Engine) Resource(name string, r Resource) {
	e.root.Resource(name, r)
}

// Fallback registers a root fallback handler.
func (e *Engine) Fallback(h web.DataHandlerFunc) {
	e.root.Fallback(h)
}

func (e *Engine) registerRoute(r *Route) {
	chain := r.effectiveMiddleware()
	if r.handler != nil {
		chain = append(chain, web.WrapWith(r.handler, web.WrapOptions{Debug: e.cfg.Debug, Logger: e.cfg.Logger}))
	} else if r.rawHandler != nil {
		raw := r.rawHandler
		chain = append(chain, func(c *gin.Context) {
			raw.ServeHTTP(c.Writer, c.Request)
		})
	} else {
		return
	}
	methods := r.methods
	if len(methods) == 0 {
		methods = []string{"*"}
	}
	for _, method := range methods {
		if method == "*" {
			for _, m := range anyMethods {
				e.Engine.Handle(m, r.path, chain...)
			}
			continue
		}
		e.Engine.Handle(method, r.path, chain...)
	}
}

// Build validates and registers recorded routes into gin once.
func (e *Engine) Build() error {
	if e.built {
		return errors.Join(append([]error{e.buildErr}, e.lateErr...)...)
	}
	e.built = true
	for _, r := range e.routes {
		e.registerRoute(r)
	}
	return e.buildErr
}

// ServeHTTP lazily builds the engine, then serves the request.
func (e *Engine) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if err := e.Build(); err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":50000,"msg":"系统内部错误","data":null}`))
		return
	}
	e.Engine.ServeHTTP(w, req)
}
