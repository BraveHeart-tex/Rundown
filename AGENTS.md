## Done

Done means: `make check` passes on the final code, every acceptance criterion maps to its
evidence, the change is committed with the issue as scope ([commits](docs/commits.md)) and
shipped straight to `main` through `scripts/ship-issue.sh`, and the issue is closed with its
[evidence](docs/verification.md#evidence) through `scripts/finish-issue.sh`. Progress and
verification live in GitHub Issues; docs hold durable rules.

## Agent skills

Skills live in `.agents/skills/` (linked from `.claude/skills/`): `/triage-issue`,
`/implement-issue`, `/plan-issue-run`.

### Issue tracker

Use GitHub Issues for specs and tickets. See `docs/agents/issue-tracker.md` and
`docs/tickets.md`.

### Triage labels

Read `docs/agents/triage-labels.md` when applying a triage role.

### Domain docs

Read `docs/agents/domain.md` before exploring or changing the domain model.

## Go engineering

Read `docs/engineering.md` before changing Go code, CLI behavior, or tests, and
`docs/verification.md` to choose a change's proof.
