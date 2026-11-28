package coverage

import (
	"path/filepath"
	"strings"
)

// Match maps a report's file entries onto known source files (workspace-relative paths).
// Reports name files in many ways: absolute paths, paths relative to the project or to a
// declared source root, Go import paths (module/pkg/file.go) or Java package paths
// (com/acme/X.java for src/main/java/com/acme/X.java). Exact matches win; otherwise the
// longest unique matching path suffix is used.
func Match(rep *Report, root, projectPath string, sources []string) map[string]FileCov {
	out := map[string]FileCov{}
	if rep == nil {
		return out
	}
	exact := map[string]string{}
	byBase := map[string][]string{}
	for _, s := range sources {
		exact[s] = s
		byBase[filepath.Base(s)] = append(byBase[filepath.Base(s)], s)
	}
	rootAbs, _ := filepath.Abs(root)
	for _, f := range rep.Files {
		p := filepath.ToSlash(f.Path)
		target := ""
		for _, cand := range candidates(p, rootAbs, projectPath, rep.Roots) {
			if s, ok := exact[cand]; ok {
				target = s
				break
			}
		}
		if target == "" {
			target = bySuffix(p, byBase[filepath.Base(p)])
		}
		if target == "" {
			continue
		}
		prev, seen := out[target]
		if !seen || f.Total > prev.Total {
			fc := f
			fc.Path = target
			out[target] = fc
		}
	}
	return out
}

func candidates(p, rootAbs, projectPath string, roots []string) []string {
	var out []string
	add := func(abs string) {
		if rel, err := filepath.Rel(rootAbs, abs); err == nil && !strings.HasPrefix(rel, "..") {
			out = append(out, filepath.ToSlash(rel))
		}
	}
	if filepath.IsAbs(filepath.FromSlash(p)) {
		add(filepath.FromSlash(p))
		return out
	}
	proj := filepath.Join(rootAbs, filepath.FromSlash(projectPath))
	add(filepath.Join(proj, filepath.FromSlash(p)))
	for _, r := range roots {
		if filepath.IsAbs(r) {
			add(filepath.Join(r, filepath.FromSlash(p)))
		} else {
			add(filepath.Join(proj, filepath.FromSlash(r), filepath.FromSlash(p)))
		}
	}
	return out
}

// bySuffix picks the candidate sharing the longest trailing path with p, if it is unique.
func bySuffix(p string, cands []string) string {
	best, bestLen, tie := "", 0, false
	pp := strings.Split(p, "/")
	for _, c := range cands {
		cp := strings.Split(c, "/")
		n := 0
		for n < len(pp) && n < len(cp) && pp[len(pp)-1-n] == cp[len(cp)-1-n] {
			n++
		}
		switch {
		case n > bestLen:
			best, bestLen, tie = c, n, false
		case n == bestLen && n > 0:
			tie = true
		}
	}
	if tie || bestLen == 0 {
		return ""
	}
	return best
}
