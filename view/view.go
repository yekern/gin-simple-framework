package view

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"net/http"

	"github.com/yekern/gin-simple-framework/web"
)

// ErrNotFound is returned when a view name does not exist.
var ErrNotFound = errors.New("view: template not found")

// Engine holds the compiled views. It is immutable after construction and
// safe for concurrent use.
type Engine struct {
	templates map[string]*template.Template
}

// New loads and compiles all templates under the configured root. Missing or
// unreadable roots, invalid names, syntax errors, missing template references,
// and duplicate view names fail here with errors naming the involved file or
// view.
func New(cfg Config) (*Engine, error) {
	fsys, root, err := openRoot(cfg)
	if err != nil {
		return nil, err
	}
	sources, err := scanSources(fsys)
	if err != nil {
		return nil, fmt.Errorf("view: load templates from %q: %w", root, err)
	}
	templates, err := compileAll(sources, cfg.Funcs)
	if err != nil {
		return nil, err
	}
	return &Engine{templates: templates}, nil
}

// Render executes the named view into a buffer and returns the HTML bytes.
// On failure it returns nil and an error naming the view; no partial HTML is
// returned.
func (e *Engine) Render(name string, data any) ([]byte, error) {
	tpl, err := e.lookup(name)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := tpl.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("view: render %q: %w", name, err)
	}
	return buf.Bytes(), nil
}

// Write renders the named view and writes it to c with HTTP 200 and
// Content-Type text/html; charset=utf-8. Nothing is written when rendering
// fails.
func (e *Engine) Write(c *web.Context, name string, data any) error {
	return e.WriteStatus(c, http.StatusOK, name, data)
}

// WriteStatus renders the named view and writes it to c with the given status
// and Content-Type text/html; charset=utf-8. Nothing is written when rendering
// fails.
func (e *Engine) WriteStatus(c *web.Context, status int, name string, data any) error {
	if c == nil || c.Context == nil {
		return errors.New("view: web context is required")
	}
	body, err := e.Render(name, data)
	if err != nil {
		return err
	}
	c.Data(status, "text/html; charset=utf-8", body)
	return nil
}

func (e *Engine) lookup(name string) (*template.Template, error) {
	if e == nil {
		return nil, fmt.Errorf("view: render %q: %w", name, ErrNotFound)
	}
	tpl, ok := e.templates[name]
	if !ok {
		return nil, fmt.Errorf("view: render %q: %w", name, ErrNotFound)
	}
	return tpl, nil
}

// Exists reports whether a view with the given dotted name exists.
func (e *Engine) Exists(name string) bool {
	if e == nil {
		return false
	}
	_, ok := e.templates[name]
	return ok
}
