// Package view provides an optional html/template view engine that loads
// templates recursively, maps files to dotted view names, and compiles each
// view independently with its referenced layout/partial closure.
package view

import (
	"html/template"
	"io/fs"

	"github.com/yekern/gin-simple-framework/config"
)

const defaultRoot = "resources/views"

// Config configures the view engine.
type Config struct {
	Root  string           // VIEW_PATH, default resources/views; FS prefix when FS is non-nil (may be empty)
	FS    fs.FS            // optional template filesystem (e.g. go:embed); nil uses os.DirFS(Root)
	Funcs template.FuncMap // optional functions registered before parsing
}

// ConfigFromEnv reads VIEW_PATH with the default resources/views. An
// explicitly set empty value is normalized to the default. FS and Funcs are
// never read from the environment.
func ConfigFromEnv(env *config.Env) Config {
	root := env.String("VIEW_PATH", defaultRoot)
	if root == "" {
		root = defaultRoot
	}
	return Config{Root: root}
}
