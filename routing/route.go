package routing

import (
	"net/http"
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

func (r *Route) effectiveMiddleware() []gin.HandlerFunc {
	excluded := make(map[string]bool)
	if r.group != nil {
		for _, name := range r.group.without {
			excluded[name] = true
		}
	}
	for _, name := range r.without {
		excluded[name] = true
	}

	chain := make([]gin.HandlerFunc, 0, len(r.middleware))
	if r.group != nil {
		for _, entry := range r.group.middleware {
			if entry.name != "" && excluded[entry.name] {
				continue
			}
			chain = append(chain, entry.handler)
		}
	}
	chain = append(chain, r.middleware...)
	return chain
}
