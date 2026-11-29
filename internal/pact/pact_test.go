package pact

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/saadrupai/breakwater/internal/apispec"
	"github.com/saadrupai/breakwater/internal/detect"
)

const ordersSpec = `openapi: 3.0.0
info:
  title: Orders Service
servers:
  - url: http://localhost:8080/api
paths:
  /orders/{id}:
    get:
      parameters:
        - name: id
          in: path
          required: true
          schema:
            type: integer
        - name: expand
          in: query
          schema:
            type: string
            enum: [items, customer]
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/Order'
        "404":
          description: missing
  /orders:
    post:
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              required: [item, qty]
              properties:
                item:
                  type: string
                qty:
                  type: integer
      responses:
        "201":
          description: created
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/Order'
components:
  schemas:
    Order:
      type: object
      required: [id, status, total]
      properties:
        id:
          type: integer
        status:
          type: string
          enum: [pending, paid]
        total:
          type: number
        note:
          type: string
        items:
          type: array
          items:
            type: object
            properties:
              sku:
                type: string
`

// v3 pact written by a "web" consumer.
const webPact = `{
  "consumer": {"name": "web"},
  "provider": {"name": "orders-service"},
  "interactions": [
    {"description": "an order", "providerStates": [{"name": "order 1 exists", "params": {"id": 1}}],
     "request": {"method": "GET", "path": "/api/orders/1", "query": {"expand": ["items"]}},
     "response": {"status": 200, "headers": {"Content-Type": "application/json"},
       "body": {"id": 1, "status": "paid", "total": 9.5, "total_cents": 950, "items": [{"sku": "A1"}]},
       "matchingRules": {"body": {"$": {"matchers": [{"match": "type"}]}, "$.items": {"matchers": [{"match": "type", "min": 1}]}}}}},
    {"description": "a missing order", "request": {"method": "GET", "path": "/api/orders/999"}, "response": {"status": 404}},
    {"description": "a bad id", "request": {"method": "GET", "path": "/api/orders/abc"}, "response": {"status": 404}},
    {"description": "create without qty", "request": {"method": "POST", "path": "/api/orders", "headers": {"Content-Type": "application/json"}, "body": {"item": "x"}},
     "response": {"status": 201, "body": {"id": 2, "status": "pending", "total": 0}}},
    {"description": "delete", "request": {"method": "DELETE", "path": "/api/orders/1"}, "response": {"status": 204}},
    {"description": "shipped order", "request": {"method": "GET", "path": "/api/orders/2"}, "response": {"status": 200, "body": {"id": 2, "status": "shipped", "total": 1}}},
    {"description": "server error", "request": {"method": "GET", "path": "/api/orders/3"}, "response": {"status": 500}}
  ],
  "metadata": {"pactSpecification": {"version": "3.0.0"}}
}`

// v2 pact with a string query and v2-style rules.
const mobilePact = `{
  "consumer": {"name": "mobile"},
  "provider": {"name": "Orders"},
  "interactions": [
    {"description": "order with note", "providerState": "order 5 exists",
     "request": {"method": "GET", "path": "/api/orders/5", "query": "expand=customer"},
     "response": {"status": 200, "body": {"id": 5, "status": "pending", "total": 3, "note": "hi"},
       "matchingRules": {"$.body.id": {"match": "type"}, "$.body.note": {"match": "regex", "regex": "\\w+"}}}}
  ],
  "metadata": {"pactSpecification": {"version": "2.0.0"}}
}`

// v4 pact with a typed body and a message interaction.
const v4Pact = `{
  "consumer": {"name": "billing"},
  "provider": {"name": "orders"},
  "interactions": [
    {"type": "Synchronous/HTTP", "description": "order", "request": {"method": "GET", "path": "/api/orders/7"},
     "response": {"status": 200, "body": {"content": {"id": 7, "status": "paid", "total": 2}, "contentType": "application/json", "encoded": false}}},
    {"type": "Asynchronous/Messages", "description": "order paid event", "contents": {"content": {"id": 7}}}
  ],
  "metadata": {"pactSpecification": {"version": "4.0"}}
}`

func workspace(t *testing.T) (string, *detect.Workspace) {
	t.Helper()
	root := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("orders/go.mod", "module orders\n")
	write("orders/api/openapi.yaml", ordersSpec)
	write("web/package.json", `{"name":"web"}`)
	write("web/pacts/web-orders-service.json", webPact)
	write("mobile/package.json", `{"name":"mobile"}`)
	write("mobile/pacts/mobile-orders.json", mobilePact)
	write("billing/package.json", `{"name":"billing"}`)
	write("billing/target/pacts/billing-orders.json", v4Pact) // target/ is normally skipped
	write("web/src/data.json", `{"consumer": "not a pact"}`)
	detect.IgnoredFunc = func(string) []string { return nil }
	ws, err := detect.Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	return root, ws
}

func TestFindAndLoad(t *testing.T) {
	root, ws := workspace(t)
	found := Find(ws)
	want := []string{"billing/target/pacts/billing-orders.json", "mobile/pacts/mobile-orders.json", "web/pacts/web-orders-service.json"}
	if strings.Join(found, ",") != strings.Join(want, ",") {
		t.Fatalf("found %v, want %v", found, want)
	}
	files, errs := LoadAll(root, found)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	v4, mobile, web := files[0], files[1], files[2]
	if v4.Messages != 1 || len(v4.Interactions) != 1 || v4.Interactions[0].Response.Body.(map[string]any)["id"] != 7.0 {
		t.Errorf("v4: %+v", v4)
	}
	if mobile.Spec != "2.0.0" || mobile.Interactions[0].Request.Query["expand"][0] != "customer" || mobile.Interactions[0].States[0].Name != "order 5 exists" {
		t.Errorf("v2: %+v", mobile.Interactions[0])
	}
	if !loose(mobile.Interactions[0].Rules, "body", "$.id") || loose(mobile.Interactions[0].Rules, "body", "$.status") {
		t.Errorf("v2 rules: %+v", mobile.Interactions[0].Rules)
	}
	if web.Consumer != "web" || len(web.Interactions) != 7 || web.Interactions[0].States[0].Params["id"] != 1.0 {
		t.Errorf("v3: %+v", web)
	}
	if !loose(web.Interactions[0].Rules, "body", "$.items[0].sku") {
		t.Error("a type matcher on $ covers nested fields")
	}
}

func TestCheckAgainstOpenAPI(t *testing.T) {
	root, ws := workspace(t)
	specs, _ := apispec.LoadAll(root, ws.Specs)
	files, _ := LoadAll(root, Find(ws))
	for _, f := range files {
		if s, why := ProviderSpec(f.Provider, specs, ws); s == nil {
			t.Fatalf("no spec for %s: %s", f.Provider, why)
		}
	}
	web := files[2]
	spec, _ := ProviderSpec(web.Provider, specs, ws)
	c := CheckFile(web, spec)
	ok, broken, warn := c.Counts()
	got := map[string]string{}
	for _, r := range c.Results {
		var parts []string
		for _, p := range r.Problems {
			parts = append(parts, p.Severity+": "+p.Text)
		}
		got[r.Interaction.Description] = strings.Join(parts, " | ")
	}
	expect := map[string][]string{
		"an order":           {"broken: the consumer reads response field total_cents, the contract doesn't have it", "warning: the consumer reads response field items, which the contract marks optional"},
		"a missing order":    nil,
		"a bad id":           {`broken: path parameter id = "abc": the contract says integer`},
		"create without qty": {"broken: request field $.qty is required by the provider but not sent"},
		"delete":             {"broken: DELETE /api/orders/1 is not in the provider contract (it has GET for this path)"},
		"shipped order":      {"broken: the consumer expects response field status = shipped, the contract only allows [pending paid]"},
		"server error":       {"broken: the consumer expects status 500, the contract only documents 200, 404"},
	}
	for d, wants := range expect {
		if wants == nil && got[d] != "" {
			t.Errorf("%s: unexpected %s", d, got[d])
		}
		for _, w := range wants {
			if !strings.Contains(got[d], w) {
				t.Errorf("%s: missing %q in %q", d, w, got[d])
			}
		}
	}
	if ok != 1 || broken != 6 || warn != 0 {
		t.Errorf("counts ok=%d broken=%d warn=%d", ok, broken, warn)
	}
	// the v2 pact is clean: regex on note, enum value allowed, optional note is only a warning
	mc := CheckFile(files[1], spec)
	if _, b, _ := mc.Counts(); b != 0 {
		t.Errorf("mobile: %+v", mc.Results)
	}
}

func TestProviderSpecChoice(t *testing.T) {
	a := &apispec.Spec{File: "orders/openapi.yaml", Format: "openapi3", Title: "Orders API"}
	b := &apispec.Spec{File: "users/openapi.yaml", Format: "openapi3", Title: "Users"}
	p := &apispec.Spec{File: "proto/orders.proto", Format: "proto"}
	if s, _ := ProviderSpec("orders-service", []*apispec.Spec{a, b, p}, nil); s != a {
		t.Error("orders-service -> Orders API")
	}
	if s, _ := ProviderSpec("UserService", []*apispec.Spec{a, b}, nil); s != b {
		t.Error("UserService -> users folder")
	}
	if s, why := ProviderSpec("payments", []*apispec.Spec{a, b}, nil); s != nil || !strings.Contains(why, "pass spec") {
		t.Error("unknown provider with several specs must ask")
	}
	if s, _ := ProviderSpec("anything", []*apispec.Spec{a, p}, nil); s != a {
		t.Error("a single HTTP spec is the provider")
	}
}

func TestVerify(t *testing.T) {
	var mu sync.Mutex
	var states []string
	stateSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		data, _ := io.ReadAll(r.Body)
		json.Unmarshal(data, &body)
		mu.Lock()
		states = append(states, body["action"].(string)+":"+body["state"].(string))
		mu.Unlock()
	}))
	defer stateSrv.Close()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		switch {
		case r.URL.Path == "/api/orders/1" && r.URL.Query().Get("expand") == "items":
			w.Write([]byte(`{"id": 1, "status": "pending", "total": 12, "total_cents": 1200, "items": [{"sku": "B2"}, {"sku": "C3"}], "extra": true}`))
		case r.URL.Path == "/api/orders/2":
			w.Write([]byte(`{"id": 2, "status": "paid", "total": 1}`))
		case r.URL.Path == "/api/orders/5":
			w.Write([]byte(`{"id": 50, "status": "pending", "total": 3, "note": "hello"}`))
		default:
			w.WriteHeader(404)
			w.Write([]byte(`{}`))
		}
	}))
	defer provider.Close()
	root, ws := workspace(t)
	files, _ := LoadAll(root, Find(ws))

	out, err := Verify(files[2], VerifyOptions{BaseURL: provider.URL, StateURL: stateSrv.URL})
	if err != nil {
		t.Fatal(err)
	}
	res := map[string]Outcome{}
	for _, o := range out {
		res[o.Interaction.Description] = o
	}
	if o := res["an order"]; o.Result != "pass" {
		t.Errorf("type matchers, extra keys and eachLike should pass: %+v", o)
	}
	if o := res["a missing order"]; o.Result != "pass" {
		t.Errorf("404: %+v", o)
	}
	if o := res["shipped order"]; o.Result != "fail" || !strings.Contains(strings.Join(o.Problems, " "), `status = "paid", the consumer expects "shipped"`) {
		t.Errorf("exact value: %+v", o)
	}
	if o := res["server error"]; o.Result != "fail" || !strings.Contains(o.Problems[0], "status 404, the consumer expects 500") {
		t.Errorf("status: %+v", o)
	}
	if o := res["create without qty"]; o.Result != "skipped" {
		t.Errorf("writes need allow_writes: %+v", o)
	}
	mu.Lock()
	if strings.Join(states, ",") != "setup:order 1 exists,teardown:order 1 exists" {
		t.Errorf("states: %v", states)
	}
	mu.Unlock()

	// v2 rules: id by type, note by regex, status exact
	out, _ = Verify(files[1], VerifyOptions{BaseURL: provider.URL})
	if out[0].Result != "pass" {
		t.Errorf("v2 without state url still tries GETs: %+v", out[0])
	}

	if _, err := Verify(files[1], VerifyOptions{BaseURL: "http://example.com"}); err == nil {
		t.Error("remote providers must be refused")
	}
}

// Files written by pact-js 13.2 (Pact Rust core 1.2.3): v3 and v4.
func TestRealPactJSOutput(t *testing.T) {
	spec, err := apispec.Load("testdata/orders-openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	web, err := Load(".", "testdata/web-orders-service.json")
	if err != nil {
		t.Fatal(err)
	}
	billing, err := Load(".", "testdata/billing-orders-service.json")
	if err != nil {
		t.Fatal(err)
	}
	if web.Spec != "3.0.0" || len(web.Interactions) != 2 || web.Interactions[0].Request.Query["expand"][0] != "items" {
		t.Errorf("v3: %+v", web)
	}
	r := ruleAt(web.Interactions[0].Rules, "body", "$.status")
	if r == nil || r.Match != "regex" || r.Regex != "paid|pending" {
		t.Errorf("v3 regex rule: %+v", r)
	}
	if billing.Spec != "4.0" || len(billing.Interactions) != 1 || billing.Interactions[0].Response.Headers["Content-Type"] != "application/json" {
		t.Errorf("v4: %+v", billing.Interactions)
	}
	if _, b, _ := CheckFile(web, spec).Counts(); b != 0 {
		t.Errorf("web fits the contract: %+v", CheckFile(web, spec).Results)
	}
	bc := CheckFile(billing, spec)
	if _, b, _ := bc.Counts(); b != 1 || !strings.Contains(bc.Results[0].Problems[0].Text, "discount_code") {
		t.Errorf("billing reads discount_code: %+v", bc.Results)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/orders/1":
			w.Write([]byte(`{"id": 1, "status": "paid", "total": "9.50", "items": [{"sku": "A1"}]}`))
		case "/orders/7":
			w.Write([]byte(`{"id": 7, "total": 2.5, "discount_code": "SPRING"}`))
		case "/orders":
			w.WriteHeader(201)
			w.Write([]byte(`{"id": 2, "status": "pending", "total": 0}`))
		}
	}))
	defer srv.Close()
	out, _ := Verify(web, VerifyOptions{BaseURL: srv.URL, AllowWrites: true})
	if out[0].Result != "fail" || !strings.Contains(out[0].Problems[0], `total = "9.50", the consumer expects a number`) || out[1].Result != "pass" {
		t.Errorf("web verify: %+v", out)
	}
	out, _ = Verify(billing, VerifyOptions{BaseURL: srv.URL})
	if out[0].Result != "pass" {
		t.Errorf("billing verify with the state already there: %+v", out)
	}
}
