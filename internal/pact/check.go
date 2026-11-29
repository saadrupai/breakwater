package pact

import (
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/saadrupai/breakwater/internal/apispec"
	"github.com/saadrupai/breakwater/internal/detect"
)

// Severity of a finding.
const (
	Broken  = "broken"  // the provider, as its contract describes it, can't satisfy the consumer
	Warning = "warning" // probably fine, but fragile or undocumented
)

// Problem is one finding for one interaction.
type Problem struct {
	Severity string `json:"severity"`
	Text     string `json:"text"`
}

// Result is the check of one interaction.
type Result struct {
	Interaction Interaction `json:"interaction"`
	Operation   string      `json:"operation,omitempty"` // "GET /orders/{id}" when found
	Problems    []Problem   `json:"problems,omitempty"`
}

// Broken reports whether any problem is breaking.
func (r Result) Broken() bool {
	for _, p := range r.Problems {
		if p.Severity == Broken {
			return true
		}
	}
	return false
}

// Check is the result for one pact file against one provider contract.
type Check struct {
	Pact    *File    `json:"pact"`
	Spec    string   `json:"spec,omitempty"` // provider contract used, "" if none found
	Reason  string   `json:"reason,omitempty"`
	Results []Result `json:"results,omitempty"`
}

// Counts returns ok, broken and warning-only interaction counts.
func (c Check) Counts() (ok, broken, warn int) {
	for _, r := range c.Results {
		switch {
		case r.Broken():
			broken++
		case len(r.Problems) > 0:
			warn++
		default:
			ok++
		}
	}
	return
}

var nonAlnum = regexp.MustCompile(`[^a-z0-9]+`)

func norm(s string) string {
	s = nonAlnum.ReplaceAllString(strings.ToLower(s), "")
	for _, suf := range []string{"provider", "service", "server", "api", "svc", "backend"} {
		if t := strings.TrimSuffix(s, suf); t != "" {
			s = t
		}
	}
	if len(s) > 3 {
		s = strings.TrimSuffix(s, "s") // users ~ user
	}
	return s
}

// ProviderSpec picks the HTTP contract that belongs to the pact's provider: by the spec title, the
// project that owns the spec file, or the folders on its path. With one HTTP spec it is the one.
func ProviderSpec(provider string, specs []*apispec.Spec, ws *detect.Workspace) (*apispec.Spec, string) {
	var http []*apispec.Spec
	for _, s := range specs {
		if s.Format != "proto" {
			http = append(http, s)
		}
	}
	if len(http) == 0 {
		return nil, "no OpenAPI or Swagger contract in the workspace"
	}
	want := norm(provider)
	var hits []*apispec.Spec
	for _, s := range http {
		names := []string{s.Title}
		if ws != nil {
			for _, p := range ws.Projects {
				if p.Path == "." || strings.HasPrefix(s.File, p.Path+"/") {
					names = append(names, p.Name, filepath.Base(p.Path))
				}
			}
		}
		for _, d := range strings.Split(filepath.ToSlash(filepath.Dir(s.File)), "/") {
			names = append(names, d)
		}
		for _, n := range names {
			if n != "" && n != "." && norm(n) == want {
				hits = append(hits, s)
				break
			}
		}
	}
	switch {
	case len(hits) == 1:
		return hits[0], ""
	case len(hits) > 1:
		return nil, fmt.Sprintf("several contracts match provider %q; pass spec", provider)
	case len(http) == 1:
		return http[0], ""
	}
	return nil, fmt.Sprintf("no contract matches provider %q; pass spec", provider)
}

// CheckFile checks every HTTP interaction of f against spec.
func CheckFile(f *File, spec *apispec.Spec) Check {
	c := Check{Pact: f, Spec: spec.File}
	for _, in := range f.Interactions {
		c.Results = append(c.Results, checkInteraction(in, spec))
	}
	return c
}

func checkInteraction(in Interaction, spec *apispec.Spec) Result {
	r := Result{Interaction: in}
	add := func(sev, format string, a ...any) {
		r.Problems = append(r.Problems, Problem{Severity: sev, Text: fmt.Sprintf(format, a...)})
	}
	op, segs, ok := findOp(spec, in.Request.Method, in.Request.Path)
	if !ok {
		if alt := otherMethods(spec, in.Request.Path); len(alt) > 0 {
			add(Broken, "%s %s is not in the provider contract (it has %s for this path)", in.Request.Method, in.Request.Path, strings.Join(alt, ", "))
		} else {
			add(Broken, "%s %s is not in the provider contract", in.Request.Method, in.Request.Path)
		}
		return r
	}
	r.Operation = op.Method + " " + op.Path

	// request: path and query parameters
	for _, p := range op.Params {
		switch p.In {
		case "path":
			if v, ok := segs[p.Name]; ok && !loose(in.ReqRules, "path", "$") {
				if msg := scalarFits(p.Schema, v); msg != "" {
					add(Broken, "path parameter %s = %q: %s", p.Name, v, msg)
				}
			}
		case "query":
			vals, has := in.Request.Query[p.Name]
			if !has {
				if p.Required {
					add(Broken, "required query parameter %q is not sent", p.Name)
				}
				continue
			}
			for _, v := range vals {
				if msg := scalarFits(p.Schema, v); msg != "" && !loose(in.ReqRules, "query", "$."+p.Name) {
					add(Broken, "query parameter %s = %q: %s", p.Name, v, msg)
				}
			}
		case "header":
			if p.Required && header(in.Request.Headers, p.Name) == "" && !strings.EqualFold(p.Name, "authorization") {
				add(Warning, "required header %q is not sent", p.Name)
			}
		}
	}
	for q := range in.Request.Query {
		if !hasParam(op, "query", q) {
			add(Warning, "query parameter %q is not in the contract, so the provider may ignore it", q)
		}
	}

	// request body
	if in.Request.HasBody && in.Request.Body != nil {
		if op.Body == nil {
			add(Warning, "the consumer sends a body, the contract describes none")
		} else {
			walk(op.Body, in.Request.Body, "$", true, in.ReqRules, add)
		}
	} else if op.BodyRequired {
		add(Broken, "the contract requires a request body, the consumer sends none")
	}

	// response
	code := strconv.Itoa(in.Response.Status)
	schema, documented := responseFor(op, in.Response.Status)
	if !documented {
		var codes []string
		for k := range op.Responses {
			codes = append(codes, k)
		}
		sort.Strings(codes)
		add(Broken, "the consumer expects status %s, the contract only documents %s", code, strings.Join(codes, ", "))
		return r
	}
	if in.Response.HasBody && in.Response.Body != nil {
		if schema == nil {
			add(Warning, "the contract doesn't describe the %s response body the consumer reads", code)
		} else {
			walk(schema, in.Response.Body, "$", false, in.Rules, add)
		}
	}
	return r
}

// walk compares a consumer example value with the provider schema. request=true means the
// consumer sends it (the provider must accept it); false means the consumer expects it.
func walk(s *apispec.Schema, v any, at string, request bool, rules []Rule, add func(string, string, ...any)) {
	if s == nil {
		return
	}
	field := strings.TrimPrefix(strings.TrimPrefix(at, "$."), "$")
	if field == "" {
		field = "body"
	}
	where := "response"
	if request {
		where = "request"
	}
	if v == nil {
		if !s.Nullable && s.Type != "" {
			if request {
				add(Broken, "%s field %s is sent as null, the contract doesn't allow null", where, field)
			} else {
				add(Broken, "the consumer expects %s field %s to be null, the contract never returns null", where, field)
			}
		}
		return
	}
	if msg := typeFits(s, v); msg != "" {
		add(Broken, "%s field %s: %s", where, field, msg)
		return
	}
	switch s.Type {
	case "object":
		m, _ := v.(map[string]any)
		if request {
			for _, req := range s.Required {
				if _, ok := m[req]; !ok {
					add(Broken, "request field %s is required by the provider but not sent", join(at, req))
				}
			}
		}
		if len(s.Properties) == 0 {
			return // free-form object
		}
		required := map[string]bool{}
		for _, r := range s.Required {
			required[r] = true
		}
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			child := join(at, k)
			ps, ok := s.Properties[k]
			if !ok {
				if request {
					add(Warning, "request field %s is not in the contract, so the provider may ignore it", strings.TrimPrefix(child, "$."))
				} else {
					add(Broken, "the consumer reads response field %s, the contract doesn't have it", strings.TrimPrefix(child, "$."))
				}
				continue
			}
			if !request && !required[k] {
				add(Warning, "the consumer reads response field %s, which the contract marks optional", strings.TrimPrefix(child, "$."))
			}
			walk(ps, m[k], child, request, rules, add)
		}
	case "array":
		a, _ := v.([]any)
		for i, item := range a {
			if i == 20 {
				break
			}
			walk(s.Items, item, fmt.Sprintf("%s[%d]", at, i), request, rules, add)
		}
	default:
		if len(s.Enum) > 0 && !loose(rules, "body", at) && !inEnum(s.Enum, v) {
			if request {
				add(Broken, "request field %s = %v is not one of %v", field, v, s.Enum)
			} else {
				add(Broken, "the consumer expects response field %s = %v, the contract only allows %v", field, v, s.Enum)
			}
		}
	}
}

func join(at, k string) string {
	if regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`).MatchString(k) {
		return at + "." + k
	}
	return at + "['" + k + "']"
}

func typeFits(s *apispec.Schema, v any) string {
	got := jsonType(v)
	switch s.Type {
	case "", "any":
		return ""
	case "integer":
		if f, ok := v.(float64); ok && f == float64(int64(f)) {
			return ""
		}
	case "number":
		if got == "number" {
			return ""
		}
	default:
		if got == s.Type {
			return ""
		}
	}
	return fmt.Sprintf("the contract says %s, the consumer uses %s (%v)", s.Type, got, short(v))
}

func scalarFits(s *apispec.Schema, v string) string {
	if s == nil {
		return ""
	}
	switch s.Type {
	case "integer":
		if _, err := strconv.ParseInt(v, 10, 64); err != nil {
			return "the contract says integer"
		}
	case "number":
		if _, err := strconv.ParseFloat(v, 64); err != nil {
			return "the contract says number"
		}
	case "boolean":
		if v != "true" && v != "false" {
			return "the contract says boolean"
		}
	}
	if len(s.Enum) > 0 && !inEnum(s.Enum, v) {
		return fmt.Sprintf("not one of %v", s.Enum)
	}
	return ""
}

func jsonType(v any) string {
	switch v.(type) {
	case map[string]any:
		return "object"
	case []any:
		return "array"
	case string:
		return "string"
	case float64:
		return "number"
	case bool:
		return "boolean"
	case nil:
		return "null"
	}
	return fmt.Sprintf("%T", v)
}

func short(v any) string {
	s := fmt.Sprint(v)
	switch v.(type) {
	case map[string]any:
		return "{…}"
	case []any:
		return "[…]"
	case string:
		s = strconv.Quote(s)
	}
	if len(s) > 30 {
		s = s[:30] + "…"
	}
	return s
}

func inEnum(list []any, v any) bool {
	for _, e := range list {
		if fmt.Sprint(e) == fmt.Sprint(v) {
			return true
		}
	}
	return false
}

func header(h map[string]string, name string) string {
	for k, v := range h {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return ""
}

func hasParam(op apispec.Operation, in, name string) bool {
	for _, p := range op.Params {
		if p.In == in && p.Name == name {
			return true
		}
	}
	return false
}

func responseFor(op apispec.Operation, status int) (*apispec.Schema, bool) {
	code := strconv.Itoa(status)
	if s, ok := op.Responses[code]; ok {
		return s, true
	}
	if s, ok := op.Responses[code[:1]+"XX"]; ok {
		return s, true
	}
	if s, ok := op.Responses[code[:1]+"xx"]; ok {
		return s, true
	}
	if s, ok := op.Responses["default"]; ok {
		return s, true
	}
	return nil, len(op.Responses) == 0 // a contract without responses can't be checked
}

// findOp matches a concrete path (/orders/123) to an operation (/orders/{id}), trying with and
// without the contract's base path, and returns the path parameter values.
func findOp(spec *apispec.Spec, method, path string) (apispec.Operation, map[string]string, bool) {
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	cands := []string{path}
	if bp := strings.TrimSuffix(spec.BasePath, "/"); bp != "" && strings.HasPrefix(path, bp+"/") {
		cands = append(cands, strings.TrimPrefix(path, bp))
	}
	var best apispec.Operation
	var bestSegs map[string]string
	bestScore := -1
	for _, p := range cands {
		for _, op := range spec.Operations {
			if op.Kind != "http" || op.Method != method {
				continue
			}
			if segs, score, ok := matchPath(op.Path, p); ok && score > bestScore {
				best, bestSegs, bestScore = op, segs, score
			}
		}
	}
	return best, bestSegs, bestScore >= 0
}

// matchPath returns path parameters and a score (literal segments count, so /orders/new beats
// /orders/{id}).
func matchPath(tmpl, path string) (map[string]string, int, bool) {
	ts := strings.Split(strings.Trim(tmpl, "/"), "/")
	ps := strings.Split(strings.Trim(path, "/"), "/")
	if len(ts) != len(ps) {
		return nil, 0, false
	}
	segs, score := map[string]string{}, 0
	for i, t := range ts {
		if strings.HasPrefix(t, "{") && strings.HasSuffix(t, "}") {
			v, _ := url.PathUnescape(ps[i])
			segs[t[1:len(t)-1]] = v
			continue
		}
		if t != ps[i] {
			return nil, 0, false
		}
		score++
	}
	return segs, score, true
}

func otherMethods(spec *apispec.Spec, path string) []string {
	var out []string
	seen := map[string]bool{}
	for _, op := range spec.Operations {
		if op.Kind != "http" || seen[op.Method] {
			continue
		}
		if _, _, ok := matchPath(op.Path, path); ok {
			seen[op.Method] = true
			out = append(out, op.Method)
		} else if bp := strings.TrimSuffix(spec.BasePath, "/"); bp != "" && strings.HasPrefix(path, bp+"/") {
			if _, _, ok := matchPath(op.Path, strings.TrimPrefix(path, bp)); ok {
				seen[op.Method] = true
				out = append(out, op.Method)
			}
		}
	}
	sort.Strings(out)
	return out
}
