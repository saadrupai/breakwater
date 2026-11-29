---
name: breakwater
description: Use when the user asks about test coverage, what is untested, where the risky code is, what to test first, QA status, or release readiness of a codebase (any language, monorepo or microservices). Uses the Breakwater MCP tools.
---

# Breakwater: senior QA

Tools (all read-only except `qa_run_tests`):

| Tool | Use it for |
|---|---|
| `qa_scan` | Overview report: projects, test frameworks, tested share, findings, top risks, specs, environments, CI |
| `qa_projects` | Which projects exist and how each runs its tests |
| `qa_risks` | Riskiest files with reasons; filter by `project` and `level` |
| `qa_untested` | Files with no tests, per project |
| `qa_run_tests` | Execute test suites (only when the user wants tests run) |
| `qa_test_plan` | Before writing tests for a file: uncovered lines, functions, existing tests, where new tests go |
| `qa_mutate` | After writing tests: plants bugs in a temp copy and lists the ones tests miss |
| `qa_api` | Which API operations (OpenAPI/Swagger/proto) tests cover; generated cases |
| `qa_env` | Start/stop a throwaway docker-compose environment |
| `qa_api_probe` | Test a running local server against its contract |
| `qa_init` | Set up `.breakwater/` and record a baseline |
| `qa_changes` | What changed and which tests it affects (read-only) |
| `qa_test_changes` | Run only affected tests; diff coverage |
| `qa_contracts` | Breaking contract changes, their callers and consumer pacts they break |
| `qa_pact` | Consumer Pact files against the provider OpenAPI contract (read-only) |
| `qa_pact_verify` | Replay Pact interactions against a running local provider |
| `qa_e2e` | Web apps, routes and which routes E2E tests visit (read-only) |
| `qa_e2e_run` | Run Playwright/Cypress with failure evidence |
| `qa_smoke` | Crawl a running local web app for broken pages/assets |
| `qa_bugs` | Confirm failures and write reproducible bug reports |
| `qa_release` | GO / GO WITH RISKS / NO-GO release sign-off |

Rules:
1. Start with `qa_scan` unless the question is narrow.
2. Never call `qa_run_tests` unless the user asked to run tests; it executes project code.
3. "Tested" from the scan means a test exists for the file, not that it is good. Say so when it matters.
4. When writing tests, start from `qa_risks` level high, call `qa_test_plan`, follow the project's existing test style and framework, and show each new test file for approval before writing it (a hook enforces this).
5. Prove the tests with `qa_mutate`; add a test for every surviving mutant or explain why it is equivalent.
6. If a test exposes a real bug in the code, report it; don't change the code to make the test pass.
7. For APIs, prefer a throwaway environment from `qa_env` and always tear it down. Only send writes (`allow_writes`) against it or with the user's OK.
8. If the workspace has Pact files, use `qa_pact` when a provider contract or a consumer changes, and `qa_pact_verify` against a local provider before a release.
9. After a feature or fix, prefer `qa_changes` / `qa_test_changes` over running everything; report diff coverage and untested changed lines.
9. Before a release, use `qa_release`; for failures, `qa_bugs` writes reproducible reports. Never claim a bug is fixed without re-running its repro command.
