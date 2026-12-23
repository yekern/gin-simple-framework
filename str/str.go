// Package str provides pure string helpers for naming styles, rune-safe
// truncation, masking, random codes, and ASCII slugs.
package str

import (
	"crypto/rand"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Snake converts s to lower_snake_case, splitting on separators and camel
// boundaries: "HTTPServer" -> "http_server", "userProfile" -> "user_profile".
func Snake(s string) string {
	words := splitWords(s)
	for i, w := range words {
		words[i] = strings.ToLower(w)
	}
	return strings.Join(words, "_")
}

// Kebab converts s to lower-kebab-case using the same word splitting as Snake.
func Kebab(s string) string {
	words := splitWords(s)
	for i, w := range words {
		words[i] = strings.ToLower(w)
	}
	return strings.Join(words, "-")
}

// Camel converts s to UpperCamelCase.
func Camel(s string) string {
	words := splitWords(s)
	var b strings.Builder
	for _, w := range words {
		writeTitle(&b, w)
	}
	return b.String()
}

// LowerCamel converts s to lowerCamelCase.
func LowerCamel(s string) string {
	words := splitWords(s)
	var b strings.Builder
	for i, w := range words {
		if i == 0 {
			b.WriteString(strings.ToLower(w))
			continue
		}
		writeTitle(&b, w)
	}
	return b.String()
}

// Limit truncates s to at most limit runes. It returns s unchanged when it fits
// (without appending end), "" when limit <= 0, and otherwise appends end.
func Limit(s string, limit int, end string) string {
	if limit <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	n := 0
	for i := range s {
		if n == limit {
			return s[:i] + end
		}
		n++
	}
	return s
}

// Words keeps at most limit whitespace-separated words. It returns s unchanged
// when it has at most limit words, "" when limit <= 0, and otherwise joins the
// kept words with single spaces and appends end.
func Words(s string, limit int, end string) string {
	if limit <= 0 {
		return ""
	}
	fields := strings.Fields(s)
	if len(fields) <= limit {
		return s
	}
	return strings.Join(fields[:limit], " ") + end
}

// IsBlank reports whether s is empty or contains only Unicode whitespace.
func IsBlank(s string) bool {
	return strings.TrimSpace(s) == ""
}

// Mask keeps the first keepLeft and last keepRight runes of s, replacing each
// middle rune with mask (default "*" when mask is empty). Negative keep counts
// are treated as zero; when nothing would be masked, s is returned unchanged.
func Mask(s string, keepLeft, keepRight int, mask string) string {
	if s == "" {
		return ""
	}
	if keepLeft < 0 {
		keepLeft = 0
	}
	if keepRight < 0 {
		keepRight = 0
	}
	if mask == "" {
		mask = "*"
	}
	runes := []rune(s)
	n := len(runes)
	if keepLeft+keepRight >= n {
		return s
	}
	middle := n - keepLeft - keepRight
	var b strings.Builder
	b.WriteString(string(runes[:keepLeft]))
	for range middle {
		b.WriteString(mask)
	}
	b.WriteString(string(runes[n-keepRight:]))
	return b.String()
}

const randomAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

// Random returns n characters from A-Za-z0-9 using crypto/rand with unbiased
// sampling. It returns "" when n <= 0.
func Random(n int) string {
	if n <= 0 {
		return ""
	}
	const (
		alphabetLen = len(randomAlphabet)
		limit       = 256 - 256%alphabetLen // reject bytes >= limit to avoid modulo bias
	)
	out := make([]byte, n)
	buf := make([]byte, n)
	for i := 0; i < n; {
		// crypto/rand.Read never fails on supported platforms (Go 1.24+);
		// an unavailable source terminates the process.
		_, _ = rand.Read(buf)
		for _, b := range buf {
			if int(b) >= limit {
				continue
			}
			out[i] = randomAlphabet[int(b)%alphabetLen]
			i++
			if i == n {
				break
			}
		}
	}
	return string(out)
}

// Slug lowercases ASCII letters and digits and collapses every other rune into
// a single "-", trimming leading and trailing dashes.
func Slug(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	pendingDash := false
	for _, r := range s {
		switch {
		case r >= 'A' && r <= 'Z':
			r += 'a' - 'A'
			fallthrough
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			if pendingDash && b.Len() > 0 {
				b.WriteByte('-')
			}
			pendingDash = false
			b.WriteRune(r)
		default:
			pendingDash = true
		}
	}
	return b.String()
}

// splitWords splits s into words on non-alphanumeric separators and camel
// boundaries. Runs of uppercase letters split before the final uppercase when
// followed by a lowercase letter ("HTTPServer" -> "HTTP", "Server").
func splitWords(s string) []string {
	runes := []rune(s)
	var (
		words []string
		cur   []rune
	)
	flush := func() {
		if len(cur) > 0 {
			words = append(words, string(cur))
			cur = cur[:0]
		}
	}
	for i, r := range runes {
		if !isWordRune(r) {
			flush()
			continue
		}
		if len(cur) > 0 {
			prev := cur[len(cur)-1]
			var next rune
			if i+1 < len(runes) {
				next = runes[i+1]
			}
			switch {
			case unicode.IsUpper(r) && (unicode.IsLower(prev) || unicode.IsDigit(prev)):
				flush()
			case unicode.IsUpper(r) && unicode.IsUpper(prev) && unicode.IsLower(next):
				flush()
			}
		}
		cur = append(cur, r)
	}
	flush()
	return words
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

func writeTitle(b *strings.Builder, w string) {
	rs := []rune(strings.ToLower(w))
	if len(rs) == 0 {
		return
	}
	b.WriteRune(unicode.ToUpper(rs[0]))
	b.WriteString(string(rs[1:]))
}
