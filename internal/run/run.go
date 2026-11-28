// Package run executes a project's own test suite and normalises the result. This executes
// the project's code, so callers only use it when the user asked for it (--run).
package run

import (
	"bufio"
	"bytes"
	"context"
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

	"github.com/saadrupai/breakwater/internal/detect"
)

// Result is one project's test run.
type Result struct {
	Project  string   `json:"project"`
	Ran      bool     `json:"ran"`
	Command  string   `json:"command"`
	Passed   int      `json:"passed"`
	Failed   int      `json:"failed"`
	Skipped  int      `json:"skipped"`
	Failures []string `json:"failures"`
	Coverage float64  `json:"coverage"` // percent, -1 when unknown
	Detail   string   `json:"detail"`   // "per-test", "exit code only", or why it didn't run
	Duration string   `json:"duration"`
}

// Exec runs a command in dir and returns its stdout and combined error.
type Exec func(ctx context.Context, dir string, name string, args ...string) ([]byte, error)

// RealExec runs commands for real.
func RealExec(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil && stderr.Len() > 0 {
		err = fmt.Errorf("%w: %s", err, lastLines(stderr.String(), 5))
	}
	return out, err
}

// Runner runs test suites with a per-project timeout.
type Runner struct {
	Exec    Exec
	Timeout time.Duration
	TempDir string // where JUnit files go; "" means os.TempDir()
}

// Run executes p's tests.
func (r Runner) Run(root string, p detect.Project) (res Result) {
	res = Result{Project: p.Name, Coverage: -1}
	dir := filepath.Join(root, filepath.FromSlash(p.Path))
	timeout := r.Timeout
	if timeout == 0 {
		timeout = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	start := time.Now()
	defer func() { res.Duration = time.Since(start).Round(time.Millisecond).String() }()

	switch p.Stack {
	case detect.Go:
		res.Command = "go test -json -cover ./..."
		out, err := r.Exec(ctx, dir, "go", "test", "-json", "-cover", "./...")
		res.Ran = true
		parseGoJSON(out, &res)
		res.Detail = "per-test"
		if err != nil && res.Failed == 0 {
			res.Failed, res.Failures = 1, append(res.Failures, "build or setup failed: "+errText(err))
		}
	case detect.Python:
		tmp := r.TempDir
		if tmp == "" {
			tmp = os.TempDir()
		}
		f, err := os.CreateTemp(tmp, "breakwater-junit-*.xml")
		if err != nil {
			res.Detail = "could not create a temp file: " + err.Error()
			return res
		}
		f.Close()
		defer os.Remove(f.Name())
		if p.TestCmd == "python -m pytest" {
			res.Command = "python -m pytest -q --junitxml=<tmp>"
			_, runErr := r.Exec(ctx, dir, "python3", "-m", "pytest", "-q", "--junitxml="+f.Name())
			res.Ran = true
			data, _ := os.ReadFile(f.Name())
			if err := parseJUnit(data, &res); err != nil {
				res.Failed, res.Failures = 1, []string{"pytest produced no report: " + errText(runErr)}
			}
			res.Detail = "per-test"
		} else {
			res.Command = "python -m unittest"
			_, runErr := r.Exec(ctx, dir, "python3", "-m", "unittest")
			exitOnly(&res, runErr)
		}
	case detect.Node:
		if p.TestCmd == "" {
			res.Detail = "no test script in package.json"
			return res
		}
		res.Command = "npm test"
		_, err := r.Exec(ctx, dir, "npm", "test", "--silent")
		exitOnly(&res, err)
	default:
		res.Detail = fmt.Sprintf("running %s tests is not supported yet; use: %s", p.Stack, p.TestCmd)
	}
	if ctx.Err() == context.DeadlineExceeded {
		res.Failures = append(res.Failures, fmt.Sprintf("timed out after %s", timeout))
	}
	return res
}

func exitOnly(res *Result, err error) {
	res.Ran, res.Detail = true, "exit code only"
	if err != nil {
		res.Failed, res.Failures = 1, []string{"suite failed: " + errText(err)}
	} else {
		res.Passed = 1
	}
}

var coverRE = regexp.MustCompile(`coverage: ([0-9.]+)% of statements`)

// parseGoJSON reads `go test -json` events: per-test pass/fail/skip and package coverage.
func parseGoJSON(out []byte, res *Result) {
	var covs []float64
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

type junitCase struct {
	Name      string    `xml:"name,attr"`
	Classname string    `xml:"classname,attr"`
	Failure   *struct{} `xml:"failure"`
	Error     *struct{} `xml:"error"`
	Skipped   *struct{} `xml:"skipped"`
}

type junitSuite struct {
	Cases  []junitCase  `xml:"testcase"`
	Suites []junitSuite `xml:"testsuite"`
}

// parseJUnit reads JUnit XML (a <testsuites> or a single <testsuite>).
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
