# Breakwater

A senior QA for any codebase: one repo, a monorepo or a whole folder of microservices, in Go, JavaScript/TypeScript, Python, Java/Kotlin, C#/.NET, Rust, PHP, Ruby, Scala, Swift, C/C++, Elixir and Dart/Flutter, with real line coverage for all of them.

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

## Line coverage in every language

Breakwater reads the formats nearly every coverage tool writes, so it doesn't care which language produced them:

| Format | Written by |
|---|---|
| LCOV | istanbul/nyc, c8, jest, vitest, cargo-llvm-cov, flutter, lcov/gcov, excoveralls |
| Cobertura XML | coverage.py/pytest-cov, coverlet (.NET), gcovr, tarpaulin, scoverage |
| JaCoCo XML | JaCoCo, Kover (Java, Kotlin) |
| Clover XML | PHPUnit |
| Go cover profile | `go test -coverprofile` |
| SimpleCov JSON | Ruby |
| llvm-cov JSON | Swift, Rust, clang |
| V8 JSON | Node itself (`NODE_V8_COVERAGE`), any test runner |

Where coverage comes from:
1. **This run (`--run`)**: Go profile; Python through Breakwater's built-in tracer (standard library only, no pytest-cov or coverage.py needed); Node through V8, which works for node:test, mocha, ava and TypeScript run by Node, with jest/vitest asked for lcov; .NET via coverlet; Rust via cargo-llvm-cov when installed; PHP via `--coverage-clover` when Xdebug/PCOV exist; Swift via `--enable-code-coverage`; Ruby/JVM/Dart/C++ via the reports their tooling writes during the run.
2. **Existing reports**: otherwise the newest report in a project's usual places (`coverage/lcov.info`, `target/site/jacoco/jacoco.xml`, `TestResults/*/coverage.cobertura.xml`, `coverage.out`, …), shown with its age.

Report paths are matched to files whether they're absolute, project-relative, Go import paths or Java package paths; ambiguous names are never guessed. Measured coverage then drives the risk score: a file with a test file but 0% coverage is treated as untested.

## What it finds

| Step | How |
|---|---|
| Projects | `go.mod`, `package.json`, `pyproject.toml`/`setup.py`/`requirements.txt`, `pom.xml`/`build.gradle(.kts)`, `*.sln`/`*.csproj`, `Cargo.toml`, `composer.json`, `Gemfile`, `build.sbt`, `Package.swift`, `CMakeLists.txt`/`meson.build`, `mix.exs`, `pubspec.yaml`, at any depth. Nested projects are counted once (a .sln owns its .csproj files, a top CMakeLists its subdirectories). |
| Test frameworks | go test (+ testify, ginkgo, testcontainers), jest, vitest, mocha, node:test, Playwright, Cypress, supertest, pytest/unittest, JUnit, PHPUnit, RSpec |
| Contracts and environments | OpenAPI/Swagger and `.proto` files, docker-compose files, CI pipelines |
| Untested code | A source file counts as tested when a matching test file exists (`charge.go` ↔ `charge_test.go`, `cart.ts` ↔ `cart.test.ts`) or a test imports it (`test/flow.test.ts` → `../src/agent`; `from app.index import run`). `import type` doesn't count. Go files in a package that has tests are marked "package-level". |
| Risk | Size × recent changes (git history, last 90 days) × missing tests × sensitive areas: money, auth, data, concurrency. **High** = untested code in a sensitive area, or a very high score. |
| Test runs (`--run`) | Every stack above. Per-test results from Go JSON and JUnit XML (pytest, Maven Surefire, Gradle, sbt); pass/fail/skip counts from each tool's summary (node:test, jest, cargo, dotnet, rspec, minitest, phpunit, mix, dart, swift, ctest, meson). Stale reports from earlier runs are ignored. |

It skips dependencies, build output and anything your `.gitignore` excludes, generated code (`Code generated … DO NOT EDIT`, `*.pb.go`) and type declarations.

## Tested on

- This repo's fixture (`testdata/polyglot`: Go + Node + Python, specs, compose, CI).
- Real projects: Go, Node (node:test, TypeScript run by Node) and Python repos, scanned together in 0.13 s; with `--run` (all suites + coverage) in 3.6 s.
- Live runs with coverage verified here for Go, Python (unittest + built-in tracer) and Node (V8). Other stacks are verified with each tool's real output and report formats; their toolchains weren't installed on the build machine.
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
