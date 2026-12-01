# Breakwater

[![M8ven Score](https://m8ven.ai/badge/mcp/saadrupai/breakwater)](https://m8ven.ai/mcp/saadrupai/breakwater?s=readme) [![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE) · [Also on Agensi](https://www.agensi.io/skills/breakwater-qa-testing-agent-for-any-codebase)

A senior QA engineer for any codebase, inside Claude Code (or any MCP client). One repo, a monorepo or a whole folder of microservices, in Go, JavaScript/TypeScript, Python, Java/Kotlin, C#/.NET, Rust, PHP, Ruby, Scala, Swift, C/C++, Elixir and Dart/Flutter, with real line coverage for all of them.

- **Where to test first:** every project, what's untested, and a risk map (size × recent changes × missing tests × money/auth/data/concurrency code).
- **Test only what changed:** the exact tests your change affects, and diff coverage of your changed lines.
- **Tests proven to catch bugs:** language-agnostic mutation testing in a temporary copy of your project.
- **APIs and contracts:** API coverage from OpenAPI/Swagger/proto, probing a local server with generated cases, throwaway docker-compose environments, breaking-change detection with the callers in other services, and Pact consumer contracts checked against OpenAPI and replayed against a local provider.
- **Web UIs and releases:** E2E route coverage, Playwright/Cypress runs with evidence, smoke checks, reproducible bug reports and a GO / NO-GO release sign-off.

Go standard library only, no telemetry, never edits your source files, and only talks to localhost.

## Install

As a Claude Code plugin:

```
/plugin marketplace add saadrupai/breakwater
/plugin install breakwater@breakwater
```

On first use the plugin uses `breakwater` from your `PATH`, or builds it from source if Go 1.23+ is installed, or downloads the release binary for your system and verifies its SHA-256 checksum.

As a command-line tool:

```
go install github.com/saadrupai/breakwater/cmd/breakwater@latest
breakwater scan ~/work/my-platform            # Markdown QA report
breakwater scan ~/work/my-platform --run      # also run each project's tests with coverage
breakwater scan . --json --out qa.json        # machine-readable
```

For any MCP client: `{"command": "breakwater", "args": ["mcp", "--workspace", "/path/to/workspace"]}`.

## The workflow in one minute

1. `/qa-init` once: finds every project, runs each suite with coverage, saves a baseline in `.breakwater/`.
2. Each session starts with one line of QA status (hook).
3. Work on a feature or fix. When Claude finishes a task that changed untested code, you get one non-blocking reminder (hook).
4. `/qa-changed`: runs only the affected tests (Go package graph, import chains, jest related tests, JVM classes), shows diff coverage, touched API endpoints and breaking contract changes with their callers.
5. `/qa-tests <file>` writes the missing tests, each file approved by you, proven by mutation testing.
6. Before shipping: `/qa-pact`, `/qa-api`, `/qa-e2e`, `/qa-bugs`, `/qa-release`.

`breakwater mcp` serves 21 tools over stdio (see [docs/tools.md](docs/tools.md)); the plugin adds 9 slash commands, a skill and three hooks (session status, approval before test-file writes, end-of-task reminder).

## Documentation

Full docs are in [docs/](docs/README.md): [getting started](docs/getting-started.md), [the daily workflow](docs/workflow.md), [commands](docs/commands.md), [tools](docs/tools.md), [languages and coverage](docs/languages.md), [testing only what changed](docs/change-based-testing.md), [mutation testing](docs/mutation-testing.md), [API testing](docs/api-testing.md), [contracts](docs/contracts.md), [Pact](docs/pact.md), [E2E](docs/e2e-testing.md), [bug reports](docs/bug-reports.md), [release sign-off](docs/release-signoff.md), [configuration](docs/configuration.md), [security](docs/security.md), [CLI](docs/cli.md), [troubleshooting](docs/troubleshooting.md).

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

## Tests that are proven to catch bugs

Coverage only says a line ran. Breakwater also checks that the tests would notice if that line were wrong:

- `qa_test_plan <file>`: the exact lines no test runs (with their code), the functions, existing tests to copy the style of, where the new test goes, and why the file is risky.
- `qa_mutate <file>`: mutation testing in any language. It plants one bug at a time (`==`→`!=`, `<`→`<=`, `+`→`-`, `&&`→`||`, `true`→`false`) in a **temporary copy** of the project, runs the tests, and lists every bug they missed with its line. It mutates only lines tests execute, and says how many lines no test runs, so a high score can't hide untested code. Operators inside strings and comments, generics (`List<T>`), arrows and channels are left alone; mutants that don't compile are ignored.
- `/qa-tests <file>` in Claude Code: plan → propose → write tests one file at a time (a hook makes Claude Code ask before any test file is written) → run → mutate → close the gaps.

## API testing from your contracts

- **API coverage**: for every OpenAPI 3, Swagger 2 (YAML or JSON) and gRPC `.proto` contract, which endpoints or RPCs a test calls (path + method, or RPC name, in any language's tests) and which none do. Shown in `breakwater scan` and `qa_api`.
- **Generated cases** per endpoint: a valid request built from the schema, each required field missing, wrong types, values outside min/max/length, values outside an enum, an unknown id (expects 404) and no credentials (expects 401/403).
- **`qa_api_probe`** sends them to a running server and reports wrong status codes, crashes (5xx or dropped connections) and responses that don't match the schema. It only talks to localhost; by default it sends nothing that changes data; PUT/PATCH/DELETE are only sent with invalid input or unknown ids; auth tokens are never echoed.
- **`qa_env`** starts the project's own docker-compose under a unique `breakwater-xxxxxxxx` name, waits until published ports answer HTTP, and removes it (with volumes) afterwards. It can only remove environments it created.
- `/qa-api` in Claude Code runs the whole loop and always tears the environment down.

Verified live: a Go API with planted bugs in a throwaway compose environment: 3 validation gaps and a crash found, environment removed, no containers left.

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
- Live runs in each language's official Docker image against a sample with a known answer (1 pass, 1 fail, 1 skip, one unrun function): Go, Python, Node, Java/Maven (JaCoCo 60%), .NET (coverlet 60%), Ruby (SimpleCov 75%), Swift (llvm-cov 60%), Elixir (50%), Rust, C++/CTest, PHP and Dart all give the exact counts; coverage matches the hand count wherever the toolchain produces it. Rust, C++, PHP and plain Dart need cargo-llvm-cov, a coverage build, Xdebug/PCOV or Flutter for coverage.
- Go's standard library: 8,079 files in 13 s, 12 MB of memory.

## Limits (said out loud)

- "Tested" means a test exists for the file, not that the tests are good. Mutation testing checks that.
- Sensitive-area detection matches whole words in paths and code, including comments and strings, so a file that only mentions "payments" in text is tagged too.
- `--run` executes the project's own test code. Use it on code you trust, ideally in a container.

## Contributing

Issues and pull requests are welcome. `go vet ./... && go test ./...` must pass; the code uses only the Go standard library. `BREAKWATER_DOCKER_TESTS=1` also runs the Docker-based environment test.

## License

[MIT](LICENSE)
