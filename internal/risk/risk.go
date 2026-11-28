// Package risk ranks source files by how likely a bug there is to hurt: size, recent change,
// missing tests, and sensitive areas such as money, auth and data migrations.
package risk

import (
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/saadrupai/breakwater/internal/inventory"
)

// Levels.
const (
	High   = "high"
	Medium = "medium"
	Low    = "low"
)

// ChurnDays is the window for "changed recently".
const ChurnDays = 90

// Item is one ranked file.
type Item struct {
	Path     string   `json:"path"`
	Project  string   `json:"project"`
	Lines    int      `json:"lines"`
	Churn    int      `json:"churn"` // commits touching the file in the last ChurnDays
	Tested   string   `json:"tested"`
	Coverage *float64 `json:"coverage,omitempty"` // measured line coverage, percent
	Areas    []string `json:"areas"`              // sensitive areas detected
	Score    float64  `json:"score"`
	Level    string   `json:"level"`
	Reasons  []string `json:"reasons"`
}

// ChurnFunc returns commit counts per file (paths relative to repoDir) over the last days.
type ChurnFunc func(repoDir string, days int) map[string]int

// areas maps a sensitive area to words that suggest it, matched in the path and the code.
var areas = []struct {
	name  string
	words []string
}{
	{"money", []string{"payment", "charge", "refund", "invoice", "billing", "wallet", "payout", "balance", "currency", "price", "tax", "checkout", "ledger"}},
	{"auth", []string{"auth", "login", "password", "token", "session", "permission", "oauth", "jwt", "credential"}},
	{"data", []string{"migration", "migrate", "schema", "transaction", "delete from", "drop table"}},
	{"concurrency", []string{"sync.mutex", "goroutine", "go func", "lock(", "threading", "asyncio.gather", "promise.all"}},
}

// Rank scores every source file in the inventories, highest risk first.
func Rank(root string, invs []inventory.Inventory, churn ChurnFunc) []Item {
	counts := churnByPath(root, invs, churn)
	var items []Item
	for _, inv := range invs {
		for _, f := range inv.Sources {
			it := Item{Path: f.Path, Project: inv.Project.Name, Lines: f.Lines, Churn: counts[f.Path], Tested: f.Tested, Coverage: f.Coverage}
			it.Areas = detectAreas(root, f.Path, inv.Project.Path)
			score(&it)
			items = append(items, it)
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Score != items[j].Score {
			return items[i].Score > items[j].Score
		}
		return items[i].Path < items[j].Path
	})
	return items
}

func score(it *Item) {
	size := math.Log2(float64(it.Lines)+1) * 10
	change := 1 + math.Min(float64(it.Churn), 20)/5
	tests := map[string]float64{inventory.None: 1, inventory.Package: 0.4, inventory.Direct: 0.25}[it.Tested]
	untested := it.Tested == inventory.None
	if it.Coverage != nil { // measured coverage beats guessing from file names
		tests = math.Max(0.15, 1-0.85*(*it.Coverage)/100)
		untested = *it.Coverage == 0
	}
	sensitive := 1 + 0.5*float64(len(it.Areas))
	it.Score = math.Round(size*change*tests*sensitive*10) / 10

	switch {
	case (untested && len(it.Areas) > 0) || it.Score >= 100:
		it.Level = High
	case untested || it.Score >= 40:
		it.Level = Medium
	default:
		it.Level = Low
	}
	switch {
	case it.Coverage != nil && *it.Coverage == 0:
		it.Reasons = append(it.Reasons, "0% line coverage")
	case it.Coverage != nil:
		it.Reasons = append(it.Reasons, fmt.Sprintf("%.0f%% line coverage", *it.Coverage))
	case it.Tested == inventory.None:
		it.Reasons = append(it.Reasons, "no tests")
	case it.Tested == inventory.Package:
		it.Reasons = append(it.Reasons, "only package-level tests")
	}
	if it.Churn == 1 {
		it.Reasons = append(it.Reasons, fmt.Sprintf("1 commit in %d days", ChurnDays))
	} else if it.Churn > 1 {
		it.Reasons = append(it.Reasons, fmt.Sprintf("%d commits in %d days", it.Churn, ChurnDays))
	}
	if it.Lines >= 200 {
		it.Reasons = append(it.Reasons, fmt.Sprintf("%d lines", it.Lines))
	}
	for _, a := range it.Areas {
		it.Reasons = append(it.Reasons, "touches "+a)
	}
}

var areaRE = func() []*regexp.Regexp {
	out := make([]*regexp.Regexp, len(areas))
	for i, a := range areas {
		var alts []string
		for _, w := range a.words {
			q := regexp.QuoteMeta(w)
			if unicode.IsLetter(rune(w[0])) {
				q = `\b` + q // "blocks(" must not match "lock("
			}
			if unicode.IsLetter(rune(w[len(w)-1])) {
				// whole words with common endings: "charges" yes, "syntax"/"taxonomy" no
				q += `(?:s|es|d|ed|ing|er|ers)?\b`
			}
			alts = append(alts, q)
		}
		out[i] = regexp.MustCompile(strings.Join(alts, "|"))
	}
	return out
}()

// detectAreas looks at the file's path inside its project (so a repo named "billing" doesn't
// make every file "money") and at its code.
func detectAreas(root, rel, projectPath string) []string {
	inProject := rel
	if projectPath != "." && projectPath != "" {
		inProject = strings.TrimPrefix(rel, projectPath+"/")
	}
	text := splitWords(inProject)
	if data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel))); err == nil {
		if len(data) > 256*1024 {
			data = data[:256*1024]
		}
		text += "\n" + splitWords(string(data))
	}
	var found []string
	for i, a := range areas {
		if areaRE[i].MatchString(text) {
			found = append(found, a.name)
		}
	}
	return found
}

// splitWords lowercases s and breaks camelCase and snake_case apart, so ProcessPayment and
// process_payment both read as "process payment".
func splitWords(s string) string {
	var b strings.Builder
	b.Grow(len(s) + len(s)/8)
	prev := rune(0)
	for _, r := range s {
		if unicode.IsUpper(r) && unicode.IsLower(prev) {
			b.WriteByte(' ')
		}
		if r == '_' {
			r = ' '
		}
		b.WriteRune(unicode.ToLower(r))
		prev = r
	}
	return b.String()
}

// churnByPath asks each git repo that holds a project for its recent history and keys the
// counts by workspace-relative path. Repos are visited once even if they hold many projects.
func churnByPath(root string, invs []inventory.Inventory, churn ChurnFunc) map[string]int {
	out := map[string]int{}
	if churn == nil {
		return out
	}
	seen := map[string]bool{}
	for _, inv := range invs {
		repo := gitRoot(filepath.Join(root, filepath.FromSlash(inv.Project.Path)))
		if repo == "" || seen[repo] {
			continue
		}
		seen[repo] = true
		for p, n := range churn(repo, ChurnDays) {
			rel, err := filepath.Rel(root, filepath.Join(repo, filepath.FromSlash(p)))
			if err != nil || strings.HasPrefix(rel, "..") {
				continue
			}
			out[filepath.ToSlash(rel)] += n
		}
	}
	return out
}

// gitRoot walks up from dir to the nearest folder holding .git, "" if none.
func gitRoot(dir string) string {
	for d := dir; ; {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		parent := filepath.Dir(d)
		if parent == d {
			return ""
		}
		d = parent
	}
}

// GitChurn counts commits per file with `git log`. Read-only; any git problem means no data.
func GitChurn(repoDir string, days int) map[string]int {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	since := time.Now().AddDate(0, 0, -days).Format("2006-01-02")
	out, err := exec.CommandContext(ctx, "git", "-C", repoDir, "log", "--since="+since, "--name-only", "--format=", "--no-renames").Output()
	if err != nil {
		return nil
	}
	counts := map[string]int{}
	for _, line := range strings.Split(string(out), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			counts[line]++
		}
	}
	return counts
}
