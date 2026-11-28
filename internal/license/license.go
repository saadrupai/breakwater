// Package license checks Breakwater license keys offline. A key is
//
//	BW1.<base64url(JSON claims)>.<base64url(Ed25519 signature of the JSON)>
//
// signed with the owner's private key. The binary only holds the public key, so it can verify keys
// but never create them. Standard library only.
package license

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// PublicKey verifies keys issued by the owner. Set at build time from the issuer's public key.
var PublicKey ed25519.PublicKey = mustKey(publicKeyB64)

// Plans.
const (
	Free = "free"
	Pro  = "pro"
	Team = "team"
)

// Claims are what a key grants.
type Claims struct {
	ID      string `json:"id"`    // license id, for support and revocation lists
	Subject string `json:"sub"`   // customer email or company
	Plan    string `json:"plan"`  // pro or team
	Seats   int    `json:"seats"` // developers covered
	Issued  string `json:"iat"`   // YYYY-MM-DD
	Expires string `json:"exp"`   // YYYY-MM-DD, last valid day
	Notes   string `json:"notes,omitempty"`
}

// Status is the result of checking the installed license.
type Status struct {
	Plan    string  `json:"plan"`
	Claims  *Claims `json:"claims,omitempty"`
	Source  string  `json:"source,omitempty"` // env or file path
	Problem string  `json:"problem,omitempty"`
}

// Pro reports whether paid features are unlocked.
func (s Status) Pro() bool { return s.Plan == Pro || s.Plan == Team }

const prefix = "BW1."

// Sign creates a key. Only the issuer tool calls this; customers never have the private key.
func Sign(priv ed25519.PrivateKey, c Claims) (string, error) {
	if c.Plan != Pro && c.Plan != Team {
		return "", fmt.Errorf("plan must be %q or %q", Pro, Team)
	}
	if _, err := time.Parse("2006-01-02", c.Expires); err != nil {
		return "", fmt.Errorf("expires must be YYYY-MM-DD: %v", err)
	}
	if c.Seats <= 0 {
		c.Seats = 1
	}
	body, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	sig := ed25519.Sign(priv, body)
	enc := base64.RawURLEncoding
	return prefix + enc.EncodeToString(body) + "." + enc.EncodeToString(sig), nil
}

// Verify checks a key's signature and expiry against pub at time now.
func Verify(pub ed25519.PublicKey, key string, now time.Time) (*Claims, error) {
	key = strings.TrimSpace(key)
	if !strings.HasPrefix(key, prefix) {
		return nil, errors.New("not a Breakwater license key")
	}
	parts := strings.Split(strings.TrimPrefix(key, prefix), ".")
	if len(parts) != 2 {
		return nil, errors.New("malformed license key")
	}
	enc := base64.RawURLEncoding
	body, err1 := enc.DecodeString(parts[0])
	sig, err2 := enc.DecodeString(parts[1])
	if err1 != nil || err2 != nil {
		return nil, errors.New("malformed license key")
	}
	if len(pub) != ed25519.PublicKeySize || !ed25519.Verify(pub, body, sig) {
		return nil, errors.New("license key signature is not valid")
	}
	var c Claims
	if err := json.Unmarshal(body, &c); err != nil {
		return nil, errors.New("malformed license key")
	}
	exp, err := time.Parse("2006-01-02", c.Expires)
	if err != nil {
		return nil, errors.New("license key has no valid expiry")
	}
	if now.After(exp.Add(24 * time.Hour)) { // valid through the whole last day
		return &c, fmt.Errorf("license expired on %s", c.Expires)
	}
	return &c, nil
}

// File is where `breakwater license activate` stores the key.
func File() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = filepath.Join(os.Getenv("HOME"), ".config")
	}
	return filepath.Join(dir, "breakwater", "license")
}

// Current checks BREAKWATER_LICENSE, then the license file.
func Current(now time.Time) Status {
	key, source := os.Getenv("BREAKWATER_LICENSE"), "BREAKWATER_LICENSE"
	if key == "" {
		data, err := os.ReadFile(File())
		if err != nil {
			return Status{Plan: Free}
		}
		key, source = string(data), File()
	}
	c, err := Verify(PublicKey, key, now)
	if err != nil {
		return Status{Plan: Free, Claims: c, Source: source, Problem: err.Error()}
	}
	return Status{Plan: c.Plan, Claims: c, Source: source}
}

// Activate verifies key and saves it to File().
func Activate(key string, now time.Time) (*Claims, error) {
	c, err := Verify(PublicKey, key, now)
	if err != nil {
		return nil, err
	}
	p := File()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return nil, err
	}
	return c, os.WriteFile(p, []byte(strings.TrimSpace(key)+"\n"), 0o600)
}

// ErrPro is returned by paid features without a valid license.
func ErrPro(feature string, s Status) error {
	msg := feature + " is a Breakwater Pro feature."
	if s.Problem != "" {
		msg += " Your license: " + s.Problem + "."
	}
	return errors.New(msg + " Activate a key with `breakwater license activate <key>` or set BREAKWATER_LICENSE.")
}

func mustKey(b64 string) ed25519.PublicKey {
	k, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(k) != ed25519.PublicKeySize {
		return nil // no key embedded: every key fails verification
	}
	return ed25519.PublicKey(k)
}
