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
