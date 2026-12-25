package apidoc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"strings"
)

// ScalarSource describes one API document listed on a multi-document Scalar
// page.
type ScalarSource struct {
	URL   string
	Title string
	Slug  string
}

var scalarPageTemplate = template.Must(template.New("scalar").Parse(`<!doctype html>
<html lang="en">
  <head>
    <meta charset="utf-8">
    <meta name="viewport" content="width=device-width, initial-scale=1">
    <title>{{.Title}}</title>
  </head>
  <body>
    <div id="app"></div>
    <script id="api-reference" data-url="{{.SpecURL}}"></script>
    <script src="{{.JSURL}}"></script>
  </body>
</html>
`))

var scalarSourcesPageTemplate = template.Must(template.New("scalar-sources").Parse(`<!doctype html>
<html lang="en">
  <head>
    <meta charset="utf-8">
    <meta name="viewport" content="width=device-width, initial-scale=1">
    <title>{{.Title}}</title>
  </head>
  <body>
    <div id="app"></div>
    <script id="api-reference" data-configuration="{{.Configuration}}"></script>
    <script src="{{.JSURL}}"></script>
  </body>
</html>
`))

// ScalarHTML renders a minimal page that mounts the Scalar API reference for
// specPath using scalarJSURL (self-hosted path or pinned CDN URL).
func ScalarHTML(specPath, scalarJSURL, title string) ([]byte, error) {
	specPath = strings.TrimSpace(specPath)
	if specPath == "" {
		specPath = defaultSpecPath
	}
	scalarJSURL = strings.TrimSpace(scalarJSURL)
	if scalarJSURL == "" {
		return nil, fmt.Errorf("apidoc: scalar JS URL is empty")
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = "API Documentation"
	}
	var buf bytes.Buffer
	if err := scalarPageTemplate.Execute(&buf, struct {
		Title   string
		SpecURL string
		JSURL   string
	}{Title: title, SpecURL: specPath, JSURL: scalarJSURL}); err != nil {
		return nil, fmt.Errorf("apidoc: render scalar page: %w", err)
	}
	return buf.Bytes(), nil
}

type scalarSourceConfig struct {
	URL   string `json:"url"`
	Title string `json:"title,omitempty"`
	Slug  string `json:"slug,omitempty"`
}

// ScalarSourcesHTML renders a minimal page that mounts the Scalar API reference
// with one source per document in declaration order (the first is Scalar's
// default document). Source values are JSON-encoded and escaped through
// html/template for the data-configuration attribute context.
func ScalarSourcesHTML(sources []ScalarSource, scalarJSURL, title string) ([]byte, error) {
	if len(sources) == 0 {
		return nil, fmt.Errorf("apidoc: ScalarSourcesHTML: sources must not be empty")
	}
	scalarJSURL = strings.TrimSpace(scalarJSURL)
	if scalarJSURL == "" {
		return nil, fmt.Errorf("apidoc: scalar JS URL is empty")
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = "API Documentation"
	}

	entries := make([]scalarSourceConfig, 0, len(sources))
	for i, src := range sources {
		u := strings.TrimSpace(src.URL)
		if u == "" {
			return nil, fmt.Errorf("apidoc: ScalarSourcesHTML: source[%d].URL is empty", i)
		}
		entries = append(entries, scalarSourceConfig{
			URL:   u,
			Title: strings.TrimSpace(src.Title),
			Slug:  strings.TrimSpace(src.Slug),
		})
	}
	configuration, err := json.Marshal(struct {
		Sources []scalarSourceConfig `json:"sources"`
	}{Sources: entries})
	if err != nil {
		return nil, fmt.Errorf("apidoc: marshal scalar configuration: %w", err)
	}

	var buf bytes.Buffer
	if err := scalarSourcesPageTemplate.Execute(&buf, struct {
		Title         string
		Configuration string
		JSURL         string
	}{Title: title, Configuration: string(configuration), JSURL: scalarJSURL}); err != nil {
		return nil, fmt.Errorf("apidoc: render scalar page: %w", err)
	}
	return buf.Bytes(), nil
}
