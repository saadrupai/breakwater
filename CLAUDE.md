# Breakwater — handoff notes for any AI agent

Paid "senior QA" product by the owner of Pointbreak. Last updated 2026-11-28: phase 1 done locally.

## Hard rules
- **Private and paid.** Proprietary license. Remote: private repo git@github.com:saadrupai/breakwater.git (created 2026-11-29 with the owner's OK). Pushing to it is a backup; never make it public, publish, list or share without the owner's explicit OK.
- No Claude/AI attribution in commits.
- Go standard library only.
- Read-only by default. Only `--run` executes project code (the project's own test suites).
- Don't claim numbers we haven't measured.

## Layout
| Path | What |
|---|---|
| `cmd/breakwater` | CLI: `scan [dir] [--run] [--json] [--top N] [--out FILE]`, `mcp [--workspace DIR]`, `version` |
| `internal/scan` | Shared pipeline for CLI and MCP; `Within` blocks path escapes |
| `internal/mcp`, `internal/tools` | stdio MCP server (copied from the owner's Pointbreak); tools qa_scan, qa_projects, qa_risks, qa_untested (read-only) and qa_run_tests (executes tests). All 4 annotations on every tool. |
| `.claude-plugin/`, `.mcp.json`, `scripts/mcp-launch.sh`, `commands/qa.md`, `skills/breakwater/` | Claude Code plugin (local marketplace `breakwater-local`); `claude plugin validate .` passes |
| `internal/detect` | Find projects (go/node/python/java+kotlin/php/ruby/rust/dotnet/scala/swift/cpp/elixir/dart), test frameworks, specs (OpenAPI/proto), compose, CI. Respects .gitignore (`git ls-files -o -i --exclude-standard --directory`, per nested repo; `IgnoredFunc` swappable). Skips Go modules under `_` dirs. |
| `internal/inventory` | Source vs test files per project; tested = name match, import match (JS relative imports, Python module imports; `import type` ignored), Go package-level. Skips generated/decl files. |
| `internal/risk` | Score = log2(lines)·10 × (1+churn/5) × test factor (none 1, package .4, direct .25) × (1+.5·areas). Areas: money/auth/data/concurrency, whole-word regex on camelCase-split path-inside-project + code. High = untested+sensitive or score ≥100; medium = untested or ≥40. Churn via `git log` (90 days). |
| `internal/coverage` | Parsers: LCOV, Cobertura, JaCoCo, Clover, Go profile, SimpleCov, llvm-cov JSON, V8 dir (`NODE_V8_COVERAGE`; skips transpiled files, accepts Node strip-types' appended sourceURL). `Find` = known report locations; `Match` maps report paths to sources (exact, then unique longest suffix). |
| `internal/run` | `--run` for all stacks with coverage. Exec(ctx, dir, env, name, args) → stdout, stderr, err. Python uses embedded `pycov.py` (stdlib sys.monitoring/settrace → LCOV). Node: jest/vitest lcov, else NODE_V8_COVERAGE. Fresh-report cutoff = start − 2s (coarse fs clock). |
| `internal/report` | Report struct, findings, Markdown + JSON. Projects with no files are hidden. |
| `internal/mutate` | Language-agnostic mutation testing: operators with spaces/word boundaries, skips comments/strings/generics; copies the project to temp (deps symlinked, build dirs skipped), baseline must pass, per-mutant timeout 3×baseline+10s; compile errors = invalid. |
| `hooks/hooks.json`, `scripts/hook.sh`, `breakwater hook pre-write` | Asks before writing any test file (`inventory.LooksLikeTest`). Script never blocks (always exit 0). |
| `internal/yamlite` | Minimal YAML (block/flow/quoted/block scalars; no anchors/tags/multi-doc) for specs. |
| `internal/apispec` | OpenAPI 3 / Swagger 2 / proto → operations; local $ref, allOf merge, oneOf first, 3.1 nullable. |
| `internal/apitest` | Measure (API coverage by path regex + method within 3 lines; gRPC by name), Generate (cases), Probe (localhost only, safe-by-default, dropped connection = crash, response schema check). |
| `internal/env` | compose up/down under `breakwater-<hex>`, `ps --format json` ports, waits for HTTP readiness (skips DB ports), Down refuses other names. `BREAKWATER_DOCKER_TESTS=1` runs the real nginx test. |
| `internal/changes` | git changes (merge-base with main, else baseline commit, plus uncommitted/untracked; `.breakwater/` ignored), affected tests per stack (Go `go list` reverse deps, Node/Python import graph, jest related, JVM classes, else suite), diff coverage (trivial lines skipped), touched API routes, QuickRepos for hooks. |
| `internal/contract` | Spec diff (breaking vs safe, HTTP + protobuf wire rules) and consumers in other projects. |
| `internal/pact` | Pact files (v2/v3/v4; found in pacts/, target/pacts/, build/pacts/ even if ignored), provider spec matching by name, static check vs OpenAPI (broken/warning), Verify replays against localhost with matching rules and state_url. |
| `internal/state` | `.breakwater/` config.json (committable), baseline.json + state.json (git-ignored). |
| `internal/tools/flow.go` | qa_init (free), qa_changes (free), qa_test_changes (Pro), qa_contracts (Pro). |
| hooks | SessionStart (status or suggest /qa-init), PreToolUse (ask before test-file writes), Stop (one non-blocking reminder per change set; respects stop_hook_active and on_stop). |
| `internal/e2e` | Web apps (framework + Playwright/Cypress), routes (Next pages/app, Nuxt, SvelteKit, Remix, React/Vue/Angular router code), E2E route coverage (page.goto/cy.visit), localhost-only smoke crawl. |
| `internal/run/e2e.go` | RunE2E: Playwright JSON reporter (real report in testdata), Cypress JUnit; evidence attachments; flaky. |
| `internal/bugs` | Repro commands per stack, Playwright and curl repros, files from stack traces (unique basename fallback), suspects via git log, Markdown reports in .breakwater/bugs/. |
| `internal/tools/release.go` | qa_e2e (free), qa_e2e_run, qa_smoke, qa_bugs, qa_release (Pro). Gates in config.release. |
| `testdata/polyglot` | Fixture: Go + Node + Python, openapi + proto, compose, CI, node_modules, generated file |

## Distribution and pricing
- Pricing (owner, 2026-11-29): Pro $9/month or $90/year; Team $7/dev/month, 5+ devs; 14-day trial via `breakwater trial` (local, once per machine, honour-based).
- `scripts/release.sh VERSION [PRICING_URL]` → dist/release/VERSION (6 platforms + SHA256SUMS). `scripts/build-plugin-repo.sh VERSION [owner/repo]` → dist/breakwater-plugin: public plugin repo with commands, skills, hooks, docs, `distrib/launch.sh` (downloads + verifies checksum + caches) and `distrib/hook.sh` (cached binary only, never blocks). No source code. Public repo saadrupai/breakwater-plugin published 2026-11-29 (owner's OK) with release v0.1.0; each new release needs a new OK.
- `distrib/LICENSE` is a draft EULA: owner should have it reviewed.

## License keys
- `internal/license`: `BW1.<claims>.<sig>`, Ed25519, offline. Public key embedded in `pubkey.go`. Free = scan/risks/untested/run; Pro/Team gates qa_test_plan, qa_mutate (and phase 3 probe/env tools).
- Issuer: `go build -o bin/bw-license ./cmd/bw-license`; `bw-license issue -sub EMAIL -plan pro|team -seats N -days N -notes PADDLE_ORDER`. Private key: `~/.config/breakwater-issuer/ed25519.key` (0600). NEVER commit, print or move it; the owner must back it up offline. Losing it means existing keys can't be renewed with the same public key.

## Verified
- `go vet`, `go test ./...` (10 packages) pass.
- Real runs: Pointbreak (56 tests, 71.1% coverage), stripe-usage-billing (11 tests, 45.9%), the demos folder (6 repos, 3 stacks, 0.13 s), Go stdlib (8,079 files, 13 s, 12 MB).

## Next
1. Live-verified 2026-11-29 in official Docker images: rust, elixir, cpp, java/maven, ruby, php, dart, dotnet, swift (harness in the job tmp, not committed). Not yet live: Gradle, Kotlin, Scala/sbt, Flutter, jest/vitest coverage paths.
2. Phases 2-5 done (phase 5: E2E route coverage, Playwright/Cypress runs, smoke crawl, confirmed bug reports, release sign-off; verified live in the Playwright image). Phase 6 (integrations) started 2026-11-30: Pact (`internal/pact`: v2/v3/v4 parse + matching rules, `qa_pact` static check vs OpenAPI, `qa_pact_verify` local replay with provider states; feeds qa_contracts and qa_release). Verified with real pact-js 13 output and a buggy Go provider. 21 tools, 9 commands, user docs in docs/ (19 pages). Phase 6 next: Stryker/PIT/cargo-mutants/Infection report import limited to changed lines; codecov.yml targets + `breakwater ci` summaries.
3. Before selling: confirm a payment provider that pays out to Bangladesh (Payoneer route).
4. Possible: per-language risk keyword tuning; skip comments/strings for areas.
