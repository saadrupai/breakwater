package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fixture = "../../testdata/polyglot"

func TestScanMarkdownAndJSON(t *testing.T) {
	var out, errb bytes.Buffer
	if code := cli([]string{"scan", fixture, "--top", "3"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "# QA report: polyglot") || strings.Contains(out.String(), "| 4 | `") {
		t.Errorf("markdown:\n%s", out.String())
	}

	out.Reset()
	if code := cli([]string{"scan", "--json", fixture}, &out, &errb); code != 0 {
		t.Fatalf("flags before the folder: exit %d: %s", code, errb.String())
	}
	var rep struct {
		Projects []struct{ Name string } `json:"projects"`
		Risks    []struct{ Path string } `json:"risks"`
	}
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil || len(rep.Projects) != 3 || len(rep.Risks) != 7 {
		t.Errorf("json: %v %+v", err, rep)
	}
}

func TestScanWritesFile(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "qa.md")
	var out, errb bytes.Buffer
	if code := cli([]string{"scan", fixture, "--out", dst}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	data, err := os.ReadFile(dst)
	if err != nil || !strings.Contains(string(data), "## Top risks") || out.Len() != 0 {
		t.Errorf("file %v %q, stdout %q", err, data, out.String())
	}
}

func TestBadInput(t *testing.T) {
	var out, errb bytes.Buffer
	for _, args := range [][]string{{}, {"nope"}, {"scan", "/definitely/not/here"}, {"scan", fixture, "--top"}} {
		out.Reset()
		errb.Reset()
		if code := cli(args, &out, &errb); code == 0 {
			t.Errorf("%v should fail", args)
		}
	}
	out.Reset()
	if cli([]string{"version"}, &out, &errb) != 0 || !strings.HasPrefix(out.String(), "breakwater ") {
		t.Errorf("version: %q", out.String())
	}
}

func TestMCPOverStdio(t *testing.T) {
	in := strings.NewReader(strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"qa_risks","arguments":{"level":"high"}}}`,
	}, "\n") + "\n")
	var out, errb bytes.Buffer
	if code := mcpCmd([]string{"--workspace", fixture}, in, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("want 3 responses (the notification gets none), got %d:\n%s", len(lines), out.String())
	}
	if !strings.Contains(lines[0], `"name":"breakwater"`) || strings.Count(lines[1], `"readOnlyHint"`) != 19 {
		t.Errorf("initialize/tools/list:\n%s\n%s", lines[0], lines[1])
	}
	if !strings.Contains(lines[2], "charge.go [high") || !strings.Contains(lines[2], `"isError":false`) {
		t.Errorf("tools/call:\n%s", lines[2])
	}
	if code := mcpCmd([]string{"--workspace", "/no/such/dir"}, strings.NewReader(""), &out, &errb); code == 0 {
		t.Error("a missing workspace must fail")
	}
}

func TestPreWriteHookAsksOnlyForTestFiles(t *testing.T) {
	for path, ask := range map[string]bool{
		"/w/cart/cart_test.go": true, "/w/web/src/cart.test.ts": true, "/w/tests/test_tax.py": true,
		"/w/src/test/java/com/acme/CalcTest.java": true, "/w/spec/cart_spec.rb": true, "/w/tests/App.Tests/CartTests.cs": true,
		"/w/cart/cart.go": false, "/w/src/cart.ts": false, "/w/README.md": false, "/w/contest.go": false,
	} {
		var out bytes.Buffer
		in := strings.NewReader(`{"tool_name":"Write","tool_input":{"file_path":"` + path + `","content":"x"}}`)
		if code := hookCmd([]string{"pre-write"}, in, &out); code != 0 {
			t.Errorf("%s: exit %d", path, code)
		}
		got := strings.Contains(out.String(), `"permissionDecision":"ask"`)
		if got != ask {
			t.Errorf("%s: ask=%v, want %v (%s)", path, got, ask, out.String())
		}
	}
	var out bytes.Buffer
	if hookCmd([]string{"pre-write"}, strings.NewReader("not json"), &out) != 0 || out.Len() != 0 {
		t.Error("bad input must never block")
	}
}

func TestSessionStartHook(t *testing.T) {
	plain := t.TempDir()
	var out bytes.Buffer
	if sessionStartHook(strings.NewReader(`{"cwd":"`+plain+`"}`), &out) != 0 || out.Len() != 0 {
		t.Errorf("a folder with no code stays silent: %q", out.String())
	}
	code := t.TempDir()
	_ = os.WriteFile(filepath.Join(code, "go.mod"), []byte("module x\n"), 0o644)
	out.Reset()
	sessionStartHook(strings.NewReader(`{"cwd":"`+code+`"}`), &out)
	if !strings.Contains(out.String(), "/qa-init") || !strings.Contains(out.String(), `"hookEventName":"SessionStart"`) {
		t.Errorf("not set up: suggest /qa-init: %q", out.String())
	}
	_ = os.MkdirAll(filepath.Join(code, ".breakwater"), 0o755)
	_ = os.WriteFile(filepath.Join(code, ".breakwater", "config.json"), []byte(`{"version":1}`), 0o644)
	_ = os.WriteFile(filepath.Join(code, ".breakwater", "baseline.json"), []byte(`{"created":"2026-11-29 10:00","projects":{"x":{"coverage":81.5}}}`), 0o644)
	out.Reset()
	sessionStartHook(strings.NewReader(`{"cwd":"`+code+`"}`), &out)
	if !strings.Contains(out.String(), "baseline from 2026-11-29 10:00 (coverage: x 82%)") {
		t.Errorf("set up: show baseline: %q", out.String())
	}
	out.Reset()
	if stopHook(strings.NewReader(`{"cwd":"`+code+`","stop_hook_active":true}`), &out) != 0 || out.Len() != 0 {
		t.Error("never re-trigger while a stop hook is already active")
	}
}
