# API testing

## Contracts Breakwater reads

- OpenAPI 3.0 / 3.1 and Swagger 2.0, in YAML or JSON. Local `$ref`, `allOf`, `oneOf`/`anyOf` and 3.1 nullable types are handled. YAML anchors/aliases and multi-document files are not.
- gRPC `.proto`: services, RPCs (including streaming) and message fields.

## API coverage (free)

`qa_api` and the scan report show, per contract, which operations some test calls:

- **HTTP:** the path and method appear in a test, in any language, whether as a literal, a template string (`/orders/${id}`), a format string (`"/orders/%d"`), a `:id` param or concatenation (`"/orders/" + id`). The method must appear within three lines of the path.
- **gRPC:** the RPC name appears in a test.

## Generated test cases

For each operation, Breakwater generates:

| Case | Expects |
|---|---|
| Valid request, built from the schema (examples, defaults, enums, formats, min/max respected) | The documented success status |
| Each required field missing | 400 or 422 |
| Each field with the wrong type | 400 or 422 |
| Values below minimum / above maximum / too short / too long | 400 or 422 |
| A value outside an enum | 400 or 422 |
| Invalid query parameters | 400 or 422 |
| An id that doesn't exist | 404 |
| No credentials (secured operations) | 401 or 403 |

`qa_api` with `cases: true` lists them without sending anything.

## Probing a running server: `qa_api_probe` (Pro)

```
qa_api_probe base_url=http://localhost:8080
```

It reports:

- **server errors and crashes:** 5xx responses, and dropped connections, which is how many servers recover from a crash;
- **validation gaps:** invalid input accepted;
- **contract mismatches:** wrong status codes, and successful responses that don't match the response schema (missing required fields, wrong types, values outside enums).

### Safety rules

- **Local only:** `localhost`, `127.0.0.1`, `::1` or `*.localhost`. Any other host is refused.
- **Read-only by default.** Only requests that can't change data are sent, plus invalid requests a correct server must reject.
- **`allow_writes: true`** also sends POST happy paths that create data. Use it against a throwaway environment.
- **PUT, PATCH and DELETE** are only ever sent with invalid input or unknown ids.
- **Real ids:** pass `ids: {"id": "42"}` so happy paths for `/orders/{id}` can run. Without one they're skipped, and the report says why.
- **Auth:** pass `auth: "Bearer <token for your local app>"`. It's sent only on authenticated cases and never printed.

## Throwaway environments: `qa_env` (Pro)

```
qa_env action=up            → Environment breakwater-49d02c6b is up: api → http://localhost:32769
qa_env action=down name=breakwater-49d02c6b
```

- Starts your own docker-compose file under a unique project name, so your dev containers keep running.
- Waits until published ports answer HTTP (up to 45 seconds; database ports aren't waited on).
- `down` removes the containers, networks and volumes, and only for environments named `breakwater-…`.
- If the compose file pins a host port your dev stack already uses, Breakwater explains the clash. Publish `"8080"` instead of `"8080:8080"` to let Docker pick a free port.

`/qa-api` runs the whole sequence and always tears the environment down.
