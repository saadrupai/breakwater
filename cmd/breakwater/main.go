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
	"time"

	"github.com/saadrupai/breakwater/internal/env"
	"github.com/saadrupai/breakwater/internal/inventory"
	"github.com/saadrupai/breakwater/internal/license"
	"github.com/saadrupai/breakwater/internal/mcp"
	"github.com/saadrupai/breakwater/internal/risk"
	"github.com/saadrupai/breakwater/internal/run"
	"github.com/saadrupai/breakwater/internal/scan"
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
	"qa_run_tests, qa_mutate and qa_test_plan with run=true execute project code: use them when the user wants tests run. " +
	"Breakwater never changes the user's files; show every test file to the user before writing it."

// hookCmd implements Claude Code hooks. "pre-write" asks the user before any test file is written
// or edited, so every generated test is reviewed one file at a time.
func hookCmd(args []string, in io.Reader, stdout io.Writer) int {
	if len(args) == 0 || args[0] != "pre-write" {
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
		if st.Pro() {
			c := st.Claims
			fmt.Fprintf(stdout, "Breakwater %s · %s · %d seat(s) · valid through %s\n", c.Plan, c.Subject, c.Seats, c.Expires)
			return 0
		}
		fmt.Fprintln(stdout, "Breakwater free plan: scan, risk map, coverage and test runs. Pro adds test plans, mutation testing and API testing.")
		if st.Problem != "" {
			fmt.Fprintf(stdout, "License found in %s but not usable: %s\n", st.Source, st.Problem)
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
