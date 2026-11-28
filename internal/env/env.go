// Package env starts and stops throwaway copies of a project's docker-compose environment under
// a unique project name, so tests run against fresh services and the user's own containers are
// never touched.
package env

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/saadrupai/breakwater/internal/run"
)

// Prefix marks every environment Breakwater creates; Down refuses anything else.
const Prefix = "breakwater-"

// Endpoint is a published port of a service.
type Endpoint struct {
	Service string `json:"service"`
	Target  int    `json:"target"` // port inside the container
	URL     string `json:"url"`    // http://localhost:<published>
	Ready   bool   `json:"ready"`  // answered an HTTP request
}

// Env is one running environment.
type Env struct {
	Name      string     `json:"name"`
	File      string     `json:"file"`
	Endpoints []Endpoint `json:"endpoints"`
	Services  []string   `json:"services"`
}

// Manager runs compose commands.
type Manager struct {
	Exec      run.Exec
	Timeout   time.Duration // for up; default 5 minutes
	ReadyWait time.Duration // how long to wait for published ports to answer HTTP; default 45s, negative skips
	cli       []string
}

// notHTTP are ports of common databases and brokers; nobody expects them to answer HTTP.
var notHTTP = map[int]bool{5432: true, 3306: true, 6379: true, 27017: true, 9092: true, 5672: true, 11211: true, 1433: true, 1521: true, 4222: true, 2181: true, 9042: true, 26257: true}

// waitReady polls each HTTP-looking endpoint until it answers (any status) or time runs out.
func (m *Manager) waitReady(e *Env) {
	wait := m.ReadyWait
	if wait == 0 {
		wait = 45 * time.Second
	}
	if wait < 0 {
		return
	}
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(wait)
	for i := range e.Endpoints {
		ep := &e.Endpoints[i]
		if notHTTP[ep.Target] {
			continue
		}
		for time.Now().Before(deadline) {
			resp, err := client.Get(ep.URL + "/")
			if err == nil {
				resp.Body.Close()
				ep.Ready = true
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
	}
}

// CLI finds a compose implementation: docker compose, docker-compose or podman compose.
func (m *Manager) CLI(ctx context.Context, dir string) ([]string, error) {
	if m.cli != nil {
		return m.cli, nil
	}
	for _, c := range [][]string{{"docker", "compose"}, {"docker-compose"}, {"podman", "compose"}} {
		if _, _, err := m.Exec(ctx, dir, nil, c[0], append(c[1:], "version")...); err == nil {
			m.cli = c
			return c, nil
		}
	}
	return nil, errors.New("no compose tool found (install Docker with the compose plugin, docker-compose, or podman compose)")
}

func (m *Manager) compose(ctx context.Context, dir, file, name string, args ...string) ([]byte, []byte, error) {
	cli, err := m.CLI(ctx, dir)
	if err != nil {
		return nil, nil, err
	}
	full := append(append([]string{}, cli[1:]...), "-f", file, "-p", name)
	return m.Exec(ctx, dir, nil, cli[0], append(full, args...)...)
}

// NewName returns a unique environment name.
func NewName() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%s%x", Prefix, b)
}

// Up starts the compose file under a new name and waits for services to be running/healthy.
func (m *Manager) Up(composeFile string) (*Env, error) {
	timeout := m.Timeout
	if timeout == 0 {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	dir := filepath.Dir(composeFile)
	e := &Env{Name: NewName(), File: composeFile}
	_, stderr, err := m.compose(ctx, dir, composeFile, e.Name, "up", "-d", "--wait")
	if err != nil {
		// clean up whatever started before reporting
		_, _, _ = m.compose(context.Background(), dir, composeFile, e.Name, "down", "-v", "--remove-orphans")
		msg := lastLines(string(stderr), 6)
		if strings.Contains(msg, "port is already allocated") || strings.Contains(msg, "address already in use") {
			msg += " (a fixed host port in the compose file is already used, probably by your running dev environment; stop it or use a port range)"
		}
		return nil, fmt.Errorf("starting %s failed: %s", filepath.Base(composeFile), msg)
	}
	if err := m.fill(ctx, dir, e); err != nil {
		return e, err
	}
	m.waitReady(e)
	return e, nil
}

// fill reads published ports and services from `compose ps --format json`.
func (m *Manager) fill(ctx context.Context, dir string, e *Env) error {
	out, _, err := m.compose(ctx, dir, e.File, e.Name, "ps", "--format", "json")
	if err != nil {
		return fmt.Errorf("listing services: %w", err)
	}
	type publisher struct {
		URL           string
		TargetPort    int
		PublishedPort int
		Protocol      string
	}
	type svc struct {
		Service    string
		Publishers []publisher
	}
	var list []svc
	trimmed := bytes.TrimSpace(out)
	if bytes.HasPrefix(trimmed, []byte("[")) {
		_ = json.Unmarshal(trimmed, &list)
	} else { // newer compose: one JSON object per line
		for _, ln := range bytes.Split(trimmed, []byte("\n")) {
			var s svc
			if json.Unmarshal(ln, &s) == nil {
				list = append(list, s)
			}
		}
	}
	seen := map[string]bool{}
	for _, s := range list {
		if !seen[s.Service] {
			seen[s.Service] = true
			e.Services = append(e.Services, s.Service)
		}
		for _, p := range s.Publishers {
			if p.PublishedPort == 0 || (p.Protocol != "" && p.Protocol != "tcp") {
				continue
			}
			ep := Endpoint{Service: s.Service, Target: p.TargetPort, URL: fmt.Sprintf("http://localhost:%d", p.PublishedPort)}
			if !containsEndpoint(e.Endpoints, ep) {
				e.Endpoints = append(e.Endpoints, ep)
			}
		}
	}
	sort.Strings(e.Services)
	sort.Slice(e.Endpoints, func(i, j int) bool {
		return e.Endpoints[i].Service+e.Endpoints[i].URL < e.Endpoints[j].Service+e.Endpoints[j].URL
	})
	return nil
}

func containsEndpoint(list []Endpoint, ep Endpoint) bool {
	for _, x := range list {
		if x == ep {
			return true
		}
	}
	return false
}

// Down removes an environment Breakwater created, including its volumes and networks.
func (m *Manager) Down(composeFile, name string) error {
	if !strings.HasPrefix(name, Prefix) || len(name) <= len(Prefix) {
		return fmt.Errorf("refusing to stop %q: Breakwater only removes environments it created (%s…)", name, Prefix)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	_, stderr, err := m.compose(ctx, filepath.Dir(composeFile), composeFile, name, "down", "-v", "--remove-orphans")
	if err != nil {
		return fmt.Errorf("stopping %s: %s", name, lastLines(string(stderr), 4))
	}
	return nil
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}
