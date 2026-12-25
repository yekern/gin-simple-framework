// Package apidoc is the public facade for OpenAPI 3.0 generation from routing
// route metadata and DTO struct tags. Reflection schema building lives in
// internal/schema and document generation lives in internal/openapi.
package apidoc

import (
	"errors"

	"github.com/yekern/gin-simple-framework/apidoc/internal/openapi"
	"github.com/yekern/gin-simple-framework/routing"
)

// OpenAPIVersion is the OpenAPI specification version emitted by Generate.
const OpenAPIVersion = openapi.OpenAPIVersion

// Options configures the generated OpenAPI document. When Docs is empty the
// single-document fields configure one document; when Docs is non-empty every
// document is configured by its Doc entry and the single-document fields must
// stay empty.
type Options struct {
	Title           string
	Version         string
	Description     string
	BaseURL         string
	IncludePrefixes []string
	ExcludePrefixes []string
	SecuritySchemes map[string]SecurityScheme
	Docs            []Doc
}

// SecurityScheme describes a security scheme referenced by route metadata.
type SecurityScheme = openapi.SecurityScheme

// Document is an OpenAPI 3.0 document.
type Document = openapi.Document

// Info is the OpenAPI info object.
type Info = openapi.Info

// Server is an OpenAPI server entry.
type Server = openapi.Server

// Tag is an OpenAPI tag definition.
type Tag = openapi.Tag

// ErrorCodeDoc documents one business error code in x-error-codes.
type ErrorCodeDoc = openapi.ErrorCodeDoc

// Operation is an OpenAPI operation object.
type Operation = openapi.Operation

// Parameter is an OpenAPI path/query parameter.
type Parameter = openapi.Parameter

// RequestBody is an OpenAPI requestBody object.
type RequestBody = openapi.RequestBody

// MediaType is an OpenAPI media type object.
type MediaType = openapi.MediaType

// Response is an OpenAPI response object.
type Response = openapi.Response

// Components is the OpenAPI components object.
type Components = openapi.Components

// Generate builds an OpenAPI 3.0 document from route metadata for a
// single-document Options. Raw routes, Hidden routes, and ANY routes are
// omitted. Options with Docs set are multi-document and must be generated
// through Mount or Command.
func Generate(routes []routing.RouteInfo, opts Options) (*Document, error) {
	if multiDocMode(opts) {
		return nil, errors.New("apidoc: Generate handles a single document; Options.Docs requires Mount or Command")
	}
	return openapi.Generate(routes, opts.toOpenAPI())
}

// MarshalJSON renders indented OpenAPI JSON suitable for files or HTTP.
func MarshalJSON(doc *Document) ([]byte, error) {
	return openapi.MarshalJSON(doc)
}
