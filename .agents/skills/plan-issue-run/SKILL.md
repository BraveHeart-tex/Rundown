---
name: plan-issue-run
description: Plan an unattended implement-issue run for a batch of Rundown GitHub issues and return ready-to-paste session prompts.
disable-model-invocation: true
---

Plan a run for the issues the user passed with the invocation (`#n` or URLs). No issues
given: ask for them, or offer the open `ready-for-agent` issues
(`gh issue list --label ready-for-agent --json number,title`). Implement nothing: read,
decide, and return the prompts the user pastes into implementation sessions.

## Steps

1. **Load each issue**, narrowed with `jq`:

   ```sh
   gh issue view <n> --json number,title,body,labels,state,blockedBy \
     --jq '{number,title,state,labels:[.labels[].name],blockedBy:[.blockedBy.nodes[]|{number,state}],body}'
   ```

2. **Sort.**
   - Closed: drop.
   - `ready-for-human`: list apart; a human runs it.
   - Blocked by an open issue outside the list: drop and name the blocker.
   - Blocked by an issue inside the list: order it after its blocker.

3. **Find overlap.** Name the packages, fixtures, findings and README sections each issue
   touches from its body and `rg` for what it names. Issues sharing files, tests or docs run
   in one session, one after another. Issues with no overlap may run in parallel sessions,
   each in its own worktree
   (`git worktree add -b issue-<n> ../rundown-<n> origin/main`).

4. **Order each session.** Blockers first; then bugs and broken tests that would fail other
   issues' `make check`; then features, smallest first.

5. **Write one prompt per session** in this shape:

   ```
   /implement-issue #<first>

   Then run, in this same session and in this order, each after the previous one is shipped and closed:
   1. /implement-issue #<next>

   Rules for the whole run:
   - Work unattended. Ask me only if an ambiguity changes scope, a blocker refuses to start, or make check keeps failing after two fix attempts. For anything else, pick the reading that matches the cited docs and note that choice in the evidence comment.
   - Before each issue, run `git status`: the tree must be clean and up to date with origin/main. If unrelated changes are present, stop and tell me.
   - <issue-specific guidance>
   - Between issues, run /compact if your context is heavy, keeping <the shared area these issues touch>.
   - At the end, give one report covering all issues: what changed, what failed, what's next.
   ```

   Add issue-specific guidance only where it prevents a likely mistake: a scope limit, a
   README contract to rewrite, a fixture to reuse. A single-issue session drops the "Then
   run" block. A parallel session adds: "Work in your worktree ../rundown-<n>. Before
   shipping, `git rebase origin/main`; scripts/ship-issue.sh reruns make check."

## Reply

- One line per dropped or human issue, with the reason.
- One line per session: its issues in order, and why they are grouped and ordered so.
- Each session's prompt in its own code block, ready to paste.
