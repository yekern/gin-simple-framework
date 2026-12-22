package logging

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
)

func TestContext(t *testing.T) {
	t.Run("round trip", func(t *testing.T) {
		var buf bytes.Buffer
		custom := slog.New(slog.NewTextHandler(&buf, nil))
		base := context.Background()
		ctx := Into(base, custom)

		if got := From(ctx); got != custom {
			t.Fatal("From should return the logger stored by Into")
		}
		derived, cancel := context.WithCancel(ctx)
		defer cancel()
		if got := From(derived); got != custom {
			t.Fatal("derived context should inherit the stored logger")
		}
		if got := From(base); got == custom {
			t.Fatal("Into should not modify the original context")
		}

		From(ctx).Info("via-context")
		if !strings.Contains(buf.String(), "msg=via-context") {
			t.Fatalf("stored logger should write its own output: %q", buf.String())
		}
	})

	t.Run("missing logger falls back to slog.Default", func(t *testing.T) {
		if got := From(context.Background()); got != slog.Default() {
			t.Fatal("From without stored logger should return slog.Default()")
		}
	})

	t.Run("nil logger falls back to slog.Default", func(t *testing.T) {
		ctx := Into(context.Background(), nil)
		if got := From(ctx); got != slog.Default() {
			t.Fatal("nil logger should fall back to slog.Default()")
		}
	})

	t.Run("does not change global logger", func(t *testing.T) {
		before := slog.Default()
		custom := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
		ctx := Into(context.Background(), custom)
		_ = From(ctx)
		if slog.Default() != before {
			t.Fatal("Into/From should not change slog.Default()")
		}
	})
}
