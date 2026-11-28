package yamlite

import (
	"reflect"
	"testing"
)

const spec = `openapi: 3.0.3   # comment after a value
info:
  title: "Orders API"
  version: '1.0'
  description: |
    Line one.
    Line two.
servers:
  - url: http://localhost:8080/api/v1
paths:
  /orders:
    post:
      operationId: createOrder
      tags: [orders, write]
      security:
        - bearerAuth: []
      requestBody:
        required: true
        content:
          application/json:
            schema:
              $ref: '#/components/schemas/NewOrder'
      responses:
        '201':
          description: Created
        "400": {description: Bad input}
  '/orders/{id}':
    get:
      parameters:
      - name: id
        in: path
        required: true
        schema: {type: integer, minimum: 1}
      responses:
        200:
          description: >
            Folded
            text
components:
  schemas:
    NewOrder:
      type: object
      required: [sku, qty]
      properties:
        sku: {type: string, minLength: 3}
        qty:
          type: integer
          minimum: 1
          maximum: 99
        note:
          type: string
          nullable: true
          enum:
            - gift
            - "rush: today"
`

func TestParsesOpenAPIShapes(t *testing.T) {
	v, err := Parse([]byte(spec))
	if err != nil {
		t.Fatal(err)
	}
	root := v.(map[string]any)
	get := func(path ...any) any {
		var cur any = root
		for _, p := range path {
			switch k := p.(type) {
			case string:
				cur = cur.(map[string]any)[k]
			case int:
				cur = cur.([]any)[k]
			}
		}
		return cur
	}
	checks := map[string][2]any{
		"version float":   {get("openapi"), "3.0.3"},
		"quoted title":    {get("info", "title"), "Orders API"},
		"single quoted":   {get("info", "version"), "1.0"},
		"literal block":   {get("info", "description"), "Line one.\nLine two.\n"},
		"server in seq":   {get("servers", 0, "url"), "http://localhost:8080/api/v1"},
		"flow seq":        {get("paths", "/orders", "post", "tags"), []any{"orders", "write"}},
		"empty flow seq":  {get("paths", "/orders", "post", "security", 0, "bearerAuth"), []any(nil)},
		"$ref":            {get("paths", "/orders", "post", "requestBody", "content", "application/json", "schema", "$ref"), "#/components/schemas/NewOrder"},
		"quoted key 201":  {get("paths", "/orders", "post", "responses", "201", "description"), "Created"},
		"flow map":        {get("paths", "/orders", "post", "responses", "400", "description"), "Bad input"},
		"seq same indent": {get("paths", "/orders/{id}", "get", "parameters", 0, "in"), "path"},
		"flow map ints":   {get("paths", "/orders/{id}", "get", "parameters", 0, "schema", "minimum"), 1},
		"bare int key":    {get("paths", "/orders/{id}", "get", "responses", "200", "description"), "Folded text\n"},
		"required flow":   {get("components", "schemas", "NewOrder", "required"), []any{"sku", "qty"}},
		"bool":            {get("components", "schemas", "NewOrder", "properties", "note", "nullable"), true},
		"colon in quoted": {get("components", "schemas", "NewOrder", "properties", "note", "enum", 1), "rush: today"},
		"nested int":      {get("components", "schemas", "NewOrder", "properties", "qty", "maximum"), 99},
	}
	for name, c := range checks {
		if !reflect.DeepEqual(c[0], c[1]) {
			t.Errorf("%s: got %#v, want %#v", name, c[0], c[1])
		}
	}
}

func TestScalarsAndErrors(t *testing.T) {
	v, err := Parse([]byte("a: ~\nb: null\nc: -2.5\nd: 'it''s'\ne: \"tab\\tx\"\nf: plain words here\ng: 0x1F\n"))
	if err != nil {
		t.Fatal(err)
	}
	m := v.(map[string]any)
	want := map[string]any{"a": nil, "b": nil, "c": -2.5, "d": "it's", "e": "tab\tx", "f": "plain words here", "g": "0x1F"}
	if !reflect.DeepEqual(m, want) {
		t.Errorf("got %#v", m)
	}
	for _, bad := range []string{"a: *alias\n", "a:\n    b: 1\n  c: 2\n", "a: [1, 2\n"} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("%q should fail", bad)
		}
	}
	if v, err := Parse([]byte("# only a comment\n")); err != nil || v != nil {
		t.Errorf("empty doc: %v %v", v, err)
	}
}

func TestSequenceOfMappingsWithNesting(t *testing.T) {
	v, err := Parse([]byte("items:\n  - name: a\n    tags:\n      - x\n      - y\n  - name: b\n    meta: {k: v}\n  - plain\n"))
	if err != nil {
		t.Fatal(err)
	}
	items := v.(map[string]any)["items"].([]any)
	if len(items) != 3 || items[2] != "plain" {
		t.Fatalf("items: %#v", items)
	}
	first := items[0].(map[string]any)
	if first["name"] != "a" || !reflect.DeepEqual(first["tags"], []any{"x", "y"}) {
		t.Errorf("first: %#v", first)
	}
	if items[1].(map[string]any)["meta"].(map[string]any)["k"] != "v" {
		t.Errorf("second: %#v", items[1])
	}
}
