package cookie

import (
	"net/http"
	"time"

	"github.com/yekern/gin-simple-framework/web"
)

// now is replaceable inside the package so tests can control time.
var now = time.Now

// Jar owns cookie defaults and keys. It is immutable after construction and
// safe for concurrent use.
type Jar struct {
	cfg Config
}

// Plain builds a plain cookie. A lifetime <= 0 yields a session cookie; a
// positive lifetime rounds MaxAge up to whole seconds (minimum 1) and sets a
// matching UTC Expires.
func (j *Jar) Plain(name, value string, lifetime time.Duration) *http.Cookie {
	ck := j.base(name, value)
	if lifetime <= 0 {
		return ck
	}
	seconds := int64(lifetime / time.Second)
	if lifetime%time.Second != 0 {
		seconds++
	}
	if seconds < 1 {
		seconds = 1
	}
	ck.MaxAge = int(seconds)
	ck.Expires = now().Add(time.Duration(seconds) * time.Second).UTC()
	return ck
}

// Session builds a session cookie (no MaxAge or Expires).
func (j *Jar) Session(name, value string) *http.Cookie {
	return j.Plain(name, value, 0)
}

// Forever builds a cookie lasting MaxLifetime (400 days).
func (j *Jar) Forever(name, value string) *http.Cookie {
	return j.Plain(name, value, MaxLifetime)
}

// Forget builds an expired cookie that removes a cookie with matching
// Name, Path, and Domain.
func (j *Jar) Forget(name string) *http.Cookie {
	ck := j.base(name, "")
	ck.MaxAge = -1
	ck.Expires = now().Add(-time.Hour).UTC()
	return ck
}

func (j *Jar) base(name, value string) *http.Cookie {
	return &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     j.cfg.Path,
		Domain:   j.cfg.Domain,
		Secure:   j.cfg.Secure,
		HttpOnly: j.cfg.HttpOnly,
		SameSite: j.cfg.SameSite,
	}
}

// Set writes ck to the response headers. It does not modify the current
// request, so a Get in the same request still reads the old cookie.
func (j *Jar) Set(c *web.Context, ck *http.Cookie) {
	http.SetCookie(c.Writer, ck)
}

// Delete writes an expired cookie using the Jar's Path and Domain.
func (j *Jar) Delete(c *web.Context, name string) {
	j.Set(c, j.Forget(name))
}

// Get reads a plain cookie from the request. A missing cookie returns
// http.ErrNoCookie.
func (j *Jar) Get(c *web.Context, name string) (string, error) {
	ck, err := c.Request.Cookie(name)
	if err != nil {
		return "", err
	}
	return ck.Value, nil
}
