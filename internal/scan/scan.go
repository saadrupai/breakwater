// Package scan runs the whole pipeline (detect → inventory → risk → optional test runs →
// report) so the CLI and the MCP tools behave the same.
package scan

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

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
	risks := risk.Rank(ws.Root, invs, o.Churn)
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
	return &Result{Workspace: ws, Inventories: invs, Report: report.Build(ws, invs, risks, results, now())}, nil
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
