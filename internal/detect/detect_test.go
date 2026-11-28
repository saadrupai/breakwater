package detect

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

const fixture = "../../testdata/polyglot"

func TestScanFindsEveryProjectAndArtifact(t *testing.T) {
	ws, err := Scan(fixture)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Project{}
	for _, p := range ws.Projects {
		got[p.Path] = p
	}
	if len(ws.Projects) != 3 {
		t.Fatalf("want 3 projects (node_modules ignored), got %+v", ws.Projects)
	}
	want := map[string]Project{
		"billing":    {Name: "billing", Path: "billing", Stack: Python, Frameworks: []string{"pytest"}, TestCmd: "python -m pytest"},
		"orders-svc": {Name: "orders-svc", Path: "orders-svc", Stack: Go, Frameworks: []string{"go test", "testify"}, TestCmd: "go test ./..."},
		"web":        {Name: "web", Path: "web", Stack: Node, Frameworks: []string{"jest"}, TestCmd: "npm test"},
	}
	for path, w := range want {
		if !reflect.DeepEqual(got[path], w) {
			t.Errorf("%s:\n got %+v\nwant %+v", path, got[path], w)
		}
	}
	if !reflect.DeepEqual(ws.Specs, []string{"orders-svc/api/openapi.yaml", "proto/payments.proto"}) {
		t.Errorf("specs: %v", ws.Specs)
	}
	if !reflect.DeepEqual(ws.Compose, []string{"docker-compose.yml"}) || !reflect.DeepEqual(ws.CI, []string{".github/workflows/ci.yml"}) {
		t.Errorf("compose %v ci %v", ws.Compose, ws.CI)
	}
}

func TestScanSingleRepoAtRootAndOddInputs(t *testing.T) {
	root := t.TempDir()
	write(t, root, "go.mod", "module example.com/solo\n")
	write(t, root, "requirements.txt", "flask\n")        // a Python sidecar without pytest
	write(t, root, "frontend/package.json", "{not json") // broken package.json is ignored
	write(t, root, "docs/api.json", `{"swagger": "2.0"}`)
	write(t, root, "docs/data.json", `{"rows": []}`)
	write(t, root, "internal/_gen/go.mod", "module gen\n") // ignored by the go tool, so ignored here

	ws, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws.Projects) != 2 {
		t.Fatalf("want go + python, got %+v", ws.Projects)
	}
	for _, p := range ws.Projects {
		switch p.Stack {
		case Go:
			if p.Name != "solo" || p.Path != "." {
				t.Errorf("go project: %+v", p)
			}
		case Python:
			if p.TestCmd != "python -m unittest" {
				t.Errorf("no pytest mentioned: want unittest, got %+v", p)
			}
		default:
			t.Errorf("unexpected project %+v", p)
		}
	}
	if !reflect.DeepEqual(ws.Specs, []string{"docs/api.json"}) {
		t.Errorf("only the swagger file is a spec: %v", ws.Specs)
	}
}

func TestScanMissingRoot(t *testing.T) {
	ws, err := Scan(filepath.Join(t.TempDir(), "nope"))
	if err != nil {
		t.Fatalf("a missing root is an empty workspace, not a crash: %v", err)
	}
	if len(ws.Projects) != 0 {
		t.Errorf("got %+v", ws.Projects)
	}
}

func write(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanSkipsWhatGitIgnores(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	write(t, root, "go.mod", "module example.com/app\n")
	write(t, root, ".gitignore", "bench/work/\n*.gen.yaml\n")
	write(t, root, "bench/work/copy/go.mod", "module copy\n")  // ignored build output
	write(t, root, "api/openapi.gen.yaml", "openapi: 3.0.0\n") // ignored file
	write(t, root, "api/openapi.yaml", "openapi: 3.0.0\n")
	write(t, root, "svc/go.mod", "module svc\n") // a nested repo with its own ignore rules
	write(t, root, "svc/.gitignore", "tmp/\n")
	write(t, root, "svc/tmp/scratch/go.mod", "module scratch\n")
	for _, dir := range []string{root, filepath.Join(root, "svc")} {
		if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
			t.Fatalf("git init: %v %s", err, out)
		}
	}

	ws, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, p := range ws.Projects {
		paths = append(paths, p.Path)
	}
	if !reflect.DeepEqual(paths, []string{".", "svc"}) {
		t.Errorf("ignored folders must not become projects: %v", paths)
	}
	if !reflect.DeepEqual(ws.Specs, []string{"api/openapi.yaml"}) {
		t.Errorf("ignored files must not be listed: %v", ws.Specs)
	}
	if !ws.Ignored(filepath.Join(ws.Root, "bench", "work", "copy", "x.go")) || ws.Ignored(filepath.Join(ws.Root, "api", "openapi.yaml")) {
		t.Error("Ignored() should cover children of ignored folders and nothing else")
	}
}
