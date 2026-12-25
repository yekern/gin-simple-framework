package apidoc

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"unicode"

	"github.com/yekern/gin-simple-framework/config"
)

const (
	defaultDocsPath = "/docs"
	defaultSpecPath = "/openapi.json"
	defaultUI       = "scalar"
	scalarUI        = "scalar"
	noneUI          = "none"
	// DefaultScalarJSURL is the pinned Scalar standalone bundle URL.
	DefaultScalarJSURL = "https://cdn.jsdelivr.net/npm/@scalar/api-reference@1.88.2/dist/browser/standalone.js"
)

// Config describes the runtime documentation endpoints. Zero values fall back
// to the defaults documented in docs/apidoc.md.
type Config struct {
	Path        string       // API_DOCS_PATH; default /docs
	SpecPath    string       // API_DOCS_SPEC_PATH; default /openapi.json
	UI          string       // API_DOCS_UI; scalar | none, default scalar
	ScalarJSURL string       // API_DOCS_SCALAR_JS_URL; default DefaultScalarJSURL
	Logger      *slog.Logger // code only; nil uses slog.Default()
}

// DefaultConfig returns a Config with every default applied.
func DefaultConfig() Config {
	return Config{
		Path:        defaultDocsPath,
		SpecPath:    defaultSpecPath,
		UI:          defaultUI,
		ScalarJSURL: DefaultScalarJSURL,
		Logger:      slog.Default(),
	}
}

// ConfigFromEnv reads API_DOCS_* settings. Empty values fall back to their
// defaults without error. Non-empty invalid values are recorded in env.Err
// and fall back to their defaults; all four keys are validated regardless of
// UI.
func ConfigFromEnv(env *config.Env) Config {
	cfg := DefaultConfig()

	pathSet := false
	if raw := env.String("API_DOCS_PATH", ""); raw != "" {
		if err := validateRoutePath(raw); err != nil {
			env.AddError("API_DOCS_PATH", err.Error())
		} else {
			cfg.Path = raw
			pathSet = true
		}
	}
	specSet := false
	if raw := env.String("API_DOCS_SPEC_PATH", ""); raw != "" {
		if err := validateRoutePath(raw); err != nil {
			env.AddError("API_DOCS_SPEC_PATH", err.Error())
		} else {
			cfg.SpecPath = raw
			specSet = true
		}
	}
	if cfg.Path == cfg.SpecPath {
		if pathSet || !specSet {
			env.AddError("API_DOCS_PATH", "must differ from API_DOCS_SPEC_PATH")
			cfg.Path = defaultDocsPath
		} else {
			env.AddError("API_DOCS_SPEC_PATH", "must differ from API_DOCS_PATH")
			cfg.SpecPath = defaultSpecPath
		}
	}

	if raw := strings.TrimSpace(env.String("API_DOCS_UI", "")); raw != "" {
		if raw != scalarUI && raw != noneUI {
			env.AddError("API_DOCS_UI", "must be scalar or none")
		} else {
			cfg.UI = raw
		}
	}

	if raw := env.String("API_DOCS_SCALAR_JS_URL", ""); raw != "" {
		if err := validateScalarJSURL(raw); err != nil {
			env.AddError("API_DOCS_SCALAR_JS_URL", err.Error())
		} else {
			cfg.ScalarJSURL = raw
		}
	}

	return cfg
}

// resolveConfig applies defaults and validates a directly constructed Config.
func resolveConfig(cfg Config) (Config, error) {
	if cfg.Path == "" {
		cfg.Path = defaultDocsPath
	}
	if cfg.SpecPath == "" {
		cfg.SpecPath = defaultSpecPath
	}
	if err := validateRoutePath(cfg.Path); err != nil {
		return cfg, fmt.Errorf("apidoc: Config.Path: %w", err)
	}
	if err := validateRoutePath(cfg.SpecPath); err != nil {
		return cfg, fmt.Errorf("apidoc: Config.SpecPath: %w", err)
	}
	if cfg.Path == cfg.SpecPath {
		return cfg, errors.New("apidoc: Config.Path must differ from Config.SpecPath")
	}

	cfg.UI = strings.TrimSpace(cfg.UI)
	if cfg.UI == "" {
		cfg.UI = defaultUI
	}
	if cfg.UI != scalarUI && cfg.UI != noneUI {
		return cfg, errors.New("apidoc: Config.UI: must be scalar or none")
	}

	if cfg.ScalarJSURL == "" {
		cfg.ScalarJSURL = DefaultScalarJSURL
	} else if err := validateScalarJSURL(cfg.ScalarJSURL); err != nil {
		return cfg, fmt.Errorf("apidoc: Config.ScalarJSURL: %w", err)
	}

	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return cfg, nil
}

func validateRoutePath(path string) error {
	if !strings.HasPrefix(path, "/") || containsWhitespace(path) {
		return errors.New("must start with / and contain no whitespace")
	}
	return nil
}

// docSpecPath derives the spec path for one multi-document entry from the
// configured base SpecPath: trim trailing slashes, strip a lowercase ".json"
// suffix, then append "/<slug>.json".
func docSpecPath(base, slug string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	base = strings.TrimSuffix(base, ".json")
	base = strings.TrimRight(base, "/")
	return base + "/" + slug + ".json"
}

func validateScalarJSURL(raw string) error {
	if raw == "" {
		return errors.New("must not be empty")
	}
	if containsWhitespace(raw) {
		return errors.New("must not contain whitespace")
	}
	if strings.Contains(raw, `\`) {
		return errors.New("must not contain backslash")
	}
	if strings.HasPrefix(raw, "/") {
		if strings.HasPrefix(raw, "//") {
			return errors.New("site path must not start with //")
		}
		return nil
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return errors.New("is not a valid URL")
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return errors.New("must be an http(s) URL or a site path")
	}
	if parsed.Host == "" {
		return errors.New("URL host must not be empty")
	}
	return nil
}

func containsWhitespace(s string) bool {
	return strings.IndexFunc(s, unicode.IsSpace) >= 0
}
