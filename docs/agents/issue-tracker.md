# GitHub issue tracker

Specs and tickets live in GitHub Issues for `BraveHeart-tex/Rundown`. Ticket shape, sizing,
labels, shipping and closing follow [tickets](../tickets.md). This doc holds the `gh`
commands; skills and docs cite it rather than spelling commands out.

Pin every `gh` call to the repository with `-R BraveHeart-tex/Rundown`, so a worktree,
fork or other directory cannot retarget it. The scripts set `GH_REPO` to the same value, and
`.claude/settings.json` sets it for Claude Code sessions. Write `-R` literally in each call;
zsh does not word-split a variable such as `$R="-R ..."`.

- **Start an issue**: `scripts/start-issue.sh <n>` per [selecting work](../tickets.md#selecting-work).
- **Ship**: `scripts/ship-issue.sh` per [shipping](../tickets.md#shipping).
- **Close**: `scripts/finish-issue.sh <n> --evidence <file>` per [closing](../tickets.md#closing).
- **Publish a breakdown**: `scripts/publish-tickets.sh <manifest>` per
  [publishing a breakdown](../tickets.md#publishing-a-breakdown).
- **Read shared context**: `scripts/read-issue.sh <n|url>` is read-only and is also
  used by start. It prints `issue` (body, state, labels and comments with author, date,
  URL and body), `parent`, `subIssues`, `blockedBy` and `openDependents`. Relations carry
  numbered issue references; open dependents also carry titles and URLs. Closed blockers
  include `evidenceUrl` and `historyUrl`. Evidence uses the explicit
  `<!-- rundown:evidence -->` marker or a legacy closing format: one beginning
  `Shipped in <sha>`, or one beginning `Implemented in ` with a commit URL and
  `Acceptance evidence`. The last matching
  comment with a URL wins, never simply the last comment. Unrecognized legacy evidence
  yields null `evidenceUrl` and adds the blocker's `comments` for review.
  The additional `review` object carries `reviewedSHA`, `reviewStartedAt`,
  `currentMainSHA`, `comparison` (`clean`, `changed`, `unknown`), `reason`,
  `changedCitedPaths` and `laterComments` (same comment fields as `issue.comments`).
  For a valid stamp, a read fetches remote `origin` main and compares cited tracked
  file paths in the body, including deleted and renamed paths. Relative paths, code
  spans and full path/URL suffixes are recognized; directory citations are not expanded.
  This is a snapshot comparison, not a record of transient edits reverted before main.
  Comments at or after the review-start time are listed, including discussion during
  review. Edited older comments and body/requirements changes still need normal review.
  An unstamped/malformed baseline reports `unknown` / `unstamped`, with null later
  comments; failed fetches, missing commits or a baseline not ancestral to remote main
  report `unknown` / `unavailable-or-diverged-history`. None blocks legacy readiness.
  An empty changed-path list proves only that the cited paths match, not that requirements
  or uncited owners are unchanged. The read mutates no GitHub issue or project state.
  `remoteCommits` carries `status` (`available` or `unavailable`) and `commits`
  (`sha`, `subject`), newest first, matching the exact issue scope in conventional
  commit subjects on fetched remote main. Body mentions, other issue scopes and
  unpublished local commits are excluded. An unavailable fetch/history returns an
  empty array with `unavailable` status. These hints never establish completion.
  Read parents and siblings separately only when their scope affects the decision.
- **Read selected fields**: `gh issue view <n> -R BraveHeart-tex/Rundown --json <fields>`.
  `--comments` does not combine with `--json`.
- **Find**: `gh issue list -R BraveHeart-tex/Rundown --state all --search "<keywords>" --json number,title,state,labels`.
  Add `--label ready-for-agent` for open agent work.
- **Edit a body**: `scripts/edit-issue-body.sh <n> <file> [--parent] --reviewed-sha <full-sha> --review-start <UTC-time>`
  lints and stamps the file with the supplied review inputs, temporarily demotes readiness,
  writes and compares the read-back exactly, then restores readiness with read-back;
  it prints `#<n> body updated` or why not. A failed edit leaves the issue unready; after
  retrying, triage must explicitly restore the approved readiness label.
- **Relations**: `gh issue edit <n> -R BraveHeart-tex/Rundown --parent <p>` and
  `--add-blocked-by <b>`. A ticket is unblocked when all its blockers are closed.
- **Labels**: `gh issue edit <n> -R BraveHeart-tex/Rundown --add-label "..."` /
  `--remove-label "..."`, from [triage labels](triage-labels.md).
- **Comment**: `gh issue comment <n> -R BraveHeart-tex/Rundown --body-file <file>`.

PRs as a request surface: no.

## Deliver a confirmed fact

Follow [the handoff rule](../tickets.md#changing-scope) before any closure or relation
change that unblocks an affected dependent. Use a separate file for each receiving issue;
include only its relevant fact, impact, source issue URL and stable evidence URL. A source
comment can hold discovery evidence before the final closing evidence exists.

```sh
gh issue comment <source> -R BraveHeart-tex/Rundown --body-file "<source-fact-file>"
gh issue view <source> -R BraveHeart-tex/Rundown --json comments > "<source-readback-file>"
jq -er --rawfile expected "<source-fact-file>" '.comments[] | select((.body | rtrimstr("\n")) == ($expected | rtrimstr("\n"))) | .url | select(type == "string" and length > 0)' "<source-readback-file>"
gh issue view <dependent> -R BraveHeart-tex/Rundown --json state --jq .state
gh issue comment <dependent> -R BraveHeart-tex/Rundown --body-file "<handoff-file>"
gh issue view <dependent> -R BraveHeart-tex/Rundown --json comments > "<delivery-readback-file>"
jq -er --rawfile expected "<handoff-file>" '.comments[] | select((.body | rtrimstr("\n")) == ($expected | rtrimstr("\n"))) | .url | select(type == "string" and length > 0)' "<delivery-readback-file>"
```

Replace placeholders locally. Proceed only if the recipient is OPEN and each exact-body
read-back returns its stable comment URL. A failed post, missing URL, unreadable response
or mismatched body is failed delivery: stop before unblocking, leave the source open and
report the failed recipient. Do not infer success from the post's exit code alone.
