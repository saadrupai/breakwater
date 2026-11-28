// Package contract compares two versions of an API contract and finds the services that call
// whatever changed, so a provider change doesn't silently break its consumers.
package contract

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/saadrupai/breakwater/internal/apispec"
	"github.com/saadrupai/breakwater/internal/inventory"
)

// Severity of a contract change.
const (
	Breaking = "breaking"
	Safe     = "safe"
)

// Change is one difference between the old and new contract.
type Change struct {
	Severity string `json:"severity"`
	Op       string `json:"op"` // "POST /orders", "pkg.Service/Method" or "message Order"
	What     string `json:"what"`
}

func opKey(op apispec.Operation) string {
	if op.Kind == "grpc" {
		return op.Path
	}
	return op.Method + " " + op.Path
}

// Diff lists changes from old to new. Breaking means existing clients can stop working.
func Diff(old, cur *apispec.Spec) []Change {
	var out []Change
	oldOps, curOps := map[string]apispec.Operation{}, map[string]apispec.Operation{}
	for _, o := range old.Operations {
		oldOps[opKey(o)] = o
	}
	for _, o := range cur.Operations {
		curOps[opKey(o)] = o
	}
	for k, o := range oldOps {
		n, ok := curOps[k]
		if !ok {
			out = append(out, Change{Breaking, k, "operation removed"})
			continue
		}
		if o.Kind == "grpc" {
			if o.Request != n.Request || o.Response != n.Response {
				out = append(out, Change{Breaking, k, fmt.Sprintf("signature changed from (%s) → %s to (%s) → %s", o.Request, o.Response, n.Request, n.Response)})
			}
			if o.Streaming != n.Streaming {
				out = append(out, Change{Breaking, k, "streaming mode changed"})
			}
			continue
		}
		out = append(out, httpDiff(k, o, n)...)
	}
	for k := range curOps {
		if _, ok := oldOps[k]; !ok {
			out = append(out, Change{Safe, k, "operation added"})
		}
	}
	out = append(out, messageDiff(old.Messages, cur.Messages)...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Severity != out[j].Severity {
			return out[i].Severity == Breaking
		}
		return out[i].Op+out[i].What < out[j].Op+out[j].What
	})
	return out
}

func httpDiff(k string, o, n apispec.Operation) []Change {
	var out []Change
	oldParams := map[string]apispec.Param{}
	for _, p := range o.Params {
		oldParams[p.In+":"+p.Name] = p
	}
	for _, p := range n.Params {
		op, existed := oldParams[p.In+":"+p.Name]
		switch {
		case !existed && p.Required:
			out = append(out, Change{Breaking, k, fmt.Sprintf("new required %s parameter %q", p.In, p.Name)})
		case existed && p.Required && !op.Required:
			out = append(out, Change{Breaking, k, fmt.Sprintf("%s parameter %q became required", p.In, p.Name)})
		case existed && typeOf(op.Schema) != typeOf(p.Schema) && typeOf(op.Schema) != "":
			out = append(out, Change{Breaking, k, fmt.Sprintf("%s parameter %q type %s → %s", p.In, p.Name, typeOf(op.Schema), typeOf(p.Schema))})
		}
	}
	// request body: new required fields or changed types break existing callers
	if n.BodyRequired && !o.BodyRequired && o.Body == nil {
		out = append(out, Change{Breaking, k, "request body became required"})
	}
	out = append(out, schemaDiff(k, "request", o.Body, n.Body, true)...)
	// responses: removed fields or changed types break existing readers
	for code, os := range o.Responses {
		if !strings.HasPrefix(code, "2") {
			continue
		}
		ns, ok := n.Responses[code]
		if !ok {
			if len(successCodes(n)) > 0 {
				out = append(out, Change{Breaking, k, fmt.Sprintf("success status %s no longer returned (now %s)", code, strings.Join(successCodes(n), ", "))})
			}
			continue
		}
		out = append(out, schemaDiff(k, "response "+code, os, ns, false)...)
	}
	return out
}

func successCodes(op apispec.Operation) []string {
	var c []string
	for code := range op.Responses {
		if strings.HasPrefix(code, "2") {
			c = append(c, code)
		}
	}
	sort.Strings(c)
	return c
}

func typeOf(s *apispec.Schema) string {
	if s == nil {
		return ""
	}
	return s.Type
}

// schemaDiff compares two object schemas. For requests, new required fields and narrower enums
// break callers; for responses, removed fields, removed enum guarantees and type changes break readers.
func schemaDiff(op, where string, o, n *apispec.Schema, request bool) []Change {
	var out []Change
	if o == nil || n == nil {
		return out
	}
	if o.Type != "" && n.Type != "" && o.Type != n.Type {
		return append(out, Change{Breaking, op, fmt.Sprintf("%s type %s → %s", where, o.Type, n.Type)})
	}
	if o.Type == "array" && o.Items != nil && n.Items != nil {
		return schemaDiff(op, where+"[]", o.Items, n.Items, request)
	}
	oldReq := map[string]bool{}
	for _, r := range o.Required {
		oldReq[r] = true
	}
	for name, os := range o.Properties {
		ns, ok := n.Properties[name]
		switch {
		case !ok && !request:
			out = append(out, Change{Breaking, op, fmt.Sprintf("%s field %q removed", where, name)})
		case !ok && request:
			out = append(out, Change{Safe, op, fmt.Sprintf("%s field %q no longer documented", where, name)})
		case typeOf(os) != "" && typeOf(ns) != "" && typeOf(os) != typeOf(ns):
			out = append(out, Change{Breaking, op, fmt.Sprintf("%s field %q type %s → %s", where, name, typeOf(os), typeOf(ns))})
		case request && len(ns.Enum) > 0 && len(os.Enum) > 0:
			for _, v := range os.Enum {
				if !inEnum(ns.Enum, v) {
					out = append(out, Change{Breaking, op, fmt.Sprintf("%s field %q no longer accepts %v", where, name, v)})
				}
			}
		case !request && len(ns.Enum) > 0 && len(os.Enum) > 0:
			for _, v := range ns.Enum {
				if !inEnum(os.Enum, v) {
					out = append(out, Change{Breaking, op, fmt.Sprintf("%s field %q can now be %v, which old clients don't expect", where, name, v)})
				}
			}
		}
	}
	for _, r := range n.Required {
		if !oldReq[r] && request {
			out = append(out, Change{Breaking, op, fmt.Sprintf("%s field %q is now required", where, r)})
		}
		if !oldReq[r] && !request {
			out = append(out, Change{Safe, op, fmt.Sprintf("%s field %q is now always present", where, r)})
		}
	}
	for name := range n.Properties {
		if _, ok := o.Properties[name]; !ok && !(request && contains(n.Required, name)) {
			out = append(out, Change{Safe, op, fmt.Sprintf("%s field %q added", where, name)})
		}
	}
	if !request {
		for _, r := range o.Required {
			if !contains(n.Required, r) {
				if _, still := n.Properties[r]; still {
					out = append(out, Change{Breaking, op, fmt.Sprintf("%s field %q is no longer guaranteed", where, r)})
				}
			}
		}
	}
	return out
}

func inEnum(list []any, v any) bool {
	for _, x := range list {
		if fmt.Sprint(x) == fmt.Sprint(v) {
			return true
		}
	}
	return false
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// messageDiff applies protobuf wire-compatibility rules: field numbers and types must not change,
// and removed fields' numbers must not be reused.
func messageDiff(old, cur map[string]map[string]apispec.Field) []Change {
	var out []Change
	for msg, fields := range old {
		nf, ok := cur[msg]
		if !ok {
			out = append(out, Change{Breaking, "message " + msg, "message removed"})
			continue
		}
		byNumber := map[int]string{}
		for name, f := range nf {
			byNumber[f.Number] = name
		}
		for name, f := range fields {
			n, ok := nf[name]
			switch {
			case !ok:
				if reuse, taken := byNumber[f.Number]; taken {
					out = append(out, Change{Breaking, "message " + msg, fmt.Sprintf("field %q removed and its number %d reused by %q", name, f.Number, reuse)})
				} else {
					out = append(out, Change{Breaking, "message " + msg, fmt.Sprintf("field %q (number %d) removed; reserve the number so it is never reused", name, f.Number)})
				}
			case n.Number != f.Number:
				out = append(out, Change{Breaking, "message " + msg, fmt.Sprintf("field %q number %d → %d", name, f.Number, n.Number)})
			case n.Type != f.Type:
				out = append(out, Change{Breaking, "message " + msg, fmt.Sprintf("field %q type %s → %s", name, f.Type, n.Type)})
			}
		}
		for name, f := range nf {
			if _, ok := fields[name]; !ok {
				if _, clash := byNumberOld(fields)[f.Number]; !clash {
					out = append(out, Change{Safe, "message " + msg, fmt.Sprintf("field %q added", name)})
				}
			}
		}
	}
	return out
}

func byNumberOld(fields map[string]apispec.Field) map[int]string {
	m := map[int]string{}
	for name, f := range fields {
		m[f.Number] = name
	}
	return m
}

// Consumer is a place in another project's code that calls an operation.
type Consumer struct {
	Op      string `json:"op"`
	Project string `json:"project"`
	Where   string `json:"where"` // file:line
	Code    string `json:"code"`
}

// Consumers finds non-test source lines in other projects that call the given operations
// (HTTP path pattern or RPC/message name).
func Consumers(root string, invs []inventory.Inventory, providerPath string, spec *apispec.Spec, ops []string) []Consumer {
	type matcher struct {
		op string
		re *regexp.Regexp
	}
	var ms []matcher
	want := map[string]bool{}
	for _, o := range ops {
		want[o] = true
	}
	for _, op := range spec.Operations {
		k := opKey(op)
		if !want[k] {
			continue
		}
		if op.Kind == "grpc" {
			ms = append(ms, matcher{k, regexp.MustCompile(`\b` + regexp.QuoteMeta(op.Method) + `\s*\(`)})
		} else {
			ms = append(ms, matcher{k, pathPattern(op.Path)})
		}
	}
	for _, o := range ops {
		if strings.HasPrefix(o, "message ") {
			name := strings.TrimPrefix(o, "message ")
			ms = append(ms, matcher{o, regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`)})
		}
	}
	var out []Consumer
	for _, inv := range invs {
		if inv.Project.Path == providerPath {
			continue
		}
		for _, f := range inv.Sources {
			data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f.Path)))
			if err != nil {
				continue
			}
			for i, line := range strings.Split(string(data), "\n") {
				for _, m := range ms {
					if m.re.MatchString(line) {
						out = append(out, Consumer{Op: m.op, Project: inv.Project.Name, Where: fmt.Sprintf("%s:%d", f.Path, i+1), Code: strings.TrimSpace(line)})
					}
				}
			}
		}
	}
	return out
}

// pathPattern matches a client calling /orders/{id}: literals with a value, template strings,
// format verbs or concatenation after the static prefix.
func pathPattern(path string) *regexp.Regexp {
	var parts []string
	static := true
	var prefix []string
	for _, seg := range strings.Split(strings.Trim(path, "/"), "/") {
		if strings.HasPrefix(seg, "{") {
			parts = append(parts, `[^/\s"'`+"`"+`?#)]+`)
			static = false
			continue
		}
		parts = append(parts, regexp.QuoteMeta(seg))
		if static {
			prefix = append(prefix, regexp.QuoteMeta(seg))
		}
	}
	end := `(?:$|[?"'` + "`" + `#\s)\],;])`
	full := `/` + strings.Join(parts, `/`) + end
	if static || len(prefix) == 0 {
		return regexp.MustCompile(full)
	}
	return regexp.MustCompile(full + `|/` + strings.Join(prefix, `/`) + `/["'` + "`" + `]\s*(?:\+|,|\.)`)
}
