# Proving tests catch bugs (Pro)

Coverage says a line *ran*. It doesn't say a test would *notice* if the line were wrong. Breakwater checks both.

## Test plan: `qa_test_plan <file>`

Everything needed to write good tests for one file:

- line coverage and the exact lines no test runs, with their code (`run: true` measures fresh coverage first);
- the functions in the file;
- existing tests for it, to extend or copy the style of;
- where a new test file should go, following your stack's convention;
- why the file is risky: size, recent changes, money/auth/data/concurrency code.

## Mutation testing: `qa_mutate <file>`

Breakwater plants one small bug at a time and checks whether your tests fail:

| Original | Mutant |
|---|---|
| `==` / `!=` / `===` / `!==` | the opposite |
| `<` `<=` `>` `>=` | the boundary shifted |
| `+` `-` `*` | `-` `+` `/` |
| `&&` `\|\|` `and` `or` | swapped |
| `true` / `false` (`True` / `False`) | flipped |

- **Never touches your files.** The project is copied to a temporary folder; dependency folders are linked, and build output is rebuilt in the copy.
- **Only tested lines are mutated.** Coverage is measured first, and the report says how many lines no test runs, so a 100% score can't hide untested code.
- **Careful with syntax.** Operators inside strings and comments, generics (`List<T>`), arrows (`->`, `=>`, `<-`) and shifts are left alone. Mutants that don't compile are ignored.
- **Tests must pass first.** A failing suite can't judge mutants, so Breakwater says so and stops.
- **Bounded.** 25 mutants by default (`limit` up to 200), spread across the file. Each has a timeout of three times the normal test run plus 10 seconds; a timeout counts as caught (it's an infinite loop).

Example output:

```
Mutation score for cart/cart.go: 33.3% (2 caught, 4 missed)
Bugs the tests did not catch. Add a test that fails for each:
- line 13: `>=` → `>` in `return n >= 1 && n <= 10`
- line 13: `<=` → `<` in `return n >= 1 && n <= 10`
```

Some survivors are **equivalent mutants**: the change doesn't alter behaviour (for example `a > b` vs `a >= b` in a max function where equal values give the same result). Breakwater flags that possibility, and `/qa-tests` explains it instead of forcing a pointless test.
