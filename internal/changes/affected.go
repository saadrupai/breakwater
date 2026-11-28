package changes

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/saadrupai/breakwater/internal/apispec"
	"github.com/saadrupai/breakwater/internal/detect"
	"github.com/saadrupai/breakwater/internal/inventory"
)

// Scopes: how narrowly a project's affected tests can be run.
const (
	ScopeGoPackages = "go packages"    // exact: changed packages and everything importing them
	ScopeTestFiles  = "test files"     // test files that reach the change through imports
	ScopeRelated    = "related (jest)" // jest --findRelatedTests
	ScopeClasses    = "test classes"   // JVM: matching test classes
	ScopeSuite      = "whole suite"    // no safe way to narrow it down
	ScopeNone       = "nothing to run" // only non-code files changed
)

// Affected is what a change means for one project.
type Affected struct {
	Project     detect.Project `json:"project"`
	Sources     []File         `json:"sources"`      // changed source files
	TestsEdited []string       `json:"tests_edited"` // changed test files
	Tests       []string       `json:"tests"`        // test files to run (workspace-relative)
	GoPackages  []string       `json:"go_packages"`  // import paths to test (Go)
	Untested    []string       `json:"untested"`     // changed sources no test reaches
	Scope       string         `json:"scope"`
	APIOps      []string       `json:"api_ops"` // API operations whose handlers changed
}

// Compute maps a change set onto projects and finds the tests that exercise the change.
func Compute(ws *detect.Workspace, invs []inventory.Inventory, set Set, specs []*apispec.Spec) []Affected {
	byPath := map[string]File{}
	for _, f := range set.Files {
		byPath[f.Path] = f
	}
	var out []Affected
	for _, inv := range invs {
		a := Affected{Project: inv.Project}
		isTest := map[string]bool{}
		for _, t := range inv.TestFiles {
			isTest[t] = true
			if _, ok := byPath[t]; ok {
				a.TestsEdited = append(a.TestsEdited, t)
			}
		}
		for _, s := range inv.Sources {
			if f, ok := byPath[s.Path]; ok {
				a.Sources = append(a.Sources, f)
			}
		}
		// deleted sources are not in the inventory any more but still affect their importers
		for _, f := range set.Files {
			if f.Status == "deleted" && inProject(f.Path, inv.Project.Path) && !isTest[f.Path] && hasCodeExt(f.Path) {
				a.Sources = append(a.Sources, f)
			}
		}
		if len(a.Sources) == 0 && len(a.TestsEdited) == 0 {
			continue
		}
		switch inv.Project.Stack {
		case detect.Go:
			goAffected(ws.Root, inv, &a)
		case detect.Node:
			if jestScript(ws.Root, inv.Project) {
				a.Scope = ScopeRelated
				graphAffected(ws.Root, inv, &a)
			} else {
				graphAffected(ws.Root, inv, &a)
				a.Scope = ScopeSuite // node:test/mocha scripts often set loaders; run the suite, report the graph
			}
		case detect.Python:
			graphAffected(ws.Root, inv, &a)
			a.Scope = ScopeTestFiles
		case detect.Java:
			classAffected(ws.Root, inv, &a)
			a.Scope = ScopeClasses
		default:
			for _, s := range a.Sources {
				if len(inventory.TestsFor(inv, s.Path)) == 0 {
					a.Untested = append(a.Untested, s.Path)
				}
			}
			a.Tests = append(a.Tests, a.TestsEdited...)
			a.Scope = ScopeSuite
		}
		if len(a.Tests) == 0 && len(a.GoPackages) == 0 && a.Scope != ScopeSuite {
			a.Scope = ScopeNone
		}
		a.APIOps = touchedOps(ws.Root, a.Sources, specs)
		sort.Strings(a.Tests)
		sort.Strings(a.Untested)
		out = append(out, a)
	}
	return out
}

func inProject(path, project string) bool {
	return project == "." || project == "" || strings.HasPrefix(path, project+"/")
}

var codeExts = []string{".go", ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".py", ".java", ".kt", ".cs", ".rs", ".rb", ".php", ".scala", ".swift", ".c", ".cc", ".cpp", ".h", ".hpp", ".ex", ".dart"}

func hasCodeExt(p string) bool {
	for _, e := range codeExts {
		if strings.HasSuffix(p, e) {
			return true
		}
	}
	return false
}

func noExt(p string) string { return strings.TrimSuffix(p, filepath.Ext(p)) }

// graphAffected follows imports backwards from changed files to the test files that reach them.
func graphAffected(root string, inv inventory.Inventory, a *Affected) {
	importers := map[string][]string{} // file (no ext) -> files importing it
	all := append([]string{}, inv.TestFiles...)
	for _, s := range inv.Sources {
		all = append(all, s.Path)
	}
	for _, f := range all {
		for _, imp := range inventory.ImportsOf(inv.Project.Stack, root, f, inv.Project.Path) {
			importers[imp] = append(importers[imp], f)
			if strings.HasSuffix(imp, "/index") { // import of a folder
				importers[strings.TrimSuffix(imp, "/index")] = append(importers[strings.TrimSuffix(imp, "/index")], f)
			}
		}
	}
	isTest := map[string]bool{}
	for _, t := range inv.TestFiles {
		isTest[t] = true
	}
	tests := map[string]bool{}
	for _, t := range a.TestsEdited {
		tests[t] = true
	}
	for _, s := range a.Sources {
		reached := false
		seen := map[string]bool{}
		queue := []string{noExt(s.Path)}
		if filepath.Base(noExt(s.Path)) == "index" {
			queue = append(queue, filepath.ToSlash(filepath.Dir(s.Path)))
		}
		if filepath.Base(noExt(s.Path)) == "__init__" {
			queue = append(queue, filepath.ToSlash(filepath.Dir(s.Path)))
		}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			if seen[cur] {
				continue
			}
			seen[cur] = true
			for _, imp := range importers[cur] {
				if isTest[imp] {
					tests[imp] = true
					reached = true
					continue
				}
				queue = append(queue, noExt(imp))
			}
		}
		for _, t := range inventory.TestsFor(inv, s.Path) { // name match: cart.ts <-> cart.test.ts
			tests[t] = true
			reached = true
		}
		if !reached {
			a.Untested = append(a.Untested, s.Path)
		}
	}
	for t := range tests {
		a.Tests = append(a.Tests, t)
	}
	if a.Scope == "" {
		a.Scope = ScopeTestFiles
	}
}

type goPkg struct {
	ImportPath   string
	Dir          string
	Imports      []string
	TestImports  []string
	XTestImports []string
	TestGoFiles  []string
	XTestGoFiles []string
}

// goAffected uses the go tool's own package graph: changed packages plus every package in the
// module whose code or tests import them, transitively.
func goAffected(root string, inv inventory.Inventory, a *Affected) {
	modDir := filepath.Join(root, filepath.FromSlash(inv.Project.Path))
	pkgs, err := goList(modDir)
	if err != nil || len(pkgs) == 0 {
		graphFallback(inv, a)
		return
	}
	byDir := map[string]goPkg{}
	reverse := map[string][]string{}
	for _, p := range pkgs {
		byDir[filepath.Clean(p.Dir)] = p
		for _, imp := range append(append(append([]string{}, p.Imports...), p.TestImports...), p.XTestImports...) {
			reverse[imp] = append(reverse[imp], p.ImportPath)
		}
	}
	byPath := map[string]goPkg{}
	for _, p := range pkgs {
		byPath[p.ImportPath] = p
	}
	changed := map[string]bool{}
	for _, f := range append(srcPaths(a.Sources), a.TestsEdited...) {
		dir := filepath.Clean(filepath.Join(root, filepath.FromSlash(filepath.Dir(f))))
		if p, ok := byDir[dir]; ok {
			changed[p.ImportPath] = true
		}
	}
	affected := map[string]bool{}
	queue := make([]string, 0, len(changed))
	for p := range changed {
		queue = append(queue, p)
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if affected[cur] {
			continue
		}
		affected[cur] = true
		queue = append(queue, reverse[cur]...)
	}
	for imp := range affected {
		p := byPath[imp]
		if len(p.TestGoFiles)+len(p.XTestGoFiles) > 0 {
			a.GoPackages = append(a.GoPackages, imp)
			for _, t := range append(append([]string{}, p.TestGoFiles...), p.XTestGoFiles...) {
				rel, _ := filepath.Rel(root, filepath.Join(p.Dir, t))
				a.Tests = append(a.Tests, filepath.ToSlash(rel))
			}
		}
	}
	sort.Strings(a.GoPackages)
	hasTests := func(imp string) bool { q := byPath[imp]; return len(q.TestGoFiles)+len(q.XTestGoFiles) > 0 }
	for _, s := range a.Sources {
		dir := filepath.Clean(filepath.Join(root, filepath.FromSlash(filepath.Dir(s.Path))))
		start, ok := byDir[dir]
		if !ok {
			a.Untested = append(a.Untested, s.Path)
			continue
		}
		// reached if this package, or anything importing it (transitively), has tests
		reached, seen, q := false, map[string]bool{}, []string{start.ImportPath}
		for len(q) > 0 && !reached {
			cur := q[0]
			q = q[1:]
			if seen[cur] {
				continue
			}
			seen[cur] = true
			if hasTests(cur) {
				reached = true
			}
			q = append(q, reverse[cur]...)
		}
		if !reached {
			a.Untested = append(a.Untested, s.Path)
		}
	}
	a.Scope = ScopeGoPackages
}

func graphFallback(inv inventory.Inventory, a *Affected) {
	for _, s := range a.Sources {
		ts := inventory.TestsFor(inv, s.Path)
		if len(ts) == 0 {
			a.Untested = append(a.Untested, s.Path)
		}
		a.Tests = append(a.Tests, ts...)
	}
	a.Tests = append(a.Tests, a.TestsEdited...)
	a.Scope = ScopeSuite
}

func goList(dir string) ([]goPkg, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "list", "-e", "-json=ImportPath,Dir,Imports,TestImports,XTestImports,TestGoFiles,XTestGoFiles", "./...")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		return nil, err
	}
	var pkgs []goPkg
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p goPkg
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			return pkgs, nil
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func srcPaths(fs []File) []string {
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = f.Path
	}
	return out
}

// classAffected picks JVM test classes that match or mention the changed classes.
func classAffected(root string, inv inventory.Inventory, a *Affected) {
	tests := map[string]bool{}
	for _, t := range a.TestsEdited {
		tests[t] = true
	}
	for _, s := range a.Sources {
		class := filepath.Base(noExt(s.Path))
		re := regexp.MustCompile(`\b` + regexp.QuoteMeta(class) + `\b`)
		reached := false
		for _, t := range inv.TestFiles {
			if strings.HasPrefix(filepath.Base(t), class) {
				tests[t], reached = true, true
				continue
			}
			if data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(t))); err == nil && re.Match(data) {
				tests[t], reached = true, true
			}
		}
		if !reached {
			a.Untested = append(a.Untested, s.Path)
		}
	}
	for t := range tests {
		a.Tests = append(a.Tests, t)
	}
}

func jestScript(root string, p detect.Project) bool {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p.Path), "package.json"))
	if err != nil {
		return false
	}
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	_ = json.Unmarshal(data, &pkg)
	s := strings.TrimSpace(pkg.Scripts["test"])
	return strings.HasPrefix(s, "jest") && !strings.Contains(s, "&&")
}

// touchedOps lists API operations whose route string appears in a changed source file.
func touchedOps(root string, sources []File, specs []*apispec.Spec) []string {
	if len(specs) == 0 || len(sources) == 0 {
		return nil
	}
	var texts []string
	for _, s := range sources {
		if data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(s.Path))); err == nil {
			texts = append(texts, string(data))
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, spec := range specs {
		for _, op := range spec.Operations {
			if op.Kind != "http" {
				continue
			}
			re := routeRE(op.Path)
			for _, t := range texts {
				if re.MatchString(t) {
					name := op.Method + " " + op.Path
					if !seen[name] {
						seen[name] = true
						out = append(out, name)
					}
					break
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

// routeRE matches route registrations in any framework: /orders/{id}, /orders/:id, /orders/<id>.
func routeRE(path string) *regexp.Regexp {
	var parts []string
	for _, seg := range strings.Split(strings.Trim(path, "/"), "/") {
		if strings.HasPrefix(seg, "{") {
			parts = append(parts, `(?:\{[^}/]+\}|:[A-Za-z_]\w*|<[^>/]+>|\[[^\]/]+\])`)
		} else {
			parts = append(parts, regexp.QuoteMeta(seg))
		}
	}
	return regexp.MustCompile(`["'` + "`" + `]/` + strings.Join(parts, "/") + `/?["'` + "`" + `]`)
}

// DiffCoverage says how many changed lines tests run.
type DiffCoverage struct {
	File      string `json:"file"`
	Changed   int    `json:"changed"`   // changed executable lines
	Covered   int    `json:"covered"`   // of those, run by tests
	Uncovered []int  `json:"uncovered"` // changed lines no test runs
}

// trivial reports lines that hold no logic: blank, comments, or only closing brackets. Coverage
// tools attribute some of these (e.g. Go's closing brace) to blocks.
func trivial(line string) bool {
	t := strings.TrimSpace(line)
	if t == "" || strings.HasPrefix(t, "//") || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "*") || strings.HasPrefix(t, "/*") {
		return true
	}
	return strings.Trim(t, "})];,") == ""
}

// DiffSource is Diff with trivial lines of src left out.
func DiffSource(f File, hit, missed []int, src string) DiffCoverage {
	lines := strings.Split(src, "\n")
	keep := func(ns []int) []int {
		var out []int
		for _, n := range ns {
			if n >= 1 && n <= len(lines) && !trivial(lines[n-1]) {
				out = append(out, n)
			}
		}
		return out
	}
	return Diff(f, keep(hit), keep(missed))
}

// Diff intersects changed lines with coverage hit/missed lines. Files whose coverage is unknown
// are skipped; for brand-new files every executable line counts as changed.
func Diff(f File, hit, missed []int) DiffCoverage {
	d := DiffCoverage{File: f.Path}
	isHit := map[int]bool{}
	exec := map[int]bool{}
	for _, n := range hit {
		isHit[n], exec[n] = true, true
	}
	for _, n := range missed {
		exec[n] = true
	}
	lines := f.Lines
	if lines == nil { // new file: all its executable lines are new
		for n := range exec {
			lines = append(lines, n)
		}
		sort.Ints(lines)
	}
	for _, n := range lines {
		if !exec[n] {
			continue
		}
		d.Changed++
		if isHit[n] {
			d.Covered++
		} else {
			d.Uncovered = append(d.Uncovered, n)
		}
	}
	return d
}
