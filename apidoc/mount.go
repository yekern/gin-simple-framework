package apidoc

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"github.com/yekern/gin-simple-framework/routing"
)

// Mount validates cfg and registers hidden raw GET routes for the OpenAPI JSON
// spec(s) and (when UI is "scalar") the Scalar page. Single-document Options
// register one spec and a data-url page; multi-document Options (Docs non-empty)
// register one spec per Doc plus a data-configuration page switching sources.
// Must be called before Build(); each spec is generated lazily on first request
// and cached.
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

	if multiDocMode(opts) {
		return mountMultiDoc(r, resolved, logger, opts)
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

	specHandler := newSpecHandler(func() (*Document, error) {
		return Generate(r.Routes(), opts)
	}, logger, "")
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

// mountMultiDoc registers one hidden spec route per Doc and (when UI is
// scalar) one Scalar page listing every spec as a source. Validation and path
// conflict checks run before any route is registered.
func mountMultiDoc(r *routing.Engine, cfg Config, logger *slog.Logger, opts Options) error {
	docs, err := resolveDocs(opts)
	if err != nil {
		return err
	}

	specPaths := make([]string, len(docs))
	seen := make(map[string]string, len(docs))
	for i, doc := range docs {
		specPath := docSpecPath(cfg.SpecPath, doc.slug)
		if err := validateRoutePath(specPath); err != nil {
			return fmt.Errorf("apidoc: doc %q spec path: %w", doc.slug, err)
		}
		if specPath == cfg.Path {
			return fmt.Errorf("apidoc: doc %q spec path %q conflicts with Config.Path", doc.slug, specPath)
		}
		if prev, dup := seen[specPath]; dup {
			return fmt.Errorf("apidoc: doc %q spec path %q duplicates doc %q", doc.slug, specPath, prev)
		}
		seen[specPath] = doc.slug
		specPaths[i] = specPath
	}

	var page []byte
	if cfg.UI == scalarUI {
		sources := make([]ScalarSource, len(docs))
		for i, doc := range docs {
			sources[i] = ScalarSource{URL: specPaths[i], Title: doc.title, Slug: doc.slug}
		}
		page, err = ScalarSourcesHTML(sources, cfg.ScalarJSURL, "")
		if err != nil {
			return err
		}
	}

	for i, doc := range docs {
		d := doc
		handler := newSpecHandler(func() (*Document, error) {
			return d.generate(r.Routes())
		}, logger, d.slug)
		if err := mountRoute(r, specPaths[i], handler); err != nil {
			return err
		}
	}

	if cfg.UI == scalarUI {
		pageHandler := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(page)
		})
		if err := mountRoute(r, cfg.Path, pageHandler); err != nil {
			return err
		}
	}
	return nil
}

// newSpecHandler lazily generates and caches the marshaled OpenAPI document for
// one spec endpoint. A generation failure is isolated to that endpoint; the
// error log carries doc=<slug> when docSlug is non-empty.
func newSpecHandler(generate func() (*Document, error), logger *slog.Logger, docSlug string) http.Handler {
	var once sync.Once
	var payload []byte
	var genErr error
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		once.Do(func() {
			doc, err := generate()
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
			log := logger.With("component", "apidoc")
			if docSlug != "" {
				log = log.With("doc", docSlug)
			}
			log.Error("generate openapi document failed", "error", genErr.Error())
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("internal server error"))
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write(payload)
	})
}

func mountRoute(r *routing.Engine, path string, handler http.Handler) error {
	route := r.Handle(http.MethodGet, path, handler)
	if route == nil {
		return errors.New("apidoc: register documentation route returned nil")
	}
	route.Hidden()
	return nil
}
