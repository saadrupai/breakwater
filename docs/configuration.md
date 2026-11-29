# Configuration

## The `.breakwater/` folder

Created by `/qa-init` at the workspace root.

| File | Commit it? | Contents |
|---|---|---|
| `config.json` | Yes, share it with your team | Settings (below) |
| `bugs/` | Your choice | Bug reports from `qa_bugs` |
| `releases/` | Your choice (useful as an audit trail) | Sign-off reports from `qa_release` |
| `baseline.json` | No (git-ignored) | Results of the last full run: commits, per-project coverage and tests, per-file coverage, API coverage |
| `state.json` | No (git-ignored) | Hook bookkeeping, so reminders aren't repeated |
| `.gitignore` | Yes | Keeps the two files above out of git |

Delete the folder to reset Breakwater for a workspace.

## `config.json`

```json
{
  "version": 1,
  "on_stop": "remind",
  "base": "",
  "compose": "docker-compose.yml",
  "base_url": "http://localhost:8080"
}
```

| Key | Default | Meaning |
|---|---|---|
| `on_stop` | `remind` | End-of-task reminder when changed code is untested. `off` disables it. |
| `base` | empty | Git ref to compare changes against. Empty = merge-base with main (or the baseline commit when on main). |
| `compose` | the only compose file found | Compose file for `qa_env`. |
| `base_url` | empty | Where your API runs locally; used by `qa_release` when `api_url` isn't given. |
| `app_url` | empty | Where your web UI runs locally; used for E2E in `qa_release`. |
| `release` | see [Release sign-off](release-signoff.md#rules) | `min_diff_coverage` (70), `max_coverage_drop` (1), `allow_breaking` (false), `block_on_flaky` (false) |

## Environment variables

| Variable | Used for |
|---|---|
| `BREAKWATER_LICENSE` | License key (takes precedence over an activated key) |
| `BREAKWATER_WORKSPACE` | Workspace root for `breakwater mcp` when `--workspace` isn't given |

## Turning hooks off

- **End-of-task reminder:** set `"on_stop": "off"`, or run `/qa-init no-reminders`.
- **All hooks:** disable the Breakwater plugin's hooks in Claude Code's plugin settings. The tools and commands keep working.
- **Session-start status:** it only appears in folders with code, and only adds one line.
