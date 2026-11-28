package mutate

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/saadrupai/breakwater/internal/detect"
	"github.com/saadrupai/breakwater/internal/run"
)

func TestCandidatesSkipCommentsStringsAndGenerics(t *testing.T) {
	src := `package x
// a == b in a comment
func f(a, b int, xs List<T>) bool {
	s := "a == b"
	ch <- 1
	return a == b && a < 10 // b > 3
}
/* block
   a == b */
func g() bool { return true }
`
	got := map[string]bool{}
	for _, c := range Candidates(src, nil) {
		got[strings.TrimSpace(c.from)+"@"+itoa(c.line)] = true
	}
	for _, want := range []string{"==@6", "&&@6", "<@6", "true@10"} {
		if !got[want] {
			t.Errorf("missing %s in %v", want, got)
		}
	}
	for _, bad := range []string{"==@2", "==@4", ">@6", "==@9", "<@3", "<@5"} {
		if got[bad] {
			t.Errorf("must not mutate %s (comment, string, generic or channel): %v", bad, got)
		}
	}
	only := Candidates(src, map[int]bool{10: true})
	if len(only) != 1 || only[0].line != 10 {
		t.Errorf("line filter: %+v", only)
	}
}

func TestPickSpreadsAcrossTheFile(t *testing.T) {
	var cs []candidate
	for i := 1; i <= 100; i++ {
		cs = append(cs, candidate{line: i})
	}
	got, skipped := pick(cs, 10)
	if len(got) != 10 || skipped != 90 || got[0].line != 1 || got[9].line != 91 {
		t.Errorf("pick: %v skipped %d", got, skipped)
	}
}

// A real Go project: one well-tested function and one weakly tested one.
func TestRealGoMutationRun(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module demo\n\ngo 1.23\n",
		"calc/calc.go": `package calc

// Max returns the larger value.
func Max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// InRange is weakly tested: only the obvious middle value.
func InRange(n int) bool {
	return n >= 1 && n <= 10
}

// Total is tested properly.
func Total(price, qty int) int {
	return price * qty
}

func Discounted(total int) int {
	return total - 5
}
`,
		"calc/calc_test.go": `package calc

import "testing"

func TestMax(t *testing.T) {
	if Max(3, 2) != 3 || Max(2, 3) != 3 || Max(4, 4) != 4 {
		t.Fatal("max")
	}
}

func TestInRange(t *testing.T) {
	if !InRange(5) {
		t.Fatal("5 is in range")
	}
}

func TestTotal(t *testing.T) {
	if Total(3, 4) != 12 || Discounted(20) != 15 {
		t.Fatal("total")
	}
}
`,
	}
	for rel, body := range files {
		p := filepath.Join(root, rel)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte(body), 0o644)
	}
	before, _ := os.ReadFile(filepath.Join(root, "calc", "calc.go"))
	res, err := Run(Options{Root: root, Project: detect.Project{Name: "demo", Path: ".", Stack: detect.Go}, File: "calc/calc.go", Exec: run.RealExec, TempDir: t.TempDir(), Timeout: 3 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	survivors := map[string]bool{}
	for _, m := range res.Mutants {
		if m.Status == "survived" {
			survivors[m.From+"@"+itoa(m.Line)] = true
		}
	}
	// a > b → a >= b survives too (Max(4,4) is the same either way): an "equivalent mutant"
	// the boundary mutants of InRange survive because only 5 is tested
	for _, want := range []string{">=@13", "<=@13"} {
		if !survivors[want] {
			t.Errorf("weak boundary test should leave %s alive: %+v", want, res.Mutants)
		}
	}
	killed := map[string]bool{}
	for _, m := range res.Mutants {
		if m.Status == "killed" {
			killed[m.From+"@"+itoa(m.Line)] = true
		}
	}
	if !killed["*@18"] || !killed["-@22"] {
		t.Errorf("well-tested arithmetic mutants must be killed: %+v", res.Mutants)
	}
	if res.Killed != 2 || res.Survived != 4 || res.Score != 33.3 || !strings.HasPrefix(res.Command, "go test") {
		t.Errorf("result: %+v", res)
	}
	after, _ := os.ReadFile(filepath.Join(root, "calc", "calc.go"))
	if string(before) != string(after) {
		t.Fatal("the user's file must never change")
	}
}

func TestFailingBaselineIsReported(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "go.mod"), []byte("module d\n\ngo 1.23\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "a.go"), []byte("package d\n\nfunc F(a int) bool { return a == 1 }\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "a_test.go"), []byte("package d\n\nimport \"testing\"\n\nfunc TestF(t *testing.T) { t.Fatal(\"broken\") }\n"), 0o644)
	_, err := Run(Options{Root: root, Project: detect.Project{Path: ".", Stack: detect.Go}, File: "a.go", Exec: run.RealExec, TempDir: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "fail before any mutation") {
		t.Errorf("want a clear baseline error, got %v", err)
	}
}

func itoa(n int) string {
	return strings.TrimSpace(strings.Replace(" "+string(rune('0'+n/10))+string(rune('0'+n%10)), " 0", " ", 1))
}
