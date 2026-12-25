package apidoc

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/routing"
)

func asMap(t *testing.T, value any) map[string]any {
	t.Helper()
	m, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("value is %T (%#v), want map[string]any", value, value)
	}
	return m
}

func mustOperation(t *testing.T, doc *Document, path, method string) *Operation {
	t.Helper()
	ops, ok := doc.Paths[path]
	if !ok {
		t.Fatalf("path %q missing from %#v", path, doc.Paths)
	}
	op, ok := ops[method]
	if !ok {
		t.Fatalf("method %q missing for %q: %#v", method, path, ops)
	}
	return op
}

func TestGenerate(t *testing.T) {
	t.Run("empty routes produce a valid document", func(t *testing.T) {
		doc, err := Generate(nil, Options{})
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if doc.OpenAPI != "3.0.3" {
			t.Fatalf("OpenAPI = %q", doc.OpenAPI)
		}
		if doc.Info.Title != "API" || doc.Info.Version != "dev" || doc.Info.Description != "" {
			t.Fatalf("Info = %+v", doc.Info)
		}
		if len(doc.Paths) != 0 || len(doc.Tags) != 0 || len(doc.Servers) != 0 {
			t.Fatalf("empty doc has content: paths=%v tags=%v servers=%v", doc.Paths, doc.Tags, doc.Servers)
		}
		if doc.Components == nil {
			t.Fatal("Components is nil")
		}
		envelope, ok := doc.Components.Schemas["ErrorEnvelope"]
		if !ok {
			t.Fatalf("ErrorEnvelope missing: %#v", doc.Components.Schemas)
		}
		env := asMap(t, envelope)
		props := asMap(t, env["properties"])
		if got := asMap(t, props["code"]); got["type"] != "integer" || got["description"] != "业务错误码，非 0" {
			t.Fatalf("code schema = %#v", got)
		}
		if got := asMap(t, props["msg"]); got["type"] != "string" {
			t.Fatalf("msg schema = %#v", got)
		}
		if got := asMap(t, props["data"]); got["nullable"] != true || got["description"] != "恒为 null" {
			t.Fatalf("data schema = %#v", got)
		}
		if !reflect.DeepEqual(env["required"], []string{"code", "msg", "data"}) {
			t.Fatalf("required = %#v", env["required"])
		}

		raw, err := MarshalJSON(doc)
		if err != nil {
			t.Fatalf("MarshalJSON: %v", err)
		}
		if !strings.HasSuffix(string(raw), "\n") {
			t.Fatal("marshal output has no trailing newline")
		}
		var decoded map[string]any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("marshal output invalid JSON: %v", err)
		}
		if decoded["openapi"] != "3.0.3" {
			t.Fatalf("decoded openapi = %v", decoded["openapi"])
		}
		if _, err := MarshalJSON(nil); err == nil {
			t.Fatal("MarshalJSON(nil) should error")
		}
	})

	t.Run("options defaults and base URL trimming", func(t *testing.T) {
		doc, err := Generate(nil, Options{
			Title:       "  Demo API  ",
			Version:     "  ",
			Description: "  description  ",
			BaseURL:     " https://api.example.com/ ",
		})
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if doc.Info.Title != "Demo API" || doc.Info.Version != "dev" || doc.Info.Description != "description" {
			t.Fatalf("Info = %+v", doc.Info)
		}
		if len(doc.Servers) != 1 || doc.Servers[0].URL != "https://api.example.com" {
			t.Fatalf("Servers = %+v", doc.Servers)
		}
	})

	t.Run("operation with query request response errors and security", func(t *testing.T) {
		type listQuery struct {
			Page int    `query:"page" binding:"min=1" doc:"页码" example:"1"`
			Q    string `query:"q" binding:"required,max=10"`
		}
		type createRequest struct {
			Name string `json:"name" binding:"required,min=2" doc:"用户名"`
		}
		type userResponse struct {
			ID        uint64    `json:"id" example:"1"`
			CreatedAt time.Time `json:"created_at"`
		}
		routes := []routing.RouteInfo{{
			Methods: []string{"GET"},
			Path:    "/api/v1/users/:id",
			Name:    "users.show",
			Docs: routing.RouteDocs{
				Summary:     "get user",
				Description: "returns one user",
				Tags:        []string{" users ", "", "users", "orders"},
				Deprecated:  true,
				Query:       listQuery{},
				Request:     createRequest{},
				Response:    &routing.RouteResponseDoc{Description: " 用户详情 ", Body: userResponse{}},
				ErrorCodes: []routing.RouteErrorDoc{
					{Code: 42200, Description: " 参数校验失败 "},
					{Code: 40400, Description: "  "},
				},
				Security: "bearer",
			},
		}}
		opts := Options{
			Title:   "Demo",
			Version: "1.0.0",
			SecuritySchemes: map[string]SecurityScheme{
				"bearer": {Type: "http", Scheme: "bearer", BearerFormat: "JWT", Description: "JWT token"},
				"unused": {Type: "apiKey", In: "header", Name: "X-Unused"},
			},
		}
		doc, err := Generate(routes, opts)
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		op := mustOperation(t, doc, "/api/v1/users/{id}", "get")
		if op.OperationID != "users.show" || op.Summary != "get user" || op.Description != "returns one user" {
			t.Fatalf("op identity = %+v", op)
		}
		if !op.Deprecated {
			t.Fatal("op not deprecated")
		}
		if !reflect.DeepEqual(op.Tags, []string{"users", "orders"}) {
			t.Fatalf("tags = %v", op.Tags)
		}
		if !reflect.DeepEqual(doc.Tags, []Tag{{Name: "orders"}, {Name: "users"}}) {
			t.Fatalf("document tags = %+v", doc.Tags)
		}

		if len(op.Parameters) != 3 {
			t.Fatalf("parameters = %+v", op.Parameters)
		}
		pathParam := op.Parameters[0]
		if pathParam.Name != "id" || pathParam.In != "path" || !pathParam.Required ||
			!reflect.DeepEqual(pathParam.Schema, map[string]any{"type": "string"}) {
			t.Fatalf("path param = %+v", pathParam)
		}
		page := op.Parameters[1]
		if page.Name != "page" || page.In != "query" || page.Required || page.Description != "页码" {
			t.Fatalf("page param = %+v", page)
		}
		wantPage := map[string]any{
			"type": "integer", "format": "int64", "minimum": float64(1),
			"description": "页码", "example": int64(1),
		}
		if !reflect.DeepEqual(page.Schema, wantPage) {
			t.Fatalf("page schema = %#v, want %#v", page.Schema, wantPage)
		}
		q := op.Parameters[2]
		if q.Name != "q" || q.In != "query" || !q.Required {
			t.Fatalf("q param = %+v", q)
		}
		if schema := asMap(t, q.Schema); schema["maxLength"] != 10 {
			t.Fatalf("q schema = %#v", schema)
		}

		if op.RequestBody == nil || !op.RequestBody.Required {
			t.Fatalf("requestBody = %+v", op.RequestBody)
		}
		reqSchema := op.RequestBody.Content["application/json"].Schema
		if !reflect.DeepEqual(reqSchema, map[string]any{"$ref": "#/components/schemas/createRequest"}) {
			t.Fatalf("request schema = %#v", reqSchema)
		}

		resp, ok := op.Responses["200"]
		if !ok || resp.Description != "用户详情" {
			t.Fatalf("200 response = %+v", resp)
		}
		env := asMap(t, resp.Content["application/json"].Schema)
		if env["type"] != "object" {
			t.Fatalf("envelope = %#v", env)
		}
		if !reflect.DeepEqual(env["required"], []string{"code", "msg", "data"}) {
			t.Fatalf("envelope required = %#v", env["required"])
		}
		envProps := asMap(t, env["properties"])
		code := asMap(t, envProps["code"])
		if code["type"] != "integer" || !reflect.DeepEqual(code["enum"], []any{0}) {
			t.Fatalf("envelope code = %#v", code)
		}
		if msg := asMap(t, envProps["msg"]); msg["type"] != "string" {
			t.Fatalf("envelope msg = %#v", msg)
		}
		if data := envProps["data"]; !reflect.DeepEqual(data, map[string]any{"$ref": "#/components/schemas/userResponse"}) {
			t.Fatalf("envelope data = %#v", data)
		}

		if doc.Components.Schemas["createRequest"] == nil || doc.Components.Schemas["userResponse"] == nil {
			t.Fatalf("DTO components missing: %#v", doc.Components.Schemas)
		}
		if _, ok := doc.Components.Schemas["ErrorEnvelope"]; !ok {
			t.Fatal("ErrorEnvelope component missing")
		}

		if !reflect.DeepEqual(op.XErrorCodes, []ErrorCodeDoc{
			{Code: 42200, Description: "参数校验失败"},
			{Code: 40400, Description: ""},
		}) {
			t.Fatalf("x-error-codes = %+v", op.XErrorCodes)
		}
		opJSON, err := json.Marshal(op)
		if err != nil {
			t.Fatalf("marshal op: %v", err)
		}
		if !strings.Contains(string(opJSON), `"x-error-codes":[{"code":42200,"description":"参数校验失败"},{"code":40400}]`) {
			t.Fatalf("x-error-codes JSON = %s", opJSON)
		}

		if !reflect.DeepEqual(op.Security, []map[string][]string{{"bearer": {}}}) {
			t.Fatalf("security = %#v", op.Security)
		}
		if len(doc.Components.SecuritySchemes) != 1 {
			t.Fatalf("security schemes = %#v", doc.Components.SecuritySchemes)
		}
		scheme, ok := doc.Components.SecuritySchemes["bearer"]
		if !ok || scheme.Type != "http" || scheme.Scheme != "bearer" || scheme.BearerFormat != "JWT" {
			t.Fatalf("bearer scheme = %+v (all=%#v)", scheme, doc.Components.SecuritySchemes)
		}
		if _, ok := doc.Components.SecuritySchemes["unused"]; ok {
			t.Fatal("unreferenced security scheme was emitted")
		}
	})

	t.Run("response defaults and optional security", func(t *testing.T) {
		routes := []routing.RouteInfo{
			{
				Methods: []string{"GET"},
				Path:    "/ping",
				Name:    "ping",
				Docs:    routing.RouteDocs{},
			},
			{
				Methods: []string{"POST"},
				Path:    "/secure",
				Name:    "secure",
				Docs: routing.RouteDocs{
					Response:         &routing.RouteResponseDoc{Description: "   "},
					Security:         "apikey",
					SecurityOptional: true,
				},
			},
		}
		opts := Options{SecuritySchemes: map[string]SecurityScheme{
			"apikey": {Type: "apiKey", In: "header", Name: "X-API-Key"},
		}}
		doc, err := Generate(routes, opts)
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		ping := mustOperation(t, doc, "/ping", "get")
		if !reflect.DeepEqual(ping.Tags, []string{"default"}) {
			t.Fatalf("default tags = %v", ping.Tags)
		}
		if len(ping.Parameters) != 0 || ping.RequestBody != nil || len(ping.XErrorCodes) != 0 || ping.Security != nil {
			t.Fatalf("ping op has unexpected metadata: %+v", ping)
		}
		resp := ping.Responses["200"]
		if resp.Description != "OK" {
			t.Fatalf("default response description = %q", resp.Description)
		}
		env := asMap(t, resp.Content["application/json"].Schema)
		if data := asMap(t, env["properties"])["data"]; !reflect.DeepEqual(data, map[string]any{}) {
			t.Fatalf("default data schema = %#v", data)
		}

		secure := mustOperation(t, doc, "/secure", "post")
		if secure.Responses["200"].Description != "OK" {
			t.Fatalf("blank description response = %q", secure.Responses["200"].Description)
		}
		secJSON, err := json.Marshal(secure.Security)
		if err != nil {
			t.Fatalf("marshal security: %v", err)
		}
		if string(secJSON) != `[{"apikey":[]},{}]` {
			t.Fatalf("optional security JSON = %s", secJSON)
		}
		scheme := doc.Components.SecuritySchemes["apikey"]
		if scheme.Type != "apiKey" || scheme.In != "header" || scheme.Name != "X-API-Key" {
			t.Fatalf("apikey scheme = %+v", scheme)
		}
	})

	t.Run("wildcard path and multi method operations", func(t *testing.T) {
		routes := []routing.RouteInfo{
			{
				Methods: []string{"PUT", "PATCH"},
				Path:    "/files/*rest",
				Name:    "files.update",
			},
			{
				Methods: []string{"GET", "POST"},
				Path:    "/multi",
			},
		}
		doc, err := Generate(routes, Options{})
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		put := mustOperation(t, doc, "/files/{rest}", "put")
		patch := mustOperation(t, doc, "/files/{rest}", "patch")
		if put.OperationID != "files.update_put" || patch.OperationID != "files.update_patch" {
			t.Fatalf("multi-method named ids = %q %q", put.OperationID, patch.OperationID)
		}
		if len(put.Parameters) != 1 || put.Parameters[0].Name != "rest" || put.Parameters[0].In != "path" || !put.Parameters[0].Required {
			t.Fatalf("wildcard params = %+v", put.Parameters)
		}
		get := mustOperation(t, doc, "/multi", "get")
		post := mustOperation(t, doc, "/multi", "post")
		if get.OperationID != "get_multi" || post.OperationID != "post_multi" {
			t.Fatalf("unnamed multi-method ids = %q %q", get.OperationID, post.OperationID)
		}
	})

	t.Run("raw hidden and any routes are skipped", func(t *testing.T) {
		routes := []routing.RouteInfo{
			{Methods: []string{"GET"}, Path: "/raw", Name: "raw", Raw: true, Docs: routing.RouteDocs{Query: "not-a-struct"}},
			{Methods: []string{"GET"}, Path: "/hidden", Name: "get_later", Docs: routing.RouteDocs{Hidden: true, Query: "not-a-struct"}},
			{Methods: []string{"*"}, Path: "/any", Name: "any", Docs: routing.RouteDocs{Query: "not-a-struct"}},
			{Methods: []string{"GET"}, Path: "/later"},
		}
		doc, err := Generate(routes, Options{})
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if len(doc.Paths) != 1 {
			t.Fatalf("paths = %#v", doc.Paths)
		}
		op := mustOperation(t, doc, "/later", "get")
		// Skipped hidden route must not reserve operationIds.
		if op.OperationID != "get_later" {
			t.Fatalf("operationId = %q, want get_later", op.OperationID)
		}
	})

	t.Run("nil query and request omit metadata", func(t *testing.T) {
		routes := []routing.RouteInfo{{
			Methods: []string{"GET"},
			Path:    "/nil",
			Docs:    routing.RouteDocs{Query: nil, Request: nil},
		}}
		doc, err := Generate(routes, Options{})
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		op := mustOperation(t, doc, "/nil", "get")
		if len(op.Parameters) != 0 || op.RequestBody != nil {
			t.Fatalf("op = %+v", op)
		}
	})

	t.Run("validation errors", func(t *testing.T) {
		invalidSchemes := map[string]SecurityScheme{
			"httpMissingScheme": {Type: "http"},
			"badIn":             {Type: "apiKey", In: "path", Name: "X-Key"},
			"missingName":       {Type: "apiKey", In: "header"},
			"badType":           {Type: "oauth2"},
		}
		// Unreferenced invalid schemes are ignored.
		if _, err := Generate([]routing.RouteInfo{{Methods: []string{"GET"}, Path: "/ok"}}, Options{SecuritySchemes: invalidSchemes}); err != nil {
			t.Fatalf("unreferenced invalid schemes should be ignored: %v", err)
		}
		cases := []struct {
			name   string
			routes []routing.RouteInfo
			opts   Options
			want   string
		}{
			{
				name: "duplicate method and path",
				routes: []routing.RouteInfo{
					{Methods: []string{"GET"}, Path: "/dup"},
					{Methods: []string{"GET"}, Path: "/dup"},
				},
				want: "duplicate operation",
			},
			{
				name: "duplicate method across multi-method route",
				routes: []routing.RouteInfo{
					{Methods: []string{"GET", "POST"}, Path: "/dup"},
					{Methods: []string{"GET"}, Path: "/dup"},
				},
				want: "duplicate operation",
			},
			{
				name:   "zero error code",
				routes: []routing.RouteInfo{{Methods: []string{"GET"}, Path: "/p", Docs: routing.RouteDocs{ErrorCodes: []routing.RouteErrorDoc{{Code: 0, Description: "bad"}}}}},
				want:   "error code",
			},
			{
				name:   "negative error code",
				routes: []routing.RouteInfo{{Methods: []string{"GET"}, Path: "/p", Docs: routing.RouteDocs{ErrorCodes: []routing.RouteErrorDoc{{Code: -1}}}}},
				want:   "error code",
			},
			{
				name:   "unknown security scheme",
				routes: []routing.RouteInfo{{Methods: []string{"GET"}, Path: "/p", Docs: routing.RouteDocs{Security: "missing"}}},
				want:   `unknown security scheme "missing"`,
			},
			{
				name:   "http scheme missing scheme",
				routes: []routing.RouteInfo{{Methods: []string{"GET"}, Path: "/p", Docs: routing.RouteDocs{Security: "httpMissingScheme"}}},
				opts:   Options{SecuritySchemes: invalidSchemes},
				want:   "http scheme is required",
			},
			{
				name:   "apiKey bad in",
				routes: []routing.RouteInfo{{Methods: []string{"GET"}, Path: "/p", Docs: routing.RouteDocs{Security: "badIn"}}},
				opts:   Options{SecuritySchemes: invalidSchemes},
				want:   "apiKey in",
			},
			{
				name:   "apiKey missing name",
				routes: []routing.RouteInfo{{Methods: []string{"GET"}, Path: "/p", Docs: routing.RouteDocs{Security: "missingName"}}},
				opts:   Options{SecuritySchemes: invalidSchemes},
				want:   "apiKey name",
			},
			{
				name:   "unsupported scheme type",
				routes: []routing.RouteInfo{{Methods: []string{"GET"}, Path: "/p", Docs: routing.RouteDocs{Security: "badType"}}},
				opts:   Options{SecuritySchemes: invalidSchemes},
				want:   "unsupported type",
			},
			{
				name:   "invalid query model",
				routes: []routing.RouteInfo{{Methods: []string{"GET"}, Path: "/p", Docs: routing.RouteDocs{Query: "not-a-struct"}}},
				want:   "query",
			},
			{
				name:   "invalid request model",
				routes: []routing.RouteInfo{{Methods: []string{"GET"}, Path: "/p", Docs: routing.RouteDocs{Request: make(chan int)}}},
				want:   "request",
			},
			{
				name:   "invalid response model",
				routes: []routing.RouteInfo{{Methods: []string{"GET"}, Path: "/p", Docs: routing.RouteDocs{Response: &routing.RouteResponseDoc{Body: func() {}}}}},
				want:   "response",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := Generate(tc.routes, tc.opts); err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("error = %v, want contains %q", err, tc.want)
				}
			})
		}
	})
}

func TestGenerateBinaryAndOptionalRequest(t *testing.T) {
	type logoutRequest struct {
		Reason string `json:"reason,omitempty"`
	}
	type exportBody struct {
		ID int `json:"id"`
	}
	routes := []routing.RouteInfo{
		{
			Methods: []string{"GET"},
			Path:    "/users/export",
			Name:    "users.export",
			Docs: routing.RouteDocs{
				Response: &routing.RouteResponseDoc{Description: " 导出文件 ", MediaType: " text/csv "},
			},
		},
		{
			Methods: []string{"GET"},
			Path:    "/download",
			Name:    "download",
			Docs: routing.RouteDocs{
				// MediaType takes precedence over Body for raw responses.
				Response: &routing.RouteResponseDoc{MediaType: "application/pdf", Body: exportBody{}},
			},
		},
		{
			Methods: []string{"POST"},
			Path:    "/logout",
			Name:    "logout",
			Docs: routing.RouteDocs{
				Request:         logoutRequest{},
				RequestOptional: true,
			},
		},
		{
			Methods: []string{"POST"},
			Path:    "/login",
			Name:    "login",
			Docs: routing.RouteDocs{
				Request: logoutRequest{},
			},
		},
		{
			Methods: []string{"POST"},
			Path:    "/no-body",
			Name:    "no-body",
			Docs: routing.RouteDocs{
				RequestOptional: true,
			},
		},
	}
	doc, err := Generate(routes, Options{})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}

	exportOp := mustOperation(t, doc, "/users/export", "get")
	exportResp := exportOp.Responses["200"]
	if exportResp.Description != "导出文件" || len(exportResp.Content) != 1 {
		t.Fatalf("export response = %+v", exportResp)
	}
	exportMedia, ok := exportResp.Content["text/csv"]
	if !ok {
		t.Fatalf("export content = %#v", exportResp.Content)
	}
	if got, want := exportMedia.Schema, map[string]any{"type": "string", "format": "binary"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("export schema = %#v, want %#v", got, want)
	}

	downloadOp := mustOperation(t, doc, "/download", "get")
	downloadResp := downloadOp.Responses["200"]
	if downloadResp.Description != "OK" || len(downloadResp.Content) != 1 {
		t.Fatalf("download response = %+v", downloadResp)
	}
	downloadMedia, ok := downloadResp.Content["application/pdf"]
	if !ok {
		t.Fatalf("download content = %#v", downloadResp.Content)
	}
	if got, want := downloadMedia.Schema, map[string]any{"type": "string", "format": "binary"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("download schema = %#v, want %#v", got, want)
	}
	if _, ok := doc.Components.Schemas["exportBody"]; ok {
		t.Fatal("binary response body schema should not be generated")
	}

	logoutOp := mustOperation(t, doc, "/logout", "post")
	if logoutOp.RequestBody == nil || logoutOp.RequestBody.Required {
		t.Fatalf("logout requestBody = %+v", logoutOp.RequestBody)
	}
	if got, want := logoutOp.RequestBody.Content["application/json"].Schema, map[string]any{"$ref": "#/components/schemas/logoutRequest"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("logout request schema = %#v, want %#v", got, want)
	}
	bodyJSON, err := json.Marshal(logoutOp.RequestBody)
	if err != nil {
		t.Fatalf("marshal logout requestBody: %v", err)
	}
	if strings.Contains(string(bodyJSON), `"required"`) {
		t.Fatalf("optional requestBody JSON includes required: %s", bodyJSON)
	}

	loginOp := mustOperation(t, doc, "/login", "post")
	if loginOp.RequestBody == nil || !loginOp.RequestBody.Required {
		t.Fatalf("login requestBody = %+v", loginOp.RequestBody)
	}

	noBodyOp := mustOperation(t, doc, "/no-body", "post")
	if noBodyOp.RequestBody != nil {
		t.Fatalf("no-body requestBody = %+v", noBodyOp.RequestBody)
	}
}

func TestGenerateRouteFilters(t *testing.T) {
	baseRoutes := []routing.RouteInfo{
		{Methods: []string{"GET"}, Path: "/api/v1/users", Name: "users"},
		{Methods: []string{"GET"}, Path: "/api/v1/admin/stats", Name: "admin.stats"},
		{Methods: []string{"GET"}, Path: "/api/v1/admin", Name: "admin"},
		{Methods: []string{"GET"}, Path: "/api/v1/administrator", Name: "administrator"},
		{Methods: []string{"GET"}, Path: "/api/users", Name: "api.users"},
		{Methods: []string{"GET"}, Path: "/health", Name: "health"},
	}
	pathKeys := func(doc *Document) []string {
		keys := make([]string, 0, len(doc.Paths))
		for path := range doc.Paths {
			keys = append(keys, path)
		}
		sort.Strings(keys)
		return keys
	}
	cases := []struct {
		name string
		opts Options
		want []string
	}{
		{
			name: "no filters includes all routes",
			want: []string{"/api/users", "/api/v1/admin", "/api/v1/admin/stats", "/api/v1/administrator", "/api/v1/users", "/health"},
		},
		{
			name: "include prefix keeps only matching segment boundary",
			opts: Options{IncludePrefixes: []string{" api/v1/ "}},
			want: []string{"/api/v1/admin", "/api/v1/admin/stats", "/api/v1/administrator", "/api/v1/users"},
		},
		{
			name: "exclude prefix skips exact and descendants but not similar prefix",
			opts: Options{ExcludePrefixes: []string{"/api/v1/admin/"}},
			want: []string{"/api/users", "/api/v1/administrator", "/api/v1/users", "/health"},
		},
		{
			name: "exclude wins over include",
			opts: Options{IncludePrefixes: []string{"/api"}, ExcludePrefixes: []string{"/api/v1/admin"}},
			want: []string{"/api/users", "/api/v1/administrator", "/api/v1/users"},
		},
		{
			name: "root include keeps all",
			opts: Options{IncludePrefixes: []string{"/"}},
			want: []string{"/api/users", "/api/v1/admin", "/api/v1/admin/stats", "/api/v1/administrator", "/api/v1/users", "/health"},
		},
		{
			name: "root exclude removes all",
			opts: Options{ExcludePrefixes: []string{"/"}},
			want: []string{},
		},
		{
			name: "blank entries are ignored",
			opts: Options{IncludePrefixes: []string{"", "  "}},
			want: []string{"/api/users", "/api/v1/admin", "/api/v1/admin/stats", "/api/v1/administrator", "/api/v1/users", "/health"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := Generate(baseRoutes, tc.opts)
			if err != nil {
				t.Fatalf("Generate: %v", err)
			}
			if got := pathKeys(doc); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("paths = %v, want %v", got, tc.want)
			}
		})
	}

	t.Run("filtered routes do not reserve ids or validate metadata", func(t *testing.T) {
		routes := []routing.RouteInfo{
			{Methods: []string{"GET"}, Path: "/public", Name: "dup"},
			{Methods: []string{"GET"}, Path: "/private", Name: "dup", Docs: routing.RouteDocs{Query: "not-a-struct"}},
		}
		doc, err := Generate(routes, Options{IncludePrefixes: []string{"/public"}})
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if got := pathKeys(doc); !reflect.DeepEqual(got, []string{"/public"}) {
			t.Fatalf("paths = %v", got)
		}
		if got := mustOperation(t, doc, "/public", "get").OperationID; got != "dup" {
			t.Fatalf("operationId = %q", got)
		}
	})

	t.Run("non-static prefixes are rejected", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			opts Options
			want string
		}{
			{name: "include param", opts: Options{IncludePrefixes: []string{"/api/:id"}}, want: "IncludePrefixes"},
			{name: "exclude wildcard", opts: Options{ExcludePrefixes: []string{"/api/*rest"}}, want: "ExcludePrefixes"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, err := Generate(nil, tc.opts)
				if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "static") {
					t.Fatalf("Generate error = %v, want %q static", err, tc.want)
				}
			})
		}
	})
}

func TestOperationID(t *testing.T) {
	t.Run("named single and multi method", func(t *testing.T) {
		routes := []routing.RouteInfo{
			{Methods: []string{"GET"}, Path: "/users/:id", Name: "users.show"},
			{Methods: []string{"PUT", "PATCH"}, Path: "/users/:id", Name: "users.update"},
		}
		doc, err := Generate(routes, Options{})
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if got := mustOperation(t, doc, "/users/{id}", "get").OperationID; got != "users.show" {
			t.Fatalf("single named id = %q", got)
		}
		if got := mustOperation(t, doc, "/users/{id}", "put").OperationID; got != "users.update_put" {
			t.Fatalf("multi put id = %q", got)
		}
		if got := mustOperation(t, doc, "/users/{id}", "patch").OperationID; got != "users.update_patch" {
			t.Fatalf("multi patch id = %q", got)
		}
	})

	t.Run("unnamed sanitization", func(t *testing.T) {
		routes := []routing.RouteInfo{
			{Methods: []string{"GET"}, Path: "/users/:id"},
			{Methods: []string{"POST"}, Path: "/files/*rest"},
			{Methods: []string{"GET"}, Path: "/123"},
		}
		doc, err := Generate(routes, Options{})
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		cases := []struct {
			path, method, want string
		}{
			{"/users/{id}", "get", "get_users__id"},
			{"/files/{rest}", "post", "post_files__rest"},
			{"/123", "get", "get__123"},
		}
		for _, tc := range cases {
			if got := mustOperation(t, doc, tc.path, tc.method).OperationID; got != tc.want {
				t.Errorf("%s %s operationId = %q, want %q", tc.method, tc.path, got, tc.want)
			}
		}
	})

	t.Run("unnamed collisions append suffixes", func(t *testing.T) {
		routes := []routing.RouteInfo{
			{Methods: []string{"GET"}, Path: "/a-b"},
			{Methods: []string{"GET"}, Path: "/a/b"},
			{Methods: []string{"GET"}, Path: "/a_b"},
		}
		doc, err := Generate(routes, Options{})
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		want := map[string]string{
			"/a-b": "get_a_b",
			"/a/b": "get_a_b_2",
			"/a_b": "get_a_b_3",
		}
		for path, id := range want {
			if got := mustOperation(t, doc, path, "get").OperationID; got != id {
				t.Errorf("%s operationId = %q, want %q", path, got, id)
			}
		}
	})

	t.Run("explicit names are reserved before unnamed fallbacks", func(t *testing.T) {
		routes := []routing.RouteInfo{
			{Methods: []string{"GET"}, Path: "/x-y"},
			{Methods: []string{"GET"}, Path: "/q", Name: "get_x_y"},
		}
		doc, err := Generate(routes, Options{})
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if got := mustOperation(t, doc, "/x-y", "get").OperationID; got != "get_x_y_2" {
			t.Fatalf("unnamed id = %q, want get_x_y_2", got)
		}
		if got := mustOperation(t, doc, "/q", "get").OperationID; got != "get_x_y" {
			t.Fatalf("named id = %q, want get_x_y", got)
		}
	})

	t.Run("duplicate explicit names error", func(t *testing.T) {
		routes := []routing.RouteInfo{
			{Methods: []string{"GET"}, Path: "/a", Name: "dup"},
			{Methods: []string{"GET"}, Path: "/b", Name: "dup"},
		}
		if _, err := Generate(routes, Options{}); err == nil || !strings.Contains(err.Error(), `duplicate operationId "dup"`) {
			t.Fatalf("error = %v", err)
		}
	})

	t.Run("multi method explicit id collides with single method name", func(t *testing.T) {
		routes := []routing.RouteInfo{
			{Methods: []string{"PUT", "PATCH"}, Path: "/users", Name: "users"},
			{Methods: []string{"GET"}, Path: "/users_put", Name: "users_put"},
		}
		if _, err := Generate(routes, Options{}); err == nil || !strings.Contains(err.Error(), `duplicate operationId "users_put"`) {
			t.Fatalf("error = %v", err)
		}
	})
}
