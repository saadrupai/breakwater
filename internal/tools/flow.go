package tools

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/saadrupai/breakwater/internal/apispec"
	"github.com/saadrupai/breakwater/internal/changes"
	"github.com/saadrupai/breakwater/internal/contract"
	"github.com/saadrupai/breakwater/internal/coverage"
	"github.com/saadrupai/breakwater/internal/mcp"
	"github.com/saadrupai/breakwater/internal/pact"
	"github.com/saadrupai/breakwater/internal/run"
	"github.com/saadrupai/breakwater/internal/scan"
	"github.com/saadrupai/breakwater/internal/state"
)

// flowTools are phase 4: set up a baseline, see what changed, test only that, check contracts.
func flowTools(c Config) []mcp.Tool {
	ann := func(title string, a mcp.Annotations) mcp.Annotations { a.Title = title; return a }
	baseProp := str("Git ref to compare against. Default: the merge-base with main/master (your branch's changes), or the baseline commit when you're on main. Uncommitted changes always count.")
	return []mcp.Tool{
		{
			Name:        "qa_init",
			Description: "Set Breakwater up for this workspace: writes .breakwater/config.json (shareable settings) and a baseline from a full run of every project's tests with coverage (.breakwater/baseline.json, git-ignored). After this, a session-start hook shows status and an end-of-task hook reminds you to test what changed. run=false records the baseline from existing coverage reports without running tests.",
			InputSchema: obj(map[string]any{
				"run":     map[string]any{"type": "boolean", "description": "Run every project's tests for the baseline (default true; executes project code)."},
				"on_stop": map[string]any{"type": "string", "enum": []string{"remind", "off"}, "description": "Remind at the end of a task when code changed but wasn't tested (default remind)."},
			}),
			Annotations: ann("Set up Breakwater", mcp.Annotations{ReadOnlyHint: false, DestructiveHint: false, IdempotentHint: true, OpenWorldHint: false}),
			Handler: func(raw json.RawMessage) (string, error) {
				a, err := decode[struct {
					Run    *bool  `json:"run"`
					OnStop string `json:"on_stop"`
				}](raw)
				if err != nil {
					return "", err
				}
				runTests := a.Run == nil || *a.Run
				cfg, _ := state.LoadConfig(c.Root)
				if a.OnStop != "" {
					cfg.OnStop = a.OnStop
				}
				res, err := scan.Do(scan.Options{Dir: c.Root, Run: runTests, Churn: c.Churn, Runner: c.Runner, Now: c.Now})
				if err != nil {
					return "", err
				}
				if len(res.Workspace.Compose) == 1 && cfg.Compose == "" {
					cfg.Compose = res.Workspace.Compose[0]
				}
				if err := state.SaveConfig(c.Root, cfg); err != nil {
					return "", err
				}
				b := state.Baseline{Commits: map[string]string{}, Projects: map[string]state.ProjectSnap{}, Files: map[string]float64{}, API: map[string]string{}}
				for _, repo := range changes.QuickRepos(c.Root) {
					if sha, ok := changes.ShowHead(repo); ok {
						b.Commits[relTo(c.Root, repo)] = sha
					}
				}
				var lines []string
				for _, p := range res.Report.Projects {
					snap := state.ProjectSnap{Coverage: -1}
					if p.Coverage != nil {
						snap.Coverage = p.Coverage.Percent
					}
					if p.Run != nil && p.Run.Ran {
						snap.Ran, snap.Passed, snap.Failed = true, p.Run.Passed, p.Run.Failed
					}
					b.Projects[p.Name] = snap
					line := fmt.Sprintf("- %s (%s): %d source files, ", p.Name, p.Stack, p.SourceFiles)
					if snap.Coverage >= 0 {
						line += fmt.Sprintf("%.1f%% line coverage, ", snap.Coverage)
					} else {
						line += "coverage unknown, "
					}
					switch {
					case snap.Ran:
						line += fmt.Sprintf("%d passed / %d failed", snap.Passed, snap.Failed)
					case p.Run != nil:
						line += "tests not run: " + p.Run.Detail
					default:
						line += "tests not run"
					}
					lines = append(lines, line)
				}
				for _, inv := range res.Inventories {
					for _, f := range inv.Sources {
						if f.Coverage != nil {
							b.Files[f.Path] = *f.Coverage
						}
					}
				}
				for _, api := range res.Report.API {
					if api.Error == "" {
						b.API[api.Spec] = fmt.Sprintf("%d/%d", api.Tested, api.Total)
					}
				}
				if err := state.SaveBaseline(c.Root, b); err != nil {
					return "", err
				}
				var out strings.Builder
				fmt.Fprintf(&out, "Breakwater is set up in %s/.breakwater (config.json can be committed; baseline.json and state.json are git-ignored).\n\nBaseline:\n%s\n", filepath.Base(c.Root), strings.Join(lines, "\n"))
				for spec, v := range b.API {
					fmt.Fprintf(&out, "- API %s: %s operations tested\n", spec, v)
				}
				fmt.Fprintf(&out, "\nEnd-of-task reminders: %s.\n\nNext steps:\n1. /qa shows your riskiest untested files.\n2. Work as usual; at the end of a task you'll be reminded if changed code is untested.\n3. /qa-changed tests only what you touched and shows changed lines no test runs.", cfg.OnStop)
				return out.String() + c.upsell("steps 3+ (testing what changed, writing proven tests, API/E2E checks, release sign-off) are Pro"), nil
			},
		},
		{
			Name:        "qa_changes",
			Description: "What changed (git: your branch since main plus uncommitted work) and what it affects: per project, the changed source files, the exact tests that exercise them (Go package graph, import chains for Node/Python, related tests for jest, matching classes for JVM), changes no test reaches, API operations whose handlers changed, and contract files that changed. Read-only; runs nothing.",
			InputSchema: obj(map[string]any{"base": baseProp}),
			Annotations: ann("What changed", readOnly),
			Handler: func(raw json.RawMessage) (string, error) {
				a, err := decode[struct {
					Base string `json:"base"`
				}](raw)
				if err != nil {
					return "", err
				}
				w, err := gatherChanges(c, a.Base)
				if err != nil {
					return "", err
				}
				out := w.text(false)
				if len(w.affected) > 0 {
					out += c.upsell("`/qa-changed` runs only these tests and shows which of your changed lines no test runs")
				}
				return out, nil
			},
		},
		{
			Name:        "qa_test_changes",
			Description: "(Pro) Test only what changed: runs the affected tests (narrowed per stack; whole suite where it can't be narrowed safely) and reports results plus diff coverage, meaning which of the changed lines tests execute, with the exact uncovered lines. Also flags breaking contract changes. Executes project tests; never changes files.",
			InputSchema: obj(map[string]any{"base": baseProp}),
			Annotations: ann("Test what changed", mcp.Annotations{ReadOnlyHint: false, DestructiveHint: false, IdempotentHint: false, OpenWorldHint: false}),
			Handler: func(raw json.RawMessage) (string, error) {
				a, err := decode[struct {
					Base string `json:"base"`
				}](raw)
				if err != nil {
					return "", err
				}
				if err := c.pro("qa_test_changes"); err != nil {
					return "", err
				}
				w, err := gatherChanges(c, a.Base)
				if err != nil {
					return "", err
				}
				w.runAffected(c)
				if _, ok := state.LoadConfig(c.Root); ok {
					h := state.LoadHooks(c.Root)
					h.LastRunHash = changes.Detect(c.Root, changes.QuickRepos(c.Root), w.bases).CodeOnly().Hash(c.Root)
					h.LastRunAt = time.Now().Format("2006-01-02 15:04")
					_ = state.SaveHooks(c.Root, h)
				}
				return w.text(true), nil
			},
		},
		{
			Name:        "qa_contracts",
			Description: "(Pro) Contract checks between services: compares each changed API contract (OpenAPI, Swagger, .proto) with its version at the base commit, lists breaking changes (removed operations or fields, new required inputs, type changes, narrowed/widened enums, protobuf field number or type changes and reused numbers) and finds the code in other services of the workspace that calls what changed. Read-only.",
			InputSchema: obj(map[string]any{"base": baseProp, "spec": str("Only this contract file (workspace-relative).")}),
			Annotations: ann("Contract check", mcp.Annotations{ReadOnlyHint: true, DestructiveHint: false, IdempotentHint: true, OpenWorldHint: false}),
			Handler: func(raw json.RawMessage) (string, error) {
				a, err := decode[struct {
					Base string `json:"base"`
					Spec string `json:"spec"`
				}](raw)
				if err != nil {
					return "", err
				}
				if err := c.pro("qa_contracts"); err != nil {
					return "", err
				}
				w, err := gatherChanges(c, a.Base)
				if err != nil {
					return "", err
				}
				var b strings.Builder
				reports := w.contracts(a.Spec)
				if len(reports) == 0 {
					return "No API contract changed compared with the base.", nil
				}
				for _, r := range reports {
					b.WriteString(r)
				}
				return strings.TrimRight(b.String(), "\n"), nil
			},
		},
	}
}

type work struct {
	root     string
	res      *scan.Result
	set      changes.Set
	bases    map[string]string
	affected []changes.Affected
	specs    []*apispec.Spec
	runs     map[string]run.Result
	diffs    map[string][]changes.DiffCoverage
}

func relTo(root, p string) string {
	r, err := filepath.Rel(root, p)
	if err != nil {
		return p
	}
	return filepath.ToSlash(r)
}

// gatherChanges scans the workspace and maps git changes onto projects and tests.
func gatherChanges(c Config, base string) (*work, error) {
	res, err := scan.Do(scan.Options{Dir: c.Root, Now: c.Now})
	if err != nil {
		return nil, err
	}
	cfg, _ := state.LoadConfig(c.Root)
	bl, _ := state.LoadBaseline(c.Root)
	repos := changes.QuickRepos(c.Root)
	set := changes.Detect(c.Root, repos, changes.PickBases(c.Root, repos, base, cfg.Base, bl.Commits))
	specs, _ := apispec.LoadAll(c.Root, res.Workspace.Specs)
	return &work{root: c.Root, res: res, set: set, bases: set.Bases, specs: specs,
		affected: changes.Compute(res.Workspace, res.Inventories, set, specs)}, nil
}

func (w *work) runAffected(c Config) {
	w.runs, w.diffs = map[string]run.Result{}, map[string][]changes.DiffCoverage{}
	for _, a := range w.affected {
		if a.Scope == changes.ScopeNone {
			continue
		}
		var sc *run.Scope
		rel := func(p string) string { return strings.TrimPrefix(p, a.Project.Path+"/") }
		switch a.Scope {
		case changes.ScopeGoPackages:
			if len(a.GoPackages) == 0 {
				continue
			}
			sc = &run.Scope{GoPackages: a.GoPackages}
		case changes.ScopeTestFiles, changes.ScopeClasses:
			if len(a.Tests) == 0 {
				continue
			}
			sc = &run.Scope{}
			for _, t := range a.Tests {
				sc.TestFiles = append(sc.TestFiles, rel(t))
			}
		case changes.ScopeRelated:
			sc = &run.Scope{}
			for _, s := range a.Sources {
				sc.Related = append(sc.Related, rel(s.Path))
			}
		}
		r := c.Runner.RunScoped(w.root, a.Project, sc)
		w.runs[a.Project.Path] = r
		if r.Cov == nil {
			continue
		}
		var paths []string
		for _, s := range a.Sources {
			paths = append(paths, s.Path)
		}
		matched := coverage.Match(r.Cov, w.root, a.Project.Path, paths)
		for _, s := range a.Sources {
			if fc, ok := matched[s.Path]; ok {
				src, _ := os.ReadFile(filepath.Join(w.root, filepath.FromSlash(s.Path)))
				w.diffs[a.Project.Path] = append(w.diffs[a.Project.Path], changes.DiffSource(s, fc.Hit, fc.Missed, string(src)))
			}
		}
	}
}

func (w *work) text(ran bool) string {
	var b strings.Builder
	code := w.set.CodeOnly()
	if len(w.set.Files) == 0 {
		return "Nothing changed compared with the base (" + basesText(w.bases) + ")."
	}
	fmt.Fprintf(&b, "%d files changed (%d code) compared with %s.\n", len(w.set.Files), len(code.Files), basesText(w.bases))
	if len(w.affected) == 0 {
		b.WriteString("No source or test files of a detected project changed, so there are no tests to run.\n")
	}
	for _, a := range w.affected {
		fmt.Fprintf(&b, "\n## %s (%s)\n", a.Project.Name, a.Project.Stack)
		for _, s := range a.Sources {
			n := "new file"
			if s.Lines != nil {
				n = fmt.Sprintf("%d lines", len(s.Lines))
			}
			if s.Status == "deleted" {
				n = "deleted"
			}
			fmt.Fprintf(&b, "- changed %s (%s)\n", s.Path, n)
		}
		for _, t := range a.TestsEdited {
			fmt.Fprintf(&b, "- edited test %s\n", t)
		}
		switch {
		case a.Scope == changes.ScopeGoPackages:
			fmt.Fprintf(&b, "Tests to run (%s): %s\n", a.Scope, orNone(a.GoPackages))
		case a.Scope == changes.ScopeSuite:
			fmt.Fprintf(&b, "Tests to run: the whole suite (this setup can't be narrowed safely)")
			if len(a.Tests) > 0 {
				fmt.Fprintf(&b, "; tests that reach the change: %s", strings.Join(firstN(a.Tests, 8), ", "))
			}
			b.WriteString("\n")
		default:
			fmt.Fprintf(&b, "Tests to run (%s): %s\n", a.Scope, orNone(firstN(a.Tests, 12)))
		}
		if len(a.Untested) > 0 {
			fmt.Fprintf(&b, "No test reaches: %s\n", strings.Join(a.Untested, ", "))
		}
		if len(a.APIOps) > 0 {
			fmt.Fprintf(&b, "API operations touched: %s (qa_api_probe operation=… can check them)\n", strings.Join(a.APIOps, ", "))
		}
		if !ran {
			continue
		}
		r, ok := w.runs[a.Project.Path]
		if !ok {
			b.WriteString("Not run: no tests reach these changes.\n")
			continue
		}
		if !r.Ran {
			fmt.Fprintf(&b, "Not run: %s\n", r.Detail)
			continue
		}
		fmt.Fprintf(&b, "Result: %d passed, %d failed, %d skipped (%s, %s)\n", r.Passed, r.Failed, r.Skipped, r.Command, r.Duration)
		for _, f := range firstN(r.Failures, 10) {
			fmt.Fprintf(&b, "  ✗ %s\n", f)
		}
		diffs := w.diffs[a.Project.Path]
		if len(diffs) == 0 {
			b.WriteString("Diff coverage: unknown (no per-line coverage from this run)\n")
			continue
		}
		changed, covered := 0, 0
		for _, d := range diffs {
			changed += d.Changed
			covered += d.Covered
		}
		if changed == 0 {
			b.WriteString("Diff coverage: no executable lines changed\n")
			continue
		}
		fmt.Fprintf(&b, "Diff coverage: %d of %d changed lines run in tests (%.0f%%)\n", covered, changed, float64(covered)*100/float64(changed))
		for _, d := range diffs {
			if len(d.Uncovered) == 0 {
				continue
			}
			src, _ := os.ReadFile(filepath.Join(w.root, filepath.FromSlash(d.File)))
			lines := strings.Split(string(src), "\n")
			fmt.Fprintf(&b, "  %s, changed lines no test runs:\n", d.File)
			for i, n := range d.Uncovered {
				if i == 15 {
					fmt.Fprintf(&b, "    … %d more\n", len(d.Uncovered)-15)
					break
				}
				if n >= 1 && n <= len(lines) {
					fmt.Fprintf(&b, "    %4d  %s\n", n, strings.TrimSpace(lines[n-1]))
				}
			}
		}
	}
	for _, r := range w.contracts("") {
		if strings.Contains(r, "BREAKING") {
			b.WriteString("\n" + strings.SplitN(r, "\n", 2)[0] + " (details: qa_contracts)\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func basesText(bases map[string]string) string {
	var parts []string
	for repo, base := range bases {
		short := base
		if len(short) > 10 {
			short = short[:10]
		}
		if base == "HEAD" {
			short = "the last commit (uncommitted changes only)"
		}
		if repo == "." {
			parts = append(parts, short)
		} else {
			parts = append(parts, repo+"@"+short)
		}
	}
	sort.Strings(parts)
	if len(parts) == 0 {
		return "nothing (no git repo found)"
	}
	return strings.Join(parts, ", ")
}

// contracts diffs every changed contract against its base version.
func (w *work) contracts(only string) []string {
	changed := map[string]changes.File{}
	for _, f := range w.set.Files {
		changed[f.Path] = f
	}
	var out []string
	for _, specFile := range w.res.Workspace.Specs {
		if only != "" && specFile != filepath.ToSlash(filepath.Clean(only)) {
			continue
		}
		f, ok := changed[specFile]
		if !ok {
			continue
		}
		cur, err := apispec.Load(filepath.Join(w.root, filepath.FromSlash(specFile)))
		if err != nil {
			out = append(out, fmt.Sprintf("## %s: can't read the new version: %v\n", specFile, err))
			continue
		}
		repoRel := f.Repo
		inRepo := strings.TrimPrefix(specFile, repoRel+"/")
		if repoRel == "." {
			inRepo = specFile
		}
		oldText, existed := changes.ShowAt(filepath.Join(w.root, filepath.FromSlash(repoRel)), w.bases[repoRel], inRepo)
		if !existed {
			out = append(out, fmt.Sprintf("## %s: new contract (%d operations), nothing to break yet\n", specFile, len(cur.Operations)))
			continue
		}
		tmp, err := os.CreateTemp("", "breakwater-old-*"+filepath.Ext(specFile))
		if err != nil {
			continue
		}
		_, _ = tmp.WriteString(oldText)
		tmp.Close()
		old, err := apispec.Load(tmp.Name())
		os.Remove(tmp.Name())
		if err != nil {
			out = append(out, fmt.Sprintf("## %s: can't read the old version: %v\n", specFile, err))
			continue
		}
		diff := contract.Diff(old, cur)
		var breaking []contract.Change
		for _, d := range diff {
			if d.Severity == contract.Breaking {
				breaking = append(breaking, d)
			}
		}
		pactLines, pactBroken := w.pactsAgainst(specFile, cur)
		var b strings.Builder
		switch {
		case len(breaking) > 0:
			fmt.Fprintf(&b, "## %s: %d BREAKING changes, %d safe", specFile, len(breaking), len(diff)-len(breaking))
		case pactBroken > 0:
			fmt.Fprintf(&b, "## %s: %d safe changes", specFile, len(diff))
		default:
			fmt.Fprintf(&b, "## %s: %d safe changes, nothing breaking", specFile, len(diff))
		}
		if pactBroken > 0 {
			fmt.Fprintf(&b, "; %d consumer pact interactions BREAKING", pactBroken)
		}
		b.WriteString("\n")
		ops := map[string]bool{}
		for _, d := range diff {
			mark := "safe"
			if d.Severity == contract.Breaking {
				mark = "BREAKING"
				ops[d.Op] = true
			}
			fmt.Fprintf(&b, "- %s %s: %s\n", mark, d.Op, d.What)
		}
		if len(ops) > 0 {
			provider := ""
			for _, inv := range w.res.Inventories {
				if inv.Project.Path != "." && strings.HasPrefix(specFile, inv.Project.Path+"/") {
					provider = inv.Project.Path
				}
			}
			var list []string
			for op := range ops {
				list = append(list, op)
			}
			sort.Strings(list)
			cons := contract.Consumers(w.root, w.res.Inventories, provider, cur, list)
			cons = append(cons, contract.Consumers(w.root, w.res.Inventories, provider, old, list)...)
			seen := map[string]bool{}
			if len(cons) == 0 {
				b.WriteString("No caller found in the other projects of this workspace (callers outside it can still break).\n")
			} else {
				b.WriteString("Callers in other services that may break:\n")
				for _, cn := range cons {
					k := cn.Op + cn.Where
					if seen[k] {
						continue
					}
					seen[k] = true
					fmt.Fprintf(&b, "- %s → %s (%s): %s\n", cn.Op, cn.Where, cn.Project, cn.Code)
				}
			}
		}
		b.WriteString(pactLines)
		out = append(out, b.String()+"\n")
	}
	return out
}

// pactsAgainst checks the consumer pacts whose provider is specFile against its new version.
func (w *work) pactsAgainst(specFile string, cur *apispec.Spec) (string, int) {
	rels := pact.Find(w.res.Workspace)
	if len(rels) == 0 {
		return "", 0
	}
	files, _ := pact.LoadAll(w.root, rels)
	now := *cur
	now.File = specFile // Load names it by absolute path; the workspace list is relative
	checks, err := pactChecks(w.root, w.res, files, "", map[string]*apispec.Spec{specFile: &now})
	if err != nil {
		return "", 0
	}
	var b strings.Builder
	broken := 0
	for _, ch := range checks {
		if ch.Spec != specFile {
			continue
		}
		for _, r := range ch.Results {
			if !r.Broken() {
				continue
			}
			if broken == 0 {
				b.WriteString("Consumer pacts the new contract can't satisfy:\n")
			}
			broken++
			for _, p := range r.Problems {
				if p.Severity == pact.Broken {
					fmt.Fprintf(&b, "- %s %q (%s): %s\n", ch.Pact.Consumer, r.Interaction.Description, ch.Pact.Path, p.Text)
					break
				}
			}
		}
	}
	return b.String(), broken
}
