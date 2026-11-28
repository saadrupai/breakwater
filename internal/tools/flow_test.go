package tools

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/saadrupai/breakwater/internal/license"
	"github.com/saadrupai/breakwater/internal/mcp"
	"github.com/saadrupai/breakwater/internal/run"
	"github.com/saadrupai/breakwater/internal/state"
)

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func put(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		p := filepath.Join(root, rel)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDailyFlowEndToEnd(t *testing.T) {
	for _, tool := range []string{"git", "go"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not installed")
		}
	}
	root := t.TempDir()
	gitRun(t, root, "init", "-q", "-b", "main")
	put(t, root, map[string]string{
		"go.mod":              "module shop\n\ngo 1.23\n",
		"price/price.go":      "package price\n\n// Discount returns the price after a percentage discount.\nfunc Discount(cents, pct int) int {\n\treturn cents - cents*pct/100\n}\n",
		"price/price_test.go": "package price\n\nimport \"testing\"\n\nfunc TestDiscount(t *testing.T) {\n\tif Discount(1000, 10) != 900 {\n\t\tt.Fatal(\"discount\")\n\t}\n}\n",
		"users/users.go":      "package users\n\nfunc Name() string { return \"a\" }\n",
		"users/users_test.go": "package users\n\nimport \"testing\"\n\nfunc TestName(t *testing.T) { _ = Name() }\n",
	})
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-qm", "base")

	tools := map[string]mcp.Tool{}
	for _, tl := range All(Config{Root: root, Runner: run.Runner{Exec: run.RealExec, TempDir: t.TempDir()}, License: func() license.Status { return license.Status{Plan: license.Pro} }}) {
		tools[tl.Name] = tl
	}

	// 1. setup
	out, err := call(t, tools["qa_init"], `{}`)
	if err != nil || !strings.Contains(out, "Breakwater is set up") || !strings.Contains(out, "2 passed / 0 failed") {
		t.Fatalf("qa_init: %v\n%s", err, out)
	}
	if _, ok := state.LoadBaseline(root); !ok {
		t.Fatal("baseline not written")
	}
	ignore, _ := os.ReadFile(filepath.Join(root, ".breakwater", ".gitignore"))
	if !strings.Contains(string(ignore), "baseline.json") {
		t.Error("baseline must be git-ignored")
	}

	// 2. a feature: new branch in price, the change is only partly tested
	gitRun(t, root, "checkout", "-qb", "feature")
	put(t, root, map[string]string{"price/price.go": "package price\n\n// Discount returns the price after a percentage discount.\nfunc Discount(cents, pct int) int {\n\tif pct > 50 {\n\t\tpct = 50\n\t}\n\treturn cents - cents*pct/100\n}\n"})

	out, err = call(t, tools["qa_changes"], `{}`)
	if err != nil || !strings.Contains(out, "changed price/price.go") || !strings.Contains(out, "Tests to run (go packages): shop/price") || strings.Contains(out, "shop/users") {
		t.Fatalf("qa_changes: %v\n%s", err, out)
	}

	// 3. end of a task: one reminder, then quiet for the same changes
	var hookOut bytes.Buffer
	if !strings.Contains(stopHookOutput(t, root, &hookOut), "Run /qa-changed") {
		t.Errorf("first stop should remind: %q", hookOut.String())
	}
	if stopHookOutput(t, root, &hookOut) != "" {
		t.Error("same changes: no second reminder")
	}

	// 4. test only what changed, with diff coverage
	out, err = call(t, tools["qa_test_changes"], `{}`)
	if err != nil {
		t.Fatal(err)
	}
	// the condition runs (Discount(1000, 10)); only the cap line never does; "}" is not counted
	for _, want := range []string{"1 files changed (1 code)", "Result: 1 passed, 0 failed", "Diff coverage: 1 of 2 changed lines run in tests (50%)", "6  pct = 50"} {
		if !strings.Contains(out, want) {
			t.Errorf("qa_test_changes missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "7  }") {
		t.Errorf("a closing brace is not untested code:\n%s", out)
	}
	if strings.Contains(out, "users") {
		t.Errorf("unaffected packages must not run:\n%s", out)
	}
	if s := stopHookOutput(t, root, &hookOut); s != "" {
		t.Errorf("after testing these changes the stop hook stays quiet: %q", s)
	}
}

// stopHookOutput runs the stop hook logic the plugin uses (through the CLI package is not possible
// here), reproducing its decision from state, so the tools and hook agree on hashes.
func stopHookOutput(t *testing.T, root string, buf *bytes.Buffer) string {
	t.Helper()
	buf.Reset()
	cmd := exec.Command("go", "run", "../../cmd/breakwater", "hook", "stop")
	cmd.Stdin = strings.NewReader(`{"cwd":"` + root + `"}`)
	cmd.Stdout = buf
	if err := cmd.Run(); err != nil {
		t.Fatalf("stop hook: %v", err)
	}
	return strings.TrimSpace(buf.String())
}

func TestContractsFindBreakingChangesAndCallers(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	gitRun(t, root, "init", "-q", "-b", "main")
	spec := "openapi: 3.0.3\ninfo: {title: o, version: '1'}\npaths:\n  /orders/{id}:\n    get:\n      parameters: [{name: id, in: path, required: true, schema: {type: integer}}]\n      responses:\n        '200':\n          description: ok\n          content:\n            application/json:\n              schema:\n                type: object\n                properties:\n                  id: {type: integer}\n                  total: {type: number}\n"
	put(t, root, map[string]string{
		"orders/go.mod":           "module orders\n",
		"orders/api/openapi.yaml": spec,
		"orders/main.go":          "package main\n",
		"web/package.json":        `{"name":"web"}`,
		"web/src/orders.ts":       "export const get = (id) => fetch(`/orders/${id}`).then(r => r.json()).then(o => o.total);\n",
	})
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-qm", "base")
	gitRun(t, root, "checkout", "-qb", "feature")
	put(t, root, map[string]string{"orders/api/openapi.yaml": strings.Replace(spec, "                  total: {type: number}\n", "", 1)})

	tools := map[string]mcp.Tool{}
	for _, tl := range All(Config{Root: root, License: func() license.Status { return license.Status{Plan: license.Pro} }}) {
		tools[tl.Name] = tl
	}
	out, err := call(t, tools["qa_contracts"], `{}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"1 BREAKING", `response 200 field "total" removed`, "web/src/orders.ts:1 (web)"} {
		if !strings.Contains(out, want) {
			t.Errorf("qa_contracts missing %q:\n%s", want, out)
		}
	}
	free := map[string]mcp.Tool{}
	for _, tl := range All(Config{Root: root}) {
		free[tl.Name] = tl
	}
	if _, err := call(t, free["qa_contracts"], `{}`); err == nil {
		t.Error("qa_contracts is Pro")
	}
	if out, err := call(t, free["qa_changes"], `{}`); err != nil || !strings.Contains(out, "BREAKING") {
		t.Errorf("qa_changes is free and mentions the breaking contract: %v\n%s", err, out)
	}
}

func TestNewEditAfterTestingRemindsAgain(t *testing.T) {
	for _, tool := range []string{"git", "go"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not installed")
		}
	}
	root := t.TempDir()
	gitRun(t, root, "init", "-q", "-b", "main")
	put(t, root, map[string]string{"go.mod": "module m\n\ngo 1.23\n", "a/a.go": "package a\n\nfunc F() int { return 1 }\n", "a/a_test.go": "package a\n\nimport \"testing\"\n\nfunc TestF(t *testing.T) { _ = F() }\n"})
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-qm", "base")
	if err := state.SaveConfig(root, state.Config{}); err != nil {
		t.Fatal(err)
	}
	put(t, root, map[string]string{"a/a.go": "package a\n\nfunc F() int { return 2 }\n"})
	tools := map[string]mcp.Tool{}
	for _, tl := range All(Config{Root: root, Runner: run.Runner{Exec: run.RealExec, TempDir: t.TempDir()}, License: func() license.Status { return license.Status{Plan: license.Pro} }}) {
		tools[tl.Name] = tl
	}
	if _, err := call(t, tools["qa_test_changes"], `{}`); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if s := stopHookOutput(t, root, &buf); s != "" {
		t.Errorf("tested: quiet, got %q", s)
	}
	put(t, root, map[string]string{"a/a.go": "package a\n\nfunc F() int { return 3 }\n"})
	if s := stopHookOutput(t, root, &buf); !strings.Contains(s, "Run /qa-changed") {
		t.Errorf("a new edit after testing should remind again: %q", s)
	}
}
