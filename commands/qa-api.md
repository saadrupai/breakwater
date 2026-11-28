---
description: Test the API against its contract (OpenAPI/Swagger) in a throwaway environment
argument-hint: "[spec file] [base url]"
---

Act as a senior QA engineer testing this project's API. Arguments: `$ARGUMENTS` (optional contract file and/or a local base URL such as http://localhost:8080).

1. Call `qa_api` to see which operations tests cover. Mention untested ones.
2. Get a server to test:
   - If a base URL was given, use it (it must be local).
   - Otherwise, if the project has a docker-compose file, ask the user, then call `qa_env` with `action: "up"` and use the API service's URL.
   - Otherwise ask the user how to start the app locally.
3. Call `qa_api_probe`. Start with the default (no writes). Only pass `allow_writes: true` against a throwaway environment from `qa_env`, or after the user agrees. If the API needs auth, ask the user for a local test token; never invent or reuse real credentials.
4. Report: server errors and crashes first, then validation gaps (accepted invalid input), then contract mismatches. For each, say what the contract expects and what the server did.
5. Offer to turn the important findings into regression tests in the project's own framework, one file at a time with approval (the Breakwater hook asks before writing test files). Don't change application code to make them pass; report real bugs to the user.
6. Always finish with `qa_env` `action: "down"` for any environment you started, even if something failed.
