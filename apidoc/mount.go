package apidoc

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"github.com/yekern/gin-simple-framework/routing"
)

// Mount validates cfg and registers hidden raw GET routes for the OpenAPI JSON
// spec and (when UI is "scalar") the Scalar page. Must be called before
// Build(); the spec is generated lazily on first request and cached.
func Mount(r *routing.Engine, cfg Config, opts Options) error {
	if r == nil {
		return errors.New("apidoc: nil routing engine")
	}
	resolved, err := resolveConfig(cfg)
	if err != nil {
		return err
	}
	logger := resolved.Logger
	if logger == nil {
		logger = slog.Default()
	}

	title := strings.TrimSpace(opts.Title)
	if title == "" {
		title = "API"
	}

	var page []byte
	if resolved.UI == scalarUI {
		page, err = ScalarHTML(resolved.SpecPath, resolved.ScalarJSURL, title)
		if err != nil {
			return err
		}
	}

	var once sync.Once
	var payload []byte
	var genErr error
	specHandler := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		once.Do(func() {
			doc, err := Generate(r.Routes(), opts)
			if err != nil {
				genErr = err
				return
			}
			payload, err = MarshalJSON(doc)
			if err != nil {
				genErr = err
			}
		})
		if genErr != nil {
			logger.With("component", "apidoc").Error("generate openapi document failed", "error", genErr.Error())
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("internal server error"))
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write(payload)
	})
	if err := mountRoute(r, resolved.SpecPath, specHandler); err != nil {
		return err
	}

	if resolved.UI == scalarUI {
		pageHandler := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(page)
		})
		if err := mountRoute(r, resolved.Path, pageHandler); err != nil {
			return err
		}
	}
	return nil
}

func mountRoute(r *routing.Engine, path string, handler http.Handler) error {
	route := r.Handle(http.MethodGet, path, handler)
	if route == nil {
		return errors.New("apidoc: register documentation route returned nil")
	}
	route.Hidden()
	return nil
}
