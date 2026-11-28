# Breakwater

A senior QA for any codebase: one repo, a monorepo or a whole folder of microservices, in Go, Node/TypeScript, Python, Java, PHP or Ruby.

Phase 1 (this version) scans a workspace and writes a QA report: what's there, what's untested, what's most likely to hurt, and what to do first. It only reads files unless you pass `--run`.

```
go build -o bin/breakwater ./cmd/breakwater
bin/breakwater scan ~/work/my-platform            # Markdown report on stdout
bin/breakwater scan ~/work/my-platform --run      # also run each project's tests
bin/breakwater scan . --json --out qa.json        # machine-readable
```

## Use it from Claude Code (or any MCP client)

`breakwater mcp` serves five tools over stdio: `qa_scan`, `qa_projects`, `qa_risks`, `qa_untested` (all read-only) and `qa_run_tests` (executes test suites). The repo is also a Claude Code plugin with a `/qa [folder] [run]` command and a skill.

Private install, from a local clone:
```
claude plugin marketplace add /path/to/breakwater
claude plugin install breakwater@breakwater-local
```
Or for any MCP client: `{"command": "breakwater", "args": ["mcp", "--workspace", "/path/to/workspace"]}`.

## What it finds

| Step | How |
|---|---|
| Projects | `go.mod`, `package.json`, `pyproject.toml`/`setup.py`/`requirements.txt`, `pom.xml`/`build.gradle`, `composer.json`, `Gemfile`, at any depth. Nested projects are counted once. |
| Test frameworks | go test (+ testify, ginkgo, testcontainers), jest, vitest, mocha, node:test, Playwright, Cypress, supertest, pytest/unittest, JUnit, PHPUnit, RSpec |
| Contracts and environments | OpenAPI/Swagger and `.proto` files, docker-compose files, CI pipelines |
| Untested code | A source file counts as tested when a matching test file exists (`charge.go` ↔ `charge_test.go`, `cart.ts` ↔ `cart.test.ts`) or a test imports it (`test/flow.test.ts` → `../src/agent`; `from app.index import run`). `import type` doesn't count. Go files in a package that has tests are marked "package-level". |
| Risk | Size × recent changes (git history, last 90 days) × missing tests × sensitive areas: money, auth, data, concurrency. **High** = untested code in a sensitive area, or a very high score. |
| Test runs (`--run`) | Go: per-test results and coverage (`go test -json -cover`). Python: per-test via pytest JUnit XML. Node: suite pass/fail. Java/PHP/Ruby: command shown, not run yet. |

It skips dependencies, build output and anything your `.gitignore` excludes, generated code (`Code generated … DO NOT EDIT`, `*.pb.go`) and type declarations.

## Tested on

- This repo's fixture (`testdata/polyglot`: Go + Node + Python, specs, compose, CI).
- Real projects: Go, Node (node:test) and Python repos, scanned together as one workspace in 0.13 s.
- Go's standard library: 8,079 files in 13 s, 12 MB of memory.

## Limits (said out loud)

- "Tested" means a test exists for the file, not that the tests are good. Mutation testing (phase 2) checks that.
- Sensitive-area detection matches whole words in paths and code, including comments and strings, so a file that only mentions "payments" in text is tagged too.
- `--run` executes the project's own test code. Use it on code you trust, ideally in a container.

## Roadmap

1. **Scan + report** (this version)
2. Generate tests for changed and risky code, keep only those that catch planted bugs (mutation testing), per-file approval
3. API tests from OpenAPI/proto; throwaway environments from docker-compose
4. Contract tests between services; run only the tests a change affects
5. Playwright end-to-end, bug reports with repro steps, release sign-off


## License

Proprietary. All rights reserved. See LICENSE.
