# Testing only what changed

`/qa-changed` (tools `qa_changes` and `qa_test_changes`) answers: *did I break anything, and is my change tested?* It does this without running the whole suite.

## What counts as "changed"

For each git repo in the workspace (the root repo and any repos up to two folders down):

- **On a branch:** everything since the merge-base with `main` (or `master` / `develop`, local or `origin/`), committed or not.
- **On main itself:** everything since the commit of your last baseline (`/qa-init`). Without a baseline, only uncommitted changes.
- **Always:** uncommitted edits and new untracked files.
- **Override:** pass a `base` ref, or set `"base"` in `.breakwater/config.json`.

Breakwater's own `.breakwater/` folder is never counted as a change.

## How affected tests are chosen

| Stack | Method | Precision |
|---|---|---|
| Go | Go's own package graph (`go list`): changed packages plus every package whose code or tests import them, transitively | Exact |
| Python | Import graph: test files that reach the changed modules directly or indirectly, plus name-matched tests | High |
| Node with jest | `jest --findRelatedTests <changed files>` | High (jest's own graph) |
| Node, other runners | Import graph is reported, but the whole suite runs, because scripts often set loaders and flags that per-file runs would bypass | Whole suite |
| Java / Kotlin | Test classes named after or referring to the changed classes (`-Dtest=` / `--tests`) | Good |
| Other stacks | Whole suite | Whole suite |

Changed files that **no test reaches** are listed separately: those changes are completely untested.

## Diff coverage

After running, Breakwater intersects your changed lines with the lines the tests executed:

```
Diff coverage: 1 of 2 changed lines run in tests (50%)
  price/price.go, changed lines no test runs:
       6  pct = 50
```

- Only executable lines count; blank lines, comments and lone closing braces are ignored.
- For a brand-new file, all its executable lines count as changed.
- Go measures coverage across the whole module (`-coverpkg=./...`), so a change in `money` exercised by `cart`'s tests counts as covered.

## API and contract signals

- **API operations touched:** if a changed file registers a route that matches an operation in your OpenAPI/Swagger contract (`"/orders/{id}"`, `'/orders/:id'`, `<int:id>`, `[id]`), the report names the operation so you can probe it with `qa_api_probe`.
- **Breaking contracts:** if a contract file changed in a breaking way, the report says so; `qa_contracts` lists the callers in other services. See [Contracts between services](contracts.md).
