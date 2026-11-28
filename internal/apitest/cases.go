package apitest

import (
	"fmt"
	"math"
	"net/url"
	"sort"
	"strings"

	"github.com/saadrupai/breakwater/internal/apispec"
)

// Case kinds.
const (
	Happy           = "happy path"
	MissingRequired = "missing required field"
	WrongType       = "wrong type"
	OutOfRange      = "out of range"
	BadEnum         = "value not in enum"
	UnknownID       = "unknown id"
	NoAuth          = "no credentials"
	BadQuery        = "invalid query parameter"
)

// Case is one request to send and the answer the contract implies.
type Case struct {
	Op     string `json:"op"` // "POST /orders"
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
	Method string `json:"method"`
	Path   string `json:"path"` // filled in, with query string
	Body   any    `json:"body,omitempty"`
	Expect string `json:"expect"` // "2xx", "400|422", "404", "401|403"
	Safe   bool   `json:"safe"`   // doesn't change server state (GET/HEAD/OPTIONS, or a request that must be rejected)
	Skip   string `json:"skip,omitempty"`
	auth   bool   // send credentials
}

// Options for case generation.
type Options struct {
	IDs map[string]string // known values for path parameters (e.g. id=42) so happy paths can run
}

// Generate makes cases for every HTTP operation in spec.
func Generate(spec *apispec.Spec, o Options) []Case {
	var out []Case
	for _, op := range spec.Operations {
		if op.Kind != "http" {
			continue
		}
		out = append(out, forOperation(spec.BasePath, op, o)...)
	}
	return out
}

func forOperation(base string, op apispec.Operation, o Options) []Case {
	name := op.Method + " " + op.Path
	safeMethod := op.Method == "GET" || op.Method == "HEAD" || op.Method == "OPTIONS"
	success := successCode(op)
	var cases []Case

	pathVals, missingID := map[string]string{}, ""
	for _, p := range op.Params {
		if p.In != "path" {
			continue
		}
		if v, ok := o.IDs[p.Name]; ok {
			pathVals[p.Name] = v
		} else if ex := exampleOf(p.Schema); ex != nil && (p.Schema.Example != nil || p.Schema.Default != nil) {
			pathVals[p.Name] = fmt.Sprint(ex)
		} else {
			missingID = p.Name
		}
	}
	query := url.Values{}
	for _, p := range op.Params {
		if p.In == "query" && p.Required {
			query.Set(p.Name, fmt.Sprint(exampleOf(p.Schema)))
		}
	}
	build := func(vals map[string]string, q url.Values) string {
		path := op.Path
		for k, v := range vals {
			path = strings.ReplaceAll(path, "{"+k+"}", url.PathEscape(v))
		}
		if len(q) > 0 {
			path += "?" + q.Encode()
		}
		return base + path
	}
	var body any
	if op.Body != nil {
		body = exampleOf(op.Body)
	}

	// Happy path: writes only for POST (creates), never PUT/PATCH/DELETE against real data.
	happy := Case{Op: name, Kind: Happy, Detail: "valid request built from the schema", Method: op.Method, Path: build(pathVals, query), Body: body, Expect: success, Safe: safeMethod, auth: true}
	switch {
	case missingID != "":
		happy.Skip = fmt.Sprintf("needs a real %s: pass ids {\"%s\": \"…\"}", missingID, missingID)
	case op.Method == "PUT" || op.Method == "PATCH" || op.Method == "DELETE":
		happy.Skip = "changes existing data; only invalid requests are sent for this method"
	}
	cases = append(cases, happy)

	if op.Body != nil && op.Body.Type == "object" {
		valid, _ := body.(map[string]any)
		for _, field := range op.Body.Required {
			b := clone(valid)
			delete(b, field)
			cases = append(cases, Case{Op: name, Kind: MissingRequired, Detail: "without " + field, Method: op.Method, Path: build(withDummy(pathVals, op), query), Body: b, Expect: "400|422", Safe: true, auth: true})
		}
		for _, field := range sortedKeys(op.Body.Properties) {
			ps := op.Body.Properties[field]
			if ps == nil {
				continue
			}
			if wrong := wrongTypeValue(ps); wrong != nil {
				b := clone(valid)
				b[field] = wrong
				cases = append(cases, Case{Op: name, Kind: WrongType, Detail: fmt.Sprintf("%s as %T instead of %s", field, wrong, ps.Type), Method: op.Method, Path: build(withDummy(pathVals, op), query), Body: b, Expect: "400|422", Safe: true, auth: true})
			}
			if v, why := outOfRange(ps); v != nil {
				b := clone(valid)
				b[field] = v
				cases = append(cases, Case{Op: name, Kind: OutOfRange, Detail: field + " " + why, Method: op.Method, Path: build(withDummy(pathVals, op), query), Body: b, Expect: "400|422", Safe: true, auth: true})
			}
			if len(ps.Enum) > 0 {
				b := clone(valid)
				b[field] = "breakwater-not-an-option"
				cases = append(cases, Case{Op: name, Kind: BadEnum, Detail: field + " not one of the allowed values", Method: op.Method, Path: build(withDummy(pathVals, op), query), Body: b, Expect: "400|422", Safe: true, auth: true})
			}
		}
	}
	for _, p := range op.Params {
		if p.In != "query" || p.Schema == nil {
			continue
		}
		if v, why := outOfRange(p.Schema); v != nil {
			q := cloneValues(query)
			q.Set(p.Name, fmt.Sprint(v))
			cases = append(cases, Case{Op: name, Kind: BadQuery, Detail: p.Name + " " + why, Method: op.Method, Path: build(withDummy(pathVals, op), q), Expect: "400|422", Safe: safeMethod, auth: true})
		}
	}
	for _, p := range op.Params {
		if p.In == "path" {
			vals := map[string]string{}
			for k, v := range pathVals {
				vals[k] = v
			}
			vals[p.Name] = unknownValue(p.Schema)
			cases = append(cases, Case{Op: name, Kind: UnknownID, Detail: p.Name + " that doesn't exist", Method: op.Method, Path: build(withDummyExcept(vals, op, p.Name), query), Body: body, Expect: "404", Safe: true, auth: true})
			break
		}
	}
	if op.Secured {
		c := Case{Op: name, Kind: NoAuth, Detail: "request without credentials", Method: op.Method, Path: build(withDummy(pathVals, op), query), Body: body, Expect: "401|403", Safe: true}
		cases = append(cases, c)
	}
	return cases
}

func successCode(op apispec.Operation) string {
	var codes []string
	for c := range op.Responses {
		if strings.HasPrefix(c, "2") {
			codes = append(codes, c)
		}
	}
	sort.Strings(codes)
	if len(codes) == 0 {
		return "2xx"
	}
	return strings.Join(codes, "|")
}

// withDummy fills path params that have no known value so negative cases still have a URL.
func withDummy(vals map[string]string, op apispec.Operation) map[string]string {
	return withDummyExcept(vals, op, "")
}

func withDummyExcept(vals map[string]string, op apispec.Operation, except string) map[string]string {
	out := map[string]string{}
	for k, v := range vals {
		out[k] = v
	}
	for _, p := range op.Params {
		if p.In == "path" && p.Name != except {
			if _, ok := out[p.Name]; !ok {
				out[p.Name] = unknownValue(p.Schema)
			}
		}
	}
	return out
}

func unknownValue(s *apispec.Schema) string {
	if s != nil {
		switch {
		case s.Type == "integer" || s.Type == "number":
			return "987654321"
		case s.Format == "uuid":
			return "ffffffff-ffff-4fff-8fff-ffffffffffff"
		}
	}
	return "breakwater-missing-id"
}

// exampleOf builds a valid value: example, default, enum, format, then type and limits.
func exampleOf(s *apispec.Schema) any {
	if s == nil {
		return "test"
	}
	if s.Example != nil {
		return s.Example
	}
	if s.Default != nil {
		return s.Default
	}
	if len(s.Enum) > 0 {
		return s.Enum[0]
	}
	switch s.Type {
	case "integer":
		v := 1.0
		if s.Minimum != nil && *s.Minimum > v {
			v = *s.Minimum
		}
		if s.Maximum != nil && *s.Maximum < v {
			v = *s.Maximum
		}
		return int(math.Ceil(v))
	case "number":
		v := 1.5
		if s.Minimum != nil && *s.Minimum > v {
			v = *s.Minimum
		}
		if s.Maximum != nil && *s.Maximum < v {
			v = *s.Maximum
		}
		return v
	case "boolean":
		return true
	case "array":
		n := 1
		if s.MinItems != nil && *s.MinItems > n {
			n = *s.MinItems
		}
		out := make([]any, n)
		for i := range out {
			out[i] = exampleOf(s.Items)
		}
		return out
	case "object":
		m := map[string]any{}
		for _, k := range s.Required {
			m[k] = exampleOf(s.Properties[k])
		}
		return m
	}
	switch s.Format {
	case "date-time":
		return "2026-01-01T00:00:00Z"
	case "date":
		return "2026-01-01"
	case "email":
		return "qa@example.com"
	case "uuid":
		return "00000000-0000-4000-8000-000000000001"
	case "uri", "url":
		return "https://example.com"
	}
	v := "test"
	if s.MinLength != nil && *s.MinLength > len(v) {
		v = strings.Repeat("t", *s.MinLength)
	}
	if s.MaxLength != nil && *s.MaxLength < len(v) {
		v = v[:*s.MaxLength]
	}
	return v
}

func wrongTypeValue(s *apispec.Schema) any {
	switch s.Type {
	case "integer", "number", "boolean":
		return "not-a-" + s.Type
	case "string":
		return 12345
	case "array":
		return "not-an-array"
	case "object":
		return "not-an-object"
	}
	return nil
}

func outOfRange(s *apispec.Schema) (any, string) {
	switch {
	case (s.Type == "integer" || s.Type == "number") && s.Minimum != nil:
		v := *s.Minimum - 1
		if s.Type == "integer" {
			return int(v), fmt.Sprintf("below minimum %v", *s.Minimum)
		}
		return v, fmt.Sprintf("below minimum %v", *s.Minimum)
	case (s.Type == "integer" || s.Type == "number") && s.Maximum != nil:
		v := *s.Maximum + 1
		if s.Type == "integer" {
			return int(v), fmt.Sprintf("above maximum %v", *s.Maximum)
		}
		return v, fmt.Sprintf("above maximum %v", *s.Maximum)
	case s.Type == "string" && s.MinLength != nil && *s.MinLength > 0:
		return strings.Repeat("x", *s.MinLength-1), fmt.Sprintf("shorter than %d characters", *s.MinLength)
	case s.Type == "string" && s.MaxLength != nil:
		return strings.Repeat("x", *s.MaxLength+1), fmt.Sprintf("longer than %d characters", *s.MaxLength)
	}
	return nil, ""
}

func clone(m map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

func cloneValues(v url.Values) url.Values {
	out := url.Values{}
	for k, vs := range v {
		out[k] = append([]string(nil), vs...)
	}
	return out
}

func sortedKeys(m map[string]*apispec.Schema) []string {
	var k []string
	for key := range m {
		k = append(k, key)
	}
	sort.Strings(k)
	return k
}
