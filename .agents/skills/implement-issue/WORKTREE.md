# Working an issue in a worktree

Reached from [implement-issue](SKILL.md) when the user asks for a worktree or the main tree
holds unrelated changes.

## Enter

Enter the worktree before `start-issue.sh`, with the `EnterWorktree` tool (name `issue-<n>`;
it branches from `origin/main` and keeps every later command inside it). Its isolation guard
accepts only plain commands: run each git command as its own call, commit with
`git commit -F -` and a heredoc, and write files with the file tools.

Without that tool, run `git worktree add -b issue-<n> ../rundown-<n> origin/main` and start
every command with `cd ../rundown-<n>`, because the shell returns to the main checkout.

## Cleanup

Cleanup depends on the actual checkout, including when the issue was already closed. Fetch
remote main and inspect `git status --porcelain`, `git log origin/main..HEAD`,
`git branch -r --contains HEAD` and `git worktree list`.

Remove only a clean task worktree whose HEAD is contained in `origin/main`. Preserve a dirty
tree, local-only commits, unrelated work or uncertain history and report what remains; never
force removal or discard unpublished work.

For a verified clean published worktree, call `ExitWorktree` with `remove` and
`discard_changes: false`. Without that tool, run `git worktree remove ../rundown-<n>` from
the main checkout, then delete `issue-<n>` only after confirming its tip is published and it
is not checked out elsewhere.
