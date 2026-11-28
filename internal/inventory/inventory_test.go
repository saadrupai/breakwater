package inventory

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/saadrupai/breakwater/internal/detect"
)

func TestBuildMatchesTestsToSources(t *testing.T) {
	ws, err := detect.Scan("../../testdata/polyglot")
	if err != nil {
		t.Fatal(err)
	}
	status := map[string]string{}
	tests := 0
	for _, inv := range Build(ws) {
		for _, f := range inv.Sources {
			status[f.Path] = f.Tested
		}
		tests += len(inv.TestFiles)
	}
	want := map[string]string{
		"orders-svc/internal/order/order.go":    Direct,
		"orders-svc/internal/payment/charge.go": None,
		"orders-svc/cmd/main.go":                None,
		"web/src/cart.ts":                       Direct,
		"web/src/auth.ts":                       None,
		"billing/billing/tax.py":                Direct,
		"billing/billing/invoice.py":            None,
	}
	for path, w := range want {
		if status[path] != w {
			t.Errorf("%s: got %q want %q", path, status[path], w)
		}
	}
	for _, skipped := range []string{"orders-svc/internal/gen/payments.pb.go", "web/src/types.d.ts", "web/node_modules/leftpad/index.js", "billing/billing/__init__.py"} {
		if _, ok := status[skipped]; ok {
			t.Errorf("%s should be skipped", skipped)
		}
	}
	if len(status) != len(want) || tests != 3 {
		t.Errorf("sources %d (want %d), test files %d (want 3): %v", len(status), len(want), tests, status)
	}
}

func TestGoPackageLevelAndNestedProjects(t *testing.T) {
	root := t.TempDir()
	put(t, root, "go.mod", "module x\n")
	put(t, root, "svc/a.go", "package svc\nfunc A() {}\n")
	put(t, root, "svc/b.go", "package svc\nfunc B() {}\n")
	put(t, root, "svc/a_test.go", "package svc\n")
	put(t, root, "other/c.go", "package other\nfunc C() {}\n")
	put(t, root, "other/c_test.go", "package other\n") // same name, different dir: must not count for svc
	put(t, root, "tools/go.mod", "module tools\n")     // nested module: its files belong to it
	put(t, root, "tools/t.go", "package tools\nfunc T() {}\n")

	ws, _ := detect.Scan(root)
	invs := Build(ws)
	if len(invs) != 2 {
		t.Fatalf("want 2 projects, got %d", len(invs))
	}
	got := map[string]string{}
	owner := map[string]string{}
	for _, inv := range invs {
		for _, f := range inv.Sources {
			got[f.Path] = f.Tested
			owner[f.Path] = inv.Project.Path
		}
	}
	if got["svc/a.go"] != Direct || got["svc/b.go"] != Package || got["other/c.go"] != Direct {
		t.Errorf("go matching: %v", got)
	}
	if owner["tools/t.go"] != "tools" {
		t.Errorf("nested module file counted by the wrong project: %v", owner)
	}
}

func TestNormalise(t *testing.T) {
	for in, want := range map[string]string{
		"cart.test.ts": "cart", "cart.spec.tsx": "cart", "test_tax.py": "tax", "tax_test.py": "tax",
		"order_test.go": "order", "OrderServiceTest.java": "orderservice", "OrderServiceTests.java": "orderservice",
		"user_spec.rb": "user", "Test.java": "test", "auth.ts": "auth",
	} {
		if got := normalise(in); got != want {
			t.Errorf("normalise(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTestedRatioAndUntested(t *testing.T) {
	inv := Inventory{Sources: []File{{Path: "a", Lines: 30, Tested: Direct}, {Path: "b", Lines: 10, Tested: None}}}
	if r := inv.TestedRatio(); r != 0.75 {
		t.Errorf("ratio %v", r)
	}
	if u := inv.Untested(); len(u) != 1 || u[0].Path != "b" {
		t.Errorf("untested %v", u)
	}
	if (Inventory{}).TestedRatio() != 0 {
		t.Error("empty project ratio should be 0")
	}
}

func put(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestImportsMarkSourcesAsTested(t *testing.T) {
	root := t.TempDir()
	put(t, root, "web/package.json", `{"name":"web","scripts":{"test":"node --test test/"}}`)
	put(t, root, "web/src/agent.ts", "export const a = 1;\n")
	put(t, root, "web/src/lib/index.ts", "export const l = 1;\n")
	put(t, root, "web/src/orphan.ts", "export const o = 1;\n")
	put(t, root, "web/src/types.ts", "export interface T { a: number }\n")
	put(t, root, "web/test/flow.test.ts", "import { a } from '../src/agent.js';\nconst l = require(\"../src/lib\");\nimport x from 'lodash';\nimport type { T } from '../src/types.ts';\n")
	put(t, root, "py/pyproject.toml", "[project]\nname='py'\n")
	put(t, root, "py/app/index.py", "def run():\n    return 1\n")
	put(t, root, "py/app/unused.py", "def u():\n    return 2\n")
	put(t, root, "py/tests/test_flow.py", "from app.index import run\nimport os\n")

	ws, _ := detect.Scan(root)
	got := map[string]string{}
	for _, inv := range Build(ws) {
		for _, f := range inv.Sources {
			got[f.Path] = f.Tested
		}
		if inv.Project.Stack == detect.Node && (len(inv.Project.Frameworks) != 1 || inv.Project.Frameworks[0] != "node:test") {
			t.Errorf("node --test should be detected: %+v", inv.Project)
		}
	}
	want := map[string]string{
		"web/src/agent.ts": Direct, "web/src/lib/index.ts": Direct, "web/src/orphan.ts": None, "web/src/types.ts": None,
		"py/app/index.py": Direct, "py/app/unused.py": None,
	}
	for p, w := range want {
		if got[p] != w {
			t.Errorf("%s: got %q want %q (all: %v)", p, got[p], w, got)
		}
	}
}

func TestConventionsAcrossStacks(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"rs/Cargo.toml":                     "[package]\nname=\"rs\"\n",
		"rs/src/lib.rs":                     "pub fn add(a: i32) -> i32 { a }\n#[cfg(test)]\nmod tests { #[test] fn t() {} }\n",
		"rs/src/pay.rs":                     "pub fn pay() {}\n",
		"rs/tests/flow.rs":                  "#[test] fn flow() {}\n",
		"net/App.sln":                       "x",
		"net/src/App/Cart.cs":               "class Cart {}\n",
		"net/src/App/Auth.cs":               "class Auth {}\n",
		"net/src/App/obj/Gen.cs":            "class Gen {}\n",
		"net/tests/App.Tests/CartTests.cs":  "class CartTests {}\n",
		"ex/mix.exs":                        "defmodule X do end\n",
		"ex/config/config.exs":              "import Config\n",
		"ex/lib/cart.ex":                    "defmodule Cart do end\n",
		"ex/test/cart_test.exs":             "defmodule CartTest do end\n",
		"dt/pubspec.yaml":                   "name: dt\n",
		"dt/lib/cart.dart":                  "class Cart {}\n",
		"dt/lib/cart.g.dart":                "// generated\nclass X {}\n",
		"dt/test/cart_test.dart":            "void main() {}\n",
		"sw/Package.swift":                  "// swift-tools-version:5.9\n",
		"sw/Sources/App/Cart.swift":         "struct Cart {}\n",
		"sw/Tests/AppTests/CartTests.swift": "final class CartTests {}\n",
		"cc/CMakeLists.txt":                 "project(cc)\n",
		"cc/src/cart.cpp":                   "int add() { return 1; }\n",
		"cc/src/cart.h":                     "int add();\n",
		"cc/tests/cart_test.cpp":            "int main() {}\n",
	}
	for rel, body := range files {
		put(t, root, rel, body)
	}
	ws, _ := detect.Scan(root)
	got := map[string]string{}
	tests := map[string]bool{}
	for _, inv := range Build(ws) {
		for _, f := range inv.Sources {
			got[f.Path] = f.Tested
		}
		for _, tf := range inv.TestFiles {
			tests[tf] = true
		}
	}
	want := map[string]string{
		"rs/src/lib.rs": Direct, "rs/src/pay.rs": None, // inline #[cfg(test)] counts
		"net/src/App/Cart.cs": Direct, "net/src/App/Auth.cs": None,
		"ex/lib/cart.ex":            Direct,
		"dt/lib/cart.dart":          Direct,
		"sw/Sources/App/Cart.swift": Direct,
		"cc/src/cart.cpp":           Direct, "cc/src/cart.h": Direct,
	}
	for p, w := range want {
		if got[p] != w {
			t.Errorf("%s: got %q want %q", p, got[p], w)
		}
	}
	for _, skipped := range []string{"net/src/App/obj/Gen.cs", "ex/config/config.exs", "dt/lib/cart.g.dart", "sw/Package.swift"} {
		if _, ok := got[skipped]; ok {
			t.Errorf("%s should not be a source file", skipped)
		}
	}
	for _, tf := range []string{"rs/tests/flow.rs", "net/tests/App.Tests/CartTests.cs", "ex/test/cart_test.exs", "dt/test/cart_test.dart", "sw/Tests/AppTests/CartTests.swift", "cc/tests/cart_test.cpp"} {
		if !tests[tf] {
			t.Errorf("%s should be a test file (got %v)", tf, tests)
		}
	}
}
