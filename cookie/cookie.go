package cookie

import (
	"errors"
	"net/http"
	"time"

	"github.com/yekern/gin-simple-framework/web"
)

// Errors returned by signed and encrypted cookie operations. Error text never
// contains cookie values, keys, or plaintext.
var (
	ErrInvalid    = errors.New("cookie: invalid value")
	ErrExpired    = errors.New("cookie: expired")
	ErrKeyMissing = errors.New("cookie: key not configured")
)

// now is replaceable inside the package so tests can control time.
var now = time.Now

// Jar owns cookie defaults and keys. It is immutable after construction and
// safe for concurrent use.
type Jar struct {
	cfg      Config
	signKeys [][]byte
	encKeys  [][]byte
}

// Plain builds a plain cookie. A lifetime <= 0 yields a session cookie; a
// positive lifetime rounds MaxAge up to whole seconds (minimum 1) and sets a
// matching UTC Expires.
func (j *Jar) Plain(name, value string, lifetime time.Duration) *http.Cookie {
	return j.cookieAt(now(), name, value, lifetime)
}

func (j *Jar) cookieAt(at time.Time, name, value string, lifetime time.Duration) *http.Cookie {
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
	ck.Expires = at.Add(time.Duration(seconds) * time.Second).UTC()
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

// Signed builds an HMAC-SHA256 signed cookie. A positive lifetime is embedded
// in the token and verified on read; lifetime <= 0 yields a session cookie
// without server-side expiry.
func (j *Jar) Signed(name, value string, lifetime time.Duration) (*http.Cookie, error) {
	if len(j.signKeys) == 0 {
		return nil, ErrKeyMissing
	}
	at := now()
	token, err := j.encodeSigned(name, value, at, lifetime)
	if err != nil {
		return nil, err
	}
	return j.cookieAt(at, name, token, lifetime), nil
}

// Encrypted builds an AES-256-GCM encrypted cookie. A positive lifetime is
// embedded in the ciphertext and verified on read; lifetime <= 0 yields a
// session cookie without server-side expiry.
func (j *Jar) Encrypted(name, value string, lifetime time.Duration) (*http.Cookie, error) {
	if len(j.encKeys) == 0 {
		return nil, ErrKeyMissing
	}
	at := now()
	token, err := j.encodeEncrypted(name, value, at, lifetime)
	if err != nil {
		return nil, err
	}
	return j.cookieAt(at, name, token, lifetime), nil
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

// GetSigned reads and verifies a signed cookie, trying all configured keys.
// A missing cookie returns http.ErrNoCookie; an existing cookie without keys
// returns ErrKeyMissing.
func (j *Jar) GetSigned(c *web.Context, name string) (string, error) {
	ck, err := c.Request.Cookie(name)
	if err != nil {
		return "", err
	}
	if len(j.signKeys) == 0 {
		return "", ErrKeyMissing
	}
	return j.decodeSigned(name, ck.Value)
}

// GetEncrypted reads and decrypts an encrypted cookie, trying all configured
// keys. A missing cookie returns http.ErrNoCookie; an existing cookie without
// keys returns ErrKeyMissing.
func (j *Jar) GetEncrypted(c *web.Context, name string) (string, error) {
	ck, err := c.Request.Cookie(name)
	if err != nil {
		return "", err
	}
	if len(j.encKeys) == 0 {
		return "", ErrKeyMissing
	}
	return j.decodeEncrypted(name, ck.Value)
}
