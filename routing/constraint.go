// Package routing wraps gin with route scopes, named middleware, constraints,
// resources, fallbacks, and a build step that registers validated routes.
package routing

import (
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"
)

// Constraint reports whether a path parameter value is acceptable.
type Constraint func(value string) bool

const (
	notFoundCode = 40400
	notFoundMsg  = "资源不存在"
)

var (
	numberPattern       = regexp.MustCompile(`^[0-9]+$`)
	alphaPattern        = regexp.MustCompile(`^[A-Za-z]+$`)
	alphaNumericPattern = regexp.MustCompile(`^[A-Za-z0-9]+$`)
	uuidPattern         = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	ulidPattern         = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{26}$`)

	// Number accepts one or more ASCII digits.
	Number Constraint = func(value string) bool { return numberPattern.MatchString(value) }
	// Alpha accepts one or more ASCII letters.
	Alpha Constraint = func(value string) bool { return alphaPattern.MatchString(value) }
	// AlphaNumeric accepts one or more ASCII letters or digits.
	AlphaNumeric Constraint = func(value string) bool { return alphaNumericPattern.MatchString(value) }
	// UUID accepts the 8-4-4-4-12 hexadecimal UUID form.
	UUID Constraint = func(value string) bool { return uuidPattern.MatchString(value) }
	// ULID accepts the 26-character uppercase Crockford base32 form.
	ULID Constraint = func(value string) bool { return ulidPattern.MatchString(value) }

	invalidRegexpConstraint Constraint = func(string) bool { return false }
)

// In accepts values equal to one of the given strings.
func In(values ...string) Constraint {
	allowed := append([]string(nil), values...)
	return func(value string) bool {
		for _, candidate := range allowed {
			if value == candidate {
				return true
			}
		}
		return false
	}
}

// Matches accepts values matched by regexp.MatchString(expr, value). An
// invalid expression makes Build fail.
func Matches(expr string) Constraint {
	re, err := regexp.Compile(expr)
	if err != nil {
		return invalidRegexpConstraint
	}
	return func(value string) bool { return re.MatchString(value) }
}

func isInvalidRegexp(c Constraint) bool {
	return c != nil && reflect.ValueOf(c).Pointer() == reflect.ValueOf(invalidRegexpConstraint).Pointer()
}

func validateConstraint(routeLabel, param string, c Constraint) error {
	if c == nil {
		return fmt.Errorf("routing: %s Where(%q): nil constraint", routeLabel, param)
	}
	if isInvalidRegexp(c) {
		return fmt.Errorf("routing: %s Where(%q): invalid Matches regexp", routeLabel, param)
	}
	return nil
}

func constraintMiddleware(constraints map[string]Constraint, wildcards map[string]bool, fail gin.HandlerFunc) gin.HandlerFunc {
	params := make([]string, 0, len(constraints))
	for param := range constraints {
		params = append(params, param)
	}
	sort.Strings(params)
	return func(c *gin.Context) {
		for _, param := range params {
			value := c.Param(param)
			if wildcards[param] {
				value = strings.TrimPrefix(value, "/")
			}
			if !constraints[param](value) {
				fail(c)
				c.Abort()
				return
			}
		}
		c.Next()
	}
}
