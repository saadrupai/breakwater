# Bug reports (Pro): `qa_bugs`

`qa_bugs` (or `/qa-bugs`) finds problems, **confirms** them, and writes a report a developer can act on immediately.

## What it checks

1. Your projects' test suites (all, or the ones you name).
2. Optionally, a local API against its contract (`api_url`), with the safe, read-only cases.
3. Optionally, installed Playwright or Cypress suites (`e2e: true`).

## Confirmation

Every failure is run **a second time**:

- fails again → **reproducible**;
- passes the second time → **flaky** (low severity: a stability problem, not a feature bug);
- API problems are confirmed by sending the same request again.

## Severity

| Severity | Examples |
|---|---|
| Critical | The API crashes or returns 5xx; a request drops the connection |
| High | A failing test; a broken user flow in E2E |
| Medium | The API accepts invalid input, or a response doesn't match the contract |
| Low | Flaky tests and flows |

## Each report contains

- **Reproduce:** one command that shows the bug. For example:
  - `go test -count=1 -run '^TestTotal$' shop/cart`
  - `python -m pytest 'tests/test_tax.py::test_bad'`
  - `mvn -q test -Dtest='CalcTest#total'`
  - `npx playwright test -g 'cart shows the total' --trace on`
  - `curl -i -X GET 'http://localhost:8080/orders/987654321'` (with a token placeholder for secured endpoints; real credentials are never written)
- **Expected vs actual**, and the error output.
- **Evidence:** screenshots, traces and videos from E2E runs.
- **Where:** the files and lines in your workspace that appear in the stack trace.
- **Recent changes to those files:** the last commits that touched them, often the cause.
- **Environment:** OS, commit, branch, and whether there were uncommitted changes.

Reports are saved as Markdown in `.breakwater/bugs/` (one file per bug, never overwritten), ready to paste into an issue tracker. Pass `save: false` to only list them.

Breakwater doesn't change your code. When you ask Claude to fix a bug, it writes a failing regression test first (with your approval), then the fix.
