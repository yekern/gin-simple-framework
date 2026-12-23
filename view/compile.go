package view

import (
	"fmt"
	"html/template"
	"io/fs"
	"os"
	"path"
	"strings"
	"text/template/parse"
)

type sourceFile struct {
	viewName string // dotted view name, e.g. users.index
	filePath string // path relative to the template root, "/" separated
	content  string
	refs     []string // static template references discovered from the parsed file
}

// openRoot returns the filesystem whose root is the template root and a
// display root used in error messages.
func openRoot(cfg Config) (fs.FS, string, error) {
	if cfg.FS != nil {
		root := cfg.Root
		if root == "" || root == "." {
			root = "."
		} else {
			root = path.Clean(root)
		}
		sub, err := fs.Sub(cfg.FS, root)
		if err != nil {
			return nil, "", fmt.Errorf("view: invalid template root %q: %w", cfg.Root, err)
		}
		info, err := fs.Stat(sub, ".")
		if err != nil {
			return nil, "", fmt.Errorf("view: template root %q: %w", cfg.Root, err)
		}
		if !info.IsDir() {
			return nil, "", fmt.Errorf("view: template root %q is not a directory", cfg.Root)
		}
		return sub, root, nil
	}
	root := cfg.Root
	if root == "" {
		root = defaultRoot
	}
	info, err := os.Stat(root)
	if err != nil {
		return nil, "", fmt.Errorf("view: template root %q: %w", root, err)
	}
	if !info.IsDir() {
		return nil, "", fmt.Errorf("view: template root %q is not a directory", root)
	}
	return os.DirFS(root), root, nil
}

// scanSources walks the template root and collects every .html file as a
// source file, rejecting file/directory names containing extra dots and
// duplicate view names.
func scanSources(fsys fs.FS) ([]sourceFile, error) {
	var files []sourceFile
	seen := make(map[string]string)
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == "." {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if strings.Contains(name, ".") {
				return fmt.Errorf("template directory %q must not contain '.'", p)
			}
			return nil
		}
		if !strings.HasSuffix(name, ".html") {
			return nil
		}
		base := strings.TrimSuffix(name, ".html")
		if base == "" || strings.Contains(base, ".") {
			return fmt.Errorf("template file %q: name must not contain '.' except the .html extension", p)
		}
		rel := strings.TrimSuffix(p, ".html")
		viewName := strings.ReplaceAll(rel, "/", ".")
		if prev, ok := seen[viewName]; ok {
			return fmt.Errorf("duplicate view %q from %q and %q", viewName, prev, p)
		}
		seen[viewName] = p
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return fmt.Errorf("read template %q: %w", p, err)
		}
		files = append(files, sourceFile{viewName: viewName, filePath: p, content: string(data)})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

// compileAll parses every source once to discover references and syntax
// errors, then compiles each view's private template set.
func compileAll(sources []sourceFile, funcs template.FuncMap) (map[string]*template.Template, error) {
	byName := make(map[string]int, len(sources))
	for i := range sources {
		byName[sources[i].viewName] = i
	}
	for i := range sources {
		tpl, err := newTemplate(sources[i].viewName, funcs).Parse(sources[i].content)
		if err != nil {
			return nil, fmt.Errorf("view: parse template %q (%s): %w", sources[i].viewName, sources[i].filePath, err)
		}
		sources[i].refs = collectRefs(tpl)
	}

	templates := make(map[string]*template.Template, len(sources))
	for i := range sources {
		tpl, err := compileView(sources, byName, i, funcs)
		if err != nil {
			return nil, err
		}
		templates[sources[i].viewName] = tpl
	}
	return templates, nil
}

// compileView builds a private template set for one view containing its
// referenced file closure. Referenced dependencies are parsed before the view
// itself so the view's {{define}} blocks override layout defaults.
func compileView(sources []sourceFile, byName map[string]int, root int, funcs template.FuncMap) (*template.Template, error) {
	rootName := sources[root].viewName
	visited := make(map[int]bool, len(sources))
	order := make([]int, 0, len(sources))
	var visit func(idx int)
	visit = func(idx int) {
		if visited[idx] {
			return
		}
		visited[idx] = true
		for _, ref := range sources[idx].refs {
			if dep, ok := byName[ref]; ok {
				visit(dep)
			}
		}
		order = append(order, idx)
	}
	visit(root)

	set := newTemplate("view:"+rootName, funcs)
	for _, idx := range order {
		src := &sources[idx]
		if _, err := set.New(src.viewName).Parse(src.content); err != nil {
			return nil, fmt.Errorf("view: compile view %q from %s: %w", rootName, src.filePath, err)
		}
	}

	defined := make(map[string]bool)
	for _, tpl := range set.Templates() {
		defined[tpl.Name()] = true
	}
	for _, idx := range order {
		src := &sources[idx]
		for _, ref := range src.refs {
			if !defined[ref] {
				return nil, fmt.Errorf("view: compile view %q: %s references missing template %q", rootName, src.filePath, ref)
			}
		}
	}

	view := set.Lookup(rootName)
	if view == nil {
		return nil, fmt.Errorf("view: compile view %q: template %s produced no definition", rootName, sources[root].filePath)
	}
	return view, nil
}

func newTemplate(name string, funcs template.FuncMap) *template.Template {
	tpl := template.New(name)
	if len(funcs) > 0 {
		tpl = tpl.Funcs(funcs)
	}
	return tpl
}

// collectRefs returns every static template reference in tpl (including
// references inside {{define}} blocks and {{block}} nodes).
func collectRefs(tpl *template.Template) []string {
	var refs []string
	seen := make(map[string]bool)
	for _, tmpl := range tpl.Templates() {
		if tmpl.Tree == nil || tmpl.Tree.Root == nil {
			continue
		}
		walkRefs(tmpl.Tree.Root, func(name string) {
			if name != "" && !seen[name] {
				seen[name] = true
				refs = append(refs, name)
			}
		})
	}
	return refs
}

func walkRefs(node parse.Node, visit func(string)) {
	switch n := node.(type) {
	case *parse.ListNode:
		if n == nil {
			return
		}
		for _, child := range n.Nodes {
			walkRefs(child, visit)
		}
	case *parse.TemplateNode:
		if n == nil {
			return
		}
		visit(n.Name)
	case *parse.IfNode:
		if n == nil {
			return
		}
		walkRefs(n.List, visit)
		walkRefs(n.ElseList, visit)
	case *parse.RangeNode:
		if n == nil {
			return
		}
		walkRefs(n.List, visit)
		walkRefs(n.ElseList, visit)
	case *parse.WithNode:
		if n == nil {
			return
		}
		walkRefs(n.List, visit)
		walkRefs(n.ElseList, visit)
	}
}
