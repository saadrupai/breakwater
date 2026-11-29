package bugs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/saadrupai/breakwater/internal/detect"
)

func TestReproCommands(t *testing.T) {
	cases := []struct {
		p    detect.Project
		name string
		want string
	}{
		{detect.Project{Stack: detect.Go, Path: "orders"}, "shop/cart.TestTotal", "cd orders && go test -count=1 -run '^TestTotal$' shop/cart"},
		{detect.Project{Stack: detect.Python, Path: "."}, "tests.test_tax.test_bad", "python -m pytest 'tests/test_tax.py::test_bad'"},
		{detect.Project{Stack: detect.Python, Path: "."}, "tests.test_tax.TestTax.test_bad", "python -m pytest 'tests/test_tax.py::TestTax::test_bad'"},
		{detect.Project{Stack: detect.Java, Path: "."}, "com.acme.CalcTest.plantedFailure", "mvn -q test -Dtest='CalcTest#plantedFailure'"},
		{detect.Project{Stack: detect.Node, Path: "web"}, "cart adds item", "cd web && npm test -- -t 'cart adds item'"},
		{detect.Project{Stack: detect.Ruby, Path: "."}, "it's broken", `bundle exec rspec -e 'it'\''s broken'`},
	}
	for _, c := range cases {
		if got := ReproCommand(c.p, c.name); got != c.want {
			t.Errorf("%s %q:\n got  %s\n want %s", c.p.Stack, c.name, got, c.want)
		}
	}
	pw := PlaywrightRepro(detect.Project{Path: "web"}, "[chromium] checkout › cart shows the total with tax (shop.spec.js:11)", "http://localhost:4173")
	if pw != "cd web && BASE_URL=http://localhost:4173 npx playwright test -g 'cart shows the total with tax' --trace on" {
		t.Errorf("playwright: %s", pw)
	}
	c := Curl("POST", "http://localhost:8080/orders", map[string]any{"sku": "o'k"}, true)
	if !strings.Contains(c, "curl -i -X POST 'http://localhost:8080/orders'") || !strings.Contains(c, "<your local test token>") || !strings.Contains(c, `o'\''k`) {
		t.Errorf("curl: %s", c)
	}
}

func TestFilesFromOutput(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"orders/cart/cart.go", "orders/cart/cart_test.go", "billing/tests/test_tax.py", "web/src/a.ts"} {
		p := filepath.Join(root, rel)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte("x\n"), 0o644)
	}
	out := `    cart_test.go:12: got 5
	/home/x/go/src/runtime/panic.go:770
	cart/cart.go:44 +0x1d
  File "tests/test_tax.py", line 9, in test_bad
    at Object.<anonymous> (src/a.ts:3:10)
    node_modules/jest/x.js:1`
	got := strings.Join(FilesFromOutput(root, "orders", out), ",")
	if got != "orders/cart/cart_test.go:12,orders/cart/cart.go:44" || strings.Contains(got, "panic.go") {
		t.Errorf("go files: %s", got)
	}
	if py := strings.Join(FilesFromOutput(root, "billing", out), ","); !strings.Contains(py, "billing/tests/test_tax.py:9") {
		t.Errorf("python files: %s", py)
	}
	if js := strings.Join(FilesFromOutput(root, "web", out), ","); !strings.Contains(js, "web/src/a.ts:3") || strings.Contains(js, "node_modules") {
		t.Errorf("js files: %s", js)
	}
}

func TestSaveAndMarkdown(t *testing.T) {
	root := t.TempDir()
	list := []Bug{
		{Title: "Flaky cart test", Severity: Low, Status: "flaky"},
		{Title: "GET /orders/{id} crashes on unknown id", Severity: Critical, Status: "reproducible", Kind: "api crash", Repro: "curl -i -X GET 'http://localhost:8080/orders/987654321'", Expected: "404", Actual: "connection dropped", Files: []string{"orders/api.go:31"}},
	}
	Sort(list)
	if list[0].Severity != Critical {
		t.Error("critical first")
	}
	paths, err := Save(root, list)
	if err != nil || len(paths) != 2 || !strings.HasPrefix(paths[0], ".breakwater/bugs/") || !strings.HasSuffix(paths[0], "-get-orders-id-crashes-on-unknown-id.md") {
		t.Fatalf("save: %v %v", paths, err)
	}
	data, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(paths[0])))
	for _, want := range []string{"# GET /orders/{id} crashes on unknown id", "| Severity | critical |", "## Reproduce\n\n```\ncurl -i -X GET", "## Where\n\n- `orders/api.go:31`"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("report missing %q:\n%s", want, data)
		}
	}
}
