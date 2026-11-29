// Package run executes a project's own test suite, collects coverage where it can, and normalises
// the result. This executes the project's code, so callers only use it when the user asked (--run).
package run

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/saadrupai/breakwater/internal/coverage"
	"github.com/saadrupai/breakwater/internal/detect"
)

//go:embed pycov.py
var pycov []byte

// Result is one project's test run.
type Result struct {
	Project        string              `json:"project"`
	Ran            bool                `json:"ran"`
	Command        string              `json:"command"`
	Passed         int                 `json:"passed"`
	Failed         int                 `json:"failed"`
	Skipped        int                 `json:"skipped"`
	Failures       []string            `json:"failures"`
	Messages       map[string]string   `json:"messages,omitempty"` // failure -> error output (trimmed)
	Evidence       map[string][]string `json:"evidence,omitempty"` // failure -> screenshots, traces, videos
	Flaky          []string            `json:"flaky,omitempty"`    // passed only on retry
	Coverage       float64             `json:"coverage"`           // percent of lines (statements for Go), -1 when unknown
	CoverageSource string              `json:"coverage_source"`    // where the coverage came from
	Detail         string              `json:"detail"`             // "per-test", "summary", "exit code only", or why it didn't run
	Duration       string              `json:"duration"`
	Cov            *coverage.Report    `json:"-"` // per-file coverage, when the tool reports it
}

// Exec runs name with args in dir, with extra environment variables, and returns stdout and stderr.
type Exec func(ctx context.Context, dir string, env []string, name string, args ...string) (stdout, stderr []byte, err error)

// RealExec runs commands for real.
func RealExec(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

// Runner runs test suites with a per-project timeout.
type Runner struct {
	Exec     Exec
	Timeout  time.Duration // 0 means a default per stack (10 min, 20 for JVM/.NET/Swift/C++)
	TempDir  string        // where reports go; "" means os.TempDir()
	LookPath func(string) (string, error)
}

// Scope narrows a run to the tests a change affects. Paths are relative to the project folder.
type Scope struct {
	GoPackages []string // import paths
	TestFiles  []string // test files (Python, JVM)
	Related    []string // changed source files (jest --findRelatedTests)
}

type job struct {
	r     Runner
	ctx   context.Context
	dir   string
	tmp   string
	start time.Time
	res   *Result
	scope *Scope
}

func (j *job) exec(env []string, name string, args ...string) ([]byte, []byte, error) {
	return j.r.Exec(j.ctx, j.dir, env, name, args...)
}

func (j *job) has(tool string) bool {
	lp := j.r.LookPath
	if lp == nil {
		lp = exec.LookPath
	}
	_, err := lp(tool)
	return err == nil
}

// freshSince is the cut-off for "written by this run". File timestamps come from a coarse kernel
// clock that can lag time.Now() slightly, hence the margin; stale reports are hours or days old.
func (j *job) freshSince() time.Time { return j.start.Add(-2 * time.Second) }

func (j *job) exists(rel string) bool {
	_, err := os.Stat(filepath.Join(j.dir, rel))
	return err == nil
}

// Run executes p's tests.
func (r Runner) Run(root string, p detect.Project) Result { return r.RunScoped(root, p, nil) }

// RunScoped runs only the tests in scope where the stack allows it (nil = everything).
func (r Runner) RunScoped(root string, p detect.Project, scope *Scope) (res Result) {
	res = Result{Project: p.Name, Coverage: -1}
	timeout := r.Timeout
	if timeout == 0 {
		timeout = 10 * time.Minute
		switch p.Stack {
		case detect.Java, detect.Scala, detect.DotNet, detect.Swift, detect.CPP:
			timeout = 20 * time.Minute
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	base := r.TempDir
	if base == "" {
		base = os.TempDir()
	}
	tmp, err := os.MkdirTemp(base, "breakwater-run-*")
	if err != nil {
		res.Detail = "could not create a temp folder: " + err.Error()
		return res
	}
	defer os.RemoveAll(tmp)
	j := &job{r: r, ctx: ctx, dir: filepath.Join(root, filepath.FromSlash(p.Path)), tmp: tmp, start: time.Now(), res: &res, scope: scope}
	defer func() {
		res.Duration = time.Since(j.start).Round(time.Millisecond).String()
		if res.Cov != nil && len(res.Cov.Files) > 0 {
			res.Coverage = percent(res.Cov.Files)
		}
		if ctx.Err() == context.DeadlineExceeded {
			res.Failures = append(res.Failures, fmt.Sprintf("timed out after %s", timeout))
		}
	}()

	switch p.Stack {
	case detect.Go:
		j.goTests()
	case detect.Python:
		j.python(p)
	case detect.Node:
		j.node(p)
	case detect.Rust:
		j.rust()
	case detect.DotNet:
		j.dotnet()
	case detect.Java:
		j.jvm()
	case detect.Scala:
		j.scala()
	case detect.Ruby:
		j.ruby(p)
	case detect.PHP:
		j.php()
	case detect.Elixir:
		j.elixir()
	case detect.Dart:
		j.dart(p)
	case detect.Swift:
		j.swift()
	case detect.CPP:
		j.cpp(p)
	default:
		res.Detail = fmt.Sprintf("running %s tests is not supported yet; use: %s", p.Stack, p.TestCmd)
	}
	return res
}

func (j *job) goTests() {
	prof := filepath.Join(j.tmp, "cover.out")
	pkgs := []string{"./..."}
	if j.scope != nil && len(j.scope.GoPackages) > 0 {
		pkgs = j.scope.GoPackages
	}
	j.res.Command = "go test -json -cover -coverprofile=<tmp> " + strings.Join(pkgs, " ")
	args := append([]string{"test", "-json", "-cover", "-coverprofile=" + prof}, pkgs...)
	if len(pkgs) > 1 || pkgs[0] != "./..." {
		args = append([]string{"test", "-json", "-cover", "-coverpkg=./...", "-coverprofile=" + prof}, pkgs...)
	}
	out, stderr, err := j.exec(nil, "go", args...)
	j.res.Ran, j.res.Detail = true, "per-test"
	parseGoJSON(out, j.res)
	if err != nil && j.res.Failed == 0 {
		j.res.Failed, j.res.Failures = 1, append(j.res.Failures, "build or setup failed: "+lastLines(string(stderr)+" "+err.Error(), 3))
	}
	j.useReport(prof, "go test -coverprofile")
}

func (j *job) python(p detect.Project) {
	helper := filepath.Join(j.tmp, "pycov.py")
	lcov := filepath.Join(j.tmp, "py.lcov")
	if err := os.WriteFile(helper, pycov, 0o600); err != nil {
		j.res.Detail = err.Error()
		return
	}
	py := "python3"
	if !j.has(py) {
		py = "python"
	}
	if p.TestCmd == "python -m pytest" {
		junit := filepath.Join(j.tmp, "junit.xml")
		j.res.Command = "python -m pytest -q --junitxml=<tmp> (with Breakwater's stdlib coverage)"
		args := []string{helper, lcov, j.dir, "-m", "pytest", "-q", "--junitxml=" + junit}
		if j.scope != nil && len(j.scope.TestFiles) > 0 {
			args = append(args, j.scope.TestFiles...)
			j.res.Command = "python -m pytest " + strings.Join(j.scope.TestFiles, " ") + " (with Breakwater's stdlib coverage)"
		}
		_, stderr, err := j.exec(nil, py, args...)
		j.res.Ran, j.res.Detail = true, "per-test"
		data, _ := os.ReadFile(junit)
		if strings.Contains(string(stderr), "No module named pytest") {
			j.res.Ran, j.res.Detail = false, "not run: pytest is not installed (pip install pytest)"
			return
		}
		if perr := parseJUnit(data, j.res); perr != nil {
			j.res.Failed, j.res.Failures = 1, []string{"pytest produced no report: " + lastLines(string(stderr)+" "+errText(err), 3)}
		}
	} else {
		j.res.Command = "python -m unittest (with Breakwater's stdlib coverage)"
		args := []string{helper, lcov, j.dir, "-m", "unittest"}
		if j.scope != nil && len(j.scope.TestFiles) > 0 {
			for _, f := range j.scope.TestFiles {
				args = append(args, strings.ReplaceAll(strings.TrimSuffix(filepath.ToSlash(f), ".py"), "/", "."))
			}
			j.res.Command = "python -m unittest " + strings.Join(args[5:], " ") + " (with Breakwater's stdlib coverage)"
		}
		_, stderr, err := j.exec(nil, py, args...)
		j.res.Ran, j.res.Detail = true, "summary"
		text := string(stderr)
		if m := lastMatch(unittestRanRE, text); m != nil {
			total := atoi(m[1])
			failed := 0
			if f := lastMatch(unittestFailRE, text); f != nil {
				failed = atoi(f[1]) + atoi(f[2])
			}
			skipped := 0
			if s := lastMatch(unittestSkipRE, text); s != nil {
				skipped = atoi(s[1])
			}
			j.res.Passed, j.res.Failed, j.res.Skipped = total-failed-skipped, failed, skipped
		} else {
			exitOnly(j.res, err, stderr)
		}
	}
	j.useReport(lcov, "Breakwater Python tracer (stdlib)")
}

var (
	unittestRanRE  = regexp.MustCompile(`Ran (\d+) tests?`)
	unittestFailRE = regexp.MustCompile(`FAILED \((?:failures=(\d+))?(?:, )?(?:errors=(\d+))?`)
	unittestSkipRE = regexp.MustCompile(`skipped=(\d+)`)
)

func (j *job) node(p detect.Project) {
	if p.TestCmd == "" {
		j.res.Detail = "no test script in package.json"
		return
	}
	pkg := readPackageJSON(filepath.Join(j.dir, "package.json"))
	script := strings.TrimSpace(pkg.Scripts["test"])
	jestDir := filepath.Join(j.tmp, "jest")
	switch {
	case strings.HasPrefix(script, "jest") && !strings.Contains(script, "&&"):
		// jest transforms code, so ask jest itself for coverage
		j.res.Command = "npm test -- --coverage (lcov)"
		args := []string{"test", "--silent", "--", "--coverage", "--coverageReporters=lcov", "--coverageDirectory=" + jestDir}
		if j.scope != nil && len(j.scope.Related) > 0 {
			args = append(append(args, "--findRelatedTests"), j.scope.Related...)
			j.res.Command = "npm test -- --findRelatedTests " + strings.Join(j.scope.Related, " ") + " --coverage"
		}
		_, stderr, err := j.exec(nil, "npm", args...)
		jestSummary(j.res, stderr, err)
		j.useReport(filepath.Join(jestDir, "lcov.info"), "jest --coverage")
	case strings.HasPrefix(script, "vitest") && !strings.Contains(script, "&&") && j.exists("node_modules/@vitest/coverage-v8"):
		j.res.Command = "npm test -- --coverage (lcov)"
		_, stderr, err := j.exec(nil, "npm", "test", "--silent", "--", "--run", "--coverage.enabled", "--coverage.reporter=lcov", "--coverage.reportsDirectory="+jestDir)
		exitOnly(j.res, err, stderr)
		j.useReport(filepath.Join(jestDir, "lcov.info"), "vitest --coverage")
	default:
		// any runner (node:test, mocha, ava, tsx…): Node itself records coverage
		v8dir := filepath.Join(j.tmp, "v8")
		_ = os.MkdirAll(v8dir, 0o700)
		j.res.Command = "npm test (NODE_V8_COVERAGE)"
		stdout, stderr, err := j.exec([]string{"NODE_V8_COVERAGE=" + v8dir}, "npm", "test", "--silent")
		if !nodeTestSummary(j.res, string(stdout)+string(stderr), err) {
			exitOnly(j.res, err, stderr)
		}
		if rep, skipped, perr := coverage.ParseV8Dir(v8dir, j.dir); perr == nil && len(rep.Files) > 0 {
			j.res.Cov, j.res.CoverageSource = rep, "node V8 coverage"
			if skipped > 0 {
				j.res.CoverageSource += fmt.Sprintf(" (%d transpiled files skipped)", skipped)
			}
		}
	}
}

var (
	nodeTestRE = regexp.MustCompile(`(?m)^[#ℹ]\s*(pass|fail|skipped|todo)\s+(\d+)`)
	jestRE     = regexp.MustCompile(`Tests:\s+(?:(\d+) failed, )?(?:(\d+) skipped, )?(?:(\d+) passed, )?(\d+) total`)
)

// nodeTestSummary reads node:test's "# pass 12 / # fail 1" (or ℹ) footer.
func nodeTestSummary(res *Result, text string, err error) bool {
	ms := nodeTestRE.FindAllStringSubmatch(text, -1)
	if len(ms) == 0 {
		return false
	}
	res.Ran, res.Detail = true, "summary"
	for _, m := range ms {
		switch m[1] {
		case "pass":
			res.Passed = atoi(m[2])
		case "fail":
			res.Failed = atoi(m[2])
		case "skipped", "todo":
			res.Skipped += atoi(m[2])
		}
	}
	if err != nil && res.Failed == 0 {
		res.Failed, res.Failures = 1, []string{"suite failed: " + errText(err)}
	}
	return true
}

func jestSummary(res *Result, stderr []byte, err error) {
	if m := lastMatch(jestRE, string(stderr)); m != nil {
		res.Ran, res.Detail = true, "summary"
		res.Failed, res.Skipped, res.Passed = atoi(m[1]), atoi(m[2]), atoi(m[3])
		return
	}
	exitOnly(res, err, stderr)
}

func (j *job) rust() {
	if j.has("cargo-llvm-cov") || j.cargoSub("llvm-cov") {
		lcov := filepath.Join(j.tmp, "rust.lcov")
		j.res.Command = "cargo llvm-cov --lcov"
		stdout, stderr, err := j.exec(nil, "cargo", "llvm-cov", "--lcov", "--output-path", lcov)
		j.summary(cargoRE, string(stdout)+string(stderr), err, stderr, func(m []string) (int, int, int) { return atoi(m[1]), atoi(m[2]), atoi(m[3]) })
		j.useReport(lcov, "cargo llvm-cov")
		return
	}
	j.res.Command = "cargo test (install cargo-llvm-cov for coverage)"
	stdout, stderr, err := j.exec(nil, "cargo", "test")
	j.summary(cargoRE, string(stdout)+string(stderr), err, stderr, func(m []string) (int, int, int) { return atoi(m[1]), atoi(m[2]), atoi(m[3]) })
	j.freshReports("an existing report")
}

func (j *job) cargoSub(sub string) bool {
	_, _, err := j.exec(nil, "cargo", sub, "--version")
	return err == nil
}

var cargoRE = regexp.MustCompile(`test result: \w+\. (\d+) passed; (\d+) failed; (\d+) ignored`)

func (j *job) dotnet() {
	results := filepath.Join(j.tmp, "dotnet")
	j.res.Command = `dotnet test --collect:"XPlat Code Coverage"`
	stdout, stderr, err := j.exec(nil, "dotnet", "test", "--collect:XPlat Code Coverage", "--results-directory", results)
	j.summary(dotnetRE, string(stdout), err, stderr, func(m []string) (int, int, int) { return atoi(m[2]), atoi(m[1]), atoi(m[3]) })
	matches, _ := filepath.Glob(filepath.Join(results, "*", "coverage.cobertura.xml"))
	j.mergeReports(matches, "coverlet (XPlat Code Coverage)")
}

var dotnetRE = regexp.MustCompile(`Failed:\s*(\d+),\s*Passed:\s*(\d+),\s*Skipped:\s*(\d+)`)

func (j *job) jvm() {
	var name string
	var args []string
	switch {
	// failure.ignore lets Maven finish the build (and write JaCoCo's report) when tests fail;
	// failures are still read from Surefire's reports.
	case j.exists("mvnw"):
		name, args = "./mvnw", []string{"-B", "-q", "-Dmaven.test.failure.ignore=true", "test"}
	case j.exists("pom.xml"):
		name, args = "mvn", []string{"-B", "-q", "-Dmaven.test.failure.ignore=true", "test"}
	case j.exists("gradlew"):
		name, args = "./gradlew", []string{"test", "--console=plain"}
	default:
		name, args = "gradle", []string{"test", "--console=plain"}
	}
	if j.scope != nil && len(j.scope.TestFiles) > 0 {
		var classes []string
		for _, f := range j.scope.TestFiles {
			classes = append(classes, strings.TrimSuffix(filepath.Base(f), filepath.Ext(f)))
		}
		if strings.Contains(name, "mvn") {
			args = append(args, "-Dtest="+strings.Join(classes, ","), "-Dsurefire.failIfNoSpecifiedTests=false")
		} else {
			for _, c := range classes {
				args = append(args, "--tests", c)
			}
		}
	}
	j.res.Command = name + " " + strings.Join(args, " ")
	_, stderr, err := j.exec(nil, name, args...)
	if !j.junitDirs(err, stderr, "target/surefire-reports", "target/failsafe-reports", "build/test-results/test", "build/test-results") {
		exitOnly(j.res, err, stderr)
	}
	j.freshReports("JaCoCo/Kover report")
}

func (j *job) scala() {
	args := []string{"test"}
	if data, err := os.ReadFile(filepath.Join(j.dir, "project", "plugins.sbt")); err == nil && strings.Contains(string(data), "scoverage") {
		args = []string{"coverage", "test", "coverageReport"}
	}
	j.res.Command = "sbt " + strings.Join(args, " ")
	stdout, stderr, err := j.exec(nil, "sbt", args...)
	if !j.junitDirs(err, stderr, "target/test-reports") {
		j.summary(sbtRE, string(stdout), err, stderr, func(m []string) (int, int, int) { return atoi(m[4]), atoi(m[2]) + atoi(m[3]), 0 })
	}
	j.freshReports("scoverage report")
}

var sbtRE = regexp.MustCompile(`Passed: Total (\d+), Failed (\d+), Errors (\d+), Passed (\d+)`)

func (j *job) ruby(p detect.Project) {
	name, args := "bundle", []string{"exec", "rspec"}
	re, parse := rspecRE, func(m []string) (int, int, int) {
		total, failed, pending := atoi(m[1]), atoi(m[2]), atoi(m[3])
		return total - failed - pending, failed, pending
	}
	if p.TestCmd == "bundle exec rake test" {
		args = []string{"exec", "rake", "test"}
		re, parse = minitestRE, func(m []string) (int, int, int) {
			runs, failed, skipped := atoi(m[1]), atoi(m[2])+atoi(m[3]), atoi(m[4])
			return runs - failed - skipped, failed, skipped
		}
	}
	j.res.Command = name + " " + strings.Join(args, " ")
	stdout, stderr, err := j.exec(nil, name, args...)
	j.summary(re, string(stdout), err, stderr, parse)
	j.freshReports("SimpleCov")
}

var (
	rspecRE    = regexp.MustCompile(`(\d+) examples?, (\d+) failures?(?:, (\d+) pending)?`)
	minitestRE = regexp.MustCompile(`(\d+) runs, \d+ assertions, (\d+) failures, (\d+) errors, (\d+) skips`)
)

func (j *job) php() {
	clover := filepath.Join(j.tmp, "clover.xml")
	name := "vendor/bin/phpunit"
	if !j.exists(name) {
		name = "phpunit"
	}
	j.res.Command = name + " --coverage-clover <tmp>"
	stdout, stderr, err := j.exec(nil, name, "--coverage-clover", clover)
	text := string(stdout)
	switch {
	case lastMatch(phpOKRE, text) != nil:
		m := lastMatch(phpOKRE, text)
		j.res.Ran, j.res.Detail, j.res.Passed = true, "summary", atoi(m[1])
	case lastMatch(phpTestsRE, text) != nil:
		total := atoi(lastMatch(phpTestsRE, text)[1])
		failed := countOf(phpFailRE, text) + countOf(phpErrRE, text)
		skipped := countOf(phpSkipRE, text) + countOf(phpIncRE, text)
		j.res.Ran, j.res.Detail = true, "summary"
		j.res.Passed, j.res.Failed, j.res.Skipped = total-failed-skipped, failed, skipped
	default:
		exitOnly(j.res, err, stderr)
	}
	if !j.useReport(clover, "phpunit --coverage-clover") && strings.Contains(text+string(stderr), "No code coverage driver") {
		j.res.CoverageSource = "none: install Xdebug or PCOV for PHP coverage"
	}
}

var (
	phpOKRE    = regexp.MustCompile(`OK \((\d+) tests?`)
	phpTestsRE = regexp.MustCompile(`Tests: (\d+)`)
	phpFailRE  = regexp.MustCompile(`Failures: (\d+)`)
	phpErrRE   = regexp.MustCompile(`Errors: (\d+)`)
	phpSkipRE  = regexp.MustCompile(`Skipped: (\d+)`)
	phpIncRE   = regexp.MustCompile(`Incomplete: (\d+)`)
)

func (j *job) elixir() {
	j.res.Command = "mix test --cover"
	stdout, stderr, err := j.exec(nil, "mix", "test", "--cover")
	text := string(stdout)
	j.summary(mixRE, text, err, stderr, func(m []string) (int, int, int) {
		total := atoi(m[1]) + atoi(m[2])
		failed, skipped := atoi(m[3]), atoi(m[4])
		return total - failed - skipped, failed, skipped
	})
	if m := lastMatch(mixCoverRE, text); m != nil {
		val := m[1]
		if val == "" {
			val = m[2]
		}
		if v, perr := strconv.ParseFloat(val, 64); perr == nil {
			j.res.Coverage, j.res.CoverageSource = v, "mix test --cover (total only)"
		}
	}
}

var (
	mixRE      = regexp.MustCompile(`(?:(\d+) doctests?, )?(\d+) tests?, (\d+) failures?(?:, (\d+) (?:skipped|excluded))?`)
	mixCoverRE = regexp.MustCompile(`\[TOTAL\]\s+([\d.]+)%|([\d.]+)%\s*\|\s*Total`) // old line, new table
)

func (j *job) dart(p detect.Project) {
	name, args := "dart", []string{"test"}
	if p.TestCmd == "flutter test" {
		name, args = "flutter", []string{"test", "--coverage"}
	}
	j.res.Command = name + " " + strings.Join(args, " ")
	stdout, stderr, err := j.exec(nil, name, args...)
	j.summary(dartRE, string(stdout), err, stderr, func(m []string) (int, int, int) { return atoi(m[1]), atoi(m[3]), atoi(m[2]) })
	j.freshReports("flutter test --coverage")
}

var dartRE = regexp.MustCompile(`\+(\d+)(?: ~(\d+))?(?: -(\d+))?:`)

func (j *job) swift() {
	j.res.Command = "swift test --enable-code-coverage"
	stdout, stderr, err := j.exec(nil, "swift", "test", "--enable-code-coverage")
	j.summary(swiftRE, string(stdout)+string(stderr), err, stderr, func(m []string) (int, int, int) {
		total, failed := atoi(m[1]), atoi(m[2])
		return total - failed, failed, 0
	})
	if out, _, perr := j.exec(nil, "swift", "test", "--show-codecov-path"); perr == nil {
		if j.useReport(strings.TrimSpace(string(out)), "swift test --enable-code-coverage") {
			return
		}
	}
	j.swiftExport()
}

// swiftExport covers the case SwiftPM skips: when a test fails it writes no coverage JSON, but the
// raw profile is there, so merge it and export with the toolchain's own llvm-cov.
func (j *job) swiftExport() {
	raws, _ := filepath.Glob(filepath.Join(j.dir, ".build", "*", "codecov", "*.profraw"))
	more, _ := filepath.Glob(filepath.Join(j.dir, ".build", "*", "*", "codecov", "*.profraw"))
	raws = append(raws, more...)
	bins, _ := filepath.Glob(filepath.Join(j.dir, ".build", "*", "*.xctest"))
	if len(raws) == 0 || len(bins) == 0 {
		return
	}
	bin := bins[0]
	if st, err := os.Stat(bin); err == nil && st.IsDir() { // macOS bundle
		bin = filepath.Join(bin, "Contents", "MacOS", strings.TrimSuffix(filepath.Base(bin), ".xctest"))
	}
	prof := filepath.Join(j.tmp, "swift.profdata")
	tool := func(name string, args ...string) ([]byte, error) {
		if j.has(name) {
			out, _, err := j.exec(nil, name, args...)
			return out, err
		}
		out, _, err := j.exec(nil, "xcrun", append([]string{name}, args...)...)
		return out, err
	}
	if _, err := tool("llvm-profdata", append([]string{"merge", "-sparse", "-o", prof}, raws...)...); err != nil {
		return
	}
	out, err := tool("llvm-cov", "export", "-summary-only", "-instr-profile", prof, bin)
	if err != nil || len(out) == 0 {
		return
	}
	js := filepath.Join(j.tmp, "swift-cov.json")
	if os.WriteFile(js, out, 0o600) == nil {
		j.useReport(js, "llvm-cov export (swift test with failures)")
	}
}

var swiftRE = regexp.MustCompile(`Executed (\d+) tests?, with (\d+) failures?`)

func (j *job) cpp(p detect.Project) {
	if strings.HasPrefix(p.TestCmd, "meson") {
		if !j.exists("build") {
			j.res.Detail = "not run: configure a build first (meson setup build)"
			return
		}
		j.res.Command = "meson test -C build"
		stdout, stderr, err := j.exec(nil, "meson", "test", "-C", "build")
		j.summary(mesonRE, string(stdout), err, stderr, func(m []string) (int, int, int) { return atoi(m[1]), atoi(m[2]), atoi(m[3]) })
	} else {
		if !j.exists("build/CTestTestfile.cmake") {
			j.res.Detail = "not run: build the tests first (cmake -B build && cmake --build build)"
			return
		}
		j.res.Command = "ctest --test-dir build"
		stdout, stderr, err := j.exec(nil, "ctest", "--test-dir", "build", "--output-on-failure")
		j.summary(ctestRE, string(stdout), err, stderr, func(m []string) (int, int, int) {
			failed, total := atoi(m[1]), atoi(m[2])
			return total - failed, failed, 0
		})
	}
	j.freshReports("an existing lcov/gcovr report")
}

var (
	ctestRE = regexp.MustCompile(`tests passed, (\d+) tests? failed out of (\d+)`)
	mesonRE = regexp.MustCompile(`(?s)Ok:\s+(\d+).*?Fail:\s+(\d+).*?Skipped:\s+(\d+)`)
)

// summary fills counts from the last match of re in text, or falls back to the exit code.
func (j *job) summary(re *regexp.Regexp, text string, err error, stderr []byte, parse func([]string) (passed, failed, skipped int)) {
	ms := re.FindAllStringSubmatch(text, -1)
	if len(ms) == 0 {
		exitOnly(j.res, err, stderr)
		return
	}
	j.res.Ran, j.res.Detail = true, "summary"
	if re == cargoRE { // one summary per test binary: add them up
		for _, m := range ms {
			p, f, s := parse(m)
			j.res.Passed, j.res.Failed, j.res.Skipped = j.res.Passed+p, j.res.Failed+f, j.res.Skipped+s
		}
	} else {
		j.res.Passed, j.res.Failed, j.res.Skipped = parse(ms[len(ms)-1])
	}
	if err != nil && j.res.Failed == 0 {
		j.res.Failed, j.res.Failures = 1, []string{"suite failed: " + lastLines(string(stderr)+" "+err.Error(), 3)}
	}
}

// junitDirs reads JUnit XML written during this run (Maven Surefire, Gradle, sbt).
func (j *job) junitDirs(err error, stderr []byte, dirs ...string) bool {
	found := false
	for _, d := range dirs {
		files, _ := filepath.Glob(filepath.Join(j.dir, filepath.FromSlash(d), "*.xml"))
		for _, f := range files {
			if st, serr := os.Stat(f); serr != nil || st.ModTime().Before(j.freshSince()) {
				continue // left over from an earlier run
			}
			data, rerr := os.ReadFile(f)
			if rerr == nil && parseJUnit(data, j.res) == nil {
				found = true
			}
		}
	}
	if found {
		j.res.Ran, j.res.Detail = true, "per-test"
		if err != nil && j.res.Failed == 0 {
			j.res.Failed, j.res.Failures = 1, []string{"build failed: " + lastLines(string(stderr)+" "+err.Error(), 3)}
		}
	}
	return found
}

// useReport parses a coverage file produced by this run.
func (j *job) useReport(path, source string) bool {
	if path == "" {
		return false
	}
	rep, err := coverage.ParseFile(path, time.Now())
	if err != nil || len(rep.Files) == 0 {
		return false
	}
	rep.Age = ""
	j.res.Cov, j.res.CoverageSource = rep, source
	return true
}

func (j *job) mergeReports(paths []string, source string) {
	var merged *coverage.Report
	for _, p := range paths {
		rep, err := coverage.ParseFile(p, time.Now())
		if err != nil {
			continue
		}
		if merged == nil {
			merged = rep
			continue
		}
		merged.Files = append(merged.Files, rep.Files...)
	}
	if merged != nil && len(merged.Files) > 0 {
		merged.Age = ""
		j.res.Cov, j.res.CoverageSource = merged, source
	}
}

// freshReports picks up coverage files the project's own tooling wrote during this run.
func (j *job) freshReports(what string) {
	for _, p := range coverage.Find(j.dir) {
		if st, err := os.Stat(p); err == nil && !st.ModTime().Before(j.freshSince()) {
			if j.useReport(p, what+" ("+relTo(j.dir, p)+")") {
				return
			}
		}
	}
}

func relTo(base, p string) string {
	if r, err := filepath.Rel(base, p); err == nil {
		return filepath.ToSlash(r)
	}
	return p
}

func percent(files []coverage.FileCov) float64 {
	cov, total := 0, 0
	for _, f := range files {
		cov += f.Covered
		total += f.Total
	}
	if total == 0 {
		return -1
	}
	return float64(int(float64(cov)/float64(total)*1000)) / 10
}

func exitOnly(res *Result, err error, stderr []byte) {
	res.Ran, res.Detail = true, "exit code only"
	if err != nil {
		res.Failed, res.Failures = 1, []string{"suite failed: " + lastLines(string(stderr)+" "+errText(err), 3)}
	} else {
		res.Passed = 1
	}
}

type packageJSON struct {
	Scripts map[string]string `json:"scripts"`
}

func readPackageJSON(path string) packageJSON {
	var p packageJSON
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &p)
	}
	return p
}

var coverRE = regexp.MustCompile(`coverage: ([0-9.]+)% of statements`)

// parseGoJSON reads `go test -json` events: per-test pass/fail/skip and package coverage.
func parseGoJSON(out []byte, res *Result) {
	var covs []float64
	outputs := map[string]string{}
	defer func() {
		for _, f := range res.Failures {
			if o := strings.TrimSpace(outputs[f]); o != "" {
				if res.Messages == nil {
					res.Messages = map[string]string{}
				}
				res.Messages[f] = trimOutput(o)
			}
		}
	}()
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for sc.Scan() {
		var ev struct {
			Action, Package, Test, Output string
		}
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue
		}
		if ev.Action == "output" {
			if m := coverRE.FindStringSubmatch(ev.Output); m != nil && ev.Test == "" {
				if v, err := strconv.ParseFloat(m[1], 64); err == nil {
					covs = append(covs, v)
				}
			}
			if ev.Test != "" {
				top := ev.Test
				if i := strings.IndexByte(top, '/'); i > 0 {
					top = top[:i]
				}
				key := ev.Package + "." + top
				if len(outputs[key]) < 4000 {
					outputs[key] += ev.Output
				}
			}
			continue
		}
		if ev.Test == "" {
			if ev.Action == "fail" && !hasPrefix(res.Failures, ev.Package+".") {
				res.Failures = append(res.Failures, ev.Package+" (package failed)")
			}
			continue
		}
		if strings.Contains(ev.Test, "/") { // subtests roll up into their parent
			continue
		}
		switch ev.Action {
		case "pass":
			res.Passed++
		case "fail":
			res.Failed++
			res.Failures = append(res.Failures, ev.Package+"."+ev.Test)
		case "skip":
			res.Skipped++
		}
	}
	if len(covs) > 0 {
		sum := 0.0
		for _, c := range covs {
			sum += c
		}
		res.Coverage = float64(int(sum/float64(len(covs))*10)) / 10
		res.CoverageSource = "go test -cover (average of packages)"
	}
	cleaned := res.Failures[:0]
	for _, f := range res.Failures {
		if strings.HasSuffix(f, " (package failed)") && hasPrefix(res.Failures, strings.TrimSuffix(f, " (package failed)")+".") {
			continue // the package failed because a test did; the test is already listed
		}
		cleaned = append(cleaned, f)
	}
	res.Failures = cleaned
	sort.Strings(res.Failures)
}

func hasPrefix(list []string, prefix string) bool {
	for _, s := range list {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

type junitProblem struct {
	Message string `xml:"message,attr"`
	Text    string `xml:",chardata"`
}

type junitCase struct {
	Name      string        `xml:"name,attr"`
	Classname string        `xml:"classname,attr"`
	File      string        `xml:"file,attr"`
	Failure   *junitProblem `xml:"failure"`
	Error     *junitProblem `xml:"error"`
	Skipped   *struct{}     `xml:"skipped"`
}

type junitSuite struct {
	Cases  []junitCase  `xml:"testcase"`
	Suites []junitSuite `xml:"testsuite"`
}

// parseJUnit reads JUnit XML (a <testsuites> or a single <testsuite>) and adds to res.
func parseJUnit(data []byte, res *Result) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return errors.New("empty report")
	}
	var root junitSuite
	if err := xml.Unmarshal(data, &root); err != nil {
		return err
	}
	var walk func(s junitSuite)
	walk = func(s junitSuite) {
		for _, c := range s.Cases {
			switch {
			case c.Failure != nil || c.Error != nil:
				res.Failed++
				name := c.Name
				if c.Classname != "" {
					name = c.Classname + "." + c.Name
				}
				res.Failures = append(res.Failures, name)
				p := c.Failure
				if p == nil {
					p = c.Error
				}
				if msg := strings.TrimSpace(p.Message + "\n" + p.Text); msg != "" {
					if res.Messages == nil {
						res.Messages = map[string]string{}
					}
					res.Messages[name] = trimOutput(msg)
				}
			case c.Skipped != nil:
				res.Skipped++
			default:
				res.Passed++
			}
		}
		for _, sub := range s.Suites {
			walk(sub)
		}
	}
	walk(root)
	sort.Strings(res.Failures)
	return nil
}

// trimOutput keeps the useful end of a failure's output.
func trimOutput(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	var keep []string
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "=== RUN") || strings.HasPrefix(t, "=== PAUSE") || strings.HasPrefix(t, "=== CONT") {
			continue
		}
		keep = append(keep, strings.TrimRight(l, " \t"))
	}
	if len(keep) > 25 {
		keep = append([]string{"…"}, keep[len(keep)-25:]...)
	}
	return strings.Join(keep, "\n")
}

func lastMatch(re *regexp.Regexp, s string) []string {
	ms := re.FindAllStringSubmatch(s, -1)
	if len(ms) == 0 {
		return nil
	}
	return ms[len(ms)-1]
}

func countOf(re *regexp.Regexp, s string) int {
	if m := lastMatch(re, s); m != nil {
		return atoi(m[1])
	}
	return 0
}

func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

func errText(err error) string {
	if err == nil {
		return "unknown error"
	}
	return lastLines(err.Error(), 3)
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}
