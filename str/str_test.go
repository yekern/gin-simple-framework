package str

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCase(t *testing.T) {
	t.Run("snake", func(t *testing.T) {
		cases := map[string]string{
			"UserProfile":  "user_profile",
			"userProfile":  "user_profile",
			"user-profile": "user_profile",
			"user profile": "user_profile",
			"HTTPServer":   "http_server",
			"http_server":  "http_server",
			"HTTP2Server":  "http2_server",
			"v2API":        "v2_api",
			"ID":           "id",
			"":             "",
			"---":          "",
			"  __  ":       "",
			"a1B2":         "a1_b2",
		}
		for in, want := range cases {
			if got := Snake(in); got != want {
				t.Errorf("Snake(%q) = %q, want %q", in, got, want)
			}
		}
	})
	t.Run("kebab", func(t *testing.T) {
		cases := map[string]string{
			"UserProfile":  "user-profile",
			"user_profile": "user-profile",
			"HTTPServer":   "http-server",
			"":             "",
			"---":          "",
		}
		for in, want := range cases {
			if got := Kebab(in); got != want {
				t.Errorf("Kebab(%q) = %q, want %q", in, got, want)
			}
		}
	})
	t.Run("camel", func(t *testing.T) {
		cases := map[string]string{
			"user_profile": "UserProfile",
			"user-profile": "UserProfile",
			"HTTPServer":   "HttpServer",
			"userProfile":  "UserProfile",
			"":             "",
			"---":          "",
			"a1_b2":        "A1B2",
		}
		for in, want := range cases {
			if got := Camel(in); got != want {
				t.Errorf("Camel(%q) = %q, want %q", in, got, want)
			}
		}
	})
	t.Run("lower camel", func(t *testing.T) {
		cases := map[string]string{
			"UserProfile":  "userProfile",
			"user_profile": "userProfile",
			"HTTPServer":   "httpServer",
			"":             "",
			"---":          "",
			"a1_b2":        "a1B2",
		}
		for in, want := range cases {
			if got := LowerCamel(in); got != want {
				t.Errorf("LowerCamel(%q) = %q, want %q", in, got, want)
			}
		}
	})
}

func TestLimit(t *testing.T) {
	if got := Limit("这是一段很长的业务摘要文本", 6, "…"); got != "这是一段很长…" {
		t.Errorf("Limit rune truncate = %q", got)
	}
	if got := Limit("short", 5, "…"); got != "short" {
		t.Errorf("Limit exact fit = %q, want unchanged", got)
	}
	if got := Limit("short", 10, "…"); got != "short" {
		t.Errorf("Limit under limit = %q, want unchanged without end", got)
	}
	if got := Limit("abc", 0, "…"); got != "" {
		t.Errorf("Limit limit=0 = %q, want empty", got)
	}
	if got := Limit("abc", -1, "…"); got != "" {
		t.Errorf("Limit negative = %q, want empty", got)
	}
	if got := Limit("", 3, "…"); got != "" {
		t.Errorf("Limit empty = %q", got)
	}
}

func TestWords(t *testing.T) {
	if got := Words("one two three four", 2, "..."); got != "one two..." {
		t.Errorf("Words truncate = %q", got)
	}
	if got := Words("  one   two  ", 2, "..."); got != "  one   two  " {
		t.Errorf("Words under limit = %q, want original", got)
	}
	if got := Words("  one   two   three ", 2, "…"); got != "one two…" {
		t.Errorf("Words truncate whitespace = %q", got)
	}
	if got := Words("one two", 0, "..."); got != "" {
		t.Errorf("Words limit=0 = %q, want empty", got)
	}
	if got := Words("one two", -3, "..."); got != "" {
		t.Errorf("Words negative = %q, want empty", got)
	}
	if got := Words("", 3, "..."); got != "" {
		t.Errorf("Words empty = %q", got)
	}
}

func TestIsBlank(t *testing.T) {
	for _, s := range []string{"", " ", "\t\n\r", "\u00a0\u2003"} {
		if !IsBlank(s) {
			t.Errorf("IsBlank(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"a", " a ", "\u2003x"} {
		if IsBlank(s) {
			t.Errorf("IsBlank(%q) = true, want false", s)
		}
	}
}

func TestMask(t *testing.T) {
	cases := []struct {
		name        string
		in          string
		left, right int
		mask, want  string
	}{
		{"phone", "13800138000", 3, 4, "*", "138****8000"},
		{"empty mask", "abcdef", 2, 2, "", "ab**ef"},
		{"negative keep", "abcdef", -1, -2, "*", "******"},
		{"keep sums to length", "abcdef", 3, 3, "*", "abcdef"},
		{"keep exceeds length", "abc", 5, 5, "*", "abc"},
		{"empty input", "", 1, 1, "*", ""},
		{"runes", "你好世界", 1, 1, "*", "你**界"},
		{"custom mask", "abcde", 1, 1, "xy", "axyxyxye"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Mask(tc.in, tc.left, tc.right, tc.mask); got != tc.want {
				t.Errorf("Mask(%q,%d,%d,%q) = %q, want %q", tc.in, tc.left, tc.right, tc.mask, got, tc.want)
			}
		})
	}
}

func TestRandom(t *testing.T) {
	if got := Random(0); got != "" {
		t.Errorf("Random(0) = %q, want empty", got)
	}
	if got := Random(-5); got != "" {
		t.Errorf("Random(-5) = %q, want empty", got)
	}
	for _, n := range []int{1, 6, 64, 257} {
		got := Random(n)
		if utf8.RuneCountInString(got) != n {
			t.Errorf("Random(%d) length = %d", n, len(got))
		}
		for _, r := range got {
			if !strings.ContainsRune(randomAlphabet, r) {
				t.Errorf("Random(%d) contains invalid rune %q", n, r)
			}
		}
	}
	seen := map[byte]bool{}
	for range 20 {
		got := Random(16)
		for i := range len(got) {
			seen[got[i]] = true
		}
	}
	if len(seen) < 10 {
		t.Errorf("Random output lacks variety: %d distinct chars", len(seen))
	}
}

func TestSlug(t *testing.T) {
	cases := map[string]string{
		"Hello, Gin Framework!": "hello-gin-framework",
		"  --A  B--  ":          "a-b",
		"user_profile":          "user-profile",
		"already-slug":          "already-slug",
		"中文":                    "",
		"v2.0 release":          "v2-0-release",
		"":                      "",
		"!!!":                   "",
	}
	for in, want := range cases {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}
