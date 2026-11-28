// Package apitest measures which API operations a project's tests exercise, generates test cases
// from a contract, and probes a running server with them.
package apitest

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/saadrupai/breakwater/internal/apispec"
)

// Use is one operation and whether tests reference it.
type Use struct {
	Op     apispec.Operation `json:"op"`
	Tested bool              `json:"tested"`
	Where  []string          `json:"where,omitempty"` // test files (and lines) that reference it
}

// Coverage is API coverage for one spec.
type Coverage struct {
	Spec    string  `json:"spec"`
	Uses    []Use   `json:"uses"`
	Tested  int     `json:"tested"`
	Total   int     `json:"total"`
	Percent float64 `json:"percent"`
}

var methodRE = regexp.MustCompile(`(?i)\b(get|post|put|patch|delete|head|options)\b|Method(Get|Post|Put|Patch|Delete|Head|Options)`)

// pathRegex turns /orders/{id}/items into a pattern that matches how tests write the path:
// literals, template strings, fmt verbs, :params, or a static prefix followed by concatenation.
func pathRegex(path string) (*regexp.Regexp, *regexp.Regexp) {
	segs := strings.Split(strings.Trim(path, "/"), "/")
	var full, prefix []string
	static := true
	for _, s := range segs {
		if strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") {
			full = append(full, `[^/\s"'`+"`"+`?#)]+`)
			static = false
			continue
		}
		q := regexp.QuoteMeta(s)
		full = append(full, q)
		if static {
			prefix = append(prefix, q)
		}
	}
	end := `(?:$|[?"'` + "`" + `#\s)\],;])`
	fullRE := regexp.MustCompile(`/` + strings.Join(full, `/`) + end)
	var concatRE *regexp.Regexp
	if !static && len(prefix) > 0 {
		// "/orders/" + id   or   '/orders/' + id   or   `/orders/` + id
		concatRE = regexp.MustCompile(`/` + strings.Join(prefix, `/`) + `/["'` + "`" + `]\s*(?:\+|,|\.)`)
	}
	return fullRE, concatRE
}

// Measure checks every operation in spec against the test files' contents.
func Measure(root string, spec *apispec.Spec, testFiles []string) Coverage {
	type file struct {
		path  string
		lines []string
		text  string
	}
	var files []file
	for _, f := range testFiles {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
		if err != nil || len(data) > 4<<20 {
			continue
		}
		files = append(files, file{f, strings.Split(string(data), "\n"), string(data)})
	}
	cov := Coverage{Spec: spec.File, Total: len(spec.Operations)}
	for _, op := range spec.Operations {
		u := Use{Op: op}
		if op.Kind == "grpc" {
			nameRE := regexp.MustCompile(`\b` + regexp.QuoteMeta(op.Method) + `\b`)
			for _, f := range files {
				for i, l := range f.lines {
					if nameRE.MatchString(l) {
						u.Where = append(u.Where, fmt.Sprintf("%s:%d", f.path, i+1))
						break
					}
				}
			}
		} else {
			fullRE, concatRE := pathRegex(op.Path)
			for _, f := range files {
				for i, l := range f.lines {
					if !fullRE.MatchString(l) && (concatRE == nil || !concatRE.MatchString(l)) {
						continue
					}
					if methodNear(f.lines, i, op.Method) {
						u.Where = append(u.Where, fmt.Sprintf("%s:%d", f.path, i+1))
						break
					}
				}
			}
		}
		u.Tested = len(u.Where) > 0
		if u.Tested {
			cov.Tested++
		}
		cov.Uses = append(cov.Uses, u)
	}
	if cov.Total > 0 {
		cov.Percent = float64(int(float64(cov.Tested)/float64(cov.Total)*1000)) / 10
	}
	return cov
}

// methodNear looks for the HTTP method within three lines of the path. GET is the default for
// helpers that don't name a method (fetch(url), client.get is still named).
func methodNear(lines []string, i int, method string) bool {
	found := false
	for k := i - 3; k <= i+3; k++ {
		if k < 0 || k >= len(lines) {
			continue
		}
		for _, m := range methodRE.FindAllStringSubmatch(lines[k], -1) {
			found = true
			name := m[1]
			if name == "" {
				name = m[2]
			}
			if strings.EqualFold(name, method) {
				return true
			}
		}
	}
	return !found && method == "GET"
}

// UntestedFirst sorts uses so untested operations come first, then by path.
func UntestedFirst(uses []Use) []Use {
	out := append([]Use(nil), uses...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Tested != out[j].Tested {
			return !out[i].Tested
		}
		return out[i].Op.Path+out[i].Op.Method < out[j].Op.Path+out[j].Op.Method
	})
	return out
}
