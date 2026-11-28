package tools

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/saadrupai/breakwater/internal/license"
	"github.com/saadrupai/breakwater/internal/mcp"
	"github.com/saadrupai/breakwater/internal/run"
)

func fixtureTools(t *testing.T, execs *[]string) map[string]mcp.Tool {
	t.Helper()
	root, _ := filepath.Abs("../../testdata/polyglot")
	fake := func(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, []byte, error) {
		*execs = append(*execs, filepath.Base(dir)+":"+name)
		if name == "go" {
			return []byte(`{"Action":"pass","Package":"p","Test":"TestTotal"}` + "\n" + `{"Action":"output","Package":"p","Output":"coverage: 100.0% of statements\n"}`), nil, nil
		}
		return nil, nil, nil
	}
	cfg := Config{Root: root, Runner: run.Runner{Exec: fake, TempDir: t.TempDir()}, Now: func() time.Time { return time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC) }}
	out := map[string]mcp.Tool{}
	for _, tl := range All(cfg) {
		out[tl.Name] = tl
	}
	return out
}

func call(t *testing.T, tl mcp.Tool, args string) (string, error) {
	t.Helper()
	return tl.Handler(json.RawMessage(args))
}

func TestEveryToolDeclaresAnnotations(t *testing.T) {
	var execs []string
	tools := fixtureTools(t, &execs)
	if len(tools) != 7 {
		t.Fatalf("want 7 tools, got %d", len(tools))
	}
	for name, tl := range tools {
		raw, _ := json.Marshal(tl.Annotations)
		for _, k := range []string{"readOnlyHint", "destructiveHint", "idempotentHint", "openWorldHint", "title"} {
			if !strings.Contains(string(raw), `"`+k+`"`) {
				t.Errorf("%s: annotation %s missing: %s", name, k, raw)
			}
		}
		if tl.Annotations.DestructiveHint || tl.Annotations.OpenWorldHint {
			t.Errorf("%s: no tool is destructive or open-world", name)
		}
		readOnly := map[string]bool{"qa_scan": true, "qa_projects": true, "qa_risks": true, "qa_untested": true}
		if want := readOnly[name]; tl.Annotations.ReadOnlyHint != want {
			t.Errorf("%s: readOnly=%v, want %v", name, tl.Annotations.ReadOnlyHint, want)
		}
	}
}

func TestReadOnlyTools(t *testing.T) {
	var execs []string
	tools := fixtureTools(t, &execs)

	out, err := call(t, tools["qa_scan"], `{"top": 2}`)
	if err != nil || !strings.Contains(out, "# QA report: polyglot") || strings.Contains(out, "| 3 | `") {
		t.Errorf("qa_scan: %v\n%s", err, out)
	}
	out, err = call(t, tools["qa_scan"], `{"path": "web"}`)
	if err != nil || !strings.Contains(out, "# QA report: web") || strings.Contains(out, "orders-svc") {
		t.Errorf("qa_scan on a sub-folder: %v\n%s", err, out)
	}
	out, err = call(t, tools["qa_projects"], `{}`)
	if err != nil || strings.Count(out, "\n- ")+1 != 3 || !strings.Contains(out, "frameworks go test, testify") {
		t.Errorf("qa_projects: %v\n%s", err, out)
	}
	out, err = call(t, tools["qa_risks"], `{"level": "high", "project": "billing"}`)
	if err != nil || !strings.Contains(out, "billing/billing/invoice.py [high") || strings.Contains(out, "charge.go") {
		t.Errorf("qa_risks filtered: %v\n%s", err, out)
	}
	out, err = call(t, tools["qa_untested"], `{"project": "orders-svc"}`)
	if err != nil || !strings.Contains(out, "orders-svc/internal/payment/charge.go") || strings.Contains(out, "auth.ts") {
		t.Errorf("qa_untested: %v\n%s", err, out)
	}
	if len(execs) != 0 {
		t.Errorf("read-only tools must not execute anything: %v", execs)
	}
}

func TestRunTestsOnlyRunsWhatWasAsked(t *testing.T) {
	var execs []string
	tools := fixtureTools(t, &execs)
	out, err := call(t, tools["qa_run_tests"], `{"projects": ["orders-svc"]}`)
	if err != nil || !strings.Contains(out, "orders-svc: 1 passed, 0 failed, 0 skipped, 100.0% coverage") || strings.Contains(out, "web") {
		t.Errorf("qa_run_tests: %v\n%s", err, out)
	}
	if len(execs) != 1 || execs[0] != "orders-svc:go" {
		t.Errorf("only orders-svc should run: %v", execs)
	}
}

func TestBadArguments(t *testing.T) {
	var execs []string
	tools := fixtureTools(t, &execs)
	for name, args := range map[string]string{
		"qa_scan":      `{"path": "../.."}`,
		"qa_projects":  `{"path": "/etc"}`,
		"qa_risks":     `{"project": "nope"}`,
		"qa_untested":  `{"project": "nope"}`,
		"qa_run_tests": `{"projects": ["nope"]}`,
	} {
		if _, err := call(t, tools[name], args); err == nil {
			t.Errorf("%s %s should fail", name, args)
		}
	}
	if _, err := call(t, tools["qa_scan"], `{"unknown": 1}`); err == nil {
		t.Error("unknown fields must be rejected")
	}
	if len(execs) != 0 {
		t.Errorf("failed calls must not execute anything: %v", execs)
	}
}

func TestTestPlanAndMutateOnRealGo(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	root := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(root, rel)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte(body), 0o644)
	}
	write("go.mod", "module shop\n\ngo 1.23\n")
	write("cart/cart.go", "package cart\n\n// Total sums prices in cents.\nfunc Total(prices []int) int {\n\tt := 0\n\tfor _, p := range prices {\n\t\tt = t + p\n\t}\n\treturn t\n}\n\n// Free reports whether shipping is free.\nfunc Free(total int) bool {\n\treturn total >= 5000\n}\n")
	write("cart/cart_test.go", "package cart\n\nimport \"testing\"\n\nfunc TestTotal(t *testing.T) {\n\tif Total([]int{100, 250}) != 350 {\n\t\tt.Fatal(\"total\")\n\t}\n}\n")
	cfg := Config{Root: root, Runner: run.Runner{Exec: run.RealExec, TempDir: t.TempDir()},
		License: func() license.Status { return license.Status{Plan: license.Pro} }}
	tools := map[string]mcp.Tool{}
	for _, tl := range All(cfg) {
		tools[tl.Name] = tl
	}

	plan, err := call(t, tools["qa_test_plan"], `{"file": "cart/cart.go", "run": true}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# Test plan: cart/cart.go", "Lines no test runs", "return total >= 5000", "func Free(total int) bool", "cart/cart_test.go", "Suggested place for new tests: cart/cart_test.go"} {
		if !strings.Contains(plan, want) {
			t.Errorf("plan missing %q:\n%s", want, plan)
		}
	}

	out, err := call(t, tools["qa_mutate"], `{"file": "cart/cart.go"}`)
	if err != nil {
		t.Fatal(err)
	}
	// Free() never runs in tests: it is reported as unrun, not mutated
	if !strings.Contains(out, "Mutation score for cart/cart.go: 100.0%") || !strings.Contains(out, "2 lines are never run by any test") || !strings.Contains(out, "on tested lines was caught") {
		t.Errorf("mutation output:\n%s", out)
	}
	if _, err := call(t, tools["qa_test_plan"], `{"file": "cart/cart_test.go"}`); err == nil {
		t.Error("a test file is not a source file to plan for")
	}
	if _, err := call(t, tools["qa_mutate"], `{"file": "../etc/passwd"}`); err == nil {
		t.Error("paths outside the workspace must be refused")
	}
}

func TestProToolsNeedALicense(t *testing.T) {
	var execs []string
	tools := fixtureTools(t, &execs) // no license configured
	for _, name := range []string{"qa_test_plan", "qa_mutate"} {
		_, err := call(t, tools[name], `{"file": "orders-svc/internal/payment/charge.go"}`)
		if err == nil || !strings.Contains(err.Error(), "Breakwater Pro feature") || !strings.Contains(err.Error(), "license activate") {
			t.Errorf("%s without a license: %v", name, err)
		}
	}
	if len(execs) != 0 {
		t.Errorf("a refused Pro call must not run anything: %v", execs)
	}
	if _, err := call(t, tools["qa_scan"], `{}`); err != nil {
		t.Errorf("free tools work without a license: %v", err)
	}
}
