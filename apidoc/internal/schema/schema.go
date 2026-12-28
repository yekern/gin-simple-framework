// Package schema reflects Go DTO structs into OpenAPI 3.0 schema fragments.
package schema

import (
	"encoding"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	jsonNumberType     = reflect.TypeOf(json.Number(""))
	jsonRawMessageType = reflect.TypeOf(json.RawMessage{})
)

// isJSONRawMessage reports whether t is a raw JSON value container:
// encoding/json.RawMessage or its Go 1.27+ jsonv2 underlying type
// encoding/json/jsontext.Value. Both marshal an arbitrary JSON value, so the
// schema stays unconstrained instead of falling through to []byte/string.
func isJSONRawMessage(t reflect.Type) bool {
	return t == jsonRawMessageType ||
		(t.PkgPath() == "encoding/json/jsontext" && t.Name() == "Value")
}

type fieldInfo struct {
	Name        string
	Description string
	Example     string
	Required    bool
	Schema      map[string]any
}

// QueryParameter is the schema-layer description of a query parameter.
type QueryParameter struct {
	Name        string
	Description string
	Required    bool
	Schema      any
}

// Builder owns the reflection-to-schema state for one OpenAPI document.
type Builder struct {
	Schemas   map[string]any
	TypeNames map[reflect.Type]string
	Names     map[string]reflect.Type

	visiting map[reflect.Type]bool
}

// NewBuilder creates an empty schema builder. The standard ErrorEnvelope
// component name is reserved: user DTOs with the same name are renamed instead
// of overwriting the framework envelope schema.
func NewBuilder() *Builder {
	return &Builder{
		Schemas:   map[string]any{},
		TypeNames: map[reflect.Type]string{},
		Names:     map[string]reflect.Type{"ErrorEnvelope": nil},
	}
}

// ModelSchema builds the schema for a top-level request/response model. A
// pointer passed as a model is dereferenced (top-level bodies are not marked
// nullable).
func (b *Builder) ModelSchema(model any) (any, error) {
	if model == nil {
		return map[string]any{}, nil
	}
	t, err := derefType(reflect.TypeOf(model))
	if err != nil {
		return nil, err
	}
	return b.TypeSchema(t)
}

// TypeSchema builds the schema for one Go type.
func (b *Builder) TypeSchema(t reflect.Type) (map[string]any, error) {
	if t == nil {
		return map[string]any{}, nil
	}
	textMarshaler := reflect.TypeOf((*encoding.TextMarshaler)(nil)).Elem()
	timeType := reflect.TypeOf(time.Time{})
	if t == timeType {
		return map[string]any{"type": "string", "format": "date-time"}, nil
	}
	// Named structs terminate recursion through component $refs
	// (componentSchema registers TypeNames before walking fields). Every other
	// type (including pointers) is expanded inline, so track in-progress types
	// to stop recursive named containers and pointers instead of overflowing
	// the stack.
	if !(t.Kind() == reflect.Struct && t.Name() != "") {
		if b.visiting[t] {
			return nil, fmt.Errorf("recursive type %s is not supported", t)
		}
		if b.visiting == nil {
			b.visiting = map[reflect.Type]bool{}
		}
		b.visiting[t] = true
		defer delete(b.visiting, t)
	}
	if t.Kind() == reflect.Pointer {
		elem := t.Elem()
		if elem == timeType {
			return nullableSchema(map[string]any{"type": "string", "format": "date-time"}), nil
		}
		if elem == jsonNumberType {
			return nullableSchema(map[string]any{"type": "number"}), nil
		}
		if isJSONRawMessage(elem) {
			return nullableSchema(map[string]any{}), nil
		}
		// json.Marshal/encoding/json checks whether the pointer type itself
		// implements TextMarshaler before dereferencing; preserve that wire
		// format (JSON string) in the schema.
		if t.Implements(textMarshaler) {
			return nullableSchema(map[string]any{"type": "string"}), nil
		}
		s, err := b.TypeSchema(elem)
		if err != nil {
			return nil, err
		}
		return nullableSchema(s), nil
	}
	if t == jsonNumberType {
		return map[string]any{"type": "number"}, nil
	}
	if isJSONRawMessage(t) {
		return map[string]any{}, nil
	}
	if t.Implements(textMarshaler) {
		return map[string]any{"type": "string"}, nil
	}
	switch t.Kind() {
	case reflect.Bool:
		return map[string]any{"type": "boolean"}, nil
	case reflect.Int, reflect.Int64:
		return map[string]any{"type": "integer", "format": "int64"}, nil
	case reflect.Int8, reflect.Int16, reflect.Int32:
		return map[string]any{"type": "integer", "format": "int32"}, nil
	case reflect.Uint, reflect.Uint64, reflect.Uintptr:
		return map[string]any{"type": "integer", "format": "int64", "minimum": 0}, nil
	case reflect.Uint8, reflect.Uint16, reflect.Uint32:
		return map[string]any{"type": "integer", "format": "int32", "minimum": 0}, nil
	case reflect.Float32:
		return map[string]any{"type": "number", "format": "float"}, nil
	case reflect.Float64:
		return map[string]any{"type": "number", "format": "double"}, nil
	case reflect.String:
		return map[string]any{"type": "string"}, nil
	case reflect.Slice, reflect.Array:
		// encoding/json base64-encodes []byte (including named byte slices),
		// but [N]byte arrays encode as JSON arrays of numbers.
		if t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Uint8 {
			return map[string]any{"type": "string", "format": "byte"}, nil
		}
		items, err := b.TypeSchema(t.Elem())
		if err != nil {
			return nil, err
		}
		return map[string]any{"type": "array", "items": items}, nil
	case reflect.Map:
		if t.Key().Kind() != reflect.String && !t.Key().Implements(textMarshaler) {
			return nil, fmt.Errorf("map key type %s is not a string", t.Key())
		}
		values, err := b.TypeSchema(t.Elem())
		if err != nil {
			return nil, err
		}
		return map[string]any{"type": "object", "additionalProperties": values}, nil
	case reflect.Interface:
		return map[string]any{}, nil
	case reflect.Struct:
		if t.Name() == "" {
			return b.structSchema(t)
		}
		return b.componentSchema(t)
	default:
		return nil, fmt.Errorf("unsupported Go type %s for OpenAPI schema", t)
	}
}

func (b *Builder) componentSchema(t reflect.Type) (map[string]any, error) {
	if name, ok := b.TypeNames[t]; ok {
		return map[string]any{"$ref": "#/components/schemas/" + name}, nil
	}
	base := sanitizeComponentName(t)
	name := base
	if existing, ok := b.Names[name]; ok && existing != t {
		pkgBase := path.Base(t.PkgPath())
		if pkgBase != "." && pkgBase != "" {
			name = sanitizeName(pkgBase) + "_" + base
		}
		for i := 2; ; i++ {
			if existing, ok := b.Names[name]; !ok || existing == t {
				break
			}
			name = fmt.Sprintf("%s_%d", base, i)
		}
	}
	b.TypeNames[t] = name
	b.Names[name] = t
	schema, err := b.structSchema(t)
	if err != nil {
		delete(b.TypeNames, t)
		delete(b.Names, name)
		return nil, err
	}
	b.Schemas[name] = schema
	return map[string]any{"$ref": "#/components/schemas/" + name}, nil
}

func (b *Builder) structSchema(t reflect.Type) (map[string]any, error) {
	cols, err := b.structFields(t)
	if err != nil {
		return nil, err
	}
	props := make(map[string]any, len(cols))
	var required []string
	for _, f := range cols {
		props[f.Name] = f.Schema
		if f.Required {
			required = append(required, f.Name)
		}
	}
	out := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		out["required"] = required
	}
	return out, nil
}

type fieldCandidate struct {
	depth  int
	tagged bool
	order  int
	field  fieldInfo
}

func (b *Builder) structFields(t reflect.Type) ([]fieldInfo, error) {
	candidates := map[string][]fieldCandidate{}
	order := 0
	var walk func(rt reflect.Type, depth int, stack map[reflect.Type]bool) error
	walk = func(rt reflect.Type, depth int, stack map[reflect.Type]bool) error {
		rt, err := derefType(rt)
		if err != nil {
			return err
		}
		if rt.Kind() != reflect.Struct || stack[rt] {
			return nil
		}
		stack[rt] = true
		defer delete(stack, rt)
		for i := range rt.NumField() {
			sf := rt.Field(i)
			if skipUnexportedField(sf) {
				continue
			}
			parsedName, opts := parseTag(sf.Tag.Get("json"))
			if parsedName == "-" {
				continue
			}
			// Match encoding/json: an anonymous struct is promoted whenever
			// the parsed tag name is empty, including option-only tags such
			// as `json:",omitempty"`.
			if sf.Anonymous && parsedName == "" {
				ft, err := derefType(sf.Type)
				if err != nil {
					return err
				}
				if ft.Kind() == reflect.Struct && ft != reflect.TypeOf(time.Time{}) {
					if err := walk(ft, depth+1, stack); err != nil {
						return err
					}
					continue
				}
			}
			name := parsedName
			if name == "" {
				name = sf.Name
			}
			fieldType := sf.Type
			schema, err := b.TypeSchema(fieldType)
			if err != nil {
				return fmt.Errorf("field %s.%s: %w", rt.Name(), sf.Name, err)
			}
			required := applyBinding(schema, sf.Tag.Get("binding"))
			desc := strings.TrimSpace(sf.Tag.Get("doc"))
			var example any
			if ex := strings.TrimSpace(sf.Tag.Get("example")); ex != "" {
				example = exampleValue(fieldType, ex, true)
			}
			schema = annotateSchema(schema, desc, example)
			_ = opts
			candidates[name] = append(candidates[name], fieldCandidate{
				depth:  depth,
				tagged: parsedName != "",
				order:  order,
				field: fieldInfo{
					Name:        name,
					Description: desc,
					Required:    required,
					Schema:      schema,
				},
			})
			order++
		}
		return nil
	}
	if err := walk(t, 0, map[reflect.Type]bool{}); err != nil {
		return nil, err
	}
	resolved := make([]fieldCandidate, 0, len(candidates))
	for _, list := range candidates {
		minDepth := list[0].depth
		for _, c := range list[1:] {
			if c.depth < minDepth {
				minDepth = c.depth
			}
		}
		atMin := make([]fieldCandidate, 0, len(list))
		for _, c := range list {
			if c.depth == minDepth {
				atMin = append(atMin, c)
			}
		}
		if len(atMin) > 1 {
			tagged := make([]fieldCandidate, 0, len(atMin))
			for _, c := range atMin {
				if c.tagged {
					tagged = append(tagged, c)
				}
			}
			if len(tagged) > 0 {
				atMin = tagged
			}
		}
		// Equal-depth ambiguous fields are omitted, matching encoding/json.
		if len(atMin) == 1 {
			resolved = append(resolved, atMin[0])
		}
	}
	sort.Slice(resolved, func(i, j int) bool { return resolved[i].order < resolved[j].order })
	out := make([]fieldInfo, len(resolved))
	for i, c := range resolved {
		out[i] = c.field
	}
	return out, nil
}

// QueryParameters reflects a query model struct (or pointer to struct) into
// query parameters. Field names prefer query > form > json > Go field name.
func (b *Builder) QueryParameters(model any) ([]QueryParameter, error) {
	t, err := derefType(reflect.TypeOf(model))
	if err != nil {
		return nil, err
	}
	if t == nil || t.Kind() != reflect.Struct {
		return nil, fmt.Errorf("query model must be a struct, got %v", t)
	}
	fields, err := b.structFieldsForQuery(t)
	if err != nil {
		return nil, err
	}
	params := make([]QueryParameter, 0, len(fields))
	for _, f := range fields {
		params = append(params, QueryParameter{
			Name:        f.Name,
			Description: f.Description,
			Required:    f.Required,
			Schema:      f.Schema,
		})
	}
	return params, nil
}

func (b *Builder) structFieldsForQuery(t reflect.Type) ([]fieldInfo, error) {
	var out []fieldInfo
	seen := map[string]bool{}
	var walk func(rt reflect.Type, stack map[reflect.Type]bool) error
	walk = func(rt reflect.Type, stack map[reflect.Type]bool) error {
		rt, err := derefType(rt)
		if err != nil {
			return err
		}
		if rt.Kind() != reflect.Struct || stack[rt] {
			return nil
		}
		stack[rt] = true
		defer delete(stack, rt)
		for i := range rt.NumField() {
			sf := rt.Field(i)
			if skipUnexportedField(sf) {
				continue
			}
			name := firstTagName(sf.Tag.Get("query"), sf.Tag.Get("form"), sf.Tag.Get("json"))
			if name == "-" {
				continue
			}
			if sf.Anonymous && name == "" {
				ft, err := derefType(sf.Type)
				if err != nil {
					return err
				}
				if ft.Kind() == reflect.Struct && ft != reflect.TypeOf(time.Time{}) {
					if err := walk(ft, stack); err != nil {
						return err
					}
					continue
				}
			}
			if name == "" {
				name = sf.Name
			}
			schema, err := b.TypeSchema(sf.Type)
			if err != nil {
				return fmt.Errorf("query field %s.%s: %w", rt.Name(), sf.Name, err)
			}
			required := applyBinding(schema, sf.Tag.Get("binding"))
			desc := strings.TrimSpace(sf.Tag.Get("doc"))
			var example any
			if ex := strings.TrimSpace(sf.Tag.Get("example")); ex != "" {
				example = exampleValue(sf.Type, ex, false)
			}
			schema = annotateSchema(schema, desc, example)
			if seen[name] {
				continue
			}
			seen[name] = true
			out = append(out, fieldInfo{Name: name, Description: desc, Required: required, Schema: schema})
		}
		return nil
	}
	if err := walk(t, map[reflect.Type]bool{}); err != nil {
		return nil, err
	}
	return out, nil
}

// derefType strips pointer types and rejects self-referential pointer chains
// such as `type P *P`.
func derefType(t reflect.Type) (reflect.Type, error) {
	seen := map[reflect.Type]bool{}
	for t != nil && t.Kind() == reflect.Pointer {
		if seen[t] {
			return nil, fmt.Errorf("recursive type %s is not supported", t)
		}
		seen[t] = true
		t = t.Elem()
	}
	return t, nil
}

// skipUnexportedField mirrors encoding/json: unexported non-embedded fields are
// ignored, and unexported embedded fields are promoted only when their type
// (after dereferencing pointers) is a struct.
func skipUnexportedField(sf reflect.StructField) bool {
	if sf.PkgPath == "" {
		return false
	}
	if !sf.Anonymous {
		return true
	}
	ft, err := derefType(sf.Type)
	if err != nil {
		return true
	}
	return ft.Kind() != reflect.Struct
}

func nullableSchema(s map[string]any) map[string]any {
	if s == nil {
		return map[string]any{"nullable": true}
	}
	if _, ok := s["$ref"]; ok {
		return map[string]any{"allOf": []any{s}, "nullable": true}
	}
	out := make(map[string]any, len(s)+1)
	for k, v := range s {
		out[k] = v
	}
	out["nullable"] = true
	return out
}

func parseTag(tag string) (name string, opts []string) {
	if tag == "" {
		return "", nil
	}
	parts := strings.Split(tag, ",")
	return parts[0], parts[1:]
}

func firstTagName(tags ...string) string {
	for _, tag := range tags {
		name, _ := parseTag(tag)
		if name != "" {
			return name
		}
	}
	return ""
}

func sanitizeComponentName(t reflect.Type) string {
	return sanitizeName(t.Name())
}

func sanitizeName(name string) string {
	if name == "" {
		name = "Object"
	}
	var b strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		out = "Object"
	}
	if out[0] >= '0' && out[0] <= '9' {
		out = "_" + out
	}
	return out
}

// exampleValue converts an example tag string to the JSON value matching the
// field type. With parseRawJSON, raw JSON fields parse the tag as JSON
// (keeping number literals exact and preserving an explicit null) and fall
// back to the raw string when it is not valid JSON; query parameters pass
// false because their wire values are strings.
func exampleValue(t reflect.Type, raw string, parseRawJSON bool) any {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if parseRawJSON && isJSONRawMessage(t) {
		dec := json.NewDecoder(strings.NewReader(raw))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err == nil {
			var extra any
			if err := dec.Decode(&extra); err == io.EOF {
				if v == nil {
					return json.RawMessage("null")
				}
				return v
			}
		}
		return raw
	}
	switch t.Kind() {
	case reflect.Bool:
		if v, err := strconv.ParseBool(raw); err == nil {
			return v
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil {
			return v
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if v, err := strconv.ParseUint(raw, 10, 64); err == nil {
			return v
		}
	case reflect.Float32, reflect.Float64:
		if v, err := strconv.ParseFloat(raw, 64); err == nil {
			return v
		}
	case reflect.String:
		return raw
	}
	if t == reflect.TypeOf(time.Time{}) {
		if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
			return parsed.Format(time.RFC3339)
		}
	}
	return raw
}

// applyBinding maps go-playground/validator rules from the binding tag onto the
// schema and reports whether the field is required. Unknown rules are ignored.
func applyBinding(schema map[string]any, tag string) bool {
	if strings.TrimSpace(tag) == "" {
		return false
	}
	required := false
	typeName, _ := schema["type"].(string)
	for _, raw := range strings.Split(tag, ",") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		key, val, hasVal := strings.Cut(raw, "=")
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		switch key {
		case "required":
			required = true
		case "omitempty":
		case "email":
			schema["format"] = "email"
		case "url":
			schema["format"] = "uri"
		case "uuid", "uuid3", "uuid4", "uuid5":
			schema["format"] = "uuid"
		case "numeric":
			// Match go-playground/validator numericRegexString.
			schema["pattern"] = `^[-+]?[0-9]+(?:\.[0-9]+)?$`
		case "alpha":
			schema["pattern"] = `^[A-Za-z]+$`
		case "alphanum":
			schema["pattern"] = `^[A-Za-z0-9]+$`
		case "min", "max", "len", "gte", "lte", "gt", "lt":
			if !hasVal {
				continue
			}
			applyBound(schema, typeName, key, val)
		case "oneof":
			if !hasVal {
				continue
			}
			parts := strings.Fields(val)
			if len(parts) > 0 {
				enum := make([]any, 0, len(parts))
				for _, p := range parts {
					enum = append(enum, convertEnumValue(typeName, p))
				}
				schema["enum"] = enum
			}
		}
	}
	return required
}

func applyBound(schema map[string]any, typeName, key, val string) {
	switch typeName {
	case "string":
		n, err := strconv.Atoi(val)
		if err != nil {
			return
		}
		switch key {
		case "min":
			schema["minLength"] = n
		case "max":
			schema["maxLength"] = n
		case "len":
			schema["minLength"] = n
			schema["maxLength"] = n
		case "gte":
			schema["minLength"] = n
		case "lte":
			schema["maxLength"] = n
		case "gt":
			schema["minLength"] = n + 1
		case "lt":
			if n > 0 {
				schema["maxLength"] = n - 1
			}
		}
	case "integer", "number":
		f, err := strconv.ParseFloat(val, 64)
		if err != nil {
			return
		}
		if typeName == "integer" {
			f = float64(int64(f))
		}
		switch key {
		case "min", "gte":
			schema["minimum"] = f
		case "max", "lte":
			schema["maximum"] = f
		case "gt":
			schema["minimum"] = f
			schema["exclusiveMinimum"] = true
		case "lt":
			schema["maximum"] = f
			schema["exclusiveMaximum"] = true
		case "len":
			n := int64(f)
			schema["minimum"] = n
			schema["maximum"] = n
		}
	case "array":
		n, err := strconv.Atoi(val)
		if err != nil {
			return
		}
		switch key {
		case "min":
			schema["minItems"] = n
		case "max":
			schema["maxItems"] = n
		case "len":
			schema["minItems"] = n
			schema["maxItems"] = n
		case "gte":
			schema["minItems"] = n
		case "lte":
			schema["maxItems"] = n
		case "gt":
			schema["minItems"] = n + 1
		case "lt":
			if n > 0 {
				schema["maxItems"] = n - 1
			}
		}
	case "object":
		n, err := strconv.Atoi(val)
		if err != nil {
			return
		}
		switch key {
		case "min", "gte":
			schema["minProperties"] = n
		case "max", "lte":
			schema["maxProperties"] = n
		case "len":
			schema["minProperties"] = n
			schema["maxProperties"] = n
		}
	}
}

// annotateSchema applies description/example metadata. OpenAPI 3.0 Reference
// Objects ignore sibling properties, so a $ref schema is wrapped in allOf
// before annotations are attached.
func annotateSchema(schema map[string]any, desc string, example any) map[string]any {
	if desc == "" && example == nil {
		return schema
	}
	if _, isRef := schema["$ref"]; isRef {
		schema = map[string]any{"allOf": []any{schema}}
	}
	if desc != "" {
		schema["description"] = desc
	}
	if example != nil {
		schema["example"] = example
	}
	return schema
}

func convertEnumValue(typeName, raw string) any {
	switch typeName {
	case "integer":
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil {
			return v
		}
	case "number":
		if v, err := strconv.ParseFloat(raw, 64); err == nil {
			return v
		}
	case "boolean":
		if v, err := strconv.ParseBool(raw); err == nil {
			return v
		}
	}
	return raw
}
