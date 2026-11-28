// Package apispec reads API contracts (OpenAPI 3, Swagger 2 in YAML or JSON, and gRPC .proto
// files) into a flat list of operations with simplified schemas.
package apispec

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/saadrupai/breakwater/internal/yamlite"
)

// Schema is the subset of JSON Schema used to make and check requests.
type Schema struct {
	Type       string             `json:"type,omitempty"`
	Format     string             `json:"format,omitempty"`
	Enum       []any              `json:"enum,omitempty"`
	Required   []string           `json:"required,omitempty"`
	Properties map[string]*Schema `json:"properties,omitempty"`
	Items      *Schema            `json:"items,omitempty"`
	Minimum    *float64           `json:"minimum,omitempty"`
	Maximum    *float64           `json:"maximum,omitempty"`
	MinLength  *int               `json:"minLength,omitempty"`
	MaxLength  *int               `json:"maxLength,omitempty"`
	MinItems   *int               `json:"minItems,omitempty"`
	Example    any                `json:"example,omitempty"`
	Default    any                `json:"default,omitempty"`
	Nullable   bool               `json:"nullable,omitempty"`
	Ref        string             `json:"ref,omitempty"` // the component name it came from
}

// Param is a path, query or header parameter.
type Param struct {
	Name     string  `json:"name"`
	In       string  `json:"in"`
	Required bool    `json:"required"`
	Schema   *Schema `json:"schema,omitempty"`
}

// Operation is one HTTP endpoint or gRPC method.
type Operation struct {
	Kind         string             `json:"kind"`   // http or grpc
	Method       string             `json:"method"` // GET, POST… or the RPC name
	Path         string             `json:"path"`   // /orders/{id} or package.Service/Method
	ID           string             `json:"id,omitempty"`
	Summary      string             `json:"summary,omitempty"`
	Params       []Param            `json:"params,omitempty"`
	Body         *Schema            `json:"body,omitempty"`
	BodyRequired bool               `json:"body_required,omitempty"`
	Responses    map[string]*Schema `json:"responses,omitempty"` // status code ("200", "default") -> body schema (may be nil)
	Secured      bool               `json:"secured,omitempty"`
	Request      string             `json:"request,omitempty"`  // gRPC request message
	Response     string             `json:"response,omitempty"` // gRPC response message
	Streaming    bool               `json:"streaming,omitempty"`
}

// Spec is one contract file.
type Spec struct {
	File       string                      `json:"file"`
	Format     string                      `json:"format"` // openapi3, swagger2, proto
	Title      string                      `json:"title,omitempty"`
	BasePath   string                      `json:"base_path,omitempty"` // path prefix from servers / basePath
	Operations []Operation                 `json:"operations"`
	Messages   map[string]map[string]Field `json:"messages,omitempty"` // proto: message -> field name -> field
}

// Field is one protobuf message field.
type Field struct {
	Number int    `json:"number"`
	Type   string `json:"type"`
}

// Load reads a spec file.
func Load(path string) (*Spec, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(path, ".proto") {
		return parseProto(string(data), path), nil
	}
	var doc any
	if trimmed := strings.TrimSpace(string(data)); strings.HasPrefix(trimmed, "{") {
		err = json.Unmarshal(data, &doc)
	} else {
		doc, err = yamlite.Parse(data)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	root, ok := doc.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s: not an OpenAPI or Swagger document", path)
	}
	return fromOpenAPI(root, path)
}

var methods = []string{"get", "put", "post", "delete", "options", "head", "patch", "trace"}

func fromOpenAPI(root map[string]any, file string) (*Spec, error) {
	s := &Spec{File: file}
	switch {
	case str(root["openapi"]) != "":
		s.Format = "openapi3"
		if servers, ok := root["servers"].([]any); ok && len(servers) > 0 {
			if m, ok := servers[0].(map[string]any); ok {
				s.BasePath = urlPath(str(m["url"]))
			}
		}
	case str(root["swagger"]) != "":
		s.Format = "swagger2"
		s.BasePath = strings.TrimSuffix(str(root["basePath"]), "/")
	default:
		return nil, fmt.Errorf("%s: no openapi or swagger version field", file)
	}
	if info, ok := root["info"].(map[string]any); ok {
		s.Title = str(info["title"])
	}
	r := &resolver{root: root}
	globalSec := len(asSlice(root["security"])) > 0
	paths, _ := root["paths"].(map[string]any)
	var keys []string
	for k := range paths {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, p := range keys {
		item, _ := r.deref(paths[p]).(map[string]any)
		if item == nil {
			continue
		}
		shared := r.params(asSlice(item["parameters"]), s.Format)
		for _, m := range methods {
			raw, ok := item[m].(map[string]any)
			if !ok {
				continue
			}
			op := Operation{Kind: "http", Method: strings.ToUpper(m), Path: p, ID: str(raw["operationId"]), Summary: str(raw["summary"]), Responses: map[string]*Schema{}}
			op.Params = mergeParams(shared, r.params(asSlice(raw["parameters"]), s.Format))
			if sec, ok := raw["security"]; ok {
				op.Secured = len(asSlice(sec)) > 0
			} else {
				op.Secured = globalSec
			}
			if s.Format == "openapi3" {
				if rb, ok := r.deref(raw["requestBody"]).(map[string]any); ok {
					op.BodyRequired = truthy(rb["required"])
					op.Body = r.schema(jsonSchema(rb["content"]), 0)
				}
			} else {
				for _, prm := range asSlice(raw["parameters"]) {
					pm, _ := r.deref(prm).(map[string]any)
					if str(pm["in"]) == "body" {
						op.BodyRequired = truthy(pm["required"])
						op.Body = r.schema(pm["schema"], 0)
					}
				}
			}
			if resps, ok := raw["responses"].(map[string]any); ok {
				for code, rv := range resps {
					rm, _ := r.deref(rv).(map[string]any)
					var sch any
					if s.Format == "openapi3" {
						sch = jsonSchema(rm["content"])
					} else {
						sch = rm["schema"]
					}
					op.Responses[code] = r.schema(sch, 0)
				}
			}
			s.Operations = append(s.Operations, op)
		}
	}
	return s, nil
}

func mergeParams(shared, own []Param) []Param {
	out := append([]Param(nil), own...)
	for _, sp := range shared {
		dup := false
		for _, op := range own {
			if op.Name == sp.Name && op.In == sp.In {
				dup = true
			}
		}
		if !dup {
			out = append(out, sp)
		}
	}
	return out
}

func jsonSchema(content any) any {
	m, ok := content.(map[string]any)
	if !ok {
		return nil
	}
	for ct, v := range m {
		if strings.Contains(ct, "json") {
			if mv, ok := v.(map[string]any); ok {
				return mv["schema"]
			}
		}
	}
	for _, v := range m { // any other media type
		if mv, ok := v.(map[string]any); ok {
			return mv["schema"]
		}
	}
	return nil
}

type resolver struct{ root map[string]any }

// deref follows a local $ref ("#/components/schemas/X"); remote refs are left unresolved.
func (r *resolver) deref(v any) any {
	for i := 0; i < 20; i++ {
		m, ok := v.(map[string]any)
		if !ok {
			return v
		}
		ref := str(m["$ref"])
		if !strings.HasPrefix(ref, "#/") {
			return v
		}
		var cur any = r.root
		for _, part := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
			part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
			cm, ok := cur.(map[string]any)
			if !ok {
				return nil
			}
			cur = cm[part]
		}
		v = cur
	}
	return v
}

func (r *resolver) params(list []any, format string) []Param {
	var out []Param
	for _, raw := range list {
		m, ok := r.deref(raw).(map[string]any)
		if !ok || str(m["in"]) == "body" || str(m["in"]) == "formData" {
			continue
		}
		p := Param{Name: str(m["name"]), In: str(m["in"]), Required: truthy(m["required"]) || str(m["in"]) == "path"}
		if format == "openapi3" {
			p.Schema = r.schema(m["schema"], 0)
		} else { // swagger 2 keeps type info on the parameter itself
			p.Schema = r.schema(m, 0)
		}
		out = append(out, p)
	}
	return out
}

func (r *resolver) schema(v any, depth int) *Schema {
	if v == nil || depth > 8 {
		return nil
	}
	refName := ""
	if m, ok := v.(map[string]any); ok {
		if ref := str(m["$ref"]); ref != "" {
			refName = ref[strings.LastIndex(ref, "/")+1:]
		}
	}
	m, ok := r.deref(v).(map[string]any)
	if !ok {
		return nil
	}
	// allOf merges; oneOf/anyOf take the first branch
	if all := asSlice(m["allOf"]); len(all) > 0 {
		merged := &Schema{Type: "object", Properties: map[string]*Schema{}, Ref: refName}
		for _, part := range all {
			if ps := r.schema(part, depth+1); ps != nil {
				for k, pv := range ps.Properties {
					merged.Properties[k] = pv
				}
				merged.Required = append(merged.Required, ps.Required...)
			}
		}
		return merged
	}
	for _, k := range []string{"oneOf", "anyOf"} {
		if alts := asSlice(m[k]); len(alts) > 0 {
			return r.schema(alts[0], depth+1)
		}
	}
	s := &Schema{Type: str(m["type"]), Format: str(m["format"]), Example: m["example"], Default: m["default"], Nullable: truthy(m["nullable"]), Ref: refName}
	if t, ok := m["type"].([]any); ok { // OpenAPI 3.1: type: [string, "null"]
		for _, x := range t {
			if str(x) == "null" {
				s.Nullable = true
			} else if s.Type == "" {
				s.Type = str(x)
			}
		}
	}
	s.Enum = asSlice(m["enum"])
	for _, req := range asSlice(m["required"]) {
		s.Required = append(s.Required, str(req))
	}
	if props, ok := m["properties"].(map[string]any); ok {
		s.Properties = map[string]*Schema{}
		for k, pv := range props {
			s.Properties[k] = r.schema(pv, depth+1)
		}
		if s.Type == "" {
			s.Type = "object"
		}
	}
	if items, ok := m["items"]; ok {
		s.Items = r.schema(items, depth+1)
		if s.Type == "" {
			s.Type = "array"
		}
	}
	s.Minimum, s.Maximum = num(m["minimum"]), num(m["maximum"])
	s.MinLength, s.MaxLength, s.MinItems = intp(m["minLength"]), intp(m["maxLength"]), intp(m["minItems"])
	return s
}

var (
	protoPkgRE     = regexp.MustCompile(`(?m)^\s*package\s+([\w.]+)\s*;`)
	protoServiceRE = regexp.MustCompile(`(?s)service\s+(\w+)\s*\{(.*?)\n\}`)
	protoMessageRE = regexp.MustCompile(`(?s)message\s+(\w+)\s*\{(.*?)\n\}`)
	protoFieldRE   = regexp.MustCompile(`(?m)^\s*(repeated\s+|optional\s+)?([\w.]+(?:<[\w., ]+>)?)\s+(\w+)\s*=\s*(\d+)`)
	protoRPCRE     = regexp.MustCompile(`rpc\s+(\w+)\s*\(\s*(stream\s+)?([\w.]+)\s*\)\s*returns\s*\(\s*(stream\s+)?([\w.]+)\s*\)`)
)

func parseProto(src, file string) *Spec {
	s := &Spec{File: file, Format: "proto"}
	src = regexp.MustCompile(`(?m)//.*$`).ReplaceAllString(src, "")
	pkg := ""
	if m := protoPkgRE.FindStringSubmatch(src); m != nil {
		pkg = m[1] + "."
	}
	s.Messages = map[string]map[string]Field{}
	for _, m := range protoMessageRE.FindAllStringSubmatch(src, -1) {
		fields := map[string]Field{}
		for _, f := range protoFieldRE.FindAllStringSubmatch(m[2], -1) {
			n, _ := strconv.Atoi(f[4])
			typ := f[2]
			if f[1] != "" {
				typ = strings.TrimSpace(f[1]) + " " + typ
			}
			fields[f[3]] = Field{Number: n, Type: typ}
		}
		s.Messages[m[1]] = fields
	}
	for _, svc := range protoServiceRE.FindAllStringSubmatch(src, -1) {
		for _, rpc := range protoRPCRE.FindAllStringSubmatch(svc[2], -1) {
			s.Operations = append(s.Operations, Operation{
				Kind: "grpc", Method: rpc[1], Path: pkg + svc[1] + "/" + rpc[1],
				Request: rpc[3], Response: rpc[5], Streaming: rpc[2] != "" || rpc[4] != "",
			})
		}
	}
	return s
}

// LoadAll loads every spec file, skipping ones that don't parse (reported in errs).
func LoadAll(root string, files []string) (specs []*Spec, errs []string) {
	for _, f := range files {
		s, err := Load(filepath.Join(root, filepath.FromSlash(f)))
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		s.File = f
		specs = append(specs, s)
	}
	return specs, errs
}

func urlPath(u string) string {
	if i := strings.Index(u, "://"); i >= 0 {
		u = u[i+3:]
		if j := strings.IndexByte(u, '/'); j >= 0 {
			u = u[j:]
		} else {
			u = ""
		}
	}
	if strings.Contains(u, "{") { // server variables: can't know the value
		return ""
	}
	return strings.TrimSuffix(u, "/")
}

func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return ""
	}
	return fmt.Sprint(v)
}

func truthy(v any) bool { b, _ := v.(bool); return b }

func asSlice(v any) []any { s, _ := v.([]any); return s }

func num(v any) *float64 {
	switch x := v.(type) {
	case int:
		f := float64(x)
		return &f
	case float64:
		return &x
	}
	return nil
}

func intp(v any) *int {
	switch x := v.(type) {
	case int:
		return &x
	case float64:
		n := int(x)
		return &n
	}
	return nil
}
