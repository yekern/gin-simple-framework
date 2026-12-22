// Package routing wraps gin with route scopes, named middleware, constraints,
// resources, fallbacks, and a build step that registers validated routes.
package routing

// Constraint reports whether a path parameter value is acceptable.
type Constraint func(value string) bool
