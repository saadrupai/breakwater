package report

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/saadrupai/breakwater/internal/detect"
	"github.com/saadrupai/breakwater/internal/inventory"
	"github.com/saadrupai/breakwater/internal/risk"
	"github.com/saadrupai/breakwater/internal/run"
)

var now = time.Date(2026, 11, 28, 21, 0, 0, 0, time.UTC)

func scan(t *testing.T) (*detect.Workspace, []inventory.Inventory, []risk.Item) {
	t.Helper()
	ws, err := detect.Scan("../../testdata/polyglot")
	if err != nil {
		t.Fatal(err)
	}
	invs := inventory.Build(ws)
	return ws, invs, risk.Rank(ws.Root, invs, nil)
}

func TestReportWithoutRun(t *testing.T) {
	ws, invs, risks := scan(t)
	r := Build(ws, invs, risks, nil, nil, nil, now)
	md := r.Markdown(5)
	for _, want := range []string{
		"# QA report: polyglot", "Generated 2026-11-28 21:00", "| orders-svc (`orders-svc`) | go | go test, testify | 3 | 1 | 2 |",
		"3 high-risk files have no tests", "API specs exist", "contract tests", "docker-compose.yml can start dependencies",
		"`orders-svc/internal/payment/charge.go`", "## Not covered by this scan", "not run",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q\n%s", want, md)
		}
	}
	if strings.Contains(md, "--run") && strings.Contains(md, "test suites run with --run") {
		t.Error("must not claim tests were run")
	}
	if strings.Count(md, "\n| ") < 5 {
		t.Error("tables look empty")
	}
	if _, err := json.Marshal(r); err != nil {
		t.Errorf("report must serialise: %v", err)
	}
}

func TestReportWithRunResults(t *testing.T) {
	ws, invs, risks := scan(t)
	results := map[string]run.Result{
		"orders-svc": {Project: "orders-svc", Ran: true, Passed: 4, Failed: 1, Failures: []string{"x.TestBad"}, Coverage: 72.4, Detail: "per-test"},
		"web":        {Project: "web", Ran: true, Failed: 1, Detail: "exit code only", Coverage: -1},
	}
	md := Build(ws, invs, risks, results, nil, nil, now).Markdown(3)
	for _, want := range []string{"test suites run with --run", "4 passed, 1 failed", "suite failed", "orders-svc: 1 failing (x.TestBad)"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q\n%s", want, md)
		}
	}
	if got := strings.Count(md, "| 1 | `") + strings.Count(md, "| 2 | `") + strings.Count(md, "| 3 | `"); got != 3 || strings.Contains(md, "| 4 | `") {
		t.Errorf("top=3 should list exactly 3 risks:\n%s", md)
	}
}

func TestFindingsForEmptyAndUntestedProjects(t *testing.T) {
	r := &Report{Projects: []ProjectSummary{{Project: detect.Project{Name: "api", Stack: detect.Node}, SourceFiles: 4}},
		Risks: []risk.Item{{Level: risk.High, Tested: inventory.None}, {Level: risk.High, Tested: inventory.Direct}}}
	got := strings.Join(findings(r), "\n")
	for _, want := range []string{"1 high-risk file has no tests", "api has no tests.", "api has no test command", "No CI pipeline found"} {
		if !strings.Contains(got, want) {
			t.Errorf("findings missing %q: %s", want, got)
		}
	}
	empty := (&Report{Root: "/x/empty"}).Markdown(10)
	if !strings.Contains(empty, "No source files found") {
		t.Errorf("empty workspace report:\n%s", empty)
	}
}
