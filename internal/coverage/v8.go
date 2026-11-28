package coverage

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf16"
)

// ParseV8Dir converts the raw coverage Node writes when NODE_V8_COVERAGE is set (one JSON file per
// process, any test runner) into line coverage for files under projectDir. Files whose code was
// rewritten before running (babel, ts-jest), so offsets don't match the file on disk, are skipped.
func ParseV8Dir(dir, projectDir string) (*Report, int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, 0, err
	}
	type script struct {
		URL       string `json:"url"`
		Functions []struct {
			Ranges []struct {
				Start int `json:"startOffset"`
				End   int `json:"endOffset"`
				Count int `json:"count"`
			} `json:"ranges"`
		} `json:"functions"`
	}
	ls := lineSet{}
	skipped := map[string]bool{}
	projAbs, _ := filepath.Abs(projectDir)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var doc struct {
			Result []script `json:"result"`
		}
		if json.Unmarshal(data, &doc) != nil {
			continue
		}
		for _, s := range doc.Result {
			path := fileURL(s.URL)
			if path == "" || !strings.HasPrefix(path, projAbs+string(filepath.Separator)) || strings.Contains(path, string(filepath.Separator)+"node_modules"+string(filepath.Separator)) {
				continue
			}
			src, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			lines, length := utf16Lines(string(src))
			type rng struct{ start, end, count int }
			var ranges []rng
			top := -1
			for _, f := range s.Functions {
				for _, r := range f.Ranges {
					ranges = append(ranges, rng{r.Start, r.End, r.Count})
					if r.Start == 0 && r.End > top {
						top = r.End
					}
				}
			}
			// Node's TypeScript type stripping keeps every position but appends
			// "//# sourceURL=<url>" at the end, so the script can be slightly longer than the file.
			appended := top > length && top-length <= len(s.URL)+32 && isTS(path)
			if top != length && !appended { // transpiled or wrapped: positions don't match the file on disk
				skipped[path] = true
				continue
			}
			// innermost range wins: sort by size so the first match is the smallest
			sort.Slice(ranges, func(i, j int) bool { return ranges[i].end-ranges[i].start < ranges[j].end-ranges[j].start })
			for n, ln := range lines {
				if !ln.code {
					continue
				}
				count := 0
				for _, r := range ranges {
					if r.start <= ln.first && ln.first < r.end {
						count = r.count
						break
					}
				}
				ls.add(path, n+1, count > 0)
			}
		}
	}
	for p := range skipped {
		if _, ok := ls[p]; ok {
			delete(skipped, p) // another process ran the untransformed file
		}
	}
	return &Report{Format: V8, Source: "node (NODE_V8_COVERAGE)", Files: ls.files()}, len(skipped), nil
}

func isTS(path string) bool {
	switch filepath.Ext(path) {
	case ".ts", ".mts", ".cts", ".tsx":
		return true
	}
	return false
}

func fileURL(u string) string {
	if !strings.HasPrefix(u, "file://") {
		return ""
	}
	parsed, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return filepath.FromSlash(parsed.Path)
}

type srcLine struct {
	first int  // UTF-16 offset of the first non-blank character
	code  bool // has something executable (not blank, a comment, or only closing punctuation)
}

// utf16Lines splits src into lines with UTF-16 offsets, the unit V8 reports in.
func utf16Lines(src string) ([]srcLine, int) {
	var out []srcLine
	off := 0
	inBlock := false
	for _, line := range strings.SplitAfter(src, "\n") {
		first, seen := off, false
		for _, r := range line {
			if !seen && r != ' ' && r != '\t' && r != '\r' && r != '\n' {
				first, seen = off, true
			}
			off += len(utf16.Encode([]rune{r}))
		}
		t := strings.TrimSpace(line)
		code := seen
		switch {
		case inBlock:
			code = false
			if strings.Contains(t, "*/") {
				inBlock = false
			}
		case strings.HasPrefix(t, "/*"):
			code = false
			inBlock = !strings.Contains(t, "*/")
		case strings.HasPrefix(t, "//"), strings.HasPrefix(t, "#!"):
			code = false
		case strings.Trim(t, "})];,") == "":
			code = false
		}
		out = append(out, srcLine{first: first, code: code})
	}
	if len(out) > 0 && strings.HasSuffix(src, "\n") {
		out = out[:len(out)-1] // SplitAfter leaves an empty last element
	}
	return out, off
}
