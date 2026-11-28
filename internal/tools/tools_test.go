package tools

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	if len(tools) != 5 {
		t.Fatalf("want 5 tools, got %d", len(tools))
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
		if want := name != "qa_run_tests"; tl.Annotations.ReadOnlyHint != want {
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
