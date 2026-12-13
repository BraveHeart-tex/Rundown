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

The installed hook checks the documented types, an optional positive issue number
(`(#n)`, without leading zeros), a nonempty subject and the 72-character header
limit. Subject wording remains the author's responsibility. Git comment lines are
ignored. Git-generated `Merge ...`, `Revert "..."`, `fixup! ...`, `squash! ...` and
`amend! ...` headers bypass the ordinary header checks so native maintenance
workflows work, including prefixes that push a target past the length limit.
Attribution rejection still applies to those messages.
