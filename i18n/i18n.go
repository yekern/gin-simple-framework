// Package i18n stores per-locale message maps and resolves translations with
// fallback and placeholder substitution.
package i18n

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

const (
	defaultLocale         = "zh-CN"
	defaultFallbackLocale = "en"
)

// Translator holds locale message tables and the default/fallback locales.
type Translator struct {
	mu             sync.RWMutex
	defaultLocale  string
	fallbackLocale string
	messages       map[string]map[string]string
}

// New creates a Translator. Empty locales default to "zh-CN" and "en"; an
// invalid locale returns an error.
func New(defaultLocale, fallbackLocale string) (*Translator, error) {
	def := defaultLocale
	if def == "" {
		def = "zh-CN"
	}
	fb := fallbackLocale
	if fb == "" {
		fb = "en"
	}
	normDef, err := normalizeLocale(def)
	if err != nil {
		return nil, fmt.Errorf("i18n: default locale: %w", err)
	}
	normFb, err := normalizeLocale(fb)
	if err != nil {
		return nil, fmt.Errorf("i18n: fallback locale: %w", err)
	}
	return &Translator{
		defaultLocale:  normDef,
		fallbackLocale: normFb,
		messages:       make(map[string]map[string]string),
	}, nil
}

// DefaultLocale returns the normalized default locale.
func (t *Translator) DefaultLocale() string { return t.defaultLocale }

// FallbackLocale returns the normalized fallback locale.
func (t *Translator) FallbackLocale() string { return t.fallbackLocale }

// Locales returns the default locale first, then the fallback locale and any
// locale with registered messages, deduplicated.
func (t *Translator) Locales() []string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	seen := make(map[string]struct{}, len(t.messages)+2)
	out := make([]string, 0, len(t.messages)+2)
	add := func(locale string) {
		if _, ok := seen[locale]; ok {
			return
		}
		seen[locale] = struct{}{}
		out = append(out, locale)
	}
	add(t.defaultLocale)
	add(t.fallbackLocale)
	registered := make([]string, 0, len(t.messages))
	for locale := range t.messages {
		registered = append(registered, locale)
	}
	sort.Strings(registered)
	for _, locale := range registered {
		add(locale)
	}
	return out
}

// Add registers or overwrites a single message. An invalid locale or an empty
// key returns an error; the message itself may be empty.
func (t *Translator) Add(locale, key, message string) error {
	norm, err := normalizeLocale(locale)
	if err != nil {
		return err
	}
	if key == "" {
		return errors.New("i18n: message key must not be empty")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.addLocked(norm, key, message)
	return nil
}

// AddMap registers or overwrites a batch of messages for locale, keeping any
// other keys already registered for it. An empty map is a no-op.
func (t *Translator) AddMap(locale string, messages map[string]string) error {
	norm, err := normalizeLocale(locale)
	if err != nil {
		return err
	}
	if len(messages) == 0 {
		return nil
	}
	for key := range messages {
		if key == "" {
			return errors.New("i18n: message key must not be empty")
		}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	table := t.messages[norm]
	if table == nil {
		table = make(map[string]string, len(messages))
		t.messages[norm] = table
	}
	for key, message := range messages {
		table[key] = message
	}
	return nil
}

func (t *Translator) addLocked(locale, key, message string) {
	table := t.messages[locale]
	if table == nil {
		table = make(map[string]string)
		t.messages[locale] = table
	}
	table[key] = message
}

// Lookup returns the raw template for key from the requested locale, then the
// fallback locale, without substituting placeholders.
func (t *Translator) Lookup(locale, key string) (string, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if norm, err := normalizeLocale(locale); err == nil {
		if message, ok := t.messages[norm][key]; ok {
			return message, true
		}
	}
	if message, ok := t.messages[t.fallbackLocale][key]; ok {
		return message, true
	}
	return "", false
}

// Translate resolves key for locale and substitutes :name placeholders from
// params. A missing key in both locale and fallback returns key itself.
func (t *Translator) Translate(locale, key string, params map[string]string) string {
	template, ok := t.Lookup(locale, key)
	if !ok {
		return key
	}
	return replaceParams(template, params)
}

// TranslateContext translates using the locale stored in ctx, or the default
// locale when none is set.
func (t *Translator) TranslateContext(ctx context.Context, key string, params map[string]string) string {
	locale, ok := Locale(ctx)
	if !ok || locale == "" {
		locale = t.defaultLocale
	}
	return t.Translate(locale, key, params)
}

// ResolveAcceptLanguage picks the best supported locale from an Accept-Language
// header, falling back to DefaultLocale.
func (t *Translator) ResolveAcceptLanguage(header string) string {
	return resolveAcceptLanguage(header, t.Locales(), t.defaultLocale)
}

// replaceParams substitutes :name placeholders in template in a single pass.
// Placeholder names are read whole, so longer names win over their prefixes;
// substituted values are never rescanned.
func replaceParams(template string, params map[string]string) string {
	if len(params) == 0 {
		return template
	}
	var b strings.Builder
	b.Grow(len(template))
	for i := 0; i < len(template); {
		if template[i] != ':' {
			b.WriteByte(template[i])
			i++
			continue
		}
		if i+1 >= len(template) || !isPlaceholderStart(template[i+1]) {
			b.WriteByte(template[i])
			i++
			continue
		}
		j := i + 1
		for j < len(template) && isPlaceholderPart(template[j]) {
			j++
		}
		name := template[i+1 : j]
		if value, ok := params[name]; ok {
			b.WriteString(value)
		} else {
			b.WriteString(template[i:j])
		}
		i = j
	}
	return b.String()
}

func isPlaceholderStart(c byte) bool {
	return c == '_' || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

func isPlaceholderPart(c byte) bool {
	return isPlaceholderStart(c) || ('0' <= c && c <= '9')
}
