// Command breakwater scans a workspace and writes a QA report.
//
//	breakwater scan [dir] [--run] [--json] [--top N] [--out FILE]
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/saadrupai/breakwater/internal/changes"
	"github.com/saadrupai/breakwater/internal/env"
	"github.com/saadrupai/breakwater/internal/inventory"
	"github.com/saadrupai/breakwater/internal/license"
	"github.com/saadrupai/breakwater/internal/mcp"
	"github.com/saadrupai/breakwater/internal/risk"
	"github.com/saadrupai/breakwater/internal/run"
	"github.com/saadrupai/breakwater/internal/scan"
	"github.com/saadrupai/breakwater/internal/state"
	"github.com/saadrupai/breakwater/internal/tools"
)

var version = "0.1.0-dev"

func main() {
	os.Exit(cli(os.Args[1:], os.Stdout, os.Stderr))
}

func cli(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	switch args[0] {
	case "version", "--version", "-v":
		fmt.Fprintln(stdout, "breakwater", version)
		return 0
	case "scan":
		return scanCmd(args[1:], stdout, stderr)
	case "mcp":
		return mcpCmd(args[1:], os.Stdin, stdout, stderr)
	case "hook":
		return hookCmd(args[1:], os.Stdin, stdout)
	case "license":
		return licenseCmd(args[1:], stdout, stderr)
	case "trial":
		t, err := license.StartTrial(time.Now())
		if err != nil {
			fmt.Fprintln(stderr, "breakwater:", err)
			if license.PricingURL != "" {
				fmt.Fprintln(stderr, "Plans:", license.PricingURL)
			}
			return 1
		}
		fmt.Fprintf(stdout, "Breakwater Pro trial started: every feature is unlocked until %s (%d days). No signup, no card.\nTry /qa-changed, /qa-tests <file>, /qa-api, /qa-e2e, /qa-bugs and /qa-release in Claude Code.\n", t.Expires, license.TrialDays)
		return 0
	case "help", "--help", "-h":
		usage(stdout)
		return 0
	}
	fmt.Fprintf(stderr, "breakwater: unknown command %q\n", args[0])
	usage(stderr)
	return 2
}

func usage(w io.Writer) {
	fmt.Fprint(w, `Breakwater: a senior QA for any codebase.

Usage:
  breakwater scan [dir] [flags]   scan a workspace (default: current folder) and print a QA report
  breakwater mcp [--workspace DIR] run as an MCP server over stdio (for Claude Code, Cursor, …)
  breakwater trial                 start a free 14-day Pro trial (once per machine)
  breakwater license [status|activate KEY|deactivate]
  breakwater version

Flags for scan:
  --run        also run each project's test suite (executes the project's code)
  --json       print JSON instead of Markdown
  --top N      how many risky files to list (default 15)
  --out FILE   write the report to FILE instead of stdout
`)
}

func scanCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	fs.SetOutput(stderr)
	doRun := fs.Bool("run", false, "run each project's test suite")
	asJSON := fs.Bool("json", false, "print JSON")
	top := fs.Int("top", 15, "risky files to list")
	out := fs.String("out", "", "write the report to a file")
	dir := "."
	// Allow the folder before or after the flags.
	if len(args) > 0 && len(args[0]) > 0 && args[0][0] != '-' {
		dir, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		fmt.Fprintf(stderr, "breakwater: %s is not a folder\n", dir)
		return 2
	}

	res, err := scan.Do(scan.Options{
		Dir: dir, Run: *doRun, Churn: risk.GitChurn, Runner: run.Runner{Exec: run.RealExec},
		Progress: func(msg string) { fmt.Fprintln(stderr, msg) },
	})
	if err != nil {
		fmt.Fprintln(stderr, "breakwater:", err)
		return 1
	}
	rep := res.Report
	var body []byte
	if *asJSON {
		body, err = json.MarshalIndent(rep, "", "  ")
		if err != nil {
			fmt.Fprintln(stderr, "breakwater:", err)
			return 1
		}
		body = append(body, '\n')
	} else {
		body = []byte(rep.Markdown(*top))
	}
	if *out != "" {
		if err := os.WriteFile(*out, body, 0o644); err != nil {
			fmt.Fprintln(stderr, "breakwater:", err)
			return 1
		}
		fmt.Fprintf(stderr, "report written to %s\n", *out)
		return 0
	}
	_, _ = stdout.Write(body)
	return 0
}

func mcpCmd(args []string, in io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	wsFlag := fs.String("workspace", "", "workspace root (default: $BREAKWATER_WORKSPACE, else the current folder)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	root := *wsFlag
	if root == "" {
		root = os.Getenv("BREAKWATER_WORKSPACE")
	}
	if root == "" {
		root = "."
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		fmt.Fprintln(stderr, "breakwater:", err)
		return 1
	}
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		fmt.Fprintf(stderr, "breakwater: workspace %s is not a folder\n", abs)
		return 2
	}
	srv := mcp.NewServer("breakwater", version, instructions, tools.All(tools.Config{Root: abs, Churn: risk.GitChurn, Runner: run.Runner{Exec: run.RealExec},
		License: func() license.Status { return license.Current(time.Now()) }, Env: &env.Manager{Exec: run.RealExec}}))
	if err := srv.Serve(in, stdout); err != nil {
		fmt.Fprintln(stderr, "breakwater:", err)
		return 1
	}
	return 0
}

const instructions = "Breakwater is a senior QA for this workspace. Start with qa_scan for the overview, " +
	"use qa_risks and qa_untested to decide what to test first, qa_test_plan before writing tests for a file, and qa_mutate afterwards to prove the tests catch bugs. " +
	"For APIs: qa_api shows which endpoints are tested, qa_env starts a throwaway environment, qa_api_probe tests a running local server against its contract. " +
	"Day to day: qa_init once, then qa_changes / qa_test_changes to test only what changed, and qa_contracts when an API contract changes. Consumer Pact files: qa_pact checks them against the provider OpenAPI contract, qa_pact_verify replays them against a local provider. " +
	"Web UIs: qa_e2e, qa_e2e_run, qa_smoke. Failures: qa_bugs writes reproducible reports. Releases: qa_release gives GO / GO WITH RISKS / NO-GO. " +
	"qa_run_tests, qa_mutate and qa_test_plan with run=true execute project code: use them when the user wants tests run. " +
	"Breakwater never changes the user's files; show every test file to the user before writing it."

// hookCmd implements Claude Code hooks. "pre-write" asks the user before any test file is written
// or edited, so every generated test is reviewed one file at a time.
func hookCmd(args []string, in io.Reader, stdout io.Writer) int {
	if len(args) == 0 {
		return 0
	}
	switch args[0] {
	case "session-start":
		return sessionStartHook(in, stdout)
	case "stop":
		return stopHook(in, stdout)
	case "pre-write":
	default:
		return 0 // unknown hooks never block
	}
	var ev struct {
		ToolName  string `json:"tool_name"`
		ToolInput struct {
			FilePath     string `json:"file_path"`
			Path         string `json:"path"`
			NotebookPath string `json:"notebook_path"`
		} `json:"tool_input"`
	}
	if err := json.NewDecoder(in).Decode(&ev); err != nil {
		return 0
	}
	path := ev.ToolInput.FilePath
	if path == "" {
		path = ev.ToolInput.Path
	}
	if path == "" {
		path = ev.ToolInput.NotebookPath
	}
	if path == "" || !inventory.LooksLikeTest(path) {
		return 0
	}
	out := map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName":            "PreToolUse",
		"permissionDecision":       "ask",
		"permissionDecisionReason": "Breakwater: review this test file before it is written (" + filepath.Base(path) + ").",
	}}
	_ = json.NewEncoder(stdout).Encode(out)
	return 0
}

func licenseCmd(args []string, stdout, stderr io.Writer) int {
	action := "status"
	if len(args) > 0 {
		action = args[0]
	}
	switch action {
	case "status":
		st := license.Current(time.Now())
		if st.Plan == license.Trial {
			fmt.Fprintf(stdout, "Breakwater Pro trial · every feature unlocked through %s\n", st.Claims.Expires)
			return 0
		}
		if st.Pro() {
			c := st.Claims
			fmt.Fprintf(stdout, "Breakwater %s · %s · %d seat(s) · valid through %s\n", c.Plan, c.Subject, c.Seats, c.Expires)
			return 0
		}
		fmt.Fprintln(stdout, "Breakwater free plan: scan, risk map, coverage in every language, test runs, API and E2E coverage, change detection.")
		fmt.Fprintln(stdout, "Pro adds: testing only what changed with diff coverage, tests proven by mutation testing, API probing, E2E runs, bug reports and release sign-off.")
		if st.Problem != "" {
			fmt.Fprintf(stdout, "Note: %s\n", st.Problem)
		}
		if _, used := license.ReadTrial(); !used {
			fmt.Fprintln(stdout, "Start a free 14-day Pro trial: breakwater trial")
		}
		if license.PricingURL != "" {
			fmt.Fprintln(stdout, "Plans:", license.PricingURL)
		}
		return 0
	case "activate":
		if len(args) < 2 {
			fmt.Fprintln(stderr, "usage: breakwater license activate KEY")
			return 2
		}
		c, err := license.Activate(args[1], time.Now())
		if err != nil {
			fmt.Fprintln(stderr, "breakwater:", err)
			return 1
		}
		fmt.Fprintf(stdout, "Activated Breakwater %s for %s, valid through %s (saved to %s)\n", c.Plan, c.Subject, c.Expires, license.File())
		return 0
	case "deactivate":
		if err := os.Remove(license.File()); err != nil && !os.IsNotExist(err) {
			fmt.Fprintln(stderr, "breakwater:", err)
			return 1
		}
		fmt.Fprintln(stdout, "License removed from this machine.")
		return 0
	}
	fmt.Fprintf(stderr, "breakwater: unknown license command %q\n", action)
	return 2
}

type hookInput struct {
	Cwd            string `json:"cwd"`
	StopHookActive bool   `json:"stop_hook_active"`
}

func readHookInput(in io.Reader) hookInput {
	var h hookInput
	_ = json.NewDecoder(in).Decode(&h)
	if h.Cwd == "" {
		h.Cwd, _ = os.Getwd()
	}
	return h
}

// changedCode returns code files changed in the workspace, using the same bases as qa_changes.
func changedCode(root string) changes.Set {
	cfg, _ := state.LoadConfig(root)
	bl, _ := state.LoadBaseline(root)
	repos := changes.QuickRepos(root)
	return changes.Detect(root, repos, changes.PickBases(root, repos, "", cfg.Base, bl.Commits)).CodeOnly()
}

func names(set changes.Set, n int) string {
	var out []string
	for i, f := range set.Files {
		if i == n {
			out = append(out, fmt.Sprintf("+%d more", len(set.Files)-n))
			break
		}
		out = append(out, f.Path)
	}
	return strings.Join(out, ", ")
}

var projectMarkers = []string{"go.mod", "package.json", "pyproject.toml", "setup.py", "requirements.txt", "pom.xml", "build.gradle", "build.gradle.kts", "Cargo.toml", "composer.json", "Gemfile", "mix.exs", "pubspec.yaml", "Package.swift", "CMakeLists.txt", "build.sbt"}

func looksLikeCode(dir string) bool {
	for _, m := range projectMarkers {
		if _, err := os.Stat(filepath.Join(dir, m)); err == nil {
			return true
		}
		if matches, _ := filepath.Glob(filepath.Join(dir, "*", m)); len(matches) > 0 {
			return true
		}
	}
	if matches, _ := filepath.Glob(filepath.Join(dir, "*.sln")); len(matches) > 0 {
		return true
	}
	return false
}

// sessionStartHook adds one line of QA status to a new Claude Code session.
func sessionStartHook(in io.Reader, stdout io.Writer) int {
	h := readHookInput(in)
	root, ok := state.Find(h.Cwd)
	var msg string
	switch {
	case ok:
		bl, has := state.LoadBaseline(root)
		set := changedCode(root)
		msg = "Breakwater: "
		if has {
			cov := []string{}
			for name, p := range bl.Projects {
				if p.Coverage >= 0 {
					cov = append(cov, fmt.Sprintf("%s %.0f%%", name, p.Coverage))
				}
			}
			sortStrings(cov)
			msg += "baseline from " + bl.Created
			if len(cov) > 0 {
				msg += " (coverage: " + strings.Join(firstNames(cov, 4), ", ") + ")"
			}
			msg += ". "
		} else {
			msg += "set up, but no baseline yet (run /qa-init). "
		}
		if len(set.Files) > 0 {
			msg += fmt.Sprintf("%d code files changed since the base: %s. Use /qa-changed to test only what changed.", len(set.Files), names(set, 4))
		} else {
			msg += "No code changes since the base."
		}
	case looksLikeCode(h.Cwd):
		msg = "Breakwater is installed but not set up for this workspace. /qa-init records a QA baseline (tests + coverage); afterwards /qa-changed tests only what you change."
	default:
		return 0
	}
	_ = json.NewEncoder(stdout).Encode(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "SessionStart", "additionalContext": msg}})
	return 0
}

// stopHook reminds, once per change set and without blocking, to test code changed in this task.
func stopHook(in io.Reader, stdout io.Writer) int {
	h := readHookInput(in)
	if h.StopHookActive {
		return 0
	}
	root, ok := state.Find(h.Cwd)
	if !ok {
		return 0
	}
	cfg, _ := state.LoadConfig(root)
	if cfg.OnStop != "remind" {
		return 0
	}
	set := changedCode(root)
	if len(set.Files) == 0 {
		return 0
	}
	hash := set.Hash(root)
	hs := state.LoadHooks(root)
	if hash == hs.LastRunHash || hash == hs.LastRemindHash {
		return 0
	}
	hs.LastRemindHash = hash
	_ = state.SaveHooks(root, hs)
	msg := fmt.Sprintf("Breakwater: %d code files changed and not tested since (%s). Run /qa-changed to test only what you touched.", len(set.Files), names(set, 3))
	_ = json.NewEncoder(stdout).Encode(map[string]any{"systemMessage": msg})
	return 0
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func firstNames(s []string, n int) []string {
	if len(s) > n {
		return append(append([]string{}, s[:n]...), fmt.Sprintf("+%d", len(s)-n))
	}
	return s
}
