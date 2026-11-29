# Getting started

## What you need

- Claude Code (or another MCP client such as Cursor), or just a terminal for the CLI.
- `git`. Breakwater uses it to find what changed.
- The toolchains your projects already use to run their tests (Go, Node, Python, Maven, .NET, …). Breakwater runs your tests with your tools; it doesn't replace them.
- Docker with the compose plugin (or `docker-compose` / `podman compose`), only for throwaway API test environments.

## 1. Install

### As a Claude Code plugin

```
claude plugin marketplace add <path-or-url-you-received>
claude plugin install breakwater@breakwater-local
```

The plugin adds the slash commands, the tools, a skill and three hooks. The first time a tool runs, the plugin uses `breakwater` from your `PATH`, or builds it once if the source is present.

### As a binary

Put the `breakwater` binary somewhere on your `PATH`:

```
breakwater version
```

To use it from any MCP client:

```json
{ "command": "breakwater", "args": ["mcp", "--workspace", "/path/to/your/workspace"] }
```

## 2. Activate your license (Pro and Team)

The free plan works without a key. For Pro or Team, activate the key you received:

```
breakwater license activate BW1.xxxxxxxx
breakwater license status
```

Or set `BREAKWATER_LICENSE` in your environment (useful for CI). Keys are checked offline. See [Plans and licensing](licensing.md).

## 3. Set up a workspace

Open Claude Code in your project, or in the folder that holds all your services, and run:

```
/qa-init
```

Breakwater:

1. finds every project and its test framework,
2. runs each test suite once with coverage (ask for `/qa-init no-run` to skip this and use existing coverage reports),
3. saves a **baseline** in `.breakwater/`.

You'll see coverage and test results per project. `config.json` in `.breakwater/` can be committed so your team shares settings; the baseline and hook state are git-ignored automatically.

## 4. Work as usual

- Each new session starts with one line of QA status.
- When you finish a task that changed code, Breakwater reminds you once (without blocking) to test it.
- Run `/qa-changed` to test **only what you touched** and see which changed lines no test runs.

That's the whole loop. [The daily workflow](workflow.md) explains it in detail.

## Commands to remember

| Command | When |
|---|---|
| `/qa` | "How well tested is this, and what should I test first?" |
| `/qa-init` | Once per workspace, or to refresh the baseline |
| `/qa-changed` | After a feature or fix |
| `/qa-tests <file>` | Write tests for a file that are proven to catch bugs |
| `/qa-api` | Test the API against its OpenAPI/Swagger contract |
| `/qa-e2e` | Check the web UI end to end |
| `/qa-bugs` | Find, confirm and write up bugs |
| `/qa-release` | GO / NO-GO before shipping |
