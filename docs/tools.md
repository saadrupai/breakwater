# Tools reference

All tools take paths relative to the workspace root and refuse paths outside it. "Runs code" means the tool executes your projects' own test suites. No tool edits your source or test files.

| Tool | Plan | Runs code | What it does |
|---|---|---|---|
| `qa_scan` | Free | No | Full report: projects, frameworks, tested share, line coverage from existing reports, findings, top risks, API coverage, specs, environments, CI |
| `qa_projects` | Free | No | Projects with stack, frameworks, test command, file counts |
| `qa_risks` | Free | No | Riskiest files with reasons; filter by `project` and minimum `level` |
| `qa_untested` | Free | No | Files no test reaches, per project |
| `qa_run_tests` | Free | Yes | Runs suites (`projects` optional); pass/fail, failing tests, coverage |
| `qa_api` | Free | No | API coverage per contract; `cases: true` lists generated test cases |
| `qa_init` | Free | Yes (unless `run: false`) | Sets up `.breakwater/` and records the baseline |
| `qa_changes` | Free | No | What changed and which tests it affects |
| `qa_test_plan` | Pro | Only with `run: true` | Uncovered lines with code, functions, existing tests, where new tests go, risk |
| `qa_mutate` | Pro | Yes | Mutation testing for one file in a temporary copy |
| `qa_test_changes` | Pro | Yes | Runs only affected tests; diff coverage |
| `qa_contracts` | Pro | No | Breaking contract changes, callers in other services and consumer pacts the change breaks |
| `qa_pact` | Pro | No | Consumer Pact files checked against the provider OpenAPI contract |
| `qa_pact_verify` | Pro | Sends HTTP to localhost | Replays consumer Pact interactions against a running local provider |
| `qa_api_probe` | Pro | Sends HTTP to localhost | Tests a running local server against its contract |
| `qa_env` | Pro | Starts containers | Throwaway docker-compose environments (`up` / `down`) |
| `qa_e2e` | Free | No | Web apps, routes and which routes E2E tests visit |
| `qa_e2e_run` | Pro | Yes (E2E suite) | Runs Playwright/Cypress; failures with screenshots and traces |
| `qa_smoke` | Pro | GET requests to localhost | Crawls a running app for broken pages and assets |
| `qa_bugs` | Pro | Yes | Confirms failures and writes reproducible bug reports |
| `qa_release` | Pro | Yes | GO / GO WITH RISKS / NO-GO release sign-off |

## Inputs

| Tool | Inputs |
|---|---|
| `qa_scan` | `path`, `top` |
| `qa_projects` | `path` |
| `qa_risks` | `path`, `project`, `level` (`high`/`medium`/`low`), `limit` |
| `qa_untested` | `path`, `project` |
| `qa_run_tests` | `path`, `projects` |
| `qa_api` | `spec`, `cases`, `operation` |
| `qa_init` | `run` (default true), `on_stop` (`remind`/`off`) |
| `qa_changes`, `qa_test_changes` | `base` |
| `qa_test_plan` | `file` (required), `run` |
| `qa_mutate` | `file` (required), `limit` (default 25) |
| `qa_contracts` | `base`, `spec` |
| `qa_pact` | `pact`, `spec` |
| `qa_pact_verify` | `base_url` (required, local only), `pact`, `provider`, `state_url` (local only), `allow_writes`, `auth` |
| `qa_api_probe` | `base_url` (required, local only), `spec`, `allow_writes`, `ids`, `auth`, `operation` |
| `qa_env` | `action` (`up`/`down`, required), `compose`, `name` |
| `qa_e2e` | `project` |
| `qa_e2e_run` | `project`, `base_url`, `grep` |
| `qa_smoke` | `base_url` (required, local only), `max_pages` |
| `qa_bugs` | `projects`, `api_url`, `spec`, `e2e`, `app_url`, `save` |
| `qa_release` | `base`, `api_url`, `spec`, `e2e`, `app_url` |

Every tool declares MCP annotations (read-only, destructive, idempotent, open-world) so clients can show what is safe to run. Only `qa_env` is open-world, because it may pull container images.
