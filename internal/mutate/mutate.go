// Package mutate checks whether a project's tests actually catch bugs. It plants one small bug at
// a time (a mutant: == to !=, < to <=, + to -, && to ||, true to false) in a temporary copy of
// the project, runs the tests, and reports which mutants the tests missed. The user's files are
// never touched. Mutations are textual and language-agnostic.
package mutate

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/saadrupai/breakwater/internal/detect"
	"github.com/saadrupai/breakwater/internal/run"
)

// Mutant is one planted bug.
type Mutant struct {
	Line   int    `json:"line"`
	From   string `json:"from"`
	To     string `json:"to"`
	Code   string `json:"code"`   // the original line, trimmed
	Status string `json:"status"` // killed, survived, timeout, invalid (didn't compile)
}

// Result of a mutation run on one file.
type Result struct {
	File     string   `json:"file"`
	Command  string   `json:"command"`
	Mutants  []Mutant `json:"mutants"`
	Killed   int      `json:"killed"`
	Survived int      `json:"survived"`
	Invalid  int      `json:"invalid"`
	Score    float64  `json:"score"`    // killed / (killed + survived), percent
	Baseline string   `json:"baseline"` // how long the unmutated tests took
	Skipped  int      `json:"skipped"`  // candidates not tried because of the limit
	Note     string   `json:"note"`
}

type op struct {
	re       *regexp.Regexp
	from, to string
}

// Operators are surrounded by spaces (or word boundaries) so generics (List<T>), arrows (->, =>,
// <-), shifts and HTML are left alone.
var ops = func() []op {
	pairs := [][2]string{
		{" == ", " != "}, {" != ", " == "}, {" === ", " !== "}, {" !== ", " === "},
		{" <= ", " < "}, {" >= ", " > "}, {" < ", " <= "}, {" > ", " >= "},
		{" + ", " - "}, {" - ", " + "}, {" * ", " / "},
		{" && ", " || "}, {" || ", " && "}, {" and ", " or "}, {" or ", " and "},
	}
	var out []op
	for _, p := range pairs {
		out = append(out, op{regexp.MustCompile(regexp.QuoteMeta(p[0])), p[0], p[1]})
	}
	for _, w := range [][2]string{{"true", "false"}, {"false", "true"}, {"True", "False"}, {"False", "True"}} {
		out = append(out, op{regexp.MustCompile(`\b` + w[0] + `\b`), w[0], w[1]})
	}
	return out
}()

type candidate struct {
	line     int // 1-based
	start    int // byte offset in the line
	from, to string
}

// Candidates lists possible mutants in src. Comment lines and text inside quotes are skipped.
// When only is non-empty, only those line numbers are considered (e.g. lines tests execute).
func Candidates(src string, only map[int]bool) []candidate {
	var out []candidate
	inBlock := false
	for i, line := range strings.Split(src, "\n") {
		n := i + 1
		t := strings.TrimSpace(line)
		if inBlock {
			if strings.Contains(t, "*/") {
				inBlock = false
			}
			continue
		}
		if strings.HasPrefix(t, "/*") {
			inBlock = !strings.Contains(t, "*/")
			continue
		}
		if t == "" || strings.HasPrefix(t, "//") || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "--") ||
			strings.HasPrefix(t, "*") || strings.HasPrefix(t, "import ") || strings.HasPrefix(t, "package ") ||
			strings.HasPrefix(t, "use ") || strings.HasPrefix(t, "using ") || strings.HasPrefix(t, "#include") {
			continue
		}
		if len(only) > 0 && !only[n] {
			continue
		}
		code := blankStrings(line)
		for _, o := range ops {
			for _, loc := range o.re.FindAllStringIndex(code, -1) {
				out = append(out, candidate{line: n, start: loc[0], from: o.from, to: o.to})
			}
		}
	}
	// keep at most one mutant per line and operator position, in file order
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].line != out[j].line {
			return out[i].line < out[j].line
		}
		return out[i].start < out[j].start
	})
	return out
}

// blankStrings replaces quoted text and trailing line comments with spaces, keeping offsets.
func blankStrings(line string) string {
	b := []byte(line)
	var quote byte
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case quote != 0:
			if c == '\\' && i+1 < len(b) {
				b[i], b[i+1] = ' ', ' '
				i++
				continue
			}
			if c == quote {
				quote = 0
			} else {
				b[i] = ' '
			}
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case c == '/' && i+1 < len(b) && b[i+1] == '/':
			for k := i; k < len(b); k++ {
				b[k] = ' '
			}
			return string(b)
		}
	}
	return string(b)
}

// pick spreads the limit across the file instead of taking the first N lines.
func pick(cands []candidate, limit int) ([]candidate, int) {
	if limit <= 0 || len(cands) <= limit {
		return cands, 0
	}
	out := make([]candidate, 0, limit)
	step := float64(len(cands)) / float64(limit)
	for k := 0; k < limit; k++ {
		out = append(out, cands[int(float64(k)*step)])
	}
	return out, len(cands) - limit
}

// Options for a mutation run.
type Options struct {
	Root    string         // workspace root
	Project detect.Project // the project the file belongs to
	File    string         // workspace-relative path of the source file
	Lines   map[int]bool   // lines to mutate (usually lines tests execute); empty = all
	Limit   int            // max mutants (default 25)
	Exec    run.Exec
	TempDir string
	Timeout time.Duration // whole run; default 30 min
}

// Run copies the project to a temp folder, checks the tests pass unmutated, then tries each mutant.
func Run(o Options) (*Result, error) {
	if o.Limit == 0 {
		o.Limit = 25
	}
	if o.Timeout == 0 {
		o.Timeout = 30 * time.Minute
	}
	src, err := os.ReadFile(filepath.Join(o.Root, filepath.FromSlash(o.File)))
	if err != nil {
		return nil, err
	}
	res := &Result{File: o.File}
	cands, skipped := pick(Candidates(string(src), o.Lines), o.Limit)
	res.Skipped = skipped
	if len(cands) == 0 {
		res.Note = "no mutable operators on the selected lines"
		return res, nil
	}

	base := o.TempDir
	if base == "" {
		base = os.TempDir()
	}
	tmp, err := os.MkdirTemp(base, "breakwater-mutate-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	projDir := filepath.Join(o.Root, filepath.FromSlash(o.Project.Path))
	copyDir := filepath.Join(tmp, "p")
	if err := copyProject(projDir, copyDir); err != nil {
		return nil, fmt.Errorf("copying the project: %w", err)
	}
	relInProject, err := filepath.Rel(projDir, filepath.Join(o.Root, filepath.FromSlash(o.File)))
	if err != nil || strings.HasPrefix(relInProject, "..") {
		return nil, fmt.Errorf("%s is not inside project %s", o.File, o.Project.Path)
	}
	target := filepath.Join(copyDir, relInProject)

	name, args := testCommand(o.Project, relInProject)
	res.Command = name + " " + strings.Join(args, " ")
	ctx, cancel := context.WithTimeout(context.Background(), o.Timeout)
	defer cancel()

	start := time.Now()
	out, errOut, err := o.Exec(ctx, copyDir, nil, name, args...)
	took := time.Since(start)
	res.Baseline = took.Round(time.Millisecond).String()
	if err != nil {
		return nil, fmt.Errorf("the tests fail before any mutation, so mutants can't be judged; fix them first (%s): %s", res.Command, tail(string(out)+string(errOut), 4))
	}
	per := 3*took + 10*time.Second

	lines := strings.Split(string(src), "\n")
	for _, c := range cands {
		if ctx.Err() != nil {
			res.Note = "stopped: the overall time limit was reached"
			break
		}
		orig := lines[c.line-1]
		mutated := orig[:c.start] + c.to + orig[c.start+len(c.from):]
		lines[c.line-1] = mutated
		werr := os.WriteFile(target, []byte(strings.Join(lines, "\n")), 0o644)
		lines[c.line-1] = orig
		if werr != nil {
			return nil, werr
		}
		mctx, mcancel := context.WithTimeout(ctx, per)
		mout, merr, err := o.Exec(mctx, copyDir, nil, name, args...)
		timedOut := mctx.Err() == context.DeadlineExceeded
		mcancel()
		m := Mutant{Line: c.line, From: strings.TrimSpace(c.from), To: strings.TrimSpace(c.to), Code: strings.TrimSpace(orig)}
		switch {
		case timedOut:
			m.Status = "timeout" // an infinite loop is a caught bug
			res.Killed++
		case err == nil:
			m.Status = "survived"
			res.Survived++
		case compileError(string(mout) + string(merr)):
			m.Status = "invalid"
			res.Invalid++
		default:
			m.Status = "killed"
			res.Killed++
		}
		res.Mutants = append(res.Mutants, m)
	}
	_ = os.WriteFile(target, src, 0o644)
	if res.Killed+res.Survived > 0 {
		res.Score = float64(int(float64(res.Killed)/float64(res.Killed+res.Survived)*1000)) / 10
	}
	return res, nil
}

// testCommand runs the narrowest test set that still covers the file.
func testCommand(p detect.Project, relFile string) (string, []string) {
	switch p.Stack {
	case detect.Go:
		return "go", []string{"test", "-count=1", "./" + filepath.ToSlash(filepath.Dir(relFile))}
	case detect.Python:
		if p.TestCmd == "python -m pytest" {
			return "python3", []string{"-m", "pytest", "-q", "-x", "-p", "no:cacheprovider"}
		}
		return "python3", []string{"-m", "unittest"}
	case detect.Node:
		return "npm", []string{"test", "--silent"}
	case detect.Rust:
		return "cargo", []string{"test", "-q"}
	case detect.DotNet:
		return "dotnet", []string{"test", "-v", "q"}
	case detect.Java:
		return "sh", []string{"-c", "if [ -f mvnw ]; then ./mvnw -B -q test; elif [ -f pom.xml ]; then mvn -B -q test; elif [ -f gradlew ]; then ./gradlew test -q; else gradle test -q; fi"}
	}
	if p.TestCmd == "" {
		return "true", nil
	}
	return "sh", []string{"-c", p.TestCmd}
}

var compileRE = regexp.MustCompile(`(?i)\[build failed\]|build failed|syntaxerror|syntax error|error\[e\d+\]|compilation error|error cs\d+|cannot find symbol|parse error|does not compile|typecheck|compile error`)

func compileError(out string) bool { return compileRE.MatchString(out) }

// copyProject copies a project for mutation. Dependency folders are linked (read-only use);
// build output and VCS data are left out and rebuilt in the copy.
func copyProject(src, dst string) error {
	link := map[string]bool{"node_modules": true, "vendor": true, ".venv": true, "venv": true, "deps": true, "Pods": true}
	skip := map[string]bool{".git": true, "target": true, "build": true, "_build": true, "dist": true, "obj": true, "bin": true, "coverage": true, ".gradle": true, "out": true}
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(src, p)
		to := filepath.Join(dst, rel)
		if d.IsDir() {
			if p != src && skip[d.Name()] {
				return filepath.SkipDir
			}
			if p != src && link[d.Name()] {
				if err := os.Symlink(p, to); err != nil {
					return err
				}
				return filepath.SkipDir
			}
			return os.MkdirAll(to, 0o755)
		}
		if d.Type()&fs.ModeSymlink != 0 {
			target, err := os.Readlink(p)
			if err != nil {
				return nil
			}
			return os.Symlink(target, to)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		info, _ := d.Info()
		mode := fs.FileMode(0o644)
		if info != nil {
			mode = info.Mode().Perm()
		}
		return os.WriteFile(to, data, mode)
	})
}

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}
