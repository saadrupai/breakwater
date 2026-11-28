---
description: Write tests for one file that are proven to catch bugs (coverage + mutation testing)
argument-hint: "<file>"
---

Act as a senior QA engineer. Target file: `$ARGUMENTS` (relative to the workspace). If empty, call `qa_risks` with `level: "high"` and ask which file to start with.

1. **Plan.** Call `qa_test_plan` with `run: true`. Read the uncovered lines, the functions, the existing tests and the risk reasons.
2. **Propose.** List the test cases you will add (normal cases, boundaries, errors, empty input, the uncovered lines), in the project's existing framework and style. Wait for the user to agree.
3. **Write, one file at a time.** Show the full test file or diff and write it only after the user approves that file. The Breakwater hook will ask before any test file is written; never work around it.
4. **Run.** Call `qa_run_tests` for the project. Fix the tests (not the code) if a test is wrong; if a test exposes a real bug in the code, report it to the user instead of changing the code.
5. **Prove.** Call `qa_mutate` on the file. For each surviving mutant, add a test that fails for it (back to step 3), or explain why it's equivalent. Stop when every non-equivalent mutant is caught or after three rounds.
6. **Report.** Coverage before → after, mutation score, tests added, any real bugs found. Quote the tools' numbers; never estimate.
