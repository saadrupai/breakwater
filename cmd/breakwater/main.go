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
	"time"

	"github.com/saadrupai/breakwater/internal/detect"
	"github.com/saadrupai/breakwater/internal/inventory"
	"github.com/saadrupai/breakwater/internal/report"
	"github.com/saadrupai/breakwater/internal/risk"
	"github.com/saadrupai/breakwater/internal/run"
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
		return scan(args[1:], stdout, stderr)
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
  breakwater version

Flags for scan:
  --run        also run each project's test suite (executes the project's code)
  --json       print JSON instead of Markdown
  --top N      how many risky files to list (default 15)
  --out FILE   write the report to FILE instead of stdout
`)
}

func scan(args []string, stdout, stderr io.Writer) int {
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

	ws, err := detect.Scan(dir)
	if err != nil {
		fmt.Fprintln(stderr, "breakwater:", err)
		return 1
	}
	invs := inventory.Build(ws)
	risks := risk.Rank(ws.Root, invs, risk.GitChurn)
	var results map[string]run.Result
	if *doRun {
		results = map[string]run.Result{}
		runner := run.Runner{Exec: run.RealExec}
		for _, p := range ws.Projects {
			fmt.Fprintf(stderr, "running %s tests…\n", p.Name)
			results[p.Path] = runner.Run(ws.Root, p)
		}
	}
	rep := report.Build(ws, invs, risks, results, time.Now())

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
