package apidoc

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/yekern/gin-simple-framework/console"
	"github.com/yekern/gin-simple-framework/routing"
)

type docsGenerateCommand struct {
	engine *routing.Engine
	opts   Options
	out    string
	doc    string
	format string
}

// Command returns the docs:generate command. It builds the engine, generates
// the OpenAPI document(s) from route metadata, and writes JSON to stdout or to
// files. In multi-document mode (Options.Docs non-empty), --doc selects one
// document for stdout/--out file; otherwise --out is a directory receiving
// <slug>.json per document.
func Command(r *routing.Engine, opts Options) console.Command {
	return &docsGenerateCommand{engine: r, opts: opts, format: "json"}
}

func (c *docsGenerateCommand) Name() string { return "docs:generate" }

func (c *docsGenerateCommand) Description() string {
	return "Generate OpenAPI 3.0 JSON from route documentation metadata"
}

func (c *docsGenerateCommand) Flags(fs *flag.FlagSet) {
	fs.StringVar(&c.out, "out", "", "write OpenAPI document to file; in multi-document mode without --doc, write <slug>.json files into this directory (default stdout)")
	fs.StringVar(&c.doc, "doc", "", "document slug to generate in multi-document mode")
	fs.StringVar(&c.format, "format", "json", "output format (json)")
}

func (c *docsGenerateCommand) Run(_ context.Context, cmd *console.Context) error {
	if c.engine == nil {
		return errors.New("docs:generate: nil engine")
	}
	if err := c.engine.Build(); err != nil {
		return err
	}
	if strings.ToLower(strings.TrimSpace(c.format)) != "json" {
		return fmt.Errorf("docs:generate: unsupported format %q (only json is supported)", c.format)
	}

	routes := c.engine.Routes()
	outPath := strings.TrimSpace(c.out)
	docSlug := strings.TrimSpace(c.doc)

	if !multiDocMode(c.opts) {
		if docSlug != "" {
			return errors.New("docs:generate: --doc is only supported with multi-document Options.Docs")
		}
		doc, err := Generate(routes, c.opts)
		if err != nil {
			return err
		}
		data, err := MarshalJSON(doc)
		if err != nil {
			return err
		}
		return writeGenerateOutput(cmd, outPath, data)
	}

	docs, err := resolveDocs(c.opts)
	if err != nil {
		return err
	}

	if docSlug != "" {
		d, ok := resolvedDocBySlug(docs, docSlug)
		if !ok {
			return fmt.Errorf("docs:generate: unknown document slug %q", docSlug)
		}
		data, err := generateDocJSON(d, routes)
		if err != nil {
			return err
		}
		return writeGenerateOutput(cmd, outPath, data)
	}

	if outPath == "" {
		return errors.New("docs:generate: multi-document mode requires --out <dir> or --doc <slug>")
	}

	type outputFile struct {
		name string
		data []byte
	}
	files := make([]outputFile, 0, len(docs))
	for _, d := range docs {
		data, err := generateDocJSON(d, routes)
		if err != nil {
			return err
		}
		files = append(files, outputFile{name: d.slug + ".json", data: data})
	}
	if err := os.MkdirAll(outPath, 0o755); err != nil {
		return fmt.Errorf("docs:generate: create output dir: %w", err)
	}
	for _, f := range files {
		target := filepath.Join(outPath, f.name)
		if err := os.WriteFile(target, f.data, 0o644); err != nil {
			return fmt.Errorf("docs:generate: write %s: %w", target, err)
		}
	}
	return nil
}

func resolvedDocBySlug(docs []resolvedDoc, slug string) (resolvedDoc, bool) {
	for _, d := range docs {
		if d.slug == slug {
			return d, true
		}
	}
	return resolvedDoc{}, false
}

func generateDocJSON(d resolvedDoc, routes []routing.RouteInfo) ([]byte, error) {
	doc, err := d.generate(routes)
	if err != nil {
		return nil, docError{slug: d.slug, err: err}
	}
	data, err := MarshalJSON(doc)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func writeGenerateOutput(cmd *console.Context, outPath string, data []byte) error {
	if outPath == "" {
		if _, err := cmd.Stdout().Write(data); err != nil {
			return fmt.Errorf("docs:generate: write output: %w", err)
		}
		return nil
	}
	dir := filepath.Dir(outPath)
	if dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("docs:generate: create output dir: %w", err)
		}
	}
	if err := os.WriteFile(outPath, data, 0o644); err != nil {
		return fmt.Errorf("docs:generate: write %s: %w", outPath, err)
	}
	return nil
}
