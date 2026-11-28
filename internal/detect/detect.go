// Package detect finds the projects in a workspace (one repo, a monorepo or many repos)
// and what each one is built and tested with. It only reads files.
package detect

import (
	"bufio"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Stacks Breakwater knows.
const (
	Go     = "go"
	Node   = "node"
	Python = "python"
	Java   = "java"
	PHP    = "php"
	Ruby   = "ruby"
)

// Project is one buildable unit: a Go module, an npm package, a Python project, …
type Project struct {
	Name       string   `json:"name"`
	Path       string   `json:"path"` // relative to the workspace root, "." for the root
	Stack      string   `json:"stack"`
	Frameworks []string `json:"frameworks"` // test frameworks found
	TestCmd    string   `json:"test_cmd"`   // how the project runs its tests, "" if unknown
}

// Workspace is everything found under a root.
type Workspace struct {
	Root     string    `json:"root"`
	Projects []Project `json:"projects"`
	Specs    []string  `json:"specs"`   // OpenAPI/Swagger and .proto files
	Compose  []string  `json:"compose"` // docker-compose files
	CI       []string  `json:"ci"`      // CI pipeline files

	ignored map[string]bool // absolute paths git ignores (build output, fixtures, caches)
}

// Ignored reports whether git ignores the absolute path p or one of its parent folders.
func (ws *Workspace) Ignored(p string) bool {
	for d := p; ; {
		if ws.ignored[d] {
			return true
		}
		parent := filepath.Dir(d)
		if parent == d || len(parent) < len(ws.Root) {
			return false
		}
		d = parent
	}
}

// IgnoredFunc lists what git ignores in repoDir, as paths relative to it. Swappable in tests.
var IgnoredFunc = gitIgnored

func gitIgnored(repoDir string) []string {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", repoDir, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory").Output()
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimSpace(string(out)), "\n")
}

func (ws *Workspace) addIgnored(repoDir string) {
	for _, rel := range IgnoredFunc(repoDir) {
		if rel = strings.TrimSuffix(strings.TrimSpace(rel), "/"); rel != "" {
			ws.ignored[filepath.Join(repoDir, filepath.FromSlash(rel))] = true
		}
	}
}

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

// SkipDir reports folders that never hold first-party source: dependencies, build output, caches.
func SkipDir(name string) bool {
	switch name {
	case ".git", "node_modules", "vendor", "dist", "build", "target", "out", "bin", "coverage",
		".venv", "venv", "env", "__pycache__", ".pytest_cache", ".mypy_cache", ".tox",
		".next", ".nuxt", ".turbo", ".gradle", ".idea", ".vscode", "testdata":
		return true
	}
	return false
}

// Scan walks root and returns the workspace description.
func Scan(root string) (*Workspace, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	ws := &Workspace{Root: abs, ignored: map[string]bool{}}
	if repo := gitRoot(abs); repo != "" {
		ws.addIgnored(repo)
	}
	err = filepath.WalkDir(abs, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable entries are skipped, not fatal
		}
		if d.IsDir() {
			if p != abs && (SkipDir(d.Name()) || ws.Ignored(p)) {
				return filepath.SkipDir
			}
			if p != abs {
				if _, err := os.Stat(filepath.Join(p, ".git")); err == nil {
					ws.addIgnored(p) // a repo inside the workspace has its own .gitignore
				}
			}
			return nil
		}
		if ws.Ignored(p) {
			return nil
		}
		rel, _ := filepath.Rel(abs, p)
		rel = filepath.ToSlash(rel)
		dir := filepath.ToSlash(filepath.Dir(rel))
		name := d.Name()
		switch {
		case name == "go.mod":
			if !underscoreDir(dir) { // the go tool ignores folders starting with "_"
				ws.Projects = append(ws.Projects, goProject(p, dir))
			}
		case name == "package.json":
			if pr, ok := nodeProject(p, dir); ok {
				ws.Projects = append(ws.Projects, pr)
			}
		case name == "pyproject.toml" || name == "setup.py" || (name == "requirements.txt" && !hasProjectAt(ws, dir, Python)):
			if !hasProjectAt(ws, dir, Python) {
				ws.Projects = append(ws.Projects, pythonProject(filepath.Dir(p), dir))
			}
		case name == "pom.xml":
			ws.Projects = append(ws.Projects, Project{Name: base(abs, dir), Path: dir, Stack: Java, Frameworks: []string{"junit"}, TestCmd: "mvn test"})
		case name == "build.gradle" || name == "build.gradle.kts":
			if !hasProjectAt(ws, dir, Java) {
				ws.Projects = append(ws.Projects, Project{Name: base(abs, dir), Path: dir, Stack: Java, Frameworks: []string{"junit"}, TestCmd: "./gradlew test"})
			}
		case name == "composer.json":
			ws.Projects = append(ws.Projects, Project{Name: base(abs, dir), Path: dir, Stack: PHP, Frameworks: []string{"phpunit"}, TestCmd: "vendor/bin/phpunit"})
		case name == "Gemfile":
			ws.Projects = append(ws.Projects, Project{Name: base(abs, dir), Path: dir, Stack: Ruby, Frameworks: rubyFrameworks(filepath.Dir(p)), TestCmd: "bundle exec rspec"})
		case strings.HasSuffix(name, ".proto") || isOpenAPI(p, name):
			ws.Specs = append(ws.Specs, rel)
		case isCompose(name):
			ws.Compose = append(ws.Compose, rel)
		case isCI(rel):
			ws.CI = append(ws.CI, rel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for i := range ws.Projects {
		if ws.Projects[i].Name == "" || ws.Projects[i].Name == "." {
			ws.Projects[i].Name = base(abs, ws.Projects[i].Path)
		}
	}
	sort.Slice(ws.Projects, func(i, j int) bool { return ws.Projects[i].Path < ws.Projects[j].Path })
	return ws, nil
}

func underscoreDir(dir string) bool {
	for _, seg := range strings.Split(dir, "/") {
		if strings.HasPrefix(seg, "_") {
			return true
		}
	}
	return false
}

func base(root, dir string) string {
	if dir == "." {
		return filepath.Base(root)
	}
	return filepath.Base(dir)
}

func hasProjectAt(ws *Workspace, dir, stack string) bool {
	for _, p := range ws.Projects {
		if p.Path == dir && p.Stack == stack {
			return true
		}
	}
	return false
}

func goProject(path, dir string) Project {
	pr := Project{Path: dir, Stack: Go, Frameworks: []string{"go test"}, TestCmd: "go test ./..."}
	if f, err := os.Open(path); err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			if line := strings.TrimSpace(sc.Text()); strings.HasPrefix(line, "module ") {
				mod := strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "module ")), `"`)
				pr.Name = mod[strings.LastIndex(mod, "/")+1:]
				break
			}
		}
	}
	data, _ := os.ReadFile(path)
	for dep, fw := range map[string]string{"github.com/stretchr/testify": "testify", "github.com/onsi/ginkgo": "ginkgo", "github.com/testcontainers/testcontainers-go": "testcontainers"} {
		if strings.Contains(string(data), dep) {
			pr.Frameworks = append(pr.Frameworks, fw)
		}
	}
	sort.Strings(pr.Frameworks[1:])
	return pr
}

func nodeProject(path, dir string) (Project, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Project{}, false
	}
	var pkg struct {
		Name            string            `json:"name"`
		Scripts         map[string]string `json:"scripts"`
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if json.Unmarshal(data, &pkg) != nil {
		return Project{}, false
	}
	pr := Project{Name: pkg.Name, Path: dir, Stack: Node}
	if i := strings.LastIndex(pr.Name, "/"); i >= 0 {
		pr.Name = pr.Name[i+1:]
	}
	for _, fw := range []string{"jest", "vitest", "mocha", "ava", "@playwright/test", "cypress", "supertest"} {
		if _, ok := pkg.DevDependencies[fw]; ok {
			pr.Frameworks = append(pr.Frameworks, fw)
		} else if _, ok := pkg.Dependencies[fw]; ok {
			pr.Frameworks = append(pr.Frameworks, fw)
		}
	}
	if t := pkg.Scripts["test"]; t != "" && !strings.Contains(t, "no test specified") {
		pr.TestCmd = "npm test"
		if strings.Contains(t, "--test") && len(pr.Frameworks) == 0 {
			pr.Frameworks = append(pr.Frameworks, "node:test") // node's built-in runner
		}
	}
	return pr, true
}

func pythonProject(absDir, dir string) Project {
	pr := Project{Path: dir, Stack: Python}
	pytest := false
	for _, f := range []string{"pytest.ini", "conftest.py", "tox.ini"} {
		if _, err := os.Stat(filepath.Join(absDir, f)); err == nil {
			pytest = true
		}
	}
	for _, f := range []string{"pyproject.toml", "setup.cfg", "requirements.txt", "requirements-dev.txt", "requirements_dev.txt"} {
		if data, err := os.ReadFile(filepath.Join(absDir, f)); err == nil && strings.Contains(strings.ToLower(string(data)), "pytest") {
			pytest = true
		}
	}
	if pytest {
		pr.Frameworks, pr.TestCmd = []string{"pytest"}, "python -m pytest"
	} else {
		pr.Frameworks, pr.TestCmd = []string{"unittest"}, "python -m unittest"
	}
	return pr
}

func rubyFrameworks(absDir string) []string {
	data, _ := os.ReadFile(filepath.Join(absDir, "Gemfile"))
	var fws []string
	for _, fw := range []string{"rspec", "minitest"} {
		if strings.Contains(string(data), fw) {
			fws = append(fws, fw)
		}
	}
	return fws
}

func isOpenAPI(path, name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	if ext != ".yaml" && ext != ".yml" && ext != ".json" {
		return false
	}
	if isCompose(name) || name == "package.json" || strings.HasPrefix(name, "tsconfig") {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 512)
	n, _ := f.Read(buf)
	head := strings.ToLower(string(buf[:n]))
	return strings.Contains(head, "openapi") || strings.Contains(head, `"swagger"`) || strings.Contains(head, "swagger:")
}

func isCompose(name string) bool {
	n := strings.ToLower(name)
	return n == "compose.yaml" || n == "compose.yml" || (strings.HasPrefix(n, "docker-compose") && (strings.HasSuffix(n, ".yml") || strings.HasSuffix(n, ".yaml")))
}

func isCI(rel string) bool {
	return strings.HasPrefix(rel, ".github/workflows/") || rel == ".gitlab-ci.yml" || rel == "Jenkinsfile" ||
		rel == "bitbucket-pipelines.yml" || strings.HasPrefix(rel, ".circleci/") || rel == "azure-pipelines.yml"
}
