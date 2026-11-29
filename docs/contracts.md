# Contracts between services (Pro)

When one service changes its API, the services that call it can break without any of their own code changing. `qa_contracts` catches that before you merge.

## What it does

1. Finds contract files (OpenAPI, Swagger, `.proto`) that changed compared with the base (your branch since main, or a `base` you pass).
2. Compares each with its version at the base commit.
3. Classifies every difference as **breaking** or **safe**.
4. For breaking changes, finds the code in **other projects of the workspace** that calls the affected operations, with file and line.

## What counts as breaking

**HTTP (OpenAPI / Swagger)**

- an operation was removed;
- a new required parameter, or an existing parameter became required;
- a parameter type changed;
- a request field became required, or changed type;
- a request enum no longer accepts a value;
- a response field was removed, changed type, or is no longer guaranteed;
- a response enum can return a value old clients don't expect;
- a documented success status is no longer returned.

**gRPC (protobuf wire rules)**

- an RPC was removed, or its request/response type or streaming mode changed;
- a message was removed;
- a field's number or type changed;
- a field was removed, especially if its number was reused by another field (old clients will misread data).

Safe changes (new operations, new optional fields, new response fields) are listed too.

## Finding callers

Callers are found in the source code (not tests) of the other projects: HTTP paths in literals, template strings, format strings or concatenation, and RPC or message names for gRPC. Callers outside the workspace can't be seen, so the report says so when it finds none.

```
## orders/api/openapi.yaml: 1 BREAKING changes, 0 safe
- BREAKING GET /orders/{id}: response 200 field "total" removed
Callers in other services that may break:
- GET /orders/{id} → web/src/orders.ts:1 (web): fetch(`/orders/${id}`).then(r => r.json()).then(o => o.total)
```

`qa_changes` and `/qa-changed` mention breaking contract changes automatically; `qa_contracts` gives the full list.

## Consumer pacts

If consumers write Pact tests, `qa_contracts` also checks their pact files against the changed contract and lists every interaction it can no longer satisfy, by consumer and interaction name. See [Pact consumer contracts](pact.md).
