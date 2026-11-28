package apitest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/saadrupai/breakwater/internal/apispec"
)

const spec = `openapi: 3.0.3
info: {title: Shop, version: "1"}
security:
  - bearerAuth: []
paths:
  /orders:
    get:
      security: []
      parameters:
        - {name: limit, in: query, schema: {type: integer, minimum: 1, maximum: 100}}
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema: {type: array, items: {$ref: '#/components/schemas/Order'}}
    post:
      requestBody:
        required: true
        content:
          application/json:
            schema: {$ref: '#/components/schemas/NewOrder'}
      responses:
        '201':
          description: created
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Order'}
  /orders/{id}:
    get:
      parameters:
        - {name: id, in: path, required: true, schema: {type: integer}}
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Order'}
        '404': {description: missing}
    delete:
      parameters:
        - {name: id, in: path, required: true, schema: {type: integer}}
      responses:
        '204': {description: gone}
  /health:
    get:
      security: []
      responses:
        '200': {description: ok}
components:
  schemas:
    NewOrder:
      type: object
      required: [sku, qty]
      properties:
        sku: {type: string, minLength: 3}
        qty: {type: integer, minimum: 1, maximum: 99}
    Order:
      type: object
      required: [id, sku, qty]
      properties:
        id: {type: integer}
        sku: {type: string}
        qty: {type: integer}
`

func loadSpec(t *testing.T) *apispec.Spec {
	t.Helper()
	p := filepath.Join(t.TempDir(), "openapi.yaml")
	_ = os.WriteFile(p, []byte(spec), 0o644)
	s, err := apispec.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestMeasureFindsTestedOperationsAcrossLanguages(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"api_test.go":    "req := httptest.NewRequest(http.MethodGet, \"/orders?limit=5\", nil)\nreq2 := httptest.NewRequest(http.MethodPost,\n  \"/orders\", body)\n",
		"orders.test.ts": "await request(app).get(`/orders/${id}`).expect(200)\n",
		"test_health.py": "def test_health(client):\n    r = client.get('/health')\n",
		"other_test.go":  "url := \"/orders/\" + strconv.Itoa(id) // used with Delete below\nreq, _ := http.NewRequest(\"DELETE\", url, nil)\n",
	}
	var list []string
	for name, body := range files {
		_ = os.WriteFile(filepath.Join(root, name), []byte(body), 0o644)
		list = append(list, name)
	}
	cov := Measure(root, loadSpec(t), list)
	tested := map[string]bool{}
	for _, u := range cov.Uses {
		tested[u.Op.Method+" "+u.Op.Path] = u.Tested
	}
	want := map[string]bool{"GET /orders": true, "POST /orders": true, "GET /orders/{id}": true, "DELETE /orders/{id}": true, "GET /health": true}
	for op, w := range want {
		if tested[op] != w {
			t.Errorf("%s tested=%v, want %v", op, tested[op], w)
		}
	}
	cov2 := Measure(root, loadSpec(t), []string{"test_health.py"})
	if cov2.Tested != 1 || cov2.Total != 5 || cov2.Percent != 20 {
		t.Errorf("only /health tested: %+v", cov2)
	}
	if first := UntestedFirst(cov2.Uses)[0]; first.Tested {
		t.Error("untested operations should sort first")
	}
}

func TestMethodMustMatch(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "a_test.go"), []byte("r := httptest.NewRequest(http.MethodPost, \"/health\", nil)\n"), 0o644)
	cov := Measure(root, loadSpec(t), []string{"a_test.go"})
	for _, u := range cov.Uses {
		if u.Op.Path == "/health" && u.Tested {
			t.Error("a POST to /health does not test GET /health")
		}
	}
}

func TestGenerateCases(t *testing.T) {
	cases := Generate(loadSpec(t), Options{})
	by := map[string][]Case{}
	for _, c := range cases {
		by[c.Op] = append(by[c.Op], c)
	}
	kinds := func(op string) map[string]int {
		k := map[string]int{}
		for _, c := range by[op] {
			k[c.Kind]++
		}
		return k
	}
	post := kinds("POST /orders")
	if post[Happy] != 1 || post[MissingRequired] != 2 || post[WrongType] != 2 || post[OutOfRange] != 2 || post[NoAuth] != 1 {
		t.Errorf("POST /orders cases: %v", post)
	}
	for _, c := range by["POST /orders"] {
		if c.Kind == Happy {
			b := c.Body.(map[string]any)
			if b["sku"] != "test" || b["qty"] != 1 || c.Safe || c.Expect != "201" {
				t.Errorf("happy body respects minLength/minimum and is a write: %+v", c)
			}
		}
	}
	get := kinds("GET /orders/{id}")
	if get[UnknownID] != 1 || get[NoAuth] != 1 {
		t.Errorf("GET /orders/{id}: %v", get)
	}
	for _, c := range by["GET /orders/{id}"] {
		if c.Kind == Happy && !strings.Contains(c.Skip, "needs a real id") {
			t.Errorf("happy GET by id needs a real id: %+v", c)
		}
		if c.Kind == UnknownID && (c.Path != "/orders/987654321" || c.Expect != "404") {
			t.Errorf("unknown id: %+v", c)
		}
	}
	for _, c := range by["DELETE /orders/{id}"] {
		if c.Kind == Happy && c.Skip == "" {
			t.Error("a DELETE happy path must never be sent")
		}
	}
	if k := kinds("GET /orders"); k[BadQuery] != 1 || k[NoAuth] != 0 {
		t.Errorf("GET /orders (public, limit 1..100): %v", k)
	}
	withID := Generate(loadSpec(t), Options{IDs: map[string]string{"id": "7"}})
	for _, c := range withID {
		if c.Op == "GET /orders/{id}" && c.Kind == Happy && (c.Skip != "" || c.Path != "/orders/7") {
			t.Errorf("with a known id the happy path runs: %+v", c)
		}
	}
}

// buggyShop implements the contract with four planted bugs.
func buggyShop() http.Handler {
	mux := http.NewServeMux()
	write := func(w http.ResponseWriter, code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	mux.HandleFunc("GET /orders", func(w http.ResponseWriter, r *http.Request) {
		// bug 1: limit isn't validated (limit=0 accepted)
		write(w, 200, []any{map[string]any{"id": 1, "sku": "abc", "qty": 2}})
	})
	mux.HandleFunc("POST /orders", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			write(w, 401, map[string]any{"error": "auth"})
			return
		}
		var in map[string]any
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			write(w, 400, map[string]any{"error": "json"})
			return
		}
		if _, ok := in["sku"]; !ok {
			write(w, 400, map[string]any{"error": "sku required"})
			return
		}
		// bug 2: qty is never checked (missing, wrong type, out of range all accepted)
		if s, ok := in["sku"].(string); !ok || len(s) < 3 {
			write(w, 422, map[string]any{"error": "sku"})
			return
		}
		// bug 3: response is missing the required "qty"
		write(w, 201, map[string]any{"id": 9, "sku": in["sku"]})
	})
	mux.HandleFunc("GET /orders/{id}", func(w http.ResponseWriter, r *http.Request) {
		// bug 4: no auth check, and unknown ids crash
		if r.PathValue("id") == "1" {
			write(w, 200, map[string]any{"id": 1, "sku": "abc", "qty": 2})
			return
		}
		write(w, 500, map[string]any{"error": "nil pointer"})
	})
	mux.HandleFunc("DELETE /orders/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(401)
			return
		}
		w.WriteHeader(404)
	})
	return mux
}

func TestProbeCatchesPlantedBugs(t *testing.T) {
	srv := httptest.NewServer(buggyShop())
	defer srv.Close()
	s := loadSpec(t)
	cases := Generate(s, Options{IDs: map[string]string{"id": "1"}})

	safeOnly, err := Probe(s, cases, ProbeOptions{BaseURL: srv.URL, Auth: "Bearer test"})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range safeOnly {
		if r.Case.Op == "POST /orders" && r.Case.Kind == Happy && r.Outcome != "skipped" {
			t.Errorf("without allow writes, POST happy path must be skipped: %+v", r)
		}
	}

	results, _ := Probe(s, cases, ProbeOptions{BaseURL: srv.URL, Auth: "Bearer test", AllowWrites: true})
	got := map[string]string{}
	for _, r := range results {
		got[r.Case.Op+" | "+r.Case.Kind+" | "+r.Case.Detail] = r.Outcome + " " + r.Problem
	}
	expect := map[string]string{
		"GET /orders | invalid query parameter | limit below minimum 1":   "fail",                                                           // bug 1
		"POST /orders | missing required field | without qty":             "fail",                                                           // bug 2
		"POST /orders | out of range | qty below minimum 1":               "fail",                                                           // bug 2
		"POST /orders | happy path | valid request built from the schema": "fail response doesn't match the contract: body.qty is required", // bug 3
		"GET /orders/{id} | unknown id | id that doesn't exist":           "server-error",                                                   // bug 4
		"GET /orders/{id} | no credentials | request without credentials": "fail got 200, expected 401|403",                                 // bug 4
		"POST /orders | missing required field | without sku":             "pass",
		"POST /orders | no credentials | request without credentials":     "pass",
		"GET /orders | happy path | valid request built from the schema":  "pass",
		"DELETE /orders/{id} | unknown id | id that doesn't exist":        "pass",
	}
	for k, w := range expect {
		if !strings.HasPrefix(got[k], w) {
			t.Errorf("%s:\n  got  %q\n  want %q", k, got[k], w)
		}
	}
}

func TestCrashThatDropsTheConnectionIsAServerError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /orders/{id}", func(w http.ResponseWriter, r *http.Request) {
		var p *struct{ X int }
		_ = p.X // nil pointer: net/http recovers and closes the connection
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	s := loadSpec(t)
	var cases []Case
	for _, c := range Generate(s, Options{}) {
		if c.Op == "GET /orders/{id}" && c.Kind == UnknownID {
			cases = append(cases, c)
		}
	}
	res, err := Probe(s, cases, ProbeOptions{BaseURL: srv.URL})
	if err != nil || len(res) != 1 || res[0].Outcome != "server-error" || !strings.Contains(res[0].Problem, "crashed") {
		t.Errorf("crash: %+v %v", res, err)
	}
}

func TestProbeRefusesRemoteHosts(t *testing.T) {
	for _, base := range []string{"https://api.example.com", "http://10.0.0.5:8080", "http://192.168.1.2", "ftp://localhost", "localhost:8080"} {
		if _, err := LocalOnly(base); err == nil {
			t.Errorf("%s must be refused", base)
		}
	}
	for _, base := range []string{"http://localhost:8080", "http://127.0.0.1:3000/api", "http://[::1]:9000", "http://app.localhost"} {
		if _, err := LocalOnly(base); err != nil {
			t.Errorf("%s should be allowed: %v", base, err)
		}
	}
}
