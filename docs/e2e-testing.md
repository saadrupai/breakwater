# Web UI and end-to-end testing

## E2E route coverage (free): `qa_e2e`

Breakwater finds your web apps and their pages:

| Framework | Where routes come from |
|---|---|
| Next.js | `pages/` (pages router) and `app/**/page.*` (app router); route groups `(x)` ignored, `[id]` and `[...slug]` handled |
| Nuxt | `pages/` |
| SvelteKit | `src/routes/**/+page.svelte` |
| Remix | `app/routes/` file names |
| React Router, Vue Router, Angular | `<Route path="…">` and `path: '…'` in router code |

It then checks which routes your end-to-end tests open (`page.goto(...)`, `cy.visit(...)`, including template strings and full URLs), and lists the routes **no E2E test visits**:

```
## web (next) · E2E: playwright
3 of 5 routes visited by E2E tests (2 E2E files).
- /checkout ✗ not visited (pages/checkout.tsx)
- /orders/:id ✓ e2e/orders.spec.ts:4
```

## Running Playwright or Cypress (Pro): `qa_e2e_run`

- Runs your existing suite: Playwright with its JSON reporter, Cypress with JUnit.
- Reports passed, failed, skipped and **flaky** tests (tests that passed on Playwright's retry).
- Shows each failure's error (the expected and received values) and its **evidence**: screenshots, traces and videos.
- `base_url` is passed as `BASE_URL`, `PLAYWRIGHT_BASE_URL` and `CYPRESS_BASE_URL` for configs that read it; suites with their own `webServer` start the app themselves.
- `grep` runs only matching test titles.

It uses the Playwright or Cypress installed in your project (`node_modules`). If it isn't installed, Breakwater says how to install it instead of failing.

## Smoke check (Pro): `qa_smoke`

Crawls a running app at a local URL and checks every same-origin page and asset:

- **server errors** (5xx), **broken pages** (4xx), **broken assets** (scripts, styles, images), **slow pages** (over 3 s), unreachable URLs;
- each with the page that links to it;
- static routes found in the code are visited too, so single-page apps whose links are rendered by JavaScript are still covered.

It only sends GET requests, only to local addresses, and stops after 50 pages by default (`max_pages` up to 500).

`/qa-e2e` runs all three and offers to write E2E tests for important routes that no test visits.
