# Troubleshooting and FAQ

**Coverage shows "unknown" for my project.**
The run didn't produce a report Breakwater can read, and no existing report was found. See [Languages and coverage](languages.md#where-coverage-comes-from) for what to install per stack (for example `cargo-llvm-cov` for Rust, Xdebug/PCOV for PHP, the JaCoCo plugin for Java).

**"tests not run: pytest is not installed".**
Install the test tool the project uses (`pip install pytest`), then run again. Breakwater doesn't install anything for you.

**C++ says "build the tests first".**
Configure and build once (`cmake -B build && cmake --build build`). Breakwater runs `ctest --test-dir build` against your build.

**`/qa-changed` runs the whole suite for my Node project.**
For node:test, mocha and similar runners, scripts often set loaders and flags that per-file runs would skip, so Breakwater runs the suite and still lists which tests reach your change. With jest, only related tests run.

**`/qa-changed` says nothing changed, but I have changes.**
Check which base it used (shown in the report). On main without a baseline, only uncommitted changes count; run `/qa-init` or pass a `base` ref (for example `origin/main` or a tag).

**The reminder keeps appearing.**
It appears once per set of changes, and again after new edits, until you test them with `/qa-changed`. Turn it off with `"on_stop": "off"`.

**Mutation testing says the tests fail before any mutation.**
Fix or skip failing tests first. Mutants can't be judged against a failing suite.

**A mutant survived, but the change makes no difference.**
That's an equivalent mutant (for example `a > b` vs `a >= b` where equal values behave the same). Ignore it; `/qa-tests` explains these instead of forcing a test.

**`qa_env up` fails with a port error.**
The compose file pins a host port your dev stack already uses. Stop that stack, or publish only the container port (`"8080"` instead of `"8080:8080"`) so Docker picks a free one.

**The probe skips my GET-by-id happy path.**
It needs a real id: pass `ids: {"id": "42"}`.

**The probe refuses my URL.**
Only local addresses are allowed. Run the app locally or with `qa_env`.

**Does Breakwater send my code anywhere?**
No. See [Security and privacy](security.md).

**Does it change my files?**
No. It only writes `.breakwater/`. Tests are written by Claude, and only after you approve each test file.
