package tools

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/saadrupai/breakwater/internal/license"
	"github.com/saadrupai/breakwater/internal/mcp"
	"github.com/saadrupai/breakwater/internal/run"
)

func proTools(t *testing.T, root string) map[string]mcp.Tool {
	t.Helper()
	out := map[string]mcp.Tool{}
	for _, tl := range All(Config{Root: root, Runner: run.Runner{Exec: run.RealExec, TempDir: t.TempDir()}, License: func() license.Status { return license.Status{Plan: license.Pro} }}) {
		out[tl.Name] = tl
	}
	return out
}

func needGoGit(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"git", "go"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not installed")
		}
	}
}

func TestBugsConfirmsAndReports(t *testing.T) {
	needGoGit(t)
	root := t.TempDir()
	gitRun(t, root, "init", "-q", "-b", "main")
	put(t, root, map[string]string{
		"go.mod":            "module shop\n\ngo 1.23\n",
		"cart/cart.go":      "package cart\n\n// Total adds tax.\nfunc Total(c int) int {\n\treturn c + c/10\n}\n",
		"cart/cart_test.go": "package cart\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestTotal(t *testing.T) {\n\tif got := Total(100); got != 115 {\n\t\tt.Fatalf(\"Total(100) = %d, want 115\", got)\n\t}\n}\n\n// fails the first time, passes after: flaky\nfunc TestFlaky(t *testing.T) {\n\tif _, err := os.Stat(\"marker\"); err != nil {\n\t\t_ = os.WriteFile(\"marker\", nil, 0o644)\n\t\tt.Fatal(\"first run fails\")\n\t}\n}\n",
	})
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-qm", "add tax to totals")

	out, err := call(t, proTools(t, root)["qa_bugs"], `{}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"[high, reproducible] Failing test: shop/cart.TestTotal", "go test -count=1 -run '^TestTotal$' shop/cart", "where: cart/cart_test.go:10", "[low, flaky] Failing test: shop/cart.TestFlaky", "report: .breakwater/bugs/"} {
		if !strings.Contains(out, want) {
			t.Errorf("qa_bugs missing %q:\n%s", want, out)
		}
	}
	reports, _ := filepath.Glob(filepath.Join(root, ".breakwater", "bugs", "*.md"))
	if len(reports) != 2 {
		t.Fatalf("want 2 saved reports, got %v", reports)
	}
	var total string
	for _, r := range reports {
		if data, _ := os.ReadFile(r); strings.Contains(string(data), "TestTotal") {
			total = string(data)
		}
	}
	for _, want := range []string{"Total(100) = 110, want 115", "add tax to totals", "## Reproduce"} {
		if !strings.Contains(total, want) {
			t.Errorf("report missing %q:\n%s", want, total)
		}
	}
}

func TestBugsFromAPIProbe(t *testing.T) {
	root := t.TempDir()
	put(t, root, map[string]string{
		"go.mod":           "module api\n\ngo 1.23\n",
		"main.go":          "package main\n",
		"api/openapi.yaml": "openapi: 3.0.3\ninfo: {title: a, version: '1'}\npaths:\n  /orders/{id}:\n    get:\n      parameters: [{name: id, in: path, required: true, schema: {type: integer}}]\n      responses: {'200': {description: ok}, '404': {description: no}}\n",
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer srv.Close()
	out, err := call(t, proTools(t, root)["qa_bugs"], `{"api_url": "`+srv.URL+`", "save": false}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "[critical, reproducible] GET /orders/{id} unknown id") || !strings.Contains(out, "curl -i -X GET '"+srv.URL+"/orders/987654321'") {
		t.Errorf("api bug:\n%s", out)
	}
}

func TestReleaseVerdicts(t *testing.T) {
	needGoGit(t)
	root := t.TempDir()
	gitRun(t, root, "init", "-q", "-b", "main")
	put(t, root, map[string]string{
		"go.mod":              "module shop\n\ngo 1.23\n",
		"price/price.go":      "package price\n\nfunc Discount(c, p int) int {\n\treturn c - c*p/100\n}\n",
		"price/price_test.go": "package price\n\nimport \"testing\"\n\nfunc TestDiscount(t *testing.T) {\n\tif Discount(1000, 10) != 900 {\n\t\tt.Fatal(\"x\")\n\t}\n}\n",
	})
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-qm", "v1")
	gitRun(t, root, "tag", "v1.0.0")
	tools := proTools(t, root)

	out, err := call(t, tools["qa_release"], `{}`)
	if err != nil || !strings.HasPrefix(out, "# Release sign-off: GO\n") || !strings.Contains(out, "Compared with v1.0.0") {
		t.Fatalf("clean release should be GO:\n%v\n%s", err, out)
	}

	// an untested branch added since the tag: tests pass, but diff coverage is low
	put(t, root, map[string]string{"price/price.go": "package price\n\nfunc Discount(c, p int) int {\n\tif p > 50 {\n\t\tp = 50\n\t}\n\tif p < 0 {\n\t\tp = 0\n\t}\n\treturn c - c*p/100\n}\n"})
	out, _ = call(t, tools["qa_release"], `{}`)
	if !strings.HasPrefix(out, "# Release sign-off: GO WITH RISKS") || !strings.Contains(out, "diff coverage since v1.0.0") || !strings.Contains(out, "below 70%") {
		t.Errorf("low diff coverage should be a risk:\n%s", out)
	}

	// a real failure blocks
	put(t, root, map[string]string{"price/price.go": "package price\n\nfunc Discount(c, p int) int {\n\treturn c - c*p/10\n}\n"})
	out, _ = call(t, tools["qa_release"], `{}`)
	if !strings.HasPrefix(out, "# Release sign-off: NO-GO") || !strings.Contains(out, "failing tests (shop/price.TestDiscount)") {
		t.Errorf("a failing test should block:\n%s", out)
	}
	if saved, _ := filepath.Glob(filepath.Join(root, ".breakwater", "releases", "*v1.0.0*.md")); len(saved) != 3 {
		t.Errorf("each sign-off is saved: %v", saved)
	}
}

func TestE2ETools(t *testing.T) {
	root := t.TempDir()
	put(t, root, map[string]string{
		"web/package.json":     `{"name":"web","dependencies":{"next":"14"},"devDependencies":{"@playwright/test":"1.49.1"}}`,
		"web/pages/index.tsx":  "export default () => null\n",
		"web/pages/cart.tsx":   "export default () => null\n",
		"web/e2e/home.spec.ts": "test('home', async ({ page }) => { await page.goto('/'); });\n",
	})
	tools := proTools(t, root)
	out, err := call(t, tools["qa_e2e"], `{}`)
	if err != nil || !strings.Contains(out, "1 of 2 routes visited") || !strings.Contains(out, "/cart ✗ not visited") || !strings.Contains(out, "declared but not installed") {
		t.Errorf("qa_e2e:\n%v\n%s", err, out)
	}
	out, err = call(t, tools["qa_e2e_run"], `{}`)
	if err != nil || !strings.Contains(out, "Not run: Playwright is not installed") {
		t.Errorf("qa_e2e_run without node_modules:\n%v\n%s", err, out)
	}
	if _, err := call(t, tools["qa_smoke"], `{"base_url": "https://example.com"}`); err == nil {
		t.Error("smoke must refuse remote hosts")
	}
}
