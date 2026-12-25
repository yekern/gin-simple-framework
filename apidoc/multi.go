package apidoc

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/yekern/gin-simple-framework/apidoc/internal/openapi"
	"github.com/yekern/gin-simple-framework/routing"
)

// Doc defines one OpenAPI document in multi-document mode. Every document is
// generated from the same route table using its own filters, info and security
// schemes.
type Doc struct {
	Slug            string
	Title           string
	Version         string
	Description     string
	BaseURL         string
	IncludePrefixes []string
	ExcludePrefixes []string
	SecuritySchemes map[string]SecurityScheme
}

// docSlugPattern keeps slugs safe for route segments, file names, Scalar
// source keys and CLI --doc values. Requiring a leading letter also prevents
// integer-like slugs from being reordered as JavaScript object keys by Scalar.
var docSlugPattern = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)

// resolvedDoc is one validated multi-document definition ready for generation.
type resolvedDoc struct {
	slug  string
	title string
	opts  openapi.Options
}

// generatedDoc is one generated document in a multi-document set.
type generatedDoc struct {
	slug  string
	title string
	doc   *Document
}

// multiDocMode reports whether opts selects multi-document mode. A Docs slice
// with a single entry still selects multi-document mode.
func multiDocMode(opts Options) bool {
	return len(opts.Docs) > 0
}

// resolveDocs validates multi-document Options and returns one resolved
// definition per Doc in declaration order.
func resolveDocs(opts Options) ([]resolvedDoc, error) {
	if len(opts.Docs) == 0 {
		return nil, errors.New("apidoc: Options.Docs is empty")
	}
	if err := validateSingleDocFieldsEmpty(opts); err != nil {
		return nil, err
	}

	seen := make(map[string]int, len(opts.Docs))
	resolved := make([]resolvedDoc, 0, len(opts.Docs))
	for i, doc := range opts.Docs {
		slug := doc.Slug
		if slug == "" {
			return nil, fmt.Errorf("apidoc: Doc[%d].Slug is required", i)
		}
		if !docSlugPattern.MatchString(slug) {
			return nil, fmt.Errorf("apidoc: Doc[%d].Slug %q must start with a lowercase letter and contain only lowercase letters, digits, and single hyphens", i, slug)
		}
		if first, dup := seen[slug]; dup {
			return nil, fmt.Errorf("apidoc: duplicate doc slug %q (Doc[%d] and Doc[%d])", slug, first, i)
		}
		seen[slug] = i

		title := strings.TrimSpace(doc.Title)
		if title == "" {
			title = slug
		}
		resolved = append(resolved, resolvedDoc{
			slug:  slug,
			title: title,
			opts: openapi.Options{
				Title:           title,
				Version:         doc.Version,
				Description:     doc.Description,
				BaseURL:         doc.BaseURL,
				IncludePrefixes: doc.IncludePrefixes,
				ExcludePrefixes: doc.ExcludePrefixes,
				SecuritySchemes: doc.SecuritySchemes,
			},
		})
	}
	return resolved, nil
}

// validateSingleDocFieldsEmpty rejects single-document fields combined with
// Options.Docs so there is no implicit top-level fallback.
func validateSingleDocFieldsEmpty(opts Options) error {
	fields := []struct {
		name string
		set  bool
	}{
		{"Title", opts.Title != ""},
		{"Version", opts.Version != ""},
		{"Description", opts.Description != ""},
		{"BaseURL", opts.BaseURL != ""},
		{"IncludePrefixes", len(opts.IncludePrefixes) > 0},
		{"ExcludePrefixes", len(opts.ExcludePrefixes) > 0},
		{"SecuritySchemes", len(opts.SecuritySchemes) > 0},
	}
	for _, f := range fields {
		if f.set {
			return fmt.Errorf("apidoc: Options.%s must be empty when Options.Docs is set; configure it on each Doc", f.name)
		}
	}
	return nil
}

// generateDocs validates multi-document Options and generates every document
// in declaration order.
func generateDocs(routes []routing.RouteInfo, opts Options) ([]generatedDoc, error) {
	docs, err := resolveDocs(opts)
	if err != nil {
		return nil, err
	}
	out := make([]generatedDoc, 0, len(docs))
	for _, d := range docs {
		doc, err := d.generate(routes)
		if err != nil {
			return nil, docError{slug: d.slug, err: err}
		}
		out = append(out, generatedDoc{slug: d.slug, title: d.title, doc: doc})
	}
	return out, nil
}

// docError wraps a per-document generation failure with the doc slug while
// avoiding a duplicated "apidoc:" prefix from the generator error.
type docError struct {
	slug string
	err  error
}

func (e docError) Error() string {
	return fmt.Sprintf("apidoc: doc %q: %s", e.slug, strings.TrimPrefix(e.err.Error(), "apidoc: "))
}

func (e docError) Unwrap() error { return e.err }

// generate builds the OpenAPI document for this resolved multi-document entry.
func (d resolvedDoc) generate(routes []routing.RouteInfo) (*Document, error) {
	return openapi.Generate(routes, d.opts)
}

func (o Options) toOpenAPI() openapi.Options {
	return openapi.Options{
		Title:           o.Title,
		Version:         o.Version,
		Description:     o.Description,
		BaseURL:         o.BaseURL,
		IncludePrefixes: o.IncludePrefixes,
		ExcludePrefixes: o.ExcludePrefixes,
		SecuritySchemes: o.SecuritySchemes,
	}
}
