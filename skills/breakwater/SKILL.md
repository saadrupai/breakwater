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

Rules:
1. Start with `qa_scan` unless the question is narrow.
2. Never call `qa_run_tests` unless the user asked to run tests; it executes project code.
3. "Tested" from the scan means a test exists for the file, not that it is good. Say so when it matters.
4. When writing tests, start from `qa_risks` level high, follow the project's existing test style and framework, and show each new test file for approval before writing it.
