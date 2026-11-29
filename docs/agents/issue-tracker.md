# GitHub issue tracker

Specs and tickets live in GitHub Issues for `BraveHeart-tex/Rundown`.
Use `gh` and verify the target repository before publishing.

- Publish specs and tickets with `gh issue create --body-file`.
- Read ticket details and comments with `gh issue view`.
- Query tickets with `gh issue list` and update labels with `gh issue edit`.
- Link implementation tickets to their spec using GitHub sub-issues.
- Use GitHub issue dependencies for blockers. A ticket is unblocked
  when all its blockers are closed.

PRs as a request surface: no.
