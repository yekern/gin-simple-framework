package routing

import (
	"slices"
	"strings"
)

// RouteDocs holds optional API documentation metadata for a route. The routing
// package defines only the data; it never imports a documentation generator.
type RouteDocs struct {
	Summary          string
	Description      string
	Tags             []string
	Deprecated       bool
	Hidden           bool
	Query            any
	Request          any
	RequestOptional  bool
	Response         *RouteResponseDoc
	ErrorCodes       []RouteErrorDoc
	Security         string
	SecurityOptional bool
}

// RouteResponseDoc describes the single documented success response. Body is a
// zero value of the response data DTO; nil means the data field accepts any
// value. A non-empty MediaType documents a raw (non-envelope) binary response
// with that media type instead of the JSON envelope.
type RouteResponseDoc struct {
	Description string
	Body        any
	MediaType   string
}

// RouteErrorDoc documents one business error code in the response envelope.
type RouteErrorDoc struct {
	Code        int
	Description string
}

func cloneRouteDocs(d RouteDocs) RouteDocs {
	out := d
	out.Tags = append([]string(nil), d.Tags...)
	out.ErrorCodes = append([]RouteErrorDoc(nil), d.ErrorCodes...)
	if d.Response != nil {
		response := *d.Response
		out.Response = &response
	}
	return out
}

// Summary sets the operation summary.
func (r *Route) Summary(s string) *Route {
	if r == nil {
		return r
	}
	r.docs.Summary = s
	return r
}

// Description sets the operation description.
func (r *Route) Description(s string) *Route {
	if r == nil {
		return r
	}
	r.docs.Description = s
	return r
}

// Tags appends documentation tags, trimming whitespace, dropping empty values,
// and deduplicating by first occurrence.
func (r *Route) Tags(tags ...string) *Route {
	if r == nil {
		return r
	}
	for _, tag := range tags {
		tag = strings.TrimSpace(tag)
		if tag == "" || slices.Contains(r.docs.Tags, tag) {
			continue
		}
		r.docs.Tags = append(r.docs.Tags, tag)
	}
	return r
}

// Deprecated marks the route deprecated in generated documentation.
func (r *Route) Deprecated() *Route {
	if r == nil {
		return r
	}
	r.docs.Deprecated = true
	return r
}

// Hidden excludes the route from generated documentation.
func (r *Route) Hidden() *Route {
	if r == nil {
		return r
	}
	r.docs.Hidden = true
	return r
}

// Query sets a zero value of the struct describing query parameters; nil
// clears the metadata.
func (r *Route) Query(model any) *Route {
	if r == nil {
		return r
	}
	r.docs.Query = model
	return r
}

// Request sets a zero value of the struct describing the required JSON request
// body; nil clears the metadata.
func (r *Route) Request(model any) *Route {
	if r == nil {
		return r
	}
	r.docs.Request = model
	r.docs.RequestOptional = false
	return r
}

// RequestOptional sets a zero value of the struct describing an optional JSON
// request body; nil clears the metadata.
func (r *Route) RequestOptional(model any) *Route {
	if r == nil {
		return r
	}
	r.docs.Request = model
	r.docs.RequestOptional = model != nil
	return r
}

// Response sets the documented JSON-envelope success response, replacing any
// earlier one.
func (r *Route) Response(description string, body any) *Route {
	if r == nil {
		return r
	}
	r.docs.Response = &RouteResponseDoc{Description: description, Body: body}
	return r
}

// ResponseBinary sets a raw (non-envelope) binary success response with the
// given media type, replacing any earlier response. An empty media type
// defaults to application/octet-stream.
func (r *Route) ResponseBinary(description, mediaType string) *Route {
	if r == nil {
		return r
	}
	mediaType = strings.TrimSpace(mediaType)
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	r.docs.Response = &RouteResponseDoc{Description: description, MediaType: mediaType}
	return r
}

// Error appends a documented business error code.
func (r *Route) Error(code int, description string) *Route {
	if r == nil {
		return r
	}
	r.docs.ErrorCodes = append(r.docs.ErrorCodes, RouteErrorDoc{Code: code, Description: description})
	return r
}

// Security requires the named security scheme for the route.
func (r *Route) Security(name string) *Route {
	if r == nil {
		return r
	}
	r.docs.Security = name
	r.docs.SecurityOptional = false
	return r
}

// SecurityOptional makes the named security scheme optional (anonymous access
// allowed) for the route.
func (r *Route) SecurityOptional(name string) *Route {
	if r == nil {
		return r
	}
	r.docs.Security = name
	r.docs.SecurityOptional = true
	return r
}

// Doc replaces the route's documentation metadata in bulk, copying slices and
// the response pointer.
func (r *Route) Doc(docs RouteDocs) *Route {
	if r == nil {
		return r
	}
	r.docs = cloneRouteDocs(docs)
	return r
}
