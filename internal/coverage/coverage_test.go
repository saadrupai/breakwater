package coverage

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Samples follow what each tool writes by default.
var samples = map[string]struct {
	data   string
	format string
	want   map[string][2]int // path -> covered, total
}{
	"istanbul/c8 lcov": {
		data:   "TN:\nSF:src/cart.ts\nFN:1,add\nDA:1,4\nDA:2,4\nDA:5,0\nLF:3\nLH:2\nend_of_record\nSF:src/auth.ts\nDA:1,0\nDA:2,0\nend_of_record\n",
		format: LCOV, want: map[string][2]int{"src/cart.ts": {2, 3}, "src/auth.ts": {0, 2}},
	},
	"cargo-llvm-cov lcov (checksums, repeated file)": {
		data:   "SF:/w/crate/src/lib.rs\nDA:3,1,abc\nDA:4,0,def\nend_of_record\nSF:/w/crate/src/lib.rs\nDA:4,2\nDA:9,0\nend_of_record\n",
		format: LCOV, want: map[string][2]int{"/w/crate/src/lib.rs": {2, 3}},
	},
	"coverage.py / coverlet cobertura": {
		data: `<?xml version="1.0" ?>
<coverage version="7.4" line-rate="0.6" lines-valid="5" lines-covered="3">
  <sources><source>/w/billing</source></sources>
  <packages><package name="billing"><classes>
    <class name="invoice.py" filename="billing/invoice.py" line-rate="0.66">
      <methods/><lines><line number="1" hits="1"/><line number="2" hits="3"/><line number="4" hits="0"/></lines>
    </class>
    <class name="Inner" filename="billing/invoice.py"><lines><line number="4" hits="1"/><line number="7" hits="0"/></lines></class>
  </classes></package></packages>
</coverage>`,
		format: Cobertura, want: map[string][2]int{"billing/invoice.py": {3, 4}},
	},
	"jacoco": {
		data: `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><!DOCTYPE report PUBLIC "-//JACOCO//DTD Report 1.1//EN" "report.dtd">
<report name="orders"><sessioninfo id="x" start="1" dump="2"/>
<package name="com/acme/orders">
  <class name="com/acme/orders/OrderService" sourcefilename="OrderService.java"><counter type="LINE" missed="1" covered="2"/></class>
  <sourcefile name="OrderService.java">
    <line nr="10" mi="0" ci="3" mb="0" cb="0"/><line nr="11" mi="0" ci="2" mb="0" cb="0"/><line nr="14" mi="4" ci="0" mb="0" cb="0"/><line nr="15" mi="0" ci="0" mb="0" cb="0"/>
    <counter type="LINE" missed="1" covered="2"/>
  </sourcefile>
</package></report>`,
		format: JaCoCo, want: map[string][2]int{"com/acme/orders/OrderService.java": {2, 3}},
	},
	"phpunit clover": {
		data: `<?xml version="1.0" encoding="UTF-8"?>
<coverage generated="1"><project timestamp="1">
  <file name="/w/app/src/Cart.php"><class name="Cart"/>
    <line num="5" type="method" name="add" count="2"/><line num="7" type="stmt" count="2"/><line num="9" type="stmt" count="0"/><line num="10" type="cond" count="1"/>
    <metrics loc="12" statements="3" coveredstatements="2"/>
  </file>
</project></coverage>`,
		format: Clover, want: map[string][2]int{"/w/app/src/Cart.php": {2, 3}},
	},
	"go profile (two binaries)": {
		data:   "mode: set\nexample.com/svc/pay/charge.go:5.40,7.2 2 1\nexample.com/svc/pay/charge.go:9.40,12.2 3 0\nexample.com/svc/pay/charge.go:9.40,12.2 3 1\nexample.com/svc/pay/refund.go:3.20,4.2 1 0\n",
		format: GoProfile, want: map[string][2]int{"example.com/svc/pay/charge.go": {5, 5}, "example.com/svc/pay/refund.go": {0, 1}},
	},
	"simplecov resultset": {
		data:   `{"RSpec":{"coverage":{"/w/lib/cart.rb":{"lines":[1,1,null,0]}},"timestamp":1},"Minitest":{"coverage":{"/w/lib/cart.rb":[null,null,null,2]},"timestamp":1}}`,
		format: SimpleCov, want: map[string][2]int{"/w/lib/cart.rb": {3, 3}},
	},
	"llvm-cov export (swift, rust, clang)": {
		data:   `{"type":"llvm.coverage.json.export","version":"2.0.1","data":[{"files":[{"filename":"/w/Sources/App/Cart.swift","summary":{"lines":{"count":20,"covered":15,"percent":75}}}],"totals":{}}]}`,
		format: LLVM, want: map[string][2]int{"/w/Sources/App/Cart.swift": {15, 20}},
	},
}

func TestParseEveryFormat(t *testing.T) {
	for name, s := range samples {
		if got := Detect([]byte(s.data)); got != s.format {
			t.Errorf("%s: detected %q, want %q", name, got, s.format)
			continue
		}
		r, err := Parse([]byte(s.data), name)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		got := map[string][2]int{}
		for _, f := range r.Files {
			got[f.Path] = [2]int{f.Covered, f.Total}
		}
		for p, w := range s.want {
			if got[p] != w {
				t.Errorf("%s: %s = %v, want %v (all %v)", name, p, got[p], w, got)
			}
		}
		if len(got) != len(s.want) {
			t.Errorf("%s: files %v, want %v", name, got, s.want)
		}
	}
}

func TestCoberturaRoots(t *testing.T) {
	r, err := Parse([]byte(samples["coverage.py / coverlet cobertura"].data), "x")
	if err != nil || len(r.Roots) != 1 || r.Roots[0] != "/w/billing" {
		t.Errorf("roots: %v %v", r, err)
	}
}

func TestDetectRejectsOtherFiles(t *testing.T) {
	for _, s := range []string{"", "hello", `{"name":"pkg"}`, "<project><modelVersion/></project>", "<testsuite/>", "[1,2]"} {
		if f := Detect([]byte(s)); f != "" {
			t.Errorf("Detect(%q) = %q, want unknown", s, f)
		}
		if _, err := Parse([]byte(s), "x"); err == nil {
			t.Errorf("Parse(%q) should fail", s)
		}
	}
}

func TestFindKnownLocationsNewestFirst(t *testing.T) {
	dir := t.TempDir()
	put := func(rel, body string, age time.Duration) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte(body), 0o644)
		at := time.Now().Add(-age)
		_ = os.Chtimes(p, at, at)
	}
	put("coverage/lcov.info", "SF:a\nDA:1,1\nend_of_record\n", 72*time.Hour)
	put("target/site/jacoco/jacoco.xml", "<report/>", time.Hour)
	put("TestResults/abc/coverage.cobertura.xml", `<coverage line-rate="1"/>`, 2*time.Hour)
	put("coverage.out", "", 0)        // empty: ignored
	put("src/lcov.info", "SF:x\n", 0) // not a known location
	got := Find(dir)
	var rel []string
	for _, g := range got {
		r, _ := filepath.Rel(dir, g)
		rel = append(rel, filepath.ToSlash(r))
	}
	want := "target/site/jacoco/jacoco.xml,TestResults/abc/coverage.cobertura.xml,coverage/lcov.info"
	if strings.Join(rel, ",") != want {
		t.Errorf("Find = %v, want %s", rel, want)
	}
	r, err := ParseFile(got[2], time.Now())
	if err != nil || r.Age != "3 days" {
		t.Errorf("age of a 3-day-old report: %+v %v", r, err)
	}
}

func TestV8MismatchedFilesAreSkipped(t *testing.T) {
	proj := t.TempDir()
	cov := t.TempDir()
	src := "const a = 1;\nfunction f() {\n  return a;\n}\n"
	_ = os.WriteFile(filepath.Join(proj, "ok.js"), []byte(src), 0o644)
	_ = os.WriteFile(filepath.Join(proj, "babel.js"), []byte(src), 0o644)
	n := len([]rune(src)) // ASCII: UTF-16 length equals rune count
	doc := `{"result":[
 {"url":"file://` + filepath.ToSlash(filepath.Join(proj, "ok.js")) + `","functions":[{"ranges":[{"startOffset":0,"endOffset":` + itoa(n) + `,"count":1}]},{"ranges":[{"startOffset":13,"endOffset":` + itoa(n-1) + `,"count":0}]}]},
 {"url":"file://` + filepath.ToSlash(filepath.Join(proj, "babel.js")) + `","functions":[{"ranges":[{"startOffset":0,"endOffset":999,"count":1}]}]},
 {"url":"node:internal/x","functions":[]}]}`
	_ = os.WriteFile(filepath.Join(cov, "coverage-1.json"), []byte(doc), 0o644)
	r, skipped, err := ParseV8Dir(cov, proj)
	if err != nil || skipped != 1 || len(r.Files) != 1 {
		t.Fatalf("files %+v skipped %d err %v", r, skipped, err)
	}
	// line 1 runs; f is never called: its signature line and body don't; "}" isn't code
	if f := r.Files[0]; f.Covered != 1 || f.Total != 3 {
		t.Errorf("ok.js = %d/%d, want 1/3", f.Covered, f.Total)
	}
}

func TestUTF16Offsets(t *testing.T) {
	lines, n := utf16Lines("a = '😀';\n// c\nb = 2;\n")
	// "a = '😀';\n" is 10 UTF-16 units (the emoji is a surrogate pair), "// c\n" is 5
	if n != 22 || len(lines) != 3 || lines[1].first != 10 || lines[2].first != 15 || lines[1].code {
		t.Errorf("lines %+v len %d", lines, n)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestMatchPathStyles(t *testing.T) {
	root := t.TempDir()
	sources := []string{
		"orders/internal/pay/charge.go", "orders/internal/order/order.go",
		"shop/src/main/java/com/acme/orders/OrderService.java",
		"web/src/cart.ts", "web/src/util/index.ts", "web/lib/index.ts",
		"billing/billing/invoice.py",
	}
	rep := &Report{Roots: []string{filepath.Join(root, "billing")}, Files: []FileCov{
		{Path: "example.com/orders/internal/pay/charge.go", Covered: 5, Total: 8},  // Go import path
		{Path: "com/acme/orders/OrderService.java", Covered: 2, Total: 3},          // JaCoCo package path
		{Path: filepath.Join(root, "web", "src", "cart.ts"), Covered: 1, Total: 2}, // absolute
		{Path: "src/util/index.ts", Covered: 1, Total: 1},                          // relative to the project
		{Path: "index.ts", Covered: 9, Total: 9},                                   // ambiguous: two index.ts
		{Path: "billing/invoice.py", Covered: 3, Total: 4},                         // relative to a Cobertura source root
		{Path: "/elsewhere/vendor/thing.go", Covered: 1, Total: 1},                 // outside the workspace
	}}
	got := map[string][2]int{}
	for _, proj := range []string{"orders", "shop", "web", "billing"} {
		for p, f := range Match(rep, root, proj, sources) {
			got[p] = [2]int{f.Covered, f.Total}
		}
	}
	want := map[string][2]int{
		"orders/internal/pay/charge.go":                        {5, 8},
		"shop/src/main/java/com/acme/orders/OrderService.java": {2, 3},
		"web/src/cart.ts":                                      {1, 2},
		"web/src/util/index.ts":                                {1, 1},
		"billing/billing/invoice.py":                           {3, 4},
	}
	for p, w := range want {
		if got[p] != w {
			t.Errorf("%s = %v, want %v", p, got[p], w)
		}
	}
	if _, ok := got["web/lib/index.ts"]; ok {
		t.Error("an ambiguous bare file name must not be guessed")
	}
}

func TestV8AcceptsTypeStrippedTypeScript(t *testing.T) {
	proj := t.TempDir()
	cov := t.TempDir()
	src := "const a: number = 1;\nexport function f(): number {\n  return a;\n}\n"
	path := filepath.Join(proj, "x.ts")
	_ = os.WriteFile(path, []byte(src), 0o644)
	url := "file://" + filepath.ToSlash(path)
	n := len(src) + len("\n//# sourceURL="+url) // what Node's strip-types appends
	doc := `{"result":[{"url":"` + url + `","functions":[{"ranges":[{"startOffset":0,"endOffset":` + itoa(n) + `,"count":1}]},{"ranges":[{"startOffset":21,"endOffset":` + itoa(len(src)-1) + `,"count":0}]}]}]}`
	_ = os.WriteFile(filepath.Join(cov, "c.json"), []byte(doc), 0o644)
	r, skipped, err := ParseV8Dir(cov, proj)
	if err != nil || skipped != 0 || len(r.Files) != 1 || r.Files[0].Covered != 1 || r.Files[0].Total != 3 {
		t.Errorf("stripped TS: %+v skipped=%d err=%v", r, skipped, err)
	}
}

func TestMissedAndHitLines(t *testing.T) {
	r, _ := Parse([]byte(samples["istanbul/c8 lcov"].data), "x")
	for _, f := range r.Files {
		if f.Path == "src/cart.ts" && (len(f.Missed) != 1 || f.Missed[0] != 5 || len(f.Hit) != 2) {
			t.Errorf("lcov lines: %+v", f)
		}
	}
	g, _ := Parse([]byte("mode: set\nm/a.go:3.10,5.2 2 1\nm/a.go:7.10,9.2 1 0\n"), "g")
	if f := g.Files[0]; len(f.Hit) != 3 || len(f.Missed) != 3 || f.Missed[0] != 7 {
		t.Errorf("go profile lines: %+v", f)
	}
}
