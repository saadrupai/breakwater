# Languages and coverage

## Supported stacks

| Stack | Detected by | Test frameworks recognised | Tests run with |
|---|---|---|---|
| Go | `go.mod` | go test, testify, ginkgo, testcontainers | `go test -json -cover` |
| JavaScript / TypeScript (incl. `.vue`, `.svelte`) | `package.json` | jest, vitest, mocha, ava, node:test, Playwright, Cypress, supertest | `npm test` |
| Python | `pyproject.toml`, `setup.py`, `requirements.txt` | pytest, unittest | `python -m pytest` / `unittest` |
| Java / Kotlin | `pom.xml`, `build.gradle(.kts)` | JUnit | Maven (`mvnw`) / Gradle (`gradlew`) |
| C# / F# / VB (.NET) | `.sln`, `.csproj`, `.fsproj` | xUnit, NUnit, MSTest, coverlet | `dotnet test` |
| Rust | `Cargo.toml` | cargo test (incl. inline `#[cfg(test)]`) | `cargo test` / `cargo llvm-cov` |
| PHP | `composer.json` | PHPUnit | `vendor/bin/phpunit` |
| Ruby | `Gemfile` | RSpec, Minitest | `bundle exec rspec` / `rake test` |
| Scala | `build.sbt` | ScalaTest etc. via sbt | `sbt test` |
| Swift | `Package.swift` | XCTest | `swift test` |
| C / C++ | `CMakeLists.txt`, `meson.build` | GoogleTest, Catch2, doctest, CTest | `ctest` / `meson test` |
| Elixir | `mix.exs` | ExUnit | `mix test --cover` |
| Dart / Flutter | `pubspec.yaml` | package:test, flutter test | `dart test` / `flutter test --coverage` |

Projects are found at any depth, and nested projects are counted once: a `.sln` owns its `.csproj` files, and a top-level `CMakeLists.txt` owns its subfolders. Dependencies, build output, generated code and everything your `.gitignore` excludes are skipped.

## How "tested" is decided

Before coverage is known, a source file counts as tested when:

- a matching test file exists: `charge.go` ↔ `charge_test.go`, `cart.ts` ↔ `cart.test.ts`, `Order.java` ↔ `OrderTest.java`;
- a test imports it (Node and Python): `test/flow.test.ts` importing `../src/agent` marks `src/agent.ts` as tested, while `import type` doesn't count;
- for Rust, the file contains inline `#[cfg(test)]` tests;
- for Go, a file in a package that has tests counts as "package-level".

Once **measured coverage** exists it wins: a file with a test file but 0% coverage is treated as untested.

## Where coverage comes from

Breakwater reads the formats nearly every coverage tool writes: LCOV, Cobertura, JaCoCo, Clover, Go cover profiles, SimpleCov, llvm-cov JSON and Node's V8 coverage.

1. **From a run** (`qa_run_tests`, `/qa run`, `/qa-init`, `/qa-changed`).
2. **Otherwise from the newest existing report** in the usual places (`coverage/lcov.info`, `target/site/jacoco/jacoco.xml`, `TestResults/*/coverage.cobertura.xml`, `coverage.out`, …), with its age shown.

| Stack | Coverage from a run | What to install if it's missing |
|---|---|---|
| Go | Built in (`-coverprofile`) | Nothing |
| Python | Built in: Breakwater's own tracer, standard library only | Nothing (pytest-cov / coverage.py not needed) |
| Node | Built in: Node's V8 coverage for node:test, mocha, ava, TypeScript run by Node; jest/vitest asked for lcov | For vitest: `@vitest/coverage-v8` |
| Java / Kotlin | JaCoCo or Kover report written by your build | Add the JaCoCo (or Kover) plugin to your build |
| .NET | coverlet via `--collect:"XPlat Code Coverage"` | `coverlet.collector` (included in xUnit templates) |
| Rust | `cargo llvm-cov` | `cargo install cargo-llvm-cov` |
| PHP | `--coverage-clover` | Xdebug or PCOV |
| Ruby | SimpleCov `.resultset.json` | `simplecov` gem started in your spec helper |
| Swift | `--enable-code-coverage`, exported with llvm-cov even when tests fail | Nothing (part of the toolchain) |
| Elixir | `mix test --cover` (total only) | Nothing |
| Dart / Flutter | `flutter test --coverage` | Flutter, or generate lcov yourself for plain Dart |
| C / C++ | An existing lcov or gcovr report | Build with coverage flags, then lcov/gcovr |
| Scala | scoverage when the plugin is configured | `sbt-scoverage` |

Reports name files in many ways (absolute, project-relative, Go import paths, Java package paths); Breakwater matches them to your files and never guesses an ambiguous name.
