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
- **Read an issue** with its relations. `subIssues` and `blockedBy` arrive as `{nodes}` and
  `parent` can be null; this projection handles both:

  ```sh
  gh issue view <n> -R BraveHeart-tex/Rundown \
    --json number,title,state,body,labels,comments,parent,subIssues,blockedBy \
    --jq '{number,title,state,body,labels:[.labels[].name],comments:[.comments[].body],
      parent:(.parent|if . then {number,title,state} else null end),
      subIssues:[.subIssues.nodes[]|{number,title,state}],
      blockedBy:[.blockedBy.nodes[]|{number,state}]}'
  ```

  Drop fields you do not need. `--comments` does not combine with `--json`.
- **Find**: `gh issue list -R BraveHeart-tex/Rundown --state all --search "<keywords>" --json number,title,state,labels`.
  Add `--label ready-for-agent` for open agent work.
- **Edit a body**: `scripts/edit-issue-body.sh <n> <file> [--parent]` lints the file,
  writes it and compares the read-back exactly; it prints `#<n> body updated` or why not.
- **Relations**: `gh issue edit <n> -R BraveHeart-tex/Rundown --parent <p>` and
  `--add-blocked-by <b>`. A ticket is unblocked when all its blockers are closed.
- **Labels**: `gh issue edit <n> -R BraveHeart-tex/Rundown --add-label "..."` /
  `--remove-label "..."`, from [triage labels](triage-labels.md).
- **Comment**: `gh issue comment <n> -R BraveHeart-tex/Rundown --body-file <file>`.

PRs as a request surface: no.
