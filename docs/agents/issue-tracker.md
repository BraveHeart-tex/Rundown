# GitHub issue tracker

Specs and tickets live in GitHub Issues for `BraveHeart-tex/Rundown`. Use `gh` from the
repo root; it targets the repository from `git remote -v`. Ticket shape, sizing, labels,
shipping and closing follow [tickets](../tickets.md).

- **Start an issue**: `scripts/start-issue.sh <n>` per [selecting work](../tickets.md#selecting-work).
- **Ship**: `scripts/ship-issue.sh` per [shipping](../tickets.md#shipping).
- **Close**: `scripts/finish-issue.sh <n> --evidence <file>` per [closing](../tickets.md#closing).
- **Create**: `gh issue create --body-file` per [creating](../tickets.md#creating).
- **Read**: `gh issue view <n> --json number,title,body,labels,comments --jq '{number,title,body,labels:[.labels[].name],comments:[.comments[].body]}'`.
  Do not combine `--comments` with `--json`.
- **Find**: `gh issue list --state all --search "<keywords>" --json number,title,state,labels`.
- **Relations**: link tickets to their spec as sub-issues (`gh issue edit <n> --parent <spec>`)
  and blockers as dependencies (`--add-blocked-by <n>`). A ticket is unblocked when all its
  blockers are closed.
- **Labels**: `gh issue edit <n> --add-label "..."` / `--remove-label "..."`, from
  [triage labels](triage-labels.md).

PRs as a request surface: no.
