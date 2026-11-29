package run

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/saadrupai/breakwater/internal/detect"
)

const goEvents = `{"Action":"run","Package":"x/a","Test":"TestOK"}
{"Action":"pass","Package":"x/a","Test":"TestOK"}
{"Action":"pass","Package":"x/a","Test":"TestOK/sub"}
{"Action":"fail","Package":"x/a","Test":"TestBad"}
{"Action":"skip","Package":"x/a","Test":"TestLater"}
{"Action":"output","Package":"x/a","Output":"coverage: 80.0% of statements\n"}
{"Action":"fail","Package":"x/a"}
{"Action":"output","Package":"x/b","Output":"coverage: 41.0% of statements\n"}
{"Action":"pass","Package":"x/b","Test":"TestB"}
{"Action":"fail","Package":"x/c"}
not json at all
`

func TestParseGoJSON(t *testing.T) {
	res := Result{Coverage: -1}
	parseGoJSON([]byte(goEvents), &res)
	if res.Passed != 2 || res.Failed != 1 || res.Skipped != 1 {
		t.Errorf("counts: %+v", res)
	}
	if res.Coverage != 60.5 {
		t.Errorf("average package coverage: %v", res.Coverage)
	}
	want := []string{"x/a.TestBad", "x/c (package failed)"}
	if !reflect.DeepEqual(res.Failures, want) {
		t.Errorf("failures: %v", res.Failures)
	}
}

func TestParseJUnit(t *testing.T) {
	xmlDoc := `<?xml version="1.0"?><testsuites><testsuite name="pytest">
<testcase classname="tests.test_tax" name="test_ok"/>
<testcase classname="tests.test_tax" name="test_bad"><failure message="x"/></testcase>
<testcase classname="tests.test_io" name="test_err"><error message="y"/></testcase>
<testcase classname="tests.test_io" name="test_skip"><skipped/></testcase>
</testsuite></testsuites>`
	res := Result{}
	if err := parseJUnit([]byte(xmlDoc), &res); err != nil {
		t.Fatal(err)
	}
	if res.Passed != 1 || res.Failed != 2 || res.Skipped != 1 || res.Failures[0] != "tests.test_io.test_err" {
		t.Errorf("%+v", res)
	}
	if parseJUnit(nil, &Result{}) == nil {
		t.Error("empty report should be an error")
	}
}

// fakeExec answers each tool with canned output, the way the real tool prints its summary.
type fakeExec struct {
	calls []string
	out   map[string]string // tool name -> stdout
	err   map[string]string // tool name -> stderr
	fail  map[string]bool
	write map[string]func(args []string) // side effects, e.g. writing a coverage file
}

func (f *fakeExec) exec(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, []byte, error) {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	if w := f.write[name]; w != nil {
		w(args)
	}
	var err error
	if f.fail[name] {
		err = errors.New("exit status 1")
	}
	return []byte(f.out[name]), []byte(f.err[name]), err
}

func flagValue(args []string, prefix string) string {
	for i, a := range args {
		if strings.HasPrefix(a, prefix+"=") {
			return strings.TrimPrefix(a, prefix+"=")
		}
		if a == prefix && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

func TestSummariesForEveryStack(t *testing.T) {
	cases := []struct {
		stack, testCmd, tool, stdout, stderr string
		fail                                 bool
		passed, failed, skipped              int
	}{
		{detect.Rust, "cargo test", "cargo", "test result: ok. 4 passed; 0 failed; 1 ignored\n\ntest result: FAILED. 2 passed; 1 failed; 0 ignored\n", "", true, 6, 1, 1},
		{detect.DotNet, "dotnet test", "dotnet", "Passed!  - Failed:     0, Passed:    12, Skipped:     2, Total:    14", "", false, 12, 0, 2},
		{detect.Ruby, "bundle exec rspec", "bundle", "Finished in 0.1s\n10 examples, 2 failures, 1 pending\n", "", true, 7, 2, 1},
		{detect.Ruby, "bundle exec rake test", "bundle", "5 runs, 9 assertions, 1 failures, 0 errors, 1 skips\n", "", true, 3, 1, 1},
		{detect.PHP, "vendor/bin/phpunit", "phpunit", "OK (8 tests, 20 assertions)\n", "", false, 8, 0, 0},
		{detect.PHP, "vendor/bin/phpunit", "phpunit", "FAILURES!\nTests: 9, Assertions: 15, Failures: 2, Skipped: 1.\n", "", true, 6, 2, 1},
		{detect.Elixir, "mix test", "mix", "Finished in 0.2 seconds\n2 doctests, 10 tests, 1 failure, 3 excluded\n\n[TOTAL]  81.25%\n", "", true, 8, 1, 3},
		// Elixir 1.17's real output (captured in the official image)
		{detect.Elixir, "mix test", "mix", "Finished in 0.01 seconds (0.00s async, 0.01s sync)\n3 tests, 1 failure, 1 skipped\n\nGenerating cover results ...\n\nPercentage | Module\n-----------|----\n    50.00% | Calc\n-----------|----\n    50.00% | Total\n", "", true, 1, 1, 1},
		{detect.Dart, "dart test", "dart", "00:01 +5: loading\n00:02 +9 ~1 -2: Some tests failed.\n", "", true, 9, 2, 1},
		{detect.Swift, "swift test", "swift", "", "Executed 7 tests, with 1 failure (0 unexpected) in 0.1s\n", true, 6, 1, 0},
		{detect.Scala, "sbt test", "sbt", "[info] Passed: Total 5, Failed 1, Errors 0, Passed 4\n", "", true, 4, 1, 0},
	}
	for _, c := range cases {
		f := &fakeExec{out: map[string]string{c.tool: c.stdout}, err: map[string]string{c.tool: c.stderr}, fail: map[string]bool{c.tool: c.fail}}
		r := Runner{Exec: f.exec, TempDir: t.TempDir(), LookPath: func(string) (string, error) { return "", errors.New("no") }}
		res := r.Run(t.TempDir(), detect.Project{Name: c.stack, Path: ".", Stack: c.stack, TestCmd: c.testCmd})
		if !res.Ran || res.Passed != c.passed || res.Failed != c.failed || res.Skipped != c.skipped {
			t.Errorf("%s (%s): got %d/%d/%d ran=%v detail=%q, want %d/%d/%d", c.stack, c.testCmd, res.Passed, res.Failed, res.Skipped, res.Ran, res.Detail, c.passed, c.failed, c.skipped)
		}
		if c.stack == detect.Elixir && res.Coverage != 81.25 && res.Coverage != 50 {
			t.Errorf("mix total coverage: %v", res.Coverage)
		}
	}
}

func TestCoverageFilesAreCollected(t *testing.T) {
	root := t.TempDir()
	// .NET: coverlet writes TestResults/<guid>/coverage.cobertura.xml under --results-directory
	f := &fakeExec{
		out: map[string]string{"dotnet": "Passed!  - Failed: 0, Passed: 3, Skipped: 0"},
		write: map[string]func([]string){"dotnet": func(args []string) {
			dir := filepath.Join(flagValue(args, "--results-directory"), "a1b2")
			_ = os.MkdirAll(dir, 0o755)
			_ = os.WriteFile(filepath.Join(dir, "coverage.cobertura.xml"), []byte(`<coverage line-rate="0.5"><packages><package><classes>
<class filename="src/Calc.cs"><lines><line number="1" hits="1"/><line number="2" hits="0"/></lines></class></classes></package></packages></coverage>`), 0o644)
		}},
	}
	res := Runner{Exec: f.exec, TempDir: t.TempDir()}.Run(root, detect.Project{Name: "app", Path: ".", Stack: detect.DotNet})
	if res.Coverage != 50 || !strings.Contains(res.CoverageSource, "coverlet") || res.Cov == nil {
		t.Errorf("dotnet coverage: %+v", res)
	}

	// Ruby: SimpleCov writes coverage/.resultset.json during the run
	f = &fakeExec{
		out: map[string]string{"bundle": "3 examples, 0 failures"},
		write: map[string]func([]string){"bundle": func([]string) {
			_ = os.MkdirAll(filepath.Join(root, "coverage"), 0o755)
			_ = os.WriteFile(filepath.Join(root, "coverage", ".resultset.json"), []byte(`{"RSpec":{"coverage":{"/app/lib/a.rb":{"lines":[1,0,null,1]}}}}`), 0o644)
		}},
	}
	res = Runner{Exec: f.exec, TempDir: t.TempDir()}.Run(root, detect.Project{Name: "gem", Path: ".", Stack: detect.Ruby, TestCmd: "bundle exec rspec"})
	if res.Coverage != 66.6 || !strings.Contains(res.CoverageSource, "SimpleCov") {
		t.Errorf("ruby coverage: %+v", res)
	}
}

func TestStaleReportsAreNotUsed(t *testing.T) {
	root := t.TempDir()
	old := filepath.Join(root, "coverage", "lcov.info")
	_ = os.MkdirAll(filepath.Dir(old), 0o755)
	_ = os.WriteFile(old, []byte("SF:a.c\nDA:1,1\nend_of_record\n"), 0o644)
	past := time.Now().Add(-48 * time.Hour)
	_ = os.Chtimes(old, past, past)
	_ = os.MkdirAll(filepath.Join(root, "build"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "build", "CTestTestfile.cmake"), []byte("#"), 0o644)
	f := &fakeExec{out: map[string]string{"ctest": "100% tests passed, 0 tests failed out of 4\n"}}
	res := Runner{Exec: f.exec, TempDir: t.TempDir()}.Run(root, detect.Project{Name: "c", Path: ".", Stack: detect.CPP, TestCmd: "ctest --test-dir build"})
	if res.Passed != 4 || res.Cov != nil || res.Coverage != -1 {
		t.Errorf("a report older than the run must not count as this run's coverage: %+v", res)
	}
	noBuild := Runner{Exec: f.exec, TempDir: t.TempDir()}.Run(t.TempDir(), detect.Project{Name: "c", Path: ".", Stack: detect.CPP, TestCmd: "ctest --test-dir build"})
	if noBuild.Ran || !strings.Contains(noBuild.Detail, "cmake -B build") {
		t.Errorf("C++ without a build folder must explain, not run: %+v", noBuild)
	}
}

func TestNodePicksCoverageStrategy(t *testing.T) {
	for script, want := range map[string]string{
		"jest":                    "--coverageReporters=lcov",
		"node --test test/":       "npm test --silent",
		"jest --ci && eslint src": "npm test --silent",
	} {
		dir := t.TempDir()
		_ = os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"scripts":{"test":"`+script+`"}}`), 0o644)
		f := &fakeExec{}
		Runner{Exec: f.exec, TempDir: t.TempDir()}.Run(dir, detect.Project{Name: "w", Path: ".", Stack: detect.Node, TestCmd: "npm test"})
		if len(f.calls) != 1 || !strings.Contains(f.calls[0], want) {
			t.Errorf("script %q: calls %v, want %q", script, f.calls, want)
		}
	}
}

func TestJavaReadsFreshSurefireReports(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "pom.xml"), []byte("<project/>"), 0o644)
	f := &fakeExec{write: map[string]func([]string){"mvn": func([]string) {
		d := filepath.Join(root, "target", "surefire-reports")
		_ = os.MkdirAll(d, 0o755)
		_ = os.WriteFile(filepath.Join(d, "TEST-a.xml"), []byte(`<testsuite><testcase name="a"/><testcase name="b"><failure/></testcase></testsuite>`), 0o644)
	}}}
	res := Runner{Exec: f.exec, TempDir: t.TempDir()}.Run(root, detect.Project{Name: "j", Path: ".", Stack: detect.Java})
	if res.Passed != 1 || res.Failed != 1 || res.Detail != "per-test" || !strings.HasPrefix(res.Command, "mvn") {
		t.Errorf("maven: %+v", res)
	}
}

func TestRealGoProject(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	dir := t.TempDir()
	files := map[string]string{
		"go.mod":       "module demo\n\ngo 1.23\n",
		"calc.go":      "package demo\n\nfunc Add(a, b int) int { return a + b }\n\nfunc Sub(a, b int) int { return a - b }\n\nfunc Unused() int { return 42 }\n",
		"calc_test.go": "package demo\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif Add(1, 2) != 3 {\n\t\tt.Fatal(\"add\")\n\t}\n}\n\nfunc TestSubIsWrong(t *testing.T) {\n\tif Sub(3, 1) != 3 {\n\t\tt.Fatal(\"planted failure\")\n\t}\n}\n",
	}
	for n, b := range files {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res := Runner{Exec: RealExec, Timeout: 2 * time.Minute}.Run(dir, detect.Project{Name: "demo", Path: ".", Stack: detect.Go})
	if res.Passed != 1 || res.Failed != 1 || res.Failures[0] != "demo.TestSubIsWrong" || res.Duration == "" {
		t.Errorf("real go run: %+v", res)
	}
	if res.Cov == nil || len(res.Cov.Files) != 1 || res.Coverage <= 0 || res.Coverage >= 100 || res.CoverageSource != "go test -coverprofile" {
		t.Errorf("per-file coverage from the profile: %+v %+v", res, res.Cov)
	}
}

func TestRealPythonUnittestWithStdlibCoverage(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not installed")
	}
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "app"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "app", "__init__.py"), nil, 0o644)
	_ = os.WriteFile(filepath.Join(dir, "app", "calc.py"), []byte("def add(a, b):\n    return a + b\n\n\ndef never():\n    x = 1\n    return x\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "test_calc.py"), []byte("import unittest\nfrom app.calc import add\n\n\nclass T(unittest.TestCase):\n    def test_add(self):\n        self.assertEqual(add(1, 2), 3)\n\n    def test_bad(self):\n        self.assertEqual(add(1, 1), 3)\n\n    @unittest.skip('later')\n    def test_skip(self):\n        pass\n"), 0o644)
	res := Runner{Exec: RealExec, Timeout: time.Minute}.Run(dir, detect.Project{Name: "py", Path: ".", Stack: detect.Python, TestCmd: "python -m unittest"})
	if res.Passed != 1 || res.Failed != 1 || res.Skipped != 1 {
		t.Errorf("unittest counts: %+v", res)
	}
	var calc *struct{ c, t int }
	if res.Cov != nil {
		for _, f := range res.Cov.Files {
			if strings.HasSuffix(f.Path, filepath.Join("app", "calc.py")) {
				calc = &struct{ c, t int }{f.Covered, f.Total}
			}
		}
	}
	// def add, return a+b, def never covered; x = 1 and return x not: 3 of 5 executable lines
	if calc == nil || calc.c != 3 || calc.t != 5 {
		t.Errorf("calc.py coverage: %+v (report %+v)", calc, res.Cov)
	}
}

func TestRealNodeTestWithV8Coverage(t *testing.T) {
	if _, err := exec.LookPath("npm"); err != nil {
		t.Skip("npm not installed")
	}
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"w","type":"module","scripts":{"test":"node --test"}}`), 0o644)
	_ = os.MkdirAll(filepath.Join(dir, "src"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "src", "cart.js"), []byte("export function add(cart, id) {\n  return [...cart, id];\n}\n\nexport function clear() {\n  const empty = [];\n  return empty;\n}\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "cart.test.js"), []byte("import test from 'node:test';\nimport assert from 'node:assert';\nimport { add } from './src/cart.js';\n\ntest('adds', () => { assert.deepEqual(add([], 'a'), ['a']); });\ntest('fails', () => { assert.equal(1, 2); });\n"), 0o644)
	res := Runner{Exec: RealExec, Timeout: time.Minute}.Run(dir, detect.Project{Name: "w", Path: ".", Stack: detect.Node, TestCmd: "npm test"})
	if res.Passed != 1 || res.Failed != 1 || res.Detail != "summary" {
		t.Errorf("node:test counts: %+v", res)
	}
	var cart [2]int
	found := false
	if res.Cov != nil {
		for _, f := range res.Cov.Files {
			if strings.HasSuffix(f.Path, filepath.Join("src", "cart.js")) {
				cart, found = [2]int{f.Covered, f.Total}, true
			}
		}
	}
	// add's 2 lines and clear's signature line run; clear's body (2 lines) does not
	if !found || cart[1] != 5 || cart[0] != 3 {
		t.Errorf("cart.js V8 coverage: %v found=%v source=%q", cart, found, res.CoverageSource)
	}
}

func TestMissingPytestIsNotATestFailure(t *testing.T) {
	f := &fakeExec{err: map[string]string{"python3": "ImportError: No module named pytest"}, fail: map[string]bool{"python3": true}}
	res := Runner{Exec: f.exec, TempDir: t.TempDir(), LookPath: func(string) (string, error) { return "/usr/bin/python3", nil }}.Run(t.TempDir(), detect.Project{Name: "p", Path: ".", Stack: detect.Python, TestCmd: "python -m pytest"})
	if res.Ran || res.Failed != 0 || !strings.Contains(res.Detail, "pip install pytest") {
		t.Errorf("missing pytest: %+v", res)
	}
}

func TestScopedCommands(t *testing.T) {
	cases := []struct {
		p     detect.Project
		scope Scope
		files map[string]string
		want  string
	}{
		{detect.Project{Stack: detect.Go}, Scope{GoPackages: []string{"shop/cart", "shop/api"}}, nil, "go test -json -cover -coverpkg=./... -coverprofile="},
		{detect.Project{Stack: detect.Python, TestCmd: "python -m pytest"}, Scope{TestFiles: []string{"tests/test_orders.py"}}, nil, "-m pytest -q --junitxml="},
		{detect.Project{Stack: detect.Python, TestCmd: "python -m unittest"}, Scope{TestFiles: []string{"tests/test_orders.py"}}, nil, "-m unittest tests.test_orders"},
		{detect.Project{Stack: detect.Node, TestCmd: "npm test"}, Scope{Related: []string{"src/cart.ts"}}, map[string]string{"package.json": `{"scripts":{"test":"jest"}}`}, "--findRelatedTests src/cart.ts"},
		{detect.Project{Stack: detect.Java}, Scope{TestFiles: []string{"src/test/java/a/CartTest.java"}}, map[string]string{"pom.xml": "<project/>"}, "-Dtest=CartTest -Dsurefire.failIfNoSpecifiedTests=false"},
	}
	for _, c := range cases {
		dir := t.TempDir()
		for n, b := range c.files {
			_ = os.WriteFile(filepath.Join(dir, n), []byte(b), 0o644)
		}
		f := &fakeExec{}
		sc := c.scope
		Runner{Exec: f.exec, TempDir: t.TempDir(), LookPath: func(string) (string, error) { return "/x", nil }}.RunScoped(dir, detect.Project{Name: "p", Path: ".", Stack: c.p.Stack, TestCmd: c.p.TestCmd}, &sc)
		joined := strings.Join(f.calls, "\n")
		if !strings.Contains(joined, c.want) {
			t.Errorf("%s: calls %q, want %q", c.p.Stack, joined, c.want)
		}
		if c.p.Stack == detect.Python && c.p.TestCmd == "python -m pytest" && !strings.Contains(joined, "tests/test_orders.py") {
			t.Errorf("pytest should get the test file: %q", joined)
		}
		if c.p.Stack == detect.Go && !strings.Contains(joined, "shop/cart shop/api") {
			t.Errorf("go should get the packages: %q", joined)
		}
	}
}

func TestFailureMessagesAreKept(t *testing.T) {
	events := `{"Action":"run","Package":"shop/cart","Test":"TestTotal"}
{"Action":"output","Package":"shop/cart","Test":"TestTotal","Output":"=== RUN   TestTotal\n"}
{"Action":"output","Package":"shop/cart","Test":"TestTotal/empty","Output":"    cart_test.go:12: got 5, want 0\n"}
{"Action":"fail","Package":"shop/cart","Test":"TestTotal"}
`
	res := Result{}
	parseGoJSON([]byte(events), &res)
	if msg := res.Messages["shop/cart.TestTotal"]; !strings.Contains(msg, "cart_test.go:12: got 5, want 0") || strings.Contains(msg, "=== RUN") {
		t.Errorf("go message: %q", msg)
	}
	junit := `<testsuite><testcase classname="tests.test_tax" name="test_bad" file="tests/test_tax.py"><failure message="assert 16 == 15">tests/test_tax.py:9: AssertionError</failure></testcase></testsuite>`
	r2 := Result{}
	if err := parseJUnit([]byte(junit), &r2); err != nil {
		t.Fatal(err)
	}
	if msg := r2.Messages["tests.test_tax.test_bad"]; !strings.Contains(msg, "assert 16 == 15") || !strings.Contains(msg, "tests/test_tax.py:9") {
		t.Errorf("junit message: %q", msg)
	}
}

// playwright-report.json is real output of `playwright test --reporter=json` (v1.49.1, official
// image): one passing, one failing (with screenshot and trace) and one skipped test.
func TestParseRealPlaywrightReport(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "playwright-report.json"))
	if err != nil {
		t.Fatal(err)
	}
	res := Result{}
	if err := parsePlaywright(data, ".", &res); err != nil {
		t.Fatal(err)
	}
	if res.Passed != 1 || res.Failed != 1 || res.Skipped != 1 || len(res.Flaky) != 0 {
		t.Fatalf("counts: %+v", res)
	}
	name := res.Failures[0]
	if !strings.Contains(name, "[chromium]") || !strings.Contains(name, "cart shows the total with tax") || !strings.Contains(name, "shop.spec.js:") {
		t.Errorf("failure name: %q", name)
	}
	if msg := res.Messages[name]; !strings.Contains(msg, "Total: 11.50") || strings.Contains(msg, "\x1b[") {
		t.Errorf("message should hold the expectation without colour codes: %q", msg)
	}
	ev := strings.Join(res.Evidence[name], "\n")
	if !strings.Contains(ev, "screenshot: ") || !strings.Contains(ev, "trace: ") {
		t.Errorf("evidence: %q", ev)
	}
}
