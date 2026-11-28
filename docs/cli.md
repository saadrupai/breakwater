# Command line

## `breakwater scan [dir] [flags]`

Prints a QA report for a workspace (default: the current folder).

| Flag | Meaning |
|---|---|
| `--run` | Also run each project's test suite, with coverage |
| `--json` | JSON instead of Markdown |
| `--top N` | How many risky files to list (default 15) |
| `--out FILE` | Write the report to a file |

```
breakwater scan ~/work/platform --run --out qa.md
breakwater scan . --json | jq '.projects[] | {name, coverage}'
```

The report contains: projects (stack, framework, files, untested files, line coverage, test results), findings, top risks with reasons, API coverage, contracts, environments and CI, and a "not covered by this scan" section.

## `breakwater mcp [--workspace DIR]`

Runs the MCP server over stdio for Claude Code, Cursor or any MCP client. The workspace defaults to `$BREAKWATER_WORKSPACE`, then the current folder.

## `breakwater license [status | activate KEY | deactivate]`

See [Plans and licensing](licensing.md).

## `breakwater hook <session-start | pre-write | stop>`

Used by the Claude Code plugin. Reads the hook's JSON on stdin and prints its answer. Safe to ignore unless you're wiring hooks into another tool.

## `breakwater version`

Prints the version.

Day-to-day commands such as `/qa-changed` live in Claude Code. In CI, `breakwater scan --run --json` gives a machine-readable QA report you can gate on.
