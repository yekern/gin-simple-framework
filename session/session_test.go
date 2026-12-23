package session

import (
	"reflect"
	"strings"
	"testing"
)

type testProfile struct {
	Name string `json:"name"`
	Age  int    `json:"age"`
}

func TestData(t *testing.T) {
	mgr := testManager(t)

	t.Run("put get has exists", func(t *testing.T) {
		s := newSession("session-1", nil, mgr)
		if s.ID() != "session-1" {
			t.Fatalf("got ID %q", s.ID())
		}
		if err := s.Put("name", "alice"); err != nil {
			t.Fatalf("Put: %v", err)
		}
		if got := s.Get("name"); got != "alice" {
			t.Fatalf("Get name = %v", got)
		}
		if !s.Has("name") || !s.Exists("name") {
			t.Fatal("expected name to exist")
		}
		if s.Has("missing") || s.Exists("missing") {
			t.Fatal("missing key should not exist")
		}
		if s.Get("missing") != nil {
			t.Fatal("missing key should be nil")
		}

		if err := s.Put("nil", nil); err != nil {
			t.Fatalf("Put nil: %v", err)
		}
		if !s.Exists("nil") {
			t.Fatal("nil-valued key should exist")
		}
		if s.Has("nil") {
			t.Fatal("nil-valued key should not Has")
		}
		if s.Get("nil") != nil {
			t.Fatal("nil-valued key should Get nil")
		}
	})

	t.Run("json normalization", func(t *testing.T) {
		s := newSession("session-1", nil, mgr)
		if err := s.Put("num", 42); err != nil {
			t.Fatalf("Put num: %v", err)
		}
		got := s.Get("num")
		if f, ok := got.(float64); !ok || f != 42 {
			t.Fatalf("expected float64(42), got %T %v", got, got)
		}

		input := map[string]any{"items": []any{"a", 1}}
		if err := s.Put("nested", input); err != nil {
			t.Fatalf("Put nested: %v", err)
		}
		input["items"].([]any)[0] = "changed"
		stored := s.Get("nested").(map[string]any)
		if stored["items"].([]any)[0] != "a" {
			t.Fatalf("stored value shared caller map: %v", stored)
		}
	})

	t.Run("generic value", func(t *testing.T) {
		s := newSession("session-1", nil, mgr)
		if err := s.Put("name", "alice"); err != nil {
			t.Fatalf("Put: %v", err)
		}
		if err := s.Put("num", 42); err != nil {
			t.Fatalf("Put: %v", err)
		}
		if err := s.Put("profile", testProfile{Name: "bob", Age: 30}); err != nil {
			t.Fatalf("Put profile: %v", err)
		}
		if err := s.Put("nil", nil); err != nil {
			t.Fatalf("Put nil: %v", err)
		}

		if v, ok := Value[string](s, "name"); !ok || v != "alice" {
			t.Fatalf("Value[string] = %q, %v", v, ok)
		}
		if v, ok := Value[int](s, "num"); !ok || v != 42 {
			t.Fatalf("Value[int] = %d, %v", v, ok)
		}
		if v, ok := Value[float64](s, "num"); !ok || v != 42 {
			t.Fatalf("Value[float64] = %v, %v", v, ok)
		}
		if v, ok := Value[testProfile](s, "profile"); !ok || v != (testProfile{Name: "bob", Age: 30}) {
			t.Fatalf("Value[profile] = %+v, %v", v, ok)
		}
		if v, ok := Value[bool](s, "num"); ok || v {
			t.Fatalf("type mismatch should fail: %v, %v", v, ok)
		}
		if v, ok := Value[string](s, "missing"); ok || v != "" {
			t.Fatalf("missing key: %q, %v", v, ok)
		}
		if v, ok := Value[string](s, "nil"); ok || v != "" {
			t.Fatalf("nil value: %q, %v", v, ok)
		}

		if got := ValueOr(s, "name", "fallback"); got != "alice" {
			t.Fatalf("ValueOr present = %q", got)
		}
		if got := ValueOr(s, "missing", "fallback"); got != "fallback" {
			t.Fatalf("ValueOr missing = %q", got)
		}
		if got := ValueOr(s, "nil", "fallback"); got != "fallback" {
			t.Fatalf("ValueOr nil = %q", got)
		}
		if got := ValueOr[int](s, "name", 7); got != 7 {
			t.Fatalf("ValueOr mismatch = %d", got)
		}
	})

	t.Run("pull", func(t *testing.T) {
		s := newSession("session-1", nil, mgr)
		if err := s.Put("num", 42); err != nil {
			t.Fatalf("Put: %v", err)
		}
		if err := s.Put("nil", nil); err != nil {
			t.Fatalf("Put nil: %v", err)
		}
		if err := s.Put("name", "alice"); err != nil {
			t.Fatalf("Put name: %v", err)
		}

		if v, ok := Pull[int](s, "num"); !ok || v != 42 {
			t.Fatalf("Pull[int] = %d, %v", v, ok)
		}
		if s.Exists("num") {
			t.Fatal("pull should delete key")
		}
		if v, ok := Pull[int](s, "name"); ok || v != 0 {
			t.Fatalf("Pull type mismatch = %d, %v", v, ok)
		}
		if s.Exists("name") {
			t.Fatal("pull should delete mismatched key")
		}
		if v, ok := Pull[string](s, "nil"); ok || v != "" {
			t.Fatalf("Pull nil = %q, %v", v, ok)
		}
		if s.Exists("nil") {
			t.Fatal("pull should delete nil key")
		}
		if _, ok := Pull[string](s, "missing"); ok {
			t.Fatal("Pull missing should return false")
		}
	})

	t.Run("forget and flush", func(t *testing.T) {
		s := newSession("session-1", nil, mgr)
		for key, value := range map[string]string{"a": "1", "b": "2", "c": "3"} {
			if err := s.Put(key, value); err != nil {
				t.Fatalf("Put %s: %v", key, err)
			}
		}
		s.Forget("a", "missing")
		if s.Exists("a") {
			t.Fatal("Forget did not remove a")
		}
		if !s.Exists("b") || !s.Exists("c") {
			t.Fatal("Forget removed unrelated keys")
		}
		s.Flush()
		if len(s.All()) != 0 {
			t.Fatalf("Flush left data: %v", s.All())
		}
		if s.ID() != "session-1" {
			t.Fatalf("Flush changed ID to %q", s.ID())
		}
	})

	t.Run("all returns deep copy", func(t *testing.T) {
		s := newSession("session-1", nil, mgr)
		if err := s.Put("nested", map[string]any{
			"list": []any{map[string]any{"k": "v"}},
		}); err != nil {
			t.Fatalf("Put: %v", err)
		}
		all := s.All()
		nested := all["nested"].(map[string]any)
		list := nested["list"].([]any)
		list[0].(map[string]any)["k"] = "mutated"
		nested["extra"] = true

		stored := s.Get("nested").(map[string]any)
		if stored["extra"] != nil {
			t.Fatalf("All shared map with session: %v", stored)
		}
		if stored["list"].([]any)[0].(map[string]any)["k"] != "v" {
			t.Fatalf("All shared nested slice with session: %v", stored)
		}
	})

	t.Run("unencodable values return error", func(t *testing.T) {
		s := newSession("session-1", nil, mgr)
		if err := s.Put("name", "alice"); err != nil {
			t.Fatalf("Put: %v", err)
		}
		if err := s.Put("fn", func() {}); err == nil {
			t.Fatal("expected function encode error")
		}
		if s.Exists("fn") {
			t.Fatal("failed Put should not store key")
		}
		if err := s.Put("ch", make(chan int)); err == nil {
			t.Fatal("expected channel encode error")
		}
		if err := s.Put("name", func() {}); err == nil {
			t.Fatal("expected encode error overwriting existing key")
		}
		if got := s.Get("name"); got != "alice" {
			t.Fatalf("failed Put changed existing value: %v", got)
		}
	})

	t.Run("payload roundtrip", func(t *testing.T) {
		s := newSession("session-1", nil, mgr)
		if err := s.Put("name", "alice"); err != nil {
			t.Fatalf("Put: %v", err)
		}
		if err := s.Put("count", 3); err != nil {
			t.Fatalf("Put: %v", err)
		}
		raw, err := s.encode()
		if err != nil {
			t.Fatalf("encode: %v", err)
		}
		loaded, err := decodeSession(s.ID(), raw, mgr)
		if err != nil {
			t.Fatalf("decodeSession: %v", err)
		}
		if loaded.ID() != s.ID() || !reflect.DeepEqual(loaded.All(), s.All()) {
			t.Fatalf("roundtrip mismatch: id=%q data=%v", loaded.ID(), loaded.All())
		}
		if v, ok := Value[int](loaded, "count"); !ok || v != 3 {
			t.Fatalf("Value after roundtrip = %d, %v", v, ok)
		}
		if _, err := decodeSession("id", []byte("{"), mgr); err == nil {
			t.Fatal("expected invalid payload error")
		}
	})

	t.Run("put error text", func(t *testing.T) {
		s := newSession("session-1", nil, mgr)
		err := s.Put("fn", func() {})
		if err == nil {
			t.Fatal("expected error")
		}
		if !strings.Contains(err.Error(), "session:") {
			t.Fatalf("unexpected error text: %v", err)
		}
	})

	t.Run("nil session semantics", func(t *testing.T) {
		var s *Session
		if s.ID() != "" {
			t.Fatalf("nil ID = %q", s.ID())
		}
		if s.Get("x") != nil || s.Has("x") || s.Exists("x") {
			t.Fatal("nil session should report empty")
		}
		if all := s.All(); all == nil || len(all) != 0 {
			t.Fatalf("nil All = %v", all)
		}
		s.Forget("x")
		s.Flush()
		if err := s.Put("x", 1); err == nil {
			t.Fatal("nil Put should error")
		}
		if v, ok := Value[string](nil, "x"); ok || v != "" {
			t.Fatalf("Value nil = %q, %v", v, ok)
		}
		if got := ValueOr(nil, "x", "fallback"); got != "fallback" {
			t.Fatalf("ValueOr nil = %q", got)
		}
		if v, ok := Pull[string](nil, "x"); ok || v != "" {
			t.Fatalf("Pull nil = %q, %v", v, ok)
		}
	})
}
