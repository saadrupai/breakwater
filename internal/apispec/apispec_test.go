package apispec

import (
	"os"
	"path/filepath"
	"testing"
)

const openapi3 = `openapi: 3.0.3
info: {title: Shop, version: "1"}
servers:
  - url: http://localhost:8080/api/v1
security:
  - bearerAuth: []
paths:
  /orders:
    get:
      operationId: listOrders
      security: []
      parameters:
        - $ref: '#/components/parameters/Limit'
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema:
                type: array
                items: {$ref: '#/components/schemas/Order'}
    post:
      operationId: createOrder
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
        '400': {description: bad}
  /orders/{id}:
    parameters:
      - name: id
        in: path
        schema: {type: integer, minimum: 1}
    get:
      responses:
        '200': {description: ok}
        '404': {description: missing}
components:
  parameters:
    Limit:
      name: limit
      in: query
      schema: {type: integer, minimum: 1, maximum: 100}
  schemas:
    NewOrder:
      type: object
      required: [sku, qty]
      properties:
        sku: {type: string, minLength: 3}
        qty: {type: integer, minimum: 1, maximum: 99}
        kind: {type: string, enum: [standard, express]}
    Order:
      allOf:
        - $ref: '#/components/schemas/NewOrder'
        - type: object
          required: [id]
          properties:
            id: {type: integer}
`

func load(t *testing.T, name, body string) *Spec {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	_ = os.WriteFile(p, []byte(body), 0o644)
	s, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestOpenAPI3(t *testing.T) {
	s := load(t, "api.yaml", openapi3)
	if s.Format != "openapi3" || s.Title != "Shop" || s.BasePath != "/api/v1" || len(s.Operations) != 3 {
		t.Fatalf("spec: %+v", s)
	}
	ops := map[string]Operation{}
	for _, o := range s.Operations {
		ops[o.Method+" "+o.Path] = o
	}
	list := ops["GET /orders"]
	if list.Secured || len(list.Params) != 1 || list.Params[0].Name != "limit" || *list.Params[0].Schema.Maximum != 100 {
		t.Errorf("list: %+v", list)
	}
	if list.Responses["200"] == nil || list.Responses["200"].Type != "array" || list.Responses["200"].Items.Ref != "Order" {
		t.Errorf("list response: %+v", list.Responses["200"])
	}
	create := ops["POST /orders"]
	if !create.Secured || !create.BodyRequired || create.Body.Ref != "NewOrder" || len(create.Body.Required) != 2 || *create.Body.Properties["sku"].MinLength != 3 {
		t.Errorf("create: %+v body %+v", create, create.Body)
	}
	if len(create.Body.Properties["kind"].Enum) != 2 {
		t.Errorf("enum: %+v", create.Body.Properties["kind"])
	}
	order := create.Responses["201"]
	if order == nil || order.Properties["id"] == nil || order.Properties["sku"] == nil || len(order.Required) != 3 {
		t.Errorf("allOf merge: %+v", order)
	}
	get := ops["GET /orders/{id}"]
	if len(get.Params) != 1 || !get.Params[0].Required || get.Params[0].In != "path" {
		t.Errorf("path-level parameter shared and required: %+v", get.Params)
	}
}

func TestSwagger2JSON(t *testing.T) {
	s := load(t, "swagger.json", `{"swagger":"2.0","info":{"title":"Old"},"basePath":"/v2",
	 "paths":{"/pets":{"post":{"parameters":[{"in":"body","name":"b","required":true,"schema":{"$ref":"#/definitions/Pet"}}],
	   "responses":{"200":{"description":"ok","schema":{"$ref":"#/definitions/Pet"}}}},
	   "get":{"parameters":[{"in":"query","name":"tag","type":"string","enum":["a","b"]}],"responses":{"200":{"description":"ok"}}}}},
	 "definitions":{"Pet":{"type":"object","required":["name"],"properties":{"name":{"type":"string"}}}}}`)
	if s.Format != "swagger2" || s.BasePath != "/v2" || len(s.Operations) != 2 {
		t.Fatalf("%+v", s)
	}
	for _, o := range s.Operations {
		if o.Method == "POST" && (o.Body == nil || o.Body.Required[0] != "name" || !o.BodyRequired || o.Responses["200"].Ref != "Pet") {
			t.Errorf("post: %+v", o)
		}
		if o.Method == "GET" && (len(o.Params) != 1 || len(o.Params[0].Schema.Enum) != 2) {
			t.Errorf("get params: %+v", o.Params)
		}
	}
}

func TestProto(t *testing.T) {
	s := load(t, "orders.proto", `syntax = "proto3";
package shop.orders.v1;
// rpc Fake(A) returns (B); in a comment
service OrderService {
  rpc CreateOrder(CreateOrderRequest) returns (Order);
  rpc WatchOrders(stream WatchRequest) returns (stream Order) {}
}
service Health {
  rpc Check(HealthRequest) returns (HealthResponse);
}
`)
	if len(s.Operations) != 3 {
		t.Fatalf("%+v", s.Operations)
	}
	if o := s.Operations[0]; o.Path != "shop.orders.v1.OrderService/CreateOrder" || o.Request != "CreateOrderRequest" || o.Streaming {
		t.Errorf("%+v", o)
	}
	if !s.Operations[1].Streaming || s.Operations[2].Path != "shop.orders.v1.Health/Check" {
		t.Errorf("%+v", s.Operations)
	}
}

func TestNotASpec(t *testing.T) {
	p := filepath.Join(t.TempDir(), "compose.yaml")
	_ = os.WriteFile(p, []byte("services:\n  db:\n    image: postgres\n"), 0o644)
	if _, err := Load(p); err == nil {
		t.Error("a compose file is not an API spec")
	}
}
