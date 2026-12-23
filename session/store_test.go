package session

import (
	"bytes"
	"context"
	"sync"
	"testing"
	"time"
)

func TestStoreMemory(t *testing.T) {
	ctx := context.Background()

	t.Run("load missing", func(t *testing.T) {
		store := NewMemoryStore()
		payload, found, err := store.Load(ctx, "missing")
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if found || payload != nil {
			t.Fatalf("got payload=%q found=%v", payload, found)
		}
	})

	t.Run("save load delete", func(t *testing.T) {
		store := NewMemoryStore()
		want := []byte(`{"data":{"name":"alice"}}`)
		if err := store.Save(ctx, "id-1", want, time.Hour); err != nil {
			t.Fatalf("Save: %v", err)
		}
		got, found, err := store.Load(ctx, "id-1")
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if !found || !bytes.Equal(got, want) {
			t.Fatalf("got payload=%q found=%v", got, found)
		}
		if err := store.Delete(ctx, "id-1"); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		_, found, err = store.Load(ctx, "id-1")
		if err != nil {
			t.Fatalf("Load after delete: %v", err)
		}
		if found {
			t.Fatal("expected deleted entry to be missing")
		}
		if err := store.Delete(ctx, "id-1"); err != nil {
			t.Fatalf("Delete missing: %v", err)
		}
	})

	t.Run("payload copies isolate caller buffers", func(t *testing.T) {
		store := NewMemoryStore()
		input := []byte("original")
		if err := store.Save(ctx, "id-1", input, time.Hour); err != nil {
			t.Fatalf("Save: %v", err)
		}
		copy(input, "mutated!")
		got, found, err := store.Load(ctx, "id-1")
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if !found || string(got) != "original" {
			t.Fatalf("got %q found=%v", got, found)
		}
		copy(got, "changed!")
		again, _, err := store.Load(ctx, "id-1")
		if err != nil {
			t.Fatalf("second Load: %v", err)
		}
		if string(again) != "original" {
			t.Fatalf("stored payload changed to %q", again)
		}
	})

	t.Run("ids are isolated", func(t *testing.T) {
		store := NewMemoryStore()
		if err := store.Save(ctx, "a", []byte("one"), time.Hour); err != nil {
			t.Fatalf("Save a: %v", err)
		}
		if err := store.Save(ctx, "b", []byte("two"), time.Hour); err != nil {
			t.Fatalf("Save b: %v", err)
		}
		a, _, _ := store.Load(ctx, "a")
		b, _, _ := store.Load(ctx, "b")
		if string(a) != "one" || string(b) != "two" {
			t.Fatalf("got a=%q b=%q", a, b)
		}
		if err := store.Delete(ctx, "a"); err != nil {
			t.Fatalf("Delete a: %v", err)
		}
		if _, found, _ := store.Load(ctx, "a"); found {
			t.Fatal("expected a to be deleted")
		}
		if _, found, _ := store.Load(ctx, "b"); !found {
			t.Fatal("expected b to remain")
		}
	})

	t.Run("lazy ttl expiration", func(t *testing.T) {
		current := time.Unix(1_700_000_000, 0)
		old := now
		now = func() time.Time { return current }
		t.Cleanup(func() { now = old })

		store := NewMemoryStore()
		if err := store.Save(ctx, "id-1", []byte("payload"), 2*time.Hour); err != nil {
			t.Fatalf("Save: %v", err)
		}
		current = current.Add(2*time.Hour - time.Millisecond)
		if _, found, err := store.Load(ctx, "id-1"); err != nil || !found {
			t.Fatalf("before expiry: found=%v err=%v", found, err)
		}
		current = current.Add(time.Millisecond)
		if _, found, err := store.Load(ctx, "id-1"); err != nil || found {
			t.Fatalf("at expiry: found=%v err=%v", found, err)
		}
		// The expired entry was removed lazily; advancing time further stays absent.
		current = current.Add(time.Hour)
		if _, found, _ := store.Load(ctx, "id-1"); found {
			t.Fatal("expired entry reappeared")
		}
	})

	t.Run("save overwrites payload and expiry", func(t *testing.T) {
		current := time.Unix(1_700_000_000, 0)
		old := now
		now = func() time.Time { return current }
		t.Cleanup(func() { now = old })

		store := NewMemoryStore()
		if err := store.Save(ctx, "id-1", []byte("first"), time.Hour); err != nil {
			t.Fatalf("Save: %v", err)
		}
		current = current.Add(30 * time.Minute)
		if err := store.Save(ctx, "id-1", []byte("second"), time.Hour); err != nil {
			t.Fatalf("Save overwrite: %v", err)
		}
		current = current.Add(45 * time.Minute)
		got, found, err := store.Load(ctx, "id-1")
		if err != nil || !found || string(got) != "second" {
			t.Fatalf("got %q found=%v err=%v", got, found, err)
		}
	})

	t.Run("concurrent access", func(t *testing.T) {
		store := NewMemoryStore()
		const workers = 8
		const iterations = 100

		var wg sync.WaitGroup
		for w := range workers {
			wg.Add(1)
			go func(worker int) {
				defer wg.Done()
				id := "shared"
				if worker%2 == 0 {
					id = "worker"
				}
				for i := 0; i < iterations; i++ {
					_ = store.Save(ctx, id, []byte("payload"), time.Minute)
					_, _, _ = store.Load(ctx, id)
					if i%3 == 0 {
						_ = store.Delete(ctx, id)
					}
				}
			}(w)
		}
		wg.Wait()
	})
}
