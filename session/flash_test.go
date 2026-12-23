package session

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yekern/gin-simple-framework/web"
)

func assertSuccess(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if !strings.Contains(w.Body.String(), `"code":0`) {
		t.Fatalf("expected success envelope, body: %s", w.Body.String())
	}
}

func runSessionRequest(t *testing.T, mgr *Manager, cookieValue string, handler web.DataHandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	r := newTestEngine(t, mgr, handler)
	cookieName := ""
	if cookieValue != "" {
		cookieName = "session"
	}
	return serveRequest(t, r, cookieName, cookieValue)
}

func lastSavedSession(t *testing.T, store *probeStore, id string) *Session {
	t.Helper()
	s, err := decodeSession(id, store.lastSavePayload, nil)
	if err != nil {
		t.Fatalf("decode last saved payload: %v", err)
	}
	return s
}

func flashTestManager(t *testing.T, store *probeStore) *Manager {
	t.Helper()
	mgr, err := New(store, testJar(t), middlewareTestConfig(), nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return mgr
}

func TestFlash(t *testing.T) {
	t.Run("flash is visible now and next request then expires", func(t *testing.T) {
		store := newProbeStore()
		mgr := flashTestManager(t, store)

		var firstGot any
		w := runSessionRequest(t, mgr, "", func(c *web.Context) (any, error) {
			s := From(c)
			if err := s.Flash("notice", "welcome"); err != nil {
				return nil, err
			}
			firstGot = s.Get("notice")
			return nil, nil
		})
		assertSuccess(t, w)
		if firstGot != "welcome" {
			t.Fatalf("current request notice = %v", firstGot)
		}
		ck := findCookie(w.Result().Cookies(), "session")
		if ck == nil {
			t.Fatal("missing session cookie")
		}
		id := ck.Value
		if store.saveCalls != 1 {
			t.Fatalf("save calls = %d", store.saveCalls)
		}
		saved := lastSavedSession(t, store, id)
		if notice, ok := Value[string](saved, "notice"); !ok || notice != "welcome" {
			t.Fatalf("saved notice = %q, %v", notice, ok)
		}
		if saved.flash["notice"] != flashOld {
			t.Fatalf("stored notice is not marked as flash: %v", saved.flash)
		}
		if !strings.Contains(string(store.lastSavePayload), `"flash":["notice"]`) {
			t.Fatalf("payload missing flash marker: %s", store.lastSavePayload)
		}

		var secondGot any
		w = runSessionRequest(t, mgr, id, func(c *web.Context) (any, error) {
			secondGot = From(c).Get("notice")
			return nil, nil
		})
		assertSuccess(t, w)
		if secondGot != "welcome" {
			t.Fatalf("next request notice = %v", secondGot)
		}
		if store.saveCalls != 2 {
			t.Fatalf("save calls = %d", store.saveCalls)
		}
		saved = lastSavedSession(t, store, id)
		if saved.Exists("notice") || len(saved.flash) != 0 {
			t.Fatalf("flash should expire after second save: data=%v flash=%v", saved.All(), saved.flash)
		}

		var thirdExists bool
		w = runSessionRequest(t, mgr, id, func(c *web.Context) (any, error) {
			thirdExists = From(c).Exists("notice")
			return nil, nil
		})
		assertSuccess(t, w)
		if thirdExists {
			t.Fatal("flash was still visible in third request")
		}
	})

	t.Run("now is visible only in current request", func(t *testing.T) {
		store := newProbeStore()
		mgr := flashTestManager(t, store)

		var got any
		w := runSessionRequest(t, mgr, "", func(c *web.Context) (any, error) {
			s := From(c)
			if err := s.Now("msg", "hi"); err != nil {
				return nil, err
			}
			got = s.Get("msg")
			return nil, nil
		})
		assertSuccess(t, w)
		if got != "hi" {
			t.Fatalf("current request msg = %v", got)
		}
		id := findCookie(w.Result().Cookies(), "session").Value
		saved := lastSavedSession(t, store, id)
		if saved.Exists("msg") || len(saved.flash) != 0 {
			t.Fatalf("now should not persist: data=%v flash=%v", saved.All(), saved.flash)
		}
		if strings.Contains(string(store.lastSavePayload), "hi") {
			t.Fatalf("now value leaked into payload: %s", store.lastSavePayload)
		}

		var nextExists bool
		w = runSessionRequest(t, mgr, id, func(c *web.Context) (any, error) {
			nextExists = From(c).Exists("msg")
			return nil, nil
		})
		assertSuccess(t, w)
		if nextExists {
			t.Fatal("now value persisted to next request")
		}
	})

	t.Run("flash and now reject unencodable values", func(t *testing.T) {
		store := newProbeStore()
		mgr := flashTestManager(t, store)

		w := runSessionRequest(t, mgr, "", func(c *web.Context) (any, error) {
			s := From(c)
			if err := s.Flash("fn", func() {}); err == nil {
				return nil, errors.New("expected flash encode error")
			}
			if s.Exists("fn") {
				return nil, errors.New("failed flash stored key")
			}
			if err := s.Now("ch", make(chan int)); err == nil {
				return nil, errors.New("expected now encode error")
			}
			if s.Exists("ch") {
				return nil, errors.New("failed now stored key")
			}
			return nil, nil
		})
		assertSuccess(t, w)
		if store.saveCalls != 0 {
			t.Fatalf("failed flash triggered save: %d", store.saveCalls)
		}
	})

	t.Run("reflash extends flash by one request", func(t *testing.T) {
		store := newProbeStore()
		mgr := flashTestManager(t, store)

		w := runSessionRequest(t, mgr, "", func(c *web.Context) (any, error) {
			return nil, From(c).Flash("notice", "welcome")
		})
		assertSuccess(t, w)
		id := findCookie(w.Result().Cookies(), "session").Value

		var seen any
		w = runSessionRequest(t, mgr, id, func(c *web.Context) (any, error) {
			s := From(c)
			seen = s.Get("notice")
			s.Reflash()
			return nil, nil
		})
		assertSuccess(t, w)
		if seen != "welcome" {
			t.Fatalf("reflash request notice = %v", seen)
		}
		saved := lastSavedSession(t, store, id)
		if saved.flash["notice"] != flashOld {
			t.Fatalf("reflash did not retain marker: %v", saved.flash)
		}

		seen = nil
		w = runSessionRequest(t, mgr, id, func(c *web.Context) (any, error) {
			seen = From(c).Get("notice")
			return nil, nil
		})
		assertSuccess(t, w)
		if seen != "welcome" {
			t.Fatalf("extended request notice = %v", seen)
		}
		saved = lastSavedSession(t, store, id)
		if saved.Exists("notice") || len(saved.flash) != 0 {
			t.Fatalf("reflashed entry should expire after next save: data=%v flash=%v", saved.All(), saved.flash)
		}

		var exists bool
		w = runSessionRequest(t, mgr, id, func(c *web.Context) (any, error) {
			exists = From(c).Exists("notice")
			return nil, nil
		})
		assertSuccess(t, w)
		if exists {
			t.Fatal("reflashed entry survived too long")
		}
	})

	t.Run("keep retains only named flash", func(t *testing.T) {
		store := newProbeStore()
		mgr := flashTestManager(t, store)

		w := runSessionRequest(t, mgr, "", func(c *web.Context) (any, error) {
			s := From(c)
			if err := s.Flash("a", "A"); err != nil {
				return nil, err
			}
			if err := s.Flash("b", "B"); err != nil {
				return nil, err
			}
			return nil, nil
		})
		assertSuccess(t, w)
		id := findCookie(w.Result().Cookies(), "session").Value

		w = runSessionRequest(t, mgr, id, func(c *web.Context) (any, error) {
			s := From(c)
			if s.Get("a") != "A" || s.Get("b") != "B" {
				return nil, fmt.Errorf("flash values not visible: a=%v b=%v", s.Get("a"), s.Get("b"))
			}
			s.Keep("a", "missing")
			return nil, nil
		})
		assertSuccess(t, w)
		saved := lastSavedSession(t, store, id)
		if saved.flash["a"] != flashOld || saved.Exists("b") || len(saved.flash) != 1 {
			t.Fatalf("keep retained wrong keys: data=%v flash=%v", saved.All(), saved.flash)
		}

		var gotA, gotB any
		w = runSessionRequest(t, mgr, id, func(c *web.Context) (any, error) {
			s := From(c)
			gotA, gotB = s.Get("a"), s.Get("b")
			return nil, nil
		})
		assertSuccess(t, w)
		if gotA != "A" || gotB != nil {
			t.Fatalf("after keep: a=%v b=%v", gotA, gotB)
		}
		saved = lastSavedSession(t, store, id)
		if saved.Exists("a") || len(saved.flash) != 0 {
			t.Fatalf("kept entry should expire after its next save: data=%v flash=%v", saved.All(), saved.flash)
		}
	})

	t.Run("keep replaces reflash set", func(t *testing.T) {
		store := newProbeStore()
		mgr := flashTestManager(t, store)

		w := runSessionRequest(t, mgr, "", func(c *web.Context) (any, error) {
			s := From(c)
			if err := s.Flash("a", "A"); err != nil {
				return nil, err
			}
			return nil, s.Flash("b", "B")
		})
		assertSuccess(t, w)
		id := findCookie(w.Result().Cookies(), "session").Value

		w = runSessionRequest(t, mgr, id, func(c *web.Context) (any, error) {
			s := From(c)
			s.Reflash()
			s.Keep("b")
			return nil, nil
		})
		assertSuccess(t, w)
		saved := lastSavedSession(t, store, id)
		if saved.Exists("a") || saved.flash["b"] != flashOld || len(saved.flash) != 1 {
			t.Fatalf("reflash then keep: data=%v flash=%v", saved.All(), saved.flash)
		}
	})

	t.Run("forget removes flash key", func(t *testing.T) {
		store := newProbeStore()
		mgr := flashTestManager(t, store)

		w := runSessionRequest(t, mgr, "", func(c *web.Context) (any, error) {
			return nil, From(c).Flash("notice", "welcome")
		})
		assertSuccess(t, w)
		id := findCookie(w.Result().Cookies(), "session").Value

		w = runSessionRequest(t, mgr, id, func(c *web.Context) (any, error) {
			s := From(c)
			if s.Get("notice") != "welcome" {
				return nil, errors.New("notice not loaded")
			}
			s.Forget("notice")
			if s.Exists("notice") {
				return nil, errors.New("notice still present after forget")
			}
			return nil, nil
		})
		assertSuccess(t, w)
		saved := lastSavedSession(t, store, id)
		if saved.Exists("notice") || len(saved.flash) != 0 {
			t.Fatalf("forgotten flash persisted: data=%v flash=%v", saved.All(), saved.flash)
		}
	})

	t.Run("last write wins across flash now and put", func(t *testing.T) {
		store := newProbeStore()
		mgr := flashTestManager(t, store)

		w := runSessionRequest(t, mgr, "", func(c *web.Context) (any, error) {
			s := From(c)
			if err := s.Flash("a", "flash"); err != nil {
				return nil, err
			}
			if err := s.Now("a", "now"); err != nil {
				return nil, err
			}
			if err := s.Now("b", "now"); err != nil {
				return nil, err
			}
			if err := s.Flash("b", "flash"); err != nil {
				return nil, err
			}
			if err := s.Flash("c", "old"); err != nil {
				return nil, err
			}
			if err := s.Put("c", "normal"); err != nil {
				return nil, err
			}
			if err := s.Put("d", "normal"); err != nil {
				return nil, err
			}
			if err := s.Flash("d", "flash"); err != nil {
				return nil, err
			}
			if s.Get("a") != "now" || s.Get("b") != "flash" || s.Get("c") != "normal" || s.Get("d") != "flash" {
				return nil, fmt.Errorf("current values: a=%v b=%v c=%v d=%v", s.Get("a"), s.Get("b"), s.Get("c"), s.Get("d"))
			}
			return nil, nil
		})
		assertSuccess(t, w)
		id := findCookie(w.Result().Cookies(), "session").Value

		saved := lastSavedSession(t, store, id)
		if saved.Exists("a") {
			t.Fatal("flash then now should expire a")
		}
		if saved.flash["b"] != flashOld || saved.flash["d"] != flashOld {
			t.Fatalf("b and d should be stored as flash: %v", saved.flash)
		}
		if _, ok := saved.flash["c"]; ok || saved.Get("c") != "normal" {
			t.Fatalf("put over flash should become normal data: c=%v flash=%v", saved.Get("c"), saved.flash)
		}

		var gotA, gotB, gotC, gotD any
		w = runSessionRequest(t, mgr, id, func(c *web.Context) (any, error) {
			s := From(c)
			gotA, gotB, gotC, gotD = s.Get("a"), s.Get("b"), s.Get("c"), s.Get("d")
			return nil, nil
		})
		assertSuccess(t, w)
		if gotA != nil || gotB != "flash" || gotC != "normal" || gotD != "flash" {
			t.Fatalf("next request values: a=%v b=%v c=%v d=%v", gotA, gotB, gotC, gotD)
		}
		saved = lastSavedSession(t, store, id)
		if saved.Exists("a") || saved.Exists("b") || saved.Exists("d") || saved.Get("c") != "normal" {
			t.Fatalf("after aging: data=%v flash=%v", saved.All(), saved.flash)
		}
	})
}
