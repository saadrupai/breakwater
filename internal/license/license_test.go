package license

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var day = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

func TestSignVerifyRoundTrip(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	key, err := Sign(priv, Claims{ID: "a1", Subject: "dev@acme.test", Plan: Pro, Seats: 3, Issued: "2026-11-29", Expires: "2027-11-29"})
	if err != nil || !strings.HasPrefix(key, "BW1.") {
		t.Fatalf("sign: %v %q", err, key)
	}
	c, err := Verify(pub, key, day)
	if err != nil || c.Subject != "dev@acme.test" || c.Seats != 3 || c.Plan != Pro {
		t.Errorf("verify: %+v %v", c, err)
	}
	// valid through the whole last day, expired the day after
	if _, err := Verify(pub, key, time.Date(2027, 11, 29, 23, 0, 0, 0, time.UTC)); err != nil {
		t.Errorf("last day should be valid: %v", err)
	}
	if _, err := Verify(pub, key, time.Date(2027, 12, 1, 0, 0, 0, 0, time.UTC)); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Errorf("after expiry: %v", err)
	}
}

func TestTamperedAndForeignKeysFail(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	_, otherPriv, _ := ed25519.GenerateKey(rand.Reader)
	key, _ := Sign(priv, Claims{Subject: "a", Plan: Pro, Expires: "2027-01-01"})
	parts := strings.Split(strings.TrimPrefix(key, "BW1."), ".")
	// swap in claims for a bigger plan, keeping the old signature
	forged, _ := Sign(otherPriv, Claims{Subject: "a", Plan: Team, Seats: 500, Expires: "2099-01-01"})
	fparts := strings.Split(strings.TrimPrefix(forged, "BW1."), ".")
	for name, k := range map[string]string{
		"edited claims":      "BW1." + fparts[0] + "." + parts[1],
		"signed by stranger": forged,
		"garbage":            "BW1.not.base64!!",
		"wrong prefix":       "XX1." + parts[0] + "." + parts[1],
		"empty":              "",
	} {
		if _, err := Verify(pub, k, day); err == nil {
			t.Errorf("%s: must fail", name)
		}
	}
	if _, err := Sign(priv, Claims{Plan: "enterprise", Expires: "2027-01-01"}); err == nil {
		t.Error("unknown plans can't be issued")
	}
	if _, err := Sign(priv, Claims{Plan: Pro, Expires: "next year"}); err == nil {
		t.Error("bad expiry can't be issued")
	}
}

func TestCurrentReadsEnvThenFile(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	old := PublicKey
	PublicKey = pub
	defer func() { PublicKey = old }()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("BREAKWATER_LICENSE", "")

	if s := Current(day); s.Plan != Free || s.Pro() {
		t.Errorf("no key: %+v", s)
	}
	key, _ := Sign(priv, Claims{Subject: "me", Plan: Team, Seats: 5, Expires: "2027-06-01"})
	if _, err := Activate(key, day); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(File()); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("license file should be private: %v %v", st, err)
	}
	if s := Current(day); !s.Pro() || s.Plan != Team || s.Source != File() {
		t.Errorf("from file: %+v", s)
	}
	expired, _ := Sign(priv, Claims{Subject: "me", Plan: Pro, Expires: "2026-01-01"})
	t.Setenv("BREAKWATER_LICENSE", expired)
	if s := Current(day); s.Pro() || !strings.Contains(s.Problem, "expired") || s.Source != "BREAKWATER_LICENSE" {
		t.Errorf("env wins and an expired key is reported: %+v", s)
	}
	if _, err := Activate("BW1.bad.key", day); err == nil {
		t.Error("bad keys are not saved")
	}
}

func TestEmbeddedKeyIsValid(t *testing.T) {
	if len(PublicKey) != ed25519.PublicKeySize {
		t.Fatal("the issuer public key must be embedded")
	}
	_ = filepath.Join
}

func TestTrialOncePerMachine(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("BREAKWATER_LICENSE", "")
	start := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	if err := ErrPro("qa_mutate", Current(start)); !strings.Contains(err.Error(), "breakwater trial") {
		t.Errorf("before a trial, the message offers one: %v", err)
	}
	tr, err := StartTrial(start)
	if err != nil || tr.Expires != "2026-12-14" {
		t.Fatalf("trial: %+v %v", tr, err)
	}
	if s := Current(start.AddDate(0, 0, 13)); !s.Pro() || s.Plan != Trial {
		t.Errorf("day 14 is still Pro: %+v", s)
	}
	if _, err := StartTrial(start.AddDate(0, 0, 3)); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Errorf("can't restart a running trial: %v", err)
	}
	after := start.AddDate(0, 0, 15)
	if s := Current(after); s.Pro() || !strings.Contains(s.Problem, "trial ended") {
		t.Errorf("after the trial: %+v", s)
	}
	if _, err := StartTrial(after); err == nil || !strings.Contains(err.Error(), "ended") {
		t.Errorf("one trial per machine: %v", err)
	}
	if err := ErrPro("qa_mutate", Current(after)); strings.Contains(err.Error(), "breakwater trial") {
		t.Errorf("after the trial, don't offer it again: %v", err)
	}
	if Upsell(Status{Plan: Pro}, "x") != "" || Upsell(Status{Plan: Free}, "write tests") == "" {
		t.Error("upsell shows for free users only")
	}
}
