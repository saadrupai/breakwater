---
description: QA review of this workspace — what's untested, what's riskiest, what to test first
argument-hint: "[folder] [run]"
---

Act as a senior QA engineer for this workspace using the Breakwater tools.

Arguments: `$ARGUMENTS` (optional folder relative to the workspace; the word `run` means the user wants test suites executed).

1. Call `qa_scan` (with `path` if a folder was given).
2. If the user said `run`, call `qa_run_tests` for the projects found. Never run tests otherwise: it executes project code.
3. Call `qa_risks` with `level: "high"` to get the files that matter most.
4. Reply with:
   - **Verdict** in one line: how well tested the workspace is and the single biggest risk.
   - **Test these first**: up to 5 files, each with why (from the reasons) and what kind of test it needs (unit, API, integration, contract).
   - **Gaps**: missing API tests, contract tests between services, CI, failing tests.
   - **Next step** you can do now, e.g. "write tests for `charge.go`" — and ask before writing any file.
Keep it short. Quote numbers from the tools; don't invent coverage figures.
