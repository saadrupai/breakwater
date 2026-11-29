---
description: Release sign-off - GO / GO WITH RISKS / NO-GO with reasons
argument-hint: "[base ref] [api url]"
---

Decide whether this can be released. Arguments: `$ARGUMENTS` (optional ref to compare with, default the latest tag; optional local API URL).

1. Tell the user this runs every test suite (and E2E if installed), which may take a while.
2. Call `qa_release` (pass `base` and `api_url` if given).
3. Present the verdict first, then blockers (what must be fixed), risks (what the team accepts by shipping), and what passed. Quote the numbers from the report.
4. For each blocker suggest the next action (e.g. `/qa-bugs` for failures, `qa_contracts` for breaking changes, `/qa-tests <file>` for coverage gaps).
5. Mention where the report was saved so it can be attached to the release.
