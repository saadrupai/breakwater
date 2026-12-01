// Package report turns a scan into a QA report: a JSON document and a Markdown page.
package report

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/saadrupai/breakwater/internal/detect"
	"github.com/saadrupai/breakwater/internal/inventory"
	"github.com/saadrupai/breakwater/internal/risk"
	"github.com/saadrupai/breakwater/internal/run"
)

// APICoverage says how many operations in one contract the tests call.
type APICoverage struct {
	Spec     string   `json:"spec"`
	Tested   int      `json:"tested"`
	Total    int      `json:"total"`
	Percent  float64  `json:"percent"`
	Untested []string `json:"untested,omitempty"` // "POST /orders" or "pkg.Service/Method"
	Error    string   `json:"error,omitempty"`
}

// ProjectSummary is one row of the overview.
type ProjectSummary struct {
	detect.Project
	SourceFiles int         `json:"source_files"`
	SourceLines int         `json:"source_lines"`
	TestFiles   int         `json:"test_files"`
	Untested    int         `json:"untested_files"`
	TestedShare float64     `json:"tested_share"` // share of source lines in files that have tests
	APITests    bool        `json:"api_tests"`    // tests that exercise HTTP/RPC endpoints were found
	Run         *run.Result `json:"run,omitempty"`
	Coverage    *Coverage   `json:"coverage,omitempty"`
}

// Coverage is a project's measured line coverage.
type Coverage struct {
	Percent float64 `json:"percent"`
	Source  string  `json:"source"`        // tool or report file
	Age     string  `json:"age,omitempty"` // age of a pre-existing report; empty when measured by this scan
	Files   int     `json:"files"`         // source files the report covered
}

// Report is the full scan result.
type Report struct {
	Root      string           `json:"root"`
	Generated string           `json:"generated"`
	Projects  []ProjectSummary `json:"projects"`
	Risks     []risk.Item      `json:"risks"`
	Specs     []string         `json:"specs"`
	Compose   []string         `json:"compose"`
	CI        []string         `json:"ci"`
	Findings  []string         `json:"findings"`
	API       []APICoverage    `json:"api,omitempty"`
}

// Build assembles a report. results may be nil (tests were not run).
func Build(ws *detect.Workspace, invs []inventory.Inventory, risks []risk.Item, results map[string]run.Result, covs map[string]*Coverage, apiCoverage []APICoverage, now time.Time) *Report {
	r := &Report{Root: ws.Root, Generated: now.Format("2006-01-02 15:04"), Risks: risks, Specs: ws.Specs, Compose: ws.Compose, CI: ws.CI}
	for _, inv := range invs {
		if len(inv.Sources) == 0 && len(inv.TestFiles) == 0 {
			continue // e.g. a go.mod or package.json with nothing to test
		}
		s := ProjectSummary{Project: inv.Project, SourceFiles: len(inv.Sources), TestFiles: len(inv.TestFiles), Untested: len(inv.Untested()), TestedShare: inv.TestedRatio()}
		for _, f := range inv.Sources {
			s.SourceLines += f.Lines
		}
		s.APITests = hasAPITests(ws.Root, inv.TestFiles)
		if res, ok := results[inv.Project.Path]; ok {
			res := res
			s.Run = &res
		}
		s.Coverage = covs[inv.Project.Path]
		r.Projects = append(r.Projects, s)
	}
	r.API = apiCoverage
	r.Findings = findings(r)
	return r
}

var apiMarkers = []string{"httptest.", "supertest", "testclient(", "fastapi.testclient", "mockmvc", "webtestclient", "@playwright/test", "cy.request", "grpc.dial", "grpc.newclient", "bufconn", "requests.get(", "requests.post(", "client.get(", "client.post("}

func hasAPITests(root string, files []string) bool {
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
		if err != nil {
			continue
		}
		text := strings.ToLower(string(data))
		for _, m := range apiMarkers {
			if strings.Contains(text, m) {
				return true
			}
		}
	}
	return false
}

func findings(r *Report) []string {
	var out []string
	high := 0
	for _, it := range r.Risks {
		if it.Level == risk.High && it.Tested == inventory.None {
			high++
		}
	}
	if high > 0 {
		noun := "files have"
		if high == 1 {
			noun = "file has"
		}
		out = append(out, fmt.Sprintf("%d high-risk %s no tests at all. Start there (see Top risks).", high, noun))
	}
	names := map[string]int{}
	for _, p := range r.Projects {
		names[p.Name]++
	}
	label := func(p ProjectSummary) string {
		if names[p.Name] > 1 {
			return p.Name + " (" + p.Path + ")"
		}
		return p.Name
	}
	for _, p := range r.Projects {
		switch {
		case p.SourceFiles > 0 && p.TestFiles == 0:
			out = append(out, fmt.Sprintf("%s has no tests.", label(p)))
		case p.Run != nil && p.Run.Ran && p.Run.Failed > 0:
			out = append(out, fmt.Sprintf("%s: %d failing (%s).", label(p), p.Run.Failed, strings.Join(first(p.Run.Failures, 3), ", ")))
		}
		if p.TestCmd == "" && p.SourceFiles > 0 {
			out = append(out, fmt.Sprintf("%s has no test command (e.g. a \"test\" script), so CI can't run its tests.", label(p)))
		}
	}
	for _, a := range r.API {
		if a.Error == "" && a.Total > 0 && a.Tested < a.Total {
			out = append(out, fmt.Sprintf("%s: %d of %d API operations have no test (%s). qa_api lists them; qa_api_probe can test them against a running server.", a.Spec, a.Total-a.Tested, a.Total, strings.Join(first(a.Untested, 3), ", ")))
		}
	}
	if len(r.API) == 0 && len(r.Specs) > 0 {
		anyAPI := false
		for _, p := range r.Projects {
			anyAPI = anyAPI || p.APITests
		}
		if !anyAPI {
			out = append(out, fmt.Sprintf("API specs exist (%s) but no tests call an endpoint. API tests can be generated from them.", strings.Join(first(r.Specs, 3), ", ")))
		}
	}
	if len(r.Projects) > 1 && len(r.Specs) > 0 {
		out = append(out, "Several services share contracts. Nothing checks that each consumer still matches its provider (contract tests).")
	}
	if len(r.Compose) > 0 {
		out = append(out, fmt.Sprintf("%s can start dependencies for integration tests.", r.Compose[0]))
	}
	if len(r.CI) == 0 && len(r.Projects) > 0 {
		out = append(out, "No CI pipeline found, so tests only run when someone remembers to.")
	}
	return out
}

func first(list []string, n int) []string {
	if len(list) > n {
		return append(append([]string{}, list[:n]...), fmt.Sprintf("+%d more", len(list)-n))
	}
	return list
}

// Markdown renders the report for people.
func (r *Report) Markdown(top int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# QA report: %s\n\nGenerated %s by Breakwater. Read-only scan", filepath.Base(r.Root), r.Generated)
	ran := false
	for _, p := range r.Projects {
		ran = ran || (p.Run != nil && p.Run.Ran)
	}
	if ran {
		b.WriteString(", test suites run with --run")
	}
	b.WriteString(".\n\n## Projects\n\n| Project | Stack | Test framework | Source files | Test files | Untested files | Lines in tested files | Line coverage | Tests |\n|---|---|---|---|---|---|---|---|---|\n")
	for _, p := range r.Projects {
		fw := strings.Join(p.Frameworks, ", ")
		if fw == "" {
			fw = "none found"
		}
		fmt.Fprintf(&b, "| %s (`%s`) | %s | %s | %d | %d | %d | %.0f%% | %s | %s |\n", p.Name, p.Path, p.Stack, fw, p.SourceFiles, p.TestFiles, p.Untested, p.TestedShare*100, covCell(p.Coverage), runCell(p.Run))
	}

	if len(r.Findings) > 0 {
		b.WriteString("\n## Findings\n\n")
		for _, f := range r.Findings {
			b.WriteString("- " + f + "\n")
		}
	}

	b.WriteString("\n## Top risks\n\nRanked by size, recent changes, missing tests and sensitive areas (money, auth, data, concurrency). Scores compare files within this report.\n\n| # | File | Level | Score | Why |\n|---|---|---|---|---|\n")
	n := 0
	for _, it := range r.Risks {
		if n == top {
			break
		}
		n++
		fmt.Fprintf(&b, "| %d | `%s` | %s | %.0f | %s |\n", n, it.Path, it.Level, it.Score, strings.Join(it.Reasons, ", "))
	}
	if n == 0 {
		b.WriteString("| | No source files found | | | |\n")
	}

	if len(r.API) > 0 {
		b.WriteString("\n## API coverage\n\nOperations in each contract that some test calls (by path and method, or RPC name).\n\n| Spec | Tested | Untested examples |\n|---|---|---|\n")
		for _, a := range r.API {
			if a.Error != "" {
				fmt.Fprintf(&b, "| `%s` | could not read | %s |\n", a.Spec, a.Error)
				continue
			}
			fmt.Fprintf(&b, "| `%s` | %d of %d (%.0f%%) | %s |\n", a.Spec, a.Tested, a.Total, a.Percent, strings.Join(first(a.Untested, 4), ", "))
		}
	}

	for _, sec := range []struct {
		title string
		items []string
	}{{"API specs", r.Specs}, {"Environments", r.Compose}, {"CI", r.CI}} {
		if len(sec.items) > 0 {
			fmt.Fprintf(&b, "\n## %s\n\n", sec.title)
			for _, s := range sec.items {
				fmt.Fprintf(&b, "- `%s`\n", s)
			}
		}
	}

	b.WriteString("\n## Not covered by this scan\n\n" +
		"- \"Tested\" means a matching test file exists, not that the tests are good. Mutation testing (`qa_mutate`, `/qa-tests`) checks that.\n" +
		"- Line coverage comes from this run (`--run`) or from the newest coverage report found in the project; old reports are marked with their age.\n" +
		"- This scan is static: E2E (`qa_e2e`), API probing (`qa_api_probe`), Pact (`qa_pact`) and release checks (`qa_release`) are separate tools. Performance and security testing are out of scope.\n")
	return b.String()
}

func covCell(c *Coverage) string {
	if c == nil {
		return "unknown"
	}
	s := fmt.Sprintf("%.1f%% (%s", c.Percent, c.Source)
	if c.Age != "" {
		s += ", " + c.Age + " old"
	}
	return s + ")"
}

func runCell(res *run.Result) string {
	if res == nil {
		return "not run"
	}
	if !res.Ran {
		if strings.HasPrefix(res.Detail, "not run") {
			return res.Detail
		}
		return "not run: " + res.Detail
	}
	cell := fmt.Sprintf("%d passed, %d failed", res.Passed, res.Failed)
	if res.Detail == "exit code only" {
		cell = "suite passed"
		if res.Failed > 0 {
			cell = "suite failed"
		}
	}
	if res.Skipped > 0 {
		cell += fmt.Sprintf(", %d skipped", res.Skipped)
	}
	return cell
}
