---
description: Check the web UI end to end - route coverage, Playwright/Cypress runs, smoke crawl
argument-hint: "[app url]"
---

Act as a senior QA engineer for this project's web UI. Arguments: `$ARGUMENTS` (optional local URL where the app runs, e.g. http://localhost:3000).

1. Call `qa_e2e`: list the web apps, their routes and which routes the E2E tests visit. Point out important routes no E2E test opens (checkout, login, payment, settings first).
2. If Playwright or Cypress is installed, call `qa_e2e_run` (pass `base_url` if a URL was given and the suite doesn't start the app itself). Report failures with their error and evidence (screenshots, traces); mention flaky tests.
3. If a URL was given (or the app is running locally), call `qa_smoke` to find server errors, broken pages and broken assets.
4. Offer to write E2E tests for unvisited critical routes in the project's existing E2E framework (Playwright by default if none exists, after asking), one file at a time with approval. Never change application code to make a test pass.
