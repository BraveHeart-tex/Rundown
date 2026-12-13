# Verification

How to prove a change and record that proof. The required command is `make check`
([engineering](engineering.md#toolchain-and-checks)); this doc decides which proof each
acceptance criterion needs.

## When a test is required

Add a test when it catches a credible regression, not one per acceptance criterion.

- **Required for:**
  - a bug fix, at the lowest level that fails without the fix
  - a new source, log shape, measurement, finding or evidence record
  - session resolution: references, ambiguity, default scope
  - a change to a command, flag, JSON field, stream or exit code
- **No new test for:**
  - docs or wording of human-readable output that no contract fixes
  - a pure move or rename with no behavior change
  - behavior an existing test already proves; the evidence cites that test

Each test names the regression it catches.

## Cheapest proof

- **Public-interface tests** (`internal/cli/*_test.go`) run commands as a user does and
  check results, stdout and stderr separation and exit codes, per
  [behavioral tests](engineering.md#behavioral-tests). Default level.
- **Package tests** beside the code prove logic the public interface cannot reach
  cheaply, such as an edge case in a reader.
- **Script tests** (`scripts/test/`) prove the issue scripts against a fake `gh` and a
  throwaway git origin, and the ticket lint against sample bodies.

Fixtures live in `internal/cli/testdata/<source>/`: small, sanitized, preserving the source
format, and never copied from personal session histories.

Iterate with the narrowest run (`go test ./internal/cli -run TestName`); finish with
`make check`.

### Red proof

For a bug fix, show the new test fails on the base commit, in a throwaway worktree so the
checkout stays untouched:

```sh
wt=$(mktemp -d)/base
git worktree add --detach "$wt" <base>
cp <new test and fixtures> "$wt/<same paths>"
(cd "$wt" && go test ./internal/<pkg> -run <TestName>)
git worktree remove --force "$wt"
```

## Evidence

Record one evidence comment in the issue, beginning with `<!-- rundown:evidence -->`
so shared context can identify its stable link:

- the pushed commit
- each acceptance criterion with its evidence (existing or new test, by name)
- any reading of an ambiguous criterion chosen during the work
- confirmed consequential facts mapped to affected open dependents and read-back delivery
  URLs, or why none need delivery (per [handoffs](tickets.md#changing-scope))
- limitations and outstanding checks

Link tests rather than copying output. A failed or blocked check is recorded explicitly
and keeps the work open.
