# Plans and licensing

| | Free | Pro ($9/month or $90/year) | Team ($7/developer/month, 5+ developers) |
|---|---|---|---|
| Scan, risk map, untested files | ✓ | ✓ | ✓ |
| Line coverage in every language, test runs | ✓ | ✓ | ✓ |
| API coverage, change detection, setup and baseline | ✓ | ✓ | ✓ |
| Test plans and mutation testing | | ✓ | ✓ |
| Test only what changed, with diff coverage | | ✓ | ✓ |
| Contract checks between services | | ✓ | ✓ |
| API probing and throwaway environments | | ✓ | ✓ |
| E2E route coverage | ✓ | ✓ | ✓ |
| E2E runs with evidence, smoke checks | | ✓ | ✓ |
| Reproducible bug reports | | ✓ | ✓ |
| Release sign-off | | ✓ | ✓ |
| Seats | 1 | 1 | as purchased |

## Free trial

```
breakwater trial
```

Every Pro feature for 14 days, once per machine. No account and no card. When it ends, the free plan keeps working.

## Activating a key

```
breakwater license activate BW1.xxxxxxxx
breakwater license status
breakwater license deactivate       # remove it from this machine
```

The key is saved in your user config folder (`~/.config/breakwater/license` on Linux), readable only by you. In CI or containers, set `BREAKWATER_LICENSE` instead.

## How keys work

- A key is a signed statement of who it's for, the plan, the seat count and the expiry date.
- Breakwater checks the signature **offline**: no account, no phone-home, works without internet.
- An edited or forged key fails the check.
- A key is valid through its expiry date. After that, Pro features stop and the free plan keeps working. Your files, baselines and reports are never affected.

Free tools keep working without a key. A Pro tool used without one explains how to activate.
