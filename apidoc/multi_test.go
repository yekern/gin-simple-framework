package apidoc

import (
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/yekern/gin-simple-framework/routing"
)

// generatedDoc is one generated document in a multi-document set.
type generatedDoc struct {
	slug  string
	title string
	doc   *Document
}

// generateDocs validates multi-document Options and generates every document in
// declaration order, mirroring the production Mount/Command generation paths.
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

func TestMultiDocOptions(t *testing.T) {
	t.Run("empty docs keeps single-document generation", func(t *testing.T) {
		routes := []routing.RouteInfo{
			{Methods: []string{"GET"}, Path: "/api/admin/users", Name: "users.index"},
			{Methods: []string{"GET"}, Path: "/api/app/profile", Name: "profile.show"},
		}
		doc, err := Generate(routes, Options{Title: "Single", IncludePrefixes: []string{"/api/admin"}})
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if doc.Info.Title != "Single" {
			t.Fatalf("Info.Title = %q", doc.Info.Title)
		}
		if _, ok := doc.Paths["/api/admin/users"]; !ok {
			t.Fatalf("paths = %v, want /api/admin/users", doc.Paths)
		}
		if _, ok := doc.Paths["/api/app/profile"]; ok {
			t.Fatalf("paths = %v, want only /api/admin/users", doc.Paths)
		}
	})

	t.Run("Generate rejects multi-document options", func(t *testing.T) {
		_, err := Generate(nil, Options{Docs: []Doc{{Slug: "admin"}}})
		if err == nil || !strings.Contains(err.Error(), "Options.Docs") || !strings.Contains(err.Error(), "single document") {
			t.Fatalf("Generate error = %v, want single-document error mentioning Options.Docs", err)
		}
	})

	t.Run("single-document fields conflict with docs", func(t *testing.T) {
		cases := []struct {
			name string
			opts Options
			want string
		}{
			{name: "title", opts: Options{Title: "API"}, want: "Options.Title"},
			{name: "version", opts: Options{Version: "1.0.0"}, want: "Options.Version"},
			{name: "description", opts: Options{Description: "desc"}, want: "Options.Description"},
			{name: "base url", opts: Options{BaseURL: "https://api.example.com"}, want: "Options.BaseURL"},
			{name: "include prefixes", opts: Options{IncludePrefixes: []string{"/api"}}, want: "Options.IncludePrefixes"},
			{name: "exclude prefixes", opts: Options{ExcludePrefixes: []string{"/internal"}}, want: "Options.ExcludePrefixes"},
			{name: "security schemes", opts: Options{SecuritySchemes: map[string]SecurityScheme{"bearer": {Type: "http", Scheme: "bearer"}}}, want: "Options.SecuritySchemes"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				tc.opts.Docs = []Doc{{Slug: "admin"}}
				if _, err := generateDocs(nil, tc.opts); err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "Options.Docs") {
					t.Fatalf("generateDocs error = %v, want %q with Options.Docs", err, tc.want)
				}
			})
		}
	})

	t.Run("empty slices and maps are allowed with docs", func(t *testing.T) {
		opts := Options{
			IncludePrefixes: []string{},
			ExcludePrefixes: []string{},
			SecuritySchemes: map[string]SecurityScheme{},
			Docs:            []Doc{{Slug: "admin"}},
		}
		if _, err := generateDocs(nil, opts); err != nil {
			t.Fatalf("generateDocs: %v", err)
		}
	})

	t.Run("slug validation", func(t *testing.T) {
		invalid := []struct {
			name string
			slug string
			want string
		}{
			{name: "empty", slug: "", want: "required"},
			{name: "uppercase", slug: "Admin", want: "must start with a lowercase letter"},
			{name: "digit start", slug: "1admin", want: "must start with a lowercase letter"},
			{name: "numeric only", slug: "2", want: "must start with a lowercase letter"},
			{name: "trailing hyphen", slug: "admin-", want: "must start with a lowercase letter"},
			{name: "leading hyphen", slug: "-admin", want: "must start with a lowercase letter"},
			{name: "double hyphen", slug: "ad--min", want: "must start with a lowercase letter"},
			{name: "underscore", slug: "ad_min", want: "must start with a lowercase letter"},
			{name: "space", slug: "ad min", want: "must start with a lowercase letter"},
			{name: "dot", slug: "admin.json", want: "must start with a lowercase letter"},
		}
		for _, tc := range invalid {
			t.Run("invalid "+tc.name, func(t *testing.T) {
				_, err := generateDocs(nil, Options{Docs: []Doc{{Slug: tc.slug}}})
				if err == nil || !strings.Contains(err.Error(), "Doc[0].Slug") || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("generateDocs error = %v, want Doc[0].Slug %q", err, tc.want)
				}
			})
		}
		for _, slug := range []string{"admin", "admin-2", "app-v1", "a", "a1-b2-c3"} {
			t.Run("valid "+slug, func(t *testing.T) {
				out, err := generateDocs(nil, Options{Docs: []Doc{{Slug: slug}}})
				if err != nil {
					t.Fatalf("generateDocs(%q): %v", slug, err)
				}
				if len(out) != 1 || out[0].slug != slug {
					t.Fatalf("out = %+v", out)
				}
			})
		}
	})

	t.Run("duplicate slugs are rejected", func(t *testing.T) {
		_, err := generateDocs(nil, Options{Docs: []Doc{{Slug: "admin"}, {Slug: "admin"}}})
		if err == nil || !strings.Contains(err.Error(), `duplicate doc slug "admin"`) || !strings.Contains(err.Error(), "Doc[0]") || !strings.Contains(err.Error(), "Doc[1]") {
			t.Fatalf("generateDocs error = %v", err)
		}
	})

	t.Run("title defaults to slug and version defaults to dev", func(t *testing.T) {
		opts := Options{Docs: []Doc{
			{Slug: "app", Title: "  "},
			{Slug: "admin", Title: "  Admin API  ", Version: "2.1.0"},
		}}
		out, err := generateDocs(nil, opts)
		if err != nil {
			t.Fatalf("generateDocs: %v", err)
		}
		if len(out) != 2 {
			t.Fatalf("len(out) = %d", len(out))
		}
		if out[0].title != "app" || out[0].doc.Info.Title != "app" || out[0].doc.Info.Version != "dev" {
			t.Fatalf("app doc = title %q, info %+v", out[0].title, out[0].doc.Info)
		}
		if out[1].title != "Admin API" || out[1].doc.Info.Title != "Admin API" || out[1].doc.Info.Version != "2.1.0" {
			t.Fatalf("admin doc = title %q, info %+v", out[1].title, out[1].doc.Info)
		}
	})

	t.Run("a single doc still uses multi-document mode", func(t *testing.T) {
		out, err := generateDocs(nil, Options{Docs: []Doc{{Slug: "only"}}})
		if err != nil {
			t.Fatalf("generateDocs: %v", err)
		}
		if len(out) != 1 || out[0].slug != "only" || out[0].title != "only" {
			t.Fatalf("out = %+v", out)
		}
	})
}

func TestMultiDocGenerate(t *testing.T) {
	type adminRequest struct {
		Name string `json:"name" binding:"required" doc:"用户名"`
	}
	type itemResponse struct {
		ID int `json:"id" example:"1"`
	}
	routes := []routing.RouteInfo{
		{
			Methods: []string{"GET"},
			Path:    "/api/admin/users",
			Name:    "users.index",
			Docs:    routing.RouteDocs{Tags: []string{"admin-users"}, Response: &routing.RouteResponseDoc{Body: itemResponse{}}, Security: "bearer"},
		},
		{
			Methods: []string{"POST"},
			Path:    "/api/admin/users",
			Name:    "users.store",
			Docs:    routing.RouteDocs{Tags: []string{"admin-users"}, Request: adminRequest{}},
		},
		{
			Methods: []string{"GET"},
			Path:    "/api/app/profile",
			Name:    "profile.show",
			Docs:    routing.RouteDocs{Tags: []string{"app"}},
		},
		{
			Methods: []string{"GET"},
			Path:    "/api/shared/health",
			Name:    "shared.health",
			Docs:    routing.RouteDocs{Tags: []string{"shared"}},
		},
		{
			Methods: []string{"GET"},
			Path:    "/api/shared/info",
			Name:    "shared.info",
			Docs:    routing.RouteDocs{Tags: []string{"shared"}},
		},
	}
	opts := Options{Docs: []Doc{
		{
			Slug:            "admin",
			Title:           "管理后台 API",
			Version:         "2.0.0",
			Description:     " 后台接口 ",
			BaseURL:         " https://admin.example.com/ ",
			IncludePrefixes: []string{"/api/admin", "/api/shared"},
			SecuritySchemes: map[string]SecurityScheme{
				"bearer": {Type: "http", Scheme: "bearer", BearerFormat: "JWT"},
			},
		},
		{
			Slug:            "app",
			IncludePrefixes: []string{"/api/app", "/api/shared"},
		},
		{
			Slug:            "empty",
			IncludePrefixes: []string{"/api/none"},
		},
	}}
	out, err := generateDocs(routes, opts)
	if err != nil {
		t.Fatalf("generateDocs: %v", err)
	}
	if len(out) != 3 {
		t.Fatalf("len(out) = %d, want 3", len(out))
	}
	pathKeys := func(doc *Document) []string {
		keys := make([]string, 0, len(doc.Paths))
		for path := range doc.Paths {
			keys = append(keys, path)
		}
		sort.Strings(keys)
		return keys
	}

	admin := out[0]
	if admin.slug != "admin" || admin.title != "管理后台 API" {
		t.Fatalf("admin identity = slug %q, title %q", admin.slug, admin.title)
	}
	if admin.doc.Info.Title != "管理后台 API" || admin.doc.Info.Version != "2.0.0" || admin.doc.Info.Description != "后台接口" {
		t.Fatalf("admin info = %+v", admin.doc.Info)
	}
	if len(admin.doc.Servers) != 1 || admin.doc.Servers[0].URL != "https://admin.example.com" {
		t.Fatalf("admin servers = %+v", admin.doc.Servers)
	}
	wantAdminPaths := []string{"/api/admin/users", "/api/shared/health", "/api/shared/info"}
	if got := pathKeys(admin.doc); !reflect.DeepEqual(got, wantAdminPaths) {
		t.Fatalf("admin paths = %v, want %v", got, wantAdminPaths)
	}
	if _, ok := admin.doc.Paths["/api/app/profile"]; ok {
		t.Fatalf("admin paths = %v, must not include app-only route", admin.doc.Paths)
	}

	app := out[1]
	if app.slug != "app" || app.title != "app" || app.doc.Info.Title != "app" || app.doc.Info.Version != "dev" {
		t.Fatalf("app identity/info = slug %q, title %q, info %+v", app.slug, app.title, app.doc.Info)
	}
	if len(app.doc.Servers) != 0 {
		t.Fatalf("app servers = %+v, want none", app.doc.Servers)
	}
	wantAppPaths := []string{"/api/app/profile", "/api/shared/health", "/api/shared/info"}
	if got := pathKeys(app.doc); !reflect.DeepEqual(got, wantAppPaths) {
		t.Fatalf("app paths = %v, want %v", got, wantAppPaths)
	}
	if _, ok := app.doc.Paths["/api/admin/users"]; ok {
		t.Fatalf("app paths = %v, must not include admin-only route", app.doc.Paths)
	}

	// Overlapping routes keep the same operationId in each independent document.
	if got := mustOperation(t, admin.doc, "/api/shared/health", "get").OperationID; got != "shared.health" {
		t.Fatalf("admin shared operationId = %q", got)
	}
	if got := mustOperation(t, app.doc, "/api/shared/health", "get").OperationID; got != "shared.health" {
		t.Fatalf("app shared operationId = %q", got)
	}

	if !reflect.DeepEqual(admin.doc.Tags, []Tag{{Name: "admin-users"}, {Name: "shared"}}) {
		t.Fatalf("admin tags = %+v", admin.doc.Tags)
	}
	if !reflect.DeepEqual(app.doc.Tags, []Tag{{Name: "app"}, {Name: "shared"}}) {
		t.Fatalf("app tags = %+v", app.doc.Tags)
	}

	if admin.doc.Components == nil || len(admin.doc.Components.SecuritySchemes) != 1 || admin.doc.Components.SecuritySchemes["bearer"].Type != "http" {
		t.Fatalf("admin security schemes = %+v", admin.doc.Components)
	}
	if app.doc.Components != nil && len(app.doc.Components.SecuritySchemes) != 0 {
		t.Fatalf("app security schemes = %+v, want none", app.doc.Components.SecuritySchemes)
	}

	empty := out[2]
	if empty.slug != "empty" || empty.title != "empty" || empty.doc.Info.Title != "empty" {
		t.Fatalf("empty identity = slug %q, title %q, info %+v", empty.slug, empty.title, empty.doc.Info)
	}
	if len(empty.doc.Paths) != 0 {
		t.Fatalf("empty paths = %v, want none", empty.doc.Paths)
	}
	if empty.doc.Components == nil {
		t.Fatal("empty doc components are nil")
	}
	if _, ok := empty.doc.Components.Schemas["ErrorEnvelope"]; !ok {
		t.Fatalf("empty doc missing ErrorEnvelope: %#v", empty.doc.Components.Schemas)
	}

	t.Run("security schemes are per document", func(t *testing.T) {
		secured := []routing.RouteInfo{{Methods: []string{"GET"}, Path: "/api/admin/users", Docs: routing.RouteDocs{Security: "bearer"}}}
		opts := Options{Docs: []Doc{
			{Slug: "admin", IncludePrefixes: []string{"/api/admin"}, SecuritySchemes: map[string]SecurityScheme{"bearer": {Type: "http", Scheme: "bearer"}}},
			{Slug: "app", IncludePrefixes: []string{"/api/admin"}},
		}}
		_, err := generateDocs(secured, opts)
		if err == nil || !strings.Contains(err.Error(), `doc "app"`) || !strings.Contains(err.Error(), "unknown security scheme") {
			t.Fatalf("generateDocs error = %v, want app document security error", err)
		}
	})

	t.Run("duplicate operation ids are scoped to one document", func(t *testing.T) {
		dupRoutes := []routing.RouteInfo{
			{Methods: []string{"GET"}, Path: "/api/admin/a", Name: "dup"},
			{Methods: []string{"GET"}, Path: "/api/admin/b", Name: "dup"},
			{Methods: []string{"GET"}, Path: "/api/app/a", Name: "dup"},
		}
		out, err := generateDocs(dupRoutes, Options{Docs: []Doc{
			{Slug: "admin", IncludePrefixes: []string{"/api/admin/a"}},
			{Slug: "app", IncludePrefixes: []string{"/api/app"}},
		}})
		if err != nil {
			t.Fatalf("generateDocs: %v", err)
		}
		if len(out) != 2 {
			t.Fatalf("len(out) = %d", len(out))
		}
		if got := mustOperation(t, out[0].doc, "/api/admin/a", "get").OperationID; got != "dup" {
			t.Fatalf("admin operationId = %q", got)
		}
		if got := mustOperation(t, out[1].doc, "/api/app/a", "get").OperationID; got != "dup" {
			t.Fatalf("app operationId = %q", got)
		}

		_, err = generateDocs(dupRoutes, Options{Docs: []Doc{
			{Slug: "admin", IncludePrefixes: []string{"/api/admin"}},
			{Slug: "app", IncludePrefixes: []string{"/api/app"}},
		}})
		if err == nil || !strings.Contains(err.Error(), `doc "admin"`) || !strings.Contains(err.Error(), "duplicate operationId") {
			t.Fatalf("generateDocs error = %v, want admin duplicate operationId error", err)
		}
	})

	t.Run("invalid per-document filters report the doc slug", func(t *testing.T) {
		_, err := generateDocs(nil, Options{Docs: []Doc{{Slug: "admin", IncludePrefixes: []string{"/api/:id"}}}})
		if err == nil || !strings.Contains(err.Error(), `doc "admin"`) || !strings.Contains(err.Error(), "IncludePrefixes") {
			t.Fatalf("generateDocs error = %v, want admin IncludePrefixes error", err)
		}
	})
}
