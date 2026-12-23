package session

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"

	"github.com/yekern/gin-simple-framework/web"
)

const (
	sessionContextKey = "session.current"
	sessionIDBytes    = 32
	sessionIDLength   = 43 // base64.RawURLEncoding length of 32 bytes
)

func generateID() (string, error) {
	var b [sessionIDBytes]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("session: generate id: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

func validID(id string) bool {
	if len(id) != sessionIDLength {
		return false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(id)
	if err != nil || len(decoded) != sessionIDBytes {
		return false
	}
	return base64.RawURLEncoding.EncodeToString(decoded) == id
}

// From returns the session attached to c by Middleware, or nil when the
// middleware is not mounted on the route.
func From(c *web.Context) *Session {
	if c == nil || c.Context == nil {
		return nil
	}
	value, ok := c.Get(sessionContextKey)
	if !ok {
		return nil
	}
	s, _ := value.(*Session)
	return s
}

// Middleware loads or creates the request session, writes the session cookie
// before the handler runs, and saves touched or existing sessions afterwards.
func (m *Manager) Middleware() web.MiddlewareFunc {
	return func(c *web.Context) {
		if c == nil || c.Context == nil || c.Request == nil {
			return
		}
		reqCtx := c.Request.Context()

		var s *Session
		existing := false

		cookieValue, err := m.jar.Get(c, m.cfg.Cookie)
		if err == nil && validID(cookieValue) {
			payload, found, err := m.store.Load(reqCtx, cookieValue)
			if err != nil {
				c.Fail(fmt.Errorf("session: load: %w", err))
				c.Abort()
				return
			}
			if found {
				loaded, err := decodeSession(cookieValue, payload, m)
				if err != nil {
					c.Fail(err)
					c.Abort()
					return
				}
				s = loaded
				existing = true
			}
		}

		if s == nil {
			id, err := generateID()
			if err != nil {
				c.Fail(err)
				c.Abort()
				return
			}
			s = newSession(id, nil, m)
		}
		s.ctx = c
		c.Set(sessionContextKey, s)

		ck := m.jar.Plain(m.cfg.Cookie, s.id, m.cfg.Lifetime)
		ck.HttpOnly = true
		m.writeCookie(c, ck)

		c.Next()

		m.persist(c, s, existing)
	}
}

func (m *Manager) persist(c *web.Context, s *Session, existing bool) {
	ctx := context.Background()
	if c != nil && c.Request != nil {
		ctx = c.Request.Context()
	}
	if !s.destroyed && (existing || s.dirty) {
		payload, err := s.encode()
		if err != nil {
			m.logger.With("component", "session").Error("session save failed", "error", err)
		} else if err := m.store.Save(ctx, s.id, payload, m.cfg.Lifetime); err != nil {
			m.logger.With("component", "session").Error("session save failed", "error", err)
		}
	}
	if s.oldID != "" {
		if err := m.store.Delete(ctx, s.oldID); err != nil {
			m.logger.With("component", "session").Error("session delete failed", "error", err)
		}
	}
}

// writeCookie replaces any earlier Set-Cookie header for the same cookie name
// so immediate rotation or deletion takes effect before the response is written.
func (m *Manager) writeCookie(c *web.Context, ck *http.Cookie) {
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

func (s *Session) writeCookie() {
	if s == nil || s.ctx == nil || s.mgr == nil {
		return
	}
	ck := s.mgr.jar.Plain(s.mgr.cfg.Cookie, s.id, s.mgr.cfg.Lifetime)
	ck.HttpOnly = true
	s.mgr.writeCookie(s.ctx, ck)
}

func (s *Session) expireCookie() {
	if s == nil || s.ctx == nil || s.mgr == nil {
		return
	}
	ck := s.mgr.jar.Forget(s.mgr.cfg.Cookie)
	ck.HttpOnly = true
	s.mgr.writeCookie(s.ctx, ck)
}
