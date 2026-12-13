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

For a bug fix, show the targeted regression test fails for the reported defect on the
relevant pre-fix state, then passes with the fix. An in-place test-first run satisfies
this contract: before changing production code, run the new test and retain the command,
base commit, any pre-fix changes relevant to the result, and the failure assertion or
focused log. Record both the failing run and the passing run after the fix in the closing
evidence. A compile, setup or unrelated failure does not prove the defect.

If the first run happened after the fix, or the relevant pre-fix state and defect failure
were not retained, reproduce the failure on the relevant base commit in a throwaway
worktree. Copy only the regression test and required fixtures, without the fix, so the
working checkout stays untouched:

```sh
wt=$(mktemp -d)/base
git worktree add --detach "$wt" <base>
cp <new test and fixtures> "$wt/<same paths>"
(cd "$wt" && go test ./internal/<pkg> -run <TestName>)
# Confirm the defect failure and retain focused evidence before cleanup.
git worktree remove --force "$wt"
```

Confirm the failure is the reported defect before removing the worktree, and retain its
command, base and focused failure evidence. Then run the same targeted test with the fix.
If the test needs adaptation to run on the base, document that adaptation and preserve the
assertion that exposes the defect. Ask for a targeted mutation only when it would prove
the invariant materially better than existing tests; it is not a routine extra proof.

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
