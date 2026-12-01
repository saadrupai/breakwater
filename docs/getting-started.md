# Getting started

## What you need

- Claude Code (or another MCP client such as Cursor), or just a terminal for the CLI.
- `git`. Breakwater uses it to find what changed.
- The toolchains your projects already use to run their tests (Go, Node, Python, Maven, .NET, …). Breakwater runs your tests with your tools; it doesn't replace them.
- Docker with the compose plugin (or `docker-compose` / `podman compose`), only for throwaway API test environments.

## 1. Install

### As a Claude Code plugin

In Claude Code:

```
/plugin marketplace add saadrupai/breakwater
/plugin install breakwater@breakwater
```

The plugin adds the slash commands, the tools, a skill and three hooks. On first use it uses `breakwater` from your `PATH` if there is one; otherwise it builds it from the plugin's source when Go 1.23+ is installed, or downloads the release binary for your system, verifies its SHA-256 checksum and caches it.

### As a binary

`go install github.com/saadrupai/breakwater/cmd/breakwater@latest`, or download a release archive and put `breakwater` on your `PATH`:

```
breakwater version
```

To use it from any MCP client:

```json
{ "command": "breakwater", "args": ["mcp", "--workspace", "/path/to/your/workspace"] }
```

## 2. Set up a workspace

Open Claude Code in your project, or in the folder that holds all your services, and run:

```
/qa-init
```

Breakwater:

1. finds every project and its test framework,
2. runs each test suite once with coverage (ask for `/qa-init no-run` to skip this and use existing coverage reports),
3. saves a **baseline** in `.breakwater/`.

You'll see coverage and test results per project. `config.json` in `.breakwater/` can be committed so your team shares settings; the baseline and hook state are git-ignored automatically.

## 3. Work as usual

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
