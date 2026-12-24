package captcha

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/cache"
)

func behaviorConfig(kind string) Config {
	return Config{
		Mode:         "behavior",
		BehaviorType: kind,
		Tolerance:    5,
		TTL:          120 * time.Second,
	}
}

func mustBehaviorAnswer(t *testing.T, c *cache.Cache, id string) behaviorAnswer {
	t.Helper()
	ans, ok, err := cache.Get[behaviorAnswer](context.Background(), c, behaviorKeyPrefix+id)
	if err != nil || !ok {
		t.Fatalf("answer for %q not stored: ok=%v err=%v", id, ok, err)
	}
	return ans
}

func correctBehaviorAnswer(kind string, ans behaviorAnswer) string {
	switch kind {
	case "slide", "drag":
		return fmt.Sprintf("%d,%d", ans.X, ans.Y)
	case "click":
		parts := make([]string, 0, len(ans.Dots)*2)
		for _, d := range ans.Dots {
			parts = append(parts, strconv.Itoa(d.X+d.Width/2), strconv.Itoa(d.Y+d.Height/2))
		}
		return strings.Join(parts, ",")
	case "rotate":
		return strconv.Itoa(360 - ans.Angle)
	}
	return ""
}

func TestBehavior(t *testing.T) {
	ctx := context.Background()

	for _, kind := range []string{"slide", "drag", "click", "rotate"} {
		t.Run(kind, func(t *testing.T) {
			c := newMemoryCache()
			cp, err := New(behaviorConfig(kind), c)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			id, p, err := cp.Generate(ctx)
			if err != nil {
				t.Fatalf("Generate: %v", err)
			}
			if len(id) != 32 {
				t.Fatalf("id length = %d, want 32 hex chars", len(id))
			}
			if _, err := hex.DecodeString(id); err != nil {
				t.Fatalf("id %q is not hex: %v", id, err)
			}
			if p.Mode != "behavior" {
				t.Fatalf("mode = %q, want behavior", p.Mode)
			}
			if !strings.HasPrefix(p.Background, "data:image/") || !strings.Contains(p.Background, ";base64,") {
				t.Fatalf("background is not a base64 data URI: %.60q", p.Background)
			}
			switch kind {
			case "slide", "drag":
				if !strings.HasPrefix(p.Puzzle, "data:image/") || !strings.Contains(p.Puzzle, ";base64,") {
					t.Fatalf("puzzle is not a base64 data URI: %.60q", p.Puzzle)
				}
				if p.Thumb != "" {
					t.Fatal("slide/drag payload must not include thumb")
				}
			case "click", "rotate":
				if !strings.HasPrefix(p.Thumb, "data:image/") || !strings.Contains(p.Thumb, ";base64,") {
					t.Fatalf("thumb is not a base64 data URI: %.60q", p.Thumb)
				}
				if p.Puzzle != "" {
					t.Fatal("click/rotate payload must not include puzzle")
				}
			}

			ans := mustBehaviorAnswer(t, c, id)
			if kind == "click" && len(ans.Dots) == 0 {
				t.Fatal("click answer has no dots")
			}
			if (kind == "slide" || kind == "drag") && (ans.X == 0 && ans.Y == 0) {
				t.Fatal("slide/drag answer has no target point")
			}

			// Verify consumes the challenge atomically: correct answer works
			// once, replay fails.
			answer := correctBehaviorAnswer(kind, ans)
			if answer == "" {
				t.Fatal("empty correct answer")
			}
			if !cp.Verify(ctx, id, answer) {
				t.Fatalf("correct %s answer rejected (%q)", kind, answer)
			}
			if cp.Verify(ctx, id, answer) {
				t.Fatal("replayed challenge accepted")
			}
		})
	}

	t.Run("default behavior type is slide", func(t *testing.T) {
		cp, err := New(Config{Mode: "behavior"}, newMemoryCache())
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		b, ok := cp.(*behaviorCaptcha)
		if !ok {
			t.Fatalf("captcha type = %T, want *behaviorCaptcha", cp)
		}
		if b.kind != "slide" || b.tolerance != 5 || b.ttl != 120*time.Second {
			t.Fatalf("unexpected normalized behavior captcha: kind=%q tolerance=%d ttl=%s", b.kind, b.tolerance, b.ttl)
		}
	})

	t.Run("assets loaded once", func(t *testing.T) {
		if err := loadBehaviorAssets(); err != nil {
			t.Fatalf("loadBehaviorAssets: %v", err)
		}
		if len(bgImages) == 0 || len(slideTiles) == 0 || len(clickFonts) == 0 {
			t.Fatalf("empty behavior assets: bg=%d tiles=%d fonts=%d", len(bgImages), len(slideTiles), len(clickFonts))
		}
	})

	t.Run("store error is wrapped", func(t *testing.T) {
		boom := errors.New("boom")
		c := cache.New(putFailStore{Store: cache.NewMemory(), err: boom}, "", slog.New(slog.DiscardHandler))
		cp, err := New(behaviorConfig("slide"), c)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if _, _, err := cp.Generate(context.Background()); err == nil {
			t.Fatal("expected store error")
		} else if !errors.Is(err, boom) {
			t.Fatalf("error %q does not wrap the store error", err)
		} else if !strings.Contains(err.Error(), "captcha:") {
			t.Fatalf("error %q is not captcha-wrapped", err)
		}
	})
}
