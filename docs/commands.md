# Commands (Claude Code)

## `/qa [folder] [run]`

A QA review: the verdict in one line, up to five files to test first with the kind of test each needs, gaps (missing API tests, contract tests, CI, failing tests) and a next step. Add `run` to execute every test suite first; otherwise it reads existing results and coverage reports.

## `/qa-init [no-run] [no-reminders]`

Sets up the workspace and records a baseline. See [The daily workflow](workflow.md#1-setup-qa-init).

- `no-run`: build the baseline from existing coverage reports without running tests.
- `no-reminders`: turn off the end-of-task reminder.

## `/qa-changed [base]`

Tests only what changed and reports diff coverage. `base` is an optional git ref (a branch, tag or commit) to compare against; the default is your branch since main, plus uncommitted work. See [Testing only what changed](change-based-testing.md).

## `/qa-tests <file>` (Pro)

Writes tests for one file that are proven to catch bugs:

1. plan (uncovered lines, functions, existing tests),
2. propose cases and wait for your OK,
3. write each test file only after you approve it,
4. run the tests,
5. run mutation testing and add tests for the bugs they miss,
6. report coverage before and after and the mutation score.

If a test exposes a real bug, it reports it instead of changing your code to make the test pass. See [Proving tests catch bugs](mutation-testing.md).

## `/qa-api [spec] [base url]` (Pro for probing)

Shows API coverage, starts a throwaway environment from your docker-compose (if you agree) or uses a local URL you give it, probes the API against its contract, reports crashes, validation gaps and contract mismatches, offers regression tests, and always removes the environment afterwards. See [API testing](api-testing.md).

## `/qa-pact [pact file] [provider url]` (Pro)

Checks consumer Pact files against the provider's OpenAPI contract, says which side is likely wrong for each broken interaction, then replays the pacts against the running provider (a throwaway environment if you agree). See [Pact consumer contracts](pact.md).

## `/qa-e2e [app url]` (Pro for running)

Shows which routes your E2E tests visit, runs Playwright/Cypress with failure evidence, smoke-checks the running app, and offers E2E tests for important unvisited routes. See [Web UI and E2E testing](e2e-testing.md).

## `/qa-bugs [api url] [e2e]` (Pro)

Finds and confirms bugs, then writes reproducible reports to `.breakwater/bugs/`, ordered by severity, with a likely cause for the top ones. See [Bug reports](bug-reports.md).

## `/qa-release [base] [api url]` (Pro)

Gives the release verdict with blockers, risks and what passed, plus the next action for each blocker. See [Release sign-off](release-signoff.md).

