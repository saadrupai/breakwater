package changes

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/saadrupai/breakwater/internal/apispec"
	"github.com/saadrupai/breakwater/internal/detect"
	"github.com/saadrupai/breakwater/internal/inventory"
)

func needGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
}

func run(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func write(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		p := filepath.Join(root, rel)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// repo creates a git repo on main with the files committed, then a feature branch.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	run(t, root, "init", "-q", "-b", "main")
	write(t, root, files)
	run(t, root, "add", ".")
	run(t, root, "commit", "-qm", "base")
	run(t, root, "checkout", "-qb", "feature")
	return root
}

func TestDetectCommittedUncommittedNewDeleted(t *testing.T) {
	needGit(t)
	root := repo(t, map[string]string{"a.txt": "1\n2\n3\n4\n", "gone.txt": "x\n", "keep.txt": "k\n"})
	write(t, root, map[string]string{"a.txt": "1\nTWO\n3\n4\nfive\n"})
	run(t, root, "commit", "-qam", "edit a")                   // committed on the branch
	write(t, root, map[string]string{"keep.txt": "k\nmore\n"}) // uncommitted edit
	_ = os.Remove(filepath.Join(root, "gone.txt"))             // deleted
	write(t, root, map[string]string{"fresh.txt": "new\n"})    // untracked
	set := Detect(root, []string{root}, nil)
	got := map[string]File{}
	for _, f := range set.Files {
		got[f.Path] = f
	}
	if f := got["a.txt"]; f.Status != "modified" || !reflect.DeepEqual(f.Lines, []int{2, 5}) {
		t.Errorf("a.txt: %+v (branch commit vs main)", f)
	}
	if f := got["keep.txt"]; !reflect.DeepEqual(f.Lines, []int{2}) {
		t.Errorf("uncommitted edit: %+v", f)
	}
	if got["gone.txt"].Status != "deleted" || got["fresh.txt"].Status != "untracked" || got["fresh.txt"].Lines != nil {
		t.Errorf("deleted/untracked: %+v", got)
	}
	if set.Bases["."] == "HEAD" || set.Bases["."] == "" {
		t.Errorf("base should be the merge-base with main: %v", set.Bases)
	}
	h1 := set.Hash(root)
	write(t, root, map[string]string{"keep.txt": "k\nmore!\n"})
	if Detect(root, []string{root}, nil).Hash(root) == h1 {
		t.Error("a new edit must change the hash")
	}
}

func TestOnMainOnlyUncommittedCounts(t *testing.T) {
	needGit(t)
	root := t.TempDir()
	run(t, root, "init", "-q", "-b", "main")
	write(t, root, map[string]string{"a.go": "package a\n"})
	run(t, root, "add", ".")
	run(t, root, "commit", "-qm", "x")
	if set := Detect(root, []string{root}, nil); len(set.Files) != 0 || set.Bases["."] != "HEAD" {
		t.Errorf("clean main: %+v", set)
	}
}

func scanAndCompute(t *testing.T, root string, specs []*apispec.Spec) map[string]Affected {
	t.Helper()
	ws, _ := detect.Scan(root)
	invs := inventory.Build(ws)
	set := Detect(root, []string{root}, nil)
	out := map[string]Affected{}
	for _, a := range Compute(ws, invs, set, specs) {
		out[a.Project.Stack] = a
	}
	return out
}

func TestGoUsesThePackageGraph(t *testing.T) {
	needGit(t)
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	root := repo(t, map[string]string{
		"go.mod":              "module shop\n\ngo 1.23\n",
		"money/money.go":      "package money\n\nfunc Cents(d int) int { return d * 100 }\n",
		"cart/cart.go":        "package cart\n\nimport \"shop/money\"\n\nfunc Total(d int) int { return money.Cents(d) }\n",
		"cart/cart_test.go":   "package cart\n\nimport \"testing\"\n\nfunc TestTotal(t *testing.T) { _ = Total(1) }\n",
		"users/users.go":      "package users\n\nfunc Name() string { return \"a\" }\n",
		"users/users_test.go": "package users\n\nimport \"testing\"\n\nfunc TestName(t *testing.T) { _ = Name() }\n",
		"orphan/orphan.go":    "package orphan\n\nfunc X() int { return 1 }\n",
	})
	write(t, root, map[string]string{
		"money/money.go":   "package money\n\nfunc Cents(d int) int { return d*100 + 0 }\n",
		"orphan/orphan.go": "package orphan\n\nfunc X() int { return 2 }\n",
	})
	a := scanAndCompute(t, root, nil)[detect.Go]
	if a.Scope != ScopeGoPackages || !reflect.DeepEqual(a.GoPackages, []string{"shop/cart"}) {
		t.Errorf("changing money must test cart (its importer) and not users: %+v", a)
	}
	if !reflect.DeepEqual(a.Untested, []string{"orphan/orphan.go"}) {
		t.Errorf("orphan has no tests anywhere: %v", a.Untested)
	}
}

func TestNodeFollowsImportChains(t *testing.T) {
	needGit(t)
	root := repo(t, map[string]string{
		"package.json":          `{"name":"web","scripts":{"test":"node --test"}}`,
		"src/cart.js":           "export const add = (a, b) => a + b;\n",
		"src/checkout.js":       "import { add } from './cart.js';\nexport const pay = () => add(1, 2);\n",
		"src/admin.js":          "export const ban = () => 1;\n",
		"test/checkout.test.js": "import { pay } from '../src/checkout.js';\n",
		"test/other.test.js":    "import { ban } from '../src/admin.js';\n",
	})
	write(t, root, map[string]string{"src/cart.js": "export const add = (a, b) => a + b + 0;\n"})
	a := scanAndCompute(t, root, nil)[detect.Node]
	if !reflect.DeepEqual(a.Tests, []string{"test/checkout.test.js"}) || len(a.Untested) != 0 {
		t.Errorf("cart.js is reached through checkout.js: %+v", a)
	}
	if a.Scope != ScopeSuite {
		t.Errorf("node:test suites are run whole (scripts may set loaders): %s", a.Scope)
	}
}

func TestPythonAndAPIOps(t *testing.T) {
	needGit(t)
	root := repo(t, map[string]string{
		"pyproject.toml":       "[project]\nname='api'\n[tool.pytest.ini_options]\n# pytest\n",
		"app/__init__.py":      "",
		"app/orders.py":        "@app.post('/orders')\ndef create():\n    return 1\n",
		"app/util.py":          "def x():\n    return 1\n",
		"tests/test_orders.py": "from app.orders import create\n",
		"openapi.yaml":         "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n  /orders:\n    post:\n      responses: {'201': {description: ok}}\n  /users:\n    get:\n      responses: {'200': {description: ok}}\n",
	})
	write(t, root, map[string]string{"app/orders.py": "@app.post('/orders')\ndef create():\n    return 2\n", "app/util.py": "def x():\n    return 2\n"})
	spec, err := apispec.Load(filepath.Join(root, "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	a := scanAndCompute(t, root, []*apispec.Spec{spec})[detect.Python]
	if !reflect.DeepEqual(a.Tests, []string{"tests/test_orders.py"}) || !reflect.DeepEqual(a.Untested, []string{"app/util.py"}) {
		t.Errorf("python: %+v", a)
	}
	if !reflect.DeepEqual(a.APIOps, []string{"POST /orders"}) {
		t.Errorf("the changed handler registers POST /orders: %v", a.APIOps)
	}
}

func TestRouteRegexStyles(t *testing.T) {
	re := routeRE("/orders/{id}/items")
	for _, s := range []string{`"/orders/{id}/items"`, `'/orders/:id/items'`, "`/orders/<int:id>/items`", `"/orders/[id]/items"`} {
		if !re.MatchString(s) {
			t.Errorf("%s should match", s)
		}
	}
	if re.MatchString(`"/orders/{id}"`) {
		t.Error("a different route must not match")
	}
}

func TestDiffCoverage(t *testing.T) {
	d := Diff(File{Path: "a.go", Lines: []int{3, 4, 5, 9}}, []int{3, 5}, []int{4, 7})
	if d.Changed != 3 || d.Covered != 2 || !reflect.DeepEqual(d.Uncovered, []int{4}) {
		t.Errorf("changed lines 3,4,5 executable; 9 is a blank/comment line: %+v", d)
	}
	n := Diff(File{Path: "new.go"}, []int{1}, []int{2, 3})
	if n.Changed != 3 || n.Covered != 1 || len(n.Uncovered) != 2 {
		t.Errorf("new file: %+v", n)
	}
	_ = strings.TrimSpace
}
