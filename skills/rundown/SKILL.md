---
name: rundown
description: Summarize a prior Codex or Claude Code session with the rundown CLI - duration, turns, tokens, cost and tool activity, with evidence on request. Use when the user names Rundown, such as "rundown my last session", or asks how a previous coding-agent session went.
---

# Rundown

Answer with the `rundown` CLI only. Do not search the disk for session logs or read raw
logs: Rundown finds and reads them. The contract for every command, field, finding and
exit code is the [Rundown README](https://github.com/BraveHeart-tex/Rundown#readme); running
`rundown` with no arguments prints usage.

## Commands

- `rundown overview --json <session>`: the overview of one session.
- `rundown evidence --json <session> <finding-id>`: the log records behind one finding.
- `rundown sessions --json [--agent codex|claude-code] [--project <dir>]`: prior sessions
  for a directory, newest first.

Run commands from the user's project directory: `last` and `sessions` match on it.

## Session lookup

`<session>` is one of:

- `last`: the user's previous session here (see below).
- A full session id or a unique id prefix, as the user gave it or as `sessions` lists it.
- A path to a session log, when the user gives one.

No reference given ("my session", "how did that go"): use `last`. A session in another
directory: `rundown sessions --json --project <dir>`, then pass the chosen `id`.

## `last`

`last` is the most recent session in the current directory from the agent you are
running in, excluding your own live session. Use it for "my last session", "the previous
session" or "the session before this one". For the other agent's last session, run
`rundown sessions --json --agent <agent>` and pass the first `id`. Exit `1` means no
eligible session: say so and offer `rundown sessions --json`.

## Result meanings

- Lead with the findings' `summary` lines, then the measurements the user asked about.
- Each measurement's `basis`: `recorded` came from the log, `derived` was calculated
  from recorded values, `unavailable` means the log lacks it; report its `reason`, never
  a guess or zero.
- `cost-estimate` is only what the source log reported; unavailable is normal.
- Exit `0` is a result even with unavailable measurements. Exit `1` is a request that
  could not be completed: relay the stderr message. Exit `2` is a wrong invocation: fix
  the command.

## Ambiguity

When an id or prefix matches more than one session, exit is `1` and stdout carries
`"outcome": "ambiguous_session"` with `matches`. Do not pick one. Show each match's id,
agent, cwd and last event time, and ask which one; then rerun with its `id`.

## Evidence requests

When the user asks why, where a number came from, or to see proof, run the finding's
`evidence_command` from the overview with `--json` added, or
`rundown evidence --json <session-id> <finding-id>`. Cite each item's `log`, `line` and
`detail`; do not open the log to read around it.
