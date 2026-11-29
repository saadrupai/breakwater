package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/saadrupai/breakwater/internal/env"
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
	if len(tools) != 21 {
		t.Fatalf("want 21 tools, got %d", len(tools))
	}
	for name, tl := range tools {
		raw, _ := json.Marshal(tl.Annotations)
		for _, k := range []string{"readOnlyHint", "destructiveHint", "idempotentHint", "openWorldHint", "title"} {
			if !strings.Contains(string(raw), `"`+k+`"`) {
				t.Errorf("%s: annotation %s missing: %s", name, k, raw)
			}
		}
		if tl.Annotations.DestructiveHint {
			t.Errorf("%s: no tool is destructive", name)
		}
		if want := name == "qa_env"; tl.Annotations.OpenWorldHint != want {
			t.Errorf("%s: openWorld=%v (only qa_env reaches registries)", name, tl.Annotations.OpenWorldHint)
		}
		readOnly := map[string]bool{"qa_scan": true, "qa_projects": true, "qa_risks": true, "qa_untested": true, "qa_api": true, "qa_changes": true, "qa_contracts": true, "qa_e2e": true, "qa_smoke": true, "qa_pact": true}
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

const shopSpec = `openapi: 3.0.3
info: {title: Shop, version: "1"}
paths:
  /orders:
    post:
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              required: [sku]
              properties:
                sku: {type: string}
      responses:
        '201': {description: created}
  /orders/{id}:
    get:
      parameters:
        - {name: id, in: path, required: true, schema: {type: integer}}
      responses:
        '200': {description: ok}
        '404': {description: missing}
`

func TestAPIToolsEndToEnd(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(root, rel)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte(body), 0o644)
	}
	write("go.mod", "module shop\n\ngo 1.23\n")
	write("api/openapi.yaml", shopSpec)
	write("server.go", "package shop\n")
	write("server_test.go", "package shop\n// req := httptest.NewRequest(http.MethodPost, \"/orders\", body)\n")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			w.WriteHeader(201) // planted bug: accepts a body without sku
			return
		}
		w.WriteHeader(500) // planted bug: crashes on unknown ids
	}))
	defer srv.Close()

	pro := func() license.Status { return license.Status{Plan: license.Pro} }
	tools := map[string]mcp.Tool{}
	for _, tl := range All(Config{Root: root, License: pro}) {
		tools[tl.Name] = tl
	}
	out, err := call(t, tools["qa_api"], `{"cases": true}`)
	if err != nil || !strings.Contains(out, "1 of 2 operations tested (50%)") || !strings.Contains(out, "GET /orders/{id} ✗ untested") || !strings.Contains(out, "missing required field (without sku) → expect 400|422") {
		t.Errorf("qa_api: %v\n%s", err, out)
	}
	out, err = call(t, tools["qa_api_probe"], `{"base_url": "`+srv.URL+`", "auth": "Bearer secret-token"}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"FAIL POST /orders · missing required field (without sku): got 201, expected 400|422", "SERVER ERROR GET /orders/{id} · unknown id", "skipped"} {
		if !strings.Contains(out, want) {
			t.Errorf("probe output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "secret-token") {
		t.Error("the auth header must never appear in output")
	}
	if _, err := call(t, tools["qa_api_probe"], `{"base_url": "https://api.example.com"}`); err == nil || !strings.Contains(err.Error(), "only probes local servers") {
		t.Errorf("remote hosts must be refused: %v", err)
	}

	free := map[string]mcp.Tool{}
	for _, tl := range All(Config{Root: root}) {
		free[tl.Name] = tl
	}
	for _, name := range []string{"qa_api_probe", "qa_env"} {
		args := `{"base_url": "` + srv.URL + `"}`
		if name == "qa_env" {
			args = `{"action": "up"}`
		}
		if _, err := call(t, free[name], args); err == nil || !strings.Contains(err.Error(), "Pro feature") {
			t.Errorf("%s needs Pro: %v", name, err)
		}
	}
	if _, err := call(t, free["qa_api"], `{}`); err != nil {
		t.Errorf("qa_api is free: %v", err)
	}
}

func TestEnvToolWithFakeCompose(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "docker-compose.yml"), []byte("services:\n  api:\n    image: x\n"), 0o644)
	var calls []string
	fake := func(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, []byte, error) {
		line := name + " " + strings.Join(args, " ")
		calls = append(calls, line)
		if strings.Contains(line, "ps --format json") {
			return []byte(`[{"Service":"api","Publishers":[{"TargetPort":8080,"PublishedPort":49001,"Protocol":"tcp"}]}]`), nil, nil
		}
		return nil, nil, nil
	}
	tools := map[string]mcp.Tool{}
	for _, tl := range All(Config{Root: root, License: func() license.Status { return license.Status{Plan: license.Team} }, Env: &env.Manager{Exec: fake, ReadyWait: -1}}) {
		tools[tl.Name] = tl
	}
	out, err := call(t, tools["qa_env"], `{"action": "up"}`)
	if err != nil || !strings.Contains(out, "api (port 8080) → http://localhost:49001") {
		t.Fatalf("up: %v\n%s", err, out)
	}
	name := strings.Fields(strings.TrimPrefix(out, "Environment "))[0]
	if _, err := call(t, tools["qa_env"], `{"action": "down", "name": "`+name+`"}`); err != nil {
		t.Errorf("down: %v", err)
	}
	if _, err := call(t, tools["qa_env"], `{"action": "down", "name": "my-dev-stack"}`); err == nil {
		t.Error("must refuse to remove environments Breakwater didn't create")
	}
}

func TestUpsellOnlyForFreeUsers(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	var execs []string
	free := fixtureTools(t, &execs)
	out, err := call(t, free["qa_scan"], `{}`)
	if err != nil || !strings.Contains(out, "→ `/qa-tests orders-svc/internal/payment/charge.go`") || !strings.Contains(out, "breakwater trial") {
		t.Errorf("free scan should point at /qa-tests and the trial:\n%s", out)
	}
	root, _ := filepath.Abs("../../testdata/polyglot")
	pro := map[string]mcp.Tool{}
	for _, tl := range All(Config{Root: root, License: func() license.Status { return license.Status{Plan: license.Pro} }}) {
		pro[tl.Name] = tl
	}
	out, _ = call(t, pro["qa_scan"], `{}`)
	if strings.Contains(out, "→ ") {
		t.Errorf("Pro users never see upsell lines:\n%s", out)
	}
	_, err = call(t, free["qa_mutate"], `{"file": "orders-svc/internal/payment/charge.go"}`)
	if err == nil || !strings.Contains(err.Error(), "free for 14 days") {
		t.Errorf("Pro error should offer the trial: %v", err)
	}
}
