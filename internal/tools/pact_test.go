package tools

import (
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"

	"github.com/saadrupai/breakwater/internal/license"
	"github.com/saadrupai/breakwater/internal/mcp"
	"github.com/saadrupai/breakwater/internal/run"
)

const pactSpec = "openapi: 3.0.3\ninfo: {title: Orders, version: '1'}\npaths:\n  /orders/{id}:\n    get:\n      parameters: [{name: id, in: path, required: true, schema: {type: integer}}]\n      responses:\n        '200':\n          description: ok\n          content:\n            application/json:\n              schema:\n                type: object\n                required: [id, total]\n                properties:\n                  id: {type: integer}\n                  total: {type: number}\n        '404': {description: missing}\n"

const webOrdersPact = `{"consumer": {"name": "web"}, "provider": {"name": "orders"},
 "interactions": [
  {"description": "an order", "request": {"method": "GET", "path": "/orders/1"},
   "response": {"status": 200, "body": {"id": 1, "total": 9.5}, "matchingRules": {"body": {"$": {"matchers": [{"match": "type"}]}}}}},
  {"description": "no order", "request": {"method": "GET", "path": "/orders/2"}, "response": {"status": 404}}
 ], "metadata": {"pactSpecification": {"version": "3.0.0"}}}`

func toolsWithPlan(t *testing.T, root string, plan string) map[string]mcp.Tool {
	tools := map[string]mcp.Tool{}
	for _, tl := range All(Config{Root: root, Runner: run.Runner{Exec: run.RealExec, TempDir: t.TempDir()}, License: func() license.Status { return license.Status{Plan: plan} }}) {
		tools[tl.Name] = tl
	}
	return tools
}

func TestPactCheckVerifyAndContracts(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	gitRun(t, root, "init", "-q", "-b", "main")
	put(t, root, map[string]string{
		"orders/go.mod":             "module orders\n",
		"orders/api/openapi.yaml":   pactSpec,
		"orders/main.go":            "package main\n",
		"web/package.json":          `{"name":"web"}`,
		"web/pacts/web-orders.json": webOrdersPact,
	})
	gitRun(t, root, "add", ".")
	gitRun(t, root, "commit", "-qm", "base")
	tools := toolsWithPlan(t, root, license.Pro)

	out, err := call(t, tools["qa_pact"], `{}`)
	if err != nil || !strings.Contains(out, "2 consumer interactions in 1 pact files, 0 broken") || !strings.Contains(out, "all compatible") {
		t.Fatalf("clean pact: %v\n%s", err, out)
	}

	// the provider renames total -> amount: the diff is breaking AND the web pact breaks
	gitRun(t, root, "checkout", "-qb", "feature")
	put(t, root, map[string]string{"orders/api/openapi.yaml": strings.ReplaceAll(pactSpec, "total", "amount")})
	out, _ = call(t, tools["qa_pact"], `{}`)
	if !strings.Contains(out, "1 BROKEN") || !strings.Contains(out, "the consumer reads response field total, the contract doesn't have it") {
		t.Errorf("qa_pact after rename:\n%s", out)
	}
	out, _ = call(t, tools["qa_contracts"], `{}`)
	if !strings.Contains(out, "1 consumer pact interactions BREAKING") || !strings.Contains(out, `web "an order" (web/pacts/web-orders.json)`) {
		t.Errorf("qa_contracts should name the broken pact:\n%s", out)
	}
	out, _ = call(t, tools["qa_release"], `{}`)
	if !strings.Contains(out, "consumer pacts: 1 of 2 interactions BREAKING") {
		t.Errorf("qa_release should block on the broken pact:\n%s", out)
	}

	// replay against a running provider
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/orders/1" {
			w.Write([]byte(`{"id": 1, "amount": 3}`))
			return
		}
		w.WriteHeader(404)
	}))
	defer srv.Close()
	out, err = call(t, tools["qa_pact_verify"], `{"base_url": "`+srv.URL+`"}`)
	if err != nil || !strings.Contains(out, "1 passed, 1 failed") || !strings.Contains(out, "total is missing") {
		t.Errorf("verify: %v\n%s", err, out)
	}
	if _, err := call(t, tools["qa_pact_verify"], `{"base_url": "http://example.com"}`); err == nil {
		t.Error("only local providers")
	}

	free := toolsWithPlan(t, root, license.Free)
	if _, err := call(t, free["qa_pact"], `{}`); err == nil {
		t.Error("qa_pact is Pro")
	}
}
