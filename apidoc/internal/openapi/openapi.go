// Package openapi builds OpenAPI 3.0 documents from routing route metadata and
// schema.Builder reflection results.
package openapi

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/yekern/gin-simple-framework/apidoc/internal/schema"
	"github.com/yekern/gin-simple-framework/routing"
)

// OpenAPIVersion is the OpenAPI specification version emitted by Generate.
const OpenAPIVersion = "3.0.3"

// Options configures the generated OpenAPI document.
type Options struct {
	Title           string
	Version         string
	Description     string
	BaseURL         string
	IncludePrefixes []string
	ExcludePrefixes []string
	SecuritySchemes map[string]SecurityScheme
}

// SecurityScheme describes a security scheme referenced by route metadata.
type SecurityScheme struct {
	Type         string `json:"type"`
	Scheme       string `json:"scheme,omitempty"`
	BearerFormat string `json:"bearerFormat,omitempty"`
	In           string `json:"in,omitempty"`
	Name         string `json:"name,omitempty"`
	Description  string `json:"description,omitempty"`
}

// Document is an OpenAPI 3.0 document.
type Document struct {
	OpenAPI    string                           `json:"openapi"`
	Info       Info                             `json:"info"`
	Servers    []Server                         `json:"servers,omitempty"`
	Tags       []Tag                            `json:"tags,omitempty"`
	Paths      map[string]map[string]*Operation `json:"paths"`
	Components *Components                      `json:"components,omitempty"`
}

// Info is the OpenAPI info object.
type Info struct {
	Title       string `json:"title"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
}

// Server is an OpenAPI server entry.
type Server struct {
	URL         string `json:"url"`
	Description string `json:"description,omitempty"`
}

// Tag is an OpenAPI tag definition.
type Tag struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// ErrorCodeDoc documents one business error code in x-error-codes.
type ErrorCodeDoc struct {
	Code        int    `json:"code"`
	Description string `json:"description,omitempty"`
}

// Operation is an OpenAPI operation object.
type Operation struct {
	OperationID string                `json:"operationId,omitempty"`
	Summary     string                `json:"summary,omitempty"`
	Description string                `json:"description,omitempty"`
	Tags        []string              `json:"tags,omitempty"`
	Deprecated  bool                  `json:"deprecated,omitempty"`
	Parameters  []Parameter           `json:"parameters,omitempty"`
	RequestBody *RequestBody          `json:"requestBody,omitempty"`
	Responses   map[string]Response   `json:"responses"`
	Security    []map[string][]string `json:"security,omitempty"`
	XErrorCodes []ErrorCodeDoc        `json:"x-error-codes,omitempty"`
}

// Parameter is an OpenAPI path/query parameter.
type Parameter struct {
	Name        string `json:"name"`
	In          string `json:"in"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
	Schema      any    `json:"schema"`
}

// RequestBody is an OpenAPI requestBody object.
type RequestBody struct {
	Required bool                 `json:"required,omitempty"`
	Content  map[string]MediaType `json:"content"`
}

// MediaType is an OpenAPI media type object.
type MediaType struct {
	Schema any `json:"schema,omitempty"`
}

// Response is an OpenAPI response object.
type Response struct {
	Description string               `json:"description"`
	Content     map[string]MediaType `json:"content,omitempty"`
}

// Components is the OpenAPI components object.
type Components struct {
	Schemas         map[string]any            `json:"schemas,omitempty"`
	SecuritySchemes map[string]SecurityScheme `json:"securitySchemes,omitempty"`
}

type generator struct {
	doc             *Document
	schema          *schema.Builder
	opts            Options
	securitySchemes map[string]SecurityScheme

	reservedIDs map[string]bool
	usedIDs     map[string]bool
	usedTags    map[string]bool
}

// activeMethods returns the lowercase HTTP methods to document for rt. It
// reports false when the route must be skipped (Raw, Hidden, or ANY).
func activeMethods(rt routing.RouteInfo) ([]string, bool) {
	if rt.Raw || rt.Docs.Hidden || len(rt.Methods) == 0 {
		return nil, false
	}
	methods := make([]string, 0, len(rt.Methods))
	for _, raw := range rt.Methods {
		method := strings.ToLower(strings.TrimSpace(raw))
		if method == "" || method == "*" {
			return nil, false
		}
		methods = append(methods, method)
	}
	return methods, true
}

type routeFilter struct {
	include []string
	exclude []string
}

// normalizePrefixes trims, adds a leading slash, removes trailing slashes, and
// skips blank entries. Only static prefixes are allowed.
func normalizePrefixes(field string, raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		prefix := strings.TrimSpace(item)
		if prefix == "" {
			continue
		}
		if strings.ContainsAny(prefix, ":*") {
			return nil, fmt.Errorf("apidoc: %s: prefix %q must be a static path", field, prefix)
		}
		if !strings.HasPrefix(prefix, "/") {
			prefix = "/" + prefix
		}
		prefix = strings.TrimRight(prefix, "/")
		if prefix == "" {
			prefix = "/"
		}
		out = append(out, prefix)
	}
	return out, nil
}

func (f routeFilter) match(path string) bool {
	if len(f.include) > 0 && !anyPrefixMatches(path, f.include) {
		return false
	}
	if len(f.exclude) > 0 && anyPrefixMatches(path, f.exclude) {
		return false
	}
	return true
}

func anyPrefixMatches(path string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if path == prefix || (prefix != "/" && strings.HasPrefix(path, prefix+"/")) || (prefix == "/" && strings.HasPrefix(path, "/")) {
			return true
		}
	}
	return false
}

func explicitOperationID(name string, methods []string, method string) string {
	if len(methods) > 1 {
		return name + "_" + method
	}
	return name
}

// Generate builds an OpenAPI 3.0 document from route metadata. Raw routes,
// Hidden routes, and ANY routes are skipped.
func Generate(routes []routing.RouteInfo, opts Options) (*Document, error) {
	opts.Title = strings.TrimSpace(opts.Title)
	if opts.Title == "" {
		opts.Title = "API"
	}
	opts.Version = strings.TrimSpace(opts.Version)
	if opts.Version == "" {
		opts.Version = "dev"
	}
	opts.Description = strings.TrimSpace(opts.Description)
	opts.BaseURL = strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	includePrefixes, err := normalizePrefixes("IncludePrefixes", opts.IncludePrefixes)
	if err != nil {
		return nil, err
	}
	excludePrefixes, err := normalizePrefixes("ExcludePrefixes", opts.ExcludePrefixes)
	if err != nil {
		return nil, err
	}
	filter := routeFilter{include: includePrefixes, exclude: excludePrefixes}

	g := &generator{
		schema:          schema.NewBuilder(),
		opts:            opts,
		securitySchemes: map[string]SecurityScheme{},
		reservedIDs:     map[string]bool{},
		usedIDs:         map[string]bool{},
		usedTags:        map[string]bool{},
	}
	g.registerStandardSchemas()
	doc := &Document{
		OpenAPI: OpenAPIVersion,
		Info:    Info{Title: opts.Title, Version: opts.Version, Description: opts.Description},
		Paths:   map[string]map[string]*Operation{},
	}
	if opts.BaseURL != "" {
		doc.Servers = []Server{{URL: opts.BaseURL}}
	}
	g.doc = doc

	// Reserve explicit operationIds before generating fallback IDs so an
	// unnamed route can never steal an explicit route's OperationID.
	for _, rt := range routes {
		if !filter.match(rt.Path) {
			continue
		}
		methods, ok := activeMethods(rt)
		if !ok {
			continue
		}
		name := strings.TrimSpace(rt.Name)
		if name == "" {
			continue
		}
		for _, method := range methods {
			id := explicitOperationID(name, methods, method)
			if g.reservedIDs[id] {
				return nil, fmt.Errorf("apidoc: duplicate operationId %q", id)
			}
			g.reservedIDs[id] = true
		}
	}

	for _, rt := range routes {
		if !filter.match(rt.Path) {
			continue
		}
		methods, ok := activeMethods(rt)
		if !ok {
			continue
		}
		path, pathParams := openAPIPath(rt.Path)
		for _, method := range methods {
			op, err := g.operation(rt, methods, method, pathParams)
			if err != nil {
				return nil, fmt.Errorf("apidoc: %s %s: %w", strings.ToUpper(method), rt.Path, err)
			}
			if doc.Paths[path] == nil {
				doc.Paths[path] = map[string]*Operation{}
			}
			if _, exists := doc.Paths[path][method]; exists {
				return nil, fmt.Errorf("apidoc: duplicate operation %s %s", strings.ToUpper(method), path)
			}
			doc.Paths[path][method] = op
		}
	}

	tags := make([]string, 0, len(g.usedTags))
	for tag := range g.usedTags {
		tags = append(tags, tag)
	}
	sort.Strings(tags)
	for _, tag := range tags {
		doc.Tags = append(doc.Tags, Tag{Name: tag})
	}
	comp := &Components{Schemas: g.schema.Schemas}
	if len(g.securitySchemes) > 0 {
		comp.SecuritySchemes = g.securitySchemes
	}
	doc.Components = comp
	return doc, nil
}

// MarshalJSON renders indented OpenAPI JSON suitable for files or HTTP.
func MarshalJSON(doc *Document) ([]byte, error) {
	if doc == nil {
		return nil, fmt.Errorf("apidoc: nil document")
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("apidoc: marshal document: %w", err)
	}
	return append(b, '\n'), nil
}

func (g *generator) registerStandardSchemas() {
	g.schema.Schemas["ErrorEnvelope"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"code": map[string]any{"type": "integer", "description": "业务错误码，非 0"},
			"msg":  map[string]any{"type": "string"},
			"data": map[string]any{"nullable": true, "description": "恒为 null"},
		},
		"required": []string{"code", "msg", "data"},
	}
}

func (g *generator) operation(rt routing.RouteInfo, methods []string, method string, pathParams []Parameter) (*Operation, error) {
	tags := normalizeTags(rt.Docs.Tags)
	if len(tags) == 0 {
		tags = []string{"default"}
	}
	for _, tag := range tags {
		g.usedTags[tag] = true
	}
	opID, err := g.operationID(rt, methods, method)
	if err != nil {
		return nil, err
	}
	op := &Operation{
		OperationID: opID,
		Summary:     rt.Docs.Summary,
		Description: rt.Docs.Description,
		Tags:        tags,
		Deprecated:  rt.Docs.Deprecated,
		Responses:   map[string]Response{},
	}
	op.Parameters = append(op.Parameters, pathParams...)
	if rt.Docs.Query != nil {
		params, err := g.queryParameters(rt.Docs.Query)
		if err != nil {
			return nil, fmt.Errorf("query: %w", err)
		}
		op.Parameters = append(op.Parameters, params...)
	}
	if rt.Docs.Request != nil {
		body, err := g.requestBody(rt.Docs.Request, !rt.Docs.RequestOptional)
		if err != nil {
			return nil, fmt.Errorf("request: %w", err)
		}
		op.RequestBody = body
	}
	if err := g.fillResponses(rt, op); err != nil {
		return nil, err
	}
	if err := g.fillErrorCodes(rt, op); err != nil {
		return nil, err
	}
	if err := g.applySecurity(rt, op); err != nil {
		return nil, err
	}
	return op, nil
}

func normalizeTags(tags []string) []string {
	out := make([]string, 0, len(tags))
	seen := make(map[string]bool, len(tags))
	for _, tag := range tags {
		tag = strings.TrimSpace(tag)
		if tag == "" || seen[tag] {
			continue
		}
		seen[tag] = true
		out = append(out, tag)
	}
	return out
}

func (g *generator) queryParameters(model any) ([]Parameter, error) {
	query, err := g.schema.QueryParameters(model)
	if err != nil {
		return nil, err
	}
	params := make([]Parameter, 0, len(query))
	for _, p := range query {
		params = append(params, Parameter{
			Name:        p.Name,
			In:          "query",
			Description: p.Description,
			Required:    p.Required,
			Schema:      p.Schema,
		})
	}
	return params, nil
}

func (g *generator) requestBody(model any, required bool) (*RequestBody, error) {
	s, err := g.schema.ModelSchema(model)
	if err != nil {
		return nil, err
	}
	return &RequestBody{
		Required: required,
		Content:  map[string]MediaType{"application/json": {Schema: s}},
	}, nil
}

func (g *generator) fillResponses(rt routing.RouteInfo, op *Operation) error {
	desc := "OK"
	data := any(map[string]any{})
	if rd := rt.Docs.Response; rd != nil {
		if trimmed := strings.TrimSpace(rd.Description); trimmed != "" {
			desc = trimmed
		}
		if mediaType := strings.TrimSpace(rd.MediaType); mediaType != "" {
			op.Responses["200"] = Response{
				Description: desc,
				Content: map[string]MediaType{
					mediaType: {Schema: map[string]any{"type": "string", "format": "binary"}},
				},
			}
			return nil
		}
		if rd.Body != nil {
			s, err := g.schema.ModelSchema(rd.Body)
			if err != nil {
				return fmt.Errorf("response: %w", err)
			}
			data = s
		}
	}
	op.Responses["200"] = Response{
		Description: desc,
		Content:     map[string]MediaType{"application/json": {Schema: g.successEnvelope(data)}},
	}
	return nil
}

func (g *generator) fillErrorCodes(rt routing.RouteInfo, op *Operation) error {
	if len(rt.Docs.ErrorCodes) == 0 {
		return nil
	}
	codes := make([]ErrorCodeDoc, 0, len(rt.Docs.ErrorCodes))
	for _, entry := range rt.Docs.ErrorCodes {
		if entry.Code <= 0 {
			return fmt.Errorf("error code must be positive, got %d", entry.Code)
		}
		codes = append(codes, ErrorCodeDoc{
			Code:        entry.Code,
			Description: strings.TrimSpace(entry.Description),
		})
	}
	op.XErrorCodes = codes
	return nil
}

func (g *generator) applySecurity(rt routing.RouteInfo, op *Operation) error {
	name := rt.Docs.Security
	if name == "" {
		return nil
	}
	if err := g.ensureSecurityScheme(name); err != nil {
		return err
	}
	if rt.Docs.SecurityOptional {
		op.Security = []map[string][]string{{name: {}}, {}}
	} else {
		op.Security = []map[string][]string{{name: {}}}
	}
	return nil
}

func (g *generator) ensureSecurityScheme(name string) error {
	if _, ok := g.securitySchemes[name]; ok {
		return nil
	}
	def, ok := g.opts.SecuritySchemes[name]
	if !ok {
		return fmt.Errorf("unknown security scheme %q", name)
	}
	switch def.Type {
	case "http":
		if strings.TrimSpace(def.Scheme) == "" {
			return fmt.Errorf("security scheme %q: http scheme is required", name)
		}
	case "apiKey":
		switch def.In {
		case "header", "query", "cookie":
		default:
			return fmt.Errorf("security scheme %q: apiKey in must be header, query or cookie", name)
		}
		if strings.TrimSpace(def.Name) == "" {
			return fmt.Errorf("security scheme %q: apiKey name is required", name)
		}
	default:
		return fmt.Errorf("security scheme %q: unsupported type %q", name, def.Type)
	}
	g.securitySchemes[name] = def
	return nil
}

func (g *generator) operationID(rt routing.RouteInfo, methods []string, method string) (string, error) {
	if name := strings.TrimSpace(rt.Name); name != "" {
		id := explicitOperationID(name, methods, method)
		if g.usedIDs[id] {
			return "", fmt.Errorf("duplicate operationId %q", id)
		}
		g.usedIDs[id] = true
		return id, nil
	}
	base := method + "_" + sanitizeIdentifier(strings.Trim(rt.Path, "/"))
	candidate := base
	for i := 2; g.reservedIDs[candidate] || g.usedIDs[candidate]; i++ {
		candidate = fmt.Sprintf("%s_%d", base, i)
	}
	g.usedIDs[candidate] = true
	return candidate, nil
}

func (g *generator) successEnvelope(data any) map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"code": map[string]any{"type": "integer", "enum": []any{0}},
			"msg":  map[string]any{"type": "string"},
			"data": data,
		},
		"required": []string{"code", "msg", "data"},
	}
}

func openAPIPath(path string) (string, []Parameter) {
	if path == "" {
		path = "/"
	}
	parts := strings.Split(path, "/")
	var params []Parameter
	seen := map[string]bool{}
	for i, part := range parts {
		if len(part) > 1 && (part[0] == ':' || part[0] == '*') {
			name := part[1:]
			if name == "" {
				continue
			}
			parts[i] = "{" + name + "}"
			if !seen[name] {
				seen[name] = true
				params = append(params, Parameter{
					Name:     name,
					In:       "path",
					Required: true,
					Schema:   map[string]any{"type": "string"},
				})
			}
		}
	}
	return strings.Join(parts, "/"), params
}

func sanitizeIdentifier(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return "root"
	}
	if out[0] >= '0' && out[0] <= '9' {
		return "_" + out
	}
	return out
}
