// Command bw-license is the owner's tool for Breakwater license keys. It is never shipped to
// customers. The private key lives outside the repository.
//
//	bw-license keygen                         create the key pair (once)
//	bw-license issue -sub EMAIL -plan pro -seats 1 -days 365 [-notes TEXT]
//	bw-license verify KEY
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/saadrupai/breakwater/internal/license"
)

func main() { os.Exit(cli(os.Args[1:], os.Stdout, os.Stderr, time.Now())) }

func keyDir() string {
	if d := os.Getenv("BW_ISSUER_DIR"); d != "" {
		return d
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = filepath.Join(os.Getenv("HOME"), ".config")
	}
	return filepath.Join(dir, "breakwater-issuer")
}

func cli(args []string, stdout, stderr io.Writer, now time.Time) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: bw-license keygen | issue -sub EMAIL -plan pro|team -seats N -days N | verify KEY")
		return 2
	}
	switch args[0] {
	case "keygen":
		return keygen(stdout, stderr)
	case "issue":
		return issue(args[1:], stdout, stderr, now)
	case "verify":
		if len(args) < 2 {
			fmt.Fprintln(stderr, "usage: bw-license verify KEY")
			return 2
		}
		pub, err := readPublic()
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		c, err := license.Verify(pub, args[1], now)
		if err != nil {
			fmt.Fprintln(stderr, "invalid:", err)
			return 1
		}
		fmt.Fprintf(stdout, "valid: %s · %s · %d seat(s) · expires %s · id %s\n", c.Subject, c.Plan, c.Seats, c.Expires, c.ID)
		return 0
	}
	fmt.Fprintf(stderr, "unknown command %q\n", args[0])
	return 2
}

func keygen(stdout, stderr io.Writer) int {
	dir := keyDir()
	privPath := filepath.Join(dir, "ed25519.key")
	if _, err := os.Stat(privPath); err == nil {
		fmt.Fprintf(stderr, "a key already exists at %s; refusing to overwrite (every issued license depends on it)\n", privPath)
		return 1
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	enc := base64.StdEncoding
	if err := os.WriteFile(privPath, []byte(enc.EncodeToString(priv)+"\n"), 0o600); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if err := os.WriteFile(filepath.Join(dir, "ed25519.pub"), []byte(enc.EncodeToString(pub)+"\n"), 0o644); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "private key: %s (back it up offline; never commit or share it)\npublic key:  %s\n", privPath, enc.EncodeToString(pub))
	return 0
}

func readPrivate() (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(filepath.Join(keyDir(), "ed25519.key"))
	if err != nil {
		return nil, fmt.Errorf("no private key (run bw-license keygen): %w", err)
	}
	k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(data)))
	if err != nil || len(k) != ed25519.PrivateKeySize {
		return nil, errors.New("private key file is damaged")
	}
	return ed25519.PrivateKey(k), nil
}

func readPublic() (ed25519.PublicKey, error) {
	data, err := os.ReadFile(filepath.Join(keyDir(), "ed25519.pub"))
	if err != nil {
		return license.PublicKey, nil // fall back to the key built into Breakwater
	}
	k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(data)))
	if err != nil || len(k) != ed25519.PublicKeySize {
		return nil, errors.New("public key file is damaged")
	}
	return ed25519.PublicKey(k), nil
}

func issue(args []string, stdout, stderr io.Writer, now time.Time) int {
	fs := flag.NewFlagSet("issue", flag.ContinueOnError)
	fs.SetOutput(stderr)
	sub := fs.String("sub", "", "customer email or company")
	plan := fs.String("plan", license.Pro, "pro or team")
	seats := fs.Int("seats", 1, "developers covered")
	days := fs.Int("days", 365, "valid for this many days")
	notes := fs.String("notes", "", "optional note (e.g. Paddle order id)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*sub) == "" || *days <= 0 {
		fmt.Fprintln(stderr, "issue needs -sub and a positive -days")
		return 2
	}
	priv, err := readPrivate()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	id := make([]byte, 6)
	_, _ = rand.Read(id)
	c := license.Claims{
		ID: fmt.Sprintf("%x", id), Subject: *sub, Plan: *plan, Seats: *seats,
		Issued: now.Format("2006-01-02"), Expires: now.AddDate(0, 0, *days).Format("2006-01-02"), Notes: *notes,
	}
	key, err := license.Sign(priv, c)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintln(stdout, key)
	return 0
}
