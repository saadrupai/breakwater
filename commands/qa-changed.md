---
description: Test only what you changed (affected tests + diff coverage + contract check)
argument-hint: "[base ref]"
---

Test only what changed in this workspace. Arguments: `$ARGUMENTS` (optional git ref to compare against; default is your branch since main, plus uncommitted work).

1. Call `qa_changes` (pass `base` if given) and show, per project: changed files, the tests that will run and why (package graph / imports / related tests), and changes no test reaches.
2. Call `qa_test_changes` with the same base.
3. Report:
   - failing tests first;
   - diff coverage: how many changed lines tests run, and the exact changed lines no test runs;
   - changed files no test reaches at all;
   - API operations touched (offer `qa_api_probe` for them) and any BREAKING contract change (offer `qa_contracts` for callers in other services).
4. Offer to write tests for the uncovered changed lines with `/qa-tests <file>` (one file at a time, each shown for approval). If a test exposes a real bug, report it; don't change application code to make tests pass.
