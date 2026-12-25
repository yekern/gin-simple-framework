package routing

import (
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/yekern/gin-simple-framework/web"
)

func TestGroupHidden(t *testing.T) {
	savedMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(savedMode) })
	logger, _ := newRoutingLogger()

	r, err := New(web.Config{Logger: logger})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	handler := func(c *web.Context) (any, error) { return nil, nil }
	api := r.Group("/api")
	api.GET("/public", handler)
	internal := api.Group("/internal").Hidden()
	internal.GET("/direct", handler)
	internal.Group("/v2").GET("/nested", handler)
	// Doc replaces route metadata in bulk; group Hidden still applies.
	internal.GET("/replaced", handler).Doc(RouteDocs{Summary: "kept"})
	// Hidden returns a derived group and does not hide the original group.
	api.GET("/still", handler)
	// Engine.Hidden returns a derived root.
	r.Hidden().GET("/root-hidden", handler)

	got := make(map[string]bool, len(r.Routes()))
	for _, info := range r.Routes() {
		got[info.Path] = info.Docs.Hidden
		if info.Path == "/api/internal/replaced" && info.Docs.Summary != "kept" {
			t.Fatalf("replaced docs summary = %q", info.Docs.Summary)
		}
	}
	want := map[string]bool{
		"/api/public":             false,
		"/api/internal/direct":    true,
		"/api/internal/v2/nested": true,
		"/api/internal/replaced":  true,
		"/api/still":              false,
		"/root-hidden":            true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Docs.Hidden by path = %v, want %v", got, want)
	}
}

func TestRouteDocs(t *testing.T) {
	savedMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(savedMode) })
	logger, _ := newRoutingLogger()

	type queryModel struct {
		Page int `query:"page"`
	}
	type createRequest struct {
		Name string `json:"name"`
	}
	type responseBody struct {
		ID uint64 `json:"id"`
	}

	t.Run("chain methods populate docs", func(t *testing.T) {
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		api := r.Group("/api/v1").Name("api.")
		route := api.GET("/users", func(c *web.Context) (any, error) { return nil, nil }).
			Name("users.index").
			Summary("用户列表").
			Description("分页返回用户列表").
			Tags(" users ", "", "users", "orders").
			Tags("users", "extra").
			Deprecated().
			Hidden().
			Query(queryModel{Page: 1}).
			Request(createRequest{Name: "a"}).
			Response("first", queryModel{}).
			Response("ok", responseBody{ID: 1}).
			Error(40000, "bad request").
			Error(42200, "invalid params").
			Security("bearer").
			SecurityOptional("token")
		if route == nil {
			t.Fatal("Route chain returned nil")
		}

		infos := r.Routes()
		if len(infos) != 1 {
			t.Fatalf("Routes len = %d: %+v", len(infos), infos)
		}
		info := infos[0]
		if info.Raw {
			t.Fatal("normal route marked Raw")
		}
		if info.Name != "api.users.index" {
			t.Fatalf("Name = %q", info.Name)
		}
		docs := info.Docs
		if docs.Summary != "用户列表" || docs.Description != "分页返回用户列表" {
			t.Fatalf("summary/description = %q / %q", docs.Summary, docs.Description)
		}
		if got := strings.Join(docs.Tags, ","); got != "users,orders,extra" {
			t.Fatalf("Tags = %q", got)
		}
		if !docs.Deprecated || !docs.Hidden {
			t.Fatalf("Deprecated=%v Hidden=%v", docs.Deprecated, docs.Hidden)
		}
		if _, ok := docs.Query.(queryModel); !ok {
			t.Fatalf("Query type = %T", docs.Query)
		}
		if _, ok := docs.Request.(createRequest); !ok {
			t.Fatalf("Request type = %T", docs.Request)
		}
		if docs.Response == nil || docs.Response.Description != "ok" {
			t.Fatalf("Response = %+v", docs.Response)
		}
		if _, ok := docs.Response.Body.(responseBody); !ok {
			t.Fatalf("Response.Body type = %T", docs.Response.Body)
		}
		if len(docs.ErrorCodes) != 2 || docs.ErrorCodes[0].Code != 40000 || docs.ErrorCodes[1].Code != 42200 ||
			docs.ErrorCodes[0].Description != "bad request" {
			t.Fatalf("ErrorCodes = %+v", docs.ErrorCodes)
		}
		if docs.Security != "token" || !docs.SecurityOptional {
			t.Fatalf("Security = %q optional=%v", docs.Security, docs.SecurityOptional)
		}

		route.Security("bearer")
		infos = r.Routes()
		if infos[0].Docs.Security != "bearer" || infos[0].Docs.SecurityOptional {
			t.Fatalf("Security after reset = %q optional=%v", infos[0].Docs.Security, infos[0].Docs.SecurityOptional)
		}
	})

	t.Run("nil query and request clear metadata", func(t *testing.T) {
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.GET("/items", func(c *web.Context) (any, error) { return nil, nil }).
			Query(queryModel{}).
			Request(createRequest{}).
			Query(nil).
			Request(nil)
		docs := r.Routes()[0].Docs
		if docs.Query != nil || docs.Request != nil {
			t.Fatalf("Query=%#v Request=%#v", docs.Query, docs.Request)
		}
	})

	t.Run("binary response and optional request metadata", func(t *testing.T) {
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		route := r.GET("/export", func(c *web.Context) (any, error) { return nil, nil }).
			RequestOptional(createRequest{}).
			ResponseBinary("导出文件", " text/csv ")
		docs := r.Routes()[0].Docs
		if docs.Request == nil || !docs.RequestOptional {
			t.Fatalf("Request=%#v optional=%v", docs.Request, docs.RequestOptional)
		}
		if docs.Response == nil || docs.Response.Description != "导出文件" || docs.Response.MediaType != "text/csv" || docs.Response.Body != nil {
			t.Fatalf("Response = %+v", docs.Response)
		}

		route.ResponseBinary("", "  ")
		docs = r.Routes()[0].Docs
		if docs.Response == nil || docs.Response.MediaType != "application/octet-stream" || docs.Response.Description != "" {
			t.Fatalf("default binary Response = %+v", docs.Response)
		}

		route.Request(createRequest{})
		docs = r.Routes()[0].Docs
		if docs.Request == nil || docs.RequestOptional {
			t.Fatalf("Request after required reset = %#v optional=%v", docs.Request, docs.RequestOptional)
		}

		route.Response("ok", responseBody{})
		docs = r.Routes()[0].Docs
		if docs.Response == nil || docs.Response.MediaType != "" || docs.Response.Body == nil {
			t.Fatalf("Response after JSON reset = %+v", docs.Response)
		}

		route.RequestOptional(nil)
		docs = r.Routes()[0].Docs
		if docs.Request != nil || docs.RequestOptional {
			t.Fatalf("RequestOptional(nil) = %#v optional=%v", docs.Request, docs.RequestOptional)
		}
	})

	t.Run("Doc replaces metadata and clones inputs", func(t *testing.T) {
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		tags := []string{"raw"}
		errors := []RouteErrorDoc{{Code: 1, Description: "old"}}
		response := &RouteResponseDoc{Description: "ignored", Body: "ignored"}
		r.GET("/items", func(c *web.Context) (any, error) { return nil, nil }).
			Summary("before").
			Tags("before").
			Error(99, "before").
			Doc(RouteDocs{
				Summary:    "after",
				Tags:       tags,
				Response:   response,
				ErrorCodes: errors,
			})

		tags[0] = "mutated"
		errors[0] = RouteErrorDoc{Code: 2, Description: "mutated"}
		response.Description = "mutated"

		docs := r.Routes()[0].Docs
		if docs.Summary != "after" {
			t.Fatalf("Summary = %q", docs.Summary)
		}
		if strings.Join(docs.Tags, ",") != "raw" {
			t.Fatalf("Tags = %v", docs.Tags)
		}
		if len(docs.ErrorCodes) != 1 || docs.ErrorCodes[0].Code != 1 || docs.ErrorCodes[0].Description != "old" {
			t.Fatalf("ErrorCodes = %+v", docs.ErrorCodes)
		}
		if docs.Response == nil || docs.Response.Description != "ignored" {
			t.Fatalf("Response = %+v", docs.Response)
		}
	})

	t.Run("Routes returns isolated copies", func(t *testing.T) {
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.GET("/items", func(c *web.Context) (any, error) { return nil, nil }).
			Tags("a", "b").
			Response("ok", responseBody{}).
			Error(1, "one")

		first := r.Routes()[0].Docs
		first.Tags[0] = "changed"
		first.ErrorCodes[0].Code = 999
		first.Response.Description = "changed"
		first.Response = &RouteResponseDoc{Description: "replaced"}

		second := r.Routes()[0].Docs
		if strings.Join(second.Tags, ",") != "a,b" {
			t.Fatalf("Tags mutated through Routes() copy: %v", second.Tags)
		}
		if second.ErrorCodes[0].Code != 1 || second.Response.Description != "ok" {
			t.Fatalf("Docs mutated through Routes() copy: %+v %+v", second.ErrorCodes, second.Response)
		}
	})

	t.Run("raw Handle routes report Raw", func(t *testing.T) {
		r, err := New(web.Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		r.GET("/normal", func(c *web.Context) (any, error) { return nil, nil })
		r.Handle(http.MethodGet, "/raw", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			_, _ = io.WriteString(w, "raw")
		}))
		infos := r.Routes()
		if len(infos) != 2 {
			t.Fatalf("Routes len = %d", len(infos))
		}
		if infos[0].Raw {
			t.Fatal("normal route marked Raw")
		}
		if !infos[1].Raw {
			t.Fatal("Handle route not marked Raw")
		}
	})

	t.Run("nil receiver is safe", func(t *testing.T) {
		var route *Route
		if route.Summary("x") != nil || route.Description("x") != nil || route.Tags("x") != nil ||
			route.Deprecated() != nil || route.Hidden() != nil || route.Query(nil) != nil ||
			route.Request(nil) != nil || route.RequestOptional(nil) != nil ||
			route.Response("", nil) != nil || route.ResponseBinary("", "") != nil || route.Error(1, "") != nil ||
			route.Security("x") != nil || route.SecurityOptional("x") != nil || route.Doc(RouteDocs{}) != nil {
			t.Fatal("nil route chain returned non-nil")
		}
	})
}
