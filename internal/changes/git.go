// Package changes finds what changed (from git) and which tests are affected, so only those run.
package changes

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// File is one changed file.
type File struct {
	Path   string `json:"path"`   // workspace-relative
	Status string `json:"status"` // modified, added, deleted, untracked
	Lines  []int  `json:"lines"`  // changed line numbers in the new file; nil means the whole file is new
	Repo   string `json:"repo"`   // workspace-relative repo root
}

// Set is everything that changed across the workspace's repos.
type Set struct {
	Files []File            `json:"files"`
	Bases map[string]string `json:"bases"` // repo -> base commit (or "HEAD" for uncommitted only)
}

func git(dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...).Output()
	return string(out), err
}

// ResolveBase picks what to compare against: the given ref, else the merge-base with the main
// branch, else HEAD (only uncommitted changes).
func ResolveBase(repo, want string) string {
	if want != "" {
		if out, err := git(repo, "rev-parse", "--verify", "--quiet", want+"^{commit}"); err == nil {
			return strings.TrimSpace(out)
		}
	}
	head, _ := git(repo, "rev-parse", "HEAD")
	head = strings.TrimSpace(head)
	for _, cand := range []string{"origin/main", "origin/master", "main", "master", "origin/develop", "develop"} {
		if _, err := git(repo, "rev-parse", "--verify", "--quiet", cand); err != nil {
			continue
		}
		mb, err := git(repo, "merge-base", "HEAD", cand)
		if err != nil {
			continue
		}
		if mb = strings.TrimSpace(mb); mb != "" && mb != head {
			return mb
		}
		break
	}
	return "HEAD"
}

var hunkRE = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@`)

// Detect lists changed files in each repo (absolute paths) relative to its base. bases may
// pre-set a base per repo (workspace-relative repo path), e.g. from a saved baseline.
func Detect(wsRoot string, repos []string, bases map[string]string) Set {
	set := Set{Bases: map[string]string{}}
	for _, repo := range repos {
		rel, _ := filepath.Rel(wsRoot, repo)
		rel = filepath.ToSlash(rel)
		base := ResolveBase(repo, bases[rel])
		set.Bases[rel] = base
		toWS := func(p string) string {
			if rel == "." {
				return p
			}
			return rel + "/" + p
		}
		// tracked changes: committed since base plus uncommitted (diff base against the working tree)
		out, err := git(repo, "diff", "-U0", "--no-color", "--no-renames", "--no-ext-diff", base)
		if err == nil {
			for _, f := range parseDiff(out) {
				f.Path, f.Repo = toWS(f.Path), rel
				if !ownFile(f.Path) {
					set.Files = append(set.Files, f)
				}
			}
		}
		if un, err := git(repo, "ls-files", "--others", "--exclude-standard"); err == nil {
			for _, p := range strings.Split(strings.TrimSpace(un), "\n") {
				if p != "" && !ownFile(toWS(p)) {
					set.Files = append(set.Files, File{Path: toWS(p), Status: "untracked", Repo: rel})
				}
			}
		}
	}
	sort.Slice(set.Files, func(i, j int) bool { return set.Files[i].Path < set.Files[j].Path })
	return set
}

// ownFile is Breakwater's own state folder, which is never "your change".
func ownFile(p string) bool {
	return strings.HasPrefix(p, ".breakwater/") || strings.Contains(p, "/.breakwater/")
}

func parseDiff(out string) []File {
	var files []File
	var cur *File
	sc := bufio.NewScanner(strings.NewReader(out))
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	oldPath := ""
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "diff --git "):
			if cur != nil {
				files = append(files, *cur)
			}
			cur, oldPath = nil, ""
		case strings.HasPrefix(line, "--- "):
			oldPath = strings.TrimPrefix(strings.TrimPrefix(line, "--- "), "a/")
		case strings.HasPrefix(line, "+++ "):
			p := strings.TrimPrefix(line, "+++ ")
			if p == "/dev/null" {
				cur = &File{Path: oldPath, Status: "deleted"}
				continue
			}
			status := "modified"
			if oldPath == "/dev/null" {
				status = "added"
			}
			cur = &File{Path: strings.TrimPrefix(p, "b/"), Status: status, Lines: []int{}}
		case strings.HasPrefix(line, "@@") && cur != nil && cur.Status != "deleted":
			m := hunkRE.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			start, _ := strconv.Atoi(m[1])
			count := 1
			if m[2] != "" {
				count, _ = strconv.Atoi(m[2])
			}
			for n := start; n < start+count; n++ {
				cur.Lines = append(cur.Lines, n)
			}
		}
	}
	if cur != nil {
		files = append(files, *cur)
	}
	for i := range files {
		if files[i].Status == "added" {
			files[i].Lines = nil // whole file is new
		}
	}
	return files
}

// Hash identifies a change set (paths, changed line counts and modification times), so a
// reminder isn't repeated for the same changes but is shown again after new edits.
func (s Set) Hash(wsRoot string) string {
	var b strings.Builder
	for _, f := range s.Files {
		b.WriteString(f.Path)
		b.WriteString(":")
		b.WriteString(strconv.Itoa(len(f.Lines)))
		if st, err := os.Stat(filepath.Join(wsRoot, filepath.FromSlash(f.Path))); err == nil {
			b.WriteString("@" + strconv.FormatInt(st.ModTime().UnixNano(), 36))
		}
		b.WriteString(";")
	}
	h := uint64(1469598103934665603)
	for _, c := range []byte(b.String()) {
		h = (h ^ uint64(c)) * 1099511628211
	}
	return strconv.FormatUint(h, 16)
}

// QuickRepos finds the git repos of a workspace cheaply (for hooks): the repo holding the root,
// plus repos in folders up to two levels down (a folder of microservice repos).
func QuickRepos(root string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(dir string) {
		if out2, err := git(dir, "rev-parse", "--show-toplevel"); err == nil {
			top := filepath.Clean(strings.TrimSpace(out2))
			if !seen[top] {
				seen[top] = true
				out = append(out, top)
			}
		}
	}
	add(root)
	for _, pattern := range []string{"*/.git", "*/*/.git"} {
		matches, _ := filepath.Glob(filepath.Join(root, pattern))
		for _, m := range matches {
			add(filepath.Dir(m))
		}
	}
	sort.Strings(out)
	return out
}

// CodeOnly keeps changed source files (by extension), skipping Breakwater's own folder.
func (s Set) CodeOnly() Set {
	out := Set{Bases: s.Bases}
	for _, f := range s.Files {
		if hasCodeExt(f.Path) && !strings.HasPrefix(f.Path, ".breakwater/") && !strings.Contains(f.Path, "/.breakwater/") {
			out.Files = append(out.Files, f)
		}
	}
	return out
}

// ShowAt returns a file's content at a commit ("" if it didn't exist).
func ShowAt(repo, commit, relInRepo string) (string, bool) {
	if commit == "" {
		commit = "HEAD"
	}
	out, err := git(repo, "show", commit+":"+filepath.ToSlash(relInRepo))
	return out, err == nil
}

// ShowHead returns the repo's current commit.
func ShowHead(repo string) (string, bool) {
	out, err := git(repo, "rev-parse", "HEAD")
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(out), true
}

// PickBases decides, per repo, what to compare against: an explicit ref, the configured ref, or
// (when sitting on main itself) the commit of the last full QA run. Otherwise ResolveBase picks
// the merge-base with main.
func PickBases(root string, repos []string, override, configured string, baselineCommits map[string]string) map[string]string {
	bases := map[string]string{}
	for _, repo := range repos {
		rel, _ := filepath.Rel(root, repo)
		rel = filepath.ToSlash(rel)
		switch {
		case override != "":
			bases[rel] = override
		case configured != "":
			bases[rel] = configured
		case baselineCommits[rel] != "" && ResolveBase(repo, "") == "HEAD":
			bases[rel] = baselineCommits[rel]
		}
	}
	return bases
}

// LastTag returns the most recent tag reachable from HEAD ("" if none).
func LastTag(repo string) string {
	out, err := git(repo, "describe", "--tags", "--abbrev=0")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}
