package view

import (
	"errors"
	"fmt"
	"html/template"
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

// Exists reports whether a view with the given dotted name exists.
func (e *Engine) Exists(name string) bool {
	if e == nil {
		return false
	}
	_, ok := e.templates[name]
	return ok
}
