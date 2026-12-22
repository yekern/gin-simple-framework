package i18n

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

type localeKey struct{}

// WithLocale returns a context carrying locale. An empty locale returns ctx
// unchanged.
func WithLocale(ctx context.Context, locale string) context.Context {
	if locale == "" {
		return ctx
	}
	return context.WithValue(ctx, localeKey{}, locale)
}

// Locale returns the locale stored by WithLocale.
func Locale(ctx context.Context) (string, bool) {
	locale, ok := ctx.Value(localeKey{}).(string)
	return locale, ok
}

// normalizeLocale validates a BCP47-style locale and returns its canonical
// form: language lowercase, script titlecase, region uppercase, "_" treated
// as "-".
func normalizeLocale(locale string) (string, error) {
	raw := strings.ReplaceAll(locale, "_", "-")
	parts := strings.Split(raw, "-")
	if len(parts) == 0 || !isLanguage(parts[0]) {
		return "", fmt.Errorf("i18n: invalid locale %q", locale)
	}
	out := make([]string, 0, len(parts))
	out = append(out, strings.ToLower(parts[0]))
	for _, part := range parts[1:] {
		if part == "" || len(part) > 8 || !isAlnum(part) {
			return "", fmt.Errorf("i18n: invalid locale %q", locale)
		}
		switch {
		case len(part) == 4 && isAlpha(part):
			out = append(out, strings.ToUpper(part[:1])+strings.ToLower(part[1:]))
		case (len(part) == 2 && isAlpha(part)) || (len(part) == 3 && isDigit(part)):
			out = append(out, strings.ToUpper(part))
		default:
			out = append(out, strings.ToLower(part))
		}
	}
	return strings.Join(out, "-"), nil
}

func isLanguage(s string) bool {
	return (len(s) == 2 || len(s) == 3) && isAlpha(s)
}

func isAlpha(s string) bool {
	for i := range len(s) {
		c := s[i]
		if !('a' <= c && c <= 'z') && !('A' <= c && c <= 'Z') {
			return false
		}
	}
	return true
}

func isDigit(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isAlnum(s string) bool {
	for i := range len(s) {
		c := s[i]
		if !('a' <= c && c <= 'z') && !('A' <= c && c <= 'Z') && !('0' <= c && c <= '9') {
			return false
		}
	}
	return true
}

func lowerLocale(locale string) string {
	return strings.ToLower(strings.ReplaceAll(locale, "_", "-"))
}

func primaryLanguage(locale string) string {
	locale = lowerLocale(locale)
	if i := strings.IndexByte(locale, '-'); i >= 0 {
		return locale[:i]
	}
	return locale
}

type languageRange struct {
	tag string
	q   float64
}

// resolveAcceptLanguage implements Translator.ResolveAcceptLanguage over a
// snapshot of supported locales.
func resolveAcceptLanguage(header string, supported []string, defaultLocale string) string {
	var ranges []languageRange
	for _, item := range strings.Split(header, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		segments := strings.Split(item, ";")
		tag := strings.TrimSpace(segments[0])
		if tag == "" {
			continue
		}
		q := 1.0
		for _, param := range segments[1:] {
			param = strings.TrimSpace(param)
			if len(param) < 2 || !strings.EqualFold(param[:2], "q=") {
				continue
			}
			value, err := strconv.ParseFloat(strings.TrimSpace(param[2:]), 64)
			if err != nil || value < 0 || value > 1 {
				q = 0
				break
			}
			q = value
		}
		if q <= 0 {
			continue
		}
		ranges = append(ranges, languageRange{tag: tag, q: q})
	}

	sort.SliceStable(ranges, func(i, j int) bool {
		return ranges[i].q > ranges[j].q
	})

	for _, r := range ranges {
		if r.tag == "*" {
			return defaultLocale
		}
		want := lowerLocale(r.tag)
		for _, locale := range supported {
			if lowerLocale(locale) == want {
				return locale
			}
		}
		primary := primaryLanguage(r.tag)
		for _, locale := range supported {
			if primaryLanguage(locale) == primary {
				return locale
			}
		}
	}
	return defaultLocale
}
