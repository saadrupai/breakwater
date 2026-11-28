package risk

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/saadrupai/breakwater/internal/detect"
	"github.com/saadrupai/breakwater/internal/inventory"
)

func TestRankPutsUntestedMoneyCodeFirst(t *testing.T) {
	ws, err := detect.Scan("../../testdata/polyglot")
	if err != nil {
		t.Fatal(err)
	}
	invs := inventory.Build(ws)
	items := Rank(ws.Root, invs, nil)
	if len(items) != 7 {
		t.Fatalf("want 7 items, got %d", len(items))
	}
	byPath := map[string]Item{}
	for _, it := range items {
		byPath[it.Path] = it
	}
	charge := byPath["orders-svc/internal/payment/charge.go"]
	order := byPath["orders-svc/internal/order/order.go"]
	if charge.Score <= order.Score {
		t.Errorf("untested payment code must outrank tested order code: %v vs %v", charge.Score, order.Score)
	}
	if !contains(charge.Areas, "money") || !contains(charge.Reasons, "no tests") {
		t.Errorf("charge.go: %+v", charge)
	}
	if !contains(byPath["web/src/auth.ts"].Areas, "auth") {
		t.Errorf("auth.ts should be flagged auth: %+v", byPath["web/src/auth.ts"])
	}
	if items[0].Path != "orders-svc/internal/payment/charge.go" && items[0].Path != "web/src/auth.ts" && items[0].Path != "billing/billing/invoice.py" {
		t.Errorf("top risk should be untested sensitive code, got %s", items[0].Path)
	}
}

func TestChurnRaisesScoreAndIsKeyedByWorkspacePath(t *testing.T) {
	root := t.TempDir()
	mk(t, root, "svc/.git/HEAD", "ref: refs/heads/main\n")
	mk(t, root, "svc/go.mod", "module svc\n")
	mk(t, root, "svc/a.go", "package svc\nfunc A() {}\n")
	mk(t, root, "svc/b.go", "package svc\nfunc B() {}\n")
	ws, _ := detect.Scan(root)
	invs := inventory.Build(ws)

	calls := 0
	churn := func(repo string, days int) map[string]int {
		calls++
		if filepath.Base(repo) != "svc" || days != ChurnDays {
			t.Errorf("churn asked for %s/%d", repo, days)
		}
		return map[string]int{"a.go": 10, "../escape.go": 99}
	}
	items := Rank(root, invs, churn)
	if calls != 1 {
		t.Errorf("one repo should be asked once, got %d", calls)
	}
	if items[0].Path != "svc/a.go" || items[0].Churn != 10 || items[1].Churn != 0 {
		t.Errorf("churn not applied: %+v", items)
	}
	if !contains(items[0].Reasons, "10 commits in 90 days") {
		t.Errorf("reasons: %v", items[0].Reasons)
	}
}

func TestLevels(t *testing.T) {
	for _, c := range []struct {
		it   Item
		want string
	}{
		{Item{Lines: 10, Tested: inventory.None, Areas: []string{"money"}}, High},                // small, but untested money code
		{Item{Lines: 2000, Tested: inventory.Package, Churn: 20, Areas: []string{"data"}}, High}, // huge, hot, sensitive
		{Item{Lines: 40, Tested: inventory.None}, Medium},                                        // untested, not sensitive
		{Item{Lines: 430, Tested: inventory.Package, Churn: 3, Areas: []string{"auth"}}, Medium},
		{Item{Lines: 5, Tested: inventory.Direct}, Low},
	} {
		score(&c.it)
		if c.it.Level != c.want {
			t.Errorf("%+v: got %s want %s", c.it, c.it.Level, c.want)
		}
	}
}

func TestGitChurnOnRealRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q")
	mk(t, dir, "a.go", "package a\n")
	run("add", ".")
	run("commit", "-qm", "one")
	mk(t, dir, "a.go", "package a\n// two\n")
	run("commit", "-qam", "two")
	if got := GitChurn(dir, 90); got["a.go"] != 2 {
		t.Errorf("want 2 commits for a.go, got %v", got)
	}
	if got := GitChurn(t.TempDir(), 90); len(got) != 0 {
		t.Errorf("not a repo: want nothing, got %v", got)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func mk(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAreasMatchWholeWordsAndCamelCase(t *testing.T) {
	root := t.TempDir()
	mk(t, root, "lexer.go", "package x\n// parse the syntax tree and tokenless stuff\nfunc Taxonomy() {}\nfunc f() { blocks(x) }\n")
	mk(t, root, "pool.go", "package x\nfunc f() { mu.Lock(); defer mu.Unlock() }\n")
	mk(t, root, "svc.go", "package x\nfunc ProcessPayment() {}\nfunc refund_order() {}\n")
	mk(t, root, "auth/handler.go", "package auth\n")
	if got := detectAreas(root, "lexer.go", "."); len(got) != 0 {
		t.Errorf("syntax/taxonomy are not money: %v", got)
	}
	if got := detectAreas(root, "svc.go", "."); !contains(got, "money") {
		t.Errorf("ProcessPayment is money: %v", got)
	}
	if got := detectAreas(root, "pool.go", "."); !contains(got, "concurrency") {
		t.Errorf("mu.Lock() is concurrency: %v", got)
	}
	mk(t, root, "billing-api/store/memory.go", "package store\nvar items = map[string]int{}\n")
	if got := detectAreas(root, "billing-api/store/memory.go", "billing-api"); len(got) != 0 {
		t.Errorf("the repo's own name must not tag every file: %v", got)
	}
	if got := detectAreas(root, "auth/handler.go", "."); !contains(got, "auth") {
		t.Errorf("auth/ path is auth: %v", got)
	}
}
