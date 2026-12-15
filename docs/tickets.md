# Tickets

How to write and work GitHub issues so an agent can finish them without guessing. The
`/triage-issue`, `/implement-issue` and `/plan-issue-run` skills follow these rules.
Labels are defined in [triage labels](agents/triage-labels.md), `gh` usage in
[issue tracker](agents/issue-tracker.md), proof rules in [verification](verification.md).
Durable behavior lives in four places; a ticket cites and narrows them, never restates or
changes them:

- [README](../README.md) contract: commands, JSON fields and each finding's rules (the
  Findings table row). A finding's behavior is cited here.
- [MVP spec](spec.md): problem, user stories, scope and testing decisions; read it a
  section at a time with `scripts/spec.sh`, and any other doc with `scripts/doc.sh <file>`.
- [ADRs](adr/): recorded decisions.
- [Engineering](engineering.md): code and test rules.

A behavior change lands as a doc edit in the same change. Name domain concepts with
[glossary](../GLOSSARY.md) terms.

## Selecting work

When asked for the next task, take the open `ready-for-agent` issue with no open blocker
and the lowest number. Start it with:

```sh
scripts/start-issue.sh <n|url>
```

It requires an open, unblocked leaf with `ready-for-agent`, no conflicting triage label
(`needs-triage`, `needs-info`, `ready-for-human` or `wontfix`), and a passing
`scripts/ticket-lint.sh` leaf check. Any sub-issue makes an issue a parent, even when
all children are closed. A refusal names the reason and writes nothing. Missing triage
metadata alone is permitted for legacy issues; readiness and leaf lint still apply.

After preflight it sets the issue's Status on the Rundown project to In Progress,
adding the issue to the project if it is missing, and fails if the read-back disagrees.
Then it prints JSON: the issue's number, title and URL, the `review` drift since triage, with
later comments as links, and the review baseline commit `base`. Read the issue itself with
`scripts/read-issue.sh <n>`.

## Shape

Each ticket is a **tracer bullet**: one narrow, complete path through the layers it
touches (log reader, analysis, CLI rendering), proven through the public interface. Each
ticket fits one fresh context window: the [size limits](#size) decide, not the length of
the description.

## Template

```markdown
## What to build

The behavior from the user's side in at most 150 words, linking the spec section, ADR
or doc it implements.

## Rules

- [Streams and exit codes](docs/engineering.md#cli-streams-and-exit-codes) - only what this ticket narrows

## Ownership

- Owns: the commands, flags, JSON fields, findings and sources this ticket delivers
- Uses: each existing item it builds on, with its owner and owning file (#2, `internal/codex/reader.go`)
- Out of scope: each nearby item, with the issue that owns it (#4)

## Current state

- What the ticket depends on that does not exist yet

## Size

Commands 1 · Sources 0 · Proofs 3

## Acceptance criteria

- [ ] One outcome - Evidence: one proof
```

- **What to build** describes behavior, not file paths.
- **Rules** link docs and add only the narrowing. Omit when nothing narrows.
- **Ownership**: every item has exactly one owner ticket, named everywhere the item is
  mentioned. Uses also names the file that implements each shipped item. Out of scope
  names an issue for each item, or reads "none".
- **Current state** lists missing pieces verified in the code. A ticket that renames or
  removes a command, flag, JSON field or finding id also lists every test that uses it.
  Omit when nothing relevant is missing.
- The parent is a native sub-issue link and blockers are native blocked-by relationships
  set by [publishing](#publishing-a-breakdown), not body sections.

## Criteria

- One outcome per line, with its one proof after `- Evidence:`. An outcome joined to
  another with a semicolon, or listing several proofs, is two criteria.
- Criteria state product or technical outcomes. `make check`, shipping, evidence and
  closing are the [done definition](../AGENTS.md#done), never criteria.
- More than eight criteria means the ticket holds two slices.
- Evidence is an assertion, not a task: "the overview test asserts repeated usage records
  are not summed", not "check token totals".

## Size

The Size line counts what the ticket adds. Split it when a count passes its limit:

| Count    | Counts                                                      | Limit |
| -------- | ----------------------------------------------------------- | ----- |
| Commands | New commands or flags                                       | 3     |
| Sources  | Session log sources (Codex, Claude Code) added or changed   | 1     |
| Proofs   | Tests added or extended                                     | 6     |

Split by layer before feature: a source's reader and its fixtures first, shared analysis
next, CLI rendering and docs last. A source slice proven through the public interface is
complete on its own.

`scripts/ticket-lint.sh <body-file>` checks a body against the template, criteria and
size rules; `--parent` checks a [parent](#parents) body. It prints each problem and exits
1, or prints nothing and exits 0. Text above the first `##` heading, such as the AI-triage
note, is ignored.

## Parents

A ticket with sub-issues is a parent. It holds the ownership list, shared rules and a
breakdown, and its only criterion is that the sub-issues are closed. It has no Size line.

```markdown
## What to build

<The outcome the sub-issues deliver together.>

## Ownership

- <Item>: #<owner>

## Breakdown

- <Layer>: #<n>, #<n>

## Acceptance criteria

- [ ] Every sub-issue is closed
```

## Creating

Create every new issue, even a single one, through
[publishing a breakdown](#publishing-a-breakdown).

- Search for a duplicate first ([find](agents/issue-tracker.md)).
- New tickets get `needs-triage`. Use `ready-for-agent` only for a breakdown the user
  approved.
- Work that needs a human gets `ready-for-human`; it blocks the issues that wait on it.
- A body edited in place passes `scripts/ticket-lint.sh [--parent]` first and is read back
  ([edit a body](agents/issue-tracker.md)).

## Publishing a breakdown

Write each body to a file in one directory, then a manifest beside them:

```json
{
  "reviewedSHA": "<full SHA from the pinned reviewed main checkout>",
  "reviewStartedAt": "<UTC time captured before reading issue context>",
  "label": "ready-for-agent",
  "parent": {"key": "parent", "title": "...", "body": "parent.md", "parent": 1},
  "tickets": [
    {"key": "reader", "title": "...", "body": "reader.md"},
    {"key": "report", "title": "...", "body": "report.md", "blockedBy": ["reader", 3],
     "labels": ["priority: P2"]}
  ]
}
```

```sh
scripts/publish-tickets.sh "$dir/breakdown.json"
```

- Before reading issue context, capture `reviewStartedAt=$(date -u +%Y-%m-%dT%H:%M:%SZ)`.
  Pin the reviewed main checkout and capture `reviewedSHA=$(git rev-parse HEAD)` there.
  Supply those exact values after approval, even if main has advanced; writers never
  recapture them. Bodies carry `<!-- rundown:review {"reviewedSHA":"...","reviewStartedAt":"..."} -->`.
  The timestamp is a conservative discussion cutoff, including comments at that instant.
- A body names a sibling as `{{key}}`, which becomes `#N`, so write no `#` before it; never
  predict issue numbers.
- An existing parent is `{"key": "parent", "number": 4, "body": "parent.md"}`; `body` is
  optional and replaces its body. A new parent's own `parent` is optional.
- An existing ticket is `{"key": "old", "number": 34, "body": "old.md"}`, so splitting an
  issue is one run; `body` is optional and replaces its body.
- `blockedBy` holds earlier ticket keys or existing issue numbers.
- `label` lands on every ticket, existing ones too, and on a new parent. Any entry may add
  `labels` and drop `removeLabels`, such as `["needs-triage"]`.
- Before any write, the script validates the manifest and lints every body with its
  placeholders filled; a problem refuses the run with nothing written.
- Before rewriting an existing approved body or dependencies, temporarily remove and
  read back `ready-for-agent` / `ready-for-human`. Phase 1 creates missing issues with
  placeholders drafted as `#0`, then links parents, blockers and non-readiness labels.
  Phase 2 writes and reads back final bodies with real numbers and the supplied stamp.
  Only after all final bodies and relations pass read-back does phase 3 apply intended
  readiness. Failed finalization leaves entries staged and unready; resume preserves the
  original stamp and prior readiness unless explicitly removed. Every write is read back.
- `breakdown.state.json` beside the manifest records each key's progress. Success prints
  `{key: number}`. On failure, fix the cause and rerun the same command: it resumes and
  never creates a key twice. Review inputs must match the saved run. Keep the state file
  until the run succeeds; a different approved plan needs a new manifest/state.

## Changing scope

Rewrite the description so it states the current scope as a whole, then add a comment
saying what changed and why. A handoff moves the item into the receiving ticket's
description in the same change, then comments on both tickets.

Before closing an upstream issue or removing a blocking relation, refresh its
`scripts/read-issue.sh <n>` context. Review confirmed discoveries and decisions against
its open dependents. A fact is consequential when it changes a dependent's scope,
acceptance criteria, shared contract, implementation choice or verification. Route it only
to the open dependent(s) it affects, with the source issue and a stable evidence reference;
read the delivery back exactly per [issue tracker](agents/issue-tracker.md#deliver-a-confirmed-fact).
Record each fact-to-recipient mapping and delivery URL in the source's closing evidence,
or state why no confirmed consequential fact needs delivery. Failed delivery keeps the
upstream issue open and its blocking relations intact. A comment does not transfer scope:
scope moves still rewrite the receiving description and comment on both tickets as above.
A changed contract decision still follows the decision boundary below before implementation
resumes; delivery alone is not approval.

### Decision boundary

Triage resolves shared contracts and ownership before implementation. A ready issue
records each material shared contract decision it owns, its approved boundaries and
which issues use it; a consumer names that owner and the approved contract. An unresolved
decision is an explicit blocker, and its dependent issue is not ready for implementation.
For example, one issue owns a shared accounting type's fields and aggregation semantics;
consumer issues use that contract rather than redefining it. A same-owner helper name or
internal layout that preserves those fields and semantics is a bounded local choice.

Implementation may choose local details within the approved scope, ownership and contract,
recording any interpretation in the closing evidence. Throughout implementation, review
and verification, stop and hand the decision back to triage when:

- an acceptance criterion or parity rule is contradictory or impossible;
- a shared contract or ownership choice needs approval;
- a material assumption about real logs remains unverified;
- a required check still fails after two targeted fix attempts.

Stop immediately when a blocker prevents required verification; do not spend two attempts
on an inaccessible dependency or a check that cannot run. Do not ship or close while a
required check is failed or blocked. Do not relax a criterion, change parity across issues,
invent a log fact or move ownership to make the check pass.

The handback states the decision needed, the evidence (including failed attempts or the
missing fact), affected issues and a recommendation. Resume only after the decision is
approved and recorded in the affected tickets, or the verification blocker is resolved.
Apply the scope rewrite and handoff rules above when that decision changes scope.
Single-issue and unattended runs use this same boundary; an unattended run stops rather
than advancing to its next issue.

## Shipping

Commit per [commits](commits.md), then:

```sh
scripts/ship-issue.sh
```

It refuses a dirty tree, an active Git operation, ambiguous or unrelated history,
nonlinear issue history, and work already integrated (including equivalent patches).
When main advances, it rebases a clean linear issue branch onto the fetched
`origin/main`. A failed rebase reports conflict paths and aborts, restoring the
original branch state. Detached commits can ship only without a rebase.

It runs `make check` on the resulting pinned commit and pushes that exact commit to
`main` with a lease pinned to the fetched tip. If Git rejects a stale lease and a fresh
fetch confirms main advanced, it rebases and reruns the full checks once. A second
race, a rewritten main, any other push failure, or a failed check stops shipping.
It works from any worktree.

## Closing

Close a ticket once it is [done](../AGENTS.md#done):

```sh
scripts/finish-issue.sh <n> --evidence <file>
```

`<file>` holds the [evidence](verification.md#evidence). Before finishing, re-evaluate
every current criterion and required handoff, including after an interruption. Remote
issue-scoped commits are clues, not completion proof: partially shipped work stays open
until every criterion and handoff has evidence. Preserve unrelated checkout changes.

The script refuses a body without acceptance-criteria boxes or evidence citing no commit
on `origin/main` scoped to the issue, writing nothing. For an open issue it ticks the criteria, posts the
evidence only if an identical comment is absent, and closes as completed, reading writes
back. If a response is ambiguous or interrupted, retry with the same evidence file,
including after boxes were ticked. Matching ignores a single final newline; a different
body is different evidence. A closed issue succeeds without writes only when its reason
is completed, every current criterion is ticked and the same evidence is present.
Otherwise it reports an unverified prior closure without mutation. These mechanical
checks do not establish that criteria or handoffs are substantively fulfilled.

Cleanup follows the actual checkout, not the issue's state. Fetch remote main, inspect
`git status --porcelain`, `git log origin/main..HEAD` and the worktree list. Remove only a
clean task worktree whose HEAD is contained in `origin/main`; never discard dirty files
or unpublished commits, even for an already closed issue. Keep the checkout and report
what remains when either check fails. For a criterion that will not be finished, create
a follow-up ticket with a single owner, link it, and remove the item here before finishing
through the approved scope-change procedure.
