// Package coverage reads line coverage from the formats nearly every language's tooling writes:
// LCOV, Cobertura XML, JaCoCo XML, Clover XML, Go cover profiles, SimpleCov JSON and llvm-cov JSON
// (plus Node's raw V8 coverage, see v8.go). Each report becomes per-file covered/total lines.
package coverage

import (
	"bufio"
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Formats.
const (
	LCOV      = "lcov"
	Cobertura = "cobertura"
	JaCoCo    = "jacoco"
	Clover    = "clover"
	GoProfile = "go"
	SimpleCov = "simplecov"
	LLVM      = "llvm-cov"
	V8        = "v8"
)

// FileCov is one source file's line coverage (statements for Go profiles).
type FileCov struct {
	Path    string `json:"path"` // as written in the report: absolute, relative, or package-qualified
	Covered int    `json:"covered"`
	Total   int    `json:"total"`
	Missed  []int  `json:"missed,omitempty"` // line numbers no test executed, when the format says
	Hit     []int  `json:"hit,omitempty"`    // line numbers tests executed, when the format says
}

// Report is one parsed coverage file.
type Report struct {
	Format string    `json:"format"`
	Source string    `json:"source"` // the report file, or the tool that produced it
	Roots  []string  `json:"roots"`  // source roots declared by the report (Cobertura <source>)
	Files  []FileCov `json:"files"`
	Age    string    `json:"age"` // how old the report file is, "" if generated during this scan
}

// lineSet accumulates per-line hits so repeated entries for one file (several classes, several
// test binaries) merge instead of double counting.
type lineSet map[string]map[int]bool

func (ls lineSet) add(file string, line int, hit bool) {
	m := ls[file]
	if m == nil {
		m = map[int]bool{}
		ls[file] = m
	}
	m[line] = m[line] || hit
}

func (ls lineSet) files() []FileCov {
	out := make([]FileCov, 0, len(ls))
	for f, lines := range ls {
		fc := FileCov{Path: f, Total: len(lines)}
		for n, hit := range lines {
			if hit {
				fc.Covered++
				fc.Hit = append(fc.Hit, n)
			} else {
				fc.Missed = append(fc.Missed, n)
			}
		}
		sort.Ints(fc.Missed)
		sort.Ints(fc.Hit)
		out = append(out, fc)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// Detect names the format of data, "" if unknown.
func Detect(data []byte) string {
	d := bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
	switch {
	case bytes.HasPrefix(d, []byte("mode:")):
		return GoProfile
	case bytes.HasPrefix(d, []byte("{")):
		var probe map[string]json.RawMessage
		if json.Unmarshal(d, &probe) != nil {
			return ""
		}
		if _, ok := probe["data"]; ok && bytes.Contains(d, []byte(`"filename"`)) {
			return LLVM
		}
		if bytes.Contains(d, []byte(`"coverage"`)) {
			return SimpleCov
		}
		return ""
	case bytes.HasPrefix(d, []byte("<")):
		return xmlFormat(d)
	case bytes.HasPrefix(d, []byte("TN:")) || bytes.HasPrefix(d, []byte("SF:")) || bytes.Contains(d, []byte("\nSF:")):
		return LCOV
	}
	return ""
}

func xmlFormat(d []byte) string {
	dec := xml.NewDecoder(bytes.NewReader(d))
	dec.Strict = false
	depth := 0
	root := ""
	for {
		tok, err := dec.Token()
		if err != nil {
			return ""
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		depth++
		if depth == 1 {
			root = se.Name.Local
			if root == "report" {
				return JaCoCo
			}
			if root != "coverage" {
				return ""
			}
			for _, a := range se.Attr {
				if a.Name.Local == "line-rate" || a.Name.Local == "lines-valid" {
					return Cobertura
				}
			}
			continue
		}
		switch se.Name.Local {
		case "project":
			return Clover
		case "sources", "packages":
			return Cobertura
		}
		return ""
	}
}

// Parse reads a coverage report of any supported format.
func Parse(data []byte, source string) (*Report, error) {
	f := Detect(data)
	var r *Report
	var err error
	switch f {
	case LCOV:
		r, err = parseLCOV(data)
	case Cobertura:
		r, err = parseCobertura(data)
	case JaCoCo:
		r, err = parseJaCoCo(data)
	case Clover:
		r, err = parseClover(data)
	case GoProfile:
		r, err = parseGoProfile(data)
	case SimpleCov:
		r, err = parseSimpleCov(data)
	case LLVM:
		r, err = parseLLVM(data)
	default:
		return nil, fmt.Errorf("%s: not a coverage format Breakwater reads", source)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", source, err)
	}
	r.Format, r.Source = f, source
	return r, nil
}

// ParseFile reads and parses a report file and records its age.
func ParseFile(path string, now time.Time) (*Report, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	r, err := Parse(data, path)
	if err != nil {
		return nil, err
	}
	if st, err := os.Stat(path); err == nil {
		r.Age = Age(now.Sub(st.ModTime()))
	}
	return r, nil
}

// Age renders a duration the way people say it: "today", "3 days", "5 weeks".
func Age(d time.Duration) string {
	days := int(d.Hours() / 24)
	switch {
	case days < 1:
		return "today"
	case days == 1:
		return "1 day"
	case days < 21:
		return fmt.Sprintf("%d days", days)
	default:
		return fmt.Sprintf("%d weeks", days/7)
	}
}

func parseLCOV(data []byte) (*Report, error) {
	ls := lineSet{}
	file := ""
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(line, "SF:"):
			file = strings.TrimPrefix(line, "SF:")
		case strings.HasPrefix(line, "DA:") && file != "":
			parts := strings.Split(strings.TrimPrefix(line, "DA:"), ",")
			if len(parts) < 2 {
				continue
			}
			n, err1 := strconv.Atoi(parts[0])
			hits, err2 := strconv.ParseFloat(parts[1], 64)
			if err1 == nil && err2 == nil {
				ls.add(file, n, hits > 0)
			}
		case line == "end_of_record":
			file = ""
		}
	}
	return &Report{Files: ls.files()}, sc.Err()
}

func parseCobertura(data []byte) (*Report, error) {
	r := &Report{}
	ls := lineSet{}
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "source":
			var s string
			if dec.DecodeElement(&s, &se) == nil && strings.TrimSpace(s) != "" {
				r.Roots = append(r.Roots, strings.TrimSpace(s))
			}
		case "class":
			var c struct {
				Filename string `xml:"filename,attr"`
				Lines    []struct {
					Number int     `xml:"number,attr"`
					Hits   float64 `xml:"hits,attr"`
				} `xml:"lines>line"`
			}
			if err := dec.DecodeElement(&c, &se); err != nil {
				return nil, err
			}
			for _, l := range c.Lines {
				ls.add(c.Filename, l.Number, l.Hits > 0)
			}
			if len(c.Lines) == 0 && c.Filename != "" {
				if _, ok := ls[c.Filename]; !ok {
					ls[c.Filename] = map[int]bool{}
				}
			}
		}
	}
	r.Files = ls.files()
	return r, nil
}

func parseJaCoCo(data []byte) (*Report, error) {
	ls := lineSet{}
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	pkg := ""
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "package":
				pkg = attr(t, "name")
			case "sourcefile":
				var sf struct {
					Name  string `xml:"name,attr"`
					Lines []struct {
						Nr int `xml:"nr,attr"`
						Mi int `xml:"mi,attr"`
						Ci int `xml:"ci,attr"`
					} `xml:"line"`
				}
				if err := dec.DecodeElement(&sf, &t); err != nil {
					return nil, err
				}
				path := sf.Name
				if pkg != "" {
					path = pkg + "/" + sf.Name
				}
				for _, l := range sf.Lines {
					if l.Mi+l.Ci > 0 {
						ls.add(path, l.Nr, l.Ci > 0)
					}
				}
			}
		case xml.EndElement:
			if t.Name.Local == "package" {
				pkg = ""
			}
		}
	}
	return &Report{Files: ls.files()}, nil
}

func parseClover(data []byte) (*Report, error) {
	ls := lineSet{}
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "file" {
			continue
		}
		var f struct {
			Name  string `xml:"name,attr"`
			Path  string `xml:"path,attr"`
			Lines []struct {
				Num   int     `xml:"num,attr"`
				Type  string  `xml:"type,attr"`
				Count float64 `xml:"count,attr"`
			} `xml:"line"`
		}
		if err := dec.DecodeElement(&f, &se); err != nil {
			return nil, err
		}
		path := f.Path
		if path == "" {
			path = f.Name
		}
		for _, l := range f.Lines {
			if l.Type == "stmt" || l.Type == "cond" || l.Type == "" {
				ls.add(path, l.Num, l.Count > 0)
			}
		}
	}
	return &Report{Files: ls.files()}, nil
}

// parseGoProfile reads `go test -coverprofile` output. Coverage is by statement; blocks seen in
// several test binaries are merged (covered if any binary covered them).
func parseGoProfile(data []byte) (*Report, error) {
	type block struct {
		stmts, from, to int
		hit             bool
	}
	blocks := map[string]map[string]*block{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "mode:") {
			continue
		}
		colon := strings.LastIndex(line, ":")
		fields := strings.Fields(line[colon+1:])
		if colon < 0 || len(fields) != 3 {
			continue
		}
		file := line[:colon]
		stmts, err1 := strconv.Atoi(fields[1])
		count, err2 := strconv.Atoi(fields[2])
		if err1 != nil || err2 != nil {
			continue
		}
		if blocks[file] == nil {
			blocks[file] = map[string]*block{}
		}
		b := blocks[file][fields[0]]
		if b == nil {
			b = &block{stmts: stmts}
			// "5.40,7.2" = from line 5 col 40 to line 7 col 2
			if se := strings.SplitN(fields[0], ",", 2); len(se) == 2 {
				b.from = atoiPrefix(se[0])
				b.to = atoiPrefix(se[1])
			}
			blocks[file][fields[0]] = b
		}
		b.hit = b.hit || count > 0
	}
	var files []FileCov
	for f, bs := range blocks {
		fc := FileCov{Path: f}
		lineHit := map[int]bool{}
		for _, b := range bs {
			fc.Total += b.stmts
			if b.hit {
				fc.Covered += b.stmts
			}
			for n := b.from; n > 0 && n <= b.to; n++ {
				lineHit[n] = lineHit[n] || b.hit
			}
		}
		for n, hit := range lineHit {
			if hit {
				fc.Hit = append(fc.Hit, n)
			} else {
				fc.Missed = append(fc.Missed, n)
			}
		}
		sort.Ints(fc.Missed)
		sort.Ints(fc.Hit)
		files = append(files, fc)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return &Report{Files: files}, sc.Err()
}

// parseSimpleCov reads Ruby's coverage/.resultset.json (old and new layouts, several suites).
func parseSimpleCov(data []byte) (*Report, error) {
	var suites map[string]struct {
		Coverage map[string]json.RawMessage `json:"coverage"`
	}
	if err := json.Unmarshal(data, &suites); err != nil {
		return nil, err
	}
	ls := lineSet{}
	for _, s := range suites {
		for file, raw := range s.Coverage {
			var lines []*float64
			if json.Unmarshal(raw, &lines) != nil {
				var obj struct {
					Lines []*float64 `json:"lines"`
				}
				if json.Unmarshal(raw, &obj) != nil {
					continue
				}
				lines = obj.Lines
			}
			for i, h := range lines {
				if h != nil {
					ls.add(file, i+1, *h > 0)
				}
			}
		}
	}
	if len(ls) == 0 {
		return nil, errors.New("no files in SimpleCov result")
	}
	return &Report{Files: ls.files()}, nil
}

// parseLLVM reads `llvm-cov export` JSON (Swift, Rust cargo-llvm-cov, C/C++ clang) using each
// file's line summary.
func parseLLVM(data []byte) (*Report, error) {
	var doc struct {
		Data []struct {
			Files []struct {
				Filename string `json:"filename"`
				Summary  struct {
					Lines struct {
						Count   int `json:"count"`
						Covered int `json:"covered"`
					} `json:"lines"`
				} `json:"summary"`
			} `json:"files"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	agg := map[string]*FileCov{}
	for _, d := range doc.Data {
		for _, f := range d.Files {
			fc := agg[f.Filename]
			if fc == nil {
				fc = &FileCov{Path: f.Filename}
				agg[f.Filename] = fc
			}
			if f.Summary.Lines.Count > fc.Total {
				fc.Total, fc.Covered = f.Summary.Lines.Count, f.Summary.Lines.Covered
			}
		}
	}
	var files []FileCov
	for _, fc := range agg {
		files = append(files, *fc)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return &Report{Files: files}, nil
}

func atoiPrefix(s string) int {
	if i := strings.IndexByte(s, '.'); i >= 0 {
		s = s[:i]
	}
	n, _ := strconv.Atoi(s)
	return n
}

func attr(se xml.StartElement, name string) string {
	for _, a := range se.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

// knownReports are where coverage tools write by default, relative to a project folder.
var knownReports = []string{
	"coverage/lcov.info", "lcov.info", "coverage.lcov", "coverage/coverage.info", "coverage.info", "cover/lcov.info",
	"coverage/cobertura-coverage.xml", "coverage/cobertura.xml", "cobertura.xml", "coverage.xml", "coverage/coverage.xml",
	"coverage/clover.xml", "clover.xml", "build/logs/clover.xml", "build/coverage/clover.xml",
	"target/site/jacoco/jacoco.xml", "build/reports/jacoco/test/jacocoTestReport.xml",
	"build/reports/kover/report.xml", "build/reports/kover/xml/report.xml",
	"target/scala-*/coverage-report/cobertura.xml", "target/scala-*/scoverage-report/cobertura.xml",
	"coverage.out", "cover.out", "c.out", "coverage.txt", "profile.cov",
	"coverage/.resultset.json",
	"TestResults/*/coverage.cobertura.xml", "*/TestResults/*/coverage.cobertura.xml", "tests/*/TestResults/*/coverage.cobertura.xml",
	"target/llvm-cov/lcov.info", "target/coverage/lcov.info", "target/tarpaulin/cobertura.xml", "tarpaulin-report.json",
	"build/coverage.json", "coverage.json",
}

// Find returns existing coverage reports in a project folder, newest first.
func Find(projectDir string) []string {
	seen := map[string]bool{}
	var out []string
	for _, pat := range knownReports {
		matches, _ := filepath.Glob(filepath.Join(projectDir, filepath.FromSlash(pat)))
		for _, m := range matches {
			if st, err := os.Stat(m); err == nil && !st.IsDir() && st.Size() > 0 && !seen[m] {
				seen[m] = true
				out = append(out, m)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, _ := os.Stat(out[i])
		b, _ := os.Stat(out[j])
		return a.ModTime().After(b.ModTime())
	})
	return out
}
