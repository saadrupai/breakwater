package contract

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/saadrupai/breakwater/internal/apispec"
	"github.com/saadrupai/breakwater/internal/detect"
	"github.com/saadrupai/breakwater/internal/inventory"
)

func spec(t *testing.T, name, body string) *apispec.Spec {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	_ = os.WriteFile(p, []byte(body), 0o644)
	s, err := apispec.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

const v1 = `openapi: 3.0.3
info: {title: orders, version: "1"}
paths:
  /orders:
    post:
      requestBody:
        content:
          application/json:
            schema:
              type: object
              required: [sku]
              properties:
                sku: {type: string}
                qty: {type: integer}
                kind: {type: string, enum: [standard, express]}
      responses:
        '201':
          description: ok
          content:
            application/json:
              schema:
                type: object
                required: [id, status]
                properties:
                  id: {type: integer}
                  status: {type: string, enum: [new, paid]}
                  total: {type: number}
  /orders/{id}:
    get:
      parameters: [{name: id, in: path, required: true, schema: {type: integer}}]
      responses: {'200': {description: ok}}
  /legacy:
    get:
      responses: {'200': {description: ok}}
`

const v2 = `openapi: 3.0.3
info: {title: orders, version: "2"}
paths:
  /orders:
    post:
      parameters: [{name: tenant, in: header, required: true, schema: {type: string}}]
      requestBody:
        content:
          application/json:
            schema:
              type: object
              required: [sku, qty]
              properties:
                sku: {type: string}
                qty: {type: string}
                kind: {type: string, enum: [standard]}
                note: {type: string}
      responses:
        '201':
          description: ok
          content:
            application/json:
              schema:
                type: object
                required: [id]
                properties:
                  id: {type: integer}
                  status: {type: string, enum: [new, paid, refunded]}
  /orders/{id}:
    get:
      parameters: [{name: id, in: path, required: true, schema: {type: integer}}]
      responses: {'200': {description: ok}}
  /orders/{id}/cancel:
    post:
      responses: {'200': {description: ok}}
`

func TestHTTPBreakingChanges(t *testing.T) {
	changes := Diff(spec(t, "v1.yaml", v1), spec(t, "v2.yaml", v2))
	var breaking, safe []string
	for _, c := range changes {
		if c.Severity == Breaking {
			breaking = append(breaking, c.Op+": "+c.What)
		} else {
			safe = append(safe, c.Op+": "+c.What)
		}
	}
	all := strings.Join(breaking, "\n")
	for _, want := range []string{
		"GET /legacy: operation removed",
		`POST /orders: new required header parameter "tenant"`,
		`POST /orders: request field "qty" type integer → string`,
		`POST /orders: request field "qty" is now required`,
		`POST /orders: request field "kind" no longer accepts express`,
		`POST /orders: response 201 field "total" removed`,
		`POST /orders: response 201 field "status" can now be refunded, which old clients don't expect`,
		`POST /orders: response 201 field "status" is no longer guaranteed`,
	} {
		if !strings.Contains(all, want) {
			t.Errorf("missing breaking change %q in:\n%s", want, all)
		}
	}
	if s := strings.Join(safe, "\n"); !strings.Contains(s, "POST /orders/{id}/cancel: operation added") || !strings.Contains(s, `request field "note" added`) {
		t.Errorf("safe changes:\n%s", s)
	}
	if strings.Contains(all, "GET /orders/{id}") {
		t.Error("an unchanged operation must not be reported")
	}
	if changes[0].Severity != Breaking {
		t.Error("breaking changes come first")
	}
}

func TestProtoWireRules(t *testing.T) {
	old := spec(t, "a.proto", "syntax = \"proto3\";\npackage p;\nservice S {\n  rpc Get(GetReq) returns (Item);\n  rpc Gone(GetReq) returns (Item);\n}\nmessage Item {\n  string id = 1;\n  int64 price = 2;\n  string note = 3;\n  repeated string tags = 4;\n}\n")
	cur := spec(t, "b.proto", "syntax = \"proto3\";\npackage p;\nservice S {\n  rpc Get(GetReq) returns (ItemV2);\n  rpc Add(GetReq) returns (Item);\n}\nmessage Item {\n  string id = 1;\n  string price = 2;\n  string label = 3;\n  repeated string tags = 5;\n}\n")
	got := ""
	for _, c := range Diff(old, cur) {
		got += c.Severity + " | " + c.Op + " | " + c.What + "\n"
	}
	for _, want := range []string{
		"breaking | p.S/Gone | operation removed",
		"breaking | p.S/Get | signature changed from (GetReq) → Item to (GetReq) → ItemV2",
		`breaking | message Item | field "price" type int64 → string`,
		`breaking | message Item | field "note" removed and its number 3 reused by "label"`,
		`breaking | message Item | field "tags" number 4 → 5`,
		"safe | p.S/Add | operation added",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

func TestConsumersInOtherServices(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"orders/go.mod":             "module orders\n",
		"orders/api.go":             "package orders\n// mux.HandleFunc(\"POST /orders\", create)\n",
		"web/package.json":          `{"name":"web"}`,
		"web/src/api.ts":            "export const create = (b) => fetch(`${base}/orders`, {method: 'POST', body: b});\nexport const one = (id) => fetch(`${base}/orders/${id}`);\n",
		"web/src/api.test.ts":       "fetch('/orders') // tests are not consumers\n",
		"billing/pyproject.toml":    "[project]\nname='billing'\n",
		"billing/billing/client.py": "requests.get(BASE + '/orders/' + str(order_id))\n",
		"billing/billing/other.py":  "requests.get(BASE + '/orderstatus')\n",
	}
	for rel, body := range files {
		p := filepath.Join(root, rel)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte(body), 0o644)
	}
	ws, _ := detect.Scan(root)
	invs := inventory.Build(ws)
	s := spec(t, "v1.yaml", v1)
	got := map[string][]string{}
	for _, c := range Consumers(root, invs, "orders", s, []string{"POST /orders", "GET /orders/{id}"}) {
		got[c.Op] = append(got[c.Op], c.Where)
	}
	if len(got["POST /orders"]) != 1 || got["POST /orders"][0] != "web/src/api.ts:1" {
		t.Errorf("POST /orders consumers: %v", got)
	}
	if len(got["GET /orders/{id}"]) != 2 {
		t.Errorf("GET /orders/{id} is called by web (template) and billing (concatenation): %v", got)
	}
}
