// Package session provides optional server-side sessions with JSON data and
// opaque session IDs stored in memory, a database, or Redis.
package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"

	"github.com/yekern/gin-simple-framework/cookie"
	"github.com/yekern/gin-simple-framework/web"
)

var errNilSession = errors.New("session: nil session")

type flashState uint8

const (
	flashNone flashState = iota
	flashOld             // stored flash expiring at this request's save unless kept
	flashNew             // flashed during this request; becomes expiring after save
	flashNow             // visible only in this request; removed at save
)

type sessionPayload struct {
	Data  map[string]any `json:"data,omitempty"`
	Flash []string       `json:"flash,omitempty"`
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
	id        string
	data      map[string]any
	mgr       *Manager
	ctx       *web.Context
	dirty     bool
	flash     map[string]flashState
	flashKeep map[string]struct{}
	oldID     string
	destroyed bool
}

func newSession(id string, data map[string]any, mgr *Manager) *Session {
	if data == nil {
		data = make(map[string]any)
	}
	return &Session{
		id:    id,
		data:  data,
		mgr:   mgr,
		flash: make(map[string]flashState),
	}
}

func decodeSession(id string, raw []byte, mgr *Manager) (*Session, error) {
	var p sessionPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		// Do not wrap the json.SyntaxError: a corrupt server-side payload is an
		// internal failure, not a bad client request.
		return nil, fmt.Errorf("session: decode payload: %v", err)
	}
	s := newSession(id, p.Data, mgr)
	for _, key := range p.Flash {
		if _, ok := s.data[key]; !ok {
			continue
		}
		s.flash[key] = flashOld
	}
	return s, nil
}

// encode serializes the session into its stored JSON payload, aging flash
// entries and dropping ones that are due or current-request-only.
func (s *Session) encode() ([]byte, error) {
	if s == nil {
		return nil, errNilSession
	}
	data := make(map[string]any, len(s.data))
	for key, value := range s.data {
		switch s.flash[key] {
		case flashNow:
			continue
		case flashOld:
			if _, kept := s.flashKeep[key]; !kept {
				continue
			}
		}
		data[key] = value
	}

	var flashKeys []string
	for key, state := range s.flash {
		if _, ok := data[key]; !ok {
			continue
		}
		switch state {
		case flashNew:
			flashKeys = append(flashKeys, key)
		case flashOld:
			if _, kept := s.flashKeep[key]; kept {
				flashKeys = append(flashKeys, key)
			}
		}
	}
	sort.Strings(flashKeys)

	raw, err := json.Marshal(sessionPayload{Data: data, Flash: flashKeys})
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
	delete(s.flash, key)
	delete(s.flashKeep, key)
	s.dirty = true
	return nil
}

// Flash stores a value visible in this request and the next one, expiring
// after the next request saves.
func (s *Session) Flash(key string, value any) error {
	return s.putFlash(key, value, flashNew)
}

// Now stores a value visible only in this request, removed at save.
func (s *Session) Now(key string, value any) error {
	return s.putFlash(key, value, flashNow)
}

func (s *Session) putFlash(key string, value any, state flashState) error {
	if s == nil {
		return errNilSession
	}
	decoded, err := normalizeValue(value)
	if err != nil {
		return fmt.Errorf("session: flash %q: %w", key, err)
	}
	if s.data == nil {
		s.data = make(map[string]any)
	}
	if s.flash == nil {
		s.flash = make(map[string]flashState)
	}
	s.data[key] = decoded
	s.flash[key] = state
	delete(s.flashKeep, key)
	s.dirty = true
	return nil
}

// Reflash extends every flash entry that is due to expire at this request's
// save for one more request.
func (s *Session) Reflash() {
	if s == nil {
		return
	}
	if s.flashKeep == nil {
		s.flashKeep = make(map[string]struct{})
	}
	for key, state := range s.flash {
		if state != flashOld {
			continue
		}
		if _, ok := s.data[key]; !ok {
			continue
		}
		s.flashKeep[key] = struct{}{}
		s.dirty = true
	}
}

// Keep retains only the named flash entries that are due to expire at this
// request's save.
func (s *Session) Keep(keys ...string) {
	if s == nil {
		return
	}
	kept := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		if s.flash[key] != flashOld {
			continue
		}
		if _, ok := s.data[key]; !ok {
			continue
		}
		kept[key] = struct{}{}
	}
	changed := len(kept) != len(s.flashKeep)
	if !changed {
		for key := range s.flashKeep {
			if _, ok := kept[key]; !ok {
				changed = true
				break
			}
		}
	}
	s.flashKeep = kept
	if changed {
		s.dirty = true
	}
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
		if _, ok := s.flash[key]; ok {
			delete(s.flash, key)
			removed = true
		}
		if _, ok := s.flashKeep[key]; ok {
			delete(s.flashKeep, key)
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
	s.flash = make(map[string]flashState)
	s.flashKeep = nil
	s.dirty = true
}

// Regenerate assigns a new session ID while keeping data and flash; the old
// ID is deleted on the next save. The new cookie is written immediately.
func (s *Session) Regenerate() {
	if s == nil {
		return
	}
	s.rotateID()
}

// Invalidate clears data and flash and assigns a new session ID; the old ID
// is deleted on the next save and the new cookie is written immediately.
func (s *Session) Invalidate() {
	if s == nil {
		return
	}
	s.Flush()
	s.rotateID()
}

// Destroy clears data, marks the current ID for deletion, and expires the
// browser cookie immediately.
func (s *Session) Destroy() {
	if s == nil {
		return
	}
	s.Flush()
	if s.oldID == "" {
		s.oldID = s.id
	}
	s.destroyed = true
	s.expireCookie()
}

func (s *Session) rotateID() {
	id, err := generateID()
	if err != nil {
		if s.mgr != nil && s.mgr.logger != nil {
			s.mgr.logger.With("component", "session").Error("session regenerate failed", "error", err)
		}
		return
	}
	if s.oldID == "" {
		s.oldID = s.id
	}
	s.id = id
	s.destroyed = false
	s.dirty = true
	s.writeCookie()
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
	delete(s.flash, key)
	delete(s.flashKeep, key)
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
