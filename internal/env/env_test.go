package env

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/saadrupai/breakwater/internal/run"
)

type fake struct {
	calls []string
	ps    string
	upErr string
}

func (f *fake) exec(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, []byte, error) {
	line := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, line)
	switch {
	case strings.HasSuffix(line, " up -d --wait") && f.upErr != "":
		return nil, []byte(f.upErr), errors.New("exit status 1")
	case strings.Contains(line, " ps --format json"):
		return []byte(f.ps), nil, nil
	}
	return nil, nil, nil
}

func TestUpParsesEndpointsAndDownIsScoped(t *testing.T) {
	f := &fake{ps: `{"Service":"api","Publishers":[{"URL":"0.0.0.0","TargetPort":8080,"PublishedPort":49153,"Protocol":"tcp"},{"URL":"::","TargetPort":8080,"PublishedPort":49153,"Protocol":"tcp"}]}
{"Service":"db","Publishers":[{"URL":"","TargetPort":5432,"PublishedPort":0,"Protocol":"tcp"}]}`}
	m := &Manager{Exec: f.exec, ReadyWait: -1}
	e, err := m.Up("/w/docker-compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(e.Name, Prefix) || len(e.Services) != 2 || len(e.Endpoints) != 1 || e.Endpoints[0].URL != "http://localhost:49153" || e.Endpoints[0].Service != "api" {
		t.Errorf("env: %+v", e)
	}
	if !strings.Contains(strings.Join(f.calls, "\n"), "docker compose -f /w/docker-compose.yml -p "+e.Name+" up -d --wait") {
		t.Errorf("calls: %v", f.calls)
	}
	if err := m.Down("/w/docker-compose.yml", e.Name); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"myapp", "breakwater-", "dev"} {
		if err := m.Down("/w/docker-compose.yml", bad); err == nil {
			t.Errorf("must refuse to stop %q", bad)
		}
	}
}

func TestUpFailureCleansUpAndExplainsPortClash(t *testing.T) {
	f := &fake{upErr: "Error response from daemon: Bind for 0.0.0.0:8080 failed: port is already allocated"}
	_, err := (&Manager{Exec: f.exec, ReadyWait: -1}).Up("/w/compose.yaml")
	if err == nil || !strings.Contains(err.Error(), "running dev environment") {
		t.Errorf("err: %v", err)
	}
	last := f.calls[len(f.calls)-1]
	if !strings.Contains(last, " down -v --remove-orphans") {
		t.Errorf("a failed start must be cleaned up: %v", f.calls)
	}
}

func TestRealComposeEnvironment(t *testing.T) {
	if os.Getenv("BREAKWATER_DOCKER_TESTS") == "" {
		t.Skip("set BREAKWATER_DOCKER_TESTS=1 to start real containers")
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not installed")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "compose.yaml")
	_ = os.WriteFile(file, []byte("services:\n  web:\n    image: nginx:alpine\n    ports:\n      - \"80\"\n"), 0o644)
	m := &Manager{Exec: run.RealExec}
	e, err := m.Up(file)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := m.Down(file, e.Name); err != nil {
			t.Error(err)
		}
	}()
	if len(e.Endpoints) != 1 || !e.Endpoints[0].Ready {
		t.Fatalf("endpoints (should be ready after up): %+v", e)
	}
	var resp *http.Response
	for i := 0; i < 20; i++ {
		if resp, err = http.Get(e.Endpoints[0].URL); err == nil {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("nginx not reachable at %s: %v", e.Endpoints[0].URL, err)
	}
	resp.Body.Close()
}
