// Package cookie provides HTTP cookie defaults, request/response helpers,
// signing, and encryption.
package cookie

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/yekern/gin-simple-framework/config"
)

// MaxLifetime is the longest persistent cookie lifetime browsers allow.
const MaxLifetime = 400 * 24 * time.Hour

// minKeyBytes is the minimum accepted length for each configured key.
const minKeyBytes = 32

// Config holds the default cookie attributes and signing/encryption keys.
type Config struct {
	Path     string        // COOKIE_PATH, default "/"
	Domain   string        // COOKIE_DOMAIN, default ""
	Secure   bool          // COOKIE_SECURE, default false
	HttpOnly bool          // COOKIE_HTTP_ONLY, default true
	SameSite http.SameSite // COOKIE_SAMESITE, default Lax
	Keys     []string      // first signs/encrypts; the rest only verify/decrypt old values
}

// DefaultConfig returns the default cookie configuration.
func DefaultConfig() Config {
	return Config{
		Path:     "/",
		Domain:   "",
		Secure:   false,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}
}

// ConfigFromEnv reads the COOKIE_* keys. An invalid COOKIE_SAMESITE is
// recorded in env.Err and falls back to Lax; previous keys without a current
// key are recorded in env.Err and ignored.
func ConfigFromEnv(env *config.Env) Config {
	cfg := DefaultConfig()
	cfg.Path = env.String("COOKIE_PATH", cfg.Path)
	if cfg.Path == "" {
		cfg.Path = "/"
	}
	cfg.Domain = env.String("COOKIE_DOMAIN", cfg.Domain)
	cfg.Secure = env.Bool("COOKIE_SECURE", cfg.Secure)
	cfg.HttpOnly = env.Bool("COOKIE_HTTP_ONLY", cfg.HttpOnly)

	sameSite, ok := parseSameSite(env.String("COOKIE_SAMESITE", "lax"))
	if !ok {
		env.AddError("COOKIE_SAMESITE", "invalid same site mode")
		sameSite = http.SameSiteLaxMode
	}
	cfg.SameSite = sameSite

	key := env.String("COOKIE_KEY", "")
	previous := env.List("COOKIE_PREVIOUS_KEYS")
	if len(previous) > 0 {
		if key == "" {
			env.AddError("COOKIE_PREVIOUS_KEYS", "requires COOKIE_KEY")
		} else {
			cfg.Keys = append([]string{key}, previous...)
		}
	} else if key != "" {
		cfg.Keys = []string{key}
	}

	return cfg
}

func parseSameSite(raw string) (http.SameSite, bool) {
	switch strings.ToLower(raw) {
	case "", "lax":
		return http.SameSiteLaxMode, true
	case "strict":
		return http.SameSiteStrictMode, true
	case "none":
		return http.SameSiteNoneMode, true
	default:
		return http.SameSiteDefaultMode, false
	}
}

// New validates cfg and returns a ready-to-use Jar. Empty Path and SameSite
// are filled with their defaults ("/" and Lax); other fields are kept as-is.
func New(cfg Config) (*Jar, error) {
	if cfg.Path == "" {
		cfg.Path = "/"
	}
	if cfg.SameSite == 0 {
		cfg.SameSite = http.SameSiteLaxMode
	}
	switch cfg.SameSite {
	case http.SameSiteLaxMode, http.SameSiteStrictMode, http.SameSiteNoneMode:
	default:
		return nil, errors.New("cookie: invalid SameSite mode")
	}
	if cfg.SameSite == http.SameSiteNoneMode && !cfg.Secure {
		return nil, errors.New("cookie: SameSite=None requires Secure")
	}

	for i, key := range cfg.Keys {
		if len(key) < minKeyBytes {
			return nil, fmt.Errorf("cookie: key %d must be at least %d bytes", i+1, minKeyBytes)
		}
	}
	cfg.Keys = append([]string(nil), cfg.Keys...)
	signKeys, encKeys := deriveKeys(cfg.Keys)

	return &Jar{cfg: cfg, signKeys: signKeys, encKeys: encKeys}, nil
}
