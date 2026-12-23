// Package session provides optional server-side sessions with JSON data and
// opaque session IDs stored in memory, a database, or Redis.
package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/yekern/gin-simple-framework/cookie"
	"github.com/yekern/gin-simple-framework/web"
)

var errNilSession = errors.New("session: nil session")

type sessionPayload struct {
	Data map[string]any `json:"data,omitempty"`
}

// Manager owns session configuration and persistence for a store.
type Manager struct {
	cfg    Config
	store  Store
	jar    *cookie.Jar
	logger *slog.Logger
}

// Session is the per-request mutable session object. It must not be retained
// or used after the request finishes.
type Session struct {
	id    string
	data  map[string]any
	mgr   *Manager
	ctx   *web.Context
	dirty bool
}

func newSession(id string, data map[string]any, mgr *Manager) *Session {
	if data == nil {
		data = make(map[string]any)
	}
	return &Session{id: id, data: data, mgr: mgr}
}

func decodeSession(id string, raw []byte, mgr *Manager) (*Session, error) {
	var p sessionPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		// Do not wrap the json.SyntaxError: a corrupt server-side payload is an
		// internal failure, not a bad client request.
		return nil, fmt.Errorf("session: decode payload: %v", err)
	}
	return newSession(id, p.Data, mgr), nil
}

// encode serializes the session into its stored JSON payload.
func (s *Session) encode() ([]byte, error) {
	if s == nil {
		return nil, errNilSession
	}
	raw, err := json.Marshal(sessionPayload{Data: s.data})
	if err != nil {
		return nil, fmt.Errorf("session: encode payload: %w", err)
	}
	return raw, nil
}

// ID returns the session ID.
func (s *Session) ID() string {
	if s == nil {
		return ""
	}
	return s.id
}

// Get returns the JSON-decoded value stored at key, or nil when absent.
func (s *Session) Get(key string) any {
	if s == nil {
		return nil
	}
	return s.data[key]
}

// Put stores value at key. The value is normalized through JSON; values that
// cannot be encoded return an error without changing the session.
func (s *Session) Put(key string, value any) error {
	if s == nil {
		return errNilSession
	}
	decoded, err := normalizeValue(value)
	if err != nil {
		return fmt.Errorf("session: put %q: %w", key, err)
	}
	if s.data == nil {
		s.data = make(map[string]any)
	}
	s.data[key] = decoded
	s.dirty = true
	return nil
}

// Has reports whether key exists with a non-nil value.
func (s *Session) Has(key string) bool {
	if s == nil {
		return false
	}
	value, ok := s.data[key]
	return ok && value != nil
}

// Exists reports whether key exists, including keys whose value is nil.
func (s *Session) Exists(key string) bool {
	if s == nil {
		return false
	}
	_, ok := s.data[key]
	return ok
}

// All returns a deep copy of all session data.
func (s *Session) All() map[string]any {
	if s == nil {
		return map[string]any{}
	}
	return cloneMap(s.data)
}

// Forget removes the given keys.
func (s *Session) Forget(keys ...string) {
	if s == nil {
		return
	}
	removed := false
	for _, key := range keys {
		if _, ok := s.data[key]; ok {
			delete(s.data, key)
			removed = true
		}
	}
	if removed {
		s.dirty = true
	}
}

// Flush clears all session data and flash messages while keeping the ID.
func (s *Session) Flush() {
	if s == nil {
		return
	}
	s.data = make(map[string]any)
	s.dirty = true
}

// Value reads key and decodes its JSON value into T. It returns the zero value
// and false when the session is nil, the key is missing or nil, or the value
// does not decode into T.
func Value[T any](s *Session, key string) (T, bool) {
	var zero T
	if s == nil {
		return zero, false
	}
	raw, ok := s.data[key]
	if !ok || raw == nil {
		return zero, false
	}
	return decodeValue[T](raw)
}

// ValueOr returns Value[T] or fallback when the key is unavailable.
func ValueOr[T any](s *Session, key string, fallback T) T {
	if value, ok := Value[T](s, key); ok {
		return value
	}
	return fallback
}

// Pull reads key into T and removes it from the session.
func Pull[T any](s *Session, key string) (T, bool) {
	var zero T
	if s == nil {
		return zero, false
	}
	raw, ok := s.data[key]
	if !ok {
		return zero, false
	}
	delete(s.data, key)
	s.dirty = true
	if raw == nil {
		return zero, false
	}
	return decodeValue[T](raw)
}

func normalizeValue(value any) (any, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, err
	}
	return decoded, nil
}

func decodeValue[T any](raw any) (T, bool) {
	var out T
	encoded, err := json.Marshal(raw)
	if err != nil {
		return out, false
	}
	if err := json.Unmarshal(encoded, &out); err != nil {
		return out, false
	}
	return out, true
}

func cloneMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for key, value := range in {
		out[key] = cloneValue(value)
	}
	return out
}

func cloneValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		return cloneMap(typed)
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = cloneValue(item)
		}
		return out
	default:
		return value
	}
}
