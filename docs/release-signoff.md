# Release sign-off (Pro): `qa_release`

One verdict before you ship: **GO**, **GO WITH RISKS** or **NO-GO**, with the reasons.

## What it checks

| Check | Blocks (NO-GO) | Risk (GO WITH RISKS) |
|---|---|---|
| Every test suite, with coverage | Tests that fail twice | Flaky tests (failed once, then passed), unless `block_on_flaky` |
| Coverage vs your baseline | | A project's coverage dropped more than `max_coverage_drop` points |
| Changes since the last release tag | | Diff coverage below `min_diff_coverage`; changed files no test reaches |
| API contracts changed since the tag | Breaking changes, unless `allow_breaking` | Breaking changes when `allow_breaking` is on |
| Local API (`api_url`, optional) | Requests that crash the server | Contract or validation problems |
| E2E suites (if installed) | Failing user flows | Flaky flows; E2E that couldn't run |

"The last release" is the latest git tag reachable from `HEAD`. Pass `base` to compare with something else; without tags, the merge-base with main is used.

## Rules

Set them in `.breakwater/config.json`:

```json
{
  "release": {
    "min_diff_coverage": 70,
    "max_coverage_drop": 1,
    "allow_breaking": false,
    "block_on_flaky": false
  },
  "base_url": "http://localhost:8080",
  "app_url": "http://localhost:3000"
}
```

`base_url` and `app_url` are used automatically for the API probe and E2E when you don't pass them.

## The report

```
# Release sign-off: GO WITH RISKS

Compared with v1.4.0 · 2026-11-29 10:00 · rules: diff coverage ≥ 70%, coverage drop ≤ 1.0 points, breaking contracts block, flaky tests are a risk.

## Risks
- diff coverage since v1.4.0: 54% (27 of 50 changed lines), below 70%; gaps: price/price.go (6 lines)

## Passed
- all 214 tests pass
- API orders/api/openapi.yaml matches its contract (38 checks)
```

Every sign-off is saved in `.breakwater/releases/` so you can attach it to the release or keep an audit trail.

`/qa-release` runs it and suggests the next action for each blocker.
