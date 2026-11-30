---
name: implement-issue
description: Implement one Rundown GitHub issue end to end, from reading it to the closing evidence comment.
disable-model-invocation: true
---

Implement the GitHub issue the user passed with the invocation (a URL or `#n`). No issue
given: ask for one. Done is the [AGENTS.md](../../../AGENTS.md#done) definition: `make check`
green, every criterion mapped to evidence, shipped to main, evidence posted, issue closed.

Work **lean** throughout:

- Discover paths with `rg --files`; read doc sections with `rg -n '^#' <file>` and bounded
  line ranges, not whole docs. Never reread unchanged content already in context, this
  skill included.
- Send verbose output to a temp file (`log=$(mktemp)`); read only failures and the summary.
- Run the smallest relevant test while iterating.
- On `EPERM`, `EACCES` or sandbox denial, change the command or ask for approval. Never
  retry an unchanged blocked command, and never ship or close with required verification
  blocked.
- One review, done by you. Spawn reviewers or subagents only when the user asks.

## Steps

1. **Load the issue.** Run `git status`: the tree must be clean. Then run
   `scripts/start-issue.sh <n|url>` ([tickets](../../../docs/tickets.md#selecting-work)) and
   record `base=<its base>`. State the issue title. Read the parent spec sections the issue
   relies on (`gh issue view <parent> --json body --jq .body`, then only those sections).
   _Done when_ the script exits 0, the title is stated and `base` is recorded. A refusal
   (closed issue or open blocker) stops the run: report it and ask. A `ready-for-human`
   label stops here: report what needs the human.

2. **Check the size.** Before reading code, count the issue against the
   [size limits](../../../docs/tickets.md#size), from its Size line or its body. Over a
   limit, or a scope that will not fit one context window: stop, propose a split by layer,
   and ask. On approval, rewrite the issue to the slice you will build and create the
   follow-up per [changing scope](../../../docs/tickets.md#changing-scope).
   _Done when_ the issue is within every limit, or the user approved building it as it is.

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
   catches. A criterion without `- Evidence:` gets one chosen here. Ask the user only when
   an ambiguity changes scope; otherwise pick the reading that matches the cited docs and
   name it in the evidence.
   _Done when_ every criterion names its evidence. Start building now; a further read
   answers a named implementation or verification question.

5. **Build.** Test-first for the new tests step 4 requires (use the `tdd` skill). A bug fix
   gets a [red proof](../../../docs/verification.md#red-proof). Iterate with
   `go test ./internal/<pkg> -run <TestName>` and `gofmt -w <changed files>`. When public
   behavior changes, rewrite the README contract in place in the same change.
   _Done when_ the relevant tests pass.

6. **Review.** Read `git diff $base` against two axes: AGENTS.md, the engineering guide and
   the docs from step 3; and each acceptance criterion. Fix what you accept.
   _Done when_ every criterion points to code plus its named evidence, and every finding is
   fixed or rejected with a one-line reason.

7. **Verify.** With no changes ongoing, run `make check` once on the final code. On failure,
   fix the cause, rerun the failed check until it passes, then `make check` once more.
   _Done when_ `make check` exits 0 on the final code.

8. **Ship and close.** Commit per [commits](../../../docs/commits.md) with scope `#<n>` and
   run `scripts/ship-issue.sh` ([shipping](../../../docs/tickets.md#shipping)). If main
   advanced, `git rebase origin/main` and run it again. Write the
   [evidence](../../../docs/verification.md#evidence) to a temp file citing the pushed
   commit, then run `scripts/finish-issue.sh <n> --evidence <file>`.
   _Done when_ the ship script reports the push and the finish script reports the issue
   closed.

Report: what changed, what failed, what's next.
