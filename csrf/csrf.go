// Package csrf provides stateless double-submit CSRF protection backed by
// signed cookies from the cookie package.
package csrf

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/yekern/gin-simple-framework/cookie"
	"github.com/yekern/gin-simple-framework/web"
)

const (
	defaultCookieName       = "XSRF-TOKEN"
	defaultHeaderName       = "X-CSRF-TOKEN"
	defaultCookieHeaderName = "X-XSRF-TOKEN"
	defaultFieldName        = "_token"
	defaultLifetime         = 2 * time.Hour
)

// Options configures the CSRF protector. Zero-value strings and Lifetime use
// their defaults.
type Options struct {
	Cookie       string        // signed token cookie name, default XSRF-TOKEN
	Header       string        // raw token header name, default X-CSRF-TOKEN
	CookieHeader string        // signed cookie header name, default X-XSRF-TOKEN
	Field        string        // form field name, default _token
	Lifetime     time.Duration // token and cookie lifetime, default 2h
}

// Protector implements stateless double-submit CSRF protection. It is
// immutable after construction and safe for concurrent use.
type Protector struct {
	jar  *cookie.Jar
	opts Options
}

// New validates opts and jar, then returns a ready-to-use Protector.
func New(jar *cookie.Jar, opts Options) (*Protector, error) {
	if jar == nil {
		return nil, errors.New("csrf: cookie jar is required")
	}
	opts = normalizeOptions(opts)
	if opts.Lifetime < 0 {
		return nil, errors.New("csrf: lifetime must not be negative")
	}
	if !isToken(opts.Cookie) {
		return nil, errors.New("csrf: invalid cookie name")
	}
	if !isToken(opts.Header) {
		return nil, errors.New("csrf: invalid header name")
	}
	if !isToken(opts.CookieHeader) {
		return nil, errors.New("csrf: invalid cookie header name")
	}
	if strings.TrimSpace(opts.Field) == "" {
		return nil, errors.New("csrf: form field name is required")
	}
	if _, err := jar.Signed(opts.Cookie, "probe", 0); err != nil {
		return nil, fmt.Errorf("csrf: cookie jar cannot sign: %w", err)
	}
	return &Protector{jar: jar, opts: opts}, nil
}

func normalizeOptions(opts Options) Options {
	if opts.Cookie == "" {
		opts.Cookie = defaultCookieName
	}
	if opts.Header == "" {
		opts.Header = defaultHeaderName
	}
	if opts.CookieHeader == "" {
		opts.CookieHeader = defaultCookieHeaderName
	}
	if opts.Field == "" {
		opts.Field = defaultFieldName
	}
	if opts.Lifetime == 0 {
		opts.Lifetime = defaultLifetime
	}
	return opts
}

// Middleware verifies the signed token cookie, issuing a new one for safe
// methods when it is missing or invalid, and validates the request token for
// all other methods.
func (p *Protector) Middleware() web.MiddlewareFunc {
	return func(c *web.Context) {
		if c == nil || c.Context == nil || c.Request == nil {
			return
		}
		rawToken, err := p.jar.GetSigned(c, p.opts.Cookie)
		if err == nil && rawToken != "" {
			c.Set(tokenContextKey, rawToken)
			if !isSafeMethod(c.Request.Method) {
				cookieValue, getErr := p.jar.Get(c, p.opts.Cookie)
				if getErr != nil || cookieValue == "" || !p.requestTokenMatches(c, rawToken, cookieValue) {
					p.reject(c)
					return
				}
			}
			c.Next()
			return
		}
		if !isSafeMethod(c.Request.Method) {
			p.reject(c)
			return
		}
		token, err := p.issue(c)
		if err != nil {
			c.Fail(err)
			c.Abort()
			return
		}
		c.Set(tokenContextKey, token)
		c.Next()
	}
}

func (p *Protector) reject(c *web.Context) {
	c.Header("X-CSRF-Error", "token-mismatch")
	c.Fail(web.NewBizError(40300, "CSRF token 校验失败"))
	c.Abort()
}

// Token returns the raw CSRF token stored in the request context, or "" when
// the middleware is not mounted on the route.
func Token(c *web.Context) string {
	if c == nil || c.Context == nil {
		return ""
	}
	value, ok := c.Get(tokenContextKey)
	if !ok {
		return ""
	}
	token, _ := value.(string)
	return token
}

// Rotate generates a new token, immediately writes a fresh signed cookie, and
// updates the token stored in the request context. Call it before writing the
// response, for example after login or logout.
func (p *Protector) Rotate(c *web.Context) error {
	if c == nil || c.Context == nil {
		return errors.New("csrf: nil context")
	}
	token, err := p.issue(c)
	if err != nil {
		return err
	}
	c.Set(tokenContextKey, token)
	return nil
}

func (p *Protector) issue(c *web.Context) (string, error) {
	token, err := generateToken()
	if err != nil {
		return "", err
	}
	ck, err := p.jar.Signed(p.opts.Cookie, token, p.opts.Lifetime)
	if err != nil {
		return "", fmt.Errorf("csrf: sign token: %w", err)
	}
	ck.HttpOnly = false
	p.writeCookie(c, ck)
	return token, nil
}

// writeCookie replaces any earlier Set-Cookie header for the same cookie name
// so rotation and issuance take effect before the response is written.
func (p *Protector) writeCookie(c *web.Context, ck *http.Cookie) {
	if c == nil || c.Context == nil || ck == nil {
		return
	}
	header := c.Writer.Header()
	prefix := ck.Name + "="
	existing := header.Values("Set-Cookie")
	kept := make([]string, 0, len(existing)+1)
	for _, line := range existing {
		if !strings.HasPrefix(line, prefix) {
			kept = append(kept, line)
		}
	}
	kept = append(kept, ck.String())
	header["Set-Cookie"] = kept
}
