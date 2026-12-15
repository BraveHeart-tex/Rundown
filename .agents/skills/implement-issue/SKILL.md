---
name: implement-issue
description: Implement one Rundown GitHub issue end to end, from reading it to the closing evidence comment.
disable-model-invocation: true
---

Implement the GitHub issue the user passed with the invocation (a URL or `#n`). No issue
given: ask for one. Done is the [AGENTS.md](../../../AGENTS.md#done) definition: `make check`
green, every criterion mapped to evidence, shipped to main, evidence posted, issue closed.

Work **lean** throughout:

- Discover paths with `rg --files`; read doc sections with
  `scripts/doc.sh <file> "<heading>"` (only `<file>` lists the headings), not whole docs.
  Inspect the source ranges you will edit with the available harness tools, then use
  its supported patch or edit mechanism; follow any read-before-edit requirement.
  Never reread unchanged content already in context, this skill included.
- Keep routine command output to at most 100 lines per call. Capture full logs and large
  diffs in a temp file (`log=$(mktemp)`), then read summaries, relevant failures or targeted
  hunks first. Select only needed fields from JSON. This budget does not limit deliberate
  source inspection: read the ranges needed to answer the current question, expanding
  them when context is necessary rather than truncating needed code or rules.
- For long commands, redirect output to the temp file and wait for completion
  with a long poll. Read progress when it affects the next step.
- Run the smallest relevant test while iterating.
- On `EPERM`, `EACCES` or sandbox denial, change the command or ask for approval. Never
  retry an unchanged blocked command, and never ship or close with required verification
  blocked.
- One review, done by you. Spawn reviewers or subagents only when the user asks.

## Steps

1. **Load the issue.** Run `git status`, list any `issue-<n>` branch or worktree, and run
   `scripts/read-issue.sh <n>` before choosing a checkout. Two branches leave the main path:
   - **Prior work** - the issue is closed, `remoteCommits` holds commits or is
     `unavailable`, or an `issue-<n>` branch or worktree exists: follow
     [RECOVERY.md](RECOVERY.md).
   - **Worktree** - the user asks for one, or the tree holds unrelated changes: follow
     [WORKTREE.md](WORKTREE.md) before starting.

   Then run `scripts/start-issue.sh <n|url>`
   ([tickets](../../../docs/tickets.md#selecting-work)), record `base=<its base>` and state
   the issue title. Use the closed blockers' evidence links, or their retained history when
   evidence is unidentified. Read a cited spec section with `scripts/spec.sh "<heading>"`
   only when it governs the change or answers a named question.

   `review` is advisory: revalidate changed cited paths and later comments against the
   owner, criteria and proof. Drift alone is not a refusal, and `clean` covers only cited
   paths and timestamped comments, so steps 2-4 still check the requirements and the owning
   source. Report an unknown comparison as unknown.
   _Done when_ the script exits 0, the title is stated and `base` is recorded. Preflight
   requires an open, unblocked, ready-for-agent leaf, no conflicting triage label and a
   passing leaf lint. A refusal stops the run: report
   its reason and ask. Missing triage metadata alone is allowed for legacy issues.

2. **Check the scope.** Preflight already checks the template, declared size limits and
   evidence declarations. Do not repeat those checks. Apply the
   [decision boundary](../../../docs/tickets.md#decision-boundary) throughout the run:
   stop and hand contradictions, unapproved shared contracts or ownership, unverified
   material log assumptions, and required checks still failing after two targeted fix
   attempts back to triage. Stop immediately if a blocker prevents required verification.
   State the decision needed, evidence, affected issues and recommendation; resume only
   when the decision is approved and recorded or the verification blocker is resolved.
   Judge whether the actual work exceeds the [size limits](../../../docs/tickets.md#size)
   or will not fit one context window. If so, stop, propose a split by layer, and ask. On
   approval, rewrite the issue to the slice you will build and create the follow-up per
   [changing scope](../../../docs/tickets.md#changing-scope).
   _Done when_ the actual scope fits, or the user approved building it as it is.

3. **Find the owner and its rules.** Locate the owning code (the issue's Ownership or
   Current state, else `rg` under `cmd/` and `internal/`) and read it. Open the sections
   that govern it: [engineering](../../../docs/engineering.md), any cited ADR in `docs/adr/`,
   the [README](../../../README.md) contract for commands, JSON fields and findings, and
   [glossary](../../../GLOSSARY.md) terms to use in code, tests and evidence.
   _Done when_ the owner is read and each acceptance criterion maps to the rule that
   governs it.

4. **Name the proof.** Each criterion names its evidence: an existing test, or a new test
   where [one is required](../../../docs/verification.md#when-a-test-is-required), at the
   [cheapest level](../../../docs/verification.md#cheapest-proof), naming the regression it
   catches. Preflight has checked that each criterion declares evidence; assess whether
   that proof actually covers the outcome. Apply the decision boundary from step 2.
   Choose local details within approved scope, ownership and contract; name any
   interpretation in the evidence.
   _Done when_ every criterion names its evidence. Start building now; a further read
   answers a named implementation or verification question.

5. **Build.** Test-first for the new tests step 4 requires (use the `tdd` skill). A bug fix
   gets a [red proof](../../../docs/verification.md#red-proof): retain the targeted
   test's initial defect failure and relevant pre-fix state before changing production
   code, then its passing run. Use the clean-base worktree recipe if that initial proof
   was missed or cannot be established. Ask for a targeted mutation only when it proves
   the invariant materially better than existing tests. Iterate with
   `go test ./internal/<pkg> -run <TestName>` and `gofmt -w <changed files>`. When public
   behavior changes, rewrite the README contract in place in the same change.
   _Done when_ the relevant tests pass.

6. **Review.** Read `git diff $base` against two axes: AGENTS.md, the engineering guide and
   the docs from step 3; and each acceptance criterion. Fix what you accept.
   _Done when_ every criterion points to code plus its named evidence, and every finding is
   fixed or rejected with a one-line reason.

7. **Verify and ship.** Commit per [commits](../../../docs/commits.md) with scope
   `#<n>` and run `scripts/ship-issue.sh` ([shipping](../../../docs/tickets.md#shipping)).
   The script runs the full `make check` on the final commit before pushing. If a
   check fails, fix it, rerun the failed check, commit the fix, then rerun the ship
   script. The ship script handles a moved main with a safe rebase and one rechecked
   lease retry; surface any refusal instead of manually rebasing around it.
   _Done when_ the ship script reports the push.

8. **Close.** Refresh `scripts/read-issue.sh <n>` and review confirmed discoveries
   against open dependents. Before closing or removing any blocking relation, deliver each
   consequential fact only to the affected open dependent(s), with source issue and stable
   evidence links, per [handoffs](../../../docs/tickets.md#changing-scope) and the
   [delivery/read-back commands](../../../docs/agents/issue-tracker.md#deliver-a-confirmed-fact).
   Failed delivery or read-back leaves the source open and relations intact; report the
   failed recipient and stop. A changed contract decision goes back through the decision
   boundary, and a scope transfer still rewrites descriptions and comments on both tickets.
   Write the [evidence](../../../docs/verification.md#evidence) to a
   temp file with `<!-- rundown:evidence -->`, the pushed commit and fact-to-dependent
   delivery URLs (or why no delivery is needed), then run
   `scripts/finish-issue.sh <n> --evidence <file>`.
   Keep this exact evidence file until closure is verified; if the close fails or its
   response is ambiguous, follow [RECOVERY.md](RECOVERY.md#interrupted-close). In a
   worktree, finish with [cleanup](WORKTREE.md#cleanup).
   _Done when_ closure is verified and any worktree is removed, or a preserved checkout
   and its reason are reported.

Report: what changed, what failed, what's next.
