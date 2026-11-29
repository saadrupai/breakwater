package tools

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/saadrupai/breakwater/internal/apispec"
	"github.com/saadrupai/breakwater/internal/apitest"
	"github.com/saadrupai/breakwater/internal/bugs"
	"github.com/saadrupai/breakwater/internal/changes"
	"github.com/saadrupai/breakwater/internal/detect"
	"github.com/saadrupai/breakwater/internal/e2e"
	"github.com/saadrupai/breakwater/internal/mcp"
	"github.com/saadrupai/breakwater/internal/pact"
	"github.com/saadrupai/breakwater/internal/run"
	"github.com/saadrupai/breakwater/internal/scan"
	"github.com/saadrupai/breakwater/internal/state"
)

// phase5Tools: web UI end-to-end, smoke checks, bug reports, release sign-off.
func phase5Tools(c Config) []mcp.Tool {
	ann := func(title string, a mcp.Annotations) mcp.Annotations { a.Title = title; return a }
	exec := mcp.Annotations{ReadOnlyHint: false, DestructiveHint: false, IdempotentHint: false, OpenWorldHint: false}
	return []mcp.Tool{
		{
			Name:        "qa_e2e",
			Description: "Web UI coverage: finds the web apps in the workspace (Next.js, Nuxt, SvelteKit, Remix, React, Vue, Angular, Svelte), their routes (from file-system routing or router code), the end-to-end setup (Playwright/Cypress, installed or not) and which routes the E2E tests visit (page.goto, cy.visit). Read-only.",
			InputSchema: obj(map[string]any{"project": str("Only this project (name or path).")}),
			Annotations: ann("E2E coverage", readOnly),
			Handler: func(raw json.RawMessage) (string, error) {
				a, err := decode[struct {
					Project string `json:"project"`
				}](raw)
				if err != nil {
					return "", err
				}
				res, err := scan.Do(scan.Options{Dir: c.Root, Now: c.Now})
				if err != nil {
					return "", err
				}
				apps := pickApps(e2e.Find(c.Root, res.Inventories), a.Project)
				if len(apps) == 0 {
					return "No web UI projects found (looked for Next.js, Nuxt, SvelteKit, Remix, React, Vue, Angular, Svelte, Playwright, Cypress).", nil
				}
				var b strings.Builder
				for _, app := range apps {
					visited := 0
					for _, r := range app.Routes {
						if len(r.Visited) > 0 {
							visited++
						}
					}
					tool := app.E2E
					switch {
					case tool == "":
						tool = "no E2E tool (add Playwright: npm i -D @playwright/test)"
					case !app.Installed:
						tool += " (declared but not installed: run npm install)"
					}
					fmt.Fprintf(&b, "## %s (%s) · E2E: %s\n", app.Project.Name, orDash(app.Framework), tool)
					if len(app.Routes) == 0 {
						b.WriteString("No routes found in the code.\n\n")
						continue
					}
					fmt.Fprintf(&b, "%d of %d routes visited by E2E tests (%d E2E files).\n", visited, len(app.Routes), len(app.E2EFiles))
					for _, r := range app.Routes {
						mark := "✗ not visited"
						if len(r.Visited) > 0 {
							mark = "✓ " + strings.Join(firstN(r.Visited, 2), ", ")
						}
						fmt.Fprintf(&b, "- %s %s (%s)\n", r.Path, mark, r.Source)
					}
					b.WriteString("\n")
				}
				out := strings.TrimRight(b.String(), "\n")
				if strings.Contains(out, "✗ not visited") {
					out += c.upsell("`/qa-e2e` runs your Playwright/Cypress suite with screenshots and traces and smoke-checks the running app")
				}
				return out, nil
			},
		},
		{
			Name:        "qa_e2e_run",
			Description: "(Pro) Run a web app's Playwright or Cypress suite and report passed/failed/flaky tests with the error and the screenshots, traces and videos each failure produced. base_url (local) is passed as BASE_URL / PLAYWRIGHT_BASE_URL / CYPRESS_BASE_URL. Executes the E2E suite.",
			InputSchema: obj(map[string]any{"project": str("Web app project (name or path). Optional when there is one."), "base_url": str("Where the app runs locally, if the suite doesn't start it itself."), "grep": str("Only tests whose title matches.")}),
			Annotations: ann("Run E2E tests", exec),
			Handler: func(raw json.RawMessage) (string, error) {
				a, err := decode[struct {
					Project string `json:"project"`
					BaseURL string `json:"base_url"`
					Grep    string `json:"grep"`
				}](raw)
				if err != nil {
					return "", err
				}
				if err := c.pro("qa_e2e_run"); err != nil {
					return "", err
				}
				if a.BaseURL != "" {
					if _, err := apitest.LocalOnly(a.BaseURL); err != nil {
						return "", err
					}
				}
				res, err := scan.Do(scan.Options{Dir: c.Root, Now: c.Now})
				if err != nil {
					return "", err
				}
				apps := withE2E(pickApps(e2e.Find(c.Root, res.Inventories), a.Project))
				if len(apps) == 0 {
					return "", fmt.Errorf("no web app with Playwright or Cypress found; qa_e2e shows what exists")
				}
				var b strings.Builder
				for _, app := range apps {
					r := c.Runner.RunE2E(c.Root, app.Project, app.E2E, a.BaseURL, a.Grep)
					b.WriteString(e2eText(app, r))
				}
				return strings.TrimRight(b.String(), "\n"), nil
			},
		},
		{
			Name:        "qa_smoke",
			Description: "(Pro) Smoke-check a running web app at a local URL: crawls same-origin pages (plus static routes found in the code, for single-page apps), checks every page and asset (scripts, styles, images) and reports server errors, broken pages, broken assets and slow pages with the page that links to them. Local addresses only; only GET requests.",
			InputSchema: obj(map[string]any{"base_url": str("Where the app runs locally, e.g. http://localhost:3000."), "max_pages": num("Pages to visit (default 50, max 500).")}, "base_url"),
			Annotations: ann("Smoke-check a web app", mcp.Annotations{ReadOnlyHint: true, DestructiveHint: false, IdempotentHint: true, OpenWorldHint: false}),
			Handler: func(raw json.RawMessage) (string, error) {
				a, err := decode[struct {
					BaseURL  string `json:"base_url"`
					MaxPages int    `json:"max_pages"`
				}](raw)
				if err != nil {
					return "", err
				}
				if err := c.pro("qa_smoke"); err != nil {
					return "", err
				}
				var extra []string
				if res, err := scan.Do(scan.Options{Dir: c.Root, Now: c.Now}); err == nil {
					for _, app := range e2e.Find(c.Root, res.Inventories) {
						for _, r := range app.Routes {
							extra = append(extra, r.Path)
						}
					}
				}
				cr, err := e2e.Crawl(a.BaseURL, extra, clamp(a.MaxPages, 50, 500), nil)
				if err != nil {
					return "", err
				}
				var b strings.Builder
				fmt.Fprintf(&b, "Visited %d pages and %d assets on %s: %d problems.\n", cr.Pages, cr.Assets, a.BaseURL, len(cr.Problems))
				for _, p := range cr.Problems {
					line := fmt.Sprintf("- %s: %s", strings.ToUpper(p.Kind), p.URL)
					if p.Status != 0 {
						line += fmt.Sprintf(" (%d)", p.Status)
					}
					if p.From != "" {
						line += " linked from " + p.From
					}
					if p.Detail != "" {
						line += " · " + p.Detail
					}
					b.WriteString(line + "\n")
				}
				return strings.TrimRight(b.String(), "\n"), nil
			},
		},
		{
			Name:        "qa_bugs",
			Description: "(Pro) Find and confirm bugs, then write a report for each: runs the test suites (and optionally probes a local API and runs E2E), re-runs every failure once to tell reproducible bugs from flaky ones, and saves Markdown reports in .breakwater/bugs/ with the exact command to reproduce, expected vs actual, the error output, screenshots/traces, the workspace files in the stack trace and the recent commits that touched them. Executes tests; never changes code.",
			InputSchema: obj(map[string]any{
				"projects": strs("Projects to test (names or paths). Omit for all."),
				"api_url":  str("Also probe this local API against its contract (read-only cases)."),
				"spec":     str("Contract for api_url when there are several."),
				"e2e":      map[string]any{"type": "boolean", "description": "Also run installed Playwright/Cypress suites (default false)."},
				"app_url":  str("Where the web app runs, for E2E."),
				"save":     map[string]any{"type": "boolean", "description": "Write reports to .breakwater/bugs/ (default true)."},
			}),
			Annotations: ann("Find and report bugs", exec),
			Handler: func(raw json.RawMessage) (string, error) {
				a, err := decode[struct {
					Projects []string `json:"projects"`
					APIURL   string   `json:"api_url"`
					Spec     string   `json:"spec"`
					E2E      bool     `json:"e2e"`
					AppURL   string   `json:"app_url"`
					Save     *bool    `json:"save"`
				}](raw)
				if err != nil {
					return "", err
				}
				if err := c.pro("qa_bugs"); err != nil {
					return "", err
				}
				found, notes, err := findBugs(c, a.Projects, a.APIURL, a.Spec, a.E2E, a.AppURL)
				if err != nil {
					return "", err
				}
				var b strings.Builder
				if len(found) == 0 {
					b.WriteString("No bugs found: every test passed")
					if a.APIURL != "" {
						b.WriteString(", the API matched its contract")
					}
					b.WriteString(".\n")
				}
				var paths []string
				if len(found) > 0 && (a.Save == nil || *a.Save) {
					paths, _ = bugs.Save(c.Root, found)
				}
				for i, bg := range found {
					fmt.Fprintf(&b, "%d. [%s, %s] %s\n   reproduce: %s\n", i+1, bg.Severity, bg.Status, bg.Title, bg.Repro)
					if len(bg.Files) > 0 {
						fmt.Fprintf(&b, "   where: %s\n", strings.Join(firstN(bg.Files, 3), ", "))
					}
					if i < len(paths) {
						fmt.Fprintf(&b, "   report: %s\n", paths[i])
					}
				}
				for _, n := range notes {
					b.WriteString("Note: " + n + "\n")
				}
				return strings.TrimRight(b.String(), "\n"), nil
			},
		},
		{
			Name:        "qa_release",
			Description: "(Pro) Release sign-off: one GO / GO WITH RISKS / NO-GO verdict with reasons. Runs every suite with coverage, re-runs failures to separate real failures from flaky ones, compares coverage with the baseline, measures diff coverage of everything changed since the last release tag (or base), checks contracts for breaking changes, and optionally probes the local API and runs E2E. Rules come from .breakwater/config.json \"release\". Saves the report in .breakwater/releases/.",
			InputSchema: obj(map[string]any{
				"base":    str("Compare with this ref (default: the latest tag, else the merge-base with main)."),
				"api_url": str("Also probe this local API (read-only cases)."),
				"spec":    str("Contract for api_url when there are several."),
				"e2e":     map[string]any{"type": "boolean", "description": "Also run installed Playwright/Cypress suites (default true when installed)."},
				"app_url": str("Where the web app runs, for E2E."),
			}),
			Annotations: ann("Release sign-off", exec),
			Handler: func(raw json.RawMessage) (string, error) {
				a, err := decode[struct {
					Base   string `json:"base"`
					APIURL string `json:"api_url"`
					Spec   string `json:"spec"`
					E2E    *bool  `json:"e2e"`
					AppURL string `json:"app_url"`
				}](raw)
				if err != nil {
					return "", err
				}
				if err := c.pro("qa_release"); err != nil {
					return "", err
				}
				return release(c, a.Base, a.APIURL, a.Spec, a.E2E == nil || *a.E2E, a.AppURL)
			},
		},
	}
}

func pickApps(apps []e2e.App, want string) []e2e.App {
	if want == "" {
		return apps
	}
	var out []e2e.App
	for _, a := range apps {
		if scan.Selected(a.Project, []string{want}) {
			out = append(out, a)
		}
	}
	return out
}

func withE2E(apps []e2e.App) []e2e.App {
	var out []e2e.App
	for _, a := range apps {
		if a.E2E != "" {
			out = append(out, a)
		}
	}
	return out
}

func e2eText(app e2e.App, r run.Result) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## %s (%s)\n", app.Project.Name, app.E2E)
	if !r.Ran {
		fmt.Fprintf(&b, "Not run: %s\n\n", r.Detail)
		return b.String()
	}
	fmt.Fprintf(&b, "%d passed, %d failed, %d skipped, %d flaky (%s, %s)\n", r.Passed, r.Failed, r.Skipped, len(r.Flaky), r.Command, r.Duration)
	for _, f := range r.Failures {
		fmt.Fprintf(&b, "✗ %s\n", f)
		if m := r.Messages[f]; m != "" {
			fmt.Fprintf(&b, "  %s\n", strings.ReplaceAll(firstLines(m, 4), "\n", "\n  "))
		}
		for _, e := range r.Evidence[f] {
			fmt.Fprintf(&b, "  evidence: %s\n", e)
		}
	}
	for _, f := range r.Flaky {
		fmt.Fprintf(&b, "~ flaky (passed on retry): %s\n", f)
	}
	return b.String() + "\n"
}

func firstLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "\n")
}

var tsLineRE = regexp.MustCompile(`\s+\(([^()]+):(\d+)\)$`)

// findBugs runs the requested checks and turns confirmed failures into bug reports.
func findBugs(c Config, projects []string, apiURL, spec string, withE2E bool, appURL string) ([]bugs.Bug, []string, error) {
	res, err := scan.Do(scan.Options{Dir: c.Root, Run: true, Projects: projects, Churn: c.Churn, Runner: c.Runner, Now: c.Now})
	if err != nil {
		return nil, nil, err
	}
	env := bugs.Environment(c.Root)
	now := time.Now().Format("2006-01-02 15:04")
	var out []bugs.Bug
	var notes []string
	for _, p := range res.Report.Projects {
		if p.Run == nil {
			continue
		}
		if !p.Run.Ran {
			notes = append(notes, fmt.Sprintf("%s: tests not run (%s)", p.Name, p.Run.Detail))
			continue
		}
		if p.Run.Failed == 0 {
			continue
		}
		again := c.Runner.Run(c.Root, p.Project) // re-run once: reproducible or flaky?
		stillFailing := map[string]bool{}
		for _, f := range again.Failures {
			stillFailing[f] = true
		}
		projDir := p.Project.Path
		for _, f := range p.Run.Failures {
			if strings.HasPrefix(f, "suite failed") || strings.HasPrefix(f, "build or setup failed") || strings.HasSuffix(f, "(package failed)") {
				out = append(out, bugs.Bug{
					Title: fmt.Sprintf("%s: the test suite doesn't run (%s)", p.Name, firstLines(f, 1)), Severity: bugs.High, Kind: "test failure",
					Status: map[bool]string{true: "reproducible", false: "flaky"}[again.Failed > 0], Project: p.Name,
					Repro: bugs.ReproCommand(detect.Project{Stack: "", Path: projDir, TestCmd: p.TestCmd}, ""), Expected: "the suite builds and runs",
					Actual: f, Env: env, Created: now,
				})
				continue
			}
			msg := p.Run.Messages[f]
			status := "reproducible"
			sev := bugs.High
			if !stillFailing[f] {
				status, sev = "flaky", bugs.Low
			}
			files := bugs.FilesFromOutput(c.Root, projDir, msg)
			out = append(out, bugs.Bug{
				Title: "Failing test: " + f, Severity: sev, Kind: "test failure", Status: status, Project: p.Name,
				Repro: bugs.ReproCommand(p.Project, f), Expected: "the test passes", Actual: firstLines(orText(msg, "it fails"), 3),
				Output: msg, Files: files, Suspects: bugs.Suspects(c.Root, files), Env: env, Created: now,
			})
		}
	}
	if apiURL != "" {
		specs, err := pickSpecs(c.Root, res, spec)
		if err != nil {
			notes = append(notes, "API not probed: "+err.Error())
		} else {
			s := specs[0]
			results, err := apitest.Probe(s, apitest.Generate(s, apitest.Options{}), apitest.ProbeOptions{BaseURL: apiURL})
			if err != nil {
				return nil, nil, err
			}
			for _, r := range results {
				if r.Outcome != "server-error" && r.Outcome != "fail" {
					continue
				}
				// confirm by sending the same request again
				again, _ := apitest.Probe(s, []apitest.Case{r.Case}, apitest.ProbeOptions{BaseURL: apiURL})
				status := "reproducible"
				if len(again) == 1 && again[0].Outcome == "pass" {
					status = "flaky"
				}
				kind, sev := "api validation", bugs.Medium
				switch {
				case r.Outcome == "server-error":
					kind, sev = "api crash", bugs.Critical
				case r.Case.Kind == apitest.Happy:
					kind = "api contract"
				}
				out = append(out, bugs.Bug{
					Title: fmt.Sprintf("%s %s: %s", r.Case.Op, r.Case.Kind, r.Case.Detail), Severity: sev, Kind: kind, Status: status, Project: s.File,
					Repro: bugs.Curl(r.Case.Method, strings.TrimSuffix(apiURL, "/")+r.Case.Path, r.Case.Body, r.Case.Kind != apitest.NoAuth && opSecured(s, r.Case.Op)), Expected: "status " + r.Case.Expect + " (per " + s.File + ")",
					Actual: r.Problem, Env: env, Created: now,
				})
			}
		}
	}
	if withE2E {
		for _, app := range withE2EApps(c.Root, res) {
			r := c.Runner.RunE2E(c.Root, app.Project, app.E2E, appURL, "")
			if !r.Ran {
				notes = append(notes, fmt.Sprintf("%s E2E not run: %s", app.Project.Name, r.Detail))
				continue
			}
			for _, f := range r.Failures {
				msg := r.Messages[f]
				files := bugs.FilesFromOutput(c.Root, app.Project.Path, msg)
				if m := tsLineRE.FindStringSubmatch(f); m != nil {
					files = append(files, bugs.FilesFromOutput(c.Root, app.Project.Path, m[1]+":"+m[2])...)
				}
				out = append(out, bugs.Bug{
					Title: "User flow broken: " + f, Severity: bugs.High, Kind: "e2e failure", Status: "reproducible", Project: app.Project.Name,
					Repro: bugs.PlaywrightRepro(app.Project, f, appURL), Expected: "the flow completes", Actual: firstLines(orText(msg, "it fails"), 3),
					Output: msg, Evidence: r.Evidence[f], Files: files, Suspects: bugs.Suspects(c.Root, files), Env: env, Created: now,
				})
			}
			for _, f := range r.Flaky {
				out = append(out, bugs.Bug{Title: "Flaky user flow: " + f, Severity: bugs.Low, Kind: "e2e failure", Status: "flaky", Project: app.Project.Name,
					Repro: bugs.PlaywrightRepro(app.Project, f, appURL), Expected: "passes every time", Actual: "failed, then passed on retry", Env: env, Created: now})
			}
		}
	}
	bugs.Sort(out)
	return out, notes, nil
}

func opSecured(s *apispec.Spec, op string) bool {
	for _, o := range s.Operations {
		if o.Method+" "+o.Path == op {
			return o.Secured
		}
	}
	return false
}

func withE2EApps(root string, res *scan.Result) []e2e.App {
	var out []e2e.App
	for _, a := range e2e.Find(root, res.Inventories) {
		if a.E2E != "" && a.Installed {
			out = append(out, a)
		}
	}
	return out
}

func orText(s, alt string) string {
	if strings.TrimSpace(s) == "" {
		return alt
	}
	return s
}

// release runs every check and decides GO / GO WITH RISKS / NO-GO.
func release(c Config, base, apiURL, spec string, withE2E bool, appURL string) (string, error) {
	cfg, _ := state.LoadConfig(c.Root)
	gates := cfg.Release.WithDefaults()
	if apiURL == "" {
		apiURL = cfg.BaseURL
	}
	if appURL == "" {
		appURL = cfg.AppURL
	}
	repos := changes.QuickRepos(c.Root)
	label := base
	if base == "" && len(repos) > 0 {
		if tag := changes.LastTag(repos[0]); tag != "" {
			base, label = tag, tag
		}
	}
	if label == "" {
		label = "main"
	}
	var blockers, risks, passes []string

	res, err := scan.Do(scan.Options{Dir: c.Root, Run: true, Churn: c.Churn, Runner: c.Runner, Now: c.Now})
	if err != nil {
		return "", err
	}
	bl, hasBaseline := state.LoadBaseline(c.Root)
	totalPassed := 0
	for _, p := range res.Report.Projects {
		if p.Run == nil || !p.Run.Ran {
			if p.Run != nil {
				risks = append(risks, fmt.Sprintf("%s: tests could not run (%s)", p.Name, p.Run.Detail))
			}
			continue
		}
		totalPassed += p.Run.Passed
		if p.Run.Failed > 0 {
			again := c.Runner.Run(c.Root, p.Project)
			still := map[string]bool{}
			for _, f := range again.Failures {
				still[f] = true
			}
			var real, flaky []string
			for _, f := range p.Run.Failures {
				if still[f] {
					real = append(real, f)
				} else {
					flaky = append(flaky, f)
				}
			}
			if len(real) > 0 {
				blockers = append(blockers, fmt.Sprintf("%s: %d failing tests (%s)", p.Name, len(real), strings.Join(firstN(real, 3), ", ")))
			}
			if len(flaky) > 0 {
				msg := fmt.Sprintf("%s: %d flaky tests (%s)", p.Name, len(flaky), strings.Join(firstN(flaky, 3), ", "))
				if gates.BlockOnFlaky {
					blockers = append(blockers, msg)
				} else {
					risks = append(risks, msg)
				}
			}
		}
		if hasBaseline && p.Coverage != nil {
			if snap, ok := bl.Projects[p.Name]; ok && snap.Coverage >= 0 {
				if drop := snap.Coverage - p.Coverage.Percent; drop > gates.MaxCoverageDrop {
					risks = append(risks, fmt.Sprintf("%s: coverage dropped %.1f points (%.1f%% → %.1f%%)", p.Name, drop, snap.Coverage, p.Coverage.Percent))
				}
			}
		}
	}
	if len(blockers) == 0 {
		passes = append(passes, fmt.Sprintf("all %d tests pass", totalPassed))
	}

	// changes since the last release
	w, err := gatherChanges(c, base)
	if err != nil {
		return "", err
	}
	covByFile := map[string][2][]int{}
	for _, inv := range res.Inventories {
		for _, f := range inv.Sources {
			if f.Coverage != nil {
				covByFile[f.Path] = [2][]int{f.Hit, f.Missed}
			}
		}
	}
	changed, covered := 0, 0
	var gaps []string
	for _, a := range w.affected {
		for _, s := range a.Sources {
			hm, ok := covByFile[s.Path]
			if !ok {
				continue
			}
			src, _ := os.ReadFile(filepath.Join(c.Root, filepath.FromSlash(s.Path)))
			d := changes.DiffSource(s, hm[0], hm[1], string(src))
			changed += d.Changed
			covered += d.Covered
			if len(d.Uncovered) > 0 {
				gaps = append(gaps, fmt.Sprintf("%s (%d lines)", s.Path, len(d.Uncovered)))
			}
		}
		for _, u := range a.Untested {
			risks = append(risks, "changed but no test reaches it: "+u)
		}
	}
	if changed > 0 {
		pct := float64(covered) * 100 / float64(changed)
		msg := fmt.Sprintf("diff coverage since %s: %.0f%% (%d of %d changed lines)", label, pct, covered, changed)
		if pct < gates.MinDiffCoverage {
			risks = append(risks, msg+fmt.Sprintf(", below %.0f%%; gaps: %s", gates.MinDiffCoverage, strings.Join(firstN(gaps, 5), ", ")))
		} else {
			passes = append(passes, msg)
		}
	}

	// contracts
	for _, r := range w.contracts("") {
		head := strings.SplitN(r, "\n", 2)[0]
		if strings.Contains(head, "BREAKING") {
			if gates.AllowBreaking {
				risks = append(risks, strings.TrimPrefix(head, "## "))
			} else {
				blockers = append(blockers, strings.TrimPrefix(head, "## ")+" (see qa_contracts for callers)")
			}
		}
	}

	// consumer pacts against the provider contracts as they are now
	if rels := pact.Find(res.Workspace); len(rels) > 0 {
		files, _ := pact.LoadAll(c.Root, rels)
		if checks, err := pactChecks(c.Root, res, files, "", nil); err == nil {
			total, broken := 0, 0
			var where []string
			for _, ch := range checks {
				ok, br, warn := ch.Counts()
				total += ok + br + warn
				broken += br
				if br > 0 {
					where = append(where, fmt.Sprintf("%s → %s (%d)", ch.Pact.Consumer, ch.Pact.Provider, br))
				}
			}
			switch {
			case broken == 0 && total > 0:
				passes = append(passes, fmt.Sprintf("consumer pacts: all %d interactions fit the provider contracts", total))
			case broken > 0:
				msg := fmt.Sprintf("consumer pacts: %d of %d interactions BREAKING against the provider contracts: %s (see qa_pact)", broken, total, strings.Join(firstN(where, 5), ", "))
				if gates.AllowBreaking {
					risks = append(risks, msg)
				} else {
					blockers = append(blockers, msg)
				}
			}
		}
	}

	// API
	if apiURL != "" {
		if specs, err := pickSpecs(c.Root, res, spec); err == nil {
			s := specs[0]
			results, err := apitest.Probe(s, apitest.Generate(s, apitest.Options{}), apitest.ProbeOptions{BaseURL: apiURL})
			if err != nil {
				risks = append(risks, "API not probed: "+err.Error())
			} else {
				crash, fail, pass := 0, 0, 0
				for _, r := range results {
					switch r.Outcome {
					case "server-error":
						crash++
					case "fail":
						fail++
					case "pass":
						pass++
					}
				}
				switch {
				case crash > 0:
					blockers = append(blockers, fmt.Sprintf("API %s: %d requests crash the server (qa_api_probe for details)", s.File, crash))
				case fail > 0:
					risks = append(risks, fmt.Sprintf("API %s: %d contract or validation problems", s.File, fail))
				default:
					passes = append(passes, fmt.Sprintf("API %s matches its contract (%d checks)", s.File, pass))
				}
			}
		}
	}

	// E2E
	if withE2E {
		for _, app := range withE2EApps(c.Root, res) {
			r := c.Runner.RunE2E(c.Root, app.Project, app.E2E, appURL, "")
			switch {
			case !r.Ran:
				risks = append(risks, fmt.Sprintf("%s E2E not run: %s", app.Project.Name, r.Detail))
			case r.Failed > 0:
				blockers = append(blockers, fmt.Sprintf("%s: %d user flows fail (%s)", app.Project.Name, r.Failed, strings.Join(firstN(r.Failures, 2), ", ")))
			default:
				passes = append(passes, fmt.Sprintf("%s: %d E2E flows pass", app.Project.Name, r.Passed))
				if len(r.Flaky) > 0 {
					risks = append(risks, fmt.Sprintf("%s: %d flaky E2E flows", app.Project.Name, len(r.Flaky)))
				}
			}
		}
	}

	verdict := "GO"
	switch {
	case len(blockers) > 0:
		verdict = "NO-GO"
	case len(risks) > 0:
		verdict = "GO WITH RISKS"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Release sign-off: %s\n\nCompared with %s · %s · rules: diff coverage ≥ %.0f%%, coverage drop ≤ %.1f points, breaking contracts %s, flaky tests %s.\n",
		verdict, label, time.Now().Format("2006-01-02 15:04"), gates.MinDiffCoverage, gates.MaxCoverageDrop,
		map[bool]string{true: "allowed (risk)", false: "block"}[gates.AllowBreaking], map[bool]string{true: "block", false: "are a risk"}[gates.BlockOnFlaky])
	section := func(title string, items []string) {
		if len(items) == 0 {
			return
		}
		sort.Strings(items)
		fmt.Fprintf(&b, "\n## %s\n", title)
		for _, it := range items {
			b.WriteString("- " + it + "\n")
		}
	}
	section("Blockers", blockers)
	section("Risks", risks)
	section("Passed", passes)
	if !hasBaseline {
		b.WriteString("\nNo baseline yet, so coverage wasn't compared (run /qa-init).\n")
	}
	report := b.String()
	dir := filepath.Join(c.Root, ".breakwater", "releases")
	if err := os.MkdirAll(dir, 0o755); err == nil {
		name := bugs.UniqueName(dir, fmt.Sprintf("%s-%s", time.Now().Format("20060102-150405"), strings.Trim(regexp.MustCompile(`[^A-Za-z0-9.]+`).ReplaceAllString(label, "-"), "-")), ".md")
		if os.WriteFile(filepath.Join(dir, name), []byte(report), 0o644) == nil {
			report += "\nSaved to .breakwater/releases/" + name + "\n"
		}
	}
	return report, nil
}
