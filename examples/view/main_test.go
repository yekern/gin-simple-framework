package main

import (
	"html/template"
	"strings"
	"testing"

	"github.com/yekern/gin-simple-framework/view"
)

func TestTemplatesRender(t *testing.T) {
	views, err := view.New(view.Config{
		FS:   templateFiles,
		Root: "templates",
		Funcs: template.FuncMap{
			"upper": strings.ToUpper,
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	out, err := views.Render("home", HomePage{
		Title:   "home",
		Message: "欢迎使用 view 示例",
		Items:   []string{"a", "b"},
	})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	got := string(out)
	for _, want := range []string{
		"<!doctype html>",
		"<title>home</title>",
		"<header><a href=\"/\">示例站点</a></header>",
		"<main>",
		"<h1>HOME</h1>",
		"<p>欢迎使用 view 示例</p>",
		"<li>a</li>",
		"<li>b</li>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("rendered home missing %q in %q", want, got)
		}
	}
}
