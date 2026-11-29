---
description: Find, confirm and write up bugs with exact reproduction steps
argument-hint: "[api url] [e2e]"
---

Find real bugs and write reproducible reports. Arguments: `$ARGUMENTS` (optional local API URL to probe; the word `e2e` to also run E2E suites).

1. Call `qa_bugs` (pass `api_url` if given, `e2e: true` if requested).
2. Present the bugs by severity: critical (crashes) first, then high (failing tests and user flows), medium (contract/validation), low (flaky). For each: one-line title, the reproduce command, where (files), and the report path in .breakwater/bugs/.
3. For the top bugs, read the files mentioned and the recent commits listed, and explain the most likely cause in one or two sentences. Don't change code unless the user asks; if asked to fix, write a failing regression test first (with approval), then the fix.
4. Flaky results: say so plainly; they need a stability fix, not a feature fix.
