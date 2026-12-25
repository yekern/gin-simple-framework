// Package captcha issues one-time human verification challenges behind a
// single interface: image mode via base64Captcha and behavior mode via
// go-captcha, both backed by the framework cache. It is an opt-in package and
// is not assembled by app.
package captcha

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yekern/gin-simple-framework/cache"
	"github.com/yekern/gin-simple-framework/config"
)

const (
	defaultMode         = "image"
	defaultType         = "digit"
	defaultLength       = 4
	defaultWidth        = 120
	defaultHeight       = 40
	defaultNoiseCount   = 0
	defaultLines        = "none"
	defaultBehaviorType = "slide"
	defaultTolerance    = 5
	defaultTTL          = 120 * time.Second
)

var (
	modes         = []string{"image", "behavior"}
	imageTypes    = []string{"digit", "char", "math", "audio"}
	lineOptions   = []string{"none", "hollow", "slime", "sine", "all"}
	behaviorTypes = []string{"slide", "drag", "click", "rotate"}
)

// Payload is the challenge data returned to the client.
type Payload struct {
	Mode       string `json:"mode"`                 // image | behavior
	Image      string `json:"image,omitempty"`      // image: base64 data URI (image or audio)
	Background string `json:"background,omitempty"` // behavior: main image base64 data URI
	Puzzle     string `json:"puzzle,omitempty"`     // behavior slide/drag: puzzle piece data URI
	Thumb      string `json:"thumb,omitempty"`      // behavior click/rotate: thumbnail data URI
}

// Captcha issues a one-time challenge (Generate) and consumes it atomically on
// Verify, so a correct answer cannot be replayed and concurrent attempts race
// on a single winner.
type Captcha interface {
	Generate(ctx context.Context) (id string, p Payload, err error)
	Verify(ctx context.Context, id string, answer string) bool
}

// Config describes captcha settings. Zero values fall back to the defaults
// documented in docs/captcha.md.
type Config struct {
	Mode         string        // CAPTCHA_MODE; default image
	Type         string        // CAPTCHA_TYPE; default digit
	Length       int           // CAPTCHA_LENGTH; default 4
	Width        int           // CAPTCHA_WIDTH; default 120
	Height       int           // CAPTCHA_HEIGHT; default 40
	NoiseCount   int           // CAPTCHA_NOISE_COUNT; default 0 (no noise characters)
	Lines        string        // CAPTCHA_LINES; default none
	BehaviorType string        // CAPTCHA_BEHAVIOR_TYPE; default slide
	Tolerance    int           // CAPTCHA_TOLERANCE; default 5
	TTL          time.Duration // CAPTCHA_TTL; default 120s
}

// DefaultConfig returns a Config with every default applied.
func DefaultConfig() Config {
	return Config{
		Mode:         defaultMode,
		Type:         defaultType,
		Length:       defaultLength,
		Width:        defaultWidth,
		Height:       defaultHeight,
		NoiseCount:   defaultNoiseCount,
		Lines:        defaultLines,
		BehaviorType: defaultBehaviorType,
		Tolerance:    defaultTolerance,
		TTL:          defaultTTL,
	}
}

// ConfigFromEnv reads CAPTCHA_* settings. Enum values are trimmed and
// lowercased; an empty value selects the default without an error, an unknown
// value is recorded in env.Err and falls back to the default. Typed values that
// are empty, unparseable, non-positive (negative for NoiseCount, where 0 means
// off) are recorded in env.Err and fall back to the default.
func ConfigFromEnv(env *config.Env) Config {
	cfg := DefaultConfig()

	cfg.Mode = envEnum(env, "CAPTCHA_MODE", defaultMode, modes)
	cfg.Type = envEnum(env, "CAPTCHA_TYPE", defaultType, imageTypes)
	cfg.Length = envPositiveInt(env, "CAPTCHA_LENGTH", defaultLength)
	cfg.Width = envPositiveInt(env, "CAPTCHA_WIDTH", defaultWidth)
	cfg.Height = envPositiveInt(env, "CAPTCHA_HEIGHT", defaultHeight)
	cfg.NoiseCount = envNonNegativeInt(env, "CAPTCHA_NOISE_COUNT", defaultNoiseCount)
	cfg.Lines = envEnum(env, "CAPTCHA_LINES", defaultLines, lineOptions)
	cfg.BehaviorType = envEnum(env, "CAPTCHA_BEHAVIOR_TYPE", defaultBehaviorType, behaviorTypes)
	cfg.Tolerance = envPositiveInt(env, "CAPTCHA_TOLERANCE", defaultTolerance)
	cfg.TTL = envPositiveDuration(env, "CAPTCHA_TTL", defaultTTL)

	return cfg
}

func envEnum(env *config.Env, key, fallback string, allowed []string) string {
	raw := strings.ToLower(strings.TrimSpace(env.String(key, "")))
	if raw == "" {
		return fallback
	}
	if !inList(raw, allowed) {
		env.AddError(key, "must be one of "+strings.Join(allowed, ", "))
		return fallback
	}
	return raw
}

func envPositiveInt(env *config.Env, key string, fallback int) int {
	value := env.Int(key, fallback)
	if value <= 0 {
		env.AddError(key, "must be positive")
		return fallback
	}
	return value
}

func envNonNegativeInt(env *config.Env, key string, fallback int) int {
	value := env.Int(key, fallback)
	if value < 0 {
		env.AddError(key, "must not be negative")
		return fallback
	}
	return value
}

func envPositiveDuration(env *config.Env, key string, fallback time.Duration) time.Duration {
	value := env.Duration(key, fallback)
	if value <= 0 {
		env.AddError(key, "must be positive")
		return fallback
	}
	return value
}

func inList(value string, allowed []string) bool {
	for _, item := range allowed {
		if value == item {
			return true
		}
	}
	return false
}

// New builds the configured mode: image (base64Captcha) or behavior
// (go-captcha slide/drag/click/rotate). A nil cache is rejected. Empty and
// zero fields take their defaults; unknown enum values and negative numbers
// return errors naming the field. All fields are validated regardless of
// the selected mode.
func New(cfg Config, c *cache.Cache) (Captcha, error) {
	if c == nil {
		return nil, errors.New("captcha: cache is required")
	}
	cfg, errs := normalizeConfig(cfg)
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	switch cfg.Mode {
	case "image":
		return newImage(cfg, c)
	case "behavior":
		return newBehavior(cfg, c)
	default:
		return nil, fmt.Errorf("captcha: Mode: must be one of %s", strings.Join(modes, ", "))
	}
}

func normalizeConfig(cfg Config) (Config, []error) {
	defaults := DefaultConfig()
	var errs []error
	add := func(field, reason string) {
		errs = append(errs, fmt.Errorf("captcha: %s: %s", field, reason))
	}

	cfg.Mode = normalizeEnum(cfg.Mode, defaultMode)
	if !inList(cfg.Mode, modes) {
		add("Mode", "must be one of "+strings.Join(modes, ", "))
	}
	cfg.Type = normalizeEnum(cfg.Type, defaultType)
	if !inList(cfg.Type, imageTypes) {
		add("Type", "must be one of "+strings.Join(imageTypes, ", "))
	}
	cfg.Lines = normalizeEnum(cfg.Lines, defaultLines)
	if !inList(cfg.Lines, lineOptions) {
		add("Lines", "must be one of "+strings.Join(lineOptions, ", "))
	}
	cfg.BehaviorType = normalizeEnum(cfg.BehaviorType, defaultBehaviorType)
	if !inList(cfg.BehaviorType, behaviorTypes) {
		add("BehaviorType", "must be one of "+strings.Join(behaviorTypes, ", "))
	}

	if cfg.Length == 0 {
		cfg.Length = defaults.Length
	} else if cfg.Length < 0 {
		add("Length", "must be positive")
	}
	if cfg.Width == 0 {
		cfg.Width = defaults.Width
	} else if cfg.Width < 0 {
		add("Width", "must be positive")
	}
	if cfg.Height == 0 {
		cfg.Height = defaults.Height
	} else if cfg.Height < 0 {
		add("Height", "must be positive")
	}
	if cfg.NoiseCount < 0 {
		add("NoiseCount", "must not be negative")
	}
	if cfg.Tolerance == 0 {
		cfg.Tolerance = defaults.Tolerance
	} else if cfg.Tolerance < 0 {
		add("Tolerance", "must be positive")
	}
	if cfg.TTL == 0 {
		cfg.TTL = defaults.TTL
	} else if cfg.TTL < 0 {
		add("TTL", "must be positive")
	}
	return cfg, errs
}

func normalizeEnum(value, fallback string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return fallback
	}
	return value
}
