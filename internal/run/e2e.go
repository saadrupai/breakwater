package run

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/saadrupai/breakwater/internal/detect"
)

// RunE2E runs a project's Playwright or Cypress suite. baseURL (optional) is passed the usual
// ways (BASE_URL, PLAYWRIGHT_BASE_URL, CYPRESS_BASE_URL); grep narrows to matching test titles.
func (r Runner) RunE2E(root string, p detect.Project, tool, baseURL, grep string) (res Result) {
	res = Result{Project: p.Name, Coverage: -1}
	dir := filepath.Join(root, filepath.FromSlash(p.Path))
	timeout := r.Timeout
	if timeout == 0 {
		timeout = 30 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	start := time.Now()
	defer func() { res.Duration = time.Since(start).Round(time.Millisecond).String() }()
	var env []string
	if baseURL != "" {
		env = []string{"BASE_URL=" + baseURL, "PLAYWRIGHT_BASE_URL=" + baseURL, "CYPRESS_BASE_URL=" + baseURL}
	}
	switch tool {
	case "playwright":
		if _, err := os.Stat(filepath.Join(dir, "node_modules", ".bin", "playwright")); err != nil {
			res.Detail = "Playwright is not installed in this project (npm i -D @playwright/test && npx playwright install)"
			return res
		}
		args := []string{"--no-install", "playwright", "test", "--reporter=json"}
		if grep != "" {
			args = append(args, "--grep", grep)
		}
		res.Command = "npx playwright test --reporter=json" + map[bool]string{true: " --grep " + grep, false: ""}[grep != ""]
		out, stderr, err := r.Exec(ctx, dir, env, "npx", args...)
		res.Ran, res.Detail = true, "per-test"
		if perr := parsePlaywright(out, dir, &res); perr != nil {
			exitOnly(&res, err, stderr)
		}
	case "cypress":
		if _, err := os.Stat(filepath.Join(dir, "node_modules", ".bin", "cypress")); err != nil {
			res.Detail = "Cypress is not installed in this project (npm i -D cypress)"
			return res
		}
		base := r.TempDir
		if base == "" {
			base = os.TempDir()
		}
		tmp, err := os.MkdirTemp(base, "breakwater-cy-*")
		if err != nil {
			res.Detail = err.Error()
			return res
		}
		defer os.RemoveAll(tmp)
		res.Command = "npx cypress run --reporter junit"
		_, stderr, runErr := r.Exec(ctx, dir, env, "npx", "--no-install", "cypress", "run", "--reporter", "junit",
			"--reporter-options", "mochaFile="+filepath.Join(tmp, "cy-[hash].xml")+",toConsole=false")
		res.Ran, res.Detail = true, "per-test"
		files, _ := filepath.Glob(filepath.Join(tmp, "*.xml"))
		ok := false
		for _, f := range files {
			if data, err := os.ReadFile(f); err == nil && parseJUnit(data, &res) == nil {
				ok = true
			}
		}
		if !ok {
			exitOnly(&res, runErr, stderr)
		}
		if len(res.Failures) > 0 {
			var shots []string
			_ = filepath.WalkDir(filepath.Join(dir, "cypress", "screenshots"), func(p string, d os.DirEntry, err error) error {
				if err == nil && !d.IsDir() && strings.HasSuffix(p, ".png") {
					if info, ierr := d.Info(); ierr == nil && !info.ModTime().Before(start.Add(-2*time.Second)) {
						shots = append(shots, p)
					}
				}
				return nil
			})
			if len(shots) > 0 {
				res.Evidence = map[string][]string{"screenshots (all failures)": shots}
			}
		}
	default:
		res.Detail = "no Playwright or Cypress setup found"
	}
	return res
}

type pwSuite struct {
	Title  string    `json:"title"`
	File   string    `json:"file"`
	Specs  []pwSpec  `json:"specs"`
	Suites []pwSuite `json:"suites"`
}

type pwSpec struct {
	Title string `json:"title"`
	File  string `json:"file"`
	Line  int    `json:"line"`
	Tests []struct {
		ProjectName string `json:"projectName"`
		Status      string `json:"status"` // expected, unexpected, flaky, skipped
		Results     []struct {
			Status string `json:"status"`
			Error  *struct {
				Message string `json:"message"`
				Stack   string `json:"stack"`
			} `json:"error"`
			Attachments []struct {
				Name string `json:"name"`
				Path string `json:"path"`
			} `json:"attachments"`
		} `json:"results"`
	} `json:"tests"`
}

// parsePlaywright reads `playwright test --reporter=json` output.
func parsePlaywright(out []byte, dir string, res *Result) error {
	start := strings.IndexByte(string(out), '{')
	if start < 0 {
		return fmt.Errorf("no JSON report")
	}
	var doc struct {
		Suites []pwSuite `json:"suites"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(out[start:], &doc); err != nil {
		return err
	}
	var walk func(s pwSuite, prefix string)
	walk = func(s pwSuite, prefix string) {
		title := strings.TrimSpace(prefix + " › " + s.Title)
		for _, sp := range s.Specs {
			for _, t := range sp.Tests {
				name := strings.Trim(title+" › "+sp.Title, " ›")
				if t.ProjectName != "" {
					name = "[" + t.ProjectName + "] " + name
				}
				file := sp.File
				if file == "" {
					file = s.File
				}
				if file != "" {
					name += fmt.Sprintf(" (%s:%d)", file, sp.Line)
				}
				switch t.Status {
				case "expected":
					res.Passed++
				case "flaky":
					res.Passed++
					res.Flaky = append(res.Flaky, name)
				case "skipped":
					res.Skipped++
				default:
					res.Failed++
					res.Failures = append(res.Failures, name)
					if n := len(t.Results); n > 0 {
						last := t.Results[n-1]
						if last.Error != nil {
							if res.Messages == nil {
								res.Messages = map[string]string{}
							}
							res.Messages[name] = trimOutput(stripANSI(last.Error.Message + "\n" + last.Error.Stack))
						}
						for _, a := range last.Attachments {
							if a.Path == "" {
								continue
							}
							if res.Evidence == nil {
								res.Evidence = map[string][]string{}
							}
							res.Evidence[name] = append(res.Evidence[name], a.Name+": "+a.Path)
						}
					}
				}
			}
		}
		for _, sub := range s.Suites {
			walk(sub, title)
		}
	}
	for _, s := range doc.Suites {
		walk(s, "")
	}
	if res.Passed+res.Failed+res.Skipped == 0 && len(doc.Errors) > 0 {
		res.Failed = 1
		res.Failures = []string{"suite error: " + stripANSI(doc.Errors[0].Message)}
	}
	return nil
}

func stripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && (s[j] < '@' || s[j] > '~') {
				j++
			}
			i = j
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
