# Breakwater

**A senior QA engineer inside Claude Code, for every language.**

Breakwater finds what's untested and risky in one repo, a monorepo or a folder of microservices, measures real line coverage in 13 language families without extra setup, and, on Pro, tests only what you changed, writes tests proven to catch bugs, checks APIs and web UIs, writes reproducible bug reports and signs off releases.

## Install

```
/plugin marketplace add __REPO__
/plugin install breakwater@breakwater
```

Then, in your project: `/qa-init`.

## Free and Pro

| | Free | Pro ($9/month, or $90/year) | Team ($7/dev/month, 5+ devs) |
|---|---|---|---|
| Scan, risk map, untested files | ✓ | ✓ | ✓ |
| Line coverage in every language, test runs | ✓ | ✓ | ✓ |
| API, E2E route and change coverage | ✓ | ✓ | ✓ |
| Test only what changed, with diff coverage | | ✓ | ✓ |
| Tests proven by mutation testing | | ✓ | ✓ |
| API probing, throwaway environments, contract checks | | ✓ | ✓ |
| E2E runs with evidence, smoke checks | | ✓ | ✓ |
| Reproducible bug reports, release sign-off | | ✓ | ✓ |

Try every Pro feature free for 14 days: `breakwater trial` (no signup, no card).

## Documentation

See [docs/](docs/README.md).

## Privacy

No telemetry. License keys are checked offline. Breakwater only talks to local addresses when testing your apps, and never edits your source or test files.

Breakwater is proprietary software: see [LICENSE](LICENSE). This repository contains the Claude Code plugin; the binary is downloaded from this repository's releases and verified by checksum.
