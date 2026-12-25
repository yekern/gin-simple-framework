package routing

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yekern/gin-simple-framework/web"
)

type middlewareEntry struct {
	name     string
	named    bool
	handlers []gin.HandlerFunc
}

// middlewareScope is a linked chain of middleware entries from the root group
// down to a group. Use/UseNamed append to the linked node, so middleware is
// resolved from the final root/group state at Build time.
type middlewareScope struct {
	parent  *middlewareScope
	entries []middlewareEntry
}

// RouterGroup carries route scope: prefix, name prefix, middleware, constraints,
// timeout, and exclusions.
type RouterGroup struct {
	engine     *Engine
	prefix     string
	namePrefix string
	scope      *middlewareScope
	without    []string
	wheres     map[string]Constraint
	timeout    time.Duration
	timeoutSet bool
	docsHidden bool
}

func (g *RouterGroup) scopeNode() *middlewareScope {
	if g.scope == nil {
		g.scope = &middlewareScope{}
	}
	return g.scope
}

func (g *RouterGroup) derived() *RouterGroup {
	child := g.clone()
	child.scope = &middlewareScope{parent: g.scopeNode()}
	return child
}

func joinRoutePath(base, relative string) string {
	if relative == "" {
		if base == "" {
			return "/"
		}
		return base
	}
	if !strings.HasPrefix(relative, "/") {
		relative = "/" + relative
	}
	if base == "" || base == "/" {
		return relative
	}
	return strings.TrimSuffix(base, "/") + relative
}

func (g *RouterGroup) clone() *RouterGroup {
	cp := *g
	cp.without = append([]string(nil), g.without...)
	if g.wheres != nil {
		cp.wheres = make(map[string]Constraint, len(g.wheres))
		for key, value := range g.wheres {
			cp.wheres[key] = value
		}
	}
	return &cp
}

func normalizeRouteMethods(methods []string) []string {
	if len(methods) == 0 {
		return []string{"*"}
	}
	out := make([]string, 0, len(methods))
	seen := make(map[string]bool, len(methods))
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
	return out
}

// Group creates a child group with a joined path prefix and group middleware.
func (g *RouterGroup) Group(path string, handlers ...gin.HandlerFunc) *RouterGroup {
	child := g.derived()
	child.prefix = joinRoutePath(g.prefix, path)
	for _, handler := range handlers {
		child.scope.entries = append(child.scope.entries, middlewareEntry{handlers: []gin.HandlerFunc{handler}})
	}
	return child
}

// Use appends unnamed middleware to the group in place.
func (g *RouterGroup) Use(mw ...gin.HandlerFunc) *RouterGroup {
	scope := g.scopeNode()
	for _, handler := range mw {
		scope.entries = append(scope.entries, middlewareEntry{handlers: []gin.HandlerFunc{handler}})
	}
	return g
}

// UseNamed appends named middleware to the group in place. An empty handler
// list is a no-op.
func (g *RouterGroup) UseNamed(name string, mw ...gin.HandlerFunc) *RouterGroup {
	if len(mw) == 0 {
		return g
	}
	scope := g.scopeNode()
	scope.entries = append(scope.entries, middlewareEntry{
		name:     name,
		named:    true,
		handlers: append([]gin.HandlerFunc(nil), mw...),
	})
	return g
}

// Name returns a derived group with prefix appended to the route name prefix.
func (g *RouterGroup) Name(prefix string) *RouterGroup {
	child := g.derived()
	child.namePrefix = g.namePrefix + prefix
	return child
}

// Hidden returns a derived group whose routes (and descendant groups) are
// excluded from generated API documentation. The original group is unchanged.
func (g *RouterGroup) Hidden() *RouterGroup {
	child := g.derived()
	child.docsHidden = true
	return child
}

// Where returns a derived group with an additional parameter constraint.
func (g *RouterGroup) Where(param string, c Constraint) *RouterGroup {
	child := g.derived()
	if child.wheres == nil {
		child.wheres = make(map[string]Constraint)
	}
	child.wheres[param] = c
	return child
}

// Timeout returns a derived group with a timeout scope.
func (g *RouterGroup) Timeout(d time.Duration) *RouterGroup {
	child := g.derived()
	child.timeout = d
	child.timeoutSet = true
	return child
}

// Without returns a derived group excluding inherited named middleware.
func (g *RouterGroup) Without(names ...string) *RouterGroup {
	child := g.derived()
	child.without = append(child.without, names...)
	return child
}

func (g *RouterGroup) collectScopeEntries() []middlewareEntry {
	var scopes []*middlewareScope
	for scope := g.scope; scope != nil; scope = scope.parent {
		scopes = append(scopes, scope)
	}
	var entries []middlewareEntry
	for i := len(scopes) - 1; i >= 0; i-- {
		entries = append(entries, scopes[i].entries...)
	}
	return entries
}

func (g *RouterGroup) exclusions(extraWithout []string) map[string]bool {
	excluded := make(map[string]bool, len(g.without)+len(extraWithout))
	for _, name := range g.without {
		excluded[name] = true
	}
	for _, name := range extraWithout {
		excluded[name] = true
	}
	return excluded
}

func (g *RouterGroup) effectiveMiddleware() []gin.HandlerFunc {
	return g.middlewareChain(nil)
}

func (g *RouterGroup) middlewareChain(extraWithout []string) []gin.HandlerFunc {
	if g == nil {
		return nil
	}
	excluded := g.exclusions(extraWithout)
	entries := g.collectScopeEntries()
	chain := make([]gin.HandlerFunc, 0, len(entries))
	for _, entry := range entries {
		if entry.named && excluded[entry.name] {
			continue
		}
		chain = append(chain, entry.handlers...)
	}
	return chain
}

func (g *RouterGroup) namedMiddleware(extraWithout []string) []string {
	if g == nil {
		return nil
	}
	excluded := g.exclusions(extraWithout)
	var names []string
	for _, entry := range g.collectScopeEntries() {
		if !entry.named || excluded[entry.name] {
			continue
		}
		names = append(names, entry.name)
	}
	return names
}

// Fallback registers a fallback handler on this group.
func (g *RouterGroup) Fallback(h web.DataHandlerFunc) {
	g.engine.registerFallback(g, h)
}

// GET registers a GET route.
func (g *RouterGroup) GET(path string, h web.DataHandlerFunc) *Route {
	return g.addRoute([]string{http.MethodGet}, path, h, nil)
}

// POST registers a POST route.
func (g *RouterGroup) POST(path string, h web.DataHandlerFunc) *Route {
	return g.addRoute([]string{http.MethodPost}, path, h, nil)
}

// PUT registers a PUT route.
func (g *RouterGroup) PUT(path string, h web.DataHandlerFunc) *Route {
	return g.addRoute([]string{http.MethodPut}, path, h, nil)
}

// PATCH registers a PATCH route.
func (g *RouterGroup) PATCH(path string, h web.DataHandlerFunc) *Route {
	return g.addRoute([]string{http.MethodPatch}, path, h, nil)
}

// DELETE registers a DELETE route.
func (g *RouterGroup) DELETE(path string, h web.DataHandlerFunc) *Route {
	return g.addRoute([]string{http.MethodDelete}, path, h, nil)
}

// OPTIONS registers an OPTIONS route.
func (g *RouterGroup) OPTIONS(path string, h web.DataHandlerFunc) *Route {
	return g.addRoute([]string{http.MethodOptions}, path, h, nil)
}

// HEAD registers a HEAD route.
func (g *RouterGroup) HEAD(path string, h web.DataHandlerFunc) *Route {
	return g.addRoute([]string{http.MethodHead}, path, h, nil)
}

// ANY registers a route for all methods.
func (g *RouterGroup) ANY(path string, h web.DataHandlerFunc) *Route {
	return g.addRoute([]string{"*"}, path, h, nil)
}

// Match registers a route for the given methods; empty methods means all.
func (g *RouterGroup) Match(methods []string, path string, h web.DataHandlerFunc) *Route {
	return g.addRoute(normalizeRouteMethods(methods), path, h, nil)
}

// Handle registers a raw http.Handler route; empty method means all.
func (g *RouterGroup) Handle(method, path string, h http.Handler) *Route {
	methods := []string{"*"}
	if strings.TrimSpace(method) != "" {
		methods = normalizeRouteMethods([]string{method})
	}
	return g.addRoute(methods, path, nil, h)
}

// Resource registers the CRUD routes described by r.
func (g *RouterGroup) Resource(name string, r Resource) {
	base := strings.Trim(name, "/")
	if base == "" {
		g.engine.recordResourceError(fmt.Errorf("routing: resource name must not be empty"))
		return
	}
	param := r.Parameter
	if param == "" {
		param = "id"
	}
	if !resourceParamPattern.MatchString(param) {
		g.engine.recordResourceError(fmt.Errorf("routing: resource %q parameter %q is invalid", base, param))
		return
	}
	collection := "/" + base
	member := collection + "/:" + param
	routeName := base + "."
	if r.Index != nil {
		g.GET(collection, r.Index).Name(routeName + "index")
	}
	if r.Store != nil {
		g.POST(collection, r.Store).Name(routeName + "store")
	}
	if r.Show != nil {
		g.GET(member, r.Show).Name(routeName + "show")
	}
	if r.Update != nil {
		g.addRoute([]string{http.MethodPut, http.MethodPatch}, member, r.Update, nil).Name(routeName + "update")
	}
	if r.Destroy != nil {
		g.DELETE(member, r.Destroy).Name(routeName + "destroy")
	}
}

func (g *RouterGroup) addRoute(methods []string, path string, handler web.DataHandlerFunc, raw http.Handler) *Route {
	route := &Route{
		engine:     g.engine,
		group:      g.clone(),
		methods:    methods,
		path:       joinRoutePath(g.prefix, path),
		handler:    handler,
		rawHandler: raw,
	}
	g.engine.mu.Lock()
	defer g.engine.mu.Unlock()
	if g.engine.built {
		g.engine.lateErr = append(g.engine.lateErr, fmt.Errorf("routing: route registered after Build: %s %s", strings.Join(methods, ","), route.path))
		return route
	}
	g.engine.routes = append(g.engine.routes, route)
	return route
}
