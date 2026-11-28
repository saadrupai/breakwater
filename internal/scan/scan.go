// Package scan runs the whole pipeline (detect → inventory → risk → optional test runs →
// report) so the CLI and the MCP tools behave the same.
package scan

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/saadrupai/breakwater/internal/apispec"
	"github.com/saadrupai/breakwater/internal/apitest"
	"github.com/saadrupai/breakwater/internal/coverage"
	"github.com/saadrupai/breakwater/internal/detect"
	"github.com/saadrupai/breakwater/internal/inventory"
	"github.com/saadrupai/breakwater/internal/report"
	"github.com/saadrupai/breakwater/internal/risk"
	"github.com/saadrupai/breakwater/internal/run"
)

// Options control one scan.
type Options struct {
	Dir      string           // folder to scan
	Run      bool             // run every project's tests (executes project code)
	Projects []string         // with Run: only these project names or paths; empty means all
	Churn    risk.ChurnFunc   // nil disables git history
	Runner   run.Runner       // used when Run is set
	Now      func() time.Time // nil means time.Now
	Progress func(string)     // optional progress messages
}

// Result is everything a scan produced.
type Result struct {
	Workspace   *detect.Workspace
	Inventories []inventory.Inventory
	Report      *report.Report
}

// Do performs a scan.
func Do(o Options) (*Result, error) {
	if st, err := os.Stat(o.Dir); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("%s is not a folder", o.Dir)
	}
	ws, err := detect.Scan(o.Dir)
	if err != nil {
		return nil, err
	}
	invs := inventory.Build(ws)
	var results map[string]run.Result
	if o.Run {
		results = map[string]run.Result{}
		matched := false
		for _, p := range ws.Projects {
			if !Selected(p, o.Projects) {
				continue
			}
			matched = true
			if o.Progress != nil {
				o.Progress(fmt.Sprintf("running %s tests…", p.Name))
			}
			results[p.Path] = o.Runner.Run(ws.Root, p)
		}
		if !matched && len(o.Projects) > 0 {
			return nil, fmt.Errorf("no project matches %s; projects: %s", strings.Join(o.Projects, ", "), names(ws))
		}
	}
	now := time.Now
	if o.Now != nil {
		now = o.Now
	}
	covs := attachCoverage(ws, invs, results, now())
	risks := risk.Rank(ws.Root, invs, o.Churn)
	return &Result{Workspace: ws, Inventories: invs, Report: report.Build(ws, invs, risks, results, covs, APICoverage(ws, invs), now())}, nil
}

// AllTestFiles lists every test file in the workspace.
func AllTestFiles(invs []inventory.Inventory) []string {
	var out []string
	for _, inv := range invs {
		out = append(out, inv.TestFiles...)
	}
	return out
}

// APICoverage measures, for every contract in the workspace, which operations tests call.
func APICoverage(ws *detect.Workspace, invs []inventory.Inventory) []report.APICoverage {
	tests := AllTestFiles(invs)
	var out []report.APICoverage
	for _, f := range ws.Specs {
		s, err := apispec.Load(filepath.Join(ws.Root, filepath.FromSlash(f)))
		if err != nil {
			out = append(out, report.APICoverage{Spec: f, Error: err.Error()})
			continue
		}
		s.File = f
		c := apitest.Measure(ws.Root, s, tests)
		a := report.APICoverage{Spec: f, Tested: c.Tested, Total: c.Total, Percent: c.Percent}
		for _, u := range apitest.UntestedFirst(c.Uses) {
			if !u.Tested {
				a.Untested = append(a.Untested, opName(u.Op))
			}
		}
		out = append(out, a)
	}
	return out
}

func opName(op apispec.Operation) string {
	if op.Kind == "grpc" {
		return op.Path
	}
	return op.Method + " " + op.Path
}

// attachCoverage puts measured coverage on each source file: from this run if tests were run,
// otherwise from the newest coverage report the project already has.
func attachCoverage(ws *detect.Workspace, invs []inventory.Inventory, results map[string]run.Result, now time.Time) map[string]*report.Coverage {
	out := map[string]*report.Coverage{}
	for i := range invs {
		inv := &invs[i]
		var rep *coverage.Report
		if res, ok := results[inv.Project.Path]; ok && res.Cov != nil {
			rep = res.Cov
			rep.Source = res.CoverageSource
		} else {
			for _, path := range coverage.Find(filepath.Join(ws.Root, filepath.FromSlash(inv.Project.Path))) {
				if r, err := coverage.ParseFile(path, now); err == nil && len(r.Files) > 0 {
					rel, _ := filepath.Rel(ws.Root, path)
					r.Source = filepath.ToSlash(rel)
					rep = r
					break
				}
			}
		}
		if rep == nil {
			if res, ok := results[inv.Project.Path]; ok && res.Coverage >= 0 {
				out[inv.Project.Path] = &report.Coverage{Percent: res.Coverage, Source: res.CoverageSource}
			}
			continue
		}
		paths := make([]string, len(inv.Sources))
		for k, f := range inv.Sources {
			paths[k] = f.Path
		}
		matched := coverage.Match(rep, ws.Root, inv.Project.Path, paths)
		covered, total := 0, 0
		for k := range inv.Sources {
			fc, ok := matched[inv.Sources[k].Path]
			if !ok {
				continue
			}
			pct := 0.0
			if fc.Total > 0 {
				pct = float64(int(float64(fc.Covered)/float64(fc.Total)*1000)) / 10
			}
			inv.Sources[k].Coverage = &pct
			inv.Sources[k].Missed, inv.Sources[k].Hit = fc.Missed, fc.Hit
			covered += fc.Covered
			total += fc.Total
		}
		if total > 0 {
			out[inv.Project.Path] = &report.Coverage{Percent: float64(int(float64(covered)/float64(total)*1000)) / 10, Source: rep.Source, Age: rep.Age, Files: len(matched)}
		}
	}
	return out
}

// Selected reports whether p is named in filter by name or path; an empty filter selects all.
func Selected(p detect.Project, filter []string) bool {
	if len(filter) == 0 {
		return true
	}
	for _, f := range filter {
		f = strings.TrimSuffix(filepath.ToSlash(f), "/")
		if f == p.Name || f == p.Path {
			return true
		}
	}
	return false
}

func names(ws *detect.Workspace) string {
	var n []string
	for _, p := range ws.Projects {
		n = append(n, p.Name)
	}
	if len(n) == 0 {
		return "(none found)"
	}
	return strings.Join(n, ", ")
}

// Within resolves rel inside root and refuses paths that escape it.
func Within(root, rel string) (string, error) {
	if rel == "" || rel == "." {
		return root, nil
	}
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("path must be relative to the workspace: %s", rel)
	}
	p := filepath.Join(root, filepath.FromSlash(rel))
	r, err := filepath.Rel(root, p)
	if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %s is outside the workspace", rel)
	}
	return p, nil
}
