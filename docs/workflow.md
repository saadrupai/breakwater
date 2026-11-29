# The daily workflow

```
 setup (once)            full QA (when you want)          every feature or fix
 ─────────────           ───────────────────────          ─────────────────────────────
 /qa-init                /qa  ·  /qa-tests  ·  /qa-api     code → reminder → /qa-changed
   │                        │                                 │
   └─ baseline in           └─ report, tests proven           ├─ only affected tests run
      .breakwater/             by mutation testing,           ├─ diff coverage: changed lines
                               API probed in a                │  no test runs
                               throwaway environment          └─ contract check if an API changed
```

## 1. Setup: `/qa-init`

Run once per workspace (a single repo, a monorepo, or a folder of service repos).

- Detects every project and how it runs its tests.
- Runs each suite once with coverage, unless you say `no-run`.
- Writes `.breakwater/config.json` (settings you can commit) and `.breakwater/baseline.json` (results, git-ignored).

Run it again any time to refresh the baseline, for example after a release.

**Hook: session start.** Every new Claude Code session gets one line of context:

> Breakwater: baseline from 2026-11-29 10:00 (coverage: orders 82%, web 79%). 3 code files changed since the base: … Use /qa-changed to test only what changed.

In a workspace that isn't set up yet, it suggests `/qa-init`. In folders with no code it stays silent.

## 2. Full QA, when you want it

| Need | Command |
|---|---|
| Overview: projects, coverage, riskiest files, gaps | `/qa` (add `run` to run every suite) |
| Tests for one risky file that provably catch bugs | `/qa-tests path/to/file` |
| Check the API against its contract | `/qa-api` |
| Check the web UI end to end | `/qa-e2e` |
| Find and write up real bugs | `/qa-bugs` |
| Decide whether to ship | `/qa-release` |

These don't move the baseline; `/qa-init` does.

## 3. Every feature or fix: `/qa-changed`

You work on a branch or straight on main, commit or not. When you're done:

**Hook: end of task.** When Claude finishes a task that changed code you haven't tested, you see one message:

> Breakwater: 2 code files changed and not tested since (price/price.go, api/orders.go). Run /qa-changed to test only what you touched.

It never blocks, appears once per set of changes, appears again after new edits, and can be turned off (`"on_stop": "off"` in `.breakwater/config.json`, or `/qa-init no-reminders`).

**`/qa-changed`** then:

1. **Finds what changed** with git: your branch's commits since main, plus uncommitted and new files. On main itself, it compares with the baseline commit.
2. **Picks only the affected tests:**
   - Go: the changed packages plus every package that imports them, using Go's own package graph.
   - Python and Node: test files that reach the changed files through imports, directly or indirectly.
   - jest: jest's own related-tests mode.
   - Java and Kotlin: matching test classes.
   - Anything else: the whole suite, and the report says so.
3. **Runs them** and reports results.
4. **Diff coverage:** how many of your *changed lines* tests actually run, with the exact lines that no test runs.
5. **Flags** changed files no test reaches, API endpoints whose handlers changed, and breaking contract changes, with the callers in other services.

Then `/qa-tests <file>` writes the missing tests one file at a time, each shown to you for approval first.

## Hooks at a glance

| Hook | When | What it does | Can it block you? |
|---|---|---|---|
| SessionStart | New session | One line of status, or suggests `/qa-init` | No |
| PreToolUse | Before any test file is written or edited | Asks you to approve that file | It asks; you decide |
| Stop | Claude finishes a task | One reminder if changed code is untested | No |

Hooks never fail your session: if anything goes wrong inside them, they stay silent.
