# Pact consumer contracts (Pro)

If your consumers write [Pact](https://docs.pact.io) tests, Breakwater uses the pact files they produce. You don't need a Pact Broker, the Pact CLI or anything else installed.

| | What it answers | Sends traffic? |
|---|---|---|
| `qa_pact` | Can the provider, **as its OpenAPI contract describes it**, give each consumer what its tests expect? | No, read-only |
| `qa_pact_verify` | Does the **running provider** actually answer each consumer interaction correctly? | Yes, to a local provider only |

Both read Pact specification v2, v3 and v4 files (HTTP interactions; message interactions are counted and skipped).

## Where pact files are found

- `pacts/`, `target/pacts/` (Maven), `build/pacts/` (Gradle), `test/pacts/`, `tests/pacts/`, `spec/pacts/` in the workspace root and in every project, even when git ignores them;
- any other JSON file in the workspace that looks like a pact.

Pass `pact` to check one file.

## Matching a pact to its provider contract

The pact's provider name (e.g. `orders-service`) is matched to an OpenAPI/Swagger contract by its title, the project it belongs to, or the folders on its path. Small differences don't matter: `orders-service`, `OrdersAPI` and an `orders/` folder all match. With only one HTTP contract in the workspace, that contract is used. Otherwise pass `spec`.

## `qa_pact`: pacts against OpenAPI

For every interaction:

**Broken** (the provider can't satisfy the consumer as documented)
- the operation doesn't exist (wrong method or path), with the methods the path does have;
- a path or query parameter has the wrong type or isn't in the enum;
- a required query parameter, request body or request field isn't sent;
- a request field has the wrong type or value;
- the consumer expects a status code the contract never returns;
- the consumer reads a response field the contract doesn't have, with a different type, as null when it can't be null, or with a value outside the enum.

**Warning** (works today, but fragile)
- the consumer reads a response field the contract marks optional;
- the consumer sends a query parameter or request field the contract doesn't know about;
- the contract doesn't describe a response body the consumer reads.

Pact matching rules are respected: values matched by type, regex, integer or decimal are checked by type, not by their example value.

```
## billing → orders-service (billing/pacts/billing-orders-service.json vs orders-service/api/openapi.yaml): 1 interactions, 1 BROKEN
- ✗ "order for invoice" GET /orders/7 (GET /orders/{id})
    broken: the consumer reads response field discount_code, the contract doesn't have it
```

## `qa_pact_verify`: replay against the running provider

Start the provider locally (or with `qa_env`), then:

- every interaction is sent to `base_url` with its method, path, query, headers and body;
- the status, the expected headers (`Content-Type` compared without parameters) and the body are compared using Pact's rules: equality by default; type, regex, integer, decimal, include and null matchers; `eachLike` with `min`; extra fields in the provider's response are allowed;
- **provider states:** with `state_url`, Breakwater POSTs `{"consumer", "state", "states", "params", "action": "setup"}` before the interaction and `"action": "teardown"` after it, the same body Pact's state change handlers accept. Without `state_url`, GET interactions are still tried and a failure is flagged as possibly missing data;
- **safety:** only local addresses are accepted. Only GET, HEAD and OPTIONS interactions are replayed unless you pass `allow_writes`. `auth` adds an Authorization header when the interaction doesn't set one, and is never printed.

```
## web → orders-service (web/pacts/web-orders-service.json): 0 passed, 1 failed, 1 skipped
- ✗ "get an order" GET /orders/1 → 200
    total = "9.50", the consumer expects a number
```

This is the bug a contract check can't see: the contract says `total` is a number, and the provider's code sends a string.

## In the rest of Breakwater

- **`qa_contracts`:** when a provider contract changes, it also lists the consumer pact interactions the new version can't satisfy, and its heading says BREAKING.
- **`qa_release`:** broken pact interactions are a release blocker (a risk when `allow_breaking` is true). When every interaction fits, it's listed under what passed.

## Compared with the Pact tooling

| | Pact CLI + Broker | Breakwater |
|---|---|---|
| Provider verification | `pact_verifier_cli` or a language verifier | `qa_pact_verify` |
| Pact vs OpenAPI (bi-directional) | Part of PactFlow (paid, hosted) | `qa_pact`, offline |
| Where pacts come from | The broker | Files in your workspace |
| Can-i-deploy across versions | The broker | Not covered: keep using the broker if you rely on it |

Breakwater works alongside Pact: keep writing consumer tests with Pact, and use Breakwater to check them locally before you push.
