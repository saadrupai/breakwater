// Package state keeps Breakwater's per-workspace files in .breakwater/: config.json (settings a
// team can commit), baseline.json (the last full QA run) and state.json (hook bookkeeping).
package state

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// Dir is the folder inside the workspace root.
const Dir = ".breakwater"

// Config is what /qa-init writes and a team can commit.
type Config struct {
	Version int    `json:"version"`
	OnStop  string `json:"on_stop"`            // "remind" (default) or "off": end-of-task reminder to test changes
	Base    string `json:"base,omitempty"`     // ref to compare changes against; empty = merge-base with main
	Compose string `json:"compose,omitempty"`  // compose file for qa_env
	BaseURL string `json:"base_url,omitempty"` // where the API runs locally, for qa_api_probe
	AppURL  string `json:"app_url,omitempty"`  // where the web UI runs locally, for E2E and smoke checks
	Release Gates  `json:"release"`
}

// Gates are the release sign-off rules.
type Gates struct {
	MinDiffCoverage float64 `json:"min_diff_coverage"` // % of changed lines since the last release that tests run (default 70)
	MaxCoverageDrop float64 `json:"max_coverage_drop"` // allowed drop in a project's coverage vs the baseline, points (default 1)
	AllowBreaking   bool    `json:"allow_breaking"`    // breaking contract changes are a risk instead of a blocker
	BlockOnFlaky    bool    `json:"block_on_flaky"`    // flaky tests block instead of being a risk
}

// WithDefaults fills unset gates.
func (g Gates) WithDefaults() Gates {
	if g.MinDiffCoverage == 0 {
		g.MinDiffCoverage = 70
	}
	if g.MaxCoverageDrop == 0 {
		g.MaxCoverageDrop = 1
	}
	return g
}

// ProjectSnap is one project's numbers at baseline time.
type ProjectSnap struct {
	Coverage float64 `json:"coverage"` // -1 unknown
	Passed   int     `json:"passed"`
	Failed   int     `json:"failed"`
	Ran      bool    `json:"ran"`
}

// Baseline is the result of the last full QA run.
type Baseline struct {
	Created  string                 `json:"created"`
	Commits  map[string]string      `json:"commits"` // repo -> HEAD at baseline time
	Projects map[string]ProjectSnap `json:"projects"`
	Files    map[string]float64     `json:"files"` // source file -> line coverage %
	API      map[string]string      `json:"api"`   // spec -> "3/5"
}

// Hooks is bookkeeping so reminders aren't repeated.
type Hooks struct {
	LastRunHash    string `json:"last_run_hash,omitempty"`
	LastRunAt      string `json:"last_run_at,omitempty"`
	LastRemindHash string `json:"last_remind_hash,omitempty"`
}

// Find walks up from dir to the folder that holds .breakwater/config.json.
func Find(dir string) (string, bool) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", false
	}
	for d := abs; ; {
		if _, err := os.Stat(filepath.Join(d, Dir, "config.json")); err == nil {
			return d, true
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", false
		}
		d = parent
	}
}

func path(root, name string) string { return filepath.Join(root, Dir, name) }

func read(root, name string, v any) bool {
	data, err := os.ReadFile(path(root, name))
	return err == nil && json.Unmarshal(data, v) == nil
}

func write(root, name string, v any) error {
	if err := os.MkdirAll(filepath.Join(root, Dir), 0o755); err != nil {
		return err
	}
	// local results and hook state stay out of git; config.json can be shared by the team
	ignore := filepath.Join(root, Dir, ".gitignore")
	if _, err := os.Stat(ignore); err != nil {
		_ = os.WriteFile(ignore, []byte("baseline.json\nstate.json\n"), 0o644)
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path(root, name+".tmp")
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path(root, name))
}

// LoadConfig reads config.json; ok is false when the workspace isn't set up.
func LoadConfig(root string) (Config, bool) {
	var c Config
	if !read(root, "config.json", &c) {
		return Config{OnStop: "remind"}, false
	}
	if c.OnStop == "" {
		c.OnStop = "remind"
	}
	return c, true
}

// SaveConfig writes config.json.
func SaveConfig(root string, c Config) error {
	if c.Version == 0 {
		c.Version = 1
	}
	if c.OnStop == "" {
		c.OnStop = "remind"
	}
	return write(root, "config.json", c)
}

// LoadBaseline reads baseline.json.
func LoadBaseline(root string) (Baseline, bool) {
	var b Baseline
	return b, read(root, "baseline.json", &b)
}

// SaveBaseline writes baseline.json.
func SaveBaseline(root string, b Baseline) error {
	if b.Created == "" {
		b.Created = time.Now().Format("2006-01-02 15:04")
	}
	return write(root, "baseline.json", b)
}

// LoadHooks reads state.json.
func LoadHooks(root string) Hooks {
	var h Hooks
	read(root, "state.json", &h)
	return h
}

// SaveHooks writes state.json.
func SaveHooks(root string, h Hooks) error { return write(root, "state.json", h) }
