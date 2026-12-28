package schema

import (
	"encoding/json"
	neturl "net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

type schemaCustomText struct{}

func (schemaCustomText) MarshalText() ([]byte, error) { return []byte("x"), nil }

type schemaPtrText struct{}

func (*schemaPtrText) MarshalText() ([]byte, error) { return nil, nil }

type schemaLeaf struct {
	Value string `json:"value"`
}

type schemaNode struct {
	Name     string       `json:"name"`
	Next     *schemaNode  `json:"next,omitempty"`
	Children []schemaNode `json:"children,omitempty"`
}

type schemaTree []schemaTree
type schemaTreeMap map[string]schemaTreeMap
type schemaPtrLoop *schemaPtrLoop
type schemaHidden int
type schemaHiddenPtr int

type URL struct {
	Local string `json:"local"`
}

// ErrorEnvelope intentionally collides with the reserved standard component.
type ErrorEnvelope struct {
	Detail string `json:"detail"`
}

func mustObject(t *testing.T, value any) map[string]any {
	t.Helper()
	obj, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("value is %T (%#v), want map[string]any", value, value)
	}
	return obj
}

func fieldSchema(t *testing.T, schema map[string]any, name string) map[string]any {
	t.Helper()
	props := mustObject(t, schema["properties"])
	field, ok := props[name]
	if !ok {
		t.Fatalf("property %q missing from %#v", name, props)
	}
	return mustObject(t, field)
}

func refOf(t *testing.T, schema map[string]any) string {
	t.Helper()
	ref, ok := schema["$ref"].(string)
	if !ok {
		t.Fatalf("schema has no $ref: %#v", schema)
	}
	return ref
}

func TestSchema(t *testing.T) {
	t.Run("basic types pointers and containers", func(t *testing.T) {
		type basicModel struct {
			Str   string                `json:"str"`
			Bool  bool                  `json:"bool"`
			I     int                   `json:"i"`
			I8    int8                  `json:"i8"`
			Uint  uint                  `json:"uint"`
			U8    uint8                 `json:"u8"`
			F32   float32               `json:"f32"`
			F64   float64               `json:"f64"`
			At    time.Time             `json:"at"`
			AtPtr *time.Time            `json:"at_ptr"`
			Buf   []byte                `json:"buf"`
			Arr   [3]byte               `json:"arr"`
			List  []schemaLeaf          `json:"list"`
			Fixed [2]string             `json:"fixed"`
			Dict  map[string]schemaLeaf `json:"dict"`
			Ptr   *schemaLeaf           `json:"ptr"`
			Text  schemaCustomText      `json:"text"`
			PText *schemaPtrText        `json:"ptext"`
			Anon  struct {
				X int `json:"x"`
			} `json:"anon"`
			Any any `json:"any"`
		}
		b := NewBuilder()
		raw, err := b.ModelSchema(basicModel{})
		if err != nil {
			t.Fatalf("ModelSchema: %v", err)
		}
		schema := mustObject(t, raw)
		if refOf(t, schema) != "#/components/schemas/basicModel" {
			t.Fatalf("top-level ref = %v", schema)
		}
		component := mustObject(t, b.Schemas["basicModel"])

		cases := []struct {
			field string
			want  map[string]any
		}{
			{"str", map[string]any{"type": "string"}},
			{"bool", map[string]any{"type": "boolean"}},
			{"i", map[string]any{"type": "integer", "format": "int64"}},
			{"i8", map[string]any{"type": "integer", "format": "int32"}},
			{"uint", map[string]any{"type": "integer", "format": "int64", "minimum": 0}},
			{"u8", map[string]any{"type": "integer", "format": "int32", "minimum": 0}},
			{"f32", map[string]any{"type": "number", "format": "float"}},
			{"f64", map[string]any{"type": "number", "format": "double"}},
			{"at", map[string]any{"type": "string", "format": "date-time"}},
			{"at_ptr", map[string]any{"type": "string", "format": "date-time", "nullable": true}},
			{"buf", map[string]any{"type": "string", "format": "byte"}},
			{"arr", map[string]any{"type": "array", "items": map[string]any{"type": "integer", "format": "int32", "minimum": 0}}},
			{"fixed", map[string]any{"type": "array", "items": map[string]any{"type": "string"}}},
			{"text", map[string]any{"type": "string"}},
			{"ptext", map[string]any{"type": "string", "nullable": true}},
			{"anon", map[string]any{"type": "object", "properties": map[string]any{"x": map[string]any{"type": "integer", "format": "int64"}}}},
			{"any", map[string]any{}},
		}
		for _, tc := range cases {
			got := fieldSchema(t, component, tc.field)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s = %#v, want %#v", tc.field, got, tc.want)
			}
		}

		list := fieldSchema(t, component, "list")
		if list["type"] != "array" || refOf(t, mustObject(t, list["items"])) != "#/components/schemas/schemaLeaf" {
			t.Fatalf("list = %#v", list)
		}
		dict := fieldSchema(t, component, "dict")
		if dict["type"] != "object" || refOf(t, mustObject(t, dict["additionalProperties"])) != "#/components/schemas/schemaLeaf" {
			t.Fatalf("dict = %#v", dict)
		}
		ptr := fieldSchema(t, component, "ptr")
		if ptr["nullable"] != true {
			t.Fatalf("ptr = %#v", ptr)
		}
		allOf := mustObject(t, ptr["allOf"].([]any)[0])
		if refOf(t, allOf) != "#/components/schemas/schemaLeaf" {
			t.Fatalf("ptr allOf = %#v", allOf)
		}

		// Top-level pointer models are dereferenced, not marked nullable.
		top, err := NewBuilder().ModelSchema(&schemaLeaf{})
		if err != nil {
			t.Fatalf("ModelSchema pointer: %v", err)
		}
		topSchema := mustObject(t, top)
		if _, nullable := topSchema["nullable"]; nullable || refOf(t, topSchema) != "#/components/schemas/schemaLeaf" {
			t.Fatalf("top-level pointer schema = %#v", topSchema)
		}

		// Top-level anonymous struct is inlined.
		b2 := NewBuilder()
		inline, err := b2.ModelSchema(struct {
			N int `json:"n"`
		}{})
		if err != nil {
			t.Fatalf("ModelSchema anon: %v", err)
		}
		inlineSchema := mustObject(t, inline)
		if inlineSchema["type"] != "object" || len(b2.Schemas) != 0 {
			t.Fatalf("inline schema = %#v components = %#v", inlineSchema, b2.Schemas)
		}

		empty, err := NewBuilder().ModelSchema(nil)
		if err != nil {
			t.Fatalf("ModelSchema nil: %v", err)
		}
		if got := mustObject(t, empty); len(got) != 0 {
			t.Fatalf("nil model schema = %#v", got)
		}
	})

	t.Run("recursive structs terminate", func(t *testing.T) {
		b := NewBuilder()
		raw, err := b.ModelSchema(schemaNode{})
		if err != nil {
			t.Fatalf("ModelSchema: %v", err)
		}
		if refOf(t, mustObject(t, raw)) != "#/components/schemas/schemaNode" {
			t.Fatalf("node ref = %#v", raw)
		}
		if len(b.Schemas) != 1 {
			t.Fatalf("components = %#v", b.Schemas)
		}
		component := mustObject(t, b.Schemas["schemaNode"])
		next := fieldSchema(t, component, "next")
		if next["nullable"] != true {
			t.Fatalf("next = %#v", next)
		}
		children := fieldSchema(t, component, "children")
		items := mustObject(t, children["items"])
		if refOf(t, items) != "#/components/schemas/schemaNode" {
			t.Fatalf("children items = %#v", items)
		}
	})

	t.Run("recursive named containers and pointers return errors", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			model any
		}{
			{"slice", schemaTree{}},
			{"map", schemaTreeMap{}},
			{"pointer", schemaPtrLoop(nil)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := NewBuilder().ModelSchema(tc.model); err == nil || !strings.Contains(err.Error(), "recursive type") {
					t.Fatalf("ModelSchema error = %v, want recursive type error", err)
				}
			})
		}
		type holder struct {
			Items schemaTree `json:"items"`
		}
		if _, err := NewBuilder().ModelSchema(holder{}); err == nil || !strings.Contains(err.Error(), "holder.Items") || !strings.Contains(err.Error(), "recursive type") {
			t.Fatalf("field error = %v, want holder.Items recursive type error", err)
		}
		type ptrHolder struct {
			Loop schemaPtrLoop `json:"loop"`
		}
		if _, err := NewBuilder().ModelSchema(ptrHolder{}); err == nil || !strings.Contains(err.Error(), "ptrHolder.Loop") || !strings.Contains(err.Error(), "recursive type") {
			t.Fatalf("pointer field error = %v, want ptrHolder.Loop recursive type error", err)
		}
	})

	t.Run("unexported embedded non-struct fields match encoding/json", func(t *testing.T) {
		type model struct {
			schemaHidden
			*schemaHiddenPtr
			Name string `json:"name"`
		}
		b := NewBuilder()
		if _, err := b.ModelSchema(model{}); err != nil {
			t.Fatalf("ModelSchema: %v", err)
		}
		props := mustObject(t, mustObject(t, b.Schemas["model"])["properties"])
		for _, name := range []string{"schemaHidden", "schemaHiddenPtr"} {
			if _, ok := props[name]; ok {
				t.Fatalf("unexported embedded non-struct %q emitted: %#v", name, props)
			}
		}
		if _, ok := props["name"]; !ok {
			t.Fatalf("name missing: %#v", props)
		}

		type queryModel struct {
			schemaHidden
			Name string `query:"name"`
		}
		params, err := NewBuilder().QueryParameters(queryModel{})
		if err != nil {
			t.Fatalf("QueryParameters: %v", err)
		}
		if len(params) != 1 || params[0].Name != "name" {
			t.Fatalf("query params = %#v, want only name", params)
		}
	})

	t.Run("json dash unexported and doc example", func(t *testing.T) {
		type docModel struct {
			Name       string     `json:"name" doc:" 用户名 " example:"Alice" binding:"required,min=2,max=50"`
			Age        *int       `json:"age,omitempty" example:"28" binding:"gte=0,lte=150"`
			When       time.Time  `json:"when" example:"2026-01-02T03:04:05Z"`
			Note       schemaLeaf `json:"note" doc:"leaf ref"`
			Skip       string     `json:"-"`
			unexported string
		}
		b := NewBuilder()
		raw, err := b.ModelSchema(docModel{})
		if err != nil {
			t.Fatalf("ModelSchema: %v", err)
		}
		if refOf(t, mustObject(t, raw)) != "#/components/schemas/docModel" {
			t.Fatalf("ref = %#v", raw)
		}
		component := mustObject(t, b.Schemas["docModel"])
		props := mustObject(t, component["properties"])
		if _, ok := props["Skip"]; ok {
			t.Fatal("json:\"-\" field present")
		}
		if _, ok := props["unexported"]; ok {
			t.Fatal("unexported field present")
		}
		if _, ok := props["-"]; ok {
			t.Fatal("dash field present")
		}
		name := fieldSchema(t, component, "name")
		wantName := map[string]any{
			"type": "string", "description": "用户名", "example": "Alice",
			"minLength": 2, "maxLength": 50,
		}
		if !reflect.DeepEqual(name, wantName) {
			t.Fatalf("name = %#v, want %#v", name, wantName)
		}
		age := fieldSchema(t, component, "age")
		wantAge := map[string]any{
			"type": "integer", "format": "int64", "nullable": true, "example": int64(28),
			"minimum": float64(0), "maximum": float64(150),
		}
		if !reflect.DeepEqual(age, wantAge) {
			t.Fatalf("age = %#v, want %#v", age, wantAge)
		}
		when := fieldSchema(t, component, "when")
		if when["example"] != "2026-01-02T03:04:05Z" {
			t.Fatalf("when = %#v", when)
		}
		note := fieldSchema(t, component, "note")
		if note["description"] != "leaf ref" {
			t.Fatalf("note = %#v", note)
		}
		allOf, ok := note["allOf"].([]any)
		if !ok || len(allOf) != 1 || refOf(t, mustObject(t, allOf[0])) != "#/components/schemas/schemaLeaf" {
			t.Fatalf("note allOf = %#v", note)
		}
		required, ok := component["required"].([]string)
		if !ok || !reflect.DeepEqual(required, []string{"name"}) {
			t.Fatalf("required = %#v", component["required"])
		}
	})

	t.Run("embedded promotion and disambiguation", func(t *testing.T) {
		type base struct {
			Promoted string `json:"promoted"`
			Shared   string
		}
		type other struct {
			Shared string
		}
		type ptrEmbed struct {
			FromPtr string `json:"from_ptr"`
		}
		type holder struct {
			base
			other
			*ptrEmbed
			Own string `json:"own"`
		}
		b := NewBuilder()
		raw, err := b.ModelSchema(holder{})
		if err != nil {
			t.Fatalf("ModelSchema: %v", err)
		}
		if refOf(t, mustObject(t, raw)) != "#/components/schemas/holder" {
			t.Fatalf("ref = %#v", raw)
		}
		component := mustObject(t, b.Schemas["holder"])
		props := mustObject(t, component["properties"])
		for _, name := range []string{"promoted", "own", "from_ptr"} {
			if _, ok := props[name]; !ok {
				t.Errorf("promoted property %q missing: %#v", name, props)
			}
		}
		if _, ok := props["Shared"]; ok {
			t.Errorf("ambiguous embedded field was kept: %#v", props)
		}

		// Tagged field wins over untagged field with the same JSON name.
		type untagged struct {
			Name string
		}
		type tagged struct {
			Name string `json:"Name"`
		}
		type taggedHolder struct {
			untagged
			tagged
		}
		b2 := NewBuilder()
		if _, err := b2.ModelSchema(taggedHolder{}); err != nil {
			t.Fatalf("ModelSchema tagged: %v", err)
		}
		props2 := mustObject(t, mustObject(t, b2.Schemas["taggedHolder"])["properties"])
		if _, ok := props2["Name"]; !ok || len(props2) != 1 {
			t.Fatalf("tagged holder props = %#v", props2)
		}

		// Shallower field beats deeper embedded field.
		type shallowBase struct {
			Code string `json:"code"`
		}
		type shallowMid struct {
			shallowBase
			Mid string `json:"mid"`
		}
		type shallowTop struct {
			Code string `json:"code"`
			shallowMid
		}
		b3 := NewBuilder()
		if _, err := b3.ModelSchema(shallowTop{}); err != nil {
			t.Fatalf("ModelSchema shallow: %v", err)
		}
		code := fieldSchema(t, mustObject(t, b3.Schemas["shallowTop"]), "code")
		if code["type"] != "string" {
			t.Fatalf("code = %#v", code)
		}

		// An anonymous embedded struct with an explicit json name is a field,
		// while option-only tags still promote.
		type optionTagged struct {
			Inner string `json:"inner"`
		}
		type explicitHolder struct {
			optionTagged `json:"wrapped"`
			base         `json:",omitempty"`
		}
		b4 := NewBuilder()
		if _, err := b4.ModelSchema(explicitHolder{}); err != nil {
			t.Fatalf("ModelSchema explicit: %v", err)
		}
		props4 := mustObject(t, mustObject(t, b4.Schemas["explicitHolder"])["properties"])
		if _, ok := props4["wrapped"]; !ok {
			t.Errorf("named embed missing: %#v", props4)
		}
		if _, ok := props4["promoted"]; !ok {
			t.Errorf("option-only tagged embed not promoted: %#v", props4)
		}
	})

	t.Run("binding rules", func(t *testing.T) {
		type bindingModel struct {
			S      string            `json:"s" binding:"required,email"`
			U      string            `json:"u" binding:"url"`
			ID     string            `json:"id" binding:"uuid"`
			N      string            `json:"n" binding:"numeric"`
			Al     string            `json:"al" binding:"alpha"`
			An     string            `json:"an" binding:"alphanum"`
			Len    string            `json:"len" binding:"len=4"`
			GtS    string            `json:"gt_s" binding:"gt=3,lt=10"`
			Min    int               `json:"min" binding:"min=1,max=10"`
			Gte    int32             `json:"gte" binding:"gte=2,lte=8"`
			Gt     float64           `json:"gt" binding:"gt=0.5,lt=9.5"`
			Enum   int               `json:"enum" binding:"oneof=1 2 3"`
			EnumS  string            `json:"enum_s" binding:"oneof=a b"`
			Items  []string          `json:"items" binding:"min=1,max=5"`
			GtArr  []int             `json:"gt_arr" binding:"gt=2"`
			Obj    map[string]string `json:"obj" binding:"min=1,max=3"`
			Mobile string            `json:"mobile" binding:"mobile"`
			Custom string            `json:"custom" binding:"id_card,my_custom_rule"`
			Omit   string            `json:"omit" binding:"omitempty"`
		}
		b := NewBuilder()
		if _, err := b.ModelSchema(bindingModel{}); err != nil {
			t.Fatalf("ModelSchema: %v", err)
		}
		component := mustObject(t, b.Schemas["bindingModel"])
		want := map[string]map[string]any{
			"s":      {"type": "string", "format": "email"},
			"u":      {"type": "string", "format": "uri"},
			"id":     {"type": "string", "format": "uuid"},
			"n":      {"type": "string", "pattern": `^[-+]?[0-9]+(?:\.[0-9]+)?$`},
			"al":     {"type": "string", "pattern": `^[A-Za-z]+$`},
			"an":     {"type": "string", "pattern": `^[A-Za-z0-9]+$`},
			"len":    {"type": "string", "minLength": 4, "maxLength": 4},
			"gt_s":   {"type": "string", "minLength": 4, "maxLength": 9},
			"min":    {"type": "integer", "format": "int64", "minimum": float64(1), "maximum": float64(10)},
			"gte":    {"type": "integer", "format": "int32", "minimum": float64(2), "maximum": float64(8)},
			"gt":     {"type": "number", "format": "double", "minimum": 0.5, "exclusiveMinimum": true, "maximum": 9.5, "exclusiveMaximum": true},
			"enum":   {"type": "integer", "format": "int64", "enum": []any{int64(1), int64(2), int64(3)}},
			"enum_s": {"type": "string", "enum": []any{"a", "b"}},
			"items":  {"type": "array", "items": map[string]any{"type": "string"}, "minItems": 1, "maxItems": 5},
			"gt_arr": {"type": "array", "items": map[string]any{"type": "integer", "format": "int64"}, "minItems": 3},
			"obj":    {"type": "object", "additionalProperties": map[string]any{"type": "string"}, "minProperties": 1, "maxProperties": 3},
			"mobile": {"type": "string"},
			"custom": {"type": "string"},
			"omit":   {"type": "string"},
		}
		for field, wantSchema := range want {
			got := fieldSchema(t, component, field)
			if !reflect.DeepEqual(got, wantSchema) {
				t.Errorf("%s = %#v, want %#v", field, got, wantSchema)
			}
		}
		required, ok := component["required"].([]string)
		if !ok || !reflect.DeepEqual(required, []string{"s"}) {
			t.Fatalf("required = %#v", component["required"])
		}
	})

	t.Run("reserved and colliding component names", func(t *testing.T) {
		type reservedModel struct {
			Err ErrorEnvelope `json:"err"`
		}
		b := NewBuilder()
		raw, err := b.ModelSchema(reservedModel{})
		if err != nil {
			t.Fatalf("ModelSchema reserved: %v", err)
		}
		modelRef := refOf(t, mustObject(t, raw))
		reservedProps := mustObject(t, mustObject(t, b.Schemas[strings.TrimPrefix(modelRef, "#/components/schemas/")])["properties"])
		ref := refOf(t, mustObject(t, reservedProps["err"]))
		if ref == "#/components/schemas/ErrorEnvelope" {
			t.Fatalf("user DTO kept reserved component name: %s", ref)
		}
		if _, ok := b.Schemas["ErrorEnvelope"]; ok {
			t.Fatal("reserved ErrorEnvelope component was overwritten")
		}
		renamed := strings.TrimPrefix(ref, "#/components/schemas/")
		component := mustObject(t, b.Schemas[renamed])
		if _, ok := mustObject(t, component["properties"])["detail"]; !ok {
			t.Fatalf("renamed component missing detail: %#v", component)
		}

		type collisionModel struct {
			Local URL        `json:"local"`
			Net   neturl.URL `json:"net"`
		}
		b2 := NewBuilder()
		raw2, err := b2.ModelSchema(collisionModel{})
		if err != nil {
			t.Fatalf("ModelSchema collision: %v", err)
		}
		collisionRef := refOf(t, mustObject(t, raw2))
		props2 := mustObject(t, mustObject(t, b2.Schemas[strings.TrimPrefix(collisionRef, "#/components/schemas/")])["properties"])
		localRef := refOf(t, mustObject(t, props2["local"]))
		netRef := refOf(t, mustObject(t, props2["net"]))
		if localRef == netRef {
			t.Fatalf("colliding types share component ref %q", localRef)
		}
		localName := strings.TrimPrefix(localRef, "#/components/schemas/")
		netName := strings.TrimPrefix(netRef, "#/components/schemas/")
		if _, ok := mustObject(t, b2.Schemas[localName])["properties"]; !ok {
			t.Fatalf("local component %q missing: %#v", localName, b2.Schemas)
		}
		netProps := mustObject(t, mustObject(t, b2.Schemas[netName])["properties"])
		if _, ok := netProps["Scheme"]; !ok {
			t.Fatalf("net/url.URL component %q = %#v", netName, b2.Schemas[netName])
		}
	})

	t.Run("query parameters", func(t *testing.T) {
		type queryBase struct {
			Common string `query:"common"`
		}
		type queryModel struct {
			queryBase
			Q        string `query:"q" form:"f" json:"j" doc:"search" example:"abc" binding:"required,max=50"`
			F        string `form:"fname" json:"jname"`
			J        string `json:"jonly"`
			Plain    string
			Dash     string `query:"-"`
			JSONDash string `json:"-"`
			Num      int    `query:"num" binding:"min=1"`
		}
		b := NewBuilder()
		params, err := b.QueryParameters(queryModel{})
		if err != nil {
			t.Fatalf("QueryParameters: %v", err)
		}
		names := make([]string, 0, len(params))
		byName := make(map[string]QueryParameter, len(params))
		for _, p := range params {
			names = append(names, p.Name)
			byName[p.Name] = p
		}
		wantNames := []string{"common", "q", "fname", "jonly", "Plain", "num"}
		if !reflect.DeepEqual(names, wantNames) {
			t.Fatalf("query names = %v, want %v", names, wantNames)
		}
		q := byName["q"]
		if q.Description != "search" || !q.Required {
			t.Fatalf("q parameter = %#v", q)
		}
		qSchema := mustObject(t, q.Schema)
		wantQ := map[string]any{"type": "string", "description": "search", "example": "abc", "maxLength": 50}
		if !reflect.DeepEqual(qSchema, wantQ) {
			t.Fatalf("q schema = %#v, want %#v", qSchema, wantQ)
		}
		num := byName["num"]
		if num.Required {
			t.Fatalf("num should not be required: %#v", num)
		}
		if got := mustObject(t, num.Schema); got["minimum"] != float64(1) {
			t.Fatalf("num schema = %#v", got)
		}

		// Pointer to struct is accepted and yields the same parameters.
		ptrParams, err := NewBuilder().QueryParameters(&queryModel{})
		if err != nil {
			t.Fatalf("QueryParameters pointer: %v", err)
		}
		if len(ptrParams) != len(params) {
			t.Fatalf("pointer params len = %d", len(ptrParams))
		}

		for _, bad := range []any{nil, "string", 42, []string{"x"}, map[string]string{}} {
			if _, err := NewBuilder().QueryParameters(bad); err == nil {
				t.Errorf("QueryParameters(%#v) should error", bad)
			}
		}

		type badQuery struct {
			schemaHidden
			Ch chan int `query:"ch"`
		}
		if _, err := NewBuilder().QueryParameters(badQuery{}); err == nil || !strings.Contains(err.Error(), "badQuery.Ch") {
			t.Fatalf("unsupported query field error = %v", err)
		}
		if _, err := NewBuilder().QueryParameters(schemaTree{}); err == nil || !strings.Contains(err.Error(), "query model must be a struct") {
			t.Fatalf("recursive slice query model error = %v", err)
		}

		type rawQueryModel struct {
			Query json.RawMessage `query:"qraw" example:"{\"id\":1}"`
			Form  json.RawMessage `form:"fraw" example:"[1,2]"`
			JSON  json.RawMessage `json:"jraw" example:"x"`
			Null  json.RawMessage `query:"nraw" example:"null"`
		}
		rawParams, err := NewBuilder().QueryParameters(rawQueryModel{})
		if err != nil {
			t.Fatalf("QueryParameters raw: %v", err)
		}
		wantRaw := map[string]string{"qraw": `{"id":1}`, "fraw": "[1,2]", "jraw": "x", "nraw": "null"}
		if len(rawParams) != len(wantRaw) {
			t.Fatalf("raw params = %#v", rawParams)
		}
		for _, p := range rawParams {
			want, ok := wantRaw[p.Name]
			if !ok {
				t.Fatalf("unexpected raw param %q", p.Name)
			}
			if got := mustObject(t, p.Schema); !reflect.DeepEqual(got, map[string]any{"example": want}) {
				t.Errorf("raw param %s schema = %#v, want raw string example %q", p.Name, got, want)
			}
		}
	})

	t.Run("json raw message stays open", func(t *testing.T) {
		type model struct {
			Raw      json.RawMessage  `json:"raw" example:"{\"id\":1,\"ok\":true}"`
			RawPtr   *json.RawMessage `json:"raw_ptr" example:"[1,\"x\"]"`
			Bad      json.RawMessage  `json:"bad" example:"{not json"`
			Null     json.RawMessage  `json:"null" example:"null"`
			Trailing json.RawMessage  `json:"trailing" example:"1 2"`
			Num      json.Number      `json:"num"`
		}
		b := NewBuilder()
		if _, err := b.ModelSchema(model{}); err != nil {
			t.Fatalf("ModelSchema: %v", err)
		}
		component := mustObject(t, b.Schemas["model"])
		for _, tc := range []struct {
			field string
			want  map[string]any
		}{
			{"raw", map[string]any{"example": map[string]any{"id": json.Number("1"), "ok": true}}},
			{"raw_ptr", map[string]any{"nullable": true, "example": []any{json.Number("1"), "x"}}},
			{"bad", map[string]any{"example": "{not json"}},
			{"null", map[string]any{"example": json.RawMessage("null")}},
			{"trailing", map[string]any{"example": "1 2"}},
			{"num", map[string]any{"type": "number"}},
		} {
			if got := fieldSchema(t, component, tc.field); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s = %#v, want %#v", tc.field, got, tc.want)
			}
		}
		encoded, err := json.Marshal(component)
		if err != nil {
			t.Fatalf("Marshal component: %v", err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			t.Fatalf("Unmarshal component: %v", err)
		}
		nullField := mustObject(t, mustObject(t, decoded["properties"])["null"])
		if ex, ok := nullField["example"]; !ok || ex != nil {
			t.Errorf("null example = %#v (present=%v), want explicit JSON null", ex, ok)
		}
		for _, model := range []any{json.RawMessage{}, (*json.RawMessage)(nil)} {
			got, err := NewBuilder().ModelSchema(model)
			if err != nil {
				t.Fatalf("ModelSchema(%T): %v", model, err)
			}
			if schema := mustObject(t, got); len(schema) != 0 {
				t.Errorf("ModelSchema(%T) = %#v, want open schema", model, schema)
			}
		}
	})

	t.Run("unsupported types report field path", func(t *testing.T) {
		type badModel struct {
			In chan int `json:"in"`
		}
		if _, err := NewBuilder().ModelSchema(badModel{}); err == nil || !strings.Contains(err.Error(), "badModel.In") {
			t.Fatalf("chan field error = %v", err)
		}
		type funcModel struct {
			Fn func() `json:"fn"`
		}
		if _, err := NewBuilder().ModelSchema(funcModel{}); err == nil || !strings.Contains(err.Error(), "funcModel.Fn") {
			t.Fatalf("func field error = %v", err)
		}
		type complexModel struct {
			C complex128 `json:"c"`
		}
		if _, err := NewBuilder().ModelSchema(complexModel{}); err == nil || !strings.Contains(err.Error(), "complexModel.C") {
			t.Fatalf("complex field error = %v", err)
		}
		if _, err := NewBuilder().TypeSchema(reflect.TypeOf(map[int]string{})); err == nil || !strings.Contains(err.Error(), "map key") {
			t.Fatalf("non-string map key error = %v", err)
		}
		type nestedBad struct {
			Inner func() `json:"inner"`
		}
		type outerBad struct {
			Nested nestedBad `json:"nested"`
		}
		err := func() error {
			_, err := NewBuilder().ModelSchema(outerBad{})
			return err
		}()
		if err == nil || !strings.Contains(err.Error(), "Inner") {
			t.Fatalf("nested unsupported error = %v", err)
		}
	})
}
