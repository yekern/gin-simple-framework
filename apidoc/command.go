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
	format string
}

// Command returns the docs:generate command. It builds the engine, generates
// the OpenAPI document from route metadata, and writes JSON to stdout or to
// the file named by --out (creating parent directories as needed).
func Command(r *routing.Engine, opts Options) console.Command {
	return &docsGenerateCommand{engine: r, opts: opts, format: "json"}
}

func (c *docsGenerateCommand) Name() string { return "docs:generate" }

func (c *docsGenerateCommand) Description() string {
	return "Generate OpenAPI 3.0 JSON from route documentation metadata"
}

func (c *docsGenerateCommand) Flags(fs *flag.FlagSet) {
	fs.StringVar(&c.out, "out", "", "write OpenAPI document to file (default stdout)")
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
	doc, err := Generate(c.engine.Routes(), c.opts)
	if err != nil {
		return err
	}
	data, err := MarshalJSON(doc)
	if err != nil {
		return err
	}
	outPath := strings.TrimSpace(c.out)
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
