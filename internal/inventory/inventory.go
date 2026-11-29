// Package inventory lists a project's source and test files and works out which source files
// have tests. It only reads files.
package inventory

import (
	"bufio"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/saadrupai/breakwater/internal/detect"
)

// Test coverage of a source file, judged from file names (not from running anything).
const (
	Direct  = "direct"  // a test file for this file exists (foo.go ↔ foo_test.go, cart.ts ↔ cart.test.ts)
	Package = "package" // no matching test, but its Go package has tests
	None    = "none"
)

// File is one first-party source file.
type File struct {
	Path     string   `json:"path"` // relative to the workspace root
	Lines    int      `json:"lines"`
	Tested   string   `json:"tested"`
	Coverage *float64 `json:"coverage,omitempty"` // measured line coverage in percent, when a report covers this file
	Missed   []int    `json:"missed,omitempty"`   // lines no test executed (from the coverage report)
	Hit      []int    `json:"hit,omitempty"`      // lines tests executed
}

// Inventory is one project's files.
type Inventory struct {
	Project   detect.Project `json:"project"`
	Sources   []File         `json:"sources"`
	TestFiles []string       `json:"test_files"`
}

// Untested returns source files with no test at all.
func (inv Inventory) Untested() []File {
	var out []File
	for _, f := range inv.Sources {
		if f.Tested == None {
			out = append(out, f)
		}
	}
	return out
}

// TestedRatio is the share of source lines that sit in files with a direct or package-level test.
func (inv Inventory) TestedRatio() float64 {
	total, tested := 0, 0
	for _, f := range inv.Sources {
		total += f.Lines
		if f.Tested != None {
			tested += f.Lines
		}
	}
	if total == 0 {
		return 0
	}
	return float64(tested) / float64(total)
}

var exts = map[string][]string{
	detect.Go:     {".go"},
	detect.Node:   {".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".vue", ".svelte"},
	detect.Python: {".py"},
	detect.Java:   {".java", ".kt"},
	detect.PHP:    {".php"},
	detect.Ruby:   {".rb"},
	detect.Rust:   {".rs"},
	detect.DotNet: {".cs", ".fs", ".vb"},
	detect.Scala:  {".scala", ".sc"},
	detect.Swift:  {".swift"},
	detect.CPP:    {".c", ".cc", ".cpp", ".cxx", ".h", ".hh", ".hpp", ".hxx"},
	detect.Elixir: {".ex", ".exs"},
	detect.Dart:   {".dart"},
}

// Build inventories every project in ws. Folders that belong to a nested project are left
// to that project, so nothing is counted twice.
func Build(ws *detect.Workspace) []Inventory {
	roots := map[string]bool{}
	for _, p := range ws.Projects {
		roots[p.Path] = true
	}
	var out []Inventory
	for _, p := range ws.Projects {
		out = append(out, build(ws, p, roots))
	}
	return out
}

func build(ws *detect.Workspace, p detect.Project, roots map[string]bool) Inventory {
	root := ws.Root
	inv := Inventory{Project: p}
	dir := filepath.Join(root, filepath.FromSlash(p.Path))
	type src struct {
		rel, dir, key string
		lines         int
	}
	var sources []src
	testKeys := map[string]bool{} // normalised base names of test files (dir-scoped for Go)
	goTestDirs := map[string]bool{}
	imported := map[string]bool{} // workspace-relative paths (no extension) that tests import

	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if path != dir && (detect.SkipDir(d.Name()) || roots[rel] || ws.Ignored(path)) {
				return filepath.SkipDir
			}
			return nil
		}
		if ws.Ignored(path) {
			return nil
		}
		if !hasExt(d.Name(), exts[p.Stack]) || skipFile(d.Name()) {
			return nil
		}
		fdir := filepath.ToSlash(filepath.Dir(rel))
		if isTest(p.Stack, rel, d.Name()) {
			inv.TestFiles = append(inv.TestFiles, rel)
			key := normalise(d.Name())
			if p.Stack == detect.Go {
				goTestDirs[fdir] = true
				key = fdir + "/" + key
			}
			testKeys[key] = true
			for _, imp := range importsOf(p.Stack, root, rel, p.Path) {
				imported[imp] = true
			}
			return nil
		}
		if p.Stack == detect.Elixir && strings.HasSuffix(d.Name(), ".exs") {
			return nil // config and scripts; only test .exs files count, and those were handled above
		}
		lines, generated := countLines(path)
		if generated || lines == 0 {
			return nil
		}
		if p.Stack == detect.Rust && hasInlineTests(path) {
			// unit tests live in the same file (#[cfg(test)] mod tests)
			testKeys[normalise(d.Name())+"#inline:"+rel] = true
		}
		sources = append(sources, src{rel: rel, dir: fdir, key: normalise(d.Name()), lines: lines})
		return nil
	})

	for _, s := range sources {
		f := File{Path: s.rel, Lines: s.lines, Tested: None}
		key := s.key
		if p.Stack == detect.Go {
			key = s.dir + "/" + s.key
		}
		noExt := strings.TrimSuffix(s.rel, filepath.Ext(s.rel))
		switch {
		case testKeys[key] || testKeys[s.key+"#inline:"+s.rel] || imported[noExt] || (filepath.Base(noExt) == "index" && imported[filepath.ToSlash(filepath.Dir(noExt))]):
			f.Tested = Direct
		case p.Stack == detect.Go && goTestDirs[s.dir]:
			f.Tested = Package
		}
		inv.Sources = append(inv.Sources, f)
	}
	sort.Slice(inv.Sources, func(i, j int) bool { return inv.Sources[i].Path < inv.Sources[j].Path })
	sort.Strings(inv.TestFiles)
	return inv
}

var (
	jsImportRE = regexp.MustCompile(`(?:from\s+|require\(\s*|import\(\s*|import\s+)['"](\.{1,2}/[^'"]+)['"]`)
	typeOnlyRE = regexp.MustCompile(`(?m)^\s*(?:import|export)\s+type\s[^;\n]*(?:;|$)`)
	pyImportRE = regexp.MustCompile(`(?m)^\s*(?:from\s+([A-Za-z_][\w.]*)\s+import|import\s+([A-Za-z_][\w.]*))`)
)

// importsOf returns the first-party files a test imports, as workspace-relative paths without
// extension, so a test in test/ that imports ../src/agent marks src/agent.ts as tested.
func importsOf(stack, root, rel, projectPath string) []string {
	if stack != detect.Node && stack != detect.Python {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return nil
	}
	var out []string
	dir := filepath.ToSlash(filepath.Dir(rel))
	if stack == detect.Node {
		code := typeOnlyRE.ReplaceAllString(string(data), "") // `import type` runs no code
		for _, m := range jsImportRE.FindAllStringSubmatch(code, -1) {
			target := filepath.ToSlash(filepath.Clean(filepath.Join(dir, m[1])))
			for _, ext := range exts[detect.Node] {
				target = strings.TrimSuffix(target, ext)
			}
			out = append(out, target)
		}
		return out
	}
	for _, m := range pyImportRE.FindAllStringSubmatch(string(data), -1) {
		mod := m[1]
		if mod == "" {
			mod = m[2]
		}
		modPath := strings.ReplaceAll(mod, ".", "/")
		for _, base := range []string{projectPath, projectPath + "/src", dir} {
			out = append(out, filepath.ToSlash(filepath.Clean(filepath.Join(base, modPath))))
		}
	}
	return out
}

func hasExt(name string, list []string) bool {
	for _, e := range list {
		if strings.HasSuffix(name, e) {
			return true
		}
	}
	return false
}

// skipFile drops type declarations, config and generated files that aren't worth testing.
func skipFile(name string) bool {
	n := strings.ToLower(name)
	return strings.HasSuffix(n, ".d.ts") || strings.Contains(n, ".config.") || strings.HasSuffix(n, ".pb.go") ||
		strings.HasSuffix(n, ".g.dart") || strings.HasSuffix(n, ".freezed.dart") || strings.HasSuffix(n, ".designer.cs") ||
		strings.HasSuffix(n, ".g.cs") || n == "assemblyinfo.cs" || n == "package.swift" || n == "build.rs" || n == "mix.exs" ||
		strings.HasSuffix(n, "_gen.go") || strings.HasSuffix(n, ".gen.go") || strings.HasSuffix(n, "_mock.go") ||
		n == "__init__.py" || n == "conftest.py" || n == "setup.py" || n == "manage.py"
}

func isTest(stack, rel, name string) bool {
	n := strings.ToLower(name)
	inTestDir := strings.Contains("/"+strings.ToLower(rel), "/test/") || strings.Contains("/"+strings.ToLower(rel), "/tests/") || strings.Contains(rel, "__tests__/")
	switch stack {
	case detect.Go:
		return strings.HasSuffix(n, "_test.go")
	case detect.Node:
		return strings.Contains(n, ".test.") || strings.Contains(n, ".spec.") || strings.Contains(n, ".cy.") || inTestDir ||
			strings.Contains("/"+rel, "/e2e/") || strings.Contains("/"+rel, "/cypress/")
	case detect.Python:
		return strings.HasPrefix(n, "test_") || strings.HasSuffix(n, "_test.py") || inTestDir
	case detect.Java:
		return strings.Contains(rel, "src/test/") || strings.HasSuffix(name, "Test.java") || strings.HasSuffix(name, "Tests.java") || strings.HasSuffix(name, "Test.kt")
	case detect.PHP:
		return strings.HasSuffix(name, "Test.php") || inTestDir
	case detect.Ruby:
		return strings.HasSuffix(n, "_spec.rb") || strings.HasSuffix(n, "_test.rb")
	case detect.Rust:
		return strings.HasPrefix(rel+"/", "tests/") || strings.Contains("/"+rel, "/tests/") || strings.HasSuffix(n, "_test.rs")
	case detect.DotNet:
		return strings.HasSuffix(n, "tests.cs") || strings.HasSuffix(n, "test.cs") || strings.HasSuffix(n, "tests.fs") || strings.HasSuffix(n, "test.fs") ||
			dirLooksLikeTests(rel)
	case detect.Scala:
		return strings.Contains(rel, "src/test/") || strings.HasSuffix(name, "Spec.scala") || strings.HasSuffix(name, "Test.scala") || strings.HasSuffix(name, "Suite.scala")
	case detect.Swift:
		return strings.HasPrefix(rel+"/", "Tests/") || strings.Contains("/"+rel, "/Tests/") || strings.HasSuffix(name, "Tests.swift")
	case detect.CPP:
		return inTestDir || strings.HasSuffix(strings.TrimSuffix(n, filepath.Ext(n)), "_test") || strings.HasPrefix(n, "test_") ||
			strings.HasSuffix(strings.TrimSuffix(name, filepath.Ext(name)), "Test")
	case detect.Elixir:
		return strings.HasSuffix(n, "_test.exs") || (inTestDir && strings.HasSuffix(n, ".exs"))
	case detect.Dart:
		return strings.HasSuffix(n, "_test.dart") || inTestDir
	}
	return false
}

// dirLooksLikeTests matches .NET test projects such as tests/Api.Tests/… or Orders.UnitTests/….
func dirLooksLikeTests(rel string) bool {
	for _, seg := range strings.Split(filepath.ToSlash(filepath.Dir(rel)), "/") {
		l := strings.ToLower(seg)
		if l == "test" || l == "tests" || strings.HasSuffix(l, ".tests") || strings.HasSuffix(l, ".test") ||
			strings.HasSuffix(l, ".unittests") || strings.HasSuffix(l, ".integrationtests") || strings.HasSuffix(l, "tests") {
			return true
		}
	}
	return false
}

func hasInlineTests(path string) bool {
	data, err := os.ReadFile(path)
	return err == nil && strings.Contains(string(data), "#[cfg(test)]")
}

// normalise turns cart.test.ts, test_tax.py, OrderServiceTest.java and order_test.go into the
// base name of the file they test, so tests can be matched to sources by name.
func normalise(name string) string {
	n := name
	for {
		ext := filepath.Ext(n)
		if ext == "" || len(n) == len(ext) {
			break
		}
		n = strings.TrimSuffix(n, ext)
		if ext == ".test" || ext == ".spec" {
			continue
		}
		if e := filepath.Ext(n); e == ".test" || e == ".spec" {
			continue
		}
		break
	}
	n = strings.TrimPrefix(n, "test_")
	for _, s := range []string{"_test", "_spec", "Tests", "Test", "Spec", "Suite"} {
		if strings.HasSuffix(n, s) && len(n) > len(s) {
			n = strings.TrimSuffix(n, s)
			break
		}
	}
	return strings.ToLower(n)
}

// countLines counts non-blank lines and reports files marked as generated.
func countLines(path string) (int, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	n := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if n < 5 && strings.Contains(line, "Code generated") && strings.Contains(line, "DO NOT EDIT") {
			return 0, true
		}
		if line != "" {
			n++
		}
	}
	return n, false
}

// TestsFor returns the project's test files that look like they test file (same base name, or
// for Go the same package folder).
func TestsFor(inv Inventory, file string) []string {
	key := normalise(filepath.Base(file))
	dir := filepath.ToSlash(filepath.Dir(file))
	var out []string
	for _, t := range inv.TestFiles {
		if normalise(filepath.Base(t)) == key || (inv.Project.Stack == detect.Go && filepath.ToSlash(filepath.Dir(t)) == dir) {
			out = append(out, t)
		}
	}
	return out
}

// SuggestTestPath proposes where a new test for file goes, following each stack's convention.
func SuggestTestPath(p detect.Project, file string) string {
	dir := filepath.ToSlash(filepath.Dir(file))
	base := filepath.Base(file)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	proj := p.Path
	join := func(parts ...string) string {
		if proj == "." || proj == "" {
			return filepath.ToSlash(filepath.Join(parts...))
		}
		return filepath.ToSlash(filepath.Join(append([]string{proj}, parts...)...))
	}
	inProj := strings.TrimPrefix(file, proj+"/")
	switch p.Stack {
	case detect.Go:
		return dir + "/" + stem + "_test.go"
	case detect.Node:
		return dir + "/" + stem + ".test" + ext
	case detect.Python:
		return join("tests", "test_"+stem+".py")
	case detect.Java:
		if i := strings.Index(inProj, "src/main/"); i >= 0 {
			return join(strings.Replace(filepath.Dir(inProj), "src/main/", "src/test/", 1), stem+"Test"+ext)
		}
		return dir + "/" + stem + "Test" + ext
	case detect.Scala:
		return join(strings.Replace(filepath.Dir(inProj), "src/main/", "src/test/", 1), stem+"Spec.scala")
	case detect.Rust:
		return file + " (inline: #[cfg(test)] mod tests at the bottom)"
	case detect.DotNet:
		return join("tests", stem+"Tests"+ext)
	case detect.Ruby:
		return join("spec", stem+"_spec.rb")
	case detect.PHP:
		return join("tests", stem+"Test.php")
	case detect.Elixir:
		return join("test", stem+"_test.exs")
	case detect.Dart:
		return join("test", stem+"_test.dart")
	case detect.Swift:
		return join("Tests", stem+"Tests.swift")
	case detect.CPP:
		return join("tests", stem+"_test"+ext)
	}
	return dir + "/" + stem + "_test" + ext
}

// LooksLikeTest reports whether path is a test file in any supported stack.
func LooksLikeTest(path string) bool {
	rel := filepath.ToSlash(path)
	name := filepath.Base(rel)
	for _, stack := range []string{detect.Go, detect.Node, detect.Python, detect.Java, detect.PHP, detect.Ruby, detect.DotNet, detect.Scala, detect.Swift, detect.CPP, detect.Elixir, detect.Dart} {
		if hasExt(name, exts[stack]) && isTest(stack, rel, name) {
			return true
		}
	}
	return false
}

// ImportsOf returns the first-party files a file imports (workspace-relative, no extension), for
// Node and Python. Used to follow import chains from changed code to the tests that reach it.
func ImportsOf(stack, root, rel, projectPath string) []string {
	return importsOf(stack, root, rel, projectPath)
}
