# Recovering prior work on an issue

Reached from [implement-issue](SKILL.md) when an earlier run left commits, a checkout, a
closed issue or an interrupted close.

## Resuming

Map every current criterion and required handoff to existing proof before building.

- **`remoteCommits`** lists exact scoped subjects already on remote main. They are clues,
  not completion proof. `unavailable` leaves the history unknown.
- **Partly shipped, issue open**: resume the remaining work from the existing issue checkout
  or branch, preserving unrelated changes, then continue at step 1's `start-issue.sh`. Reuse
  that branch rather than creating a second one.
- **Everything shipped, issue open**: skip shipping and continue at step 8. A lost close
  acknowledgement is no reason to ship again.
- **Issue closed**: re-evaluate the criteria and handoffs, then verify the closure by running
  `scripts/finish-issue.sh` with the original evidence. A verified close goes straight to
  worktree [cleanup](WORKTREE.md#cleanup). An unverified closure stops the run without
  mutation: report it.

## Interrupted close

Review the current criteria and handoffs again, then rerun `scripts/finish-issue.sh` with the
same evidence file. Ticked boxes or an existing evidence comment do not justify regenerating
the evidence. A completed prior close verifies without writes; an unverified one stops for
review.
