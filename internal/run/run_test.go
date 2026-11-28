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
		t.Errorf("failures: %v (x/a's package failure is explained by TestBad; x/c failed to build)", res.Failures)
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

func TestRunnerDispatch(t *testing.T) {
	var calls []string
	fake := func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		calls = append(calls, filepath.Base(dir)+": "+name+" "+strings.Join(args, " "))
		switch name {
		case "go":
			return []byte(goEvents), errors.New("exit status 1")
		case "npm":
			return nil, errors.New("exit status 1: 2 tests failed")
		}
		return nil, nil
	}
	r := Runner{Exec: fake, TempDir: t.TempDir()}
	g := r.Run("/ws", detect.Project{Name: "orders", Path: "orders", Stack: detect.Go})
	if !g.Ran || g.Failed != 1 || g.Detail != "per-test" || g.Coverage != 60.5 || g.Duration == "" {
		t.Errorf("go: %+v", g)
	}
	n := r.Run("/ws", detect.Project{Name: "web", Path: "web", Stack: detect.Node, TestCmd: "npm test"})
	if !n.Ran || n.Failed != 1 || n.Detail != "exit code only" {
		t.Errorf("node: %+v", n)
	}
	none := r.Run("/ws", detect.Project{Name: "web2", Path: "web2", Stack: detect.Node})
	if none.Ran || !strings.Contains(none.Detail, "no test script") {
		t.Errorf("node without script must not run: %+v", none)
	}
	java := r.Run("/ws", detect.Project{Name: "j", Path: "j", Stack: detect.Java, TestCmd: "mvn test"})
	if java.Ran || !strings.Contains(java.Detail, "mvn test") {
		t.Errorf("java is not run yet: %+v", java)
	}
	py := r.Run("/ws", detect.Project{Name: "b", Path: "billing", Stack: detect.Python, TestCmd: "python -m pytest"})
	if !py.Ran || py.Failed != 1 || !strings.Contains(py.Failures[0], "no report") {
		t.Errorf("pytest with no report must count as a failure: %+v", py)
	}
	if len(calls) != 3 {
		t.Errorf("only go, npm and pytest should execute: %v", calls)
	}
}

func TestRealGoProject(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	dir := t.TempDir()
	files := map[string]string{
		"go.mod":       "module demo\n\ngo 1.23\n",
		"calc.go":      "package demo\n\nfunc Add(a, b int) int { return a + b }\n\nfunc Sub(a, b int) int { return a - b }\n",
		"calc_test.go": "package demo\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif Add(1, 2) != 3 {\n\t\tt.Fatal(\"add\")\n\t}\n}\n\nfunc TestSubIsWrong(t *testing.T) {\n\tif Sub(3, 1) != 3 {\n\t\tt.Fatal(\"planted failure\")\n\t}\n}\n",
	}
	for n, b := range files {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res := Runner{Exec: RealExec, Timeout: 2 * time.Minute}.Run(dir, detect.Project{Name: "demo", Path: ".", Stack: detect.Go})
	if res.Passed != 1 || res.Failed != 1 || res.Failures[0] != "demo.TestSubIsWrong" || res.Coverage <= 0 {
		t.Errorf("real go run: %+v", res)
	}
}
