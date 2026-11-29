// Package pact reads consumer contracts written by Pact (specification v2, v3 and v4), checks each
// interaction against the provider's OpenAPI contract (bi-directional contract testing, offline),
// and replays interactions against a locally running provider (provider verification without the
// Pact CLI).
package pact

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/saadrupai/breakwater/internal/detect"
)

// Request is what the consumer sends.
type Request struct {
	Method  string              `json:"method"`
	Path    string              `json:"path"`
	Query   map[string][]string `json:"query,omitempty"`
	Headers map[string]string   `json:"headers,omitempty"`
	Body    any                 `json:"body,omitempty"`
	HasBody bool                `json:"-"`
}

// Response is what the consumer expects back.
type Response struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    any               `json:"body,omitempty"`
	HasBody bool              `json:"-"`
}

// Rule is one matcher at a JSON path ("$.items[*].id"), for one part (body, header, query, path).
type Rule struct {
	Part  string `json:"part"`
	Path  string `json:"path"`
	Match string `json:"match"` // type, regex, integer, decimal, number, include, equality, date, …
	Regex string `json:"regex,omitempty"`
	Min   int    `json:"min,omitempty"`
}

// Interaction is one request/response pair the consumer relies on.
type Interaction struct {
	Description string   `json:"description"`
	States      []State  `json:"states,omitempty"`
	Request     Request  `json:"request"`
	Response    Response `json:"response"`
	Rules       []Rule   `json:"-"` // response rules
	ReqRules    []Rule   `json:"-"`
}

// State is a provider state ("an order with id 1 exists").
type State struct {
	Name   string         `json:"name"`
	Params map[string]any `json:"params,omitempty"`
}

// File is one pact file.
type File struct {
	Path         string        `json:"path"` // workspace-relative
	Consumer     string        `json:"consumer"`
	Provider     string        `json:"provider"`
	Spec         string        `json:"spec"` // pact specification version
	Interactions []Interaction `json:"interactions"`
	Messages     int           `json:"messages,omitempty"` // message interactions (not HTTP), not checked
}

// Find returns pact files in the workspace: any JSON file that looks like a pact, plus the usual
// output folders (pacts/, target/pacts/, build/pacts/) that are normally git-ignored.
func Find(ws *detect.Workspace) []string {
	seen := map[string]bool{}
	var out []string
	add := func(abs string) {
		rel, err := filepath.Rel(ws.Root, abs)
		if err != nil || strings.HasPrefix(rel, "..") {
			return
		}
		rel = filepath.ToSlash(rel)
		if !seen[rel] && looksLikePact(abs) {
			seen[rel] = true
			out = append(out, rel)
		}
	}
	dirs := []string{ws.Root}
	for _, p := range ws.Projects {
		dirs = append(dirs, filepath.Join(ws.Root, filepath.FromSlash(p.Path)))
	}
	for _, d := range dirs {
		for _, sub := range []string{"pacts", "target/pacts", "build/pacts", "test/pacts", "tests/pacts", "spec/pacts"} {
			matches, _ := filepath.Glob(filepath.Join(d, filepath.FromSlash(sub), "*.json"))
			for _, m := range matches {
				add(m)
			}
		}
	}
	_ = filepath.WalkDir(ws.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != ws.Root && (detect.SkipDir(d.Name()) || ws.Ignored(p)) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".json") && d.Name() != "package.json" && !strings.HasPrefix(d.Name(), "tsconfig") {
			add(p)
		}
		return nil
	})
	sort.Strings(out)
	return out
}

func looksLikePact(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 4096)
	n, _ := f.Read(buf)
	head := string(buf[:n])
	return strings.Contains(head, `"consumer"`) && strings.Contains(head, `"provider"`) &&
		(strings.Contains(head, `"interactions"`) || strings.Contains(head, `"pactSpecification"`) || strings.Contains(head, `"messages"`))
}

// Load reads one pact file.
func Load(root, rel string) (*File, error) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return nil, err
	}
	var raw struct {
		Consumer     struct{ Name string } `json:"consumer"`
		Provider     struct{ Name string } `json:"provider"`
		Interactions []map[string]any      `json:"interactions"`
		Messages     []any                 `json:"messages"`
		Metadata     map[string]any        `json:"metadata"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("%s: %v", rel, err)
	}
	f := &File{Path: rel, Consumer: raw.Consumer.Name, Provider: raw.Provider.Name, Spec: specVersion(raw.Metadata), Messages: len(raw.Messages)}
	for _, it := range raw.Interactions {
		if t, _ := it["type"].(string); t != "" && !strings.Contains(t, "HTTP") {
			f.Messages++ // v4 message / sync-message interactions
			continue
		}
		f.Interactions = append(f.Interactions, parseInteraction(it))
	}
	return f, nil
}

// LoadAll reads every pact file, collecting errors instead of stopping.
func LoadAll(root string, rels []string) (files []*File, errs []string) {
	for _, r := range rels {
		f, err := Load(root, r)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		files = append(files, f)
	}
	return files, errs
}

func specVersion(meta map[string]any) string {
	for _, k := range []string{"pactSpecification", "pact-specification"} {
		if m, ok := meta[k].(map[string]any); ok {
			if v, ok := m["version"].(string); ok {
				return v
			}
		}
	}
	if v, ok := meta["pactSpecificationVersion"].(string); ok {
		return v
	}
	return "2.0.0"
}

func parseInteraction(it map[string]any) Interaction {
	in := Interaction{Description: str(it["description"])}
	if s := str(it["providerState"]); s != "" {
		in.States = append(in.States, State{Name: s})
	}
	if list, ok := it["providerStates"].([]any); ok {
		for _, x := range list {
			if m, ok := x.(map[string]any); ok {
				st := State{Name: str(m["name"])}
				st.Params, _ = m["params"].(map[string]any)
				in.States = append(in.States, st)
			}
		}
	}
	req, _ := it["request"].(map[string]any)
	in.Request.Method = strings.ToUpper(str(req["method"]))
	in.Request.Path = str(req["path"])
	in.Request.Query = parseQuery(req["query"])
	in.Request.Headers = parseHeaders(req["headers"])
	in.Request.Body, in.Request.HasBody = parseBody(req)
	in.ReqRules = parseRules(req["matchingRules"])

	resp, _ := it["response"].(map[string]any)
	if s, ok := resp["status"].(float64); ok {
		in.Response.Status = int(s)
	}
	in.Response.Headers = parseHeaders(resp["headers"])
	in.Response.Body, in.Response.HasBody = parseBody(resp)
	in.Rules = parseRules(resp["matchingRules"])
	return in
}

func parseQuery(v any) map[string][]string {
	out := map[string][]string{}
	switch q := v.(type) {
	case string: // v2: "a=1&b=2"
		vals, _ := url.ParseQuery(q)
		for k, vs := range vals {
			out[k] = vs
		}
	case map[string]any: // v3+: {"a": ["1"]}
		for k, x := range q {
			switch t := x.(type) {
			case []any:
				for _, e := range t {
					out[k] = append(out[k], fmt.Sprint(e))
				}
			default:
				out[k] = append(out[k], fmt.Sprint(t))
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func parseHeaders(v any) map[string]string {
	m, ok := v.(map[string]any)
	if !ok || len(m) == 0 {
		return nil
	}
	out := map[string]string{}
	for k, x := range m {
		switch t := x.(type) {
		case []any: // v4 allows lists
			var parts []string
			for _, e := range t {
				parts = append(parts, fmt.Sprint(e))
			}
			out[k] = strings.Join(parts, ", ")
		default:
			out[k] = fmt.Sprint(t)
		}
	}
	return out
}

// parseBody handles v2/v3 plain bodies and v4 {"content": …, "contentType": …, "encoded": …}.
func parseBody(m map[string]any) (any, bool) {
	b, ok := m["body"]
	if !ok {
		return nil, false
	}
	if bm, ok := b.(map[string]any); ok {
		if c, has := bm["content"]; has {
			if _, typed := bm["contentType"]; typed || len(bm) <= 3 {
				if enc, _ := bm["encoded"].(string); enc != "" && enc != "false" {
					return nil, false // base64 or other encodings: not JSON, don't check
				}
				if s, ok := c.(string); ok {
					var v any
					if json.Unmarshal([]byte(s), &v) == nil {
						return v, true
					}
				}
				return c, true
			}
		}
	}
	return b, true
}

// parseRules reads v2 ({"$.body.id": {"match": "type"}}) and v3/v4
// ({"body": {"$.id": {"matchers": [{"match": "type"}]}}}) matching rules.
func parseRules(v any) []Rule {
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	var out []Rule
	add := func(part, path string, x any) {
		mm, ok := x.(map[string]any)
		if !ok {
			return
		}
		list := []any{mm}
		if ms, ok := mm["matchers"].([]any); ok {
			list = ms
		}
		for _, e := range list {
			em, ok := e.(map[string]any)
			if !ok {
				continue
			}
			r := Rule{Part: part, Path: path, Match: str(em["match"]), Regex: str(em["regex"])}
			if r.Match == "" && r.Regex != "" {
				r.Match = "regex"
			}
			if r.Match == "" {
				r.Match = "type"
			}
			if n, ok := em["min"].(float64); ok {
				r.Min = int(n)
			}
			out = append(out, r)
		}
	}
	for k, x := range m {
		if strings.HasPrefix(k, "$.") { // v2
			parts := strings.SplitN(strings.TrimPrefix(k, "$."), ".", 2)
			part := parts[0]
			path := "$"
			if len(parts) == 2 {
				path = "$." + parts[1]
			}
			switch part {
			case "headers":
				part = "header"
			case "body", "path", "query":
			default:
				if strings.HasPrefix(part, "body[") {
					path = "$" + strings.TrimPrefix(part, "body")
					part = "body"
				}
			}
			add(part, path, x)
			continue
		}
		sub, ok := x.(map[string]any)
		if !ok {
			continue
		}
		part := k
		if part == "headers" {
			part = "header"
		}
		if _, isRule := sub["matchers"]; isRule { // v3 path matcher has no JSON path
			add(part, "$", sub)
			continue
		}
		for p, rule := range sub {
			if !strings.HasPrefix(p, "$") {
				p = "$." + p // v3 headers/query use plain names
			}
			add(part, p, rule)
		}
	}
	return out
}

// loose reports whether the value at JSON path p is matched by type or pattern rather than by
// equality (Pact applies a type matcher to everything below it).
func loose(rules []Rule, part, p string) bool {
	for _, r := range rules {
		if r.Part != part || r.Match == "equality" {
			continue
		}
		if pathCovers(r.Path, p) {
			return true
		}
	}
	return false
}

// ruleAt returns the most specific rule at exactly p (wildcards allowed).
func ruleAt(rules []Rule, part, p string) *Rule {
	var best *Rule
	for i := range rules {
		r := &rules[i]
		if r.Part == part && pathMatches(r.Path, p) {
			if best == nil || len(r.Path) > len(best.Path) {
				best = r
			}
		}
	}
	return best
}

var segRE = regexp.MustCompile(`\[(\*|\d+|'[^']*')\]|\.([^.\[]+)`)

func segments(p string) []string {
	p = strings.TrimPrefix(p, "$")
	var out []string
	for _, m := range segRE.FindAllStringSubmatch(p, -1) {
		switch {
		case m[2] != "":
			out = append(out, m[2])
		case strings.HasPrefix(m[1], "'"):
			out = append(out, strings.Trim(m[1], "'"))
		default:
			out = append(out, "["+m[1]+"]")
		}
	}
	return out
}

func segMatch(rule, val string) bool {
	if rule == val || rule == "*" || rule == "[*]" {
		return true
	}
	return false
}

func pathMatches(rule, p string) bool {
	rs, ps := segments(rule), segments(p)
	if len(rs) != len(ps) {
		return false
	}
	for i := range rs {
		if !segMatch(rs[i], ps[i]) {
			return false
		}
	}
	return true
}

func pathCovers(rule, p string) bool {
	rs, ps := segments(rule), segments(p)
	if len(rs) > len(ps) {
		return false
	}
	for i := range rs {
		if !segMatch(rs[i], ps[i]) {
			return false
		}
	}
	return true
}

func str(v any) string { s, _ := v.(string); return s }
