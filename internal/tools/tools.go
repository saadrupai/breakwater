// Package tools exposes Breakwater as MCP tools.
package tools

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/saadrupai/breakwater/internal/inventory"
	"github.com/saadrupai/breakwater/internal/mcp"
	"github.com/saadrupai/breakwater/internal/risk"
	"github.com/saadrupai/breakwater/internal/run"
	"github.com/saadrupai/breakwater/internal/scan"
)

// Config binds the tools to a workspace.
type Config struct {
	Root   string
	Churn  risk.ChurnFunc
	Runner run.Runner
	Now    func() time.Time
}

func obj(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func num(desc string) map[string]any { return map[string]any{"type": "integer", "description": desc} }
func strs(desc string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
}

func decode[T any](raw json.RawMessage) (T, error) {
	var v T
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		return v, fmt.Errorf("invalid arguments: %v", err)
	}
	return v, nil
}

const pathDesc = "Folder to scan, relative to the workspace root. Omit for the whole workspace."

// readOnly: scanning only reads files and git history.
var readOnly = mcp.Annotations{ReadOnlyHint: true, DestructiveHint: false, IdempotentHint: true, OpenWorldHint: false}

// All returns every Breakwater tool.
func All(c Config) []mcp.Tool {
	scanAt := func(path string, runIt bool, projects []string) (*scan.Result, error) {
		dir, err := scan.Within(c.Root, path)
		if err != nil {
			return nil, err
		}
		return scan.Do(scan.Options{Dir: dir, Run: runIt, Projects: projects, Churn: c.Churn, Runner: c.Runner, Now: c.Now})
	}
	ann := func(title string, a mcp.Annotations) mcp.Annotations { a.Title = title; return a }

	return []mcp.Tool{
		{
			Name:        "qa_scan",
			Description: "Read-only QA scan of the workspace (or a folder in it): every project with its stack and test framework, how much code has tests, measured line coverage from existing coverage reports (any language), findings (untested high-risk code, missing API or contract tests, no CI), the riskiest files with reasons, API specs, docker-compose environments and CI. Returns a Markdown report. Does not run any tests; use qa_run_tests for that.",
			InputSchema: obj(map[string]any{"path": str(pathDesc), "top": num("How many risky files to list (default 15, max 100).")}),
			Annotations: ann("QA scan", readOnly),
			Handler: func(raw json.RawMessage) (string, error) {
				a, err := decode[struct {
					Path string `json:"path"`
					Top  int    `json:"top"`
				}](raw)
				if err != nil {
					return "", err
				}
				res, err := scanAt(a.Path, false, nil)
				if err != nil {
					return "", err
				}
				return res.Report.Markdown(clamp(a.Top, 15, 100)), nil
			},
		},
		{
			Name:        "qa_projects",
			Description: "List the projects Breakwater found (Go modules, npm packages, Python, Java, PHP and Ruby projects) with stack, test frameworks, test command, source and test file counts and the share of code in tested files.",
			InputSchema: obj(map[string]any{"path": str(pathDesc)}),
			Annotations: ann("List projects", readOnly),
			Handler: func(raw json.RawMessage) (string, error) {
				a, err := decode[struct {
					Path string `json:"path"`
				}](raw)
				if err != nil {
					return "", err
				}
				res, err := scanAt(a.Path, false, nil)
				if err != nil {
					return "", err
				}
				if len(res.Report.Projects) == 0 {
					return "No projects found.", nil
				}
				var b strings.Builder
				for _, p := range res.Report.Projects {
					cmd := p.TestCmd
					if cmd == "" {
						cmd = "none"
					}
					fmt.Fprintf(&b, "- %s (`%s`, %s): frameworks %s · test command `%s` · %d source / %d test files · %.0f%% of lines in tested files\n",
						p.Name, p.Path, p.Stack, orNone(p.Frameworks), cmd, p.SourceFiles, p.TestFiles, p.TestedShare*100)
				}
				return strings.TrimRight(b.String(), "\n"), nil
			},
		},
		{
			Name:        "qa_risks",
			Description: "The riskiest source files, highest first, each with level, score and reasons (no tests, recent changes, size, money/auth/data/concurrency code). Filter by project and minimum level. Use this to decide what to test first.",
			InputSchema: obj(map[string]any{
				"path":    str(pathDesc),
				"project": str("Only this project (name or path)."),
				"level":   map[string]any{"type": "string", "enum": []string{"high", "medium", "low"}, "description": "Minimum level (default low: everything)."},
				"limit":   num("How many files (default 20, max 200)."),
			}),
			Annotations: ann("Risky files", readOnly),
			Handler: func(raw json.RawMessage) (string, error) {
				a, err := decode[struct {
					Path    string `json:"path"`
					Project string `json:"project"`
					Level   string `json:"level"`
					Limit   int    `json:"limit"`
				}](raw)
				if err != nil {
					return "", err
				}
				res, err := scanAt(a.Path, false, nil)
				if err != nil {
					return "", err
				}
				rank := map[string]int{risk.Low: 0, risk.Medium: 1, risk.High: 2}
				min := rank[a.Level]
				projects := projectPaths(res, a.Project)
				if a.Project != "" && len(projects) == 0 {
					return "", fmt.Errorf("no project named %q", a.Project)
				}
				var b strings.Builder
				n, limit := 0, clamp(a.Limit, 20, 200)
				for _, it := range res.Report.Risks {
					if rank[it.Level] < min || (len(projects) > 0 && !projects[it.Project]) {
						continue
					}
					if n == limit {
						break
					}
					n++
					fmt.Fprintf(&b, "%d. %s [%s, %.0f] %s\n", n, it.Path, it.Level, it.Score, strings.Join(it.Reasons, ", "))
				}
				if n == 0 {
					return "No files match.", nil
				}
				return strings.TrimRight(b.String(), "\n"), nil
			},
		},
		{
			Name:        "qa_untested",
			Description: "Source files with no test at all (no matching test file and no test imports them), per project, largest first. Go files whose package has tests are listed separately as package-level only.",
			InputSchema: obj(map[string]any{"path": str(pathDesc), "project": str("Only this project (name or path).")}),
			Annotations: ann("Untested files", readOnly),
			Handler: func(raw json.RawMessage) (string, error) {
				a, err := decode[struct {
					Path    string `json:"path"`
					Project string `json:"project"`
				}](raw)
				if err != nil {
					return "", err
				}
				res, err := scanAt(a.Path, false, nil)
				if err != nil {
					return "", err
				}
				var b strings.Builder
				matched := false
				for _, inv := range res.Inventories {
					if a.Project != "" && !scan.Selected(inv.Project, []string{a.Project}) {
						continue
					}
					matched = true
					var none, pkg []string
					for _, f := range sortedBySize(inv.Sources) {
						switch f.Tested {
						case inventory.None:
							none = append(none, fmt.Sprintf("  - %s (%d lines)", f.Path, f.Lines))
						case inventory.Package:
							pkg = append(pkg, fmt.Sprintf("  - %s (%d lines)", f.Path, f.Lines))
						}
					}
					if len(none)+len(pkg) == 0 {
						continue
					}
					fmt.Fprintf(&b, "%s:\n", inv.Project.Name)
					if len(none) > 0 {
						fmt.Fprintf(&b, " no tests (%d):\n%s\n", len(none), strings.Join(none, "\n"))
					}
					if len(pkg) > 0 {
						fmt.Fprintf(&b, " package-level tests only (%d):\n%s\n", len(pkg), strings.Join(pkg, "\n"))
					}
				}
				if a.Project != "" && !matched {
					return "", fmt.Errorf("no project named %q", a.Project)
				}
				if b.Len() == 0 {
					return "Every source file has a test.", nil
				}
				return strings.TrimRight(b.String(), "\n"), nil
			},
		},
		{
			Name:        "qa_run_tests",
			Description: "Run the test suites of the given projects (or all) and report pass/fail counts, failing tests and line coverage (Go, Python, Node out of the box; other languages through their coverage tools). This EXECUTES the projects' own test code, so only use it when the user wants tests run. It does not change files.",
			InputSchema: obj(map[string]any{"path": str(pathDesc), "projects": strs("Project names or paths. Omit to run every project.")}),
			Annotations: ann("Run tests", mcp.Annotations{ReadOnlyHint: false, DestructiveHint: false, IdempotentHint: false, OpenWorldHint: false}),
			Handler: func(raw json.RawMessage) (string, error) {
				a, err := decode[struct {
					Path     string   `json:"path"`
					Projects []string `json:"projects"`
				}](raw)
				if err != nil {
					return "", err
				}
				res, err := scanAt(a.Path, true, a.Projects)
				if err != nil {
					return "", err
				}
				var b strings.Builder
				for _, p := range res.Report.Projects {
					if p.Run == nil {
						continue
					}
					r := p.Run
					if !r.Ran {
						fmt.Fprintf(&b, "- %s: not run (%s)\n", p.Name, r.Detail)
						continue
					}
					fmt.Fprintf(&b, "- %s: %d passed, %d failed, %d skipped", p.Name, r.Passed, r.Failed, r.Skipped)
					if r.Coverage >= 0 {
						fmt.Fprintf(&b, ", %.1f%% coverage", r.Coverage)
					}
					fmt.Fprintf(&b, " (%s, %s, %s)\n", r.Command, r.Detail, r.Duration)
					for _, f := range firstN(r.Failures, 20) {
						fmt.Fprintf(&b, "    ✗ %s\n", f)
					}
				}
				if b.Len() == 0 {
					return "No projects with tests to run.", nil
				}
				return strings.TrimRight(b.String(), "\n"), nil
			},
		},
	}
}

func clamp(v, def, max int) int {
	if v <= 0 {
		return def
	}
	if v > max {
		return max
	}
	return v
}

func orNone(list []string) string {
	if len(list) == 0 {
		return "none found"
	}
	return strings.Join(list, ", ")
}

func projectPaths(res *scan.Result, filter string) map[string]bool {
	out := map[string]bool{}
	if filter == "" {
		return out
	}
	for _, p := range res.Workspace.Projects {
		if scan.Selected(p, []string{filter}) {
			out[p.Name] = true
		}
	}
	return out
}

func sortedBySize(files []inventory.File) []inventory.File {
	out := append([]inventory.File(nil), files...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].Lines > out[j-1].Lines; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func firstN(list []string, n int) []string {
	if len(list) > n {
		return append(append([]string{}, list[:n]...), fmt.Sprintf("… %d more", len(list)-n))
	}
	return list
}
