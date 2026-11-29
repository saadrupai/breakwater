package tools

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/saadrupai/breakwater/internal/apispec"
	"github.com/saadrupai/breakwater/internal/mcp"
	"github.com/saadrupai/breakwater/internal/pact"
	"github.com/saadrupai/breakwater/internal/scan"
)

// pactTools are phase 6: Pact consumer contracts checked against OpenAPI and replayed locally.
func pactTools(c Config) []mcp.Tool {
	ann := func(title string, a mcp.Annotations) mcp.Annotations { a.Title = title; return a }
	pactProp := str("Only this pact file (workspace-relative). Default: every pact file found (pacts/, target/pacts/, build/pacts/ and any JSON pact in the workspace).")
	specProp := str("Provider contract to check against (workspace-relative). Default: the OpenAPI/Swagger contract whose title, project or folder matches the pact's provider name.")
	return []mcp.Tool{
		{
			Name:        "qa_pact",
			Description: "(Pro) Bi-directional contract testing without a broker: reads the Pact files consumers generate (Pact specification v2, v3 and v4) and checks every HTTP interaction against the provider's OpenAPI/Swagger contract: operations that don't exist, wrong path/query parameter types, missing required request fields, response fields the consumer reads that the contract doesn't have, status codes the contract never returns, values outside enums (Pact matching rules respected). Read-only; nothing is sent anywhere.",
			InputSchema: obj(map[string]any{"pact": pactProp, "spec": specProp}),
			Annotations: ann("Pact vs OpenAPI", readOnly),
			Handler: func(raw json.RawMessage) (string, error) {
				a, err := decode[struct {
					Pact string `json:"pact"`
					Spec string `json:"spec"`
				}](raw)
				if err != nil {
					return "", err
				}
				if err := c.pro("qa_pact"); err != nil {
					return "", err
				}
				res, files, err := loadPacts(c, a.Pact)
				if err != nil {
					return "", err
				}
				checks, err := pactChecks(c.Root, res, files, a.Spec, nil)
				if err != nil {
					return "", err
				}
				return renderPactChecks(checks), nil
			},
		},
		{
			Name:        "qa_pact_verify",
			Description: "(Pro) Provider verification without the Pact CLI: replays each consumer interaction from the Pact files against a RUNNING local provider and compares status, headers and body with Pact matching rules (type, regex, integer/decimal, eachLike with min; extra response fields allowed). Provider states are set up through state_url (Pact's state change endpoint) when given. Only local addresses. GET/HEAD/OPTIONS are replayed by default; allow_writes replays the rest (use a throwaway environment from qa_env).",
			InputSchema: obj(map[string]any{
				"base_url":     str("Where the provider runs locally, e.g. http://localhost:8080"),
				"pact":         pactProp,
				"provider":     str("Only pacts for this provider name."),
				"state_url":    str("Local provider-state endpoint that accepts Pact's state change POST, e.g. http://localhost:8080/_pact/state"),
				"allow_writes": map[string]any{"type": "boolean", "description": "Also replay POST/PUT/PATCH/DELETE interactions. Default false."},
				"auth":         str("Authorization header added when an interaction doesn't set one, e.g. \"Bearer <token for the local app>\". Never shown in output."),
			}, "base_url"),
			Annotations: ann("Pact provider verification", mcp.Annotations{ReadOnlyHint: false, DestructiveHint: false, IdempotentHint: false, OpenWorldHint: false}),
			Handler: func(raw json.RawMessage) (string, error) {
				a, err := decode[struct {
					BaseURL     string `json:"base_url"`
					Pact        string `json:"pact"`
					Provider    string `json:"provider"`
					StateURL    string `json:"state_url"`
					AllowWrites bool   `json:"allow_writes"`
					Auth        string `json:"auth"`
				}](raw)
				if err != nil {
					return "", err
				}
				if err := c.pro("qa_pact_verify"); err != nil {
					return "", err
				}
				_, files, err := loadPacts(c, a.Pact)
				if err != nil {
					return "", err
				}
				var b strings.Builder
				total := map[string]int{}
				n := 0
				for _, f := range files {
					if a.Provider != "" && !strings.EqualFold(f.Provider, a.Provider) {
						continue
					}
					n++
					out, err := pact.Verify(f, pact.VerifyOptions{BaseURL: a.BaseURL, StateURL: a.StateURL, AllowWrites: a.AllowWrites, Auth: a.Auth})
					if err != nil {
						return "", err
					}
					sum := pact.Summary(out)
					for k, v := range sum {
						total[k] += v
					}
					fmt.Fprintf(&b, "## %s → %s (%s): %d passed, %d failed, %d skipped\n", f.Consumer, f.Provider, f.Path, sum["pass"], sum["fail"]+sum["error"], sum["skipped"])
					for _, o := range out {
						if o.Result == "pass" {
							continue
						}
						mark := map[string]string{"fail": "✗", "error": "✗", "skipped": "–"}[o.Result]
						status := ""
						if o.Status > 0 {
							status = fmt.Sprintf(" → %d", o.Status)
						}
						fmt.Fprintf(&b, "- %s %q %s %s%s\n", mark, o.Interaction.Description, o.Interaction.Request.Method, o.Interaction.Request.Path, status)
						for _, p := range o.Problems {
							fmt.Fprintf(&b, "    %s\n", p)
						}
					}
					if f.Messages > 0 {
						fmt.Fprintf(&b, "- %d message interactions not replayed (only HTTP is)\n", f.Messages)
					}
					b.WriteString("\n")
				}
				if n == 0 {
					return "", fmt.Errorf("no pact file for provider %q", a.Provider)
				}
				head := fmt.Sprintf("Pact verification against %s: %d passed, %d failed, %d skipped.\n\n", a.BaseURL, total["pass"], total["fail"]+total["error"], total["skipped"])
				return strings.TrimRight(head+b.String(), "\n"), nil
			},
		},
	}
}

func loadPacts(c Config, only string) (*scan.Result, []*pact.File, error) {
	res, err := scan.Do(scan.Options{Dir: c.Root, Now: c.Now})
	if err != nil {
		return nil, nil, err
	}
	rels := pact.Find(res.Workspace)
	if only != "" {
		rel := filepath.ToSlash(filepath.Clean(filepath.FromSlash(only)))
		if _, err := scan.Within(c.Root, rel); err != nil {
			return nil, nil, err
		}
		rels = []string{rel}
	}
	if len(rels) == 0 {
		return nil, nil, fmt.Errorf("no Pact files found (looked in pacts/, target/pacts/, build/pacts/ and for JSON pacts anywhere); run the consumer's Pact tests first")
	}
	files, errs := pact.LoadAll(c.Root, rels)
	if len(files) == 0 {
		return nil, nil, fmt.Errorf("could not read the pact files: %s", strings.Join(errs, "; "))
	}
	return res, files, nil
}

// pactChecks checks each pact against its provider's contract. specOverride forces one contract;
// override maps a contract file to a different version of it (e.g. the changed one).
func pactChecks(root string, res *scan.Result, files []*pact.File, specOverride string, override map[string]*apispec.Spec) ([]pact.Check, error) {
	var specs []*apispec.Spec
	if specOverride != "" {
		s, err := pickSpecs(root, res, specOverride)
		if err != nil {
			return nil, err
		}
		specs = s
	} else {
		specs, _ = apispec.LoadAll(root, res.Workspace.Specs)
	}
	for i, s := range specs {
		if o, ok := override[s.File]; ok {
			specs[i] = o
		}
	}
	var out []pact.Check
	for _, f := range files {
		s, why := pact.ProviderSpec(f.Provider, specs, res.Workspace)
		if s == nil {
			out = append(out, pact.Check{Pact: f, Reason: why})
			continue
		}
		out = append(out, pact.CheckFile(f, s))
	}
	return out, nil
}

func renderPactChecks(checks []pact.Check) string {
	var b strings.Builder
	tot, totBroken := 0, 0
	for _, ch := range checks {
		f := ch.Pact
		if ch.Spec == "" {
			fmt.Fprintf(&b, "## %s → %s (%s): not checked, %s\n\n", f.Consumer, f.Provider, f.Path, ch.Reason)
			continue
		}
		ok, broken, warn := ch.Counts()
		tot += ok + broken + warn
		totBroken += broken
		state := "all compatible"
		if broken > 0 {
			state = fmt.Sprintf("%d BROKEN", broken)
		}
		fmt.Fprintf(&b, "## %s → %s (%s vs %s): %d interactions, %s", f.Consumer, f.Provider, f.Path, ch.Spec, len(ch.Results), state)
		if warn > 0 {
			fmt.Fprintf(&b, ", %d with warnings", warn)
		}
		b.WriteString("\n")
		for _, r := range ch.Results {
			if len(r.Problems) == 0 {
				continue
			}
			mark := "!"
			if r.Broken() {
				mark = "✗"
			}
			fmt.Fprintf(&b, "- %s %q %s %s", mark, r.Interaction.Description, r.Interaction.Request.Method, r.Interaction.Request.Path)
			if r.Operation != "" {
				fmt.Fprintf(&b, " (%s)", r.Operation)
			}
			b.WriteString("\n")
			for _, p := range r.Problems {
				fmt.Fprintf(&b, "    %s: %s\n", p.Severity, p.Text)
			}
		}
		if f.Messages > 0 {
			fmt.Fprintf(&b, "- %d message interactions not checked (only HTTP is)\n", f.Messages)
		}
		b.WriteString("\n")
	}
	head := fmt.Sprintf("Pact check: %d consumer interactions in %d pact files, %d broken against the provider contracts.\n", tot, len(checks), totBroken)
	if totBroken > 0 {
		head += "Broken means the provider, as its contract describes it, can't give the consumer what its tests expect: fix the contract (and provider) or the consumer before releasing.\n"
	}
	return strings.TrimRight(head+"\n"+b.String(), "\n")
}
