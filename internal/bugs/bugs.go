// Package bugs turns failures into reproducible bug reports: exact repro command, expected vs
// actual, evidence, the workspace files in the stack trace and the commits that last touched them.
package bugs

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/saadrupai/breakwater/internal/detect"
)

// Severity levels.
const (
	Critical = "critical" // crashes, server errors
	High     = "high"     // failing tests and user flows
	Medium   = "medium"   // contract mismatches, validation gaps
	Low      = "low"      // flaky behaviour
)

// Bug is one reproducible problem.
type Bug struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Severity string   `json:"severity"`
	Kind     string   `json:"kind"`   // test failure, e2e failure, api crash, api validation, api contract, broken page
	Status   string   `json:"status"` // reproducible, flaky, not confirmed
	Project  string   `json:"project"`
	Repro    string   `json:"repro"` // one command that shows the bug
	Expected string   `json:"expected"`
	Actual   string   `json:"actual"`
	Output   string   `json:"output,omitempty"`
	Evidence []string `json:"evidence,omitempty"`
	Files    []string `json:"files,omitempty"`    // file:line in the workspace, from the error
	Suspects []string `json:"suspects,omitempty"` // recent commits touching those files
	Env      string   `json:"env"`
	Created  string   `json:"created"`
}

// ReproCommand is the narrowest command that runs one failing test, per stack.
func ReproCommand(p detect.Project, name string) string {
	cd := ""
	if p.Path != "." && p.Path != "" {
		cd = "cd " + p.Path + " && "
	}
	q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	switch p.Stack {
	case detect.Go:
		// name is "import/path.TestName"
		if i := strings.LastIndex(name, "."); i > 0 {
			return cd + fmt.Sprintf("go test -count=1 -run %s %s", q("^"+name[i+1:]+"$"), name[:i])
		}
	case detect.Python:
		// junit classname.name, e.g. tests.test_tax.test_bad
		if i := strings.LastIndex(name, "."); i > 0 {
			mod := name[:i]
			fn := name[i+1:]
			if strings.Contains(mod, ".") {
				parts := strings.Split(mod, ".")
				// tests.test_tax.TestTax -> class inside module
				if last := parts[len(parts)-1]; len(last) > 0 && last[0] >= 'A' && last[0] <= 'Z' {
					return cd + fmt.Sprintf("python -m pytest %s", q(strings.Join(parts[:len(parts)-1], "/")+".py::"+last+"::"+fn))
				}
			}
			return cd + fmt.Sprintf("python -m pytest %s", q(strings.ReplaceAll(mod, ".", "/")+".py::"+fn))
		}
	case detect.Node:
		return cd + fmt.Sprintf("npm test -- -t %s", q(name))
	case detect.Java:
		if i := strings.LastIndex(name, "."); i > 0 {
			class := name[:i]
			return cd + fmt.Sprintf("mvn -q test -Dtest=%s", q(class[strings.LastIndex(class, ".")+1:]+"#"+name[i+1:]))
		}
	case detect.DotNet:
		return cd + fmt.Sprintf("dotnet test --filter %s", q("FullyQualifiedName~"+name))
	case detect.Rust:
		return cd + fmt.Sprintf("cargo test %s", q(name))
	case detect.Ruby:
		return cd + fmt.Sprintf("bundle exec rspec -e %s", q(name))
	case detect.PHP:
		return cd + fmt.Sprintf("vendor/bin/phpunit --filter %s", q(name))
	case detect.Elixir:
		return cd + "mix test --failed"
	case detect.Dart:
		return cd + fmt.Sprintf("dart test --name %s", q(name))
	case detect.Swift:
		return cd + fmt.Sprintf("swift test --filter %s", q(name))
	}
	if p.TestCmd != "" {
		return cd + p.TestCmd
	}
	return cd + "(run the project's tests)"
}

// PlaywrightRepro runs one Playwright test by title.
func PlaywrightRepro(p detect.Project, title, baseURL string) string {
	cd := ""
	if p.Path != "." && p.Path != "" {
		cd = "cd " + p.Path + " && "
	}
	t := title
	if i := strings.Index(t, " ("); i > 0 { // drop "(file:line)"
		t = t[:i]
	}
	if i := strings.LastIndex(t, " › "); i >= 0 {
		t = t[i+len(" › "):]
	}
	env := ""
	if baseURL != "" {
		env = "BASE_URL=" + baseURL + " "
	}
	return cd + env + "npx playwright test -g '" + strings.ReplaceAll(t, "'", `'\''`) + "' --trace on"
}

// Curl reproduces an HTTP request (credentials are never included).
func Curl(method, url string, body any, needsAuth bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "curl -i -X %s '%s'", method, url)
	if needsAuth {
		b.WriteString(" -H 'Authorization: <your local test token>'")
	}
	if body != nil && method != "GET" && method != "HEAD" {
		data, _ := json.Marshal(body)
		fmt.Fprintf(&b, " -H 'Content-Type: application/json' -d '%s'", strings.ReplaceAll(string(data), "'", `'\''`))
	}
	return b.String()
}

var fileLineRE = regexp.MustCompile(`([A-Za-z0-9_./\\-]+\.(?:go|py|js|jsx|ts|tsx|mjs|cjs|java|kt|cs|fs|rs|rb|php|scala|swift|c|cc|cpp|h|hpp|ex|exs|dart|vue|svelte))(?::|\", line |\(|, line )(\d+)`)

// FilesFromOutput finds workspace files (with line numbers) mentioned in an error or stack trace.
func FilesFromOutput(root, projectDir, out string) []string {
	seen := map[string]bool{}
	var files []string
	for _, m := range fileLineRE.FindAllStringSubmatch(out, -1) {
		p := filepath.ToSlash(m[1])
		var rel string
		for _, cand := range []string{p, filepath.ToSlash(filepath.Join(projectDir, p))} {
			abs := cand
			if !filepath.IsAbs(abs) {
				abs = filepath.Join(root, filepath.FromSlash(cand))
			}
			if st, err := os.Stat(abs); err == nil && !st.IsDir() {
				if r, err := filepath.Rel(root, abs); err == nil && !strings.HasPrefix(r, "..") {
					rel = filepath.ToSlash(r)
					break
				}
			}
		}
		if rel == "" && !strings.Contains(p, "/") {
			rel = uniqueByName(root, projectDir, p) // Go prints "cart_test.go:12" without a folder
		}
		if rel == "" || strings.Contains(rel, "node_modules/") {
			continue
		}
		key := rel + ":" + m[2]
		if !seen[key] {
			seen[key] = true
			files = append(files, key)
		}
		if len(files) == 8 {
			break
		}
	}
	return files
}

// uniqueByName finds the only file called name inside the project; "" if none or several.
func uniqueByName(root, projectDir, name string) string {
	found := ""
	count := 0
	_ = filepath.WalkDir(filepath.Join(root, filepath.FromSlash(projectDir)), func(p string, d os.DirEntry, err error) error {
		if err != nil || count > 1 {
			return filepath.SkipDir
		}
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == "vendor" || d.Name() == ".git") {
			return filepath.SkipDir
		}
		if !d.IsDir() && d.Name() == name {
			count++
			if r, err := filepath.Rel(root, p); err == nil {
				found = filepath.ToSlash(r)
			}
		}
		return nil
	})
	if count == 1 {
		return found
	}
	return ""
}

func git(dir string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// Suspects lists the last commits that touched the files in the error.
func Suspects(root string, files []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range files {
		path := f
		if i := strings.LastIndex(path, ":"); i > 0 {
			path = path[:i]
		}
		log := git(root, "log", "-n", "2", "--date=short", "--format=%h %ad %an: %s", "--", path)
		for _, l := range strings.Split(log, "\n") {
			if l != "" && !seen[l] {
				seen[l] = true
				out = append(out, l+" ("+path+")")
			}
		}
		if len(out) >= 5 {
			break
		}
	}
	return out
}

// Environment describes where the bug was reproduced.
func Environment(root string) string {
	parts := []string{runtime.GOOS + "/" + runtime.GOARCH}
	if c := git(root, "rev-parse", "--short", "HEAD"); c != "" {
		branch := git(root, "branch", "--show-current")
		dirty := ""
		if git(root, "status", "--porcelain") != "" {
			dirty = ", with uncommitted changes"
		}
		parts = append(parts, fmt.Sprintf("commit %s on %s%s", c, orDash(branch), dirty))
	}
	return strings.Join(parts, " · ")
}

func orDash(s string) string {
	if s == "" {
		return "a detached HEAD"
	}
	return s
}

// Markdown renders one report.
func Markdown(b Bug) string {
	var s strings.Builder
	fmt.Fprintf(&s, "# %s\n\n", b.Title)
	fmt.Fprintf(&s, "| | |\n|---|---|\n| Severity | %s |\n| Kind | %s |\n| Status | %s |\n| Project | %s |\n| Found | %s |\n| Environment | %s |\n\n", b.Severity, b.Kind, b.Status, b.Project, b.Created, b.Env)
	fmt.Fprintf(&s, "## Reproduce\n\n```\n%s\n```\n\n", b.Repro)
	fmt.Fprintf(&s, "## Expected\n\n%s\n\n## Actual\n\n%s\n\n", b.Expected, b.Actual)
	if b.Output != "" {
		fmt.Fprintf(&s, "## Output\n\n```\n%s\n```\n\n", b.Output)
	}
	if len(b.Evidence) > 0 {
		s.WriteString("## Evidence\n\n")
		for _, e := range b.Evidence {
			fmt.Fprintf(&s, "- %s\n", e)
		}
		s.WriteString("\n")
	}
	if len(b.Files) > 0 {
		s.WriteString("## Where\n\n")
		for _, f := range b.Files {
			fmt.Fprintf(&s, "- `%s`\n", f)
		}
		s.WriteString("\n")
	}
	if len(b.Suspects) > 0 {
		s.WriteString("## Recent changes to those files\n\n")
		for _, c := range b.Suspects {
			fmt.Fprintf(&s, "- %s\n", c)
		}
		s.WriteString("\n")
	}
	return s.String()
}

var slugRE = regexp.MustCompile(`[^a-z0-9]+`)

// Save writes each report to .breakwater/bugs/ and returns the workspace-relative paths.
func Save(root string, list []Bug) ([]string, error) {
	dir := filepath.Join(root, ".breakwater", "bugs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	var paths []string
	for i := range list {
		slug := strings.Trim(slugRE.ReplaceAllString(strings.ToLower(list[i].Title), "-"), "-")
		if len(slug) > 60 {
			slug = slug[:60]
		}
		name := UniqueName(dir, fmt.Sprintf("%s-%s", time.Now().Format("20060102-150405"), slug), ".md")
		if list[i].ID == "" {
			list[i].ID = strings.TrimSuffix(name, ".md")
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(Markdown(list[i])), 0o644); err != nil {
			return paths, err
		}
		paths = append(paths, ".breakwater/bugs/"+name)
	}
	return paths, nil
}

// UniqueName returns base+ext, or base-2+ext, base-3+ext… so nothing is overwritten.
func UniqueName(dir, base, ext string) string {
	name := base + ext
	for n := 2; ; n++ {
		if _, err := os.Stat(filepath.Join(dir, name)); os.IsNotExist(err) {
			return name
		}
		name = fmt.Sprintf("%s-%d%s", base, n, ext)
	}
}

// Sort orders bugs by severity, then confirmed before flaky.
func Sort(list []Bug) {
	rank := map[string]int{Critical: 0, High: 1, Medium: 2, Low: 3}
	sort.SliceStable(list, func(i, j int) bool {
		if rank[list[i].Severity] != rank[list[j].Severity] {
			return rank[list[i].Severity] < rank[list[j].Severity]
		}
		return list[i].Status == "reproducible" && list[j].Status != "reproducible"
	})
}
