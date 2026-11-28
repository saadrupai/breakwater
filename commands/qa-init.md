---
description: Set Breakwater up for this workspace and record a QA baseline (tests + coverage)
argument-hint: "[no-run] [no-reminders]"
---

Set up Breakwater for this workspace. Arguments: `$ARGUMENTS` (`no-run` = build the baseline from existing coverage reports without running tests; `no-reminders` = turn off the end-of-task reminder).

1. Tell the user what will happen: Breakwater creates a `.breakwater/` folder (config.json can be committed; baseline.json and state.json are git-ignored) and, unless `no-run`, runs every project's test suite once with coverage. Ask before running if the suites look slow or need services.
2. Call `qa_init` with `run: false` if `no-run` was given, and `on_stop: "off"` if `no-reminders` was given.
3. Summarise the baseline per project (coverage, passed/failed, anything that couldn't run and why) and any API coverage.
4. Explain the daily flow in two lines: work as usual; at the end of a task Breakwater reminds you if code changed without being tested, and `/qa-changed` tests only what you touched.
5. If tests are failing in the baseline, list them; don't fix code unless the user asks.
