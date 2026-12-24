package routing

import (
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yekern/gin-simple-framework/web"
)

// Route is the chainable definition of one registered route.
type Route struct {
	engine     *Engine
	group      *RouterGroup
	methods    []string
	path       string
	name       string
	middleware []gin.HandlerFunc
	wheres     map[string]Constraint
	timeout    time.Duration
	timeoutSet bool
	without    []string
	handler    web.DataHandlerFunc
	rawHandler http.Handler
	docs       RouteDocs
}

// Name sets the full route name under the current group name prefix. An empty
// name leaves the route unnamed.
func (r *Route) Name(name string) *Route {
	if r == nil {
		return r
	}
	if name == "" {
		return r
	}
	if r.group != nil {
		r.name = r.group.namePrefix + name
	} else {
		r.name = name
	}
	return r
}

// Middleware appends unnamed route-level middleware after group middleware.
func (r *Route) Middleware(mw ...gin.HandlerFunc) *Route {
	if r == nil {
		return r
	}
	r.middleware = append(r.middleware, mw...)
	return r
}

// Where sets a route-level parameter constraint.
func (r *Route) Where(param string, c Constraint) *Route {
	if r == nil {
		return r
	}
	if r.wheres == nil {
		r.wheres = make(map[string]Constraint)
	}
	r.wheres[param] = c
	return r
}

// Timeout sets the route timeout; zero clears inherited timeout.
func (r *Route) Timeout(d time.Duration) *Route {
	if r == nil {
		return r
	}
	r.timeout = d
	r.timeoutSet = true
	return r
}

// Without excludes inherited named middleware for this route.
func (r *Route) Without(names ...string) *Route {
	if r == nil {
		return r
	}
	r.without = append(r.without, names...)
	return r
}

func (r *Route) excludedNames() map[string]bool {
	excluded := make(map[string]bool)
	if r.group != nil {
		for _, name := range r.group.without {
			excluded[name] = true
		}
	}
	for _, name := range r.without {
		excluded[name] = true
	}
	return excluded
}

func (r *Route) effectiveMiddleware() []gin.HandlerFunc {
	excluded := r.excludedNames()
	chain := make([]gin.HandlerFunc, 0, len(r.middleware))
	if r.group != nil {
		for _, entry := range r.group.middleware {
			if entry.named && excluded[entry.name] {
				continue
			}
			chain = append(chain, entry.handlers...)
		}
	}
	chain = append(chain, r.middleware...)
	return chain
}

func (r *Route) effectiveNamedMiddleware() []string {
	if r.group == nil {
		return nil
	}
	excluded := r.excludedNames()
	var names []string
	for _, entry := range r.group.middleware {
		if !entry.named || excluded[entry.name] {
			continue
		}
		names = append(names, entry.name)
	}
	return names
}

func routeWildcardParams(path string) map[string]bool {
	params := make(map[string]bool)
	for _, segment := range strings.Split(path, "/") {
		if len(segment) >= 2 && segment[0] == '*' {
			params[segment[1:]] = true
		}
	}
	return params
}

func (r *Route) effectiveConstraints() map[string]Constraint {
	out := make(map[string]Constraint)
	params := routeParamSet(r.path)
	if r.group != nil {
		for param, c := range r.group.wheres {
			if params[param] {
				out[param] = c
			}
		}
	}
	for param, c := range r.wheres {
		out[param] = c
	}
	return out
}

func (r *Route) effectiveTimeout() (time.Duration, bool) {
	if r.timeoutSet {
		return r.timeout, true
	}
	if r.group != nil && r.group.timeoutSet {
		return r.group.timeout, true
	}
	return 0, false
}

func (r *Route) buildChain(cfg web.Config) []gin.HandlerFunc {
	if r.handler == nil && r.rawHandler == nil {
		return nil
	}
	chain := r.effectiveMiddleware()
	if timeout, ok := r.effectiveTimeout(); ok && timeout > 0 {
		chain = append(chain, web.Timeout(timeout))
	}
	if constraints := r.effectiveConstraints(); len(constraints) > 0 {
		fail := web.WrapWith(func(*web.Context) (any, error) {
			return nil, web.NewBizError(notFoundCode, notFoundMsg)
		}, web.WrapOptions{Debug: cfg.Debug, Logger: cfg.Logger})
		chain = append(chain, constraintMiddleware(constraints, routeWildcardParams(r.path), fail))
	}
	if r.handler != nil {
		chain = append(chain, web.WrapWith(r.handler, web.WrapOptions{Debug: cfg.Debug, Logger: cfg.Logger}))
		return chain
	}
	raw := r.rawHandler
	chain = append(chain, func(c *gin.Context) {
		raw.ServeHTTP(c.Writer, c.Request)
	})
	return chain
}
