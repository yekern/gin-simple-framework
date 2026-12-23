package session

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"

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
		m.jar.Set(c, ck)

		c.Next()

		m.persist(c, s, existing)
	}
}

func (m *Manager) persist(c *web.Context, s *Session, existing bool) {
	ctx := context.Background()
	if c != nil && c.Request != nil {
		ctx = c.Request.Context()
	}
	if !existing && !s.dirty {
		return
	}
	payload, err := s.encode()
	if err != nil {
		m.logger.With("component", "session").Error("session save failed", "error", err)
		return
	}
	if err := m.store.Save(ctx, s.id, payload, m.cfg.Lifetime); err != nil {
		m.logger.With("component", "session").Error("session save failed", "error", err)
	}
}
