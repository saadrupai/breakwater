package main

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestKeygenIssueVerify(t *testing.T) {
	t.Setenv("BW_ISSUER_DIR", t.TempDir())
	now := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	var out, errb bytes.Buffer
	if cli([]string{"keygen"}, &out, &errb, now) != 0 {
		t.Fatalf("keygen: %s", errb.String())
	}
	if cli([]string{"keygen"}, &out, &errb, now) == 0 {
		t.Error("keygen must refuse to overwrite an existing key")
	}
	out.Reset()
	if cli([]string{"issue", "-sub", "buyer@acme.test", "-plan", "team", "-seats", "4", "-days", "30", "-notes", "paddle-123"}, &out, &errb, now) != 0 {
		t.Fatalf("issue: %s", errb.String())
	}
	key := strings.TrimSpace(out.String())
	out.Reset()
	if cli([]string{"verify", key}, &out, &errb, now) != 0 || !strings.Contains(out.String(), "buyer@acme.test · team · 4 seat(s) · expires 2026-12-29") {
		t.Errorf("verify: %q %q", out.String(), errb.String())
	}
	if cli([]string{"issue", "-plan", "pro"}, &out, &errb, now) == 0 {
		t.Error("issue without -sub must fail")
	}
}
