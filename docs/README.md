# Breakwater documentation

Breakwater is a senior QA engineer for your codebase. It works inside Claude Code (or any MCP client) and from the command line, on one repo, a monorepo or a whole folder of microservices, in 13 language families.

**New here?** Read [Getting started](getting-started.md), then [The daily workflow](workflow.md).

| Page | What it covers |
|---|---|
| [Getting started](getting-started.md) | Install, activate a license, set up a workspace in five minutes |
| [The daily workflow](workflow.md) | Setup → full QA run → change something → test only that, and what each hook does |
| [Commands](commands.md) | `/qa`, `/qa-init`, `/qa-changed`, `/qa-tests`, `/qa-api` |
| [Tools reference](tools.md) | Every MCP tool: what it does, inputs, free or Pro, what it executes |
| [Languages and coverage](languages.md) | Supported stacks, how tests are found, where coverage comes from, how to enable it |
| [Testing only what changed](change-based-testing.md) | How changes are detected, how affected tests are chosen, diff coverage |
| [Proving tests catch bugs](mutation-testing.md) | Test plans and mutation testing |
| [API testing](api-testing.md) | API coverage, generated cases, probing a local server, throwaway environments |
| [Contracts between services](contracts.md) | Breaking-change detection and finding the callers |
| [Configuration](configuration.md) | `.breakwater/` files, settings, environment variables, turning hooks off |
| [Plans and licensing](licensing.md) | Free vs Pro/Team, activating and moving a key |
| [Security and privacy](security.md) | What Breakwater reads, runs, writes and sends |
| [Command line](cli.md) | `breakwater scan`, `mcp`, `license`, `hook` |
| [Troubleshooting and FAQ](troubleshooting.md) | Common problems and answers |
