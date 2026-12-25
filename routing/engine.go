package routing

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yekern/gin-simple-framework/validation"
	"github.com/yekern/gin-simple-framework/web"
)

var middlewareNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

const (
	methodNotAllowedCode = 40500
	methodNotAllowedMsg  = "请求方法不允许"

	defaultFallbackID = 0
)

type fallbackSelectionKey struct{}

type fallbackDef struct {
	id      int
	prefix  string
	group   *RouterGroup
	handler web.DataHandlerFunc
}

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

	cfg          web.Config
	root         RouterGroup
	routes       []*Route
	fallbacks    []*fallbackDef
	nextFallback int
	resourceErrs []error
	built        bool
	buildErr     error
	lateErr      []error
	mu           sync.Mutex
}

// New creates an Engine from cfg: configures trusted proxies, installs the
// validator into gin, sets gin mode from Debug, and installs Recovery.
func New(cfg web.Config) (*Engine, error) {
	if cfg.Debug {
		gin.SetMode(gin.DebugMode)
	} else {
		gin.SetMode(gin.ReleaseMode)
	}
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

	g.Use(web.Recovery(cfg.Logger))

	e := &Engine{Engine: g, cfg: cfg}
	e.root = RouterGroup{engine: e, scope: &middlewareScope{}}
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

// Hidden returns a derived root group whose routes are excluded from generated
// API documentation.
func (e *Engine) Hidden() *RouterGroup {
	return e.root.Hidden()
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

func (e *Engine) registerFallback(g *RouterGroup, h web.DataHandlerFunc) {
	if h == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.built {
		e.lateErr = append(e.lateErr, fmt.Errorf("routing: fallback registered after Build for prefix %q", g.prefix))
		return
	}
	e.nextFallback++
	e.fallbacks = append(e.fallbacks, &fallbackDef{
		id:      e.nextFallback,
		prefix:  g.prefix,
		group:   g.clone(),
		handler: h,
	})
}

func (e *Engine) recordResourceError(err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.built {
		e.lateErr = append(e.lateErr, err)
		return
	}
	e.resourceErrs = append(e.resourceErrs, err)
}

// RouteInfo describes one recorded route for route listing and debugging.
type RouteInfo struct {
	Methods    []string
	Path       string
	Name       string
	Code       string
	Middleware []string
	Raw        bool
	Docs       RouteDocs
}

func routeParamSet(path string) map[string]bool {
	params := make(map[string]bool)
	for _, segment := range strings.Split(path, "/") {
		if len(segment) < 2 || (segment[0] != ':' && segment[0] != '*') {
			continue
		}
		params[segment[1:]] = true
	}
	return params
}

func routeLabel(r *Route) string {
	methods := strings.Join(r.methods, ",")
	if methods == "" {
		methods = "*"
	}
	if r.name != "" {
		return fmt.Sprintf("%s %s %q", methods, r.path, r.name)
	}
	return methods + " " + r.path
}

func validateRouteMiddlewareNames(route *Route, label string) []error {
	return validateGroupMiddlewareNames(route.group, route.without, label)
}

func validateGroupMiddlewareNames(group *RouterGroup, extraWithout []string, label string) []error {
	var errs []error
	seen := make(map[string]bool)
	excluded := make(map[string]bool)
	if group != nil {
		for _, name := range group.without {
			excluded[name] = true
		}
	}
	for _, name := range extraWithout {
		excluded[name] = true
	}
	if group != nil {
		for _, entry := range group.collectScopeEntries() {
			if !entry.named {
				continue
			}
			if !middlewareNamePattern.MatchString(entry.name) {
				errs = append(errs, fmt.Errorf("routing: %s uses invalid named middleware %q", label, entry.name))
				continue
			}
			if excluded[entry.name] {
				continue
			}
			if seen[entry.name] {
				errs = append(errs, fmt.Errorf("routing: %s has duplicate named middleware %q", label, entry.name))
				continue
			}
			seen[entry.name] = true
		}
		for _, name := range group.without {
			if !middlewareNamePattern.MatchString(name) {
				errs = append(errs, fmt.Errorf("routing: %s Without(%q) has invalid middleware name", label, name))
			}
		}
	}
	for _, name := range extraWithout {
		if !middlewareNamePattern.MatchString(name) {
			errs = append(errs, fmt.Errorf("routing: %s Without(%q) has invalid middleware name", label, name))
		}
	}
	return errs
}

func (e *Engine) validateRoutes() []error {
	errs := append([]error(nil), e.resourceErrs...)
	seenMethods := make(map[string]*Route)
	seenNames := make(map[string]*Route)

	for _, route := range e.routes {
		label := routeLabel(route)
		if route.handler == nil && route.rawHandler == nil {
			errs = append(errs, fmt.Errorf("routing: %s has nil handler", label))
		}
		if route.timeoutSet && route.timeout < 0 {
			errs = append(errs, fmt.Errorf("routing: %s has negative timeout %s", label, route.timeout))
		}
		if route.group != nil && route.group.timeoutSet && route.group.timeout < 0 {
			errs = append(errs, fmt.Errorf("routing: %s group has negative timeout %s", label, route.group.timeout))
		}

		if len(route.wheres) > 0 {
			params := routeParamSet(route.path)
			keys := make([]string, 0, len(route.wheres))
			for param := range route.wheres {
				keys = append(keys, param)
			}
			sort.Strings(keys)
			for _, param := range keys {
				if !params[param] {
					errs = append(errs, fmt.Errorf("routing: %s Where(%q) parameter is not in path %q", label, param, route.path))
				}
			}
		}
		effective := route.effectiveConstraints()
		effectiveKeys := make([]string, 0, len(effective))
		for param := range effective {
			effectiveKeys = append(effectiveKeys, param)
		}
		sort.Strings(effectiveKeys)
		for _, param := range effectiveKeys {
			if err := validateConstraint(label, param, effective[param]); err != nil {
				errs = append(errs, err)
			}
		}
		errs = append(errs, validateRouteMiddlewareNames(route, label)...)

		if route.name != "" {
			if previous, ok := seenNames[route.name]; ok {
				errs = append(errs, fmt.Errorf("routing: duplicate route name %q for %s and %s", route.name, routeLabel(previous), label))
			} else {
				seenNames[route.name] = route
			}
		}

		methods := route.methods
		if len(methods) == 0 {
			methods = []string{"*"}
		}
		expanded := methods
		if len(methods) == 1 && methods[0] == "*" {
			expanded = anyMethods
		}
		for _, method := range expanded {
			key := method + " " + route.path
			if previous, ok := seenMethods[key]; ok {
				errs = append(errs, fmt.Errorf("routing: duplicate route %s %s (first registered by %s)", method, route.path, routeLabel(previous)))
				break
			}
			seenMethods[key] = route
		}
	}
	for _, def := range e.fallbacks {
		label := fmt.Sprintf("fallback for prefix %q", normalizeFallbackPrefix(def.prefix))
		if !isStaticFallbackPrefix(def.prefix) {
			errs = append(errs, fmt.Errorf("routing: %s prefix must not contain parameters", label))
		}
		errs = append(errs, validateGroupMiddlewareNames(def.group, nil, label)...)
	}
	return errs
}

func (e *Engine) registerRoute(r *Route) error {
	chain := r.buildChain(e.cfg)
	if len(chain) == 0 {
		return nil
	}
	methods := r.methods
	if len(methods) == 0 {
		methods = []string{"*"}
	}
	var errs []error
	for _, method := range methods {
		if method == "*" {
			for _, m := range anyMethods {
				if err := e.registerGinRoute(m, r.path, chain); err != nil {
					errs = append(errs, err)
				}
			}
			continue
		}
		if err := e.registerGinRoute(method, r.path, chain); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (e *Engine) registerGinRoute(method, path string, chain []gin.HandlerFunc) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("routing: register %s %s: %v", method, path, recovered)
		}
	}()
	e.Engine.Handle(method, path, chain...)
	return nil
}

func sortedRouteMethods(methods []string) []string {
	if len(methods) == 0 || (len(methods) == 1 && methods[0] == "*") {
		return []string{"*"}
	}
	seen := make(map[string]bool, len(methods))
	out := make([]string, 0, len(methods))
	for _, method := range methods {
		method = strings.ToUpper(strings.TrimSpace(method))
		if method == "" || seen[method] {
			continue
		}
		seen[method] = true
		out = append(out, method)
	}
	if len(out) == 0 {
		return []string{"*"}
	}
	sort.Strings(out)
	return out
}

// Routes returns route metadata in registration order.
func (e *Engine) Routes() []RouteInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	infos := make([]RouteInfo, 0, len(e.routes))
	for _, route := range e.routes {
		docs := cloneRouteDocs(route.docs)
		if route.group != nil && route.group.docsHidden {
			docs.Hidden = true
		}
		infos = append(infos, RouteInfo{
			Methods:    sortedRouteMethods(route.methods),
			Path:       route.path,
			Name:       route.name,
			Code:       route.code,
			Middleware: route.effectiveNamedMiddleware(),
			Raw:        route.rawHandler != nil,
			Docs:       docs,
		})
	}
	return infos
}

// URL builds a path for a named route from the currently recorded routes. It
// works both before and after Build.
func (e *Engine) URL(name string, params map[string]string) (string, error) {
	if name == "" {
		return "", errors.New("routing: route name must not be empty")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	var matches []*Route
	for _, route := range e.routes {
		if route.name == name {
			matches = append(matches, route)
		}
	}
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("routing: route %q not found", name)
	case 1:
		return buildRouteURL(matches[0].path, params)
	default:
		return "", fmt.Errorf("routing: duplicate route name %q", name)
	}
}

func buildRouteURL(pattern string, params map[string]string) (string, error) {
	segments := strings.Split(pattern, "/")
	for i, segment := range segments {
		if len(segment) < 2 || (segment[0] != ':' && segment[0] != '*') {
			continue
		}
		param := segment[1:]
		value, ok := params[param]
		if !ok {
			return "", fmt.Errorf("routing: missing parameter %q for route %q", param, pattern)
		}
		switch segment[0] {
		case ':':
			segments[i] = url.PathEscape(value)
		case '*':
			parts := strings.Split(value, "/")
			for j := range parts {
				parts[j] = url.PathEscape(parts[j])
			}
			segments[i] = strings.Join(parts, "/")
		}
	}
	return strings.Join(segments, "/"), nil
}

// Build validates and registers recorded routes into gin once.
func (e *Engine) Build() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.built {
		if len(e.lateErr) == 0 {
			return e.buildErr
		}
		return errors.Join(append([]error{e.buildErr}, e.lateErr...)...)
	}
	errs := e.validateRoutes()
	if len(errs) == 0 {
		for _, route := range e.routes {
			if err := e.registerRoute(route); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if len(errs) == 0 {
		e.installErrorHandlers()
	}
	if len(errs) > 0 {
		e.buildErr = errors.Join(errs...)
	}
	e.built = true
	return e.buildErr
}

func normalizeFallbackPrefix(prefix string) string {
	trimmed := strings.Trim(prefix, "/")
	if trimmed == "" {
		return ""
	}
	return "/" + trimmed
}

func isStaticFallbackPrefix(prefix string) bool {
	for _, segment := range strings.Split(prefix, "/") {
		if strings.HasPrefix(segment, ":") || strings.HasPrefix(segment, "*") {
			return false
		}
	}
	return true
}

func matchFallbackPrefix(path, prefix string) (string, bool) {
	normalized := normalizeFallbackPrefix(prefix)
	if normalized == "" {
		return strings.TrimPrefix(path, "/"), true
	}
	if path == normalized {
		return "", true
	}
	if strings.HasPrefix(path, normalized+"/") {
		return path[len(normalized)+1:], true
	}
	return "", false
}

func (e *Engine) installErrorHandlers() {
	e.Engine.HandleMethodNotAllowed = true
	defs := append([]*fallbackDef(nil), e.fallbacks...)
	rootMW := e.root.effectiveMiddleware()
	fail404 := web.WrapWith(func(*web.Context) (any, error) {
		return nil, web.NewBizError(notFoundCode, notFoundMsg)
	}, web.WrapOptions{Debug: e.cfg.Debug, Logger: e.cfg.Logger})
	fail405 := web.WrapWith(func(*web.Context) (any, error) {
		return nil, web.NewBizError(methodNotAllowedCode, methodNotAllowedMsg)
	}, web.WrapOptions{Debug: e.cfg.Debug, Logger: e.cfg.Logger})

	e.Engine.NoRoute(e.buildNoRouteChain(defs, rootMW, fail404)...)
	noMethodChain := make([]gin.HandlerFunc, 0, len(rootMW)+1)
	noMethodChain = append(noMethodChain, rootMW...)
	noMethodChain = append(noMethodChain, fail405)
	e.Engine.NoMethod(noMethodChain...)
}

func (e *Engine) buildNoRouteChain(defs []*fallbackDef, rootMW []gin.HandlerFunc, fail404 gin.HandlerFunc) []gin.HandlerFunc {
	wrapped := make(map[int]gin.HandlerFunc, len(defs))
	for _, def := range defs {
		wrapped[def.id] = web.WrapWith(def.handler, web.WrapOptions{Debug: e.cfg.Debug, Logger: e.cfg.Logger})
	}

	// Every fallback chain resolves the final root → group middleware from the
	// live scopes once; rootMW covers only the default 404 path when no custom
	// fallback matches, so root middleware is neither skipped nor duplicated.
	defMiddleware := make([][]gin.HandlerFunc, len(defs))
	capacity := 2 + len(rootMW)
	for i, def := range defs {
		defMiddleware[i] = def.group.effectiveMiddleware()
		capacity += len(defMiddleware[i])
	}
	chain := make([]gin.HandlerFunc, 0, capacity)

	chain = append(chain, func(c *gin.Context) {
		selected := defaultFallbackID
		bestLen := -1
		rest := ""
		path := c.Request.URL.Path
		for _, def := range defs {
			candidateRest, matched := matchFallbackPrefix(path, def.prefix)
			if !matched {
				continue
			}
			prefixLen := len(normalizeFallbackPrefix(def.prefix))
			if prefixLen >= bestLen {
				bestLen = prefixLen
				selected = def.id
				rest = candidateRest
			}
		}
		c.Set(fallbackSelectionKey{}, selected)
		c.Params = c.Params[:0]
		if selected != defaultFallbackID {
			c.Params = append(c.Params, gin.Param{Key: "fallback", Value: rest})
		}
		c.Next()
	})

	for i, def := range defs {
		id := def.id
		for _, mw := range defMiddleware[i] {
			middleware := mw
			chain = append(chain, func(c *gin.Context) {
				if c.GetInt(fallbackSelectionKey{}) != id {
					return
				}
				middleware(c)
			})
		}
	}
	for _, mw := range rootMW {
		middleware := mw
		chain = append(chain, func(c *gin.Context) {
			if c.GetInt(fallbackSelectionKey{}) != defaultFallbackID {
				return
			}
			middleware(c)
		})
	}
	chain = append(chain, func(c *gin.Context) {
		selected := c.GetInt(fallbackSelectionKey{})
		if handler, ok := wrapped[selected]; ok {
			handler(c)
			return
		}
		fail404(c)
	})
	return chain
}

// Run builds recorded routes, then delegates to gin.Engine.Run. When Build
// fails (including late registration errors), Run returns the error without
// listening.
func (e *Engine) Run(addr ...string) error {
	if err := e.Build(); err != nil {
		return err
	}
	return e.Engine.Run(addr...)
}

// RunTLS builds recorded routes, then delegates to gin.Engine.RunTLS.
func (e *Engine) RunTLS(addr, certFile, keyFile string) error {
	if err := e.Build(); err != nil {
		return err
	}
	return e.Engine.RunTLS(addr, certFile, keyFile)
}

// RunUnix builds recorded routes, then delegates to gin.Engine.RunUnix.
func (e *Engine) RunUnix(file string) error {
	if err := e.Build(); err != nil {
		return err
	}
	return e.Engine.RunUnix(file)
}

// RunFd builds recorded routes, then delegates to gin.Engine.RunFd.
func (e *Engine) RunFd(fd int) error {
	if err := e.Build(); err != nil {
		return err
	}
	return e.Engine.RunFd(fd)
}

// RunListener builds recorded routes, then delegates to gin.Engine.RunListener.
func (e *Engine) RunListener(listener net.Listener) error {
	if err := e.Build(); err != nil {
		return err
	}
	return e.Engine.RunListener(listener)
}

// RunQUIC builds recorded routes, then delegates to gin.Engine.RunQUIC.
func (e *Engine) RunQUIC(addr, certFile, keyFile string) error {
	if err := e.Build(); err != nil {
		return err
	}
	return e.Engine.RunQUIC(addr, certFile, keyFile)
}

// ServeHTTP lazily builds the engine, then serves the request.
func (e *Engine) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if err := e.Build(); err != nil {
		logger := e.cfg.Logger
		if logger == nil {
			logger = slog.Default()
		}
		logger.With("component", "http").Error("routing build failed", "error", err.Error())
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":50000,"msg":"系统内部错误","data":null}`))
		return
	}
	e.Engine.ServeHTTP(w, req)
}
