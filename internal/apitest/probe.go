package apitest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/saadrupai/breakwater/internal/apispec"
)

// Result of sending one case.
type Result struct {
	Case    Case   `json:"case"`
	Status  int    `json:"status"`
	Outcome string `json:"outcome"` // pass, fail, server-error, skipped, error
	Problem string `json:"problem,omitempty"`
}

// ProbeOptions control a probe run.
type ProbeOptions struct {
	BaseURL     string // must be a local address
	AllowWrites bool   // send requests that may change data (POST happy paths)
	Auth        string // value for the Authorization header on authenticated cases
	Timeout     time.Duration
	Client      *http.Client // optional, for tests
}

// LocalOnly accepts only loopback hosts, so the probe never sends traffic to other machines.
func LocalOnly(base string) (*url.URL, error) {
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("base url must look like http://localhost:8080, got %q", base)
	}
	host := u.Hostname()
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return u, nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return u, nil
	}
	return nil, errors.New("Breakwater only probes local servers (localhost, 127.0.0.1, ::1); start the app locally or with qa_env")
}

// Probe sends every case to the server and compares the answers with the contract.
func Probe(spec *apispec.Spec, cases []Case, o ProbeOptions) ([]Result, error) {
	base, err := LocalOnly(o.BaseURL)
	if err != nil {
		return nil, err
	}
	client := o.Client
	if client == nil {
		timeout := o.Timeout
		if timeout == 0 {
			timeout = 10 * time.Second
		}
		client = &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	ops := map[string]apispec.Operation{}
	for _, op := range spec.Operations {
		ops[op.Method+" "+op.Path] = op
	}
	var out []Result
	for _, c := range cases {
		r := Result{Case: c}
		switch {
		case c.Skip != "":
			r.Outcome, r.Problem = "skipped", c.Skip
		case !c.Safe && !o.AllowWrites:
			r.Outcome, r.Problem = "skipped", "may change data; allow writes (ideally against a throwaway environment from qa_env)"
		default:
			send(client, base, c, o, ops[c.Op], &r)
		}
		out = append(out, r)
	}
	return out, nil
}

func send(client *http.Client, base *url.URL, c Case, o ProbeOptions, op apispec.Operation, r *Result) {
	target := strings.TrimSuffix(base.String(), "/") + c.Path
	var body io.Reader
	if c.Body != nil && c.Method != "GET" && c.Method != "HEAD" {
		data, _ := json.Marshal(c.Body)
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequest(c.Method, target, body)
	if err != nil {
		r.Outcome, r.Problem = "error", err.Error()
		return
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "breakwater-probe")
	if c.auth && o.Auth != "" {
		req.Header.Set("Authorization", o.Auth)
	}
	resp, err := client.Do(req)
	if err != nil {
		if dropped(err) {
			// many servers (Go's net/http, Node without a handler) recover a crash by closing the connection
			r.Outcome, r.Problem = "server-error", fmt.Sprintf("the server dropped the connection, so it most likely crashed on this input (expected %s)", c.Expect)
			return
		}
		r.Outcome, r.Problem = "error", "no response: "+err.Error()
		return
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	r.Status = resp.StatusCode
	if resp.StatusCode >= 500 {
		r.Outcome, r.Problem = "server-error", fmt.Sprintf("%d %s: the server crashed or errored on this input (expected %s)", resp.StatusCode, http.StatusText(resp.StatusCode), c.Expect)
		return
	}
	if !matches(c.Expect, resp.StatusCode) {
		r.Outcome, r.Problem = "fail", fmt.Sprintf("got %d, expected %s", resp.StatusCode, c.Expect)
		return
	}
	r.Outcome = "pass"
	if c.Kind == Happy {
		if s := op.Responses[strconv.Itoa(resp.StatusCode)]; s != nil && strings.Contains(resp.Header.Get("Content-Type"), "json") {
			var v any
			if err := json.Unmarshal(data, &v); err != nil {
				r.Outcome, r.Problem = "fail", "response is not valid JSON"
				return
			}
			if p := Check(s, v, "body"); p != "" {
				r.Outcome, r.Problem = "fail", "response doesn't match the contract: "+p
			}
		}
	}
}

func dropped(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	s := err.Error()
	return strings.HasSuffix(s, ": EOF") || strings.Contains(s, "connection reset by peer") || strings.Contains(s, "server closed")
}

func matches(expect string, status int) bool {
	for _, e := range strings.Split(expect, "|") {
		switch {
		case e == "2xx" && status >= 200 && status < 300:
			return true
		case e == strconv.Itoa(status):
			return true
		}
	}
	return false
}

// Check validates v against s (types, required fields, enums) and returns the first problem.
func Check(s *apispec.Schema, v any, at string) string {
	if s == nil {
		return ""
	}
	if v == nil {
		if s.Nullable || s.Type == "" {
			return ""
		}
		return at + " is null"
	}
	switch s.Type {
	case "object":
		m, ok := v.(map[string]any)
		if !ok {
			return fmt.Sprintf("%s should be an object, got %T", at, v)
		}
		for _, req := range s.Required {
			if _, ok := m[req]; !ok {
				return fmt.Sprintf("%s.%s is required but missing", at, req)
			}
		}
		for k, ps := range s.Properties {
			if pv, ok := m[k]; ok {
				if p := Check(ps, pv, at+"."+k); p != "" {
					return p
				}
			}
		}
	case "array":
		a, ok := v.([]any)
		if !ok {
			return fmt.Sprintf("%s should be an array, got %T", at, v)
		}
		for i, item := range a {
			if i == 50 {
				break
			}
			if p := Check(s.Items, item, fmt.Sprintf("%s[%d]", at, i)); p != "" {
				return p
			}
		}
	case "string":
		if _, ok := v.(string); !ok {
			return fmt.Sprintf("%s should be a string, got %T", at, v)
		}
	case "integer":
		f, ok := v.(float64)
		if !ok || f != float64(int64(f)) {
			return fmt.Sprintf("%s should be an integer, got %v", at, v)
		}
	case "number":
		if _, ok := v.(float64); !ok {
			return fmt.Sprintf("%s should be a number, got %T", at, v)
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			return fmt.Sprintf("%s should be a boolean, got %T", at, v)
		}
	}
	if len(s.Enum) > 0 {
		for _, e := range s.Enum {
			if fmt.Sprint(e) == fmt.Sprint(v) {
				return ""
			}
		}
		return fmt.Sprintf("%s = %v is not one of %v", at, v, s.Enum)
	}
	return ""
}
