package scaffold

import (
	"bytes"
	"fmt"
	"go/format"
	"path"
	"text/template"
)

type makeTemplateData struct {
	Pkg             string
	Base            string
	Type            string
	Snake           string
	Table           string
	Command         string
	MigrationID     string
	ImportModel     string
	ImportRepo      string
	ImportService   string
	ImportFactories string
}

func renderMake(name string, data makeTemplateData) ([]byte, error) {
	raw, err := makeTemplateFS.ReadFile("_template/make/" + name)
	if err != nil {
		return nil, fmt.Errorf("读取模板 %s 失败: %w", name, err)
	}
	tpl, err := template.New(name).Parse(string(raw))
	if err != nil {
		return nil, fmt.Errorf("解析模板 %s 失败: %w", name, err)
	}
	var buf bytes.Buffer
	if err := tpl.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("渲染模板 %s 失败: %w", name, err)
	}
	formatted, err := format.Source(buf.Bytes())
	if err != nil {
		return nil, fmt.Errorf("格式化模板 %s 失败: %w", name, err)
	}
	return formatted, nil
}

func joinImport(module, root, subPath string) string {
	if subPath == "" {
		return module + "/" + root
	}
	return module + "/" + root + "/" + subPath
}

func importLine(alias, importPath string) string {
	if path.Base(importPath) == alias {
		return fmt.Sprintf("%q", importPath)
	}
	return fmt.Sprintf("%s %q", alias, importPath)
}
