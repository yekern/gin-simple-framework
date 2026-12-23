package session

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/web"
)

func sessionCookieHeaders(c *web.Context, name string) []string {
	prefix := name + "="
	var headers []string
	for _, line := range c.Writer.Header().Values("Set-Cookie") {
		if strings.HasPrefix(line, prefix) {
			headers = append(headers, line)
		}
	}
	return headers
}

func countCookies(cookies []*http.Cookie, name string) int {
	count := 0
	for _, ck := range cookies {
		if ck.Name == name {
			count++
		}
	}
	return count
}

func regenerateTestManager(t *testing.T, store *probeStore) *Manager {
	t.Helper()
	mgr, err := New(store, testJar(t), middlewareTestConfig(), nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return mgr
}

func TestRegenerate(t *testing.T) {
	t.Run("regenerate preserves data and deletes old id", func(t *testing.T) {
		store := newProbeStore()
		mgr := regenerateTestManager(t, store)
		oldID := mustGenerateID(t)
		seedStoredSession(t, store.inner, oldID, map[string]any{"user": "alice"})

		var newID string
		w := runSessionRequest(t, mgr, oldID, func(c *web.Context) (any, error) {
			s := From(c)
			if s.ID() != oldID {
				return nil, fmt.Errorf("initial id = %q, want %q", s.ID(), oldID)
			}
			s.Regenerate()
			newID = s.ID()
			if newID == oldID || !validID(newID) {
				return nil, fmt.Errorf("regenerated id = %q", newID)
			}
			if user, ok := Value[string](s, "user"); !ok || user != "alice" {
				return nil, fmt.Errorf("data lost: user=%q ok=%v", user, ok)
			}
			headers := sessionCookieHeaders(c, "session")
			if len(headers) != 1 || !strings.Contains(headers[0], "session="+newID) {
				return nil, fmt.Errorf("cookie headers after regenerate = %v", headers)
			}
			return nil, nil
		})
		assertSuccess(t, w)

		if store.saveCalls != 1 || store.lastSaveID != newID {
			t.Fatalf("save calls=%d id=%q want %q", store.saveCalls, store.lastSaveID, newID)
		}
		if store.lastSaveTTL != middlewareTestConfig().Lifetime {
			t.Fatalf("save ttl = %v", store.lastSaveTTL)
		}
		if store.deleteCalls != 1 || store.lastDeleteID != oldID {
			t.Fatalf("delete calls=%d id=%q want %q", store.deleteCalls, store.lastDeleteID, oldID)
		}
		saved := lastSavedSession(t, store, newID)
		if user, ok := Value[string](saved, "user"); !ok || user != "alice" {
			t.Fatalf("saved user = %q, %v", user, ok)
		}
		if _, found, err := store.inner.Load(context.Background(), oldID); err != nil || found {
			t.Fatalf("old id still loaded: found=%v err=%v", found, err)
		}
		cookies := w.Result().Cookies()
		if countCookies(cookies, "session") != 1 {
			t.Fatalf("session cookie count = %d", countCookies(cookies, "session"))
		}
		if ck := findCookie(cookies, "session"); ck == nil || ck.Value != newID {
			t.Fatalf("response cookie = %+v", ck)
		}

		var followUser string
		w = runSessionRequest(t, mgr, newID, func(c *web.Context) (any, error) {
			followUser, _ = Value[string](From(c), "user")
			return nil, nil
		})
		assertSuccess(t, w)
		if followUser != "alice" {
			t.Fatalf("follow-up user = %q", followUser)
		}
	})

	t.Run("invalidate clears data and rotates id", func(t *testing.T) {
		store := newProbeStore()
		mgr := regenerateTestManager(t, store)
		oldID := mustGenerateID(t)
		seed := newSession(oldID, map[string]any{"user": "alice"}, nil)
		if err := seed.Flash("notice", "hi"); err != nil {
			t.Fatalf("seed flash: %v", err)
		}
		raw, err := seed.encode()
		if err != nil {
			t.Fatalf("seed encode: %v", err)
		}
		if err := store.inner.Save(context.Background(), oldID, raw, time.Hour); err != nil {
			t.Fatalf("seed save: %v", err)
		}

		var newID string
		w := runSessionRequest(t, mgr, oldID, func(c *web.Context) (any, error) {
			s := From(c)
			s.Invalidate()
			newID = s.ID()
			if newID == oldID || !validID(newID) {
				return nil, fmt.Errorf("invalidated id = %q", newID)
			}
			if s.Exists("user") || s.Exists("notice") || len(s.All()) != 0 {
				return nil, fmt.Errorf("data not cleared: %v", s.All())
			}
			headers := sessionCookieHeaders(c, "session")
			if len(headers) != 1 || !strings.Contains(headers[0], "session="+newID) {
				return nil, fmt.Errorf("cookie headers after invalidate = %v", headers)
			}
			return nil, nil
		})
		assertSuccess(t, w)

		if store.saveCalls != 1 || store.lastSaveID != newID {
			t.Fatalf("save calls=%d id=%q want %q", store.saveCalls, store.lastSaveID, newID)
		}
		saved := lastSavedSession(t, store, newID)
		if saved.Exists("user") || saved.Exists("notice") || len(saved.flash) != 0 {
			t.Fatalf("saved invalidated session still has data: data=%v flash=%v", saved.All(), saved.flash)
		}
		if store.deleteCalls != 1 || store.lastDeleteID != oldID {
			t.Fatalf("delete calls=%d id=%q want %q", store.deleteCalls, store.lastDeleteID, oldID)
		}
		if _, found, _ := store.inner.Load(context.Background(), oldID); found {
			t.Fatal("old id still present after invalidate")
		}
		if ck := findCookie(w.Result().Cookies(), "session"); ck == nil || ck.Value != newID {
			t.Fatalf("response cookie = %+v", ck)
		}
	})

	t.Run("destroy clears data deletes old id and expires cookie", func(t *testing.T) {
		store := newProbeStore()
		mgr := regenerateTestManager(t, store)
		oldID := mustGenerateID(t)
		seedStoredSession(t, store.inner, oldID, map[string]any{"user": "alice"})

		w := runSessionRequest(t, mgr, oldID, func(c *web.Context) (any, error) {
			s := From(c)
			s.Destroy()
			if s.Exists("user") || len(s.All()) != 0 {
				return nil, fmt.Errorf("data not cleared: %v", s.All())
			}
			headers := sessionCookieHeaders(c, "session")
			if len(headers) != 1 {
				return nil, fmt.Errorf("expected one session cookie header, got %v", headers)
			}
			if !strings.Contains(headers[0], "Max-Age=0") || !strings.Contains(headers[0], "Expires=") {
				return nil, fmt.Errorf("cookie header not expired: %s", headers[0])
			}
			return nil, nil
		})
		assertSuccess(t, w)

		cookies := w.Result().Cookies()
		if countCookies(cookies, "session") != 1 {
			t.Fatalf("session cookie count = %d", countCookies(cookies, "session"))
		}
		ck := findCookie(cookies, "session")
		if ck == nil || ck.Value != "" || ck.MaxAge != -1 || !ck.Expires.Before(time.Now()) || !ck.HttpOnly {
			t.Fatalf("destroy cookie = %+v", ck)
		}
		if store.saveCalls != 0 {
			t.Fatalf("destroy should not save, save calls = %d", store.saveCalls)
		}
		if store.deleteCalls != 1 || store.lastDeleteID != oldID {
			t.Fatalf("delete calls=%d id=%q want %q", store.deleteCalls, store.lastDeleteID, oldID)
		}
		if _, found, _ := store.inner.Load(context.Background(), oldID); found {
			t.Fatal("destroyed session still present")
		}

		var nextID string
		w = runSessionRequest(t, mgr, oldID, func(c *web.Context) (any, error) {
			nextID = From(c).ID()
			return nil, nil
		})
		assertSuccess(t, w)
		if nextID == oldID || !validID(nextID) {
			t.Fatalf("request after destroy got id %q", nextID)
		}
		if store.saveCalls != 0 {
			t.Fatalf("untouched new session saved: %d", store.saveCalls)
		}
	})

	t.Run("multiple rotations delete original old id", func(t *testing.T) {
		store := newProbeStore()
		mgr := regenerateTestManager(t, store)
		oldID := mustGenerateID(t)
		seedStoredSession(t, store.inner, oldID, map[string]any{"user": "alice"})

		var midID, finalID string
		w := runSessionRequest(t, mgr, oldID, func(c *web.Context) (any, error) {
			s := From(c)
			s.Regenerate()
			midID = s.ID()
			s.Invalidate()
			finalID = s.ID()
			if midID == oldID || finalID == midID || finalID == oldID || !validID(finalID) {
				return nil, fmt.Errorf("ids old=%q mid=%q final=%q", oldID, midID, finalID)
			}
			headers := sessionCookieHeaders(c, "session")
			if len(headers) != 1 || !strings.Contains(headers[0], "session="+finalID) {
				return nil, fmt.Errorf("cookie headers = %v", headers)
			}
			return nil, nil
		})
		assertSuccess(t, w)

		if store.saveCalls != 1 || store.lastSaveID != finalID {
			t.Fatalf("save calls=%d id=%q want %q", store.saveCalls, store.lastSaveID, finalID)
		}
		if store.deleteCalls != 1 || store.lastDeleteID != oldID {
			t.Fatalf("delete calls=%d id=%q want %q", store.deleteCalls, store.lastDeleteID, oldID)
		}
		if _, found, _ := store.inner.Load(context.Background(), oldID); found {
			t.Fatal("original old id still present")
		}
		if ck := findCookie(w.Result().Cookies(), "session"); ck == nil || ck.Value != finalID {
			t.Fatalf("response cookie = %+v", ck)
		}
	})

	t.Run("regenerate on new session persists new id", func(t *testing.T) {
		store := newProbeStore()
		mgr := regenerateTestManager(t, store)

		var beforeID, afterID string
		w := runSessionRequest(t, mgr, "", func(c *web.Context) (any, error) {
			s := From(c)
			beforeID = s.ID()
			s.Regenerate()
			afterID = s.ID()
			if beforeID == "" || afterID == beforeID || !validID(afterID) {
				return nil, errors.New("new session regenerate failed")
			}
			if err := s.Put("x", 1); err != nil {
				return nil, err
			}
			headers := sessionCookieHeaders(c, "session")
			if len(headers) != 1 || !strings.Contains(headers[0], "session="+afterID) {
				return nil, fmt.Errorf("cookie headers = %v", headers)
			}
			return nil, nil
		})
		assertSuccess(t, w)

		if store.saveCalls != 1 || store.lastSaveID != afterID {
			t.Fatalf("save calls=%d id=%q want %q", store.saveCalls, store.lastSaveID, afterID)
		}
		if store.deleteCalls != 1 || store.lastDeleteID != beforeID {
			t.Fatalf("delete calls=%d id=%q want %q", store.deleteCalls, store.lastDeleteID, beforeID)
		}
		saved := lastSavedSession(t, store, afterID)
		if x, ok := Value[int](saved, "x"); !ok || x != 1 {
			t.Fatalf("saved x = %d, %v", x, ok)
		}
		if ck := findCookie(w.Result().Cookies(), "session"); ck == nil || ck.Value != afterID {
			t.Fatalf("response cookie = %+v", ck)
		}
	})
}
