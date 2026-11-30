# Commits

Use `type(#n): subject` scoped to the active issue, such as `feat(#3): read Claude Code
usage`. Work with no issue uses `type: subject`. Types: `feat`, `fix`, `docs`, `test`,
`refactor`, `build`, `chore`.

- Lowercase, imperative subject without a trailing period; header at most 72 characters.
- Separate the body from the header with a blank line.
- Leave closing keywords (`Closes #n`) out: issues close by hand after their evidence
  comment ([closing](tickets.md#closing)).
- No trailers or attribution (`Co-Authored-By`, `Generated with ...`); the commit-msg hook
  from `make hooks` rejects them.
