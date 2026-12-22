package i18n

import (
	"context"
	"reflect"
	"sync"
	"testing"
)

func newTestTranslator(t *testing.T) *Translator {
	t.Helper()
	tr, err := New("", "")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return tr
}

func TestNew(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		tr, err := New("", "")
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if got := tr.DefaultLocale(); got != "zh-CN" {
			t.Fatalf("DefaultLocale() = %q, want zh-CN", got)
		}
		if got := tr.FallbackLocale(); got != "en" {
			t.Fatalf("FallbackLocale() = %q, want en", got)
		}
		if got, want := tr.Locales(), []string{"zh-CN", "en"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("Locales() = %v, want %v", got, want)
		}
	})

	t.Run("normalizes case and underscore", func(t *testing.T) {
		tr, err := New("zh_cn", "EN_us")
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if got := tr.DefaultLocale(); got != "zh-CN" {
			t.Fatalf("DefaultLocale() = %q, want zh-CN", got)
		}
		if got := tr.FallbackLocale(); got != "en-US" {
			t.Fatalf("FallbackLocale() = %q, want en-US", got)
		}
		tr2, err := New("ZH-hans-cn", "fr")
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if got := tr2.DefaultLocale(); got != "zh-Hans-CN" {
			t.Fatalf("DefaultLocale() = %q, want zh-Hans-CN", got)
		}
	})

	t.Run("invalid locales error", func(t *testing.T) {
		cases := []string{"zh--CN", "1", "zh CN", "zh-", "-en", "z", "zh-CN-verylongsubtag", "zh-!CN"}
		for _, locale := range cases {
			if _, err := New(locale, ""); err == nil {
				t.Fatalf("New(%q, \"\") should error", locale)
			}
			if _, err := New("", locale); err == nil {
				t.Fatalf("New(\"\", %q) should error", locale)
			}
		}
	})

	t.Run("locales deduplicated with default first", func(t *testing.T) {
		tr, err := New("en", "en")
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if err := tr.AddMap("zh-CN", map[string]string{"hello": "你好"}); err != nil {
			t.Fatalf("AddMap: %v", err)
		}
		if err := tr.Add("en", "hello", "Hello"); err != nil {
			t.Fatalf("Add: %v", err)
		}
		if err := tr.AddMap("fr", map[string]string{"hello": "Bonjour"}); err != nil {
			t.Fatalf("AddMap: %v", err)
		}
		if got, want := tr.Locales(), []string{"en", "fr", "zh-CN"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("Locales() = %v, want %v", got, want)
		}
	})
}

func TestMessages(t *testing.T) {
	t.Run("add and override", func(t *testing.T) {
		tr := newTestTranslator(t)
		if err := tr.Add("zh-CN", "greet", "你好"); err != nil {
			t.Fatalf("Add: %v", err)
		}
		if err := tr.Add("zh_CN", "greet", "您好"); err != nil {
			t.Fatalf("Add override: %v", err)
		}
		if got := tr.Translate("zh-CN", "greet", nil); got != "您好" {
			t.Fatalf("Translate = %q, want 您好", got)
		}
	})

	t.Run("addmap merges and overrides", func(t *testing.T) {
		tr := newTestTranslator(t)
		if err := tr.AddMap("en", map[string]string{"a": "A", "b": "B"}); err != nil {
			t.Fatalf("AddMap: %v", err)
		}
		if err := tr.AddMap("en", map[string]string{"b": "B2", "c": "C"}); err != nil {
			t.Fatalf("AddMap override: %v", err)
		}
		if got := tr.Translate("en", "a", nil); got != "A" {
			t.Fatalf("a = %q, want A", got)
		}
		if got := tr.Translate("en", "b", nil); got != "B2" {
			t.Fatalf("b = %q, want B2", got)
		}
		if got := tr.Translate("en", "c", nil); got != "C" {
			t.Fatalf("c = %q, want C", got)
		}
	})

	t.Run("empty map is no-op", func(t *testing.T) {
		tr := newTestTranslator(t)
		if err := tr.AddMap("fr", nil); err != nil {
			t.Fatalf("AddMap(nil): %v", err)
		}
		if err := tr.AddMap("fr", map[string]string{}); err != nil {
			t.Fatalf("AddMap(empty): %v", err)
		}
		for _, locale := range tr.Locales() {
			if locale == "fr" {
				t.Fatal("empty AddMap should not register the locale")
			}
		}
	})

	t.Run("errors", func(t *testing.T) {
		tr := newTestTranslator(t)
		if err := tr.Add("bad locale", "k", "v"); err == nil {
			t.Fatal("Add with invalid locale should error")
		}
		if err := tr.Add("en", "", "v"); err == nil {
			t.Fatal("Add with empty key should error")
		}
		if err := tr.AddMap("bad locale", map[string]string{}); err == nil {
			t.Fatal("AddMap with invalid locale should error")
		}
		if err := tr.AddMap("en", map[string]string{"": "v"}); err == nil {
			t.Fatal("AddMap with empty key should error")
		}
		if err := tr.AddMap("en", map[string]string{"ok": "v", "": "v"}); err == nil {
			t.Fatal("AddMap with empty key should error")
		}
		if msg, ok := tr.Lookup("en", "ok"); ok || msg != "" {
			t.Fatalf("failed AddMap should not partially apply: Lookup = %q, %v", msg, ok)
		}
	})

	t.Run("empty message allowed", func(t *testing.T) {
		tr := newTestTranslator(t)
		if err := tr.Add("en", "empty", ""); err != nil {
			t.Fatalf("Add empty message: %v", err)
		}
		if got := tr.Translate("en", "empty", nil); got != "" {
			t.Fatalf("Translate empty message = %q, want empty", got)
		}
	})

	t.Run("concurrent reads and writes", func(t *testing.T) {
		tr := newTestTranslator(t)
		if err := tr.AddMap("en", map[string]string{"greet": "Hello, :name"}); err != nil {
			t.Fatalf("AddMap: %v", err)
		}
		var wg sync.WaitGroup
		for i := range 8 {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				for j := range 100 {
					locale := "en"
					if (i+j)%2 == 0 {
						locale = "zh-CN"
					}
					_ = tr.Translate(locale, "greet", map[string]string{"name": "Tom"})
					_, _ = tr.Lookup("en", "greet")
					_ = tr.Locales()
					_ = tr.ResolveAcceptLanguage("en-US, zh-CN;q=0.8")
					if j%10 == 0 {
						_ = tr.Add("en", "counter", "v")
						_ = tr.AddMap("en", map[string]string{"greet": "Hello, :name"})
					}
				}
			}(i)
		}
		wg.Wait()
	})
}

func TestTranslate(t *testing.T) {
	tr := newTestTranslator(t)
	mustAdd := func(locale, key, message string) {
		t.Helper()
		if err := tr.Add(locale, key, message); err != nil {
			t.Fatalf("Add(%s, %s): %v", locale, key, err)
		}
	}
	mustAdd("zh-CN", "greet", "你好，:name")
	mustAdd("en", "greet", "Hello, :name")
	mustAdd("en", "only.en", "Only English")
	mustAdd("zh-CN", "empty", "")
	mustAdd("en", "pairs", ":a :b")
	mustAdd("en", "overlap", ":id_card :id")
	mustAdd("en", "odd", ":1abc :- : end")
	mustAdd("en", "plain", "no params here")

	t.Run("hits requested locale", func(t *testing.T) {
		if got := tr.Translate("zh-CN", "greet", map[string]string{"name": "小明"}); got != "你好，小明" {
			t.Fatalf("got %q", got)
		}
		if got := tr.Translate("en", "greet", map[string]string{"name": "Tom"}); got != "Hello, Tom" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("falls back to fallback locale", func(t *testing.T) {
		if got := tr.Translate("fr", "greet", map[string]string{"name": "Tom"}); got != "Hello, Tom" {
			t.Fatalf("got %q", got)
		}
		if got := tr.Translate("zh-CN", "only.en", nil); got != "Only English" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("missing key returns key", func(t *testing.T) {
		if got := tr.Translate("zh-CN", "missing.key", map[string]string{"name": "x"}); got != "missing.key" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("lookup returns raw template", func(t *testing.T) {
		msg, ok := tr.Lookup("en", "greet")
		if !ok || msg != "Hello, :name" {
			t.Fatalf("Lookup = %q, %v", msg, ok)
		}
		if msg, ok := tr.Lookup("zh-CN", "only.en"); !ok || msg != "Only English" {
			t.Fatalf("fallback Lookup = %q, %v", msg, ok)
		}
		if msg, ok := tr.Lookup("en", "nope"); ok || msg != "" {
			t.Fatalf("missing Lookup = %q, %v", msg, ok)
		}
		if msg, ok := tr.Lookup("zh-CN", "empty"); !ok || msg != "" {
			t.Fatalf("empty Lookup = %q, %v", msg, ok)
		}
	})

	t.Run("placeholder substitution", func(t *testing.T) {
		if got := tr.Translate("en", "pairs", map[string]string{"a": "A", "b": "B"}); got != "A B" {
			t.Fatalf("multi = %q", got)
		}
		if got := tr.Translate("en", "pairs", map[string]string{"a": "A"}); got != "A :b" {
			t.Fatalf("missing placeholder = %q", got)
		}
		if got := tr.Translate("en", "plain", map[string]string{"x": "y"}); got != "no params here" {
			t.Fatalf("plain = %q", got)
		}
		if got := tr.Translate("en", "greet", nil); got != "Hello, :name" {
			t.Fatalf("nil params = %q", got)
		}
		if got := tr.Translate("zh-CN", "empty", map[string]string{"name": "Tom"}); got != "" {
			t.Fatalf("empty message = %q", got)
		}
	})

	t.Run("longest placeholder name wins", func(t *testing.T) {
		params := map[string]string{"id": "7", "id_card": "ID-9"}
		if got := tr.Translate("en", "overlap", params); got != "ID-9 7" {
			t.Fatalf("overlap = %q", got)
		}
	})

	t.Run("substitution is one pass and not recursive", func(t *testing.T) {
		mustAdd("en", "nested", ":a and :b")
		got := tr.Translate("en", "nested", map[string]string{"a": ":b", "b": "B"})
		if got != ":b and B" {
			t.Fatalf("nested = %q, want %q", got, ":b and B")
		}
	})

	t.Run("invalid placeholders stay literal", func(t *testing.T) {
		params := map[string]string{"1abc": "X", "end": "Y", "a": "Z"}
		if got := tr.Translate("en", "odd", params); got != ":1abc :- : end" {
			t.Fatalf("odd = %q", got)
		}
	})
}

func TestContext(t *testing.T) {
	tr := newTestTranslator(t)
	if err := tr.AddMap("zh-CN", map[string]string{
		"greet":   "你好，:name",
		"only.zh": "仅中文",
		"only.en": "中文占位",
	}); err != nil {
		t.Fatalf("AddMap: %v", err)
	}
	if err := tr.AddMap("en", map[string]string{"greet": "Hello, :name"}); err != nil {
		t.Fatalf("AddMap: %v", err)
	}

	t.Run("round trip", func(t *testing.T) {
		ctx := WithLocale(context.Background(), "en")
		if got, ok := Locale(ctx); !ok || got != "en" {
			t.Fatalf("Locale = %q, %v", got, ok)
		}
	})

	t.Run("empty locale does not set", func(t *testing.T) {
		base := context.Background()
		if ctx := WithLocale(base, ""); ctx != base {
			t.Fatal("WithLocale with empty locale should return the original context")
		}
		if got, ok := Locale(base); ok || got != "" {
			t.Fatalf("Locale = %q, %v, want unset", got, ok)
		}
		ctx := WithLocale(base, "en")
		if kept := WithLocale(ctx, ""); kept != ctx {
			t.Fatal("WithLocale with empty locale should preserve existing context")
		}
	})

	t.Run("translate context uses default when unset", func(t *testing.T) {
		if got := tr.TranslateContext(context.Background(), "greet", map[string]string{"name": "小明"}); got != "你好，小明" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("translate context uses stored locale", func(t *testing.T) {
		ctx := WithLocale(context.Background(), "en")
		if got := tr.TranslateContext(ctx, "greet", map[string]string{"name": "Tom"}); got != "Hello, Tom" {
			t.Fatalf("got %q", got)
		}
		derived, cancel := context.WithCancel(ctx)
		defer cancel()
		if got := tr.TranslateContext(derived, "greet", map[string]string{"name": "Tom"}); got != "Hello, Tom" {
			t.Fatalf("derived got %q", got)
		}
	})

	t.Run("translate context falls back", func(t *testing.T) {
		ctx := WithLocale(context.Background(), "zh-CN")
		if got := tr.TranslateContext(ctx, "missing", nil); got != "missing" {
			t.Fatalf("got %q", got)
		}
	})
}

func TestAcceptLanguage(t *testing.T) {
	tr := newTestTranslator(t)
	for _, locale := range []string{"zh-CN", "en", "fr", "zh"} {
		if err := tr.Add(locale, "hello", "hi"); err != nil {
			t.Fatalf("Add(%s): %v", locale, err)
		}
	}

	cases := []struct {
		name   string
		header string
		want   string
	}{
		{"empty header", "", "zh-CN"},
		{"single match", "en", "en"},
		{"q ordering", "zh-CN;q=0.5, en;q=0.9", "en"},
		{"default q is one", "zh-CN, en;q=0.9", "zh-CN"},
		{"equal q keeps order", "en, fr", "en"},
		{"q zero ignored", "en;q=0, zh-CN;q=0.1", "zh-CN"},
		{"invalid q ignored", "en;q=abc, fr;q=0.5", "fr"},
		{"out of range q ignored", "en;q=1.5, fr;q=0.2", "fr"},
		{"negative q ignored", "en;q=-1, fr;q=0.2", "fr"},
		{"prefix match region", "en-US, en;q=0.9", "en"},
		{"prefix zh matches zh-CN over regionless", "zh-CN;q=0.5, zh;q=0.9", "zh"},
		{"zh matches zh-CN when only region exists", "zh-TW", "zh-CN"},
		{"exact match before prefix", "ZH", "zh"},
		{"wildcard returns default", "*", "zh-CN"},
		{"wildcard after miss returns default", "de-DE, *;q=0.5", "zh-CN"},
		{"higher q match beats wildcard", "*;q=0.5, en;q=0.9", "en"},
		{"no match returns default", "de-DE, ja;q=0.5", "zh-CN"},
		{"case and underscore normalized", "ZH_cn", "zh-CN"},
		{"whitespace tolerated", " fr-CA ; q=0.8 , en ; q=0.7 ", "fr"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tr.ResolveAcceptLanguage(tc.header); got != tc.want {
				t.Fatalf("ResolveAcceptLanguage(%q) = %q, want %q", tc.header, got, tc.want)
			}
		})
	}

	t.Run("zh matches zh-CN without regionless entry", func(t *testing.T) {
		onlyRegion := newTestTranslator(t)
		if got := onlyRegion.ResolveAcceptLanguage("zh"); got != "zh-CN" {
			t.Fatalf("got %q, want zh-CN", got)
		}
	})
}
