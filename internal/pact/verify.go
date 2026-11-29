package pact

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/saadrupai/breakwater/internal/apitest"
)

// VerifyOptions control a replay against a running provider.
type VerifyOptions struct {
	BaseURL     string // provider, local only
	StateURL    string // optional provider-state endpoint (Pact's state change handler), local only
	AllowWrites bool   // replay requests other than GET/HEAD/OPTIONS
	Auth        string // Authorization header added when the interaction doesn't set one
	Timeout     time.Duration
	Client      *http.Client
}

// Outcome of replaying one interaction.
type Outcome struct {
	Interaction Interaction `json:"interaction"`
	Status      int         `json:"status,omitempty"`
	Result      string      `json:"result"` // pass, fail, skipped, error
	Problems    []string    `json:"problems,omitempty"`
}

// Verify replays every HTTP interaction of f against the provider and compares the answers with
// what the consumer expects, honouring Pact matching rules.
func Verify(f *File, o VerifyOptions) ([]Outcome, error) {
	base, err := apitest.LocalOnly(o.BaseURL)
	if err != nil {
		return nil, err
	}
	var state *url.URL
	if o.StateURL != "" {
		if state, err = apitest.LocalOnly(o.StateURL); err != nil {
			return nil, fmt.Errorf("state url: %v", err)
		}
	}
	client := o.Client
	if client == nil {
		t := o.Timeout
		if t == 0 {
			t = 10 * time.Second
		}
		client = &http.Client{Timeout: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	var out []Outcome
	for _, in := range f.Interactions {
		oc := Outcome{Interaction: in}
		switch m := in.Request.Method; {
		case m != "GET" && m != "HEAD" && m != "OPTIONS" && !o.AllowWrites:
			oc.Result, oc.Problems = "skipped", []string{"may change data; allow writes (ideally against a throwaway environment from qa_env)"}
		case len(in.States) > 0 && state == nil:
			// still try: the data may already be there
			replay(client, base, o.Auth, in, &oc)
			if oc.Result != "pass" {
				oc.Problems = append(oc.Problems, fmt.Sprintf("provider state %q was not set up (no state_url), so this may be a data problem", in.States[0].Name))
			}
		default:
			if state != nil {
				for _, st := range in.States {
					if p := setState(client, state, f, st, "setup"); p != "" {
						oc.Problems = append(oc.Problems, p)
					}
				}
			}
			replay(client, base, o.Auth, in, &oc)
			if state != nil {
				for _, st := range in.States {
					setState(client, state, f, st, "teardown")
				}
			}
		}
		out = append(out, oc)
	}
	return out, nil
}

func setState(client *http.Client, u *url.URL, f *File, st State, action string) string {
	body, _ := json.Marshal(map[string]any{"consumer": f.Consumer, "state": st.Name, "states": []string{st.Name}, "params": st.Params, "action": action})
	resp, err := client.Post(u.String(), "application/json", bytes.NewReader(body))
	if err != nil {
		return fmt.Sprintf("provider state %q %s failed: %v", st.Name, action, err)
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Sprintf("provider state %q %s returned %d", st.Name, action, resp.StatusCode)
	}
	return ""
}

func replay(client *http.Client, base *url.URL, auth string, in Interaction, oc *Outcome) {
	target := strings.TrimSuffix(base.String(), "/") + in.Request.Path
	if len(in.Request.Query) > 0 {
		q := url.Values{}
		keys := make([]string, 0, len(in.Request.Query))
		for k := range in.Request.Query {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			for _, v := range in.Request.Query[k] {
				q.Add(k, v)
			}
		}
		target += "?" + q.Encode()
	}
	var body io.Reader
	if in.Request.HasBody && in.Request.Body != nil {
		if s, ok := in.Request.Body.(string); ok && !strings.Contains(strings.ToLower(header(in.Request.Headers, "Content-Type")), "json") {
			body = strings.NewReader(s)
		} else {
			data, _ := json.Marshal(in.Request.Body)
			body = bytes.NewReader(data)
		}
	}
	req, err := http.NewRequest(in.Request.Method, target, body)
	if err != nil {
		oc.Result, oc.Problems = "error", append(oc.Problems, err.Error())
		return
	}
	for k, v := range in.Request.Headers {
		if strings.EqualFold(k, "host") || strings.EqualFold(k, "content-length") {
			continue
		}
		req.Header.Set(k, v)
	}
	if body != nil && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", "breakwater-pact")
	}
	if req.Header.Get("Authorization") == "" && auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := client.Do(req)
	if err != nil {
		oc.Result, oc.Problems = "error", append(oc.Problems, "no response: "+err.Error())
		return
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	oc.Status = resp.StatusCode
	var problems []string
	if resp.StatusCode != in.Response.Status {
		problems = append(problems, fmt.Sprintf("status %d, the consumer expects %d", resp.StatusCode, in.Response.Status))
	}
	for k, want := range in.Response.Headers {
		got := resp.Header.Get(k)
		if r := ruleAt(in.Rules, "header", "$."+k); r != nil {
			if r.Match == "regex" && r.Regex != "" {
				if ok, _ := regexp.MatchString("^(?:"+r.Regex+")$", got); !ok {
					problems = append(problems, fmt.Sprintf("header %s = %q doesn't match /%s/", k, got, r.Regex))
				}
			}
			continue
		}
		if !headerEqual(k, got, want) {
			problems = append(problems, fmt.Sprintf("header %s = %q, the consumer expects %q", k, got, want))
		}
	}
	if in.Response.HasBody && in.Response.Body != nil {
		var actual any
		if err := json.Unmarshal(data, &actual); err != nil {
			if s, ok := in.Response.Body.(string); !ok || s != string(data) {
				problems = append(problems, "the body is not the JSON the consumer expects")
			}
		} else {
			problems = append(problems, compare(in.Response.Body, actual, "$", in.Rules)...)
		}
	}
	if len(problems) > 10 {
		problems = append(problems[:10], fmt.Sprintf("… and %d more", len(problems)-10))
	}
	oc.Problems = append(oc.Problems, problems...)
	if len(problems) == 0 {
		oc.Result = "pass"
	} else {
		oc.Result = "fail"
	}
}

func headerEqual(name, got, want string) bool {
	if strings.EqualFold(name, "Content-Type") {
		mt := func(s string) string { return strings.ToLower(strings.TrimSpace(strings.SplitN(s, ";", 2)[0])) }
		return mt(got) == mt(want)
	}
	return strings.TrimSpace(got) == strings.TrimSpace(want)
}

// compare checks actual against the consumer's expected value with Pact semantics: equality by
// default, type/regex/number matchers where rules say so, extra object keys allowed.
func compare(expected, actual any, at string, rules []Rule) []string {
	field := strings.TrimPrefix(strings.TrimPrefix(at, "$."), "$")
	if field == "" {
		field = "body"
	}
	if r := ruleAt(rules, "body", at); r != nil {
		switch r.Match {
		case "regex":
			s := fmt.Sprint(actual)
			if ok, _ := regexp.MatchString("^(?:"+r.Regex+")$", s); !ok {
				return []string{fmt.Sprintf("%s = %s doesn't match /%s/", field, short(actual), r.Regex)}
			}
			return nil
		case "integer":
			if f, ok := actual.(float64); !ok || f != float64(int64(f)) {
				return []string{fmt.Sprintf("%s = %s, the consumer expects an integer", field, short(actual))}
			}
			return nil
		case "decimal", "number":
			if _, ok := actual.(float64); !ok {
				return []string{fmt.Sprintf("%s = %s, the consumer expects a number", field, short(actual))}
			}
			return nil
		case "include":
			if !strings.Contains(fmt.Sprint(actual), r.Regex) {
				return []string{fmt.Sprintf("%s doesn't include the expected text", field)}
			}
			return nil
		case "null":
			if actual != nil {
				return []string{fmt.Sprintf("%s should be null", field)}
			}
			return nil
		}
	}
	isLoose := loose(rules, "body", at)
	switch e := expected.(type) {
	case map[string]any:
		a, ok := actual.(map[string]any)
		if !ok {
			return []string{fmt.Sprintf("%s is %s, the consumer expects an object", field, jsonType(actual))}
		}
		var out []string
		keys := make([]string, 0, len(e))
		for k := range e {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			child := join(at, k)
			av, has := a[k]
			if !has {
				out = append(out, fmt.Sprintf("%s is missing", strings.TrimPrefix(child, "$.")))
				continue
			}
			out = append(out, compare(e[k], av, child, rules)...)
		}
		return out
	case []any:
		a, ok := actual.([]any)
		if !ok {
			return []string{fmt.Sprintf("%s is %s, the consumer expects an array", field, jsonType(actual))}
		}
		r := ruleAt(rules, "body", at)
		if r != nil && (r.Match == "type" || r.Min > 0) {
			if len(a) < r.Min {
				return []string{fmt.Sprintf("%s has %d items, the consumer expects at least %d", field, len(a), r.Min)}
			}
			if len(e) == 0 {
				return nil
			}
			var out []string
			for i, item := range a {
				if i == 20 {
					break
				}
				out = append(out, compare(e[0], item, fmt.Sprintf("%s[%d]", at, i), rules)...)
			}
			return out
		}
		if len(a) != len(e) {
			return []string{fmt.Sprintf("%s has %d items, the consumer expects %d", field, len(a), len(e))}
		}
		var out []string
		for i := range e {
			out = append(out, compare(e[i], a[i], fmt.Sprintf("%s[%d]", at, i), rules)...)
		}
		return out
	default:
		if isLoose {
			if jsonType(expected) != jsonType(actual) {
				return []string{fmt.Sprintf("%s is %s, the consumer expects %s", field, jsonType(actual), jsonType(expected))}
			}
			return nil
		}
		if !equalScalar(expected, actual) {
			return []string{fmt.Sprintf("%s = %s, the consumer expects %s", field, short(actual), short(expected))}
		}
		return nil
	}
}

func equalScalar(a, b any) bool {
	if fa, ok := a.(float64); ok {
		fb, ok := b.(float64)
		return ok && fa == fb
	}
	return fmt.Sprint(a) == fmt.Sprint(b) && jsonType(a) == jsonType(b)
}

// Summary returns pass/fail/skipped/error counts.
func Summary(out []Outcome) map[string]int {
	m := map[string]int{}
	for _, o := range out {
		m[o.Result]++
	}
	return m
}
