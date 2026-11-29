// Package tools exposes Breakwater as MCP tools.
package tools

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/saadrupai/breakwater/internal/apispec"
	"github.com/saadrupai/breakwater/internal/apitest"
	"github.com/saadrupai/breakwater/internal/env"
	"github.com/saadrupai/breakwater/internal/inventory"
	"github.com/saadrupai/breakwater/internal/license"
	"github.com/saadrupai/breakwater/internal/mcp"
	"github.com/saadrupai/breakwater/internal/mutate"
	"github.com/saadrupai/breakwater/internal/risk"
	"github.com/saadrupai/breakwater/internal/run"
	"github.com/saadrupai/breakwater/internal/scan"
	"github.com/saadrupai/breakwater/internal/state"
)

// Config binds the tools to a workspace.
type Config struct {
	Root    string
	Churn   risk.ChurnFunc
	Runner  run.Runner
	Now     func() time.Time
	License func() license.Status // nil means no license (free plan)
	Env     *env.Manager          // nil disables qa_env
}

// pro returns an error unless a valid Pro or Team license is installed.
func (c Config) pro(feature string) error {
	s := license.Status{Plan: license.Free}
	if c.License != nil {
		s = c.License()
	}
	if s.Pro() {
		return nil
	}
	return license.ErrPro(feature, s)
}

// upsell is one line pointing a free user at the Pro feature that solves what they just saw.
func (c Config) upsell(line string) string {
	s := license.Status{Plan: license.Free}
	if c.License != nil {
		s = c.License()
	}
	return license.Upsell(s, line)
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

	tools := []mcp.Tool{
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
				out := res.Report.Markdown(clamp(a.Top, 15, 100))
				for _, it := range res.Report.Risks {
					if it.Level == risk.High && (it.Tested == inventory.None || (it.Coverage != nil && *it.Coverage == 0)) {
						out += c.upsell(fmt.Sprintf("`/qa-tests %s` writes tests for your riskiest untested file and proves they catch bugs", it.Path))
						break
					}
				}
				return out, nil
			},
		},
		{
			Name:        "qa_projects",
			Description: "List the projects Breakwater found (Go, Node, Python, Java/Kotlin, .NET, Rust, PHP, Ruby, Scala, Swift, C/C++, Elixir, Dart) with stack, test frameworks, test command, source and test file counts and the share of code in tested files.",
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
				return strings.TrimRight(b.String(), "\n") + c.upsell("`/qa-tests <file>` writes the missing tests, each approved by you and proven by mutation testing"), nil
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
		{
			Name:        "qa_test_plan",
			Description: "(Pro) Everything needed to write good tests for one source file: its project, stack, test framework and command, measured line coverage with the exact lines no test runs (with their code), the functions in the file, existing tests to follow for style, where a new test file should go, and why the file is risky. Read-only unless run is true (then the project's tests run first to get fresh coverage).",
			InputSchema: obj(map[string]any{
				"file": str("Source file, relative to the workspace root."),
				"run":  map[string]any{"type": "boolean", "description": "Run the project's tests first for fresh coverage (executes project code). Default false: use the newest existing coverage report."},
			}, "file"),
			Annotations: ann("Test plan for a file", mcp.Annotations{ReadOnlyHint: false, DestructiveHint: false, IdempotentHint: true, OpenWorldHint: false}),
			Handler: func(raw json.RawMessage) (string, error) {
				a, err := decode[struct {
					File string `json:"file"`
					Run  bool   `json:"run"`
				}](raw)
				if err != nil {
					return "", err
				}
				if err := c.pro("qa_test_plan"); err != nil {
					return "", err
				}
				res, inv, f, err := locate(c, a.File, a.Run)
				if err != nil {
					return "", err
				}
				return testPlan(c.Root, res, inv, f), nil
			},
		},
		{
			Name:        "qa_mutate",
			Description: "(Pro) Mutation testing for one source file, in any language: plants one small bug at a time (== to !=, < to <=, + to -, && to ||, true to false) in a temporary copy of the project, runs the tests, and lists the bugs the tests did NOT catch, with line and code, so you know exactly which test to add. Never changes the user's files, but it executes the project's tests many times. Mutates only lines tests execute when coverage is known.",
			InputSchema: obj(map[string]any{
				"file":  str("Source file, relative to the workspace root."),
				"limit": num("Maximum mutants to try (default 25, max 200). Spread evenly across the file."),
			}, "file"),
			Annotations: ann("Mutation test a file", mcp.Annotations{ReadOnlyHint: false, DestructiveHint: false, IdempotentHint: false, OpenWorldHint: false}),
			Handler: func(raw json.RawMessage) (string, error) {
				a, err := decode[struct {
					File  string `json:"file"`
					Limit int    `json:"limit"`
				}](raw)
				if err != nil {
					return "", err
				}
				if err := c.pro("qa_mutate"); err != nil {
					return "", err
				}
				// run the tests first: fresh coverage says which lines the tests execute
				_, inv, f, err := locate(c, a.File, true)
				if err != nil {
					return "", err
				}
				lines := map[int]bool{}
				for _, n := range f.Hit {
					lines[n] = true
				}
				r, err := mutate.Run(mutate.Options{Root: c.Root, Project: inv.Project, File: f.Path, Lines: lines, Limit: clamp(a.Limit, 25, 200), Exec: c.Runner.Exec, TempDir: c.Runner.TempDir})
				if err != nil {
					return "", err
				}
				return mutationText(r, len(lines) > 0, len(f.Missed)), nil
			},
		},
	}
	tools = append(append(tools, apiTools(c)...), flowTools(c)...)
	tools = append(tools, phase5Tools(c)...)
	return append(tools, pactTools(c)...)
}

// apiTools are the phase 3 tools: API coverage, probing a running server, throwaway environments.
func apiTools(c Config) []mcp.Tool {
	ann := func(title string, a mcp.Annotations) mcp.Annotations { a.Title = title; return a }
	return []mcp.Tool{
		{
			Name:        "qa_api",
			Description: "API coverage from the workspace's contracts (OpenAPI 3, Swagger 2, gRPC .proto): which endpoints or RPCs some test calls and which none do. With cases=true, also lists the test cases Breakwater would send for a spec (valid request, missing required fields, wrong types, out-of-range values, bad enums, unknown ids, no credentials) with the status each should get. Read-only.",
			InputSchema: obj(map[string]any{
				"spec":      str("Contract file relative to the workspace. Omit to cover every contract."),
				"cases":     map[string]any{"type": "boolean", "description": "Also list generated test cases (needs spec when there are several)."},
				"operation": str("Only cases for this operation, e.g. \"POST /orders\"."),
			}),
			Annotations: ann("API coverage", readOnly),
			Handler: func(raw json.RawMessage) (string, error) {
				a, err := decode[struct {
					Spec      string `json:"spec"`
					Cases     bool   `json:"cases"`
					Operation string `json:"operation"`
				}](raw)
				if err != nil {
					return "", err
				}
				res, err := scan.Do(scan.Options{Dir: c.Root, Now: c.Now})
				if err != nil {
					return "", err
				}
				specs, err := pickSpecs(c.Root, res, a.Spec)
				if err != nil {
					return "", err
				}
				var b strings.Builder
				for _, s := range specs {
					cov := apitest.Measure(c.Root, s, scan.AllTestFiles(res.Inventories))
					fmt.Fprintf(&b, "## %s (%s): %d of %d operations tested (%.0f%%)\n", s.File, s.Format, cov.Tested, cov.Total, cov.Percent)
					for _, u := range apitest.UntestedFirst(cov.Uses) {
						mark := "✗ untested"
						if u.Tested {
							mark = "✓ " + strings.Join(firstN(u.Where, 2), ", ")
						}
						fmt.Fprintf(&b, "- %s %s\n", opLabel(u.Op), mark)
					}
					if a.Cases {
						cases := apitest.Generate(s, apitest.Options{})
						fmt.Fprintf(&b, "\nGenerated cases:\n")
						n := 0
						for _, cs := range cases {
							if a.Operation != "" && !strings.EqualFold(cs.Op, a.Operation) {
								continue
							}
							n++
							line := fmt.Sprintf("- %s · %s (%s) → expect %s", cs.Op, cs.Kind, cs.Detail, cs.Expect)
							if cs.Body != nil {
								body, _ := json.Marshal(cs.Body)
								line += " · body " + string(body)
							}
							if cs.Skip != "" {
								line += " · skipped: " + cs.Skip
							}
							b.WriteString(line + "\n")
						}
						if n == 0 {
							b.WriteString("(no cases: gRPC contracts and unknown operations have none)\n")
						}
					}
					b.WriteString("\n")
				}
				out := strings.TrimRight(b.String(), "\n")
				if strings.Contains(out, "✗ untested") {
					out += c.upsell("`/qa-api` tests these endpoints against your running server (crashes, validation gaps, contract mismatches)")
				}
				return out, nil
			},
		},
		{
			Name:        "qa_api_probe",
			Description: "(Pro) Test a RUNNING local server against its OpenAPI/Swagger contract: sends the generated cases and reports wrong status codes, server errors (5xx) and responses that don't match the schema. Only local addresses (localhost, 127.0.0.1, ::1) are allowed. By default only requests that can't change data are sent; allow_writes also sends POST happy paths (use a throwaway environment from qa_env). PUT/PATCH/DELETE are only sent with invalid input or unknown ids.",
			InputSchema: obj(map[string]any{
				"spec":         str("Contract file relative to the workspace. Optional when there is only one."),
				"base_url":     str("Where the server listens, e.g. http://localhost:8080 (include any path prefix the contract's paths don't have)."),
				"allow_writes": map[string]any{"type": "boolean", "description": "Also send requests that create data (POST happy paths). Default false."},
				"ids":          map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}, "description": "Known values for path parameters so happy paths can run, e.g. {\"id\": \"42\"}."},
				"auth":         str("Authorization header for authenticated requests, e.g. \"Bearer <token for the local app>\". Never shown in output."),
				"operation":    str("Only this operation, e.g. \"POST /orders\"."),
			}, "base_url"),
			Annotations: ann("Probe a local API", mcp.Annotations{ReadOnlyHint: false, DestructiveHint: false, IdempotentHint: false, OpenWorldHint: false}),
			Handler: func(raw json.RawMessage) (string, error) {
				a, err := decode[struct {
					Spec        string            `json:"spec"`
					BaseURL     string            `json:"base_url"`
					AllowWrites bool              `json:"allow_writes"`
					IDs         map[string]string `json:"ids"`
					Auth        string            `json:"auth"`
					Operation   string            `json:"operation"`
				}](raw)
				if err != nil {
					return "", err
				}
				if err := c.pro("qa_api_probe"); err != nil {
					return "", err
				}
				if _, err := apitest.LocalOnly(a.BaseURL); err != nil {
					return "", err
				}
				res, err := scan.Do(scan.Options{Dir: c.Root, Now: c.Now})
				if err != nil {
					return "", err
				}
				specs, err := pickSpecs(c.Root, res, a.Spec)
				if err != nil {
					return "", err
				}
				if len(specs) != 1 {
					return "", fmt.Errorf("several contracts found; pass spec (one of: %s)", strings.Join(res.Workspace.Specs, ", "))
				}
				s := specs[0]
				var cases []apitest.Case
				for _, cs := range apitest.Generate(s, apitest.Options{IDs: a.IDs}) {
					if a.Operation == "" || strings.EqualFold(cs.Op, a.Operation) {
						cases = append(cases, cs)
					}
				}
				if len(cases) == 0 {
					return "", fmt.Errorf("no HTTP cases for %s", s.File)
				}
				results, err := apitest.Probe(s, cases, apitest.ProbeOptions{BaseURL: a.BaseURL, AllowWrites: a.AllowWrites, Auth: a.Auth})
				if err != nil {
					return "", err
				}
				return probeText(s, a.BaseURL, results), nil
			},
		},
		{
			Name:        "qa_env",
			Description: "(Pro) Throwaway environments: action=up starts the project's docker-compose file under a unique name (breakwater-xxxxxxxx) and returns each service's local URL; action=down removes that environment with its volumes. Only environments Breakwater created can be removed, so the user's own containers are never touched. Pulls images if needed.",
			InputSchema: obj(map[string]any{
				"action":  map[string]any{"type": "string", "enum": []string{"up", "down"}},
				"compose": str("Compose file relative to the workspace. Optional when there is only one."),
				"name":    str("For down: the environment name returned by up."),
			}, "action"),
			Annotations: ann("Throwaway environment", mcp.Annotations{ReadOnlyHint: false, DestructiveHint: false, IdempotentHint: false, OpenWorldHint: true}),
			Handler: func(raw json.RawMessage) (string, error) {
				a, err := decode[struct {
					Action  string `json:"action"`
					Compose string `json:"compose"`
					Name    string `json:"name"`
				}](raw)
				if err != nil {
					return "", err
				}
				if err := c.pro("qa_env"); err != nil {
					return "", err
				}
				if c.Env == nil {
					return "", fmt.Errorf("environments are not available in this setup")
				}
				file, err := pickCompose(c, a.Compose)
				if err != nil {
					return "", err
				}
				switch a.Action {
				case "up":
					e, err := c.Env.Up(file)
					if err != nil {
						return "", err
					}
					var b strings.Builder
					fmt.Fprintf(&b, "Environment %s is up (services: %s).\n", e.Name, strings.Join(e.Services, ", "))
					for _, ep := range e.Endpoints {
						state := ""
						if !ep.Ready && !strings.Contains(ep.URL, ":5432") {
							state = " (not answering HTTP yet)"
						}
						fmt.Fprintf(&b, "- %s (port %d) → %s%s\n", ep.Service, ep.Target, ep.URL, state)
					}
					if len(e.Endpoints) == 0 {
						b.WriteString("No ports are published; add a \"ports\" entry for the API service to probe it.\n")
					}
					fmt.Fprintf(&b, "Remove it when done: qa_env action=down name=%s", e.Name)
					return b.String(), nil
				case "down":
					if err := c.Env.Down(file, a.Name); err != nil {
						return "", err
					}
					return "Removed " + a.Name + " (containers, networks and volumes).", nil
				}
				return "", fmt.Errorf("action must be up or down")
			},
		},
	}
}

func pickSpecs(root string, res *scan.Result, want string) ([]*apispec.Spec, error) {
	files := res.Workspace.Specs
	if want != "" {
		rel := filepath.ToSlash(filepath.Clean(filepath.FromSlash(want)))
		if _, err := scan.Within(root, rel); err != nil {
			return nil, err
		}
		files = []string{rel}
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no API contracts (OpenAPI, Swagger or .proto) found in the workspace")
	}
	specs, errs := apispec.LoadAll(root, files)
	if len(specs) == 0 {
		return nil, fmt.Errorf("could not read the contract: %s", strings.Join(errs, "; "))
	}
	return specs, nil
}

func pickCompose(c Config, want string) (string, error) {
	res, err := scan.Do(scan.Options{Dir: c.Root, Now: c.Now})
	if err != nil {
		return "", err
	}
	files := res.Workspace.Compose
	if want == "" {
		if cfg, ok := state.LoadConfig(c.Root); ok && cfg.Compose != "" {
			want = cfg.Compose // the team's choice in .breakwater/config.json
		}
	}
	if want != "" {
		rel := filepath.ToSlash(filepath.Clean(filepath.FromSlash(want)))
		p, err := scan.Within(c.Root, rel)
		if err != nil {
			return "", err
		}
		return p, nil
	}
	switch len(files) {
	case 0:
		return "", fmt.Errorf("no docker-compose file found in the workspace")
	case 1:
		return filepath.Join(c.Root, filepath.FromSlash(files[0])), nil
	}
	return "", fmt.Errorf("several compose files; pass compose (one of: %s)", strings.Join(files, ", "))
}

func opLabel(op apispec.Operation) string {
	if op.Kind == "grpc" {
		return op.Path
	}
	return op.Method + " " + op.Path
}

func probeText(s *apispec.Spec, base string, results []apitest.Result) string {
	count := map[string]int{}
	for _, r := range results {
		count[r.Outcome]++
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Probed %s against %s: %d passed, %d failed, %d server errors, %d skipped", s.File, base, count["pass"], count["fail"], count["server-error"], count["skipped"])
	if count["error"] > 0 {
		fmt.Fprintf(&b, ", %d not answered", count["error"])
	}
	b.WriteString("\n")
	for _, outcome := range []string{"server-error", "fail", "error"} {
		for _, r := range results {
			if r.Outcome != outcome {
				continue
			}
			label := map[string]string{"server-error": "SERVER ERROR", "fail": "FAIL", "error": "NO ANSWER"}[outcome]
			fmt.Fprintf(&b, "- %s %s · %s (%s): %s\n", label, r.Case.Op, r.Case.Kind, r.Case.Detail, r.Problem)
		}
	}
	skips := map[string]int{}
	for _, r := range results {
		if r.Outcome == "skipped" {
			skips[r.Problem]++
		}
	}
	for why, n := range skips {
		fmt.Fprintf(&b, "- skipped %d: %s\n", n, why)
	}
	if count["fail"]+count["server-error"] > 0 {
		b.WriteString("\nEach failure is a request the contract says should be handled differently. Turn the important ones into regression tests in the project's own framework (show each test file for approval before writing it).\n")
	}
	return b.String()
}

// locate scans the workspace (optionally running the file's project tests) and finds the file.
func locate(c Config, file string, runTests bool) (*scan.Result, inventory.Inventory, inventory.File, error) {
	rel := filepath.ToSlash(filepath.Clean(filepath.FromSlash(file)))
	if _, err := scan.Within(c.Root, rel); err != nil {
		return nil, inventory.Inventory{}, inventory.File{}, err
	}
	res, err := scan.Do(scan.Options{Dir: c.Root, Churn: c.Churn, Now: c.Now})
	if err != nil {
		return nil, inventory.Inventory{}, inventory.File{}, err
	}
	find := func(res *scan.Result) (inventory.Inventory, inventory.File, bool) {
		for _, inv := range res.Inventories {
			for _, f := range inv.Sources {
				if f.Path == rel {
					return inv, f, true
				}
			}
		}
		return inventory.Inventory{}, inventory.File{}, false
	}
	inv, f, ok := find(res)
	if !ok {
		return nil, inventory.Inventory{}, inventory.File{}, fmt.Errorf("%s is not a source file Breakwater tracks (test files, generated code and ignored folders are excluded)", rel)
	}
	if runTests {
		res, err = scan.Do(scan.Options{Dir: c.Root, Run: true, Projects: []string{inv.Project.Path}, Churn: c.Churn, Runner: c.Runner, Now: c.Now})
		if err != nil {
			return nil, inventory.Inventory{}, inventory.File{}, err
		}
		inv, f, _ = find(res)
	}
	return res, inv, f, nil
}

var funcRE = regexp.MustCompile(`^\s*(?:export\s+)?(?:default\s+)?(?:pub(?:\([a-z]+\))?\s+)?(?:public\s+|private\s+|protected\s+|internal\s+)?(?:static\s+|async\s+|override\s+|virtual\s+|final\s+)*(?:func|def|fn|function|defp?|fun)\s+[\w(*.]|^\s*(?:public|private|protected|internal)\s+[\w<>\[\],\s]+\s+\w+\s*\(|^\s*(?:export\s+)?(?:const|let)\s+\w+\s*=\s*(?:async\s*)?\(`)

func testPlan(root string, res *scan.Result, inv inventory.Inventory, f inventory.File) string {
	var b strings.Builder
	p := inv.Project
	fmt.Fprintf(&b, "# Test plan: %s\n\nProject %s (%s) · frameworks %s · test command `%s`\n", f.Path, p.Name, p.Stack, orNone(p.Frameworks), orDash(p.TestCmd))
	src, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(f.Path)))
	lines := strings.Split(string(src), "\n")

	b.WriteString("\n## Coverage\n")
	switch {
	case f.Coverage == nil:
		b.WriteString("No coverage data for this file. Run qa_test_plan with run=true (or qa_run_tests) to measure it.\n")
	default:
		fmt.Fprintf(&b, "%.1f%% of lines run in tests (%d run, %d never run).\n", *f.Coverage, len(f.Hit), len(f.Missed))
		if len(f.Missed) > 0 {
			b.WriteString("\nLines no test runs:\n```\n")
			for i, n := range f.Missed {
				if i == 60 {
					fmt.Fprintf(&b, "… %d more\n", len(f.Missed)-60)
					break
				}
				if n >= 1 && n <= len(lines) {
					fmt.Fprintf(&b, "%4d  %s\n", n, strings.TrimRight(lines[n-1], " \t\r"))
				}
			}
			b.WriteString("```\n")
		}
	}

	var fns []string
	for i, l := range lines {
		if funcRE.MatchString(l) {
			fns = append(fns, fmt.Sprintf("%4d  %s", i+1, strings.TrimSpace(l)))
		}
	}
	if len(fns) > 0 {
		b.WriteString("\n## Functions\n```\n" + strings.Join(firstN(fns, 80), "\n") + "\n```\n")
	}

	b.WriteString("\n## Tests\n")
	if existing := inventory.TestsFor(inv, f.Path); len(existing) > 0 {
		b.WriteString("Existing tests to extend or copy the style of:\n")
		for _, t := range existing {
			fmt.Fprintf(&b, "- %s\n", t)
		}
	} else {
		b.WriteString("No test file for this source yet.")
		if len(inv.TestFiles) > 0 {
			fmt.Fprintf(&b, " Follow the style of %s.", inv.TestFiles[0])
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "Suggested place for new tests: %s\n", inventory.SuggestTestPath(p, f.Path))

	for _, it := range res.Report.Risks {
		if it.Path == f.Path {
			fmt.Fprintf(&b, "\n## Why it matters\nRisk %s (score %.0f): %s\n", it.Level, it.Score, strings.Join(it.Reasons, ", "))
			break
		}
	}
	b.WriteString("\n## Next\n1. Write tests for the uncovered lines and the risky behaviour (boundaries, errors, empty input), in the project's framework.\n2. Show each test file to the user and write it only after they approve.\n3. Run qa_run_tests, then qa_mutate on this file; add tests for every surviving mutant.\n")
	return b.String()
}

func mutationText(r *mutate.Result, coveredOnly bool, unrun int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Mutation score for %s: %.1f%% (%d caught, %d missed", r.File, r.Score, r.Killed, r.Survived)
	if r.Invalid > 0 {
		fmt.Fprintf(&b, ", %d didn't compile and were ignored", r.Invalid)
	}
	fmt.Fprintf(&b, ") · tests: `%s` (baseline %s)\n", r.Command, r.Baseline)
	if coveredOnly {
		b.WriteString("Only lines that tests execute were mutated.")
		if unrun > 0 {
			fmt.Fprintf(&b, " %d lines are never run by any test, so no bug there could be caught: write tests for them first (qa_test_plan lists them).", unrun)
		}
		b.WriteString("\n")
	}
	if r.Skipped > 0 {
		fmt.Fprintf(&b, "%d more candidates were not tried (raise limit to test them).\n", r.Skipped)
	}
	if r.Note != "" {
		b.WriteString(r.Note + "\n")
	}
	if r.Survived > 0 {
		b.WriteString("\nBugs the tests did not catch. Add a test that fails for each:\n")
		for _, m := range r.Mutants {
			if m.Status == "survived" {
				fmt.Fprintf(&b, "- line %d: `%s` → `%s` in `%s`\n", m.Line, m.From, m.To, m.Code)
			}
		}
		b.WriteString("\nSome survivors can be equivalent (the change doesn't alter behaviour, e.g. a > b vs a >= b where equal values give the same result); say so instead of forcing a test.\n")
	} else if r.Killed > 0 {
		b.WriteString("\nEvery planted bug on tested lines was caught.\n")
	}
	return b.String()
}

func orDash(s string) string {
	if s == "" {
		return "none"
	}
	return s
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
